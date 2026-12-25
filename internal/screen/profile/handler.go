package profile

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/imagefile"
	"git.getfriend.ly/ai/cli/internal/invite"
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

// Messages produced by key actions of the screen.
type (
	logoutMsg       struct{}
	cancelLogoutMsg struct{}
	toggleEmailMsg  struct{}
	editMsg         struct{}
	cancelEditMsg   struct{}
	// keepEditingMsg goes back to the edit form from the question about its changes
	keepEditingMsg struct{}
	saveMsg        struct{}
	// inviteMsg creates the invite link, or with revoke replaces it with a new one
	inviteMsg       struct{ revoke bool }
	addMsg          struct{}
	confirmAddMsg   struct{}
	cancelAddMsg    struct{}
	emailMsg        struct{}
	cancelPromptMsg struct{}
	submitMsg       struct{}
	unlinkMsg       struct{}
	cancelUnlinkMsg struct{}
	// fieldMsg moves typing by step fields, down for a positive step and up for a negative one.
	fieldMsg struct{ step int }
	// openFriendMsg opens the profile of the friend at index.
	openFriendMsg  struct{ index int }
	filterMsg      struct{}
	filterDoneMsg  struct{}
	clearFilterMsg struct{}
	togglePostsMsg struct{}
	morePostsMsg   struct{}
	// openPostMsg opens the post at index.
	openPostMsg struct{ index int }
	// postsMsg carries a page of posts of user, added after the shown ones when more is set
	postsMsg struct {
		user *sdk.Authorization
		page *sdk.Cursor[sdk.CommunityPost]
		more bool
		err  error
	}
	// loadedMsg carries profile and friends of the logged in user. The request wraps it into router.TargetMsg so it
	// reaches this screen. friendsErr is set when only the friends failed to load.
	loadedMsg struct {
		self       *sdk.UserDetails
		friends    []sdk.UserDetails
		err        error
		friendsErr error
	}
	// friendsMsg carries the friends of user, reloaded when the screen shows again
	friendsMsg struct {
		user    *sdk.Authorization
		friends []sdk.UserDetails
	}
	// savedMsg carries the profile reloaded after saving, or the error of saving
	savedMsg struct {
		self *sdk.UserDetails
		err  error
	}
	// invitedMsg carries the invite link of user and when it expires, or the error of creating it
	invitedMsg struct {
		user       *sdk.Authorization
		revoke     bool
		link       string
		expiration time.Time
		err        error
	}
	// lookedUpMsg carries the owner of the invite that user submitted, or the error of looking it up
	lookedUpMsg struct {
		user    *sdk.Authorization
		inviter *invite.Invite
		err     error
	}
	// submittedMsg carries the result of submitting the field for prompt as user. err is nil on success, and self is
	// the profile reloaded after the code confirms an email.
	submittedMsg struct {
		user   *sdk.Authorization
		prompt prompt
		self   *sdk.UserDetails
		err    error
	}
	// unlinkedMsg carries the profile of user reloaded after unlinking the email, or the error of unlinking
	unlinkedMsg struct {
		user *sdk.Authorization
		self *sdk.UserDetails
		err  error
	}
)

// prompt is what the field under the profile asks for.
type prompt int

const (
	promptNone prompt = iota
	promptInvite
	promptEmail
	promptCode
)

