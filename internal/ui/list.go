package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// moveStep is how many lines a move scrolls inside an item taller than the list.
const moveStep = 3

// List represents collection of elements that you can select and interact with. Items show in full, and the list
// scrolls by lines, so an item can be taller than the list.
type List struct {
	cursor int
	items  []Component

	// headings holds the line drawn above an item by its index. A heading can't be selected.
	headings map[int]string

	// height limits rendered lines. Zero means unlimited. scroll is the first visible line.
	height int
	scroll int

	// gap is the number of blank lines between items.
	gap int

	// width is the width of the list. The background of the selected item spans it. Zero means no background, for lists
	// of long text and for forms that mark the selection another way.
	width int

	// inactive mutes the selection, for a list beside the one that has the keys.
	inactive bool

	// top is the line of the screen where the list starts. rows holds the index of the item drawn on each line of the
	// last View, or -1 for a gap or a heading. ClickMsg uses both to find the clicked item.
	top  int
	rows []int
}

// NewList creates new List based on the list of items.
func NewList(items ...Component) *List {
	return &List{
		items: items,
	}
}

// Set replaces items keeping cursor position where possible and selects the item under cursor. The selected item stays
// on the same line of the screen, even when items above it change their height.
func (l *List) Set(items ...Component) {
	start, _ := l.span(l.cursor)
	below := start - l.scroll
	l.items = items
	l.cursor = max(min(l.cursor, len(items)-1), 0)
	start, _ = l.span(l.cursor)
	l.scroll = l.clamp(start - below)
	if len(items) > 0 {
		l.items[l.cursor], _ = l.items[l.cursor].Update(SelectMsg{})
	}
}

// Reset replaces items moving cursor to the first one.
func (l *List) Reset(items ...Component) {
	l.cursor, l.scroll = 0, 0
	l.Set(items...)
	l.scroll = 0
}

// Cursor returns index of the selected item.
func (l *List) Cursor() int {
	return l.cursor
}

// Select moves cursor to item i.
func (l *List) Select(i int) {
	l.move(i)
}

// SelectFocused moves cursor to item i and focus with it, so typing goes on in item i.
func (l *List) SelectFocused(i int) tea.Cmd {
	l.items[l.cursor], _ = l.items[l.cursor].Update(UnfocusMsg{})
	l.move(i)

	var cmd tea.Cmd
	l.items[l.cursor], cmd = l.items[l.cursor].Update(FocusMsg{})
	return cmd
}

// Position returns the selected item and the first visible line, to restore them later with SetPosition.
func (l *List) Position() (cursor, scroll int) {
	return l.cursor, l.scroll
}

// SetPosition selects item cursor and scrolls to line scroll, or as close as keeps the item on screen.
func (l *List) SetPosition(cursor, scroll int) {
	l.choose(max(min(cursor, len(l.items)-1), 0))
	l.scroll = l.clamp(scroll)
	l.reveal()
}

// choose selects item i without scrolling to it.
func (l *List) choose(i int) tea.Cmd {
	if i < 0 || i >= len(l.items) || i == l.cursor {
		return nil
	}

	cmds := make([]tea.Cmd, 2)
	l.items[l.cursor], cmds[0] = l.items[l.cursor].Update(UnselectMsg{})
	l.cursor = i
	l.items[l.cursor], cmds[1] = l.items[l.cursor].Update(SelectMsg{})

	return tea.Batch(cmds...)
}

// move selects item i and scrolls to it.
func (l *List) move(i int) tea.Cmd {
	cmd := l.choose(i)
	l.reveal()
	return cmd
}

// reveal scrolls just enough to show the whole selected item. An item taller than the list fills it.
func (l *List) reveal() {
	if l.height <= 0 {
		return
	}

	start, end := l.span(l.cursor)
	first, last := min(start, end-l.height), max(start, end-l.height)
	l.scroll = l.clamp(max(min(l.scroll, last), first))
}

// clamp returns the scroll closest to scroll that leaves no empty lines below the items.
func (l *List) clamp(scroll int) int {
	return max(min(scroll, l.total()-l.height), 0)
}

// span returns the lines item i takes with its heading, from start up to end. The gap after it doesn't count.
func (l *List) span(i int) (start, end int) {
	for j := 0; j <= i && j < len(l.items); j++ {
		if j > 0 {
			start = end + l.gap
		}

		end = start + l.lines(j)
	}

	return start, end
}

// lines returns the number of lines item i takes with its heading.
func (l *List) lines(i int) int {
	n := lipgloss.Height(l.items[i].View())
	if l.headings[i] != "" {
		n++
	}

	return n
}

// total returns the number of lines all items take.
func (l *List) total() int {
	_, end := l.span(len(l.items) - 1)
	return end
}

// at returns the item drawn on line, or the closest one before it.
func (l *List) at(line int) int {
	end := 0
	for i := range l.items {
		start := end
		if i > 0 {
			start += l.gap
		}

		if start > line {
			return i - 1
		}

		end = start + l.lines(i)
	}

	return max(len(l.items)-1, 0)
}

// step scrolls inside the selected item while it is taller than the list and has lines left in direction. It reports
// whether it scrolled.
func (l *List) step(direction Direction) bool {
	start, end := l.span(l.cursor)
	if l.height <= 0 || end-start <= l.height {
		return false
	}

	before := l.scroll
	if direction == DirectionDown {
		l.scroll = max(l.scroll, min(l.scroll+moveStep, end-l.height))
	} else {
		l.scroll = min(l.scroll, max(l.scroll-moveStep, start))
	}

	return l.scroll != before
}

