package navigation

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/logging"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/ui"
	"github.com/charmbracelet/x/ansi"
)

// minWidth and minHeight are the smallest terminal the layout fits. A smaller one shows only a note about its size.
const minWidth, minHeight = 40, 12

// Wrapper translates key presses and mouse input into UI messages for the router. While the current screen is typing,
// keys go to it as text, except keys bound to its actions that can't be text.
type Wrapper struct {
	model router.Router

	// typing follows Typing of the router, so that the field gets focus when typing starts and loses it when it stops
	typing bool

	// help shows the keys of the current screen and the app in a panel over the screen. A key other than ? and esc
	// closes it and works as usual. helpOffset is the first help line shown when the lines don't fit.
	help       bool
	helpOffset int
	// palette is the open search of actions, nil while closed
	palette *palette
	// pending holds the keys of a sequence so far, joined by spaces, while it waits for the next key. A key that doesn't
	// continue it, or mouse input, cancels it.
	pending string
	// quitting is true while the app asks whether to quit and lose typed text
	quitting bool
	// leaving is true while the app waits to quit until everything is sent
	leaving bool
	// away is true while the terminal doesn't have the focus, and notify allows desktop notifications then
	away   bool
	notify bool
	// progress tells that the terminal has a progress bar
	progress bool
	// choice is the index of the selected entry while the screen offers a menu
	choice int
	// unknown is the last pressed key if it did nothing. The footer names it.
	unknown string

	width  int
	height int
}

// NewWrapper creates new Wrapper around router. With notify it sends desktop notifications while the terminal doesn't
// have the focus.
func NewWrapper(model router.Router, notify bool) Wrapper {
	return Wrapper{
		model:    model,
		notify:   notify,
		progress: ui.HasProgressBar(),
	}
}

func (w Wrapper) Init() tea.Cmd {
	return w.model.Init()
}

func (w Wrapper) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer logging.Recover()
	w.trace(msg)
	w, cmd := w.update(msg)
	if !w.choosing() {
		w.choice = 0
	}

	return w.follow(cmd)
}

// trace logs msg at the debug level by its type, and a message for one screen by the type it carries. A key logs its
// name, except one typed as text while the screen is typing, so drafts, emails and codes stay out of the log.
func (w Wrapper) trace(msg tea.Msg) {
	if !slog.Default().Enabled(context.Background(), slog.LevelDebug) {
		return
	}

	switch msg := msg.(type) {
	case spinner.TickMsg:
		// the spinner ticks many times a second while loading
	case tea.KeyPressMsg:
		k := msg.String()
		if w.typing && (!untypable(k) || k == "space") {
			k = "typed"
		}

		slog.Debug("key", "key", k, "typing", w.typing)
	case tea.PasteMsg:
		slog.Debug("paste", "length", len(msg.Content))
	case router.TargetMsg:
		slog.Debug("msg", "type", fmt.Sprintf("%T", msg.Inner), "screen", msg.Type)
	case router.BroadcastMsg:
		slog.Debug("msg", "type", fmt.Sprintf("%T", msg.Inner), "screen", "all")
	default:
		// the cursor of a text field blinks twice a second
		if name := fmt.Sprintf("%T", msg); !strings.HasPrefix(name, "cursor.") {
			slog.Debug("msg", "type", name)
		}
	}
}

// follow focuses the field of the current screen when it starts typing, and unfocuses it when it stops.
func (w Wrapper) follow(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	typing := w.model.Typing()
	if typing == w.typing {
		return w, cmd
	}

	w.typing = typing
	var focus tea.Msg = ui.UnfocusMsg{}
	if typing {
		focus = ui.FocusMsg{}
	}

	return w, tea.Batch(cmd, func() tea.Msg {
		return focus
	})
}