// Screen is a model of profile screen.
type Screen struct {
	service       *Service
	faces         *person.Faces
	user          *sdk.Authorization
	confirmLogout bool
	// original holds the text of each field of the edit form before any change. confirmDiscard is true while the screen
	// asks whether to discard them.
	original       []string
	confirmDiscard bool
	// editing shows the edit form in place of the profile. saving locks it until the save ends.
	editing bool
	saving  bool

	// self is the loaded profile, nil until it loads
	self *sdk.UserDetails
	// friends are listed under the profile, nil until they load
	friends []sdk.UserDetails
	// showPosts lists the user's own posts in place of friends. The first page loads each time the posts show.
	showPosts    bool
	posts        []sdk.CommunityPost
	postsNext    *sdk.CursorId
	loadingPosts bool
	// showEmail reveals bound email, which is masked by default
	showEmail bool
	// invite is the link others add the user by, empty until the user asks for it
	invite struct {
		link       string
		expiration time.Time
	}
	// prompt shows the field for an invite, an email or its code. sending locks the screen until the request of the
	// field or the unlink request ends.
	prompt        prompt
	sending       bool
	confirmUnlink bool
	// inviter waits for the user to confirm adding them, nil otherwise
	inviter *invite.Invite

	content struct {
		status *ui.Status

		// friends lists the friends to open. It is separate from list, which holds the edit form. filter narrows it by
		// nickname.
		friends *ui.List
		filter  *ui.Filter
		posts   *ui.List

		list   *ui.List
		fields []*ui.Field
		// avatar is the last of fields
		avatar *imagefile.Field
		field  struct {
			nickname    *ui.Field
			description *ui.Field
			interests   *ui.Field
			social      *ui.Field
		}

		// prompt is the field under the profile, labeled for each prompt by ask
		prompt *ui.Field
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

	result.content.field.nickname = ui.FormField("nickname", 256)
	result.content.field.description = ui.FormField("description", 10240)
	result.content.field.interests = ui.FormField("interests", 0)
	result.content.field.social = ui.FormField("social link", 1024)
	result.content.field.nickname.Check = screen.CheckNickname
	result.content.field.description.Check = screen.CheckDescription
	result.content.field.description.Breaks = true
	result.content.field.interests.Check = screen.CheckInterests
	result.content.avatar = imagefile.NewField("picture", screen.TypeProfile, faces)
	result.content.fields = []*ui.Field{
		result.content.field.nickname,
		result.content.field.description,
		result.content.field.interests,
		result.content.field.social,
		result.content.avatar.Field,
	}

	result.content.prompt = ui.FormField("", 0)

	result.content.list = ui.NewList()
	result.content.friends = ui.NewList()
	result.content.friends.SetGap(1)
	result.content.filter = ui.NewFilter()
	result.content.posts = ui.NewList()
	result.content.posts.SetGap(1)
	return result
}

func (Screen) ID() screen.Type {
	return screen.TypeProfile
}

func (Screen) Init() tea.Cmd {
	return nil
}

func (s Screen) actions() []ui.Action {
	switch {
	case s.saving, s.sending:
		return nil
	case s.inviter != nil:
		return []ui.Action{
			{Key: keys.Bind("add", keys.Profile.AddFriend), Msg: confirmAddMsg{}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelAddMsg{}},
		}
	case s.prompt != promptNone:
		submit := map[prompt]string{promptInvite: "add", promptEmail: "send code", promptCode: "confirm"}[s.prompt]
		return []ui.Action{
			{Key: keys.Bind(submit, keys.Common.Confirm), Msg: submitMsg{}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelPromptMsg{}},
		}
	case s.confirmDiscard:
		return []ui.Action{
			{Key: keys.Bind("discard", keys.Common.Confirm), Msg: cancelEditMsg{}},
			{Key: keys.Bind("keep editing", keys.Common.Cancel), Msg: keepEditingMsg{}},
		}
	case s.editing && s.content.avatar.Actions() != nil:
		return s.content.avatar.Actions()
	case s.editing:
		return []ui.Action{
			{Key: keys.Bind("save", keys.Common.Confirm), Msg: saveMsg{}},
			{Key: keys.Bind("next field", keys.Common.NextField), Msg: fieldMsg{step: 1}},
			{Key: keys.Bind("previous field", keys.Common.PreviousField), Msg: fieldMsg{step: -1}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelEditMsg{}},
		}
	case s.content.filter.Typing():
		return []ui.Action{
			{Key: keys.Bind("done", keys.Common.Confirm), Msg: filterDoneMsg{}},
			{Key: keys.Bind("clear", keys.Common.Cancel), Msg: clearFilterMsg{}},
		}
	case s.confirmLogout:
		return []ui.Action{
			{Key: keys.Bind("log out", keys.Profile.Logout), Msg: logoutMsg{}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelLogoutMsg{}},
		}
	case s.confirmUnlink:
		return []ui.Action{
			{Key: keys.Bind("unlink", keys.Profile.UnlinkEmail), Msg: unlinkMsg{}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelUnlinkMsg{}},
		}
	case s.user != nil:
		var actions []ui.Action
		if s.showPosts {
			if len(s.posts) > 0 {
				actions = append(actions, ui.Action{Key: keys.Bind("open post", keys.Navigation.Open)})
			}
		} else {
			if len(s.listed()) > 0 {
				actions = append(actions, ui.Action{Key: keys.Bind("open friend", keys.Navigation.Open)})
			}

			if len(s.friends) > 0 {
				actions = append(actions, ui.Action{Key: keys.Bind("filter", keys.Common.Filter), Msg: filterMsg{}})
			}

			if s.content.filter.Query() != "" {
				actions = append(actions, ui.Action{Key: keys.Bind("clear filter", keys.Common.Cancel), Msg: clearFilterMsg{}})
			}
		}

		if s.self != nil {
			desc := "show posts"
			if s.showPosts {
				desc = "show friends"
			}

			actions = append(actions,
				ui.Action{Key: keys.Bind(desc, keys.Profile.TogglePosts), Msg: togglePostsMsg{}},
				ui.Action{Key: keys.Bind("edit profile", keys.Profile.Edit), Msg: editMsg{}})
		}

		// the footer shows only the first hints, so the rarely used email keys and logout come last
		actions = append(actions, ui.Action{Key: keys.Bind("invite", keys.Profile.Invite), Msg: inviteMsg{}})
		// like the web, revoking is offered next to an invite link
		if s.invite.link != "" {
			actions = append(actions, ui.Action{Key: keys.Bind("revoke invite", keys.Profile.RevokeInvite), Msg: inviteMsg{revoke: true}})
		}

		actions = append(actions, ui.Action{Key: keys.Bind("add friend", keys.Profile.AddFriend), Msg: addMsg{}})

		if s.email() != "" {
			desc := "show email"
			if s.showEmail {
				desc = "hide email"
			}

			actions = append(actions,
				ui.Action{Key: keys.Bind(desc, keys.Profile.ToggleEmail), Msg: toggleEmailMsg{}},
				ui.Action{Key: keys.Bind("change email", keys.Profile.LinkEmail), Msg: emailMsg{}},
				ui.Action{Key: keys.Bind("unlink email", keys.Profile.UnlinkEmail), Msg: unlinkMsg{}})
		} else if s.self != nil {
			actions = append(actions, ui.Action{Key: keys.Bind("link email", keys.Profile.LinkEmail), Msg: emailMsg{}})
		}

		return append(actions, ui.Action{Key: keys.Bind("logout", keys.Profile.Logout), Msg: logoutMsg{}})
	}

	return nil
}

func (s Screen) Keys() []key.Binding {
	return ui.Keys(s.actions())
}

// email returns email bound to the account, empty when there is none or the profile didn't load.
func (s Screen) email() string {
	if s.self == nil || s.self.Email == nil {
		return ""
	}

	return s.self.Email.Value()
}

// shownEmail returns email as displayed, masked unless revealed.
func (s Screen) shownEmail() string {
	if s.showEmail {
		return s.email()
	}

	return "***"
}

func (s Screen) Update(msg tea.Msg) (screen.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.ActionMsg:
		action := ui.Dispatch(s.actions(), msg)
		// any other key drops pending logout and unlink confirmation
		if _, ok := action.(logoutMsg); !ok {
			s.confirmLogout = false
		}

		if _, ok := action.(unlinkMsg); !ok {
			s.confirmUnlink = false
		}

		if action != nil {
			return s, screen.Send(action)
		}
	case logoutMsg:
		if !s.confirmLogout {
			s.confirmLogout = true
			return s, nil
		}

		s.confirmLogout = false
		if err := auth.Clear(); err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(err)))
			return s, nil
		}

		return s, tea.Batch(
			screen.Send(router.BroadcastMsg{Inner: auth.LogoutMsg{}}),
			screen.Send(screen.ChangeMsg{NewType: screen.TypeHome}))
	case cancelLogoutMsg:
		s.confirmLogout = false
		return s, nil
	case toggleEmailMsg:
		s.showEmail = !s.showEmail
		return s, nil
	case tea.WindowSizeMsg:
		s.width = msg.Width
		s.height = msg.Height
		s.content.posts.Set(s.postItems()...)
		s.content.friends.Set(s.friendItems()...)
		return s, nil
	case screen.MinuteMsg, screen.FacesMsg:
		s.content.posts.Set(s.postItems()...)
		s.content.friends.Set(s.friendItems()...)
		return s, nil
	case editMsg:
		interests := make([]string, len(s.self.Interests.Value()))
		for i, interest := range s.self.Interests.Value() {
			interests[i] = interest.Value()
		}

		s.content.field.nickname.Set(s.self.Nickname.Value())
		s.content.field.description.Set(s.self.Description.Value())
		s.content.field.interests.Set(strings.Join(interests, ", "))
		s.content.field.social.Set(s.self.SocialLink.Value())
		preview := s.content.avatar.Reset(s.self.Avatar)

		items := make([]ui.Component, len(s.content.fields))
		s.original = make([]string, len(s.content.fields))
		for i, field := range s.content.fields {
			items[i] = field
			s.original[i] = field.Value()
		}

		items[len(items)-1] = s.content.avatar
		s.editing = true
		s.content.list.Reset(items...)
		return s, preview
	case imagefile.LoadedMsg:
		return s, s.content.avatar.Show(msg)
	case tea.PasteMsg:
		// a file dropped on any field of the form is the new picture
		if paths := imagefile.Dropped(msg.Content); s.editing && !s.saving && !s.confirmDiscard && paths != nil {
			focus := s.content.list.SelectFocused(len(s.content.fields) - 1)
			return s, tea.Batch(focus, s.content.avatar.Pick(paths[0]))
		}
	case keepEditingMsg:
		s.confirmDiscard = false
		return s, nil
	case cancelEditMsg:
		if s.changed() && !s.confirmDiscard {
			s.confirmDiscard = true
			return s, nil
		}

		s.stopEditing()
		s.content.status.Set("")
		return s, nil
	case saveMsg:
		if !s.changed() {
			s.stopEditing()
			return s, nil
		}

		if i := ui.Invalid(s.content.fields); i >= 0 {
			return s, s.content.list.SelectFocused(i)
		}

		s.saving = true
		s.content.list.Update(ui.UnfocusMsg{})
		return s, s.save()
	case fieldMsg:
		return s, s.content.list.SelectFocused(s.content.list.Cursor() + msg.step)
	case savedMsg:
		s.saving = false
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			if !s.editing {
				return s, nil
			}

			// typing goes back to the field it left
			return s, s.content.list.SelectFocused(s.content.list.Cursor())
		}

		s.self = msg.self
		s.stopEditing()
		return s, tea.Batch(
			s.content.status.Notice("profile saved"),
			screen.Send(router.BroadcastMsg{Inner: screen.SelfMsg{Self: msg.self}}))
	case inviteMsg:
		s.content.status.Busy(map[bool]string{false: "creating invite", true: "revoking invite"}[msg.revoke])
		current := s.user
		return s, func() tea.Msg {
			link, expiration, err := s.service.invite(current, msg.revoke)
			return router.TargetMsg{Type: screen.TypeProfile, Inner: invitedMsg{
				user: current, revoke: msg.revoke, link: link, expiration: expiration, err: err,
			}}
		}
	case invitedMsg:
		// drop the invite of a user who logged out before it arrived
		if msg.user != s.user {
			return s, nil
		}

		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		s.invite.link, s.invite.expiration = msg.link, msg.expiration
		notice := map[bool]string{false: "copied invite link", true: "old link revoked, copied new invite link"}[msg.revoke]
		return s, tea.Batch(tea.SetClipboard(msg.link), s.content.status.Notice(notice))
	case addMsg:
		return s, s.ask(promptInvite)
	case emailMsg:
		return s, s.ask(promptEmail)
	case cancelPromptMsg:
		s.stopPrompt()
		s.content.status.Set("")
		return s, nil
	case submitMsg:
		// the backend sends no code for the bound email, so there is nothing to confirm
		if s.prompt == promptEmail && strings.TrimSpace(s.content.prompt.Value()) == s.email() {
			s.stopPrompt()
			return s, s.content.status.Notice("email already linked")
		}

		if !s.content.prompt.Valid() {
			return s, nil
		}

		s.sending = true
		s.content.status.Busy(map[prompt]string{promptInvite: "checking invite", promptEmail: "sending code", promptCode: "confirming"}[s.prompt])
		current, p, value := s.user, s.prompt, s.content.prompt.Value()
		// an invite shows its owner first, and confirming that adds them
		if p == promptInvite {
			return s, func() tea.Msg {
				inviter, err := invite.Lookup(s.service.client, value)
				return router.TargetMsg{Type: screen.TypeProfile, Inner: lookedUpMsg{user: current, inviter: inviter, err: err}}
			}
		}

		return s, func() tea.Msg {
			result := submittedMsg{user: current, prompt: p}
			switch p {
			case promptEmail:
				result.err = s.service.link(current, value)
			case promptCode:
				if result.err = s.service.confirm(current, value); result.err == nil {
					result.self, result.err = s.service.get(current)
				}
			}

			return router.TargetMsg{Type: screen.TypeProfile, Inner: result}
		}
	case lookedUpMsg:
		// drop the inviter for a user who logged out before it arrived
		if msg.user != s.user {
			return s, nil
		}

		s.sending = false
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		s.stopPrompt()
		s.inviter = msg.inviter
		s.content.status.Set("")
		return s, nil
	case confirmAddMsg:
		s.sending = true
		s.content.status.Busy("adding friend")
		current, inviter := s.user, s.inviter
		return s, func() tea.Msg {
			return router.TargetMsg{Type: screen.TypeProfile, Inner: submittedMsg{user: current, prompt: promptInvite, err: inviter.Accept(s.service.client, current)}}
		}
	case cancelAddMsg:
		s.inviter = nil
		s.content.status.Set("")
		return s, nil
	case submittedMsg:
		// drop the result for a user who logged out before it arrived
		if msg.user != s.user {
			return s, nil
		}

		s.sending = false
		if msg.err != nil {
			// the field or the inviter stays, so the user can fix it or try again
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		switch msg.prompt {
		case promptInvite:
			s.inviter = nil
			return s, tea.Batch(s.content.status.Notice("added friend"), s.reloadFriends())
		case promptEmail:
			notice := s.content.status.Notice("code sent to " + strings.TrimSpace(s.content.prompt.Value()))
			return s, tea.Batch(s.ask(promptCode), notice)
		case promptCode:
			s.self = msg.self
			s.stopPrompt()
			return s, s.content.status.Notice("email linked")
		}
	case unlinkMsg:
		if !s.confirmUnlink {
			s.confirmUnlink = true
			return s, nil
		}

		s.confirmUnlink, s.sending = false, true
		s.content.status.Busy("unlinking email")
		current := s.user
		return s, func() tea.Msg {
			result := unlinkedMsg{user: current}
			if result.err = s.service.unlink(current); result.err == nil {
				result.self, result.err = s.service.get(current)
			}

			return router.TargetMsg{Type: screen.TypeProfile, Inner: result}
		}
	case cancelUnlinkMsg:
		s.confirmUnlink = false
		return s, nil
	case unlinkedMsg:
		// drop the result for a user who logged out before it arrived
		if msg.user != s.user {
			return s, nil
		}

		s.sending = false
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		s.self, s.showEmail = msg.self, false
		return s, s.content.status.Notice("email unlinked")
	case auth.LogoutMsg:
		s.user, s.self, s.friends, s.showEmail, s.editing = nil, nil, nil, false, false
		s.invite.link, s.invite.expiration = "", time.Time{}
		s.confirmUnlink, s.inviter = false, nil
		s.stopPrompt()
		s.content.filter.Stop()
		s.content.filter.Clear()
		s.content.friends.Reset()
		s.showPosts, s.posts, s.postsNext, s.loadingPosts = false, nil, nil, false
		s.content.posts.Reset()
		s.content.status.Set("")
		return s, nil
	case auth.LoginMsg:
		s.user, s.self, s.showEmail, s.editing = msg.User, nil, false, false
		s.invite.link, s.invite.expiration = "", time.Time{}
		s.confirmUnlink, s.inviter = false, nil
		s.stopPrompt()
		s.content.status.Busy("loading")
		return s, func() tea.Msg {
			self, err := s.service.get(msg.User)
			if err != nil {
				return router.TargetMsg{Type: screen.TypeProfile, Inner: loadedMsg{err: err}}
			}

			friends, friendsErr := s.service.friends(msg.User)
			return router.TargetMsg{Type: screen.TypeProfile, Inner: loadedMsg{self: self, friends: friends, friendsErr: friendsErr}}
		}
	case loadedMsg:
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		s.self, s.friends = msg.self, msg.friends
		self := screen.Send(router.BroadcastMsg{Inner: screen.SelfMsg{Self: msg.self}})
		s.content.friends.Reset(s.friendItems()...)
		s.content.status.Set("")
		if msg.friendsErr != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.friendsErr)))
		}

		return s, self
	case screen.ShownMsg:
		return s, s.reloadFriends()
	case friendsMsg:
		// drop friends of a user who logged out before they arrived
		if msg.user != s.user {
			return s, nil
		}

		s.friends = msg.friends
		s.content.friends.Set(s.friendItems()...)
		return s, nil
	case openFriendMsg:
		s.confirmLogout, s.confirmUnlink = false, false
		// a reload can shrink the friends before the open arrives
		if msg.index >= len(s.friends) {
			return s, nil
		}

		return s, tea.Sequence(
			screen.Send(router.TargetMsg{Type: screen.TypeUser, Inner: screen.OpenUserMsg{Person: s.friends[msg.index], From: screen.TypeProfile}}),
			screen.Send(screen.ChangeMsg{NewType: screen.TypeUser}))
	case togglePostsMsg:
		s.showPosts = !s.showPosts
		if !s.showPosts {
			return s, nil
		}

		s.posts, s.postsNext = nil, nil
		s.content.posts.Reset()
		s.loadingPosts = true
		s.content.status.Busy("loading posts")
		return s, s.loadPosts(nil)
	case morePostsMsg:
		if s.loadingPosts || s.postsNext == nil {
			return s, nil
		}

		s.loadingPosts = true
		return s, s.loadPosts(s.postsNext)
	case postsMsg:
		// drop posts of a user who logged out before they arrived
		if msg.user != s.user {
			return s, nil
		}

		s.loadingPosts = false
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		s.postsNext = msg.page.NextId
		if msg.more {
			s.posts = append(s.posts, msg.page.Data...)
			s.content.posts.Set(s.postItems()...)
		} else {
			s.posts = msg.page.Data
			s.content.posts.Reset(s.postItems()...)
			s.content.status.Set("")
		}

		return s, nil
	case openPostMsg:
		s.confirmLogout, s.confirmUnlink = false, false
		// the post opens before the screen changes, so its previous view never shows
		return s, tea.Sequence(
			screen.Send(router.TargetMsg{Type: screen.TypeCommunity, Inner: community.OpenMsg{Post: s.posts[msg.index], From: screen.TypeProfile}}),
			screen.Send(screen.ChangeMsg{NewType: screen.TypeCommunity}))
	case filterMsg:
		s.content.filter.Start()
		return s, nil
	case filterDoneMsg:
		s.content.filter.Stop()
		return s, nil
	case clearFilterMsg:
		s.content.filter.Stop()
		s.content.filter.Clear()
		s.content.friends.Reset(s.friendItems()...)
		return s, nil
	}

	switch {
	case s.editing && !s.saving:
		_, cmd := s.content.list.Update(msg)
		return s, cmd
	case s.prompt != promptNone && !s.sending:
		before := s.content.prompt.Value()
		_, cmd := s.content.prompt.Update(msg)
		// the last digit confirms, so a pasted code needs no key
		if code := s.content.prompt.Value(); s.prompt == promptCode && code != before && screen.CheckCode(code) == "" {
			cmd = tea.Batch(cmd, screen.Send(submitMsg{}))
		}

		return s, cmd
	case s.editing, s.prompt != promptNone, s.inviter != nil:
		return s, nil
	}

	// typing the filter narrows the friends as the query changes
	if s.content.filter.Typing() {
		changed, cmd := s.content.filter.Update(msg)
		if changed {
			s.content.friends.Reset(s.friendItems()...)
		}

		return s, cmd
	}

	// moving to another friend or post drops pending logout and unlink confirmation, like any other key
	if ui.Moves(msg) {
		s.confirmLogout, s.confirmUnlink = false, false
	}

	if !s.showPosts {
		_, cmd := s.content.friends.Update(msg)
		return s, cmd
	}

	_, cmd := s.content.posts.Update(msg)

	// load the next page when the cursor gets close to the end, or the wheel scrolls the end on screen
	if ui.Moves(msg) && (s.content.posts.Cursor() >= s.content.posts.Len()-3 || s.content.posts.AtEnd()) {
		model, more := s.Update(morePostsMsg{})
		return model, tea.Batch(cmd, more)
	}

	return s, cmd
}

