package community

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// Messages of posts and replies on their way to the server. They go through router.TargetMsg like other requests.
type (
	// undoMsg takes back the last post or reply that is still held
	undoMsg struct{}
	// heldMsg reports that the time to undo the outgoing post id is over
	heldMsg struct{ id sdk.CommunityPostId }
	// sentMsg reports that the outgoing post id is on the server as posted, or failed with err
	sentMsg struct {
		id     sdk.CommunityPostId
		posted *sdk.CommunityPost
		err    error
	}
)

// outgoing is a post or reply that isn't on the server yet. It shows in its place right away.
type outgoing struct {
	// post is what shows, with a negative id until the server gives it one
	post sdk.CommunityPost
	// replyTo is the post it replies to, nil for a new post. thread is the opened post that shows the reply.
	replyTo        *sdk.CommunityPost
	thread         sdk.CommunityPostId
	continueThread bool
	// reaction marks a reply with emoji, which has no draft to go back to
	reaction bool
	// held is true while the user can still undo it
	held bool
}

// draft returns the id of the draft that o came from.
func (o outgoing) draft() sdk.CommunityPostId {
	if o.replyTo == nil {
		return sdk.CommunityPostId{}
	}

	return o.replyTo.Id
}

// unsent reports whether post isn't on the server yet, so nothing can reply to it or change it.
func unsent(post sdk.CommunityPost) bool {
	return post.Id.Value() < 0
}

// queue shows o with text rich in its place, and sends it once the time to undo it is over. Only the last one can be
// undone, so the ones before it go out now.
func (s *Screen) queue(o outgoing, rich sdk.RichDetails) tea.Cmd {
	earlier := s.flush()
	owner := s.self
	if owner == nil {
		you, _ := sdk.NewNickname("you")
		owner = &sdk.UserDetails{Id: s.user.Id, Nickname: you}
	}

	s.queued++
	o.held = true
	o.post.Type, o.post.Id, o.post.Instant = "plain", sdk.NewCommunityPostId(-s.queued), time.Now()
	o.post.Rich, o.post.Owner = &rich, owner
	s.outbox = append(s.outbox, o)
	s.saveDraft(o.draft())
	s.refresh()

	what := "sending"
	if o.reaction {
		what += " " + rich.Markdown
	}

	id := o.post.Id
	return tea.Batch(earlier, s.content.status.Undoable(what+screen.UndoHint()), tea.Tick(ui.NoticeTime, func(time.Time) tea.Msg {
		return router.TargetMsg{Type: screen.TypeCommunity, Inner: heldMsg{id: id}}
	}))
}

// send sends the outgoing post i.
func (s *Screen) send(i int) tea.Cmd {
	s.outbox[i].held = false
	o, user := s.outbox[i], s.user
	return func() tea.Msg {
		msg := sentMsg{id: o.post.Id}
		switch {
		case o.replyTo != nil:
			replyTo := o.replyTo.Descriptor()
			msg.posted, msg.err = s.service.post(user, *o.post.Rich, &replyTo, o.continueThread)
		case o.post.Private:
			msg.posted, msg.err = s.service.postPrivate(user, *o.post.Rich)
		default:
			msg.posted, msg.err = s.service.post(user, *o.post.Rich, nil, false)
		}

		return router.TargetMsg{Type: screen.TypeCommunity, Inner: msg}
	}
}

// flush sends the held posts without waiting longer.
func (s *Screen) flush() tea.Cmd {
	var cmds []tea.Cmd
	for i, o := range s.outbox {
		if o.held {
			cmds = append(cmds, s.send(i))
		}
	}

	return tea.Batch(cmds...)
}

// Sending reports whether a post or reply isn't on the server yet.
func (s Screen) Sending() bool {
	return len(s.outbox) > 0
}

// undoable reports whether the user can take back the last post or reply.
func (s Screen) undoable() bool {
	return len(s.outbox) > 0 && s.outbox[len(s.outbox)-1].held
}

// take removes the outgoing post id. ok is false when a logout or an undo removed it before.
func (s *Screen) take(id sdk.CommunityPostId) (o outgoing, ok bool) {
	i := slices.IndexFunc(s.outbox, func(o outgoing) bool { return o.post.Id == id })
	if i < 0 {
		return outgoing{}, false
	}

	o = s.outbox[i]
	s.outbox = slices.Delete(s.outbox, i, i+1)
	return o, true
}