// wheel scrolls the list by one line. The cursor moves only when it would leave the screen.
func (l *List) wheel(direction Direction) tea.Cmd {
	if l.height <= 0 {
		return nil
	}

	if direction == DirectionDown {
		l.scroll = l.clamp(l.scroll + 1)
	} else {
		l.scroll = l.clamp(l.scroll - 1)
	}

	start, end := l.span(l.cursor)
	switch {
	case end <= l.scroll:
		return l.choose(min(l.cursor+1, len(l.items)-1))
	case start >= l.scroll+l.height:
		return l.choose(l.at(l.scroll + l.height - 1))
	}

	return nil
}

// page scrolls by half of the list height and moves the cursor by as many lines, like CTRL-D in vim.
func (l *List) page(direction Direction) tea.Cmd {
	if l.height <= 0 {
		return nil
	}

	half := max(l.height/2, 1)
	if direction == DirectionUp {
		half = -half
	}

	start, _ := l.span(l.cursor)
	line := max(start, l.scroll) + half
	l.scroll = l.clamp(l.scroll + half)
	return l.choose(l.at(max(min(line, l.total()-1), 0)))
}

// Below returns the number of lines under the visible ones.
func (l *List) Below() int {
	if len(l.items) == 0 || l.height <= 0 {
		return 0
	}

	return max(l.total()-l.scroll-l.height, 0)
}

// Line returns the line of the screen where item i starts.
func (l *List) Line(i int) int {
	start, _ := l.span(i)
	return l.top + start - l.scroll
}

// AtEnd reports whether the last item is on screen, so the list can't scroll further down.
func (l *List) AtEnd() bool {
	return l.height <= 0 || l.scroll+l.height >= l.total()
}

// Len returns number of items.
func (l *List) Len() int {
	return len(l.items)
}

// SetGap sets number of blank lines between items.
func (l *List) SetGap(gap int) {
	l.gap = gap
}

// SetHeadings sets the lines drawn above items by item index.
func (l *List) SetHeadings(headings map[int]string) {
	l.headings = headings
}

// SetWidth sets the width that the background of the selected item spans.
func (l *List) SetWidth(width int) {
	l.width = width
}

// SetHeight limits List to provided number of lines. A new height keeps the selected item on screen.
func (l *List) SetHeight(height int) {
	if height != l.height {
		l.height = height
		l.reveal()
	}
}

// SetActive sets whether the list has the keys. The selection of an inactive list shows muted.
func (l *List) SetActive(active bool) {
	l.inactive = !active
}

// SetTop sets the line of the screen where List starts, so that ClickMsg finds the item under the click.
func (l *List) SetTop(top int) {
	l.top = top
}

func (l *List) Update(msg tea.Msg) (Component, tea.Cmd) {
	if len(l.items) == 0 {
		return l, nil
	}

	switch msg := msg.(type) {
	case MoveMsg:
		if l.step(msg.Direction) {
			return l, nil
		}

		if msg.Direction == DirectionUp {
			return l, l.move(l.cursor - 1)
		}

		return l, l.move(l.cursor + 1)
	case JumpMsg:
		if msg.Direction == DirectionUp {
			l.scroll = 0
			return l, l.choose(0)
		}

		l.scroll = l.clamp(l.total())
		return l, l.choose(len(l.items) - 1)
	case ScrollMsg:
		return l, l.page(msg.Direction)
	case ClickMsg:
		y := msg.Y - l.top
		if y < 0 || y >= len(l.rows) || l.rows[y] < 0 {
			return l, nil
		}

		i := l.rows[y]
		again := i == l.cursor
		return l, tea.Batch(l.move(i), func() tea.Msg {
			return ClickedMsg{Again: again}
		})
	case WheelMsg:
		return l, l.wheel(msg.Direction)
	}

	var cmd tea.Cmd
	l.items[l.cursor], cmd = l.items[l.cursor].Update(msg)
	return l, cmd
}

func (l *List) View() string {
	l.rows = l.rows[:0]
	if len(l.items) == 0 {
		return ""
	}

	var lines []string
	add := func(item int, line string) {
		lines = append(lines, line)
		l.rows = append(l.rows, item)
	}

	for i := range l.items {
		if i > 0 {
			for range l.gap {
				add(-1, "")
			}
		}

		if heading := l.headings[i]; heading != "" {
			add(-1, "  "+heading)
		}

		for line := range strings.SplitSeq(l.items[i].View(), "\n") {
			add(i, l.line(line, i == l.cursor))
		}
	}

	if l.height > 0 {
		l.scroll = l.clamp(l.scroll)
		end := min(l.scroll+l.height, len(lines))
		lines, l.rows = lines[l.scroll:end], l.rows[l.scroll:end]
	}

	return strings.Join(lines, "\n")
}

// line renders one line of an item with the marker and the background of the selected one.
func (l *List) line(line string, selected bool) string {
	switch {
	case !selected:
		return "  " + line
	case l.inactive:
		return inactiveMarker + line
	case l.width > 0:
		return listMarker + Highlight(line, l.width-lipgloss.Width(listMarker))
	}

	return listMarker + line
}