// loadPosts loads the page of the user's own posts starting from cursor, or the first page when cursor is nil.
func (s Screen) loadPosts(cursor *sdk.CursorId) tea.Cmd {
	current, self := s.user, *s.self
	return func() tea.Msg {
		page, err := s.service.posts(current, self, cursor)
		return router.TargetMsg{Type: screen.TypeProfile, Inner: postsMsg{user: current, page: page, more: cursor != nil, err: err}}
	}
}

// listWidth returns the width of the friends and posts, in the right pane of a wide screen.
func (s Screen) listWidth() int {
	return ui.ReadingWidth(s.width) + 4
}

// postItems builds a button for each of the user's posts. The button opens the post.
func (s Screen) postItems() []ui.Component {
	items := make([]ui.Component, len(s.posts))
	for i, post := range s.posts {
		items[i] = ui.NewButton(community.Preview(post, s.user.Id, ui.ReadingWidth(s.width)), screen.Send(openPostMsg{index: i}))
	}

	return items
}

// reloadFriends loads friends again, since they change on other screens. Like a poll, it logs a failure and keeps the
// shown friends.
func (s Screen) reloadFriends() tea.Cmd {
	if s.self == nil {
		return nil
	}

	current := s.user
	return func() tea.Msg {
		friends, err := s.service.friends(current)
		if err != nil {
			slog.Error("failed to reload friends", "err", err)
			return nil
		}

		return router.TargetMsg{Type: screen.TypeProfile, Inner: friendsMsg{user: current, friends: friends}}
	}
}

