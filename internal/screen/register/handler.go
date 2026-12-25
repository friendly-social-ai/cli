package register

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/imagefile"
	"git.getfriend.ly/ai/cli/internal/invite"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// Messages produced by key actions of the screen.
type (
	// nextMsg moves to the next field, and submits from the last one
	nextMsg struct{}
	// fieldMsg moves typing by step fields, down for a positive step and up for a negative one.
	fieldMsg struct{ step int }
	// addMsg adds the friend who made the invite, and otherMsg asks for another invite
	addMsg   struct{}
	otherMsg struct{}
	// laterMsg logs in without an invite
	laterMsg struct{}
)

// Results of requests.
type (
	registeredMsg struct{ user *sdk.Authorization }
	foundMsg      struct{ invite *invite.Invite }
	// failedMsg reports that a request about an invite failed
	failedMsg struct{ err error }
)

// Screen is a model of registration screen. After registering it asks for an invite, like the web, and then logs in.
type Screen struct {
	service *Service
	// submitting locks the form until its request ends
	submitting bool
	// user is the registered user until they log in, and invite is the one to confirm
	user   *sdk.Authorization
	invite *invite.Invite

	content struct {
		list   *ui.List
		status *ui.Status

		fields []*ui.Field
		field  struct {
			nickname    *ui.Field
			description *ui.Field
			interests   *ui.Field
			social      *ui.Field
		}
		// avatar is the last of fields
		avatar *imagefile.Field

		// invites is the form after registration, with only the invite field
		invites *ui.List
		invite  *ui.Field
	}

	width  int
	height int
}

// New creates new Screen from Service, which draws the avatar with faces.
func New(service *Service, faces *person.Faces) Screen {
	result := Screen{
		service: service,
	}

	result.content.field.nickname = ui.FormField("nickname", 256)
	result.content.field.description = ui.FormField("about you", 10240)
	result.content.field.interests = ui.FormField("interests, separated by commas (optional)", 0)
	result.content.field.social = ui.FormField("social link (optional)", 1024)

	result.content.field.nickname.Check = screen.CheckNickname
	result.content.field.description.Check = screen.CheckDescription
	result.content.field.description.Breaks = true
	result.content.field.interests.Check = screen.CheckInterests
	result.content.field.interests.Raw().Placeholder = "go, climbing, coffee"

	result.content.avatar = imagefile.NewField("picture (optional)", screen.TypeRegister, faces)
	result.content.fields = []*ui.Field{
		result.content.field.nickname,
		result.content.field.description,
		result.content.field.interests,
		result.content.field.social,
		result.content.avatar.Field,
	}

	result.content.status = ui.NewStatus()
	result.content.list = ui.NewList(
		result.content.field.nickname,
		result.content.field.description,
		result.content.field.interests,
		result.content.field.social,
		result.content.avatar)

	result.content.invite = ui.FormField("invite link", 0)
	result.content.invite.Check = invite.Check
	result.content.invite.Raw().Placeholder = "https://invite.getfriend.ly/..."
	result.content.invites = ui.NewList(result.content.invite)

	return result
}

func (Screen) ID() screen.Type {
	return screen.TypeRegister
}

func (s Screen) Init() tea.Cmd {
	return func() tea.Msg {
		return router.TargetMsg{Type: s.ID(), Inner: ui.SelectMsg{}}
	}
}

func (s Screen) actions() []ui.Action {
	if s.submitting {
		return nil
	}

	if s.invite != nil {
		return []ui.Action{
			{Key: keys.Bind("add friend", keys.Common.Confirm), Msg: addMsg{}},
			{Key: keys.Bind("use another link", keys.Common.Cancel), Msg: otherMsg{}},
		}
	}

	if s.user != nil {
		return []ui.Action{
			{Key: keys.Bind("continue", keys.Common.Confirm), Msg: nextMsg{}},
			{Key: keys.Bind("skip for now", keys.Common.Cancel), Msg: laterMsg{}},
		}
	}

	if actions := s.content.avatar.Actions(); actions != nil {
		return actions
	}

	next := ui.Action{Key: keys.Bind("next", keys.Common.Confirm), Msg: nextMsg{}}
	if s.content.list.Cursor() == len(s.content.fields)-1 {
		next = ui.Action{Key: keys.Bind("create account", keys.Common.Confirm), Msg: nextMsg{}}
	}

	return []ui.Action{
		next,
		{Key: keys.Bind("next field", keys.Common.NextField), Msg: fieldMsg{step: 1}},
		{Key: keys.Bind("previous field", keys.Common.PreviousField), Msg: fieldMsg{step: -1}},
		{Key: keys.Bind("back", keys.Common.Cancel), Msg: screen.ChangeMsg{NewType: screen.TypeHome}},
	}
}

// Typing reports whether the screen takes typed text, which it does until it asks about an invite.
func (s Screen) Typing() bool {
	return s.invite == nil
}

// Question returns what the screen asks to confirm, or "".
func (s Screen) Question() string {
	if s.invite == nil || s.submitting {
		return ""
	}

	return s.invite.Question()
}

// Harmless reports whether the question is about adding a friend, which is safe to confirm.
func (s Screen) Harmless() bool {
	return s.invite != nil
}

func (s Screen) Keys() []key.Binding {
	return ui.Keys(s.actions())
}

