package router

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/ui"
	"github.com/charmbracelet/x/ansi"
)

// tabs are the screens of a logged in user, shown in the header and switched with keys.Navigation.Tabs in order.
var tabs = []struct {
	screen screen.Type
	title  string
}{
	{screen.TypeCommunity, "Community"},
	{screen.TypeActivity, "Activity"},
	{screen.TypePeople, "People"},
	{screen.TypeProfile, "Profile"},
}

// awayPolls is the number of activity checks for each check of the feed while the terminal doesn't have the focus.
const awayPolls = 5

// Router orchestrates multiple screens.
type Router struct {
	current screen.Type
	// tab is the last tab shown. It stays highlighted while a user profile covers it.
	tab     screen.Type
	screens map[screen.Type]screen.Model
	faces   *person.Faces
	// refresh is the time between screen.PollMsg, zero for none
	refresh time.Duration
	// away is true while the terminal doesn't have the focus. A terminal that doesn't report its focus counts as focused.
	away bool
	// polled is when the screens last checked for new data, and polls counts the checks
	polled time.Time
	polls  int

	// spinner animates a busy status of the current screen, and spinning tells that its frames are ticking
	spinner  spinner.Model
	spinning bool

	width  int
	height int
}

// NewRouter creates new Router based on provided screens, which draw avatars with faces. It asks them to check for new
// data every refresh, or never when refresh is zero.
func NewRouter(models []screen.Model, faces *person.Faces, refresh time.Duration) Router {
	screens := make(map[screen.Type]screen.Model)
	for _, m := range models {
		screens[m.ID()] = m
	}

	return Router{
		current: models[0].ID(),
		tab:     tabs[0].screen,
		screens: screens,
		faces:   faces,
		refresh: refresh,
		polled:  time.Now(),
		spinner: spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(ui.AccentStyle)),
	}
}

func (r Router) Init() tea.Cmd {
	cmds := []tea.Cmd{minute(), r.poll(), r.faces.Wait()}
	for _, s := range r.screens {
		cmds = append(cmds, s.Init())
	}

	return tea.Batch(cmds...)
}

// minute returns command delivering screen.MinuteMsg in a minute.
func minute() tea.Cmd {
	return tea.Tick(time.Minute, func(time.Time) tea.Msg {
		return screen.MinuteMsg{}
	})
}

// poll returns command delivering screen.PollMsg after the refresh, or nil when refresh is off.
func (r Router) poll() tea.Cmd {
	if r.refresh == 0 {
		return nil
	}

	return tea.Tick(r.refresh, func(time.Time) tea.Msg {
		return screen.PollMsg{}
	})
}

func (r Router) target(target screen.Type, msg tea.Msg) (Router, tea.Cmd) {
	var cmd tea.Cmd
	r.screens[target], cmd = r.screens[target].Update(msg)
	return r, cmd
}

func (r Router) broadcast(msg tea.Msg) (Router, tea.Cmd) {
	var cmd tea.Cmd
	cmds := make([]tea.Cmd, 0, len(r.screens))

	for i := range r.screens {
		r.screens[i], cmd = r.screens[i].Update(msg)
		cmds = append(cmds, cmd)
	}

	return r, tea.Batch(cmds...)
}

func (r Router) Update(msg tea.Msg) (Router, tea.Cmd) {
	// the spinner stops by dropping its next frame once the current screen has nothing in progress
	if tick, ok := msg.(spinner.TickMsg); ok {
		if !r.loading() {
			r.spinning = false
			return r, nil
		}

		var cmd tea.Cmd
		r.spinner, cmd = r.spinner.Update(tick)
		return r, cmd
	}

	r, cmd := r.update(msg)
	if r.loading() && !r.spinning {
		r.spinning = true
		cmd = tea.Batch(cmd, r.spinner.Tick)
	}

	return r, cmd
}

// loading reports whether the current screen has work in progress.
func (r Router) loading() bool {
	status := r.screens[r.current].Status()
	return status != nil && status.Loading()
}

