package people

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
	"github.com/charmbracelet/x/ansi"
)

// refreshMsg asks people screen to reload people for the current user.
type refreshMsg struct{}

// Messages produced by key actions on the selected person.
type (
	connectMsg     struct{}
	skipMsg        struct{}
	filterMsg      struct{}
	filterDoneMsg  struct{}
	clearFilterMsg struct{}
	undoMsg        struct{}
)

// Messages of a skip on its way to the server.
type (
	// heldMsg reports that the time to undo skip id is over
	heldMsg struct{ id int }
	// skippedMsg reports that skip id finished, or failed with err
	skippedMsg struct {
		id  int
		err error
	}
)

// skip is a skipped person the server doesn't know about yet. The user can undo it while it is held.
type skip struct {
	id    int
	entry sdk.FeedEntry
	index int
	held  bool
}

// tookMsg reports a finished request for a person. notice says what it did.
type tookMsg struct{ notice string }

// failedMsg brings back the person at index whose request failed.
type failedMsg struct {
	index int
	entry sdk.FeedEntry
	err   error
}

// loadedMsg carries loaded people. The request wraps it into router.TargetMsg so it reaches this screen even after the user leaves.
type loadedMsg struct {
	entries []sdk.FeedEntry
	err     error
}

// Screen is a model of people screen.
type Screen struct {
	service *Service
	faces   *person.Faces
	user    *sdk.Authorization
	entries []sdk.FeedEntry
	// skips holds the skips on their way to the server, oldest first. nextSkip numbers the last one.
	skips    []skip
	nextSkip int

	content struct {
		status *ui.Status
		filter *ui.Filter
		list   *ui.List
		pane   *ui.Pane
	}

	width  int
	height int
}

// New creates new Screen from Service, which draws avatars with faces.
func New(service *Service, faces *person.Faces) Screen {
	result := Screen{
		service: service,
		faces:   faces,
	}

	result.content.status = ui.NewStatus()
	result.content.filter = ui.NewFilter()

	result.content.list = ui.NewList()
	result.content.pane = ui.NewPane()
	result.content.list.SetGap(1)
	result.content.list.Reset(result.items()...)

	return result
}

func (Screen) ID() screen.Type {
	return screen.TypePeople
}

func (s Screen) Init() tea.Cmd {
	return func() tea.Msg {
		return router.TargetMsg{Type: s.ID(), Inner: ui.SelectMsg{}}
	}
}

func (s Screen) load() tea.Cmd {
	if s.user == nil {
		return nil
	}

	s.content.status.Busy("loading")
	return func() tea.Msg {
		entries, err := s.service.get(s.user)
		return router.TargetMsg{Type: screen.TypePeople, Inner: loadedMsg{entries: entries, err: err}}
	}
}

// items builds list of people. A wide screen lists them in short, since the selected one shows beside the list.
func (s Screen) items() []ui.Component {
	left, _ := ui.Split(s.width)
	listed := s.listed()
	items := make([]ui.Component, len(listed))
	for i, index := range listed {
		if left > 0 {
			items[i] = ui.NewLabel(s.row(s.entries[index], left-4))
		} else {
			items[i] = ui.NewLabel(s.card(s.entries[index], ui.ReadingWidth(s.width)))
		}
	}

	return items
}

// listed returns indexes of entries that match the filter by nickname, description or interests.
func (s Screen) listed() []int {
	var listed []int
	for i, entry := range s.entries {
		details := entry.Details
		text := []string{details.Nickname.Value(), details.Description.Value()}
		for _, interest := range details.Interests.Value() {
			text = append(text, interest.Value())
		}

		if s.content.filter.Match(strings.Join(text, " ")) {
			listed = append(listed, i)
		}
	}

	return listed
}

func (s Screen) actions() []ui.Action {
	if s.content.filter.Typing() {
		return []ui.Action{
			{Key: keys.Bind("done", keys.Common.Confirm), Msg: filterDoneMsg{}},
			{Key: keys.Bind("clear", keys.Common.Cancel), Msg: clearFilterMsg{}},
		}
	}

	var actions []ui.Action
	if listed := s.listed(); len(listed) > 0 {
		desc := "connect"
		if s.entries[listed[s.content.list.Cursor()]].IsRequest {
			desc = "accept"
		}

		actions = append(actions,
			ui.Action{Key: keys.Bind(desc, keys.People.Connect), Msg: connectMsg{}},
			ui.Action{Key: keys.Bind("skip", keys.People.Skip), Msg: skipMsg{}})
		actions = append(actions, screen.PaneActions(s.width)...)
	}

	if s.undoable() {
		actions = append(actions, ui.Action{Key: keys.Bind("undo", keys.Common.Undo), Msg: undoMsg{}})
	}

	actions = append(actions,
		ui.Action{Key: keys.Bind("filter", keys.Common.Filter), Msg: filterMsg{}},
		ui.Action{Key: keys.Bind("refresh", keys.Common.Refresh), Msg: refreshMsg{}})
	if s.content.filter.Query() != "" {
		actions = append(actions, ui.Action{Key: keys.Bind("clear", keys.Common.Cancel), Msg: clearFilterMsg{}})
	}

	return actions
}

