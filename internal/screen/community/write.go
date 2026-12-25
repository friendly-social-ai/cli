package community

import (
	"fmt"
	"log/slog"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/imagefile"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
	"github.com/charmbracelet/x/ansi"
)

// Messages of keys that open the composer or do something with what it holds.
type (
	composeMsg struct{}
	// newPostMsg opens the composer for a new post from any state
	newPostMsg    struct{}
	editMsg       struct{}
	submitMsg     struct{}
	closeMsg      struct{}
	discardMsg    struct{}
	previewMsg    struct{}
	attachDoneMsg struct{}
	pasteImageMsg struct{}
)

// Messages of requests that the composer starts.
type (
	// doneMsg reports a saved edit of post edited. On err the composer stays to try again.
	doneMsg struct {
		edited *sdk.CommunityPostId
		err    error
	}
	// attachedMsg reports the upload of image n of the draft. prompt marks an upload started from the path prompt.
	attachedMsg struct {
		n      int
		url    string
		err    error
		prompt bool
	}
	// friendsMsg carries the friends of user
	friendsMsg struct {
		user    *sdk.Authorization
		friends []sdk.UserDetails
	}
)

// write handles the messages about the composer. ok is false for any other message.
func (s *Screen) write(msg tea.Msg) (cmd tea.Cmd, ok bool) {
	c := &s.composer
	switch msg := msg.(type) {
	case composeMsg:
		// a reply goes to the selected post. Every item of a thread is a post, so the cursor is always on one.
		if s.mode == modePost {
			post, _ := s.cursorPost()
			return s.openComposer(&post), true
		}

		return s.openComposer(nil), true
	case newPostMsg:
		var left tea.Cmd
		if s.mode == modePost {
			left = s.leave()
		}

		return tea.Batch(left, s.openComposer(nil)), true
	case editMsg:
		post, _ := s.cursorPost()
		c.editing = &post.Id
		c.setDraft(*post.Rich)
		c.original = c.field.Value()
		return s.openComposer(nil), true
	case submitMsg, ui.WriteMsg:
		// a second reply to a post in a thread starts a new one, so it asks first
		if c.replyTo != nil && s.threadEnd(*c.replyTo) && s.answers() == 1 && !c.confirmThread {
			c.confirmThread = true
			return nil, true
		}

		c.confirmThread = false
		return s.submit(), true
	case doneMsg:
		return s.saved(msg), true
	case closeMsg:
		return s.dismiss(), true
	case ui.QuitMsg:
		if !msg.Discard {
			return s.dismiss(), true
		}

		c.field.SetValue("")
		s.closeComposer()
		s.refresh()
	case discardMsg:
		s.discard()
	case previewMsg:
		c.previewing, c.previewOffset = !c.previewing, 0
		if c.previewing {
			return s.loadDraftMedia(), true
		}
	case attachDoneMsg:
		// enter on a directory opens it
		if c.atFolder() {
			c.completePath()
			break
		}

		path := c.path()
		if dir, _ := imagefile.Split(path); dir != "" {
			c.attachDir = dir
		}

		return s.attachFile(path, true), true
	case pasteImageMsg:
		return s.attach(false, func(progress *transfer) (string, error) {
			return s.service.uploadClipboard(s.user, progress)
		}), true
	case tea.PasteMsg:
		return s.drop(msg.Content)
	case attachedMsg:
		return s.attached(msg), true
	case friendsMsg:
		// drop the friends of an account that logged out before they arrived
		if msg.user == s.user {
			c.friends = msg.friends
		}
	case saveDraftMsg:
		s.saving = false
		s.saveComposer()
	default:
		return c.update(msg)
	}

	return nil, true
}

// typeText gives msg to the open composer. The preview has no field to type in, so moves and scrolls scroll a long
// draft.
func (s *Screen) typeText(msg tea.Msg) tea.Cmd {
	if s.composer.previewing && s.scrollPreview(msg) || s.composer.locked() {
		return nil
	}

	cmd, changed := s.composer.input(msg)
	if changed {
		cmd = tea.Batch(cmd, s.saveSoon())
	}

	return cmd
}

// openComposer shows the composer with the draft of a reply to replyTo, or of a new post when it is nil. An edit is
// already in it. Typing goes to its text field in insert mode. It loads friends to mention.
func (s *Screen) openComposer(replyTo *sdk.CommunityPost) tea.Cmd {
	c := &s.composer
	c.open, c.replyTo = true, replyTo
	if c.editing == nil {
		c.setDraft(s.drafts[c.draftID()])
	}

	c.field.StartInsert()
	return s.loadFriends()
}