// status renders the status of the current screen, with the spinner while it is busy.
func (r Router) status() string {
	status := r.screens[r.current].Status()
	switch {
	case status == nil || status.Value() == "" || status.Loading() && !status.Slow():
		return ""
	case status.Loading():
		return r.spinner.View() + " " + ui.MutedStyle.Render(status.Value())
	}

	return status.Value()
}

func (r Router) update(msg tea.Msg) (Router, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		r.width = msg.Width
		r.height = msg.Height

		msg.Height -= lipgloss.Height(r.Header())
		return r.broadcast(msg)
	case screen.ChangeMsg:
		return r.show(msg.NewType)
	case TargetMsg:
		return r.target(msg.Type, msg.Inner)
	case BroadcastMsg:
		return r.broadcast(msg.Inner)
	case screen.MinuteMsg:
		r, cmd := r.broadcast(msg)
		return r, tea.Batch(cmd, minute())
	case screen.PollMsg:
		// the user doesn't see the feed while away, so most checks are only for activity, which can notify
		r.polls++
		if r.away && r.polls%awayPolls != 0 {
			r, cmd := r.target(screen.TypeActivity, msg)
			return r, tea.Batch(cmd, r.poll())
		}

		r.polled = time.Now()
		r, cmd := r.broadcast(msg)
		return r, tea.Batch(cmd, r.poll())
	case tea.BlurMsg:
		r.away = true
		return r.look(screen.HiddenMsg{})
	case tea.FocusMsg:
		if !r.away {
			return r, nil
		}

		r.away = false
		r, shown := r.look(screen.ShownMsg{})
		// no new check after a short time in another window
		if r.refresh == 0 || time.Since(r.polled) < r.refresh/2 {
			return r, shown
		}

		r.polled = time.Now()
		r, cmd := r.broadcast(screen.PollMsg{})
		return r, tea.Batch(shown, cmd)
	case person.WantedMsg:
		return r, tea.Batch(r.faces.Load(), r.faces.Wait())
	case person.LoadedMsg:
		upload := r.faces.Put(msg)
		r, cmd := r.broadcast(screen.FacesMsg{})
		return r, tea.Batch(upload, cmd)
	case ui.ExpireMsg:
		msg.Apply()
		return r, nil
	case ui.ClickMsg:
		header := lipgloss.Height(r.Header())
		if msg.Y >= header {
			msg.Y -= header
			return r.target(r.current, msg)
		}

		if tab, ok := r.tabAt(msg.X); ok && msg.Y == 0 {
			return r.pick(tab)
		}

		return r, nil
	case ui.ActionMsg:
		// a question takes every key, including the tab keys
		if r.OnTab() && r.Question() == "" {
			for i, tab := range tabs {
				if keys.Navigation.Tabs[i].Matches(msg.Keys) {
					return r.pick(tab.screen)
				}
			}
		}
	}

	return r.target(r.current, msg)
}

// Keys returns key bindings of the current screen. A tab screen with a Reselect method also gets its tab key,
// labeled with what Reselect says picking the tab again does. An empty Reselect hides it.
func (r Router) Keys() []key.Binding {
	bindings := r.screens[r.current].Keys()
	holder, ok := r.screens[r.current].(interface{ Reselect() string })
	if !ok {
		return bindings
	}

	desc := holder.Reselect()
	if desc == "" {
		return bindings
	}

	for i, tab := range tabs {
		if tab.screen == r.current {
			return append(bindings, keys.Bind(desc, keys.Navigation.Tabs[i]))
		}
	}

	return bindings
}

// Unsaved reports whether a tab or the current screen has typed text that quitting would lose. Only screens with an
// Unsaved method can have any. The login forms keep their text after login, so they count only while they show.
func (r Router) Unsaved() bool {
	for id, s := range r.screens {
		if id != r.current && !r.isTab(id) {
			continue
		}

		if holder, ok := s.(interface{ Unsaved() bool }); ok && holder.Unsaved() {
			return true
		}
	}

	return false
}

