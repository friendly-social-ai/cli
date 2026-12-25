package activity

import (
	"fmt"
	"log/slog"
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
	"git.getfriend.ly/ai/cli/internal/screen/community"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
	"github.com/charmbracelet/x/ansi"
)

// Messages of the screen.
type (
	refreshMsg struct{}
	moreMsg    struct{}
	openMsg    struct{ index int }
	readAllMsg struct{}
	// nextUnreadMsg selects the next unread activity after the cursor. Past the last one it starts again from the top.
	nextUnreadMsg struct{}
	// loadedMsg carries a page of activity. For the first page it also tells whether an unseen activity is waiting.
	// Requests wrap it into router.TargetMsg so it reaches this screen anywhere.
	loadedMsg struct {
		page   *sdk.Cursor[sdk.Activity]
		append bool
		unseen bool
		err    error
	}
	// polledMsg carries the first page of activity checked in the background, and whether an unseen activity is waiting
	polledMsg struct {
		page   *sdk.Cursor[sdk.Activity]
		unseen bool
	}
	// restedMsg reports that the cursor rested on an activity about post
	restedMsg struct{ post sdk.CommunityPost }
	// threadMsg carries the thread around the post of an activity, for the pane beside the list
	threadMsg struct{ details *sdk.CommunityPostDetails }
)

// Screen is a model of activity screen, which lists replies to user's posts and to threads user subscribes to. It
// also lists friend requests.
type Screen struct {
	service  *Service
	faces    *person.Faces
	markdown *ui.Markdown
	user     *sdk.Authorization

	// activities lists the ones that arrived unread, then the rest. unread is the number of the first group. An
	// activity keeps its place after the user reads it, until the next refresh, so nothing moves under the cursor.
	activities  []sdk.Activity
	unread      int
	next        *sdk.CursorId
	loadingMore bool
	// threads holds the loaded threads by their post, until the next refresh
	threads map[sdk.CommunityPostId]*sdk.CommunityPostDetails

	// shown tells that the screen is the current one. unseen tells that an unread activity arrived since the last
	// acknowledge. The tab shows it as a dot.
	shown  bool
	unseen bool
	// arrived counts the unread activities that came since the user last looked
	arrived int

	content struct {
		status *ui.Status
		list   *ui.List
		pane   *ui.Pane
	}

	width  int
	height int
}

// New creates new Screen from Service, which draws avatars with faces.
func New(service *Service, faces *person.Faces) Screen {
	result := Screen{
		service:  service,
		faces:    faces,
		markdown: ui.NewMarkdown(),
		threads:  make(map[sdk.CommunityPostId]*sdk.CommunityPostDetails),
	}

	result.content.status = ui.NewStatus()
	result.content.list = ui.NewList()
	result.content.pane = ui.NewPane()
	result.content.list.SetGap(1)

	return result
}

func (Screen) ID() screen.Type {
	return screen.TypeActivity
}

func (Screen) Init() tea.Cmd {
	return nil
}

func (s Screen) actions() []ui.Action {
	var actions []ui.Action
	if len(s.activities) > 0 {
		actions = append(actions, ui.Action{Key: keys.Bind("open", keys.Navigation.Open)})
	}

	if s.unreadCount() > 0 {
		actions = append(actions,
			ui.Action{Key: keys.Bind("next unread", keys.Activity.NextUnread), Msg: nextUnreadMsg{}},
			ui.Action{Key: keys.Bind("mark all read", keys.Activity.ReadAll), Msg: readAllMsg{}})
	}

	if len(s.activities) > 0 {
		actions = append(actions, screen.PaneActions(s.width)...)
	}

	return append(actions, ui.Action{Key: keys.Bind("refresh", keys.Common.Refresh), Msg: refreshMsg{}})
}

func (s Screen) Keys() []key.Binding {
	return ui.Keys(s.actions())
}

// Position returns the selected item, counting from 1, and the number of items. The footer shows both.
func (s Screen) Position() (int, int) {
	return s.content.list.Cursor() + 1, s.content.list.Len()
}

func (s Screen) Status() *ui.Status {
	return s.content.status
}

func (s Screen) load(cursor *sdk.CursorId) tea.Cmd {
	if s.user == nil {
		return nil
	}

	if cursor == nil {
		s.content.status.Busy("loading")
	}

	user := s.user
	return func() tea.Msg {
		page, err := s.service.list(user, cursor)
		unseen := err == nil && cursor == nil && s.checkUnseen(user)
		return router.TargetMsg{Type: screen.TypeActivity, Inner: loadedMsg{page: page, append: cursor != nil, unseen: unseen, err: err}}
	}
}

