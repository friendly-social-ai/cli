package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	// NoticeTime is how long a notice stays in the status. The user can undo a skip or a sent post for as long.
	NoticeTime = 4 * time.Second
	// busyDelay is how long work goes on before the status shows it, so quick work doesn't flicker
	busyDelay = 150 * time.Millisecond
)

// Status is a short line about the state of a screen, shown in the header. A busy status is work in progress, like
// loading, and shows a spinner.
type Status struct {
	text string
	busy bool
	// since is when the work in progress started
	since time.Time

	// gen counts changes of the status, so that an expiring notice clears only itself
	gen int
}

// NewStatus returns empty Status.
func NewStatus() *Status {
	return &Status{}
}

// Set shows text, like a failure or a notice.
func (s *Status) Set(text string) {
	s.text, s.busy = text, false
	s.gen++
}

// Busy shows text as work in progress until the next Set or Busy.
func (s *Status) Busy(text string) {
	if !s.busy {
		s.since = time.Now()
	}

	s.text, s.busy = text, true
	s.gen++
}

// Done clears work in progress. A notice or a failure stays.
func (s *Status) Done() {
	if s.busy {
		s.Set("")
	}
}

// Notice tells for a few seconds that something worked. The command it returns clears the text then, unless something else
// replaced it.
func (s *Status) Notice(text string) tea.Cmd {
	return s.brief(AccentStyle.Render("✓ ") + MutedStyle.Render(text))
}

// Undoable tells what is about to happen for as long as the user can undo it.
func (s *Status) Undoable(text string) tea.Cmd {
	return s.brief(MutedStyle.Render(text))
}

// brief shows text until NoticeTime is over.
func (s *Status) brief(text string) tea.Cmd {
	s.Set(text)
	gen := s.gen
	return tea.Tick(NoticeTime, func(time.Time) tea.Msg {
		return ExpireMsg{status: s, gen: gen}
	})
}

// ExpireMsg ends a notice. The router applies it, so it reaches the status of any screen.
type ExpireMsg struct {
	status *Status
	gen    int
}

// Apply clears the notice when the status still shows it.
func (m ExpireMsg) Apply() {
	if m.status.gen == m.gen {
		m.status.Set("")
	}
}

// Value returns the text, empty when there is nothing to report.
func (s *Status) Value() string {
	return s.text
}

// Loading reports whether the status is work in progress.
func (s *Status) Loading() bool {
	return s.busy
}

// Slow reports whether the work in progress takes long enough to show.
func (s *Status) Slow() bool {
	return s.busy && time.Since(s.since) >= busyDelay
}