// News returns the number of new posts and activities the user hasn't seen. Only screens with a News method have any.
func (r Router) News() int {
	count := 0
	for _, s := range r.screens {
		if holder, ok := s.(interface{ News() int }); ok {
			count += holder.News()
		}
	}

	return count
}

// Progress returns how much of its uploads the current screen has sent, from 0 to 1. ok is false when nothing uploads.
func (r Router) Progress() (done float64, ok bool) {
	holder, ok := r.screens[r.current].(interface{ Progress() (float64, bool) })
	if !ok {
		return 0, false
	}

	return holder.Progress()
}

// Sending reports whether something the user sent isn't on the server yet. Only screens with a Sending method send
// after the user moved on.
func (r Router) Sending() bool {
	for _, s := range r.screens {
		if holder, ok := s.(interface{ Sending() bool }); ok && holder.Sending() {
			return true
		}
	}

	return false
}

// Typing reports whether the current screen takes typed text. Only screens with a Typing method can.
func (r Router) Typing() bool {
	holder, ok := r.screens[r.current].(interface{ Typing() bool })
	return ok && holder.Typing()
}

// Position returns the selected item and the number of items of the current screen. Only screens with a Position
// method have items.
func (r Router) Position() (int, int) {
	holder, ok := r.screens[r.current].(interface{ Position() (int, int) })
	if !ok {
		return 0, 0
	}

	return holder.Position()
}

// pick switches to tab. Picking the current tab again sends it screen.ReselectMsg.
func (r Router) pick(tab screen.Type) (Router, tea.Cmd) {
	if tab == r.current {
		return r.target(tab, screen.ReselectMsg{})
	}

	return r.show(tab)
}

// show switches the current screen to next and sends it screen.ShownMsg. The screen it replaces gets screen.HiddenMsg.
func (r Router) show(next screen.Type) (Router, tea.Cmd) {
	var hidden tea.Cmd
	if next != r.current {
		r, hidden = r.target(r.current, screen.HiddenMsg{})
	}

	r.current = next
	if r.isTab(next) {
		r.tab = next
	}

	r, shown := r.target(next, screen.ShownMsg{})
	return r, tea.Batch(hidden, shown)
}

// look tells activity whether the user can see it when the terminal gets or loses the focus, so that new activity
// counts as seen only when it was.
func (r Router) look(msg tea.Msg) (Router, tea.Cmd) {
	if r.current != screen.TypeActivity {
		return r, nil
	}

	return r.target(r.current, msg)
}

// OnTab reports whether tabs show and digit keys switch them, which is on a tab and on a user profile.
func (r Router) OnTab() bool {
	return r.isTab(r.current) || r.current == screen.TypeUser
}

// isTab reports whether t is one of tabs.
func (r Router) isTab(t screen.Type) bool {
	for _, tab := range tabs {
		if tab.screen == t {
			return true
		}
	}

	return false
}

// Question returns what the current screen asks to confirm, or "". Only screens with a Question method can ask.
func (r Router) Question() string {
	holder, ok := r.screens[r.current].(interface{ Question() string })
	if !ok {
		return ""
	}

	return holder.Question()
}

// Choice reports whether the question of the current screen is a menu to choose from, not a confirmation.
func (r Router) Choice() bool {
	holder, ok := r.screens[r.current].(interface{ Choice() bool })
	return ok && holder.Choice()
}

// Harmless reports whether the question of the current screen is safe to confirm, so its box isn't in the danger color.
// Only screens with a Harmless method have such questions.
func (r Router) Harmless() bool {
	holder, ok := r.screens[r.current].(interface{ Harmless() bool })
	return ok && holder.Harmless()
}