// friendItems builds a button for each friend that matches the filter. The button opens that friend's profile.
func (s Screen) friendItems() []ui.Component {
	width := ui.ReadingWidth(s.width) - person.Gutter
	listed := s.listed()
	items := make([]ui.Component, len(listed))
	for i, index := range listed {
		friend := s.friends[index]
		about, _, _ := strings.Cut(friend.Description.Value(), "\n")
		row := ansi.Truncate(ui.BoldStyle.Render(friend.Nickname.Value())+ui.Frozen(friend.IsFrozen), width, "…") +
			"\n" + ui.MutedStyle.Render(ansi.Truncate(ui.Emojize(about), width, "…"))
		items[i] = ui.NewButton(s.faces.Beside(&friend, row), screen.Send(openFriendMsg{index: index}))
	}

	return items
}

// Entries returns the friends for the palette to open.
func (s Screen) Entries() []screen.Entry {
	entries := make([]screen.Entry, len(s.friends))
	for i, friend := range s.friends {
		entries[i] = screen.Entry{Title: friend.Nickname.Value(), Note: "friend", Open: func(from screen.Type) tea.Cmd {
			return tea.Sequence(
				screen.Send(router.TargetMsg{Type: screen.TypeUser, Inner: screen.OpenUserMsg{Person: friend, From: from}}),
				screen.Send(screen.ChangeMsg{NewType: screen.TypeUser}))
		}}
	}

	return entries
}