func (w Wrapper) update(msg tea.Msg) (Wrapper, tea.Cmd) {
	// a terminal too small for the layout hides the screen, but input would still change it. Only ctrl+c goes through.
	if w.tooSmall() {
		switch msg := msg.(type) {
		case tea.KeyPressMsg:
			if msg.String() != "ctrl+c" {
				return w, nil
			}
		case tea.MouseMsg:
			return w, nil
		}
	}

	if w.palette != nil {
		if w, cmd, ok := w.updatePalette(msg); ok {
			return w, cmd
		}
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		w.width = msg.Width
		w.height = msg.Height
		msg.Height -= lipgloss.Height(w.footer())

		var cmd tea.Cmd
		w.model, cmd = w.model.Update(msg)
		return w, cmd
	case tea.MouseWheelMsg:
		w.pending = ""
		if w.help {
			w.scrollHelp(msg.Button == tea.MouseWheelUp)
			return w, nil
		}

		// the wheel scrolls the list. It does nothing while typing, since the cursor could follow the scroll off the field.
		if !w.typing && w.question() == "" {
			switch msg.Button {
			case tea.MouseWheelDown:
				return w, func() tea.Msg {
					return ui.WheelMsg{Direction: ui.DirectionDown, X: msg.X}
				}
			case tea.MouseWheelUp:
				return w, func() tea.Msg {
					return ui.WheelMsg{Direction: ui.DirectionUp, X: msg.X}
				}
			}
		}

		return w, nil
	case tea.MouseClickMsg:
		w.pending = ""
		if msg.Button != tea.MouseLeft || msg.Y >= w.height-lipgloss.Height(w.footer()) {
			return w, nil
		}

		if w.help {
			w.help = false
			return w, nil
		}

		// a click away from a question cancels it, like any key the question doesn't name
		if w.question() != "" {
			w.quitting = false
			if w.choosing() {
				return w.act(w.menuKeyAt(msg.X, msg.Y))
			}

			return w.act("")
		}

		// while typing, the field under the cursor loses focus and the field under the click gets it
		cmds := make([]tea.Cmd, 3)
		if w.typing {
			w.model, cmds[0] = w.model.Update(ui.UnfocusMsg{})
		}

		w.model, cmds[1] = w.model.Update(ui.ClickMsg{X: msg.X, Y: msg.Y})
		if w.typing && w.model.Typing() {
			cmds[2] = func() tea.Msg {
				return ui.FocusMsg{}
			}
		}

		return w, tea.Batch(cmds...)
	case tea.FocusMsg:
		w.away = false
	case tea.BlurMsg:
		w.away = true
	case screen.NotifyMsg:
		if !w.away || !w.notify {
			return w, nil
		}

		return w, tea.Raw(notification(msg.Text))
	case screen.SentMsg:
		if !w.leaving {
			return w, nil
		}

		// show the screen with the error
		if msg.Err != nil {
			w.leaving = false
			return w, screen.Send(screen.ChangeMsg{NewType: msg.From})
		}

		return w.leave()
	case ui.ClickedMsg:
		// a click on the selected item works like enter
		if msg.Again && !w.typing {
			return w, func() tea.Msg {
				return ui.InteractMsg{}
			}
		}

		return w, nil
	case tea.MouseMsg:
		return w, nil
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			// a second ctrl+c doesn't wait
			if w.leaving {
				return w, tea.Quit
			}

			return w.leave()
		}

		k := msg.String()
		w.leaving = false
		w.unknown = ""
		if w.quitting {
			w.quitting = false
			if keys.Common.Confirm.Matches(k) {
				return w.leave()
			}

			return w, nil
		}

		if w.help {
			switch {
			case keys.Navigation.Help.Matches(k) || keys.Common.Cancel.Matches(k):
				w.help = false
				return w, nil
			case keys.Navigation.Down.Matches(k) || keys.Navigation.Up.Matches(k):
				if w.helpOverflows() {
					w.scrollHelp(keys.Navigation.Up.Matches(k))
					return w, nil
				}
			}

			w.help = false
		}

		if w.typing {
			if isShortcut(msg, w.keys()) {
				return w.act(k)
			}

			break
		}

		// a question takes every key, so none of them quits or moves behind it
		if w.question() != "" {
			if w.choosing() {
				pressed, moved := w.choose(k)
				if moved {
					return w, nil
				}

				k = pressed
			}

			return w.act(k)
		}

		if w.pending != "" {
			k, w.pending = w.pending+" "+k, ""
		}

		if len(w.completions(k)) > 0 {
			w.pending = k
			return w, nil
		}

		return w.press(k)
	}

	var cmd tea.Cmd
	w.model, cmd = w.model.Update(msg)
	return w, cmd
}