// Entries returns what the palette offers besides the keys of the current screen: the tabs, and the entries of every
// screen with an Entries method.
func (r Router) Entries() []screen.Entry {
	if !r.OnTab() {
		return nil
	}

	var entries []screen.Entry
	for _, tab := range tabs {
		if tab.screen != r.current {
			entries = append(entries, screen.Entry{Title: "go to " + strings.ToLower(tab.title), Note: "tab", Open: func(screen.Type) tea.Cmd {
				return screen.Send(screen.ChangeMsg{NewType: tab.screen})
			}})
		}
	}

	for _, tab := range tabs {
		if holder, ok := r.screens[tab.screen].(interface{ Entries() []screen.Entry }); ok {
			entries = append(entries, holder.Entries()...)
		}
	}

	return entries
}

// Current returns the type of the current screen.
func (r Router) Current() screen.Type {
	return r.current
}

// brand starts the title line, and tabSeparator goes between its parts.
const (
	brand        = "friendly"
	tabSeparator = "   "
)

// title names the current screen, or lists tabs with the current one highlighted.
func (r Router) title() string {
	head := ui.BoldStyle.Render(brand)
	if !r.OnTab() {
		return head + ui.MutedStyle.Render(" · "+string(r.current))
	}

	return strings.Join(append([]string{head}, r.tabLabels()...), tabSeparator)
}

// Name names the current screen by its tab title or its type. A screen with a Context method adds what it shows.
func (r Router) Name() string {
	name := string(r.current)
	for _, tab := range tabs {
		if tab.screen == r.current {
			name = tab.title
		}
	}

	if holder, ok := r.screens[r.current].(interface{ Context() string }); ok && holder.Context() != "" {
		name += " · " + holder.Context()
	}

	return name
}

// tabAt returns the tab drawn at column x of the title line.
func (r Router) tabAt(x int) (screen.Type, bool) {
	if !r.OnTab() {
		return "", false
	}

	// one column of header padding comes before the brand
	start := 1 + len(brand)
	for i, label := range r.tabLabels() {
		start += len(tabSeparator)
		end := start + lipgloss.Width(label)
		if x >= start && x < end {
			return tabs[i].screen, true
		}

		start = end
	}

	return "", false
}

// tabLabels renders a label for each of tabs with the current one highlighted. A screen with a Badge method shows
// its badge next to its tab.
func (r Router) tabLabels() []string {
	var labels []string
	for i, tab := range tabs {
		k := keys.Navigation.Tabs[i].Key()
		label := ui.MutedStyle.Render(k + " " + tab.title)
		if tab.screen == r.tab {
			label = ui.MutedStyle.Render(k+" ") + ui.AccentStyle.Render(tab.title)
		}

		if badged, ok := r.screens[tab.screen].(interface{ Badge() string }); ok && badged.Badge() != "" {
			label += " " + ui.AccentStyle.Render(badged.Badge())
		}

		labels = append(labels, label)
	}

	return labels
}

// Header renders the title line over screens, with the status of the current screen.
func (r Router) Header() string {
	// the title is cut to one line. The status goes to the right end, cut to the room the title leaves.
	inner := r.width - 2
	title := ansi.Truncate(r.title(), max(inner, 0), "…")
	if status := r.status(); status != "" && inner-lipgloss.Width(title)-2 > 0 {
		status = ansi.Truncate(status, inner-lipgloss.Width(title)-2, "…")
		title += strings.Repeat(" ", inner-lipgloss.Width(title)-lipgloss.Width(status)) + status
	}

	return lipgloss.NewStyle().
		Width(r.width).
		Padding(0, 1, 1, 1).
		Render(title)
}

func (r Router) View() string {
	header := r.Header()

	// a screen with nothing to show yet shows its busy status in the middle instead of staying blank
	height := r.height - lipgloss.Height(header)
	content := r.screens[r.current].View()
	if content == "" && r.loading() {
		content = lipgloss.Place(r.width, height, lipgloss.Center, lipgloss.Center, r.status())
	}

	// clip screens taller than the window instead of pushing the header out
	content = ui.Clip(content, r.width, height)
	return header + "\n" + content
}