// poll fetches the first page of activity without showing a status. On failure it logs and tries again at the next refresh.
func (s Screen) poll() tea.Cmd {
	if s.user == nil {
		return nil
	}

	user := s.user
	return func() tea.Msg {
		page, err := s.service.list(user, nil)
		if err != nil {
			slog.Error("failed to poll activity", "err", err)
			return nil
		}

		return router.TargetMsg{Type: screen.TypeActivity, Inner: polledMsg{page: page, unseen: s.checkUnseen(user)}}
	}
}

// checkUnseen reports whether user has an unseen activity. On failure it logs and reports none, and the next refresh
// checks again.
func (s Screen) checkUnseen(user *sdk.Authorization) bool {
	unseen, err := s.service.unseen(user)
	if err != nil {
		slog.Error("failed to check unseen activity", "err", err)
	}

	return unseen
}

// notice shows the dot for an unseen activity, or acknowledges it right away while the screen is the current one.
func (s *Screen) notice(unseen bool) tea.Cmd {
	s.unseen = unseen && !s.shown
	if unseen && s.shown {
		return s.acknowledge()
	}

	return nil
}

// notify sends a notification for the unread activities in fresh, unless the user is looking at the list.
func (s *Screen) notify(fresh []sdk.Activity) tea.Cmd {
	if s.shown {
		return nil
	}

	first, count := "", 0
	for _, activity := range fresh {
		who, what := describe(activity)
		if activity.IsRead || what == "" {
			continue
		}

		if count == 0 {
			first = what
			if activity.Type != "indirect_replies" {
				first = who.Nickname.Value() + " " + what
			}
		}

		count++
	}

	s.arrived += count
	switch count {
	case 0:
		return nil
	case 1:
		return screen.Send(screen.NotifyMsg{Text: first})
	}

	return screen.Send(screen.NotifyMsg{Text: fmt.Sprintf("%s, and %d more", first, count-1)})
}

// acknowledge marks the unseen activity as seen. Like a failed read, a failed acknowledge is ignored, and the dot
// comes back at the next refresh.
func (s Screen) acknowledge() tea.Cmd {
	user := s.user
	return func() tea.Msg {
		_ = s.service.acknowledge(user)
		return nil
	}
}

// unreadCount returns number of unread activities.
func (s Screen) unreadCount() int {
	count := 0
	for _, activity := range s.activities {
		if !activity.IsRead {
			count++
		}
	}

	return count
}

// News returns the number of unseen activities, at least 1 when the server says there are some.
func (s Screen) News() int {
	if !s.unseen {
		return 0
	}

	return max(s.arrived, 1)
}

