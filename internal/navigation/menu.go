package navigation

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/ui"
)

const (
	// gridColumns is how many entries a menu of emoji shows next to each other, and gridCell the width of one
	gridColumns = 5
	gridCell    = 6
	// menuWidth is the width of a menu of words
	menuWidth = 30
)

// choosing reports whether the current screen offers a menu, where the cursor moves and enter picks.
func (w Wrapper) choosing() bool {
	return !w.quitting && w.model.Choice()
}

// menu returns the entries of the menu, which are the actions of the screen besides the one that closes it. columns is
// how many are next to each other.
func (w Wrapper) menu() (entries []key.Binding, columns int) {
	columns = gridColumns
	for _, binding := range w.keys() {
		if !binding.Enabled() || slices.ContainsFunc(binding.Keys(), keys.Common.Cancel.Matches) {
			continue
		}

		entries = append(entries, binding)
		if lipgloss.Width(binding.Help().Desc) > 2 {
			columns = 1
		}
	}

	return entries, columns
}

// choose moves through the menu with k. It returns the key the screen gets: the one of the chosen entry when k picks
// it, or k itself when it isn't a move. moved reports a move, which keeps the menu open.
func (w *Wrapper) choose(k string) (pressed string, moved bool) {
	// a key of the menu wins over a move
	for _, binding := range w.keys() {
		if slices.Contains(binding.Keys(), k) {
			return k, false
		}
	}

	entries, columns := w.menu()
	n, step := keys.Navigation, 0
	switch {
	case len(entries) == 0:
		return k, false
	case keys.Common.Confirm.Matches(k), columns == 1 && n.Open.Matches(k):
		return entries[w.choice].Keys()[0], false
	case n.Down.Matches(k), keys.Common.NextSuggestion.Matches(k):
		step = columns
	case n.Up.Matches(k), keys.Common.PreviousSuggestion.Matches(k):
		step = -columns
	case columns > 1 && n.Open.Matches(k):
		step = 1
	case columns > 1 && n.Back.Matches(k):
		step = -1
	default:
		return k, false
	}

	next := w.choice + step
	if columns == 1 {
		next = (next + len(entries)) % len(entries)
	}

	if next >= 0 && next < len(entries) {
		w.choice = next
	}

	return "", true
}

// menuView renders the menu, with its question as the title.
func (w Wrapper) menuView() string {
	entries, columns := w.menu()
	var body string
	if columns == 1 {
		options := make([]ui.Option, len(entries))
		for i, binding := range entries {
			options[i] = ui.Option{Text: binding.Help().Desc, Note: binding.Help().Key}
		}

		body = ui.Options(options, "", w.choice, min(menuWidth, w.width-6))
	} else {
		var b strings.Builder
		for i, binding := range entries {
			if i > 0 && i%columns == 0 {
				b.WriteByte('\n')
			}

			cell := " " + ui.MutedStyle.Render(binding.Help().Key) + " " + binding.Help().Desc
			if i == w.choice {
				cell = ui.Highlight(cell, gridCell)
			}

			b.WriteString(cell + strings.Repeat(" ", max(gridCell-lipgloss.Width(cell), 0)))
		}

		body = b.String()
	}

	hints := []key.Binding{keys.Bind("choose", keys.Common.Confirm), keys.Bind("close", keys.Common.Cancel)}
	return ui.Box(ui.BoldStyle.Render(w.question()), body+"\n\n"+renderKeys(hints, w.width-6, -1), ui.ColorPrimary)
}

// menuKeyAt returns the key of the menu entry on the screen at x, y, or "" when there is none.
func (w Wrapper) menuKeyAt(x, y int) string {
	box := w.menuView()
	entries, columns := w.menu()
	// the border comes before the entries, and also padding on the left
	row := y - w.questionTop(box) - 1
	column := x - (w.width-lipgloss.Width(box))/2 - 2
	if row < 0 || column < 0 || column >= lipgloss.Width(box)-4 {
		return ""
	}

	i := row
	if columns > 1 {
		if column/gridCell >= columns {
			return ""
		}

		i = row*columns + column/gridCell
	}

	if i >= len(entries) {
		return ""
	}

	return entries[i].Keys()[0]
}

// questionTop returns the screen line where box asks its question.
func (w Wrapper) questionTop(box string) int {
	return max((w.height-lipgloss.Height(w.footer())-lipgloss.Height(box))/3, 0)
}