// press does what key or sequence k does outside of typing.
func (w Wrapper) press(k string) (Wrapper, tea.Cmd) {
	switch {
	case keys.Navigation.Quit.Matches(k):
		return w.quit()
	case keys.Navigation.Help.Matches(k):
		w.help, w.helpOffset = true, 0
		return w, nil
	case keys.Navigation.Palette.Matches(k):
		return w.openPalette()
	case keys.Navigation.Open.Matches(k):
		return w, screen.Send(ui.InteractMsg{})
	case keys.Navigation.Down.Matches(k):
		return w, screen.Send(ui.MoveMsg{Direction: ui.DirectionDown})
	case keys.Navigation.Up.Matches(k):
		return w, screen.Send(ui.MoveMsg{Direction: ui.DirectionUp})
	case keys.Navigation.First.Matches(k):
		return w, screen.Send(ui.JumpMsg{Direction: ui.DirectionUp})
	case keys.Navigation.Last.Matches(k):
		return w, screen.Send(ui.JumpMsg{Direction: ui.DirectionDown})
	case keys.Navigation.HalfPageDown.Matches(k):
		return w, screen.Send(ui.ScrollMsg{Direction: ui.DirectionDown})
	case keys.Navigation.HalfPageUp.Matches(k):
		return w, screen.Send(ui.ScrollMsg{Direction: ui.DirectionUp})
	}

	// remaining keys are screen actions, like back. Raw keys reach the model only while typing.
	if !w.known(k) {
		w.unknown = k
	}

	return w.act(k)
}

// quit leaves, or asks first when that loses typed text. ctrl+c never asks.
func (w Wrapper) quit() (Wrapper, tea.Cmd) {
	if w.model.Unsaved() {
		w.quitting = true
		return w, nil
	}

	return w.leave()
}

// leave quits once the screens have nothing left to send. What still waits for an undo goes out now.
func (w Wrapper) leave() (Wrapper, tea.Cmd) {
	var cmd tea.Cmd
	w.model, cmd = w.model.Update(router.BroadcastMsg{Inner: screen.FlushMsg{}})
	if !w.model.Sending() {
		return w, tea.Quit
	}

	w.leaving = true
	return w, cmd
}

// known reports whether k does something on the current screen. esc always counts, even when nothing is open to close.
func (w Wrapper) known(k string) bool {
	return k == "esc" || slices.ContainsFunc(append(w.navigationKeys(), w.keys()...), func(binding key.Binding) bool {
		return slices.Contains(binding.Keys(), k)
	})
}

// question returns what the app or the current screen asks to confirm, or "".
func (w Wrapper) question() string {
	if w.quitting {
		return "Quit and lose what you wrote?"
	}

	return w.model.Question()
}

// act sends key k to the actions of the current screen.
func (w Wrapper) act(k string) (Wrapper, tea.Cmd) {
	var cmd tea.Cmd
	w.model, cmd = w.model.Update(ui.ActionMsg{Keys: k})
	return w, cmd
}

// keys returns key bindings currently offered by the router.
func (w Wrapper) keys() []key.Binding {
	if w.quitting {
		return []key.Binding{keys.Bind("quit", keys.Common.Confirm), keys.Bind("cancel", keys.Common.Cancel)}
	}

	return w.model.Keys()
}

// navigationKeys returns bindings of the keys the wrapper handles, described for the footer.
func (w Wrapper) navigationKeys() []key.Binding {
	n := keys.Navigation
	bindings := []key.Binding{keys.Bind("quit", n.Quit), keys.Bind("help", n.Help),
		keys.Bind("all actions", n.Palette), keys.Bind("open", n.Open),
		keys.Bind("down", n.Down), keys.Bind("up", n.Up), keys.Bind("first item", n.First),
		keys.Bind("last item", n.Last), keys.Bind("half page down", n.HalfPageDown),
		keys.Bind("half page up", n.HalfPageUp)}
	if w.model.OnTab() {
		for i, tab := range n.Tabs {
			bindings = append(bindings, keys.Bind(fmt.Sprintf("tab %d", i+1), tab))
		}
	}

	return bindings
}

