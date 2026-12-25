package screen

import (
	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// Send returns command delivering msg.
func Send(msg tea.Msg) tea.Cmd {
	return func() tea.Msg {
		return msg
	}
}

// ChangeMsg signals that router must change the current screen.
type ChangeMsg struct {
	NewType Type
}

// ErrorMsg carries an error that occurred in the program.
type ErrorMsg struct {
	Value error
}

// MinuteMsg reaches every screen once a minute, to redraw relative times.
type MinuteMsg struct{}

// FacesMsg reaches every screen when an avatar loads, so they draw it.
type FacesMsg struct{}

// PollMsg reaches every screen at the refresh the user sets, to check for new posts and activity.
type PollMsg struct{}

// SelfMsg reaches every screen when the profile of the logged in user loads or changes.
type SelfMsg struct{ Self *sdk.UserDetails }

// FlushMsg reaches every screen when the user quits, to save drafts and send now what waits for an undo.
type FlushMsg struct{}

// NotifyMsg asks for a desktop notification with Text. It shows only while the terminal doesn't have the focus.
type NotifyMsg struct{ Text string }

// SentMsg reports that something the screen From was sending is on the server, or failed with Err.
type SentMsg struct {
	From Type
	Err  error
}

// UndoHint names the undo key for a notice, or returns "" when the keymap leaves it without a key.
func UndoHint() string {
	k := keys.Common.Undo.Key()
	if k == "" {
		return ""
	}

	return " · " + k + " to undo"
}

// ReselectMsg reaches a tab screen when the user picks its tab while already on it, to go back to its first view.
type ReselectMsg struct{}

// ShownMsg reaches a screen when it becomes the current one.
type ShownMsg struct{}

// HiddenMsg reaches a screen when another one replaces it as the current one.
type HiddenMsg struct{}

// OpenUserMsg asks user screen to show the profile of Person. From is the screen to return to.
type OpenUserMsg struct {
	Person sdk.UserDetails
	From   Type
}

// Entry is a place or a person that the palette opens from any screen. Note tells what it is. Open returns the command
// that opens it, given the current screen to return to.
type Entry struct {
	Title, Note string
	Open        func(from Type) tea.Cmd
}
