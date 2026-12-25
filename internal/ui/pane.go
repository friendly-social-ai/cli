package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Pane shows text beside a list. The text can be taller than the screen, so it scrolls.
type Pane struct {
	of            any
	offset        int
	height, total int
}

// NewPane creates new Pane.
func NewPane() *Pane {
	return &Pane{}
}

// Update scrolls the pane by a ScrollMsg or a WheelMsg.
func (p *Pane) Update(msg tea.Msg) {
	switch msg := msg.(type) {
	case ScrollMsg:
		p.scroll(msg.Direction, max(p.height/2, 1))
	case WheelMsg:
		p.scroll(msg.Direction, 1)
	}
}

func (p *Pane) scroll(direction Direction, lines int) {
	if direction == DirectionUp {
		lines = -lines
	}

	p.offset = max(min(p.offset+lines, p.total-p.height), 0)
}

// View renders the lines of text that fit in height. of tells what the text is about, and the pane goes back to the top
// when it changes.
func (p *Pane) View(of any, text string, height int) string {
	if of != p.of {
		p.of, p.offset = of, 0
	}

	lines := strings.Split(text, "\n")
	p.height, p.total = height, len(lines)
	p.scroll(DirectionDown, 0)
	end := min(p.offset+height, len(lines))
	return More(strings.Join(lines[p.offset:end], "\n"), len(lines)-end)
}

// More puts the number of lines below view in place of its last line. It returns view as it is when there are none.
func More(view string, below int) string {
	if below <= 0 {
		return view
	}

	// the replaced line counts too
	lines := strings.Split(view, "\n")
	lines[len(lines)-1] = ansi.ResetStyle + "  " + MutedStyle.Render(fmt.Sprintf("↓ %d more lines", below+1))
	return strings.Join(lines, "\n")
}