// completions returns hints for the keys that complete a sequence starting with prefix, or nil when no sequence
// does.
func (w Wrapper) completions(prefix string) []key.Binding {
	var hints []key.Binding
	for _, binding := range append(w.navigationKeys(), w.keys()...) {
		for _, k := range binding.Keys() {
			if rest, ok := strings.CutPrefix(k, prefix+" "); ok {
				hints = append(hints, keys.Hint(binding.Help().Desc, rest))
			}
		}
	}

	return hints
}

// untypable reports whether k can't be typed as text, like enter, esc or ctrl and alt combinations.
func untypable(k string) bool {
	return len([]rune(k)) > 1
}

// isShortcut reports whether msg can't be text and one of bindings has it, so it works while typing.
func isShortcut(msg tea.KeyPressMsg, bindings []key.Binding) bool {
	if !untypable(msg.String()) {
		return false
	}

	for _, binding := range bindings {
		if binding.Enabled() && key.Matches(msg, binding) {
			return true
		}
	}

	return false
}

// renderKeys renders hints of the enabled bindings that fit whole into width, up to limit of them.
func renderKeys(bindings []key.Binding, width, limit int) string {
	line := ""
	for _, binding := range bindings {
		if !binding.Enabled() || limit == 0 {
			continue
		}

		hint := binding.Help().Key + " " + ui.MutedStyle.Render(binding.Help().Desc)
		if line != "" {
			hint = keySeparator + hint
		}

		if lipgloss.Width(line)+lipgloss.Width(hint) > width {
			break
		}

		line += hint
		limit--
	}

	return line
}

// keySeparator goes between key hints.
const keySeparator = "   "

// hintLimit is the most screen actions the footer names. The palette and the help list them all.
const hintLimit = 5

// helpKeys returns the sections of the help panel: keys of the current screen, moves, and keys of the app.
func (w Wrapper) helpKeys() []helpSection {
	var app []key.Binding
	if w.model.OnTab() {
		tabs := keys.Navigation.Tabs
		app = append(app, keys.Hint("switch tabs, press again for the first view", tabs[0].Key()+"-"+tabs[len(tabs)-1].Key()))
	}

	app = append(app, keys.Bind("search all actions", keys.Navigation.Palette), keys.Bind("quit", keys.Navigation.Quit))

	// navigation handles the moves itself, so these bindings only label keys in the panel
	return []helpSection{
		{"Screen", w.keys()},
		{"Move", []key.Binding{
			keys.Hint("down / up", keys.Pair(keys.Navigation.Down, keys.Navigation.Up, " / ")...),
			keys.Hint("first / last item", keys.Pair(keys.Navigation.First, keys.Navigation.Last, " / ")...),
			keys.Hint("half page down / up", keys.Pair(keys.Navigation.HalfPageDown, keys.Navigation.HalfPageUp, " / ")...),
		}},
		{"App", app},
	}
}

// helpSection is a titled group of keys in the help panel.
type helpSection struct {
	title    string
	bindings []key.Binding
}

// arrows replaces the names of arrow keys with their symbols in the help panel.
var arrows = strings.NewReplacer("left", "←", "right", "→", "up", "↑", "down", "↓")

// helpKey renders the keys of binding, its main key first and the alternatives after it.
func helpKey(binding key.Binding) string {
	rendered := ui.AccentStyle.Render(arrows.Replace(binding.Help().Key))
	for _, k := range binding.Keys()[1:] {
		rendered += "  " + ui.MutedStyle.Render(arrows.Replace(k))
	}

	return rendered
}