// undo takes back the last post or reply. Its text opens in the composer when the user is still where they wrote it.
func (s *Screen) undo() tea.Cmd {
	o, _ := s.take(s.outbox[len(s.outbox)-1].post.Id)
	s.restoreDraft(o)
	s.content.status.Set("")
	var open tea.Cmd
	here := s.mode == modeList && o.replyTo == nil || s.mode == modePost && o.replyTo != nil && s.details.Post.Id == o.thread
	if !o.reaction && here && !s.composing {
		if o.replyTo != nil {
			s.replyTo = *o.replyTo
		}

		open = s.openComposer()
	}

	s.refresh()
	return tea.Batch(open, s.peek())
}

// restoreDraft brings the text of o back as a draft. It goes before what the user wrote to the same post since.
func (s *Screen) restoreDraft(o outgoing) {
	if o.reaction {
		return
	}

	id, rich := o.draft(), *o.post.Rich
	s.private = s.private || o.post.Private
	if s.composing && s.editing == nil && s.drafting == id {
		s.setDraft(before(rich, s.draft()))
	} else {
		s.drafts[id] = before(rich, s.drafts[id])
	}

	s.saveDraft(id)
}

// before returns first with the text of second after it. The entities of second get new ids, since both count from 0.
func before(first, second sdk.RichDetails) sdk.RichDetails {
	if strings.TrimSpace(second.Markdown) == "" {
		return first
	}

	entities := make(map[sdk.RichEntityId]sdk.RichEntityDetails)
	maps.Copy(entities, first.Entities)
	text := entityPattern.ReplaceAllStringFunc(second.Markdown, func(markdown string) string {
		n, _ := strconv.ParseInt(entityPattern.FindStringSubmatch(markdown)[1], 10, 64)
		id := sdk.NewRichEntityId(n + int64(len(first.Entities)))
		entities[id] = second.Entities[sdk.NewRichEntityId(n)]
		return id.Markdown()
	})

	return sdk.RichDetails{Markdown: first.Markdown + "\n\n" + text, Entities: entities}
}

// sent puts a finished post in place of the outgoing one. A failed one goes back to its draft.
func (s *Screen) sent(msg sentMsg) tea.Cmd {
	selected, _ := s.selected()
	o, ok := s.take(msg.id)
	if !ok {
		return nil
	}

	done := screen.Send(screen.SentMsg{From: screen.TypeCommunity, Err: msg.err})
	if msg.err != nil {
		s.restoreDraft(o)
		s.refresh()
		s.content.status.Set(ui.DangerStyle.Render("not sent, " + screen.ErrorText(msg.err)))
		return tea.Batch(done, s.peek())
	}

	s.saveDraft(o.draft())
	post := o.post
	post.Id, post.AccessHash, post.Instant = msg.posted.Id, msg.posted.AccessHash, msg.posted.Instant
	what, reply := "reply sent", sdk.CommunityPostReply{Type: "single", Post: &post}
	var reload tea.Cmd
	switch {
	case o.replyTo == nil:
		what = "posted"
		// a refresh may have loaded it already
		if postIndex(s.posts, post.Id) < 0 {
			s.posts = slices.Insert(s.posts, 0, post)
		}
	case s.mode == modePost && s.details.Post.Id == o.thread:
		s.replies = append(s.replies, reply)
		reload = s.loadDetails(s.details.Post.Descriptor())
	default:
		delete(s.peeks, o.thread)
		if s.peeked != nil && s.peeked.Post.Id == o.thread {
			s.peeked.Replies.Data = append(s.peeked.Replies.Data, reply)
			reload = s.loadPeek(s.peeked.Post.Descriptor())
		}

		// reload the feed, since it lists who replied
		reload = tea.Batch(reload, s.poll())
	}

	s.refresh()
	// the cursor stays on the post when its id changes
	if selected.Id == msg.id {
		s.pending = &post.Id
		s.selectPending()
		// details load again and may order the replies another way
		if s.mode == modePost {
			s.pending = &post.Id
		}
	}

	if o.reaction {
		what = "sent " + post.Rich.Markdown
	}

	return tea.Batch(done, reload, s.peek(), s.content.status.Notice(what))
}
