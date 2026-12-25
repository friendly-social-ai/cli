package navigation

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/ui"
)

const (
	// paletteTop is the screen line the palette starts at, right under the tabs.
	paletteTop = 2
	// paletteRows is the most matches the palette shows at once.
	paletteRows = 10
)

// palette searches the actions of the current screen, the tabs and the friends of the user.
type palette struct {
	input   textinput.Model
	entries []paletteEntry
	chosen  int
}

// paletteEntry is an action, a tab or a friend in the palette. note is its key or what it is.
type paletteEntry struct {
	title, note string
	run         func(Wrapper) (Wrapper, tea.Cmd)
}

func (w Wrapper) openPalette() (Wrapper, tea.Cmd) {
	input := textinput.New()
	input.Prompt = ""
	input.SetVirtualCursor(false)
	input.Placeholder = "search actions and friends"
	styles := input.Styles()
	styles.Focused.Placeholder = ui.MutedStyle
	input.SetStyles(styles)

	var entries []paletteEntry
	seen := make(map[string]bool)
	for _, binding := range w.keys() {
		if !binding.Enabled() {
			continue
		}

		seen[binding.Help().Desc] = true
		entries = append(entries, paletteEntry{binding.Help().Desc, binding.Help().Key, func(w Wrapper) (Wrapper, tea.Cmd) {
			return w.press(binding.Keys()[0])
		}})
	}

	for _, entry := range w.model.Entries() {
		if !seen[entry.Title] {
			entries = append(entries, paletteEntry{entry.Title, entry.Note, func(w Wrapper) (Wrapper, tea.Cmd) {
				return w, entry.Open(w.model.Current())
			}})
		}
	}

	entries = append(entries,
		paletteEntry{"help", keys.Navigation.Help.Key(), func(w Wrapper) (Wrapper, tea.Cmd) {
			w.help, w.helpOffset = true, 0
			return w, nil
		}},
		paletteEntry{"quit", keys.Navigation.Quit.Key(), func(w Wrapper) (Wrapper, tea.Cmd) {
			return w.quit()
		}})

	cmd := input.Focus()
	w.palette = &palette{input: input, entries: entries}
	return w, cmd
}

// matches returns the entries that match the query, the best ones first.
func (p *palette) matches() []paletteEntry {
	query := strings.TrimSpace(p.input.Value())
	if query == "" {
		return p.entries
	}

	ranks := make([][]paletteEntry, 4)
	for _, entry := range p.entries {
		if rank, ok := ui.Fuzzy(query, entry.title); ok {
			ranks[rank] = append(ranks[rank], entry)
		}
	}

	return slices.Concat(ranks...)
}

// updatePalette handles msg while the palette is open. It reports false for messages meant for the screen below.
func (w Wrapper) updatePalette(msg tea.Msg) (Wrapper, tea.Cmd, bool) {
	p := w.palette
	matches := p.matches()
	run := func(i int) (Wrapper, tea.Cmd, bool) {
		w.palette = nil
		if i >= len(matches) {
			return w, nil, true
		}

		w, cmd := matches[i].run(w)
		return w, cmd, true
	}

	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		k := msg.String()
		switch {
		case k == "ctrl+c":
			w.palette = nil
			w, cmd := w.leave()
			return w, cmd, true
		case keys.Common.Cancel.Matches(k), keys.Navigation.Palette.Matches(k):
			w.palette = nil
			return w, nil, true
		case keys.Common.Confirm.Matches(k):
			return run(p.chosen)
		case keys.Common.NextSuggestion.Matches(k):
			p.chosen = (p.chosen + 1) % max(len(matches), 1)
			return w, nil, true
		case keys.Common.PreviousSuggestion.Matches(k):
			p.chosen = (p.chosen - 1 + max(len(matches), 1)) % max(len(matches), 1)
			return w, nil, true
		}
	case tea.MouseClickMsg:
		first, last := ui.Window(p.chosen, len(matches), w.paletteRows())
		// the border, the query and a blank line come before the matches
		if i := first + msg.Y - paletteTop - 3; i >= first && i < last {
			return run(i)
		}

		w.palette = nil
		return w, nil, true
	case tea.MouseMsg:
		return w, nil, true
	case tea.PasteMsg:
	default:
		// the blinking cursor of the query needs its messages, and the screen below ignores them
		var cmd, below tea.Cmd
		p.input, cmd = p.input.Update(msg)
		if _, resized := msg.(tea.WindowSizeMsg); resized {
			return w, cmd, false
		}

		w.model, below = w.model.Update(msg)
		return w, tea.Batch(cmd, below), true
	}

	before := p.input.Value()
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	if p.input.Value() != before {
		p.chosen = 0
	}

	return w, cmd, true
}

// paletteRows returns how many matches fit between the tabs and the footer.
func (w Wrapper) paletteRows() int {
	return max(min(paletteRows, w.height-paletteTop-7), 1)
}

func (w Wrapper) paletteView() string {
	p := w.palette
	width := min(w.width-6, 56)
	p.input.SetWidth(width - 1)

	matches := p.matches()
	first, last := ui.Window(p.chosen, len(matches), w.paletteRows())
	lines := []string{ui.InputView(p.input), ""}
	options := make([]ui.Option, last-first)
	for i, entry := range matches[first:last] {
		options[i] = ui.Option{Text: entry.title, Note: entry.note}
	}

	lines = append(lines, ui.Options(options, strings.TrimSpace(p.input.Value()), p.chosen-first, width))
	if len(matches) == 0 {
		lines = append(lines[:2], ui.MutedStyle.Render("  nothing matches"))
	}

	body := lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n"))
	return ui.Box(ui.Count(p.chosen, len(matches), w.paletteRows()), body, ui.ColorPrimary)
}