// closeComposer hides the composer. Its draft stays for the next one, except for an edit.
func (s *Screen) closeComposer() {
	if s.composer.drafting() {
		s.keepDraft()
	}

	s.composer.close()
}

// dismiss closes the composer when the user asks to. Closing drops an edit, so changes ask first.
func (s *Screen) dismiss() tea.Cmd {
	if s.composer.edited() {
		s.composer.confirmDiscard = true
		return nil
	}

	kept := s.composer.editing == nil
	s.closeComposer()
	s.refresh()
	if kept && s.hasDraft(s.composer.draftID()) {
		return s.content.status.Notice("draft kept")
	}

	return nil
}

// discard empties the composer, or drops the edit, once the user confirms it.
func (s *Screen) discard() {
	c := &s.composer
	switch {
	case !c.confirmDiscard:
		c.confirmDiscard = true
		return
	case c.editing != nil:
		s.closeComposer()
	default:
		c.field.SetValue("")
		s.forgetDraft(c.draftID())
	}

	c.confirmDiscard = false
}

// submit saves the edit, or sends the draft and closes the composer. The new post or reply gets selected.
func (s *Screen) submit() tea.Cmd {
	if s.user == nil {
		return nil
	}

	c := &s.composer
	rich := c.draft()
	if _, err := payload(rich); err != nil {
		return screen.Send(failedMsg{err: err})
	}

	if id := c.editing; id != nil {
		c.submitting = true
		c.unfocus()
		return s.request("saving", func() (tea.Msg, error) {
			return doneMsg{edited: id, err: s.service.edit(s.user, *id, rich)}, nil
		})
	}

	var o outgoing
	if c.replyTo != nil {
		o.replyTo, o.thread, o.continueThread = c.replyTo, s.details.Post.Id, s.continues(*c.replyTo)
	}

	o.post.Private = c.privatePost()
	s.forgetDraft(c.draftID())
	c.field.SetValue("")
	s.closeComposer()
	cmd := s.queue(o, rich)
	if s.mode == modePost {
		s.content.thread.Select(s.content.thread.Len() - 1)
	} else {
		s.content.feed.Select(0)
	}

	return tea.Batch(cmd, s.peek())
}

// saved closes the composer after an edit is on the server. On an error it stays to try again.
func (s *Screen) saved(msg doneMsg) tea.Cmd {
	s.composer.submitting = false
	if msg.err != nil {
		s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
		return s.composer.focus()
	}

	// the user may have left while it was saving, and write something else by now
	var focus tea.Cmd
	if s.composer.editing == msg.edited {
		s.closeComposer()
	} else {
		focus = s.composer.focus()
	}

	cmd := s.reload()
	return tea.Batch(focus, cmd, s.content.status.Notice("saved"))
}

// attach adds an image to the draft and runs upload, which returns the URL of the image. The image goes away if that
// fails. prompt keeps the path prompt open until it succeeds.
func (s *Screen) attach(prompt bool, upload func(*transfer) (string, error)) tea.Cmd {
	if s.user == nil {
		return nil
	}

	n, progress, err := s.composer.addImage()
	if err != nil {
		return screen.Send(failedMsg{err: err})
	}

	return s.request("uploading image", func() (tea.Msg, error) {
		url, err := upload(progress)
		return attachedMsg{n: n, url: url, err: err, prompt: prompt}, nil
	})
}

func (s *Screen) attachFile(path string, prompt bool) tea.Cmd {
	return s.attach(prompt, func(progress *transfer) (string, error) {
		return s.service.upload(s.user, path, progress)
	})
}

// attached puts the uploaded image into the draft.
func (s *Screen) attached(msg attachedMsg) tea.Cmd {
	c := &s.composer
	c.uploads--
	if c.uploads == 0 {
		c.transfers = nil
		s.content.status.Set("")
	}

	// a failed upload leaves the prompt open with its path, to fix it or try again
	if msg.err != nil {
		c.dropImage(msg.n)
		s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
		return c.focus()
	}

	c.images[msg.n] = "![](" + msg.url + ")"
	if msg.prompt && c.attaching {
		c.stopAttaching()
	}

	cmd := c.focus()
	if s.livePreview() {
		cmd = tea.Batch(cmd, s.loadDraftMedia())
	}

	return cmd
}

// drop uploads image files dropped onto the composer in place of pasting their paths. ok is false when text is
// anything else.
func (s *Screen) drop(text string) (cmd tea.Cmd, ok bool) {
	c := &s.composer
	if !c.open || c.previewing || c.locked() {
		return nil, false
	}

	paths := imagefile.Dropped(text)
	if paths == nil {
		return nil, false
	}

	var cmds []tea.Cmd
	if c.attaching {
		cmds = append(cmds, c.stopAttaching())
	}

	for _, path := range paths {
		cmds = append(cmds, s.attachFile(path, false))
	}

	return tea.Batch(cmds...), true
}

