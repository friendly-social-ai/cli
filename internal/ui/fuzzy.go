package ui

import "strings"

// Fuzzy reports how well text matches query, ignoring case. Lower is better: 0 for a text that starts with query, 1 for
// a word that does, 2 for query anywhere, and 3 for its letters in order. ok is false when text doesn't match.
func Fuzzy(query, text string) (rank int, ok bool) {
	query, text = strings.ToLower(query), strings.ToLower(text)
	switch {
	case strings.HasPrefix(text, query):
		return 0, true
	case strings.Contains(text, " "+query):
		return 1, true
	case strings.Contains(text, query):
		return 2, true
	}

	for _, r := range query {
		i := strings.IndexRune(text, r)
		if i < 0 {
			return 0, false
		}

		text = text[i+len(string(r)):]
	}

	return 3, true
}
