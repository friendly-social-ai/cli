package auth

import (
	"fmt"
	"log/slog"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// LoginMsg signals that user logged in with new credentials.
type LoginMsg struct {
	User *sdk.Authorization
}

// LogoutMsg signals that user logged out and saved credentials are gone. Expired means the server rejected them.
type LogoutMsg struct {
	Expired bool
}

// Messages produced by key actions of the screen.
type (
	// nextMsg sends the code and moves to the code field from the e-mail field. From the code field it confirms.
	nextMsg struct{}
	// fieldMsg moves typing by step fields, down for a positive step and up for a negative one.
	fieldMsg struct{ step int }
	// rejectedMsg reports that confirming the code failed.
	rejectedMsg struct{ err error }
)

// Screen is a model of e-mail login screen.
type Screen struct {
	service *Service
	// confirming locks the form until the server checks the code
	confirming bool

	content struct {
		list   *ui.List
		status *ui.Status

		fields []*ui.Field
		field  struct {
			email *ui.Field
			code  *ui.Field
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

	result.content.field.email = ui.FormField("email", 2048)
	result.content.field.email.Raw().Placeholder = "you@example.com"
	result.content.field.code = ui.FormField("code", 8)
	result.content.field.code.Raw().Placeholder = "8 digits from the email"

	result.content.fields = []*ui.Field{
		result.content.field.email,
		result.content.field.code,
	}

	result.content.status = ui.NewStatus()
	result.content.list = ui.NewList(
		result.content.field.email,
		result.content.field.code)

	return result
}

func (Screen) ID() screen.Type {
	return screen.TypeAuth
}

func (s Screen) Init() tea.Cmd {
	return tea.Sequence(
		func() tea.Msg {
			// screens show nothing until one of these messages arrives. A save that fails to load counts as logged out.
			user, err := Load()
			if err != nil {
				slog.Error("failed to load saved session", "err", err)
			}

			if user == nil {
				return router.BroadcastMsg{Inner: LogoutMsg{}}
			}

			return router.BroadcastMsg{Inner: LoginMsg{User: user}}
		},
		func() tea.Msg {
			return router.TargetMsg{Type: s.ID(), Inner: ui.SelectMsg{}}
		})
}

func (s Screen) actions() []ui.Action {
	if s.confirming {
		return nil
	}

	next := ui.Action{Key: keys.Bind("send code", keys.Common.Confirm), Msg: nextMsg{}}
	if s.content.list.Cursor() == 1 {
		next = ui.Action{Key: keys.Bind("log in", keys.Common.Confirm), Msg: nextMsg{}}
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

func (s Screen) send() tea.Cmd {
	email := s.email()
	s.content.status.Busy("sending code")
	return func() tea.Msg {
		if err := s.service.send(email); err != nil {
			return screen.ErrorMsg{Value: err}
		}

		s.content.status.Set(fmt.Sprintf("code sent to %s, check your inbox", email))
		return screen.TickMsg{}
	}
}

// email returns the typed email.
func (s Screen) email() string {
	return strings.TrimSpace(s.content.field.email.Value())
}

func (s Screen) confirm() tea.Cmd {
	email, code := s.email(), s.content.field.code.Value()
	s.content.status.Busy("logging in")
	return func() tea.Msg {
		user, err := s.service.confirm(email, code)
		if err != nil {
			return router.TargetMsg{Type: screen.TypeAuth, Inner: rejectedMsg{err: err}}
		}

		return router.BroadcastMsg{Inner: LoginMsg{User: user}}
	}
}

func (s Screen) Update(msg tea.Msg) (screen.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.ActionMsg:
		if action := ui.Dispatch(s.actions(), msg); action != nil {
			return s, screen.Send(action)
		}
	case nextMsg:
		if s.content.list.Cursor() == 0 {
			return s, tea.Batch(s.send(), s.content.list.SelectFocused(1))
		}

		s.confirming = true
		s.content.list.Update(ui.UnfocusMsg{})
		return s, s.confirm()
	case rejectedMsg:
		s.confirming = false
		s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
		// typing goes back to the code field
		return s, s.content.list.SelectFocused(s.content.list.Cursor())
	case fieldMsg:
		return s, s.content.list.SelectFocused(s.content.list.Cursor() + msg.step)
	case tea.WindowSizeMsg:
		s.width = msg.Width
		s.height = msg.Height
	case LogoutMsg:
		for _, field := range s.content.fields {
			field.Set("")
		}

		s.content.status.Set("")
		if msg.Expired {
			s.content.status.Set(ui.DangerStyle.Render("session expired, log in again"))
		}

		return s, nil
	case ExpiredMsg:
		if err := Clear(); err != nil {
			slog.Error("failed to clear expired session", "err", err)
		}

		return s, tea.Sequence(
			screen.Send(router.BroadcastMsg{Inner: LogoutMsg{Expired: true}}),
			screen.Send(screen.ChangeMsg{NewType: screen.TypeAuth}))
	case LoginMsg:
		s.confirming = false
		return s, func() tea.Msg {
			return screen.ChangeMsg{NewType: screen.TypeCommunity}
		}
	case screen.ErrorMsg:
		s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.Value)))
		return s, nil
	}

	if s.confirming {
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
	return ui.Form(s.width, s.height, "log in", "enter your email and we send you a code", s.content.list)
}