// Badge returns a dot for the tab when an unseen activity is waiting, like the web.
func (s Screen) Badge() string {
	if s.unseen {
		return "●"
	}

	return ""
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
		s.refresh()
		return s, s.peek()
	case auth.LoginMsg:
		s.user = msg.User
		return s, s.load(nil)
	case auth.LogoutMsg:
		s.user, s.activities, s.unread, s.next, s.unseen, s.arrived = nil, nil, 0, nil, false, 0
		clear(s.threads)
		s.content.status.Set("")
		s.content.list.Reset(s.items()...)
		return s, nil
	case screen.PaneMsg:
		s.content.pane.Update(ui.ScrollMsg{Direction: msg.Direction})
		return s, nil
	case refreshMsg:
		return s, s.load(nil)
	case restedMsg:
		if i := s.content.list.Cursor(); s.user == nil || i >= len(s.activities) || s.activities[i].Post == nil ||
			target(s.activities[i]).Id != msg.post.Id {
			return s, nil
		}

		return s, s.loadThread(msg.post)
	case threadMsg:
		s.threads[msg.details.Post.Id] = msg.details
		return s, nil
	case screen.MinuteMsg, screen.FacesMsg:
		s.refresh()
		return s, nil
	case screen.PollMsg:
		return s, s.poll()
	case screen.ShownMsg:
		s.shown, s.arrived = true, 0
		return s, s.notice(s.unseen)
	case screen.HiddenMsg:
		s.shown = false
		return s, nil
	case polledMsg:
		cmd := s.notice(msg.unseen)

		// the backend marks some activities read on its own, like a friend request answered from a profile
		read := make(map[sdk.ActivityId]bool, len(msg.page.Data))
		for _, activity := range msg.page.Data {
			if activity.IsRead {
				read[activity.Id] = true
			}
		}

		// new activities go on top and the cursor stays on the same one
		known := make(map[sdk.ActivityId]bool, len(s.activities))
		changed := false
		for i, activity := range s.activities {
			known[activity.Id] = true
			if read[activity.Id] && !activity.IsRead {
				s.activities[i].IsRead, changed = true, true
			}
		}

		var fresh []sdk.Activity
		for _, activity := range msg.page.Data {
			if !known[activity.Id] {
				fresh = append(fresh, activity)
			}
		}

		// don't count what the user saw on another device
		if msg.unseen {
			cmd = tea.Batch(cmd, s.notify(fresh))
		}

		if len(fresh) == 0 {
			if changed {
				s.refresh()
			}

			return s, cmd
		}

		cursor, scroll := s.content.list.Position()
		s.activities = append(fresh, s.activities...)
		s.unread += len(fresh)
		s.refresh()
		s.content.list.SetPosition(cursor+len(fresh), scroll)
		return s, cmd
	case moreMsg:
		if s.loadingMore || s.next == nil {
			return s, nil
		}

		s.loadingMore = true
		return s, s.load(s.next)
	case loadedMsg:
		s.loadingMore = false
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		s.next = msg.page.NextId
		var cmd tea.Cmd
		if msg.append {
			s.activities = append(s.activities, msg.page.Data...)
			s.refresh()
		} else {
			read := func(activity sdk.Activity) bool { return activity.IsRead }
			unread := slices.DeleteFunc(slices.Clone(msg.page.Data), read)
			earlier := slices.DeleteFunc(slices.Clone(msg.page.Data), func(activity sdk.Activity) bool { return !read(activity) })
			s.activities, s.unread = append(unread, earlier...), len(unread)
			s.content.list.Reset()
			s.refresh()
			clear(s.threads)
			cmd = tea.Batch(s.notice(msg.unseen), s.peek())
		}

		s.content.status.Set("")
		return s, cmd
	case nextUnreadMsg:
		cursor := s.content.list.Cursor()
		for i := 1; i <= len(s.activities); i++ {
			if j := (cursor + i) % len(s.activities); !s.activities[j].IsRead {
				s.content.list.Select(j)
				break
			}
		}

		return s, s.peek()
	case readAllMsg:
		for i := range s.activities {
			s.activities[i].IsRead = true
		}

		s.refresh()
		user := s.user
		// failed reads are ignored, as when opening one
		return s, func() tea.Msg {
			_ = s.service.readAll(user)
			return nil
		}
	case openMsg:
		activity := &s.activities[msg.index]
		var to screen.Type
		var open tea.Msg
		if activity.From != nil {
			// a friend request opens the profile of its sender, like the web
			to, open = screen.TypeUser, screen.OpenUserMsg{Person: *activity.From, From: screen.TypeActivity}
		} else {
			to, open = screen.TypeCommunity, community.OpenMsg{Post: target(*activity), From: screen.TypeActivity}
		}

		// the target opens before the screen changes, so its previous view never shows
		cmds := []tea.Cmd{tea.Sequence(
			screen.Send(router.TargetMsg{Type: to, Inner: open}),
			screen.Send(screen.ChangeMsg{NewType: to}),
		)}

		// like the web, opening marks it read right away, and a failed read is ignored like a missed notification
		if !activity.IsRead {
			activity.IsRead = true
			s.refresh()
			user, id := s.user, activity.Id
			cmds = append(cmds, func() tea.Msg {
				_ = s.service.read(user, id)
				return nil
			})
		}

		return s, tea.Batch(cmds...)
	}

	if screen.OverPane(msg, s.width) {
		s.content.pane.Update(msg)
		return s, nil
	}

	_, cmd := s.content.list.Update(msg)
	if ui.Moves(msg) {
		cmd = tea.Batch(cmd, s.peek())
	}

	// load the next page when the cursor gets close to the end, or the wheel scrolls the end on screen
	if ui.Moves(msg) && (s.content.list.Cursor() >= s.content.list.Len()-3 || s.content.list.AtEnd()) {
		model, more := s.Update(moreMsg{})
		return model, tea.Batch(cmd, more)
	}

	return s, cmd
}

// target returns the post that activity opens. New replies under a post open at their common denominator, like the web.
func target(activity sdk.Activity) sdk.CommunityPost {
	if activity.CommonDenominator != nil {
		return *activity.CommonDenominator
	}

	return *activity.Post
}

// peek loads the thread around the selected activity on a wide screen, once the cursor rests on it.
func (s Screen) peek() tea.Cmd {
	left, _ := ui.Split(s.width)
	i := s.content.list.Cursor()
	if left == 0 || i >= len(s.activities) || s.activities[i].Post == nil {
		return nil
	}

	post := target(s.activities[i])
	if _, ok := s.threads[post.Id]; ok {
		return nil
	}

	return tea.Tick(screen.RestTime, func(time.Time) tea.Msg {
		return router.TargetMsg{Type: screen.TypeActivity, Inner: restedMsg{post: post}}
	})
}