func (s Screen) Keys() []key.Binding {
	return ui.Keys(s.actions())
}

// Typing reports whether the filter takes typed text.
func (s Screen) Typing() bool {
	return s.content.filter.Typing()
}

// Position returns the selected item, counting from 1, and the number of items. The footer shows both.
func (s Screen) Position() (int, int) {
	return s.content.list.Cursor() + 1, s.content.list.Len()
}

func (s Screen) Status() *ui.Status {
	return s.content.status
}

func (s Screen) Update(msg tea.Msg) (screen.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.ActionMsg:
		if action := ui.Dispatch(s.actions(), msg); action != nil {
			return s, screen.Send(action)
		}
	case tea.WindowSizeMsg:
		s.width = msg.Width
		s.height = msg.Height
		s.content.list.Set(s.items()...)
		return s, nil
	case screen.FacesMsg:
		s.content.list.Set(s.items()...)
		return s, nil
	case loadedMsg:
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		s.content.status.Set("")
		// the server still lists people while their skip waits
		s.entries = slices.DeleteFunc(msg.entries, func(entry sdk.FeedEntry) bool {
			return slices.ContainsFunc(s.skips, func(skip skip) bool { return skip.entry.Details.Id == entry.Details.Id })
		})
		s.content.list.Reset(s.items()...)
		return s, nil
	case auth.LogoutMsg:
		var sending tea.Cmd
		if !msg.Expired {
			sending = s.flush()
		}

		s.user, s.entries, s.skips = nil, nil, nil
		s.content.status.Set("")
		s.content.filter.Clear()
		s.content.list.Reset(s.items()...)
		return s, sending
	case auth.LoginMsg:
		s.user = msg.User
		return s, s.load()
	case screen.PaneMsg:
		s.content.pane.Update(ui.ScrollMsg{Direction: msg.Direction})
		return s, nil
	case refreshMsg:
		return s, s.load()
	case filterMsg:
		s.content.filter.Start()
		return s, nil
	case filterDoneMsg:
		s.content.filter.Stop()
		return s, nil
	case clearFilterMsg:
		s.content.filter.Stop()
		s.content.filter.Clear()
		s.content.list.Reset(s.items()...)
		return s, nil
	case connectMsg:
		notice := "request sent to %s"
		if s.entries[s.listed()[s.content.list.Cursor()]].IsRequest {
			notice = "accepted %s"
		}

		return s.connect(notice)
	case skipMsg:
		earlier := s.flush()
		entry, index := s.remove()
		s.nextSkip++
		id := s.nextSkip
		s.skips = append(s.skips, skip{id: id, entry: entry, index: index, held: true})
		return s, tea.Batch(earlier,
			s.content.status.Notice("skipped "+entry.Details.Nickname.Value()+screen.UndoHint()),
			tea.Tick(ui.NoticeTime, func(time.Time) tea.Msg {
				return router.TargetMsg{Type: screen.TypePeople, Inner: heldMsg{id: id}}
			}))
	case undoMsg:
		if !s.undoable() {
			return s, nil
		}

		last := s.skips[len(s.skips)-1]
		s.skips = s.skips[:len(s.skips)-1]
		s.content.status.Set("")
		s.putBack(last.entry, last.index)
		if i := slices.Index(s.listed(), min(last.index, len(s.entries)-1)); i >= 0 {
			s.content.list.Select(i)
		}

		return s, nil
	case heldMsg:
		return s, s.send(msg.id)
	case screen.FlushMsg:
		return s, s.flush()
	case skippedMsg:
		// a logout may have dropped it
		i := slices.IndexFunc(s.skips, func(skip skip) bool { return skip.id == msg.id })
		if i < 0 {
			return s, nil
		}

		done := s.skips[i]
		s.skips = slices.Delete(s.skips, i, i+1)
		if msg.err != nil {
			s.putBack(done.entry, done.index)
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
		}

		return s, tea.Batch(screen.Send(screen.SentMsg{From: screen.TypePeople, Err: msg.err}), checkActivity())
	case tookMsg:
		// like the web, check activity, since answering a friend request marks it read
		return s, tea.Batch(s.content.status.Notice(msg.notice), checkActivity())
	case failedMsg:
		s.putBack(msg.entry, msg.index)
		s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
		return s, nil
	}

	// typing the filter narrows the list as the query changes
	if s.content.filter.Typing() {
		changed, cmd := s.content.filter.Update(msg)
		if changed {
			s.content.list.Reset(s.items()...)
		}

		return s, cmd
	}

	if screen.OverPane(msg, s.width) {
		s.content.pane.Update(msg)
		return s, nil
	}

	_, cmd := s.content.list.Update(msg)
	return s, cmd
}

// checkActivity asks activity to check for news, since answering a friend request marks it read, like on the web.
func checkActivity() tea.Cmd {
	return screen.Send(router.TargetMsg{Type: screen.TypeActivity, Inner: screen.PollMsg{}})
}

