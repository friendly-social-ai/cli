package community

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/store"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// saveDelay is how long typing goes on before the draft is saved again.
const saveDelay = time.Second

// saveDraftMsg saves the draft in the composer while the user writes it.
type saveDraftMsg struct{}

// savedDraft is a draft as saved on disk. Post is the post it replies to, or 0 for a new post.
type savedDraft struct {
	Post    sdk.CommunityPostId `json:"post"`
	Rich    sdk.RichDetails     `json:"rich"`
	Private bool                `json:"private"`
}

func feedFile(user *sdk.Authorization) string {
	return fmt.Sprintf("feed-%d.json", user.Id.Value())
}

func draftFile(user *sdk.Authorization, post string) string {
	return fmt.Sprintf("draft-%d-%s.json", user.Id.Value(), post)
}

// logged logs a failure to save or load. The app works on without the saved data.
func logged(err error) {
	if err != nil {
		slog.Error("saved data", "err", err)
	}
}

// loadSaved brings back the drafts and the first page of the feed from the last run.
func (s *Screen) loadSaved() {
	names, err := store.Match(draftFile(s.user, "*"))
	logged(err)
	for _, name := range names {
		var saved savedDraft
		if err := store.Load(name, &saved); err != nil {
			logged(err)
			continue
		}

		s.drafts[saved.Post] = saved.Rich
		s.composer.private = s.composer.private || saved.Private
	}

	var page sdk.Cursor[sdk.CommunityPost]
	logged(store.Load(feedFile(s.user), &page))
	s.posts, s.next = page.Data, page.NextId
	s.content.feed.Reset(s.feedItems()...)
}

// saveFeed keeps the first page of the feed for the next start.
func (s Screen) saveFeed(page *sdk.Cursor[sdk.CommunityPost]) {
	if s.user != nil {
		logged(store.Save(feedFile(s.user), page))
	}
}

// saveDraft keeps what the user wrote to post for the next start, with what is still sending. It forgets an empty one.
func (s Screen) saveDraft(post sdk.CommunityPostId) {
	if s.user == nil {
		return
	}

	saved := savedDraft{Post: post, Rich: s.drafts[post], Private: post == sdk.CommunityPostId{} && s.composer.private}
	if s.composer.drafting() && s.composer.draftID() == post {
		saved.Rich = s.composer.draft()
	}

	for _, o := range s.outbox {
		if !o.reaction && o.draft() == post {
			saved.Rich = before(*o.post.Rich, saved.Rich)
			saved.Private = saved.Private || o.post.Private
		}
	}

	name := draftFile(s.user, fmt.Sprint(post.Value()))
	if strings.TrimSpace(saved.Rich.Markdown) == "" {
		logged(store.Remove(name))
		return
	}

	logged(store.Save(name, saved))
}

// saveComposer saves the draft in the composer. While it is closed there is none, and saving could delete a draft that
// another copy of the app wrote.
func (s Screen) saveComposer() {
	if s.composer.drafting() {
		s.saveDraft(s.composer.draftID())
	}
}

// saveSoon saves the draft in the composer in a moment, once for all keys typed until then.
func (s *Screen) saveSoon() tea.Cmd {
	if s.saving || s.composer.editing != nil {
		return nil
	}

	s.saving = true
	return tea.Tick(saveDelay, func(time.Time) tea.Msg {
		return router.TargetMsg{Type: screen.TypeCommunity, Inner: saveDraftMsg{}}
	})
}