// helpLines renders the sections of the help panel, one key per line with descriptions aligned across sections.
func (w Wrapper) helpLines() []string {
	sections := w.helpKeys()
	width := 0
	for _, section := range sections {
		for _, binding := range section.bindings {
			width = max(width, lipgloss.Width(helpKey(binding)))
		}
	}

	var lines []string
	for _, section := range sections {
		if len(section.bindings) == 0 {
			continue
		}

		if lines != nil {
			lines = append(lines, "")
		}

		lines = append(lines, ui.BoldStyle.Render(section.title))
		for _, binding := range section.bindings {
			if binding.Enabled() {
				k := helpKey(binding)
				lines = append(lines, "  "+k+strings.Repeat(" ", width-lipgloss.Width(k)+2)+binding.Help().Desc)
			}
		}
	}

	return lines
}

// helpRows returns the number of help lines the panel shows at once. Its border, padding and the lines about
// scrolling take 6 rows of the room between the header and the footer.
func (w Wrapper) helpRows() int {
	return max(w.height-lipgloss.Height(w.model.Header())-lipgloss.Height(w.footer())-6, 1)
}

// helpOverflows reports whether the help lines don't fit the panel, so the down and up keys scroll them.
func (w Wrapper) helpOverflows() bool {
	return len(w.helpLines()) > w.helpRows()
}

// scrollHelp scrolls the help lines one line up or down, stopping at either end.
func (w *Wrapper) scrollHelp(up bool) {
	step := 1
	if up {
		step = -1
	}

	w.helpOffset = max(min(w.helpOffset+step, len(w.helpLines())-w.helpRows()), 0)
}

// helpView renders the help panel centered in a width x height area, titled with the name of the current screen.
func (w Wrapper) helpView(width, height int) string {
	lines := w.helpLines()
	// the border and the padding take 6 columns
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, max(width-6, 1), "…")
	}

	if rows := w.helpRows(); len(lines) > rows {
		start := min(w.helpOffset, len(lines)-rows)
		indicator := fmt.Sprintf("lines %d-%d of %d · %s scroll", start+1, start+rows, len(lines),
			keys.Label(keys.Navigation.Down, keys.Navigation.Up, "/"))
		lines = append(lines[start:start+rows], "", ui.MutedStyle.Render(indicator))
	}

	body := lipgloss.NewStyle().Padding(1, 1).Render(strings.Join(lines, "\n"))
	box := ui.Box(ui.BoldStyle.Render(w.model.Name()), body, ui.ColorBorder)
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

// footer renders one line of key hints under a blank one, with the position in the list at the right end.
func (w Wrapper) footer() string {
	var position string
	if i, n := w.model.Position(); n > 0 && !w.help {
		position = ui.MutedStyle.Render(fmt.Sprintf("%d/%d", i, n))
	}

	room := w.width - 2
	if position != "" {
		room -= lipgloss.Width(position) + 2
	}

	var hints string
	switch {
	case w.help:
		hints = renderKeys([]key.Binding{keys.Hint("close", keys.Navigation.Help.Key()+" / "+keys.Common.Cancel.Key())}, room, 1)
	case w.leaving:
		hints = ui.MutedStyle.Render("quitting once it's sent") + keySeparator + renderKeys([]key.Binding{keys.Hint("quit now", "ctrl+c")}, room, 1)
	case w.palette != nil, w.question() != "":
		// the palette and the question show their own keys
	case w.pending != "":
		// a pending sequence has no timeout, as in vim, so the footer shows what completes it
		pending := ui.AccentStyle.Render(w.pending) + ui.MutedStyle.Render(" pending") + keySeparator
		hints = pending + renderKeys(w.completions(w.pending), room-lipgloss.Width(pending), -1)
	case w.typing:
		// only keys that can't be text work while typing
		var bindings []key.Binding
		for _, binding := range w.keys() {
			if untypable(binding.Help().Key) {
				bindings = append(bindings, binding)
			}
		}

		hints = renderKeys(bindings, room, -1)
	default:
		// the way to every other action stays visible when the hints don't all fit
		tail := renderKeys([]key.Binding{keys.Bind("all", keys.Navigation.Palette), keys.Bind("help", keys.Navigation.Help)}, room, 2)
		if w.unknown != "" {
			hints = ansi.Truncate(w.unknown+ui.MutedStyle.Render(" does nothing here"), max(room-lipgloss.Width(tail)-lipgloss.Width(keySeparator), 0), "…")
		} else {
			hints = renderKeys(w.keys(), room-lipgloss.Width(tail)-lipgloss.Width(keySeparator), hintLimit)
		}

		if hints != "" {
			hints += keySeparator
		}
		hints += tail
	}

	if position != "" {
		hints = ui.Spread(hints, position, w.width-2)
	}

	return "\n" + ansi.Truncate(" "+hints, w.width, "")
}

