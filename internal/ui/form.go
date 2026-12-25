package ui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
)

// FormWidth is the widest a form gets.
const FormWidth = 60

// FormField creates new Field with title in its border.
func FormField(title string, limit int) *Field {
	input := textinput.New()
	input.Prompt = ""
	input.CharLimit = limit
	field := NewField(input)
	field.Title = title
	return field
}

// FitFields sizes fields for a Form on a screen width cells wide.
func FitFields(fields []*Field, width int) {
	for _, field := range fields {
		// the marker, the border, the padding and the cursor take 7 columns
		field.input.SetWidth(max(min(width-4, FormWidth)-7, 10))
	}
}

// Form renders title and hint over list in the middle of a width x height area, with face to the left of them unless it
// is empty. A list that doesn't fit scrolls.
func Form(width, height int, face, title, hint string, list *List) string {
	inner := min(width-4, FormWidth)
	gutter := 0
	if face != "" {
		gutter = lipgloss.Width(face) + 2
	}

	head := lipgloss.NewStyle().Width(inner - gutter).PaddingLeft(2).Render(BoldStyle.Render(title) + "\n" + MutedStyle.Render(hint))
	if face != "" {
		// the picture breaks when lipgloss restyles its cells
		rows, lines := strings.Split(face, "\n"), strings.Split(head, "\n")
		for i := range lines {
			row := strings.Repeat(" ", gutter-2)
			if i < len(rows) {
				row = rows[i]
			}

			lines[i] = "  " + row + lines[i]
		}

		head = strings.Join(lines, "\n")
	}

	list.SetHeight(max(height-lipgloss.Height(head)-1, 3))
	view := head + "\n\n" + list.View()

	// a little above the middle looks centered
	above := max((height-lipgloss.Height(view))/3, 0)
	list.SetTop(above + lipgloss.Height(head) + 1)
	indent := strings.Repeat(" ", max((width-inner)/2, 0))
	return strings.Repeat("\n", above) + indent + strings.ReplaceAll(view, "\n", "\n"+indent)
}
