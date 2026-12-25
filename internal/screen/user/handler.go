package user

import (
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/browser"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	"git.getfriend.ly/ai/cli/internal/screen/community"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// Messages produced by key actions of the screen.
type (
	connectMsg      struct{}
	removeMsg       struct{}
	cancelRemoveMsg struct{}
	openSocialMsg   struct{}
	backMsg         struct{}
	moreMsg         struct{}
	openPostMsg     struct{ index int }
	// loadedMsg carries the profile of person and the first page of their posts, which is nil unless they are friends.
	// The request wraps it into router.TargetMsg so it reaches this screen. notice tells what a finished request did.
	loadedMsg struct {
		person  sdk.UserId
		profile *sdk.UserProfile
		posts   *sdk.Cursor[sdk.CommunityPost]
		err     error
		notice  string
	}
	// postsMsg carries the next page of posts of person
	postsMsg struct {
		person sdk.UserId
		page   *sdk.Cursor[sdk.CommunityPost]
		err    error
	}
)

// Screen is a model of user screen, which shows the profile of another user.
type Screen struct {
	service *Service
	faces   *person.Faces
	user    *sdk.Authorization

	person  sdk.UserDetails
	profile *sdk.UserProfile
	from    screen.Type

	posts       []sdk.CommunityPost
	next        *sdk.CursorId
	loadingMore bool

	// confirmRemove asks to press the key again before ending the friendship
	confirmRemove bool
	// sending hides connect and remove while one of them runs
	sending bool

	content struct {
		status *ui.Status
		posts  *ui.List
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
	result.content.posts = ui.NewList()
	result.content.posts.SetGap(1)
	return result
}

func (Screen) ID() screen.Type {
	return screen.TypeUser
}

func (Screen) Init() tea.Cmd {
	return nil
}

func (s Screen) actions() []ui.Action {
	back := ui.Action{Key: keys.Bind("back", keys.Navigation.Back, keys.Common.Cancel), Msg: backMsg{}}
	if s.confirmRemove {
		return []ui.Action{
			{Key: keys.Bind("remove", keys.User.Remove), Msg: removeMsg{}},
			{Key: keys.Bind("keep", keys.Common.Cancel), Msg: cancelRemoveMsg{}},
		}
	}

	if s.profile == nil {
		return []ui.Action{back}
	}

	var actions []ui.Action
	if len(s.posts) > 0 {
		actions = append(actions, ui.Action{Key: keys.Bind("read", keys.Navigation.Open)})
	}

	actions = append(actions, back)
	if !s.sending {
		switch s.profile.User.Friendship {
		case sdk.FriendshipFriends:
			actions = append(actions, ui.Action{Key: keys.Bind("remove friend", keys.User.Remove), Msg: removeMsg{}})
		case sdk.FriendshipIncomingRequest:
			actions = append(actions, ui.Action{Key: keys.Bind("accept", keys.User.Connect), Msg: connectMsg{}})
		case sdk.FriendshipOutgoingRequest:
		default:
			actions = append(actions, ui.Action{Key: keys.Bind("connect", keys.User.Connect), Msg: connectMsg{}})
		}
	}

	if s.profile.User.SocialLink.Value() != "" {
		actions = append(actions, ui.Action{Key: keys.Bind("open social link", keys.User.OpenSocial), Msg: openSocialMsg{}})
	}

	return actions
}

func (s Screen) Keys() []key.Binding {
	return ui.Keys(s.actions())
}

// Question returns what the screen asks to confirm, or "".
func (s Screen) Question() string {
	if !s.confirmRemove {
		return ""
	}

	return "Remove " + s.person.Nickname.Value() + " from friends?"
}

// Context names the person, for the help panel title.
func (s Screen) Context() string {
	return s.person.Nickname.Value()
}

// Position returns the selected post, counting from 1, and the number of posts. The footer shows both.
func (s Screen) Position() (int, int) {
	return s.content.posts.Cursor() + 1, s.content.posts.Len()
}

func (s Screen) load() tea.Cmd {
	user, person := s.user, s.person
	s.content.status.Busy("loading")
	return func() tea.Msg {
		return router.TargetMsg{Type: screen.TypeUser, Inner: s.fetch(user, person, "")}
	}
}

// fetch loads the profile of person and, when they are friends, the first page of their posts. The backend answers 404
// for posts of anyone else.
func (s Screen) fetch(user *sdk.Authorization, person sdk.UserDetails, notice string) loadedMsg {
	profile, err := s.service.get(user, person)
	if err != nil || profile.User.Friendship != sdk.FriendshipFriends {
		return loadedMsg{person: person.Id, profile: profile, err: err, notice: notice}
	}

	posts, err := s.service.posts(user, person, nil)
	return loadedMsg{person: person.Id, profile: profile, posts: posts, err: err, notice: notice}
}

func (s Screen) loadMore() tea.Cmd {
	user, person, next := s.user, s.person, s.next
	return func() tea.Msg {
		page, err := s.service.posts(user, person, next)
		return router.TargetMsg{Type: screen.TypeUser, Inner: postsMsg{person: person.Id, page: page, err: err}}
	}
}

// request runs fn for the shown person, then reloads the profile to show the new friendship and shows notice. Like the
// web, it then checks activity, since answering a friend request marks it read.
func (s Screen) request(status, notice string, fn func(*sdk.Authorization, sdk.UserDetails) error) tea.Cmd {
	user, person := s.user, s.person
	s.content.status.Busy(status)
	return func() tea.Msg {
		if err := fn(user, person); err != nil {
			return router.TargetMsg{Type: screen.TypeUser, Inner: loadedMsg{person: person.Id, err: err}}
		}

		return tea.BatchMsg{
			screen.Send(router.TargetMsg{Type: screen.TypeUser, Inner: s.fetch(user, person, notice)}),
			screen.Send(router.TargetMsg{Type: screen.TypeActivity, Inner: screen.PollMsg{}}),
		}
	}
}

func (s Screen) Update(msg tea.Msg) (screen.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.ActionMsg:
		action := ui.Dispatch(s.actions(), msg)
		// any other key drops pending remove confirmation
		if _, ok := action.(removeMsg); !ok {
			s.confirmRemove = false
		}

		if action != nil {
			return s, screen.Send(action)
		}
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
		s.content.posts.Set(s.postItems()...)
		return s, nil
	case screen.MinuteMsg, screen.FacesMsg:
		s.content.posts.Set(s.postItems()...)
		return s, nil
	case auth.LoginMsg:
		s.user = msg.User
	case auth.LogoutMsg:
		s.user, s.profile, s.confirmRemove = nil, nil, false
		s.setPosts(nil)
		s.content.status.Set("")
	case screen.OpenUserMsg:
		// a person opened from the profile of another returns to where that one was opened
		if msg.From != screen.TypeUser {
			s.from = msg.From
		}

		s.person, s.profile, s.confirmRemove, s.sending = msg.Person, nil, false, false
		s.setPosts(nil)
		return s, s.load()
	case loadedMsg:
		// drop a response for a person left before it arrived
		if msg.person != s.person.Id {
			return s, nil
		}

		s.sending = false
		// a profile that loaded stays even when its posts failed
		if msg.profile != nil {
			s.profile = msg.profile
			s.setPosts(msg.posts)
		}

		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		s.content.status.Set("")
		if msg.notice != "" {
			return s, s.content.status.Notice(msg.notice)
		}
	case connectMsg:
		notice := "request sent"
		if s.profile.User.Friendship == sdk.FriendshipIncomingRequest {
			notice = "accepted"
		}

		s.sending = true
		return s, s.request("sending request", notice, s.service.connect)
	case removeMsg:
		if !s.confirmRemove {
			s.confirmRemove = true
			return s, nil
		}

		s.confirmRemove, s.sending = false, true
		return s, s.request("removing", "removed from friends", s.service.remove)
	case cancelRemoveMsg:
		s.confirmRemove = false
	case openSocialMsg:
		link, person := s.profile.User.SocialLink.Value(), s.person.Id
		return s, func() tea.Msg {
			if err := browser.Open(link); err != nil {
				return router.TargetMsg{Type: screen.TypeUser, Inner: loadedMsg{person: person, err: err}}
			}

			return nil
		}
	case moreMsg:
		if s.loadingMore || s.next == nil {
			return s, nil
		}

		s.loadingMore = true
		return s, s.loadMore()
	case postsMsg:
		if msg.person != s.person.Id {
			return s, nil
		}

		s.loadingMore = false
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		s.posts, s.next = append(s.posts, msg.page.Data...), msg.page.NextId
		s.content.posts.Set(s.postItems()...)
		return s, nil
	case openPostMsg:
		// the post opens before the screen changes, so its previous view never shows
		return s, tea.Sequence(
			screen.Send(router.TargetMsg{Type: screen.TypeCommunity, Inner: community.OpenMsg{Post: s.posts[msg.index], From: screen.TypeUser}}),
			screen.Send(screen.ChangeMsg{NewType: screen.TypeCommunity}),
		)
	case backMsg:
		return s, screen.Send(screen.ChangeMsg{NewType: s.from})
	}

	_, cmd := s.content.posts.Update(msg)

	// load the next page when the cursor gets close to the end, or the wheel scrolls the end on screen
	if ui.Moves(msg) && (s.content.posts.Cursor() >= s.content.posts.Len()-3 || s.content.posts.AtEnd()) {
		model, more := s.Update(moreMsg{})
		return model, tea.Batch(cmd, more)
	}

	return s, cmd
}

// setPosts shows the first page of posts, or none when page is nil.
func (s *Screen) setPosts(page *sdk.Cursor[sdk.CommunityPost]) {
	s.posts, s.next, s.loadingMore = nil, nil, false
	if page != nil {
		s.posts, s.next = page.Data, page.NextId
	}

	s.content.posts.Reset(s.postItems()...)
}

// postsWidth returns the width of the posts, in the right pane of a wide screen.
func (s Screen) postsWidth() int {
	return ui.ReadingWidth(s.width) + 4
}

// postItems builds a button for each post. The button opens the post.
func (s Screen) postItems() []ui.Component {
	items := make([]ui.Component, len(s.posts))
	for i, post := range s.posts {
		items[i] = ui.NewButton(community.Preview(post, s.person.Id, ui.ReadingWidth(s.width)), screen.Send(openPostMsg{index: i}))
	}

	return items
}

func (s Screen) Status() *ui.Status {
	return s.content.status
}

func (s Screen) View() string {
	left, _ := ui.Split(s.width)
	width := left - 2
	if left == 0 {
		width = ui.ReadingWidth(s.width)
	}

	card := s.card(width)
	if left == 0 {
		card = person.Above(card, s.height)
	}

	card = "  " + strings.ReplaceAll(card, "\n", "\n  ")
	posts, top := "", 0
	if s.profile != nil && s.profile.User.Friendship == sdk.FriendshipFriends {
		posts, top = "  "+ui.BoldStyle.Render("posts")+"\n\n", 2
		if len(s.posts) == 0 {
			posts += "  " + ui.MutedStyle.Render("no posts yet")
		}
	}

	if left == 0 {
		posts, top = card+"\n\n"+posts, top+lipgloss.Height(card)+1
	}

	// the posts fill the height left under the profile
	s.content.posts.SetWidth(s.postsWidth())
	s.content.posts.SetHeight(max(s.height-top, 3))
	s.content.posts.SetTop(top)
	posts += s.content.posts.View()
	if left == 0 {
		return posts
	}

	return ui.Columns(card, posts, left, s.height)
}

// card renders the profile, or what is known of the person until it loads.
func (s Screen) card(width int) string {
	if s.profile == nil {
		return s.faces.Card(s.person, width)
	}

	details := s.profile.User
	friendship := map[sdk.Friendship]string{
		sdk.FriendshipFriends:         ui.MutedStyle.Render("your friend"),
		sdk.FriendshipIncomingRequest: ui.AccentStyle.Render("wants to be friends"),
		sdk.FriendshipOutgoingRequest: ui.MutedStyle.Render("request sent"),
	}[details.Friendship]

	return s.faces.Card(details, width, friendship, ui.MutedStyle.Render(person.Common(s.profile.CommonFriends)))
}