// listed returns indexes of friends whose nickname matches the filter. The list shows only nicknames, so only
// nicknames match.
func (s Screen) listed() []int {
	var listed []int
	for i, friend := range s.friends {
		if s.content.filter.Match(friend.Nickname.Value()) {
			listed = append(listed, i)
		}
	}

	return listed
}

// ask shows the field for p, empty and focused.
func (s *Screen) ask(p prompt) tea.Cmd {
	field := s.content.prompt
	input := field.Raw()
	switch p {
	case promptInvite:
		field.Title, input.Placeholder, input.CharLimit = "invite link", "link or token", 0
		field.Check = invite.Check
	case promptEmail:
		field.Title, input.Placeholder, input.CharLimit = "email", "you@example.com", 2048
		field.Check = screen.CheckEmail
	case promptCode:
		field.Title, input.Placeholder, input.CharLimit = "code", "8 digits from the email", 8
		field.Check = screen.CheckCode
	}

	s.prompt = p
	field.Set("")
	_, cmd := field.Update(ui.FocusMsg{})
	return cmd
}

// stopPrompt hides the field and unfocuses it.
func (s *Screen) stopPrompt() {
	s.prompt, s.sending = promptNone, false
	s.content.prompt.Update(ui.UnfocusMsg{})
}

// stopEditing hides the edit form and unfocuses its field.
func (s *Screen) stopEditing() {
	s.editing, s.confirmDiscard = false, false
	s.content.list.Update(ui.UnfocusMsg{})
}

