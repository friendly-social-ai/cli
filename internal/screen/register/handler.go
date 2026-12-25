package register

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	"git.getfriend.ly/ai/cli/internal/ui"
)

// Messages produced by key actions of the screen.
type (
	// nextMsg moves to the next field, and submits from the last one
	nextMsg struct{}
	// fieldMsg moves typing by step fields, down for a positive step and up for a negative one.
	fieldMsg struct{ step int }
)

// Screen is a model of registration screen.
type Screen struct {
	service *Service
	// submitting locks the form until its request ends
	submitting bool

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
	}

	width  int
	height int
}

// New creates new Screen from Service.
func New(service *Service) Screen {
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

	result.content.fields = []*ui.Field{
		result.content.field.nickname,
		result.content.field.description,
		result.content.field.interests,
		result.content.field.social,
	}

	result.content.status = ui.NewStatus()
	result.content.list = ui.NewList(
		result.content.field.nickname,
		result.content.field.description,
		result.content.field.interests,
		result.content.field.social)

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

// Typing reports that the screen always takes typed text.
func (Screen) Typing() bool {
	return true
}

func (s Screen) Keys() []key.Binding {
	return ui.Keys(s.actions())
}

func (s Screen) submit() tea.Cmd {
	nickname := s.content.field.nickname.Value()
	description := s.content.field.description.Value()
	interests := s.content.field.interests.Value()
	social := s.content.field.social.Value()

	s.content.status.Busy("creating your account")
	return func() tea.Msg {
		user, err := s.service.register(nickname, description, interests, social)
		if err != nil {
			return screen.ErrorMsg{Value: err}
		}

		return router.BroadcastMsg{Inner: auth.LoginMsg{User: user}}
	}
}

// reset clears the form.
func (s *Screen) reset() {
	for _, field := range s.content.fields {
		field.Set("")
	}

	s.submitting = false
	s.content.list.Select(0)
	s.content.status.Set("")
}

func (s Screen) Update(msg tea.Msg) (screen.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.ActionMsg:
		if action := ui.Dispatch(s.actions(), msg); action != nil {
			return s, screen.Send(action)
		}
	case nextMsg:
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
		s.reset()
		return s, nil
	case auth.LoginMsg:
		s.reset()
		return s, screen.Send(screen.ChangeMsg{NewType: screen.TypeCommunity})
	case screen.ErrorMsg:
		s.submitting = false
		s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.Value)))
		// typing goes back to the field it left
		return s, s.content.list.SelectFocused(s.content.list.Cursor())
	}

	if s.submitting {
		return s, nil
	}

	_, cmd := s.content.list.Update(msg)
	return s, cmd
}

// Unsaved reports whether any field has text.
func (s Screen) Unsaved() bool {
	return ui.Filled(s.content.fields)
}

func (s Screen) Status() *ui.Status {
	return s.content.status
}

func (s Screen) View() string {
	ui.FitFields(s.content.fields, s.width)
	return ui.Form(s.width, s.height, "create an account", "link an email later, so you can log back in", s.content.list)
}