func (s Screen) submit() tea.Cmd {
	nickname := s.content.field.nickname.Value()
	description := s.content.field.description.Value()
	interests := s.content.field.interests.Value()
	social := s.content.field.social.Value()
	picture := s.content.avatar.Value()

	s.content.status.Busy("creating your account")
	return func() tea.Msg {
		user, err := s.service.register(nickname, description, interests, social, picture)
		if err != nil {
			return screen.ErrorMsg{Value: err}
		}

		return registeredMsg{user: user}
	}
}

// lookup finds the friend who made the typed invite.
func (s *Screen) lookup() tea.Cmd {
	s.submitting = true
	s.content.invites.Update(ui.UnfocusMsg{})
	s.content.status.Busy("checking invite")
	link := s.content.invite.Value()
	return func() tea.Msg {
		found, err := invite.Lookup(s.service.client, link)
		if err != nil {
			return failedMsg{err: err}
		}

		return foundMsg{invite: found}
	}
}

// accept adds the friend and then logs in, so every screen loads with the new friend.
func (s *Screen) accept() tea.Cmd {
	s.submitting = true
	s.content.status.Busy("adding friend")
	user, found := s.user, s.invite
	return func() tea.Msg {
		if err := found.Accept(s.service.client, user); err != nil {
			return failedMsg{err: err}
		}

		return router.BroadcastMsg{Inner: auth.LoginMsg{User: user}}
	}
}

// reset clears both forms. The command frees the preview of the picture.
func (s *Screen) reset() tea.Cmd {
	for _, field := range append([]*ui.Field{s.content.invite}, s.content.fields...) {
		field.Set("")
	}

	s.submitting, s.user, s.invite = false, nil, nil
	s.content.list.Select(0)
	s.content.status.Set("")
	return s.content.avatar.Reset(nil)
}

func (s Screen) Update(msg tea.Msg) (screen.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.ActionMsg:
		if action := ui.Dispatch(s.actions(), msg); action != nil {
			return s, screen.Send(action)
		}
	case registeredMsg:
		s.submitting, s.user = false, msg.user
		return s, tea.Batch(s.content.status.Notice("account created"), s.content.invites.SelectFocused(0))
	case foundMsg:
		s.submitting, s.invite = false, msg.invite
		s.content.status.Set("")
		return s, nil
	case failedMsg:
		s.submitting, s.invite = false, nil
		s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
		return s, s.content.invites.SelectFocused(0)
	case addMsg:
		return s, s.accept()
	case otherMsg:
		s.invite = nil
		s.content.invite.Set("")
		return s, s.content.invites.SelectFocused(0)
	case laterMsg:
		return s, screen.Send(router.BroadcastMsg{Inner: auth.LoginMsg{User: s.user}})
	case imagefile.LoadedMsg:
		return s, s.content.avatar.Show(msg)
	case tea.PasteMsg:
		// a file dropped on any field of the form is the picture
		if paths := imagefile.Dropped(msg.Content); s.user == nil && !s.submitting && paths != nil {
			focus := s.content.list.SelectFocused(len(s.content.fields) - 1)
			return s, tea.Batch(focus, s.content.avatar.Pick(paths[0]))
		}

		// a pasted link needs no key
		if s.user != nil && s.invite == nil && !s.submitting {
			s.content.invites.Update(msg)
			if s.content.invite.Valid() {
				return s, s.lookup()
			}

			return s, nil
		}
	case nextMsg:
		if s.user != nil {
			if !s.content.invite.Valid() {
				return s, nil
			}

			return s, s.lookup()
		}

		if cursor := s.content.list.Cursor(); cursor < len(s.content.fields)-1 {
			if s.content.fields[cursor].Valid() {
				cursor++
			}

			return s, s.content.list.SelectFocused(cursor)
		}

		if i := ui.Invalid(s.content.fields); i >= 0 {
			return s, s.content.list.SelectFocused(i)
		}

		s.submitting = true
		s.content.list.Update(ui.UnfocusMsg{})
		return s, s.submit()
	case fieldMsg:
		return s, s.content.list.SelectFocused(s.content.list.Cursor() + msg.step)
	case tea.WindowSizeMsg:
		s.width = msg.Width
		s.height = msg.Height
	case auth.LogoutMsg:
		return s, s.reset()
	case auth.LoginMsg:
		return s, tea.Batch(s.reset(), screen.Send(screen.ChangeMsg{NewType: screen.TypeCommunity}))
	case screen.ErrorMsg:
		s.submitting = false
		s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.Value)))
		// typing goes back to the field it left
		return s, s.content.list.SelectFocused(s.content.list.Cursor())
	}

	if s.submitting {
		return s, nil
	}

	list := s.content.list
	if s.user != nil {
		list = s.content.invites
	}

	_, cmd := list.Update(msg)
	return s, cmd
}

// Unsaved reports whether any field has text that isn't sent yet.
func (s Screen) Unsaved() bool {
	return s.user == nil && ui.Filled(s.content.fields)
}

func (s Screen) Status() *ui.Status {
	return s.content.status
}

func (s Screen) View() string {
	ui.FitFields(append([]*ui.Field{s.content.invite}, s.content.fields...), s.width)
	name := s.content.field.nickname.Value()
	face := s.content.avatar.Face(name, nil)
	if s.user != nil {
		return ui.Form(s.width, s.height, face, "welcome, "+name,
			"friendly is a network of friends. paste the invite link one of them sent you, or skip and add it later in your profile",
			s.content.invites)
	}

	view := ui.Form(s.width, s.height, face, "create an account", "link an email later, so you can log back in", s.content.list)
	return s.content.avatar.Over(view, s.content.list.Line(len(s.content.fields)-1), s.width, s.height)
}
