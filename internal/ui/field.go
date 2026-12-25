package ui

import (
	"fmt"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// Field is an abstraction over textinput.Model for embedding it into ui package contract.
type Field struct {
	input *textinput.Model
	// Title shows in the top border.
	Title string
}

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
	switch msg.(type) {
	case FocusMsg:
		return f, f.input.Focus()
	case UnfocusMsg:
		f.input.Blur()
		return f, nil
	}

	model, cmd := f.input.Update(msg)
	*f.input = model
	return f, cmd
}

// Set replaces the text.
func (f *Field) Set(text string) {
	f.input.SetValue(text)
}

// View renders the input in a box. The title shows the length of the text once it gets close to the limit.
func (f *Field) View() string {
	title := f.Title
	if n, limit := utf8.RuneCountInString(f.Value()), f.input.CharLimit; limit > 0 && n > limit*4/5 {
		title += fmt.Sprintf(" · %d / %d", n, limit)
	}

	if f.input.Focused() {
		return Box(AccentStyle.Render(title), InputView(*f.input), ColorPrimary)
	}

	return Box(MutedStyle.Render(title), InputView(*f.input), ColorBorder)
}

// Value returns current filled string.
func (f *Field) Value() string {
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