// notification returns the sequence that shows text as a desktop notification. The text holds nicknames, so it loses
// control characters, which could end the sequence early.
func notification(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}

		return r
	}, text)

	seq := ansi.Notify("Friendly: " + text)
	if ui.InTmux() {
		return ansi.TmuxPassthrough(seq)
	}

	return seq
}

// windowTitle names the app in the terminal tab, with the number of unseen posts and activities.
func (w Wrapper) windowTitle() string {
	if n := w.model.News(); n > 0 {
		return fmt.Sprintf("(%d) friendly", n)
	}

	return "friendly"
}

func (w Wrapper) View() tea.View {
	defer logging.Recover()
	content, cursor := ui.TakeCursor(w.content())
	view := tea.NewView(content)
	view.Cursor = cursor
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	view.ReportFocus = true
	view.WindowTitle = w.windowTitle()
	if done, ok := w.model.Progress(); ok && w.progress {
		view.ProgressBar = tea.NewProgressBar(tea.ProgressBarDefault, int(done*100))
	}

	return view
}

// content renders the screen with the footer, or the note about the size when the terminal is too small.
func (w Wrapper) content() string {
	if w.tooSmall() {
		size := fmt.Sprintf("%dx%d, needs %dx%d", w.width, w.height, minWidth, minHeight)
		return lipgloss.Place(w.width, w.height, lipgloss.Center, lipgloss.Center,
			lipgloss.JoinVertical(lipgloss.Center, ui.BoldStyle.Render("terminal too small"), ui.MutedStyle.Render(size)))
	}

	footer := w.footer()
	height := w.height - lipgloss.Height(footer)
	content := w.model.View()
	if w.help {
		header := w.model.Header()
		content = header + "\n" + w.helpView(w.width, w.height-lipgloss.Height(header)-lipgloss.Height(footer))
	}

	content = ui.Clip(ui.SplitConjuncts(content), w.width, height)
	switch {
	case w.palette != nil:
		content = w.float(content, w.paletteView(), paletteTop)
	case w.question() != "":
		box := w.questionView()
		if w.choosing() {
			box = w.menuView()
		}

		content = w.float(content, box, w.questionTop(box))
	}

	return content + "\n" + footer
}

// float draws box over content from line top, in the middle of the screen. The cursor of the content goes away, since
// the box has the keys.
func (w Wrapper) float(content, box string, top int) string {
	content, _ = ui.TakeCursor(content)
	return ui.Overlay(content, ui.SplitConjuncts(box), max((w.width-lipgloss.Width(box))/2, 0), top)
}

// questionView renders what the current screen asks, with the keys that answer it on as many lines as they take.
func (w Wrapper) questionView() string {
	width := min(w.width-6, 60)
	lines := []string{lipgloss.NewStyle().Width(width).Render(w.question()), ""}
	for rest := w.keys(); len(rest) > 0; {
		n := 1
		for n < len(rest) && renderKeys(rest[:n+1], width, -1) != renderKeys(rest[:n], width, -1) {
			n++
		}

		lines = append(lines, renderKeys(rest[:n], width, -1))
		rest = rest[n:]
	}

	color := ui.ColorDanger
	if !w.quitting && w.model.Harmless() {
		color = ui.ColorPrimary
	}

	return ui.Box("", strings.Join(lines, "\n"), color)
}

// tooSmall reports whether the terminal is smaller than the layout fits.
func (w Wrapper) tooSmall() bool {
	return w.width > 0 && (w.width < minWidth || w.height < minHeight)
}
