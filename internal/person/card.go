package person

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// largeWidth is the narrowest card with a large avatar.
const largeWidth = 40

// Card draws the profile of user wrapped to width: the avatar beside the nickname and notes, then the description and
// the interests. Empty notes are skipped.
func (f *Faces) Card(user sdk.UserDetails, width int, notes ...string) string {
	head := []string{ui.BoldStyle.Render(user.Nickname.Value())}
	if user.IsFrozen {
		notes = append(notes, ui.MutedStyle.Render("offline for over a month"))
	}

	if link := user.SocialLink.Value(); link != "" {
		notes = append(notes, ui.MutedStyle.Render(link))
	}

	for _, note := range notes {
		if lipgloss.Width(note) > 0 {
			head = append(head, note)
		}
	}

	size := Large
	if width < largeWidth {
		size = Small
	}

	beside := lipgloss.NewStyle().Width(max(width-size.Cols-2, 10)).Render(strings.Join(head, "\n"))
	parts := []string{lipgloss.JoinHorizontal(lipgloss.Top, f.View(&user, size), "  ", beside)}
	if text := strings.TrimSpace(user.Description.Value()); text != "" {
		parts = append(parts, f.markdown.Render(text, width))
	}

	if interests := user.Interests.Value(); len(interests) > 0 {
		labels := make([]string, len(interests))
		for i, interest := range interests {
			labels[i] = interest.Value()
		}

		parts = append(parts, ui.Chips(labels, width))
	}

	return strings.Join(parts, "\n\n")
}

// listRows is the height a card leaves for the heading and the list under it.
const listRows = 8

// Above cuts card to leave room for a list under it on a screen of height rows. A cut card ends in an ellipsis.
func Above(card string, height int) string {
	lines := strings.Split(card, "\n")
	rows := max(height-listRows, 2)
	if len(lines) <= rows {
		return card
	}

	return strings.Join(lines[:rows-1], "\n") + "\n" + ui.MutedStyle.Render("…")
}

// Common names the friends in common, up to three of them, or returns "" when there are none.
func Common(friends []sdk.UserDetails) string {
	if len(friends) == 0 {
		return ""
	}

	return "you both know " + Names(friends)
}

// Names lists the nicknames of users, up to three of them.
func Names(users []sdk.UserDetails) string {
	var names []string
	for _, user := range users[:min(len(users), 3)] {
		names = append(names, user.Nickname.Value())
	}

	list := strings.Join(names, ", ")
	if more := len(users) - len(names); more > 0 {
		list += fmt.Sprintf(" +%d", more)
	}

	return list
}
