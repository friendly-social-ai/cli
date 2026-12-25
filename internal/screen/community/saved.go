package community

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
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

// savedPath returns the path of file name in the folder that also holds the login. The names carry the user id, so
// accounts don't mix.
func savedPath(name string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("community: failed to get user cache dir: %w", err)
	}

	return filepath.Join(dir, "friendly", name), nil
}

func feedFile(user *sdk.Authorization) string {
	return fmt.Sprintf("feed-%d.json", user.Id.Value())
}

func draftFile(user *sdk.Authorization, post string) string {
	return fmt.Sprintf("draft-%d-%s.json", user.Id.Value(), post)
}

// save writes data to file name, readable only by the user. It replaces the file in one step, so a crash can't leave
// half of it.
func save(name string, data any) error {
	path, err := savedPath(name)
	if err != nil {
		return err
	}

	content, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("community: failed to marshal %s: %w", name, err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("community: failed to create save folder: %w", err)
	}

	f, err := os.CreateTemp(filepath.Dir(path), "tmp-*")
	if err != nil {
		return fmt.Errorf("community: failed to save %s: %w", name, err)
	}

	_, err = f.Write(content)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}

	if err != nil {
		return fmt.Errorf("community: failed to save %s: %w", name, errors.Join(err, os.Remove(f.Name())))
	}

	return nil
}

// load reads file name into data. A missing file leaves data as it is.
func load(name string, data any) error {
	path, err := savedPath(name)
	if err != nil {
		return err
	}

	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err == nil {
		err = json.Unmarshal(content, data)
	}

	if err != nil {
		return fmt.Errorf("community: failed to load %s: %w", name, err)
	}

	return nil
}

// remove deletes the saved files that match pattern.
func remove(pattern string) error {
	paths, err := matching(pattern)
	for _, path := range paths {
		if e := os.Remove(path); !errors.Is(e, fs.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}

	return err
}

// matching returns the paths of the saved files that match pattern.
func matching(pattern string) ([]string, error) {
	path, err := savedPath(pattern)
	if err != nil {
		return nil, err
	}

	return filepath.Glob(path)
}

// logged logs a failure to save or load. The app works on without the saved data.
func logged(err error) {
	if err != nil {
		slog.Error("saved data", "err", err)
	}
}

// loadSaved brings back the drafts and the first page of the feed from the last run.
func (s *Screen) loadSaved() {
	paths, err := matching(draftFile(s.user, "*"))
	logged(err)
	for _, path := range paths {
		var saved savedDraft
		if err := load(filepath.Base(path), &saved); err != nil {
			logged(err)
			continue
		}

		s.drafts[saved.Post] = saved.Rich
		s.private = s.private || saved.Private
	}

	var page sdk.Cursor[sdk.CommunityPost]
	logged(load(feedFile(s.user), &page))
	s.posts, s.next = page.Data, page.NextId
	s.content.feed.Reset(s.feedItems()...)
}

// saveFeed keeps the first page of the feed for the next start.
func (s Screen) saveFeed(page *sdk.Cursor[sdk.CommunityPost]) {
	if s.user != nil {
		logged(save(feedFile(s.user), page))
	}
}

// saveDraft keeps what the user wrote to post for the next start, with what is still sending. It forgets an empty one.
func (s Screen) saveDraft(post sdk.CommunityPostId) {
	if s.user == nil {
		return
	}

	saved := savedDraft{Post: post, Rich: s.drafts[post], Private: post == sdk.CommunityPostId{} && s.private}
	if s.composing && s.editing == nil && s.drafting == post {
		saved.Rich = s.draft()
	}

	for _, o := range s.outbox {
		if !o.reaction && o.draft() == post {
			saved.Rich = before(*o.post.Rich, saved.Rich)
			saved.Private = saved.Private || o.post.Private
		}
	}

	name := draftFile(s.user, fmt.Sprint(post.Value()))
	if strings.TrimSpace(saved.Rich.Markdown) == "" {
		logged(remove(name))
		return
	}

	logged(save(name, saved))
}

// saveComposer saves the draft in the composer. While it is closed there is none, and saving could delete a draft that
// another copy of the app wrote.
func (s Screen) saveComposer() {
	if s.composing && s.editing == nil {
		s.saveDraft(s.drafting)
	}
}

// saveSoon saves the draft in the composer in a moment, once for all keys typed until then.
func (s *Screen) saveSoon() tea.Cmd {
	if s.saving || s.editing != nil {
		return nil
	}

	s.saving = true
	return tea.Tick(saveDelay, func(time.Time) tea.Msg {
		return router.TargetMsg{Type: screen.TypeCommunity, Inner: saveDraftMsg{}}
	})
}
