package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// Field is an abstraction over textinput.Model for embedding it into ui package contract.
type Field struct {
	input *textinput.Model
	// Title shows in the top border.
	Title string
	// Check tells what is wrong with the text, or "" when nothing is. problem is what it told last, which shows after
	// the title until the text changes.
	Check   func(text string) string
	problem string
	// Breaks keeps line breaks, which the input can't hold. It shows them as lineBreak.
	Breaks bool
}

// lineBreak stands for a line break in a field that keeps them.
const lineBreak = "↵"

// NewField creates new Field based on provided textinput.Model.
func NewField(input textinput.Model) *Field {
	input.Blur()
	input.SetVirtualCursor(false)
	styles := input.Styles()
	styles.Focused.Placeholder = MutedStyle
	styles.Blurred.Placeholder = MutedStyle
	input.SetStyles(styles)

	return &Field{
		input: &input,
	}
}

func (f *Field) Update(msg tea.Msg) (Component, tea.Cmd) {
	if paste, ok := msg.(tea.PasteMsg); ok && f.Breaks {
		paste.Content = strings.NewReplacer("\r\n", lineBreak, "\n", lineBreak, "\r", lineBreak).Replace(paste.Content)
		msg = paste
	}

	switch msg.(type) {
	case FocusMsg:
		return f, f.input.Focus()
	case UnfocusMsg:
		f.input.Blur()
		// an empty field shows no problem until the user submits the form
		if f.Value() != "" {
			f.Valid()
		}

		return f, nil
	}

	before := f.Value()
	model, cmd := f.input.Update(msg)
	*f.input = model
	if f.Value() != before {
		f.problem = ""
	}

	return f, cmd
}

// Valid checks the text and shows what is wrong with it.
func (f *Field) Valid() bool {
	f.problem = ""
	if f.Check != nil {
		f.problem = f.Check(f.Value())
	}

	return f.problem == ""
}

// Set replaces the text.
func (f *Field) Set(text string) {
	if f.Breaks {
		text = strings.ReplaceAll(text, "\n", lineBreak)
	}

	f.input.SetValue(text)
	f.problem = ""
}

// Invalid checks fields and returns the index of the first one with a problem, or -1.
func Invalid(fields []*Field) int {
	first := -1
	for i, field := range fields {
		if !field.Valid() && first < 0 {
			first = i
		}
	}

	return first
}

// View renders the input in a box. The title shows the length of the text once it gets close to the limit.
func (f *Field) View() string {
	title := f.Title
	if n, limit := utf8.RuneCountInString(f.Value()), f.input.CharLimit; limit > 0 && n > limit*4/5 {
		title += fmt.Sprintf(" · %d / %d", n, limit)
	}

	switch {
	case f.problem != "":
		return Box(DangerStyle.Render(title+" · "+f.problem), InputView(*f.input), ColorDanger)
	case f.input.Focused():
		return Box(AccentStyle.Render(title), InputView(*f.input), ColorPrimary)
	}

	return Box(MutedStyle.Render(title), InputView(*f.input), ColorBorder)
}

// Value returns current filled string.
func (f *Field) Value() string {
	if f.Breaks {
		return strings.ReplaceAll(f.input.Value(), lineBreak, "\n")
	}

	return f.input.Value()
}

// Raw returns underlying textinput.Model.
func (f *Field) Raw() *textinput.Model {
	return f.input
}

// Filled reports whether any of fields has text.
func Filled(fields []*Field) bool {
	for _, field := range fields {
		if field.Value() != "" {
			return true
		}
	}

	return false
}