// changed reports whether the edit form differs from the profile.
func (s Screen) changed() bool {
	if !s.editing {
		return false
	}

	for i, field := range s.content.fields {
		if field.Value() != s.original[i] {
			return true
		}
	}

	return false
}

// save edits the profile with the form, then reloads it.
func (s Screen) save() tea.Cmd {
	user, self := s.user, s.self
	nickname, description := s.content.field.nickname.Value(), s.content.field.description.Value()
	interests, social := s.content.field.interests.Value(), s.content.field.social.Value()
	var picture *string
	if path := s.content.avatar.Value(); path != s.original[len(s.original)-1] {
		picture = &path
	}

	s.content.status.Busy("saving")
	return func() tea.Msg {
		if err := s.service.edit(user, self, nickname, description, interests, social, picture); err != nil {
			return router.TargetMsg{Type: screen.TypeProfile, Inner: savedMsg{err: err}}
		}

		self, err := s.service.get(user)
		return router.TargetMsg{Type: screen.TypeProfile, Inner: savedMsg{self: self, err: err}}
	}
}

// card renders the loaded profile wrapped to width, with the email and the invite link under it. It is empty until the
// profile loads.
func (s Screen) card(width int) string {
	if s.self == nil {
		return ""
	}

	email := ui.MutedStyle.Render("no email linked")
	if s.email() != "" {
		email = s.shownEmail()
	}

	account := ui.Fields("email", email)
	if s.invite.link != "" {
		account += "\n\n" + ui.Fields("invite link", s.invite.link) +
			"\n" + ui.MutedStyle.Render("expires "+s.invite.expiration.Local().Format("Mon 15:04"))
	}

	return s.faces.Card(*s.self, width) + "\n\n" + lipgloss.NewStyle().Width(width).Render(account)
}

