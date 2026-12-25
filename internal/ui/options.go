package ui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Option is something to choose in a popup. Note is its key or what it is.
type Option struct {
	Text, Note string
}

// Options renders options width cells wide, one on each line, with the chosen one filled. The letters that match query
// stand out.
func Options(options []Option, query string, chosen, width int) string {
	lines := make([]string, len(options))
	for i, option := range options {
		text, note := mark(query, option.Text), ansi.Truncate(option.Note, width/2, "…")
		if i == chosen {
			lines[i] = Highlight(Spread(AccentStyle.Render("› ")+text, note, width), width)
		} else {
			lines[i] = Spread("  "+text, MutedStyle.Render(note), width)
		}
	}

	return strings.Join(lines, "\n")
}

// Popup frames up to rows of options around the chosen one. Without a title it tells the position in a longer list.
func Popup(title string, options []Option, query string, chosen, rows, width int) string {
	first, last := Window(chosen, len(options), rows)
	if title == "" {
		title = Count(chosen, len(options), rows)
	}

	return Box(title, Options(options[first:last], query, chosen-first, width), ColorPrimary)
}

// Window returns the range of n lines that shows chosen when only rows of them fit.
func Window(chosen, n, rows int) (first, last int) {
	first = max(chosen-rows+1, 0)
	return first, min(first+rows, n)
}

// Count tells the position of chosen in a list of n that is longer than rows, or nothing when all of it shows.
func Count(chosen, n, rows int) string {
	if n <= rows {
		return ""
	}

	return MutedStyle.Render(fmt.Sprintf("%d/%d", chosen+1, n))
}

// mark colors the letters of text that Fuzzy matches with query.
func mark(query, text string) string {
	letters, wanted := []rune(text), []rune(strings.ToLower(query))
	if len(wanted) == 0 {
		return text
	}

	same := func(at int) bool {
		for i, r := range wanted {
			if at+i >= len(letters) || unicode.ToLower(letters[at+i]) != r {
				return false
			}
		}

		return true
	}

	// the start of a word is a better match than the middle of one, like in Fuzzy
	start := -1
	for i := range letters {
		if !same(i) {
			continue
		}

		if i == 0 || letters[i-1] == ' ' {
			start = i
			break
		}

		if start < 0 {
			start = i
		}
	}

	if start >= 0 {
		end := start + len(wanted)
		return string(letters[:start]) + AccentStyle.Render(string(letters[start:end])) + string(letters[end:])
	}

	var b strings.Builder
	for _, r := range letters {
		if len(wanted) > 0 && unicode.ToLower(r) == wanted[0] {
			b.WriteString(AccentStyle.Render(string(r)))
			wanted = wanted[1:]
		} else {
			b.WriteRune(r)
		}
	}

	return b.String()
}