// loadFriends loads the friends the composer suggests to mention. On failure it only logs the error.
func (s Screen) loadFriends() tea.Cmd {
	if s.user == nil {
		return nil
	}

	user := s.user
	return func() tea.Msg {
		friends, err := s.service.friends(user)
		if err != nil {
			slog.Error("failed to load friends", "err", err)
			return nil
		}

		return router.TargetMsg{Type: screen.TypeCommunity, Inner: friendsMsg{user: user, friends: friends}}
	}
}

// keepDraft keeps the text of the composer for the next time the user writes to the same post.
func (s *Screen) keepDraft() {
	id := s.composer.draftID()
	if strings.TrimSpace(s.composer.field.Value()) == "" {
		s.forgetDraft(id)
		return
	}

	s.drafts[id] = s.composer.draft()
	s.saveDraft(id)
}

// forgetDraft drops the kept draft with id. Only a new post can be private, so dropping its draft resets private.
func (s *Screen) forgetDraft(id sdk.CommunityPostId) {
	delete(s.drafts, id)
	if id == (sdk.CommunityPostId{}) {
		s.composer.private = false
	}

	s.saveDraft(id)
}

// hasDraft reports whether an unsent reply to post id waits. The zero id stands for a new post.
func (s Screen) hasDraft(id sdk.CommunityPostId) bool {
	_, ok := s.drafts[id]
	return ok
}

// livePreview reports whether the draft shows as a post under the composer while the user types. A new post on a wide
// screen has the room for it.
func (s Screen) livePreview() bool {
	return s.mode == modeList && s.wide()
}

// loadDraftMedia loads the images and display math of the draft for its preview.
func (s Screen) loadDraftMedia() tea.Cmd {
	return s.loadMedia(media(richText(s.composer.draft())))
}

// composerView renders the composer docked under the thread, with the preview of the draft.
func (s Screen) composerView() string {
	c, width := s.composer, s.textWidth()
	// the draft grows up to the rows the preview shows
	view, title, note := c.view(width, s.previewRows())
	// the preview has no box, so its title goes above it
	if c.previewing {
		title += " · preview"
		if note != "" {
			title += " · " + note
		}

		view = ui.Rule(width) + "\n" + ui.MutedStyle.Render(ansi.Truncate(title, width, "…")) + "\n\n" + s.preview(richText(c.draft()))
		return "  " + strings.ReplaceAll(view, "\n", "\n  ")
	}

	if s.livePreview() && c.field.Value() != "" {
		body := ui.MutedStyle.Render("preview") + "\n\n" + s.body(richText(c.draft()), width)
		view += "\n\n  " + strings.ReplaceAll(body, "\n", "\n  ")
	}

	return view
}

// previewRows returns the number of lines the preview shows at once, half of the screen like a clipped post.
func (s Screen) previewRows() int {
	return max(s.height/2, 5)
}

// preview renders text as the post will look, from line previewOffset. It cuts a longer draft to previewRows lines and
// adds a position indicator.
func (s Screen) preview(text string) string {
	body := s.body(text, s.textWidth())
	lines := strings.Split(body, "\n")
	rows := s.previewRows()
	if len(lines) <= rows {
		return body
	}

	start := min(s.composer.previewOffset, len(lines)-rows)
	indicator := ui.MutedStyle.Render(fmt.Sprintf("lines %d-%d of %d · %s scroll", start+1, start+rows, len(lines), keys.Label(keys.Navigation.Down, keys.Navigation.Up, "/")))
	return strings.Join(lines[start:start+rows], "\n") + "\n" + indicator
}

// scrollPreview moves the preview by msg, a move, scroll, jump or wheel turn. It reports whether msg was one of them.
func (s *Screen) scrollPreview(msg tea.Msg) bool {
	last := max(lipgloss.Height(s.body(richText(s.composer.draft()), s.textWidth()))-s.previewRows(), 0)
	var direction ui.Direction
	step := 1
	switch msg := msg.(type) {
	case ui.MoveMsg:
		direction = msg.Direction
	case ui.WheelMsg:
		direction = msg.Direction
	case ui.ScrollMsg:
		direction, step = msg.Direction, max(s.previewRows()/2, 1)
	case ui.JumpMsg:
		direction, step = msg.Direction, last
	default:
		return false
	}

	if direction == ui.DirectionUp {
		step = -step
	}

	s.composer.previewOffset = max(min(s.composer.previewOffset+step, last), 0)
	return true
}