// Question returns what the screen asks to confirm, or "".
func (s Screen) Question() string {
	switch {
	case s.sending:
		return ""
	case s.confirmDiscard:
		return "Discard your changes?"
	case s.confirmLogout && s.email() == "":
		// like the web, warn harder when there is no email to log back in with
		return "You have no email linked. Logging out loses this account for good. Log out anyway?"
	case s.confirmLogout && s.showEmail:
		return "Log out? You can log back in with " + s.email() + "."
	case s.confirmLogout:
		return "Log out? You can log back in with your email."
	case s.confirmUnlink:
		return "Unlink your email? Without it, logging out loses this account for good."
	case s.inviter != nil:
		return s.inviter.Question()
	}

	return ""
}

// Harmless reports whether the question is about adding a friend, which is safe to confirm.
func (s Screen) Harmless() bool {
	return s.inviter != nil
}

// Unsaved reports whether the edit form has changes.
func (s Screen) Unsaved() bool {
	return s.changed()
}

// Typing reports whether the edit form, the field under the profile or the filter takes typed text.
func (s Screen) Typing() bool {
	return s.editing && !s.confirmDiscard || s.prompt != promptNone || s.content.filter.Typing()
}

// Position returns the selected friend or post, counting from 1, and how many there are. The footer shows both.
func (s Screen) Position() (int, int) {
	switch {
	case s.editing, s.prompt != promptNone:
		return 0, 0
	case s.showPosts:
		return s.content.posts.Cursor() + 1, s.content.posts.Len()
	}

	return s.content.friends.Cursor() + 1, s.content.friends.Len()
}