// loadThread loads the thread around post. On failure it only logs the error, and the post shows alone. Loading it
// doesn't mark anything read.
func (s Screen) loadThread(post sdk.CommunityPost) tea.Cmd {
	user := s.user
	return func() tea.Msg {
		details, err := s.service.details(user, post.Descriptor())
		if err != nil {
			slog.Error("failed to preview thread", "err", err)
			return nil
		}

		return router.TargetMsg{Type: screen.TypeActivity, Inner: threadMsg{details: details}}
	}
}

// day names the group of an activity that isn't new, like the web.
func day(t time.Time) string {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch {
	case !t.Before(today):
		return "today"
	case !t.Before(today.AddDate(0, 0, -1)):
		return "yesterday"
	}

	return "older"
}

// refresh rebuilds the list with a heading over the new activities and one over each day of the others.
func (s Screen) refresh() {
	headings := make(map[int]string)
	if s.unread > 0 {
		headings[0] = ui.AccentStyle.Render("new")
	}

	last := ""
	for i := s.unread; i < len(s.activities); i++ {
		if name := day(s.activities[i].Instant); name != last {
			headings[i], last = ui.MutedStyle.Render(name), name
		}
	}

	s.content.list.SetHeadings(headings)
	s.content.list.Set(s.items()...)
}

// items builds list of activities, unread ones marked with a dot.
func (s Screen) items() []ui.Component {
	width := ui.ListWidth(s.width) - person.Gutter
	items := make([]ui.Component, len(s.activities))
	for i, activity := range s.activities {
		who, what := describe(activity)
		if what == "" {
			items[i] = ui.NewLabel(ui.MutedStyle.Render("unsupported activity"))
			continue
		}

		title := what
		if activity.Type != "indirect_replies" {
			title = ui.BoldStyle.Render(who.Nickname.Value()) + ui.Frozen(who.IsFrozen) + " " + what
		}

		if !activity.IsRead {
			title += ui.AccentStyle.Render(" ●")
		}

		title = ui.Spread(title, ui.MutedStyle.Render(community.Age(activity.Instant)), width)

		// a friend request has no post, so it shows what they write about themselves
		if activity.From == nil {
			title += "\n" + ui.MutedStyle.Render(ansi.Truncate(community.FirstLine(*activity.Post), width, "…"))
		} else {
			about, _, _ := strings.Cut(activity.From.Description.Value(), "\n")
			title += "\n" + ui.MutedStyle.Render(ansi.Truncate(ui.Emojize(about), width, "…"))
		}

		items[i] = ui.NewButton(s.faces.Beside(who, title), screen.Send(openMsg{index: i}))
	}

	return items
}

// describe returns who caused activity and what they did. what is empty for an activity the app doesn't know. who is
// nil when the author of a post deleted it.
func describe(activity sdk.Activity) (who *sdk.UserDetails, what string) {
	if activity.Post != nil {
		who = activity.Post.Owner
	}

	switch {
	case activity.Type == "new_request" && activity.From != nil:
		if activity.IsMutual {
			return activity.From, "is your friend now"
		}

		return activity.From, "wants to be friends"
	case activity.Type == "new_reply" && who != nil:
		return who, "replied"
	case activity.Type == "mention" && who != nil:
		if activity.Post.Private {
			return who, "mentioned you privately"
		}

		return who, "mentioned you"
	case activity.Type == "indirect_replies" && activity.Post != nil:
		return who, "new replies in a thread"
	}

	return nil, ""
}

// reading renders the selected activity in full, for the pane beside the list.
func (s Screen) reading() string {
	i := s.content.list.Cursor()
	if i >= len(s.activities) {
		return ""
	}

	width := ui.ReadingWidth(s.width)
	activity := s.activities[i]
	view := ""
	switch {
	case activity.From != nil:
		view = s.faces.Card(*activity.From, width)
	case activity.Post != nil:
		post := target(activity)
		view = community.Reading(s.faces, s.markdown, post, s.threads[post.Id], width)
	}

	return s.content.pane.View(activity.Id, "  "+strings.ReplaceAll(view, "\n", "\n  "), s.height)
}

func (s Screen) View() string {
	switch {
	case s.user == nil:
		return ui.MutedStyle.Render("log in to see activity")
	case len(s.activities) == 0 && s.content.status.Value() == "":
		return ui.Empty(s.width, s.height, "no activity yet", keys.Common.Refresh.Key(), "to refresh")
	case len(s.activities) == 0:
		return ""
	}

	s.content.list.SetHeight(s.height)
	left, _ := ui.Split(s.width)
	if left == 0 {
		s.content.list.SetWidth(s.width)
		return s.content.list.View()
	}

	s.content.list.SetWidth(left)
	return ui.Columns(s.content.list.View(), s.reading(), left, s.height)
}
