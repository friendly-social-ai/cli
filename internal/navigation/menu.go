package navigation

import (
	"slices"

	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/ui"
)

// menuWidth is the width of a menu.
const menuWidth = 30

// choosing reports whether the current screen offers a menu, where the cursor moves and enter picks.
func (w Wrapper) choosing() bool {
	return !w.quitting && w.model.Choice()
}

// menu returns the entries of the menu, which are the actions of the screen besides the one that closes it.
func (w Wrapper) menu() []key.Binding {
	var entries []key.Binding
	for _, binding := range w.keys() {
		if binding.Enabled() && !slices.ContainsFunc(binding.Keys(), keys.Common.Cancel.Matches) {
			entries = append(entries, binding)
		}
	}

	return entries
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

	entries := w.menu()
	n, step := keys.Navigation, 0
	switch {
	case len(entries) == 0:
		return k, false
	case keys.Common.Confirm.Matches(k), n.Open.Matches(k):
		return entries[w.choice].Keys()[0], false
	case n.Down.Matches(k), keys.Common.NextSuggestion.Matches(k):
		step = 1
	case n.Up.Matches(k), keys.Common.PreviousSuggestion.Matches(k):
		step = -1
	default:
		return k, false
	}

	w.choice = (w.choice + step + len(entries)) % len(entries)
	return "", true
}

// menuView renders the menu, with its question as the title.
func (w Wrapper) menuView() string {
	entries := w.menu()
	options := make([]ui.Option, len(entries))
	for i, binding := range entries {
		options[i] = ui.Option{Text: binding.Help().Desc, Note: binding.Help().Key}
	}

	body := ui.Options(options, "", w.choice, min(menuWidth, w.width-6))
	hints := []key.Binding{keys.Bind("choose", keys.Common.Confirm), keys.Bind("close", keys.Common.Cancel)}
	return ui.Box(ui.BoldStyle.Render(w.question()), body+"\n\n"+renderKeys(hints, w.width-6, -1), ui.ColorPrimary)
}

// menuKeyAt returns the key of the menu entry on the screen at x, y, or "" when there is none.
func (w Wrapper) menuKeyAt(x, y int) string {
	box := w.menuView()
	entries := w.menu()
	// the border comes before the entries, and also padding on the left
	row := y - w.questionTop(box) - 1
	column := x - (w.width-lipgloss.Width(box))/2 - 2
	if row < 0 || column < 0 || column >= lipgloss.Width(box)-4 {
		return ""
	}

	if row >= len(entries) {
		return ""
	}

	return entries[row].Keys()[0]
}

// questionTop returns the screen line where box asks its question.
func (w Wrapper) questionTop(box string) int {
	return max((w.height-lipgloss.Height(w.footer())-lipgloss.Height(box))/3, 0)
}