func (s Screen) Status() *ui.Status {
	return s.content.status
}

func (s Screen) View() string {
	if s.user == nil {
		return ui.MutedStyle.Render("log in to see your profile")
	}

	if s.editing {
		ui.FitFields(s.content.fields, s.width)
		face := s.content.avatar.Face(s.content.field.nickname.Value(), s.self)
		view := ui.Form(s.width, s.height, face, "edit profile", "separate interests with commas", s.content.list)
		return s.content.avatar.Over(view, s.content.list.Line(len(s.content.fields)-1), s.width, s.height)
	}

	if s.self == nil {
		return ""
	}

	left, _ := ui.Split(s.width)
	width := left - 2
	if left == 0 {
		width = ui.ReadingWidth(s.width)
	}

	card := s.card(width)
	if s.prompt != promptNone {
		s.content.prompt.Raw().SetWidth(max(width-5, 10))
		field := s.content.prompt.View()
		if left == 0 {
			// the field takes the place of the profile, which can be taller than the screen
			card = field
		} else {
			card += "\n\n" + field
		}
	} else if left == 0 {
		card = person.Above(card, s.height)
	}

	card = "  " + strings.ReplaceAll(card, "\n", "\n  ")
	if left == 0 {
		return s.listView(card + "\n\n")
	}

	return ui.Columns(card, s.listView(""), left, s.height)
}

// listView renders the friends or the posts under above, with the switch between them on top.
func (s Screen) listView(above string) string {
	friends, posts := ui.AccentStyle, ui.MutedStyle
	list, empty := s.content.friends, "no friends yet"
	if s.showPosts {
		friends, posts = posts, friends
		list, empty = s.content.posts, "no posts yet"
	}

	view := above + "  " + friends.Render(fmt.Sprintf("friends %d", len(s.friends))) + "   " + posts.Render("posts") + "\n\n"
	if !s.showPosts {
		if filter := s.content.filter.View(s.listWidth()); filter != "" {
			view += filter + "\n\n"
		}

		if s.content.filter.Query() != "" {
			empty = "nobody matches"
		}
	}

	if list.Len() == 0 {
		if s.loadingPosts {
			return view
		}

		return view + "  " + ui.MutedStyle.Render(empty)
	}

	// the list fills the height left under everything else
	top := strings.Count(view, "\n")
	list.SetWidth(s.listWidth())
	list.SetHeight(max(s.height-top, 3))
	list.SetTop(top)
	return view + list.View()
}
