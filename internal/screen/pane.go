package screen

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/ui"
)

// RestTime is how long the cursor stays on an item before the pane beside the list loads it.
const RestTime = 200 * time.Millisecond

// PaneMsg scrolls the pane beside the list by half of the screen.
type PaneMsg struct{ Direction ui.Direction }

// PaneActions returns the actions that scroll the pane beside the list, on a screen wide enough to show one.
func PaneActions(width int) []ui.Action {
	if left, _ := ui.Split(width); left == 0 {
		return nil
	}

	return []ui.Action{
		{Key: keys.Bind("scroll right pane down", keys.Common.PaneDown), Msg: PaneMsg{Direction: ui.DirectionDown}},
		{Key: keys.Bind("scroll right pane up", keys.Common.PaneUp), Msg: PaneMsg{Direction: ui.DirectionUp}},
	}
}

// OverPane reports whether msg turns the wheel over the pane beside the list.
func OverPane(msg tea.Msg, width int) bool {
	wheel, ok := msg.(ui.WheelMsg)
	left, _ := ui.Split(width)
	return ok && left > 0 && wheel.X >= left
}