// remove takes the selected person off the list and returns them with their place.
func (s *Screen) remove() (sdk.FeedEntry, int) {
	index := s.listed()[s.content.list.Cursor()]
	entry := s.entries[index]
	s.entries = slices.Delete(s.entries, index, index+1)
	s.content.list.Set(s.items()...)
	return entry, index
}

// putBack returns entry to its place.
func (s *Screen) putBack(entry sdk.FeedEntry, index int) {
	s.entries = slices.Insert(s.entries, min(index, len(s.entries)), entry)
	s.content.list.Set(s.items()...)
}

// send sends the skip id, unless it was sent or undone already.
func (s *Screen) send(id int) tea.Cmd {
	i := slices.IndexFunc(s.skips, func(skip skip) bool { return skip.id == id && skip.held })
	if i < 0 {
		return nil
	}

	s.skips[i].held = false
	user, details := s.user, s.skips[i].entry.Details
	return func() tea.Msg {
		err := s.service.skip(user, details)
		return router.TargetMsg{Type: screen.TypePeople, Inner: skippedMsg{id: id, err: err}}
	}
}

// flush sends the held skips without waiting longer.
func (s *Screen) flush() tea.Cmd {
	var cmds []tea.Cmd
	for _, skip := range s.skips {
		cmds = append(cmds, s.send(skip.id))
	}

	return tea.Batch(cmds...)
}

// Sending reports whether the server doesn't know about a skip yet.
func (s Screen) Sending() bool {
	return len(s.skips) > 0
}

// undoable reports whether the user can take back the last skip.
func (s Screen) undoable() bool {
	return len(s.skips) > 0 && s.skips[len(s.skips)-1].held
}

// connect removes the selected person right away and sends them a friend request, or accepts theirs. A failed request
// brings them back. A finished one shows notice, with their nickname in place of %s.
func (s Screen) connect(notice string) (screen.Model, tea.Cmd) {
	entry, index := s.remove()
	s.content.status.Set("")

	user := s.user
	return s, func() tea.Msg {
		if err := s.service.connect(user, entry.Details); err != nil {
			return router.TargetMsg{Type: screen.TypePeople, Inner: failedMsg{index: index, entry: entry, err: err}}
		}

		return router.TargetMsg{Type: screen.TypePeople, Inner: tookMsg{notice: fmt.Sprintf(notice, entry.Details.Nickname.Value())}}
	}
}

func (s Screen) View() string {
	switch {
	case s.user == nil:
		return ui.MutedStyle.Render("log in to see people")
	case len(s.entries) == 0 && s.content.status.Value() == "":
		return ui.Empty(s.width, s.height, "you're all caught up", keys.Common.Refresh.Key(), "to check again")
	case len(s.entries) == 0:
		return ""
	}

	left, _ := ui.Split(s.width)
	var top []string
	if filter := s.content.filter.View(ui.ListWidth(s.width)); filter != "" {
		top = append(top, filter)
	}

	if s.content.filter.Query() != "" && len(s.listed()) == 0 {
		top = append(top, "  "+ui.MutedStyle.Render("nobody matches"))
	}

	head := ""
	if len(top) > 0 {
		head = strings.Join(top, "\n\n") + "\n\n"
	}

	// the list starts below the filter and the blank line after it
	above := strings.Count(head, "\n")
	s.content.list.SetHeight(max(s.height-above, 3))
	s.content.list.SetTop(above)
	// cards mark the selection without a background, which would hide their chips
	s.content.list.SetWidth(left)
	view := head + s.content.list.View()
	if left == 0 {
		return view
	}

	reading := ""
	if listed := s.listed(); len(listed) > 0 {
		entry := s.entries[listed[s.content.list.Cursor()]]
		reading = "  " + strings.ReplaceAll(s.card(entry, ui.ReadingWidth(s.width)), "\n", "\n  ")
		reading = s.content.pane.View(entry.Details.Id, reading, s.height)
	}

	return ui.Columns(view, reading, left, s.height)
}

// row renders a person in short: the nickname and why they are listed.
func (s Screen) row(entry sdk.FeedEntry, width int) string {
	details := entry.Details
	note := ui.Emojize(details.Description.Value())
	if len(entry.CommonFriends) > 0 {
		note = person.Common(entry.CommonFriends)
	}

	if entry.IsRequest {
		note = "wants to be friends"
	}

	note = strings.ReplaceAll(note, "\n", " ")
	return s.faces.Beside(&details, ui.BoldStyle.Render(ansi.Truncate(details.Nickname.Value(), width-person.Gutter, "…"))+
		"\n"+ui.MutedStyle.Render(ansi.Truncate(note, width-person.Gutter, "…")))
}

// card renders the profile of a person wrapped to width.
func (s Screen) card(entry sdk.FeedEntry, width int) string {
	why := ""
	switch {
	case entry.IsRequest:
		why = ui.AccentStyle.Render("wants to be friends")
	case entry.IsExtendedNetwork:
		why = ui.MutedStyle.Render("from your extended network")
	}

	return s.faces.Card(entry.Details, width, why, ui.MutedStyle.Render(person.Common(entry.CommonFriends)))
}
