package community

import (
	"context"
	"fmt"
	"image"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/browser"
	"git.getfriend.ly/ai/cli/internal/imagefile"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	"git.getfriend.ly/ai/cli/internal/store"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// maxDownloads is the number of post images that load at once.
const maxDownloads = 4

type mode int

const (
	modeList mode = iota
	modePost
)

// OpenMsg asks community screen to open post. It shows right away, and its details load after. From is the screen
// that asked, empty for the community screen itself.
type OpenMsg struct {
	Post sdk.CommunityPost
	From screen.Type
}

// Messages produced by key actions of the screen.
type (
	attachMsg       struct{}
	pickMsg         struct{}
	cancelPickMsg   struct{}
	openLinkMsg     struct{ url string }
	openImageMsg    struct{ url string }
	attachDoneMsg   struct{}
	cancelAttachMsg struct{}
	completePathMsg struct{}
	pasteImageMsg   struct{}
	cancelDeleteMsg struct{}
	submitMsg       struct{}
	cancelThreadMsg struct{}
	refreshMsg      struct{}
	moreMsg         struct{}
	backMsg         struct{}
	rootMsg         struct{}
	editMsg         struct{}
	deleteMsg       struct{}
	shareMsg        struct{}
	composeMsg      struct{}
	reactMsg        struct{}
	cancelReactMsg  struct{}
	// reactWithMsg replies to the post picked by reactMsg with emoji
	reactWithMsg struct{ emoji string }
	// newPostMsg opens the composer for a new post from any state
	newPostMsg         struct{}
	closeMsg           struct{}
	previewMsg         struct{}
	menuMsg            struct{}
	closeMenuMsg       struct{}
	discardMsg         struct{}
	cancelDiscardMsg   struct{}
	filterMsg          struct{}
	filterDoneMsg      struct{}
	clearFilterMsg     struct{}
	authorMsg          struct{ owner sdk.UserDetails }
	completeMsg        struct{}
	mentionMsg         struct{}
	privateMsg         struct{}
	hideSuggestionsMsg struct{}
	// chooseMsg moves the chosen shortcode suggestion by step
	chooseMsg struct{ step int }
	// replyJumpMsg selects the first post of the next or previous reply in direction
	replyJumpMsg struct{ direction ui.Direction }
	// copyMsg puts text in the clipboard. what names the copied thing in the notice.
	copyMsg struct{ text, what string }
)

// Messages produced by requests. Requests wrap them into router.TargetMsg so they reach this screen even after the user leaves.
type (
	listMsg struct {
		page   *sdk.Cursor[sdk.CommunityPost]
		append bool
	}
	// polledMsg carries the first page of posts that the poll loaded in the background
	polledMsg struct {
		page *sdk.Cursor[sdk.CommunityPost]
	}
	detailsMsg struct{ details *sdk.CommunityPostDetails }
	// restedMsg reports that the cursor of the feed rested on post, so its preview loads
	restedMsg struct{ post sdk.CommunityPostId }
	// peekedMsg carries the details of post for its preview, or nil when they failed to load
	peekedMsg struct {
		post    sdk.CommunityPostId
		details *sdk.CommunityPostDetails
	}
	// repliesMsg carries the next page of replies to post
	repliesMsg struct {
		post sdk.CommunityPostId
		page *sdk.Cursor[sdk.CommunityPostReply]
	}
	// doneMsg reports a saved edit of post edited. On err the composer stays to try again.
	doneMsg struct {
		edited *sdk.CommunityPostId
		err    error
	}
	// openedMsg reports that an image was opened in the image viewer.
	openedMsg struct{}
	// deletedMsg reports that deleting post id finished, or failed with err.
	deletedMsg struct {
		id  sdk.CommunityPostId
		err error
	}
	// sharedMsg reports that sharing or unsharing finished, or failed with err.
	sharedMsg struct {
		shared bool
		err    error
	}
	// attachedMsg reports the upload of image n of the draft. prompt marks an upload started from the path prompt.
	attachedMsg struct {
		n      int
		url    string
		err    error
		prompt bool
	}
	imageMsg struct {
		url        string
		img        image.Image
		math       bool
		id         uint32
		cols, rows int
		upload     string
		// drawing is the half-block drawing of img when there are no terminal graphics, kept in rendered under key
		drawing, key string
	}
	failedMsg struct{ err error }
	// friendsMsg carries the friends of user
	friendsMsg struct {
		user    *sdk.Authorization
		friends []sdk.UserDetails
	}
)

// picture is an image or rendered display math of a post. img is nil when the download or render failed. A non-zero
// id means terminal graphics holds the upload and shows it as a cols x rows placeholder. cancel stops the download.
type picture struct {
	cancel     context.CancelFunc
	img        image.Image
	math       bool
	done       bool
	id         uint32
	cols, rows int
}

// postView is an opened post with its replies and list position, kept while the user opens one of its replies or
// its parent.
type postView struct {
	details        *sdk.CommunityPostDetails
	replies        []sdk.CommunityPostReply
	repliesNext    *sdk.CursorId
	cursor, scroll int
}

// Screen is a model of community screen. It shows the feed and a thread, which is a post with its replies. A wide
// screen shows both, and the thread previews the selected post until the user opens it.
type Screen struct {
	service  *Service
	graphics *ui.Graphics
	faces    *person.Faces
	// hideImages shows images as [image] without downloading them
	hideImages bool
	markdown   *ui.Markdown
	user       *sdk.Authorization
	// self is the profile of user, nil until it loads
	self *sdk.UserDetails
	mode mode

	posts []sdk.CommunityPost
	next  *sdk.CursorId
	// fresh is the number of posts on the first page that the list doesn't have yet. The poll updates it every refresh.
	fresh int

	details     *sdk.CommunityPostDetails
	replies     []sdk.CommunityPostReply
	repliesNext *sdk.CursorId

	// peeked is the post that a wide screen previews beside the feed. peeks caches the threads of the posts around the
	// cursor until the feed reloads, and peeking holds the ones that are loading. None of this marks a post read.
	peeked  *sdk.CommunityPostDetails
	peeks   map[sdk.CommunityPostId]*sdk.CommunityPostDetails
	peeking map[sdk.CommunityPostId]bool

	// pictures holds post images by URL and display math by mathKey, rendered caches half-block drawings of images by
	// URL and size.
	pictures map[string]*picture
	rendered map[string]string
	// slots is full while maxDownloads images load
	slots chan struct{}

	// composing shows the text field above the list. editing is the post it edits, nil for a new post or reply.
	// replyTo is the post a reply goes to in post mode.
	composing bool
	editing   *sdk.CommunityPostId
	replyTo   sdk.CommunityPost
	// previewing shows the draft rendered as markdown in place of the text field, from line previewOffset
	previewing    bool
	previewOffset int
	// menu shows the composer actions with single keys in place of typing
	menu bool
	// confirmDiscard asks to press the key again before the draft is gone
	confirmDiscard bool
	// confirmThread asks to send again before a reply starts a new thread
	confirmThread bool
	// reactTo is the post that gets a quick reply while the user picks one. reaction is the picked emoji while it waits
	// for a confirmation.
	reactTo  *sdk.CommunityPost
	reaction string
	// original is the text of the edited post before any change
	original string
	// drafts keeps unsent drafts by the post they reply to. A new post has the zero id. drafting is the id of the
	// draft in the composer.
	drafts   map[sdk.CommunityPostId]sdk.RichDetails
	drafting sdk.CommunityPostId
	// saving is true while typed text waits to be saved
	saving bool
	// loaded tells that the details of the opened post arrived
	loaded bool
	// suggestion is the chosen shortcode, mention or path completion. hidden is the query, with its : or @, that esc hid
	// suggestions for.
	suggestion int
	hidden     string
	// images holds markdown of draft images by the number of their [image N] token, "" while uploading. nextImage
	// numbers the next one, and uploads counts uploads in flight.
	images    map[int]string
	nextImage int
	uploads   int
	// transfers counts the bytes of the running uploads, and of the ones that finished while others still run
	transfers []*transfer
	// mentions holds the friends of the draft mention tokens by token. friends are the ones the composer suggests.
	mentions map[string]sdk.UserDetails
	friends  []sdk.UserDetails
	// private makes a new post visible only to its owner and the users it mentions. It stays with the draft, and counts
	// only while the draft mentions someone.
	private bool
	// outbox holds the posts and replies that aren't on the server yet, oldest first. queued counts them to number the
	// next one.
	outbox []outgoing
	queued int64
	// submitting is true while an edit saves. The composer takes no keys while it saves or an upload runs.
	submitting bool
	// files are completions of the path typed into the attach prompt, and fileInfo describes the file it points to.
	// The prompt starts in attachDir, the directory of the last attached file.
	files     []string
	fileInfo  string
	attachDir string

	confirmDelete bool
	// deleting hides delete while a delete runs
	deleting bool
	// sharing hides share while a share or unshare runs
	sharing     bool
	loadingMore bool
	attaching   bool
	picking     bool

	// from is the screen that opened the thread, to return to it. It is empty for a post opened from the feed.
	from screen.Type
	// pending is the post to select once the next load arrives
	pending *sdk.CommunityPostId
	// stack keeps posts the user opened replies from, so going up to one returns to its position
	stack []postView

	content struct {
		status *ui.Status
		filter *ui.Filter
		field  *ui.Editor
		prompt *ui.Field
		feed   *ui.List
		thread *ui.List
		links  *ui.List
	}

	width  int
	height int
}

// New creates new Screen from Service. It draws images with graphics when it is not nil, and with half-blocks
// otherwise. With hideImages it shows no images. It draws avatars with faces. The composer indents by indent spaces.
func New(service *Service, graphics *ui.Graphics, faces *person.Faces, hideImages bool, indent int) Screen {
	result := Screen{
		service:    service,
		graphics:   graphics,
		faces:      faces,
		hideImages: hideImages,
		markdown:   ui.NewMarkdown(),
		pictures:   make(map[string]*picture),
		rendered:   make(map[string]string),
		slots:      make(chan struct{}, maxDownloads),
		images:     make(map[int]string),
		mentions:   make(map[string]sdk.UserDetails),
		drafts:     make(map[sdk.CommunityPostId]sdk.RichDetails),
		peeks:      make(map[sdk.CommunityPostId]*sdk.CommunityPostDetails),
		peeking:    make(map[sdk.CommunityPostId]bool),
		attachDir:  "~/",
	}

	result.content.status = ui.NewStatus()
	result.content.filter = ui.NewFilter()
	result.content.field = ui.NewEditor(indent, charLimit)

	prompt := textinput.New()
	prompt.Prompt = ""
	prompt.Placeholder = "path to a png, jpeg or gif, or drop a file here"
	result.content.prompt = ui.NewField(prompt)
	result.content.prompt.Title = "attach image"
	result.content.feed = ui.NewList()
	result.content.feed.SetGap(1)
	result.content.thread = ui.NewList()
	result.content.thread.SetGap(1)
	result.content.links = ui.NewList()
	result.content.links.SetGap(1)

	return result
}

func (Screen) ID() screen.Type {
	return screen.TypeCommunity
}

func (s Screen) Init() tea.Cmd {
	return nil
}

// list returns the list that has the keys.
func (s Screen) list() *ui.List {
	switch {
	case s.picking:
		return s.content.links
	case s.mode == modePost:
		return s.content.thread
	}

	return s.content.feed
}

// refresh rebuilds the items of every list. The cursors stay.
func (s Screen) refresh() {
	s.content.feed.Set(s.feedItems()...)
	s.content.thread.Set(s.threadItems()...)
	s.content.links.Set(s.linkItems()...)
}

// wide reports whether the feed and the thread show side by side.
func (s Screen) wide() bool {
	left, _ := ui.Split(s.width)
	return left > 0
}

// peek previews the selected post of the feed on a wide screen. A post without a cached preview shows alone until the
// cursor rests on it and its replies load. A narrow screen shows no preview, but its threads load the same way.
func (s *Screen) peek() tea.Cmd {
	if s.mode != modeList {
		return nil
	}

	post, ok := s.selected()
	if !ok {
		s.peeked = nil
		s.content.thread.Reset()
		return nil
	}

	if !s.wide() {
		return s.rest(post.Id)
	}

	if s.peeked != nil && s.peeked.Post.Id == post.Id {
		if _, ok := s.peeks[post.Id]; ok {
			return nil
		}

		// a refresh dropped the preview, so it loads again while the old one shows
		return s.rest(post.Id)
	}

	s.peeked = &sdk.CommunityPostDetails{Post: post}
	if details, ok := s.peeks[post.Id]; ok {
		s.peeked = details
	}

	s.content.thread.Reset(s.threadItems()...)
	return s.rest(post.Id)
}

// rest sends a message when the cursor has been on post for a while.
func (s Screen) rest(post sdk.CommunityPostId) tea.Cmd {
	// the server doesn't know a post that is still sending
	if post.Value() < 0 {
		return nil
	}

	return tea.Tick(screen.RestTime, func(time.Time) tea.Msg {
		return router.TargetMsg{Type: screen.TypeCommunity, Inner: restedMsg{post: post}}
	})
}

// preload loads the threads of the selected post and of the ones next to it, so they open at once. It runs
// after the cursor rests, so posts the cursor only passes don't load.
func (s Screen) preload() tea.Cmd {
	posts, at := s.listed(), s.content.feed.Cursor()
	var cmds []tea.Cmd
	for _, i := range []int{at, at + 1, at - 1} {
		if i < 0 || i >= len(posts) || unsent(posts[i]) || s.peeks[posts[i].Id] != nil || s.peeking[posts[i].Id] {
			continue
		}

		cmds = append(cmds, s.loadPeek(posts[i].Descriptor()))
	}

	return tea.Batch(cmds...)
}

// loadPeek loads the details of post for its preview. On failure it only logs the error, and the preview shows the
// post alone.
func (s Screen) loadPeek(post sdk.CommunityPostDescriptor) tea.Cmd {
	user := s.user
	s.peeking[post.Id] = true
	return func() tea.Msg {
		details, err := s.service.details(user, post)
		if err != nil {
			slog.Error("failed to preview post", "err", err)
		}

		return router.TargetMsg{Type: screen.TypeCommunity, Inner: peekedMsg{post: post.Id, details: details}}
	}
}

func (s Screen) request(status string, fn func() (tea.Msg, error)) tea.Cmd {
	if s.user == nil {
		return nil
	}

	s.content.status.Busy(status)
	return func() tea.Msg {
		msg, err := fn()
		if err != nil {
			msg = failedMsg{err: err}
		}

		return router.TargetMsg{Type: screen.TypeCommunity, Inner: msg}
	}
}

func (s Screen) loadList(cursor *sdk.CursorId) tea.Cmd {
	return s.request("loading posts", func() (tea.Msg, error) {
		page, err := s.service.list(s.user, cursor)
		return listMsg{page: page, append: cursor != nil}, err
	})
}

// poll loads the first page of posts in the background. On failure it only logs the error.
func (s Screen) poll() tea.Cmd {
	if s.user == nil {
		return nil
	}

	user := s.user
	return func() tea.Msg {
		page, err := s.service.list(user, nil)
		if err != nil {
			slog.Error("failed to poll posts", "err", err)
			return nil
		}

		return router.TargetMsg{Type: screen.TypeCommunity, Inner: polledMsg{page: page}}
	}
}

// loadDetails loads details of post and marks it as read, like the web does each time it shows a post.
func (s Screen) loadDetails(post sdk.CommunityPostDescriptor) tea.Cmd {
	return tea.Batch(s.read(post), s.request("loading post", func() (tea.Msg, error) {
		details, err := s.service.details(s.user, post)
		return detailsMsg{details: details}, err
	}))
}

// read marks post as read. On failure it only logs the error, and the dot stays until a later read.
func (s Screen) read(post sdk.CommunityPostDescriptor) tea.Cmd {
	if s.user == nil {
		return nil
	}

	user := s.user
	return func() tea.Msg {
		if err := s.service.read(user, post); err != nil {
			slog.Error("failed to read post", "err", err)
		}

		return nil
	}
}

func (s Screen) loadReplies() tea.Cmd {
	post, cursor := s.details.Post.Descriptor(), s.repliesNext
	return s.request("loading replies", func() (tea.Msg, error) {
		page, err := s.service.replies(s.user, post, cursor)
		return repliesMsg{post: post.Id, page: page}, err
	})
}

// submit saves the edit, or sends the draft and closes the composer. The new post or reply gets selected.
func (s *Screen) submit() tea.Cmd {
	if s.user == nil {
		return nil
	}

	rich := s.draft()
	if _, err := payload(rich); err != nil {
		return screen.Send(failedMsg{err: err})
	}

	if id := s.editing; id != nil {
		s.submitting = true
		s.unfocusComposer()
		return s.request("saving", func() (tea.Msg, error) {
			return doneMsg{edited: id, err: s.service.edit(s.user, *id, rich)}, nil
		})
	}

	var o outgoing
	if s.mode == modePost {
		replyTo := s.replyTo
		o.replyTo, o.thread, o.continueThread = &replyTo, s.details.Post.Id, s.continues()
	}

	o.post.Private = s.privatePost()
	s.forgetDraft(s.drafting)
	s.content.field.SetValue("")
	s.closeComposer()
	cmd := s.queue(o, rich)
	if s.mode == modePost {
		s.content.thread.Select(s.content.thread.Len() - 1)
	} else {
		s.content.feed.Select(0)
	}

	return tea.Batch(cmd, s.peek())
}

// react sends emoji as a reply to replyTo. A draft in the composer stays.
func (s *Screen) react(emoji string) tea.Cmd {
	replyTo := s.replyTo
	o := outgoing{replyTo: &replyTo, thread: replyTo.Id, reaction: true}
	if s.mode == modePost {
		o.thread, o.continueThread = s.details.Post.Id, s.continues()
	}

	return s.queue(o, sdk.RichDetails{Markdown: emoji})
}

// answers returns the number of replies to the opened post, with the ones that are still sending.
func (s Screen) answers() int {
	_, replies, _ := s.thread()
	return len(replies)
}

// continues reports whether the reply is the next post of the thread and not a split.
func (s Screen) continues() bool {
	return s.threadEnd() && s.answers() == 0
}

// threadEnd reports whether the reply goes to the opened post and that post has parents, as the web checks before
// it continues or splits a thread.
func (s Screen) threadEnd() bool {
	return s.mode == modePost && s.editing == nil && s.replyTo.Id == s.details.Post.Id && len(s.details.Upstream) > 0
}

func (s Screen) delete(id sdk.CommunityPostId) tea.Cmd {
	return s.request("deleting", func() (tea.Msg, error) {
		return deletedMsg{id: id, err: s.service.delete(s.user, id)}, nil
	})
}

// share shares post, or unshares it when shared is false.
func (s Screen) share(post sdk.CommunityPostDescriptor, shared bool) tea.Cmd {
	status := "sharing"
	if !shared {
		status = "unsharing"
	}

	return s.request(status, func() (tea.Msg, error) {
		return sharedMsg{shared: shared, err: s.service.share(s.user, post, shared)}, nil
	})
}

// reload loads the current mode again. In list mode the selected post stays selected once the list arrives.
func (s *Screen) reload() tea.Cmd {
	if s.mode == modePost {
		return s.loadDetails(s.details.Post.Descriptor())
	}

	if post, ok := s.selected(); ok && s.pending == nil {
		s.pending = &post.Id
	}

	return s.loadList(nil)
}

// shown returns the posts in the list in order, and the list index of the first one. In post mode the opened post
// comes first, so the index is 1.
func (s Screen) shown() ([]sdk.CommunityPost, int) {
	if s.mode == modeList {
		return s.listed(), 0
	}

	var posts []sdk.CommunityPost
	_, replies, _ := s.thread()
	for _, reply := range replies {
		posts = append(posts, reply.Posts()...)
	}

	return posts, 1
}

// listed returns posts of the list that match the filter by author or text. New posts that are still sending come first.
func (s Screen) listed() []sdk.CommunityPost {
	all := s.posts
	for _, o := range s.outbox {
		if o.replyTo == nil {
			all = append([]sdk.CommunityPost{o.post}, all...)
		}
	}

	// every post matches an empty query, and matching runs regexes over each post
	if s.content.filter.Query() == "" {
		return all
	}

	var posts []sdk.CommunityPost
	for _, post := range all {
		author, _ := metaParts(post)
		if s.content.filter.Match(author + " " + FirstLine(post)) {
			posts = append(posts, post)
		}
	}

	return posts
}

// postIndex returns the index of the post with id in posts, or -1.
func postIndex(posts []sdk.CommunityPost, id sdk.CommunityPostId) int {
	return slices.IndexFunc(posts, func(post sdk.CommunityPost) bool { return post.Id == id })
}

// indexOfPost returns the list index of post with id, or -1 when it isn't shown.
func (s Screen) indexOfPost(id sdk.CommunityPostId) int {
	posts, first := s.shown()
	for i, post := range posts {
		if post.Id == id {
			return first + i
		}
	}

	return -1
}

// selected returns the post under the cursor, when the cursor is on a post.
func (s Screen) selected() (sdk.CommunityPost, bool) {
	posts, first := s.shown()
	if i := s.list().Cursor() - first; i >= 0 && i < len(posts) {
		return posts[i], true
	}

	return sdk.CommunityPost{}, false
}

// cursorPost returns the post under the cursor: the opened post, a reply or a post of the list.
func (s Screen) cursorPost() (sdk.CommunityPost, bool) {
	if s.mode == modePost && s.list().Cursor() == 0 {
		return s.details.Post, true
	}

	return s.selected()
}

// merge replaces the start of the feed with its new first page. Older pages stay when they overlap with it. The post
// under the cursor stays selected, or the pending one gets selected.
func (s *Screen) merge(page *sdk.Cursor[sdk.CommunityPost]) {
	listed, cursor := s.listed(), s.content.feed.Cursor()
	var keep *sdk.CommunityPostId
	if cursor > 0 && cursor < len(listed) {
		keep = &listed[cursor].Id
	}

	if s.mode == modeList && s.pending != nil {
		keep, s.pending = s.pending, nil
	}

	s.posts, s.next = join(page, s.posts, s.next)
	s.fresh = 0
	if keep == nil {
		s.content.feed.Reset(s.feedItems()...)
		return
	}

	s.content.feed.Set(s.feedItems()...)
	if i := postIndex(s.listed(), *keep); i >= 0 {
		_, scroll := s.content.feed.Position()
		s.content.feed.SetPosition(i, scroll)
	}
}

// join returns page followed by the loaded posts after its last one, and the cursor of the page after them. A page
// that shares no post with loaded replaces it, since posts between the two are missing.
func join(page *sdk.Cursor[sdk.CommunityPost], loaded []sdk.CommunityPost, next *sdk.CursorId) ([]sdk.CommunityPost, *sdk.CursorId) {
	paged := make(map[sdk.CommunityPostId]bool, len(page.Data))
	for _, post := range page.Data {
		paged[post.Id] = true
	}

	for _, last := range slices.Backward(page.Data) {
		i := postIndex(loaded, last.Id)
		if i < 0 {
			continue
		}

		older := slices.DeleteFunc(slices.Clone(loaded[i+1:]), func(post sdk.CommunityPost) bool { return paged[post.Id] })
		if len(older) == 0 {
			break
		}

		return append(slices.Clone(page.Data), older...), next
	}

	return page.Data, page.NextId
}

// selectPending selects the pending post when it is shown, keeping the scroll offset.
func (s *Screen) selectPending() {
	if s.pending == nil {
		return
	}

	if i := s.indexOfPost(*s.pending); i >= 0 {
		_, scroll := s.list().Position()
		s.list().SetPosition(i, scroll)
	}

	s.pending = nil
}

// open shows post right away. upstream holds its parents when they are known, or nil. Its replies, and its parents
// when upstream is nil, arrive with the details. It returns the sequence that frees pictures of the previous post,
// for tea.Raw.
func (s *Screen) open(post sdk.CommunityPost, upstream []sdk.CommunityPost) string {
	s.details = &sdk.CommunityPostDetails{Post: post, Upstream: upstream}
	s.replies, s.repliesNext, s.loaded = nil, nil, false
	freed := s.dropPictures()
	s.mode = modePost
	s.closeComposer()
	s.picking, s.confirmDelete = false, false
	s.clearNewUnread(post.Id)
	s.content.field.SetValue("")
	s.content.feed.Set(s.feedItems()...)
	s.content.thread.Reset(s.threadItems()...)
	return freed
}

// openPeeked opens the previewed post where its preview is, with the replies it already shows.
func (s *Screen) openPeeked() {
	details := s.peeked
	_, s.loaded = s.peeks[details.Post.Id]
	s.mode = modePost
	s.closeComposer()
	s.picking, s.confirmDelete = false, false
	s.details, s.replies, s.repliesNext = details, details.Replies.Data, details.Replies.NextId
	s.clearNewUnread(details.Post.Id)
	s.content.field.SetValue("")
	s.content.feed.Set(s.feedItems()...)
}

// clearNewUnread clears the new unread reply of listed post id when opening it, as the web does.
func (s *Screen) clearNewUnread(id sdk.CommunityPostId) {
	for i, post := range s.posts {
		if post.Id == id {
			s.posts[i].NewUnreadId = nil
		}
	}

	if details, ok := s.peeks[id]; ok {
		details.Post.NewUnreadId = nil
	}
}

// thread returns the post that the thread shows and its replies: the opened post, or else the previewed one. Replies
// that are still sending come last. ok is false when there is none.
func (s Screen) thread() (post sdk.CommunityPost, replies []sdk.CommunityPostReply, ok bool) {
	switch {
	case s.mode == modePost:
		post, replies = s.details.Post, s.replies
	case s.peeked != nil:
		post, replies = s.peeked.Post, s.peeked.Replies.Data
	default:
		return sdk.CommunityPost{}, nil, false
	}

	for _, o := range s.outbox {
		if o.replyTo != nil && o.thread == post.Id {
			replies = append(slices.Clone(replies), sdk.CommunityPostReply{Type: "single", Post: &o.post})
		}
	}

	return post, replies, true
}

// threadMedia returns the images and display math of the posts in the thread.
func (s Screen) threadMedia() []medium {
	post, replies, ok := s.thread()
	if !ok {
		return nil
	}

	found := media(postText(post))
	for _, reply := range replies {
		for _, post := range reply.Posts() {
			found = append(found, media(postText(post))...)
		}
	}

	return found
}

// loadPictures loads the media of the thread.
func (s Screen) loadPictures() tea.Cmd {
	return s.loadMedia(s.threadMedia())
}

// loadMedia downloads images and renders display math, skipping the ones loaded already. Math needs terminal graphics,
// since half-blocks are too coarse for it, and shows as text without them. Images load from the top, maxDownloads at a
// time, since a thread can have hundreds of large ones.
func (s Screen) loadMedia(found []medium) tea.Cmd {
	if s.hideImages {
		return nil
	}

	var cmds []tea.Cmd
	var queues [maxDownloads][]tea.Cmd
	images := 0
	for _, m := range found {
		if _, ok := s.pictures[m.key]; ok || m.math && s.graphics == nil {
			continue
		}

		ctx, cancel := context.WithCancel(context.Background())
		s.pictures[m.key] = &picture{cancel: cancel}
		width, rows := s.mediaWidth(), s.imageRows()
		load := func() tea.Msg {
			defer cancel()
			msg := imageMsg{url: m.key, math: m.math}
			if m.math {
				var err error
				if msg.img, err = ui.RenderMath(m.tex); err != nil {
					slog.Warn("math", "err", err)
				}
			} else {
				select {
				case s.slots <- struct{}{}:
					defer func() { <-s.slots }()
				case <-ctx.Done():
				}

				msg.img, _ = s.service.image(ctx, m.key)
				// the user left, and may have come back and started it again
				if ctx.Err() != nil {
					return nil
				}
			}

			// draw or upload the image here, off the update loop, since both take milliseconds
			switch {
			case msg.img != nil && s.graphics != nil:
				msg.cols, msg.rows = cells(msg.img, m.math, width, rows)
				msg.id, msg.upload, _ = s.graphics.Upload(msg.img, msg.cols, msg.rows)
				// the terminal has the pixels now, and resizing needs only the size
				if msg.id != 0 {
					msg.img = msg.img.Bounds()
				}
			case msg.img != nil:
				msg.img = ui.Thumbnail(msg.img)
				msg.drawing, msg.key = ui.RenderImage(msg.img, width, rows), renderedKey(m.key, width, rows)
			}

			return router.TargetMsg{Type: screen.TypeCommunity, Inner: msg}
		}

		if m.math {
			cmds = append(cmds, load)
			continue
		}

		queues[images%maxDownloads] = append(queues[images%maxDownloads], load)
		images++
	}

	for _, queue := range queues {
		cmds = append(cmds, tea.Sequence(queue...))
	}

	return tea.Batch(cmds...)
}

// cells returns the size in cells of a picture on a screen width cells wide. Math keeps the size of the text around
// it, and an image fills the width up to rows.
func cells(img image.Image, math bool, width, rows int) (int, int) {
	if math {
		return ui.MathCells(img, width)
	}

	return ui.Fit(img, width, rows)
}

// imageRows returns the most rows an image takes, half of the screen.
func (s Screen) imageRows() int {
	return max(s.height/2, 4)
}

// place resizes uploaded picture to fit the current screen size. It returns the sequence for tea.Raw.
func (s Screen) place(p *picture) string {
	if p.id == 0 {
		return ""
	}

	cols, rows := cells(p.img, p.math, s.mediaWidth(), s.imageRows())
	if cols == p.cols && rows == p.rows {
		return ""
	}

	p.cols, p.rows = cols, rows
	return s.graphics.Place(p.id, cols, rows)
}

// dropPictures forgets pictures the thread doesn't use and stops their downloads. It returns the sequence that frees
// their uploads, for tea.Raw.
func (s Screen) dropPictures() string {
	keep := make(map[string]bool)
	for _, m := range s.threadMedia() {
		keep[m.key] = true
	}

	var freed strings.Builder
	for url, p := range s.pictures {
		if keep[url] {
			continue
		}

		p.cancel()
		if p.id != 0 {
			freed.WriteString(s.graphics.Delete(p.id))
		}
		delete(s.pictures, url)
	}

	clear(s.rendered)
	return freed.String()
}

// raw returns command writing seq to the terminal, nil when there is nothing to write.
func raw(seq string) tea.Cmd {
	if seq == "" {
		return nil
	}

	return tea.Raw(seq)
}

// stopPicking hides the links of the opened post.
func (s *Screen) stopPicking() {
	s.picking = false
}

// locked reports whether an upload or the post is running. A locked composer takes no keys.
func (s Screen) locked() bool {
	return s.submitting || s.uploads > 0
}

// unfocusComposer dims the text field and path prompt while the composer is locked.
func (s *Screen) unfocusComposer() {
	s.content.field.Update(ui.UnfocusMsg{})
	s.content.prompt.Update(ui.UnfocusMsg{})
}

// focusComposer moves typing back once the composer unlocks. It focuses the path prompt while attaching, and the text
// field otherwise.
func (s *Screen) focusComposer() tea.Cmd {
	if !s.composing || s.locked() {
		return nil
	}

	if s.attaching {
		_, cmd := s.content.prompt.Update(ui.FocusMsg{})
		return cmd
	}

	_, cmd := s.content.field.Update(ui.FocusMsg{})
	return cmd
}

// stopAttaching hides path prompt and moves typing back to the text field.
func (s *Screen) stopAttaching() tea.Cmd {
	s.attaching = false
	s.content.prompt.Update(ui.UnfocusMsg{})
	_, cmd := s.content.field.Update(ui.FocusMsg{})
	return cmd
}

// attach puts an [image N] token at the cursor and runs upload, which returns the URL of the image. The token stands
// for the image until the upload ends, and goes away if it fails. prompt keeps the path prompt open until it succeeds.
func (s *Screen) attach(prompt bool, upload func(*transfer) (string, error)) tea.Cmd {
	if s.user == nil {
		return nil
	}

	field := s.content.field
	text, cursor := field.Value(), field.Cursor()
	// numbering starts over once the draft has no images
	if s.uploads == 0 && !tokenPattern.MatchString(text) {
		clear(s.images)
		s.nextImage = 0
	}

	s.nextImage++
	n := s.nextImage
	token := fmt.Sprintf("[image %d]\n", n)
	if cursor > 0 && text[cursor-1] != '\n' {
		token = "\n" + token
	}

	if err := field.Replace(cursor, cursor, token); err != nil {
		return screen.Send(failedMsg{err: fmt.Errorf("draft too long for another image")})
	}

	s.images[n] = ""
	s.uploads++
	progress := &transfer{}
	s.transfers = append(s.transfers, progress)
	s.unfocusComposer()
	return s.request("uploading image", func() (tea.Msg, error) {
		url, err := upload(progress)
		return attachedMsg{n: n, url: url, err: err, prompt: prompt}, nil
	})
}

// removeToken removes the token of image n from the draft, with the line break after it, keeping the cursor in place.
func (s *Screen) removeToken(n int) {
	pattern := regexp.MustCompile(fmt.Sprintf(`\[image %d\]\n?`, n))
	if found := pattern.FindStringIndex(s.content.field.Value()); found != nil {
		s.content.field.Replace(found[0], found[1], "") //nolint:errcheck
	}
}

// draft returns the draft as rich text. Image tokens turn into their markdown, except tokens of uploads in flight, and
// mention tokens into references to their entities.
func (s Screen) draft() sdk.RichDetails {
	text := tokenPattern.ReplaceAllStringFunc(s.content.field.Value(), func(token string) string {
		n, _ := strconv.Atoi(tokenPattern.FindStringSubmatch(token)[1])
		if markdown := s.images[n]; markdown != "" {
			return markdown
		}

		return token
	})

	rich := sdk.RichDetails{Entities: make(map[sdk.RichEntityId]sdk.RichEntityDetails)}
	rich.Markdown = mentionTokenPattern.ReplaceAllStringFunc(text, func(token string) string {
		user, ok := s.mentions[token]
		if !ok {
			return token
		}

		id := sdk.NewRichEntityId(int64(len(rich.Entities)))
		rich.Entities[id] = sdk.RichEntityDetails{Type: "mention", User: &user}
		return id.Markdown()
	})

	return rich
}

// mentionToken returns the token that stands for a mention of user in the draft. Friends whose cut nicknames match get
// numbered tokens.
func (s *Screen) mentionToken(user sdk.UserDetails) string {
	label := "@" + strings.NewReplacer("]", "", "\n", " ").Replace(mentionName(user))
	token := "[" + label + "]"
	for n := 2; ; n++ {
		if known, ok := s.mentions[token]; !ok || known.Id == user.Id {
			break
		}

		token = fmt.Sprintf("[%s %d]", label, n)
	}

	s.mentions[token] = user
	return token
}

// setDraft fills the text field with rich, showing its mentions and images as tokens.
func (s *Screen) setDraft(rich sdk.RichDetails) {
	if s.uploads == 0 {
		clear(s.images)
		s.nextImage = 0
	}

	clear(s.mentions)
	text := mentions(rich, s.mentionToken)
	s.content.field.SetValue(imagePattern.ReplaceAllStringFunc(text, func(markdown string) string {
		s.nextImage++
		s.images[s.nextImage] = markdown
		return fmt.Sprintf("[image %d]", s.nextImage)
	}))
}

// promptPath returns the chosen completion of the attach prompt, or the typed path when there are no completions.
func (s Screen) promptPath() string {
	typed := s.content.prompt.Value()
	if len(s.files) == 0 {
		return typed
	}

	dir, _ := imagefile.Split(typed)
	return dir + s.files[min(s.suggestion, len(s.files)-1)]
}

// completePath puts the chosen completion into the attach prompt.
func (s *Screen) completePath() {
	prompt := s.content.prompt.Raw()
	prompt.SetValue(s.promptPath())
	prompt.CursorEnd()
	s.refreshFiles()
}

// refreshFiles completes the path typed into the attach prompt and describes the file it points to.
func (s *Screen) refreshFiles() {
	s.files, s.suggestion = imagefile.Completions(s.content.prompt.Value()), 0
	s.describeFile()
}

// describeFile describes the file the attach prompt points to, or why it can't be attached.
func (s *Screen) describeFile() {
	info, err := imagefile.Describe(s.promptPath(), imagefile.MaxBytes)
	switch {
	case err != nil:
		s.fileInfo = ui.DangerStyle.Render(err.Error())
	case info != "":
		s.fileInfo = ui.MutedStyle.Render(info)
	default:
		s.fileInfo = ""
	}
}

// up opens parent i of the opened post. If the user came from that parent, it returns from the stack at its saved
// position. Otherwise it opens with the next post down the thread selected.
func (s *Screen) up(i int) tea.Cmd {
	upstream := s.details.Upstream
	depth := func(view postView) int {
		for j, post := range upstream {
			if post.Id == view.details.Post.Id {
				return j
			}
		}

		return -1
	}

	// drop stack entries below the parent, since the stack holds posts on the way down
	for m := len(s.stack); m > 0; m = len(s.stack) {
		if d := depth(s.stack[m-1]); d >= 0 && d <= i {
			break
		}

		s.stack = s.stack[:m-1]
	}

	if m := len(s.stack); m > 0 && depth(s.stack[m-1]) == i {
		return s.restore()
	}

	parent, child := upstream[i], s.details.Post.Id
	if i+1 < len(upstream) {
		child = upstream[i+1].Id
	}

	// upstream already holds the parents of parent, so h can go further up before its details arrive
	freed := s.open(parent, upstream[:i])
	s.pending = &child
	return tea.Batch(raw(freed), s.loadPictures(), s.loadDetails(parent.Descriptor()))
}

// replyStarts returns the list indexes of the opened post and of the first post of each reply. A reply can be a chain
// of posts.
func (s Screen) replyStarts() []int {
	starts := []int{0}
	next := 1
	_, replies, _ := s.thread()
	for _, reply := range replies {
		starts = append(starts, next)
		next += len(reply.Posts())
	}

	return starts
}

// replyJump returns the list index of the first post of the next reply from the cursor in direction. The opened post
// counts as a reply. Up from inside a chain goes to the first post of that chain. At either end it returns the cursor.
func (s Screen) replyJump(direction ui.Direction) int {
	cursor := s.content.thread.Cursor()
	starts := s.replyStarts()
	if direction == ui.DirectionDown {
		for _, i := range starts {
			if i > cursor {
				return i
			}
		}

		return cursor
	}

	for _, i := range slices.Backward(starts) {
		if i < cursor {
			return i
		}
	}

	return cursor
}

// restore brings back the post on top of the stack at its position, and refreshes it in the background.
func (s *Screen) restore() tea.Cmd {
	view := s.stack[len(s.stack)-1]
	s.stack = s.stack[:len(s.stack)-1]
	s.closeComposer()
	s.picking, s.confirmDelete = false, false
	s.details, s.replies, s.repliesNext = view.details, view.replies, view.repliesNext
	freed := s.dropPictures()
	s.content.field.SetValue("")
	s.content.thread.Reset(s.threadItems()...)
	s.content.thread.SetPosition(view.cursor, view.scroll)
	return tea.Batch(raw(freed), s.loadPictures(), s.loadDetails(view.details.Post.Descriptor()))
}

// leave closes the opened post and goes back to the feed. It selects the root of the thread if the feed has it.
func (s *Screen) leave() tea.Cmd {
	root := s.details.Post.Id
	if len(s.details.Upstream) > 0 {
		root = s.details.Upstream[0].Id
	}

	// the post stays as its own preview, so nothing jumps on a wide screen
	s.closeComposer()
	s.mode = modeList
	s.picking, s.from, s.stack = false, "", nil
	if len(s.details.Upstream) == 0 {
		s.details.Post.NewUnreadId = nil
		s.peeked = &sdk.CommunityPostDetails{Post: s.details.Post, Replies: sdk.Cursor[sdk.CommunityPostReply]{Data: s.replies, NextId: s.repliesNext}}
		if s.loaded {
			s.peeks[root] = s.peeked
		}
	} else {
		// the thread list holds the reply, so peek has to build the preview again
		s.peeked = nil
	}

	s.details = nil
	s.content.field.SetValue("")
	s.content.status.Set("")
	s.content.feed.Set(s.feedItems()...)
	s.pending = &root
	s.selectPending()
	peek := s.peek()
	return tea.Batch(raw(s.dropPictures()), peek)
}

// scrollPreview moves the preview by msg, a move, scroll, jump or wheel turn. It reports whether msg was one of them.
func (s *Screen) scrollPreview(msg tea.Msg) bool {
	last := max(lipgloss.Height(s.body(richText(s.draft()), s.textWidth()))-s.previewRows(), 0)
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

	s.previewOffset = max(min(s.previewOffset+step, last), 0)
	return true
}

// openComposer shows the composer, and typing goes to its text field in insert mode. It loads friends to mention.
func (s *Screen) openComposer() tea.Cmd {
	s.composing = true
	if s.editing == nil {
		s.drafting = sdk.CommunityPostId{}
		if s.mode == modePost {
			s.drafting = s.replyTo.Id
		}

		s.setDraft(s.drafts[s.drafting])
	}

	s.content.field.StartInsert()
	return s.loadFriends()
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

// edited reports whether the composer holds changes to a post.
func (s Screen) edited() bool {
	return s.composing && s.editing != nil && s.content.field.Value() != s.original
}

// keepDraft keeps the text of the composer for the next time the user writes to the same post.
func (s *Screen) keepDraft() {
	if strings.TrimSpace(s.content.field.Value()) == "" {
		s.forgetDraft(s.drafting)
		return
	}

	s.drafts[s.drafting] = s.draft()
	s.saveDraft(s.drafting)
}

// forgetDraft drops the kept draft with id. Only a new post can be private, so dropping its draft resets private.
func (s *Screen) forgetDraft(id sdk.CommunityPostId) {
	delete(s.drafts, id)
	if id == (sdk.CommunityPostId{}) {
		s.private = false
	}

	s.saveDraft(id)
}

// closeComposer hides the composer. Its draft stays for the next one, except for an edit.
func (s *Screen) closeComposer() {
	if s.composing && s.editing == nil {
		s.keepDraft()
	}

	s.stopAttaching()
	s.composing, s.previewing, s.menu, s.confirmDiscard, s.confirmThread = false, false, false, false, false
	s.suggestion, s.hidden = 0, ""
	s.content.field.Update(ui.UnfocusMsg{})
	if s.editing != nil {
		s.editing = nil
		s.content.field.SetValue("")
	}
}

func (s Screen) owns(post sdk.CommunityPost) bool {
	return s.user != nil && post.Owner != nil && post.Owner.Id == s.user.Id
}

// shareable reports whether the user can share the opened post. As on the web, the user can share only a public
// top-level post of someone else. Upstream is nil until the details arrive, so shareable is false until then.
func (s Screen) shareable() bool {
	post := s.details.Post
	top := s.details.Upstream != nil && len(s.details.Upstream) == 0
	return top && !post.Deleted() && !post.Private && !s.owns(post)
}

// sharedByUser reports whether the user shared the opened post.
func (s Screen) sharedByUser() bool {
	return s.user != nil && slices.ContainsFunc(s.details.Post.SharedBy, func(sharer sdk.UserDetails) bool {
		return sharer.Id == s.user.Id
	})
}

func (s Screen) Update(msg tea.Msg) (screen.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.ActionMsg:
		action := ui.Dispatch(s.actions(), msg)
		// any other key drops pending confirmations
		if _, ok := action.(deleteMsg); !ok {
			s.confirmDelete = false
		}

		if _, ok := action.(discardMsg); !ok {
			s.confirmDiscard = false
		}

		if _, ok := action.(submitMsg); !ok {
			s.confirmThread = false
		}

		if _, ok := action.(reactWithMsg); !ok {
			s.reactTo, s.reaction = nil, ""
		}

		// any key closes the menu, whether it chose something or not
		s.menu = false
		if action == nil {
			return s, nil
		}

		return s, screen.Send(action)
	case tea.WindowSizeMsg:
		s.width = msg.Width
		s.height = msg.Height
		peek := s.peek()
		var placed strings.Builder
		for _, p := range s.pictures {
			placed.WriteString(s.place(p))
		}

		// drawn after the pictures have their new size
		s.refresh()
		return s, tea.Batch(raw(placed.String()), peek)
	case auth.LogoutMsg:
		var sending tea.Cmd
		if s.user != nil {
			logged(store.Remove(feedFile(s.user)))
			logged(os.RemoveAll(openedDir()))
			// drafts wait for the user to log in again after the session expired
			if msg.Expired {
				s.saveComposer()
			} else {
				logged(store.Remove(draftFile(s.user, "*")))
				sending = s.flush()
			}
		}

		s.user, s.self, s.outbox, s.friends = nil, nil, nil, nil
		s.mode = modeList
		s.stack, s.from = nil, ""
		s.peeked = nil
		clear(s.peeks)
		freed := s.dropPictures()
		s.picking = false
		s.posts, s.next, s.fresh = nil, nil, 0
		s.details, s.replies, s.repliesNext = nil, nil, nil
		s.closeComposer()
		clear(s.drafts)
		s.private = false
		s.confirmDelete, s.loadingMore = false, false
		s.content.field.SetValue("")
		s.content.status.Set("")
		s.content.filter.Clear()
		s.content.feed.Reset()
		s.content.thread.Reset()
		return s, tea.Batch(raw(freed), sending)
	case auth.LoginMsg:
		s.user = msg.User
		s.mode = modeList
		s.loadSaved()
		return s, tea.Batch(s.peek(), s.loadList(nil))
	case saveDraftMsg:
		s.saving = false
		s.saveComposer()
		return s, nil
	case screen.MinuteMsg, screen.FacesMsg:
		// rebuilt items show fresh relative times and avatars
		s.refresh()
		return s, nil
	case screen.PollMsg:
		return s, s.poll()
	case polledMsg:
		// known posts update from the poll, so a new reply shows its dot without a refresh
		known := make(map[sdk.CommunityPostId]int, len(s.posts))
		for i, post := range s.posts {
			known[post.Id] = i
		}

		s.fresh = 0
		var peek tea.Cmd
		for _, post := range msg.page.Data {
			i, ok := known[post.Id]
			if !ok {
				// a post the user just sent may arrive here first
				if !s.owns(post) {
					s.fresh++
				}

				continue
			}

			old := s.posts[i].NewUnreadId
			s.posts[i] = post
			if post.NewUnreadId == nil || old != nil && *old == *post.NewUnreadId {
				continue
			}

			// the loaded preview misses the new reply
			delete(s.peeks, post.Id)
			if s.mode == modeList && s.peeked != nil && s.peeked.Post.Id == post.Id {
				peek = s.loadPeek(post.Descriptor())
			}
		}

		s.saveFeed(msg.page)
		s.content.feed.Set(s.feedItems()...)
		return s, peek
	case restedMsg:
		// the cursor moved on, or the user opened a post
		if post, ok := s.selected(); s.mode != modeList || !ok || post.Id != msg.post || s.user == nil {
			return s, nil
		}

		if !s.wide() {
			return s, s.preload()
		}

		return s, tea.Batch(raw(s.dropPictures()), s.loadPictures(), s.preload())
	case peekedMsg:
		delete(s.peeking, msg.post)
		if msg.details == nil || s.user == nil {
			return s, nil
		}

		s.peeks[msg.post] = msg.details
		if s.mode != modeList || s.peeked == nil || s.peeked.Post.Id != msg.post {
			return s, nil
		}

		s.peeked = msg.details
		s.content.thread.Set(s.threadItems()...)
		return s, s.loadPictures()
	case screen.PaneMsg:
		s.content.thread.Update(ui.ScrollMsg{Direction: msg.Direction})
		return s, nil
	case refreshMsg:
		return s, s.reload()
	case moreMsg:
		if s.loadingMore || !s.hasMore() {
			return s, nil
		}

		s.loadingMore = true
		if s.mode == modePost {
			return s, s.loadReplies()
		}

		return s, s.loadList(s.next)
	case OpenMsg:
		if unsent(msg.Post) {
			return s, nil
		}

		switch {
		case s.mode == modeList || msg.From != "":
			// a post opened from the feed or from another screen starts a new thread
			s.stack, s.from = nil, msg.From
		default:
			cursor, scroll := s.content.thread.Position()
			s.stack = append(s.stack, postView{s.details, s.replies, s.repliesNext, cursor, scroll})
		}

		fromFeed := s.mode == modeList && msg.From == ""
		if details := s.peeks[msg.Post.Id]; details != nil && fromFeed && !s.wide() {
			freed := s.dropPictures()
			s.peeked = details
			s.openPeeked()
			s.content.thread.Reset(s.threadItems()...)
			return s, tea.Batch(raw(freed), s.loadPictures(), s.loadDetails(msg.Post.Descriptor()))
		}

		if fromFeed && s.wide() && s.peeked != nil && s.peeked.Post.Id == msg.Post.Id {
			s.openPeeked()
			return s, tea.Batch(s.loadPictures(), s.loadDetails(msg.Post.Descriptor()))
		}

		freed := s.open(msg.Post, nil)
		return s, tea.Batch(raw(freed), s.loadPictures(), s.loadDetails(msg.Post.Descriptor()))
	case pickMsg:
		s.picking = true
		s.content.links.Reset(s.linkItems()...)
		return s, nil
	case cancelPickMsg:
		s.stopPicking()
		return s, nil
	case openLinkMsg:
		s.stopPicking()
		return s, tea.Batch(s.content.status.Notice("opened "+msg.url), func() tea.Msg {
			if err := browser.Open(msg.url); err != nil {
				return router.TargetMsg{Type: screen.TypeCommunity, Inner: failedMsg{err: err}}
			}

			return nil
		})
	case openImageMsg:
		s.stopPicking()
		return s, s.request("opening image", func() (tea.Msg, error) {
			path, err := s.service.saveImage(msg.url)
			if err == nil {
				err = browser.OpenFile(path)
			}

			return openedMsg{}, err
		})
	case openedMsg:
		return s, s.content.status.Notice("opened image")
	case backMsg:
		if s.mode == modeList {
			return s, nil
		}

		// h goes up the thread. Until details arrive the parent is unknown, so h returns to the post the user came from.
		if n := len(s.details.Upstream); n > 0 {
			return s, s.up(n - 1)
		}

		if len(s.stack) > 0 {
			return s, s.restore()
		}

		// a post opened from another screen goes back there
		if from := s.from; from != "" {
			return s, tea.Sequence(screen.Send(screen.ChangeMsg{NewType: from}), s.leave())
		}

		return s, s.leave()
	case screen.ReselectMsg:
		// like h to the list, it never leaves an open composer
		if s.mode == modeList || s.composing {
			return s, nil
		}

		return s, s.leave()
	case replyJumpMsg:
		s.content.thread.Select(s.replyJump(msg.direction))
		// like moving near the end, it loads the next page of replies
		if s.content.thread.Cursor() >= s.content.thread.Len()-3 {
			return s.Update(moreMsg{})
		}

		return s, nil
	case rootMsg:
		if s.mode == modeList {
			return s, nil
		}

		return s, s.up(0)
	case composeMsg:
		// a reply goes to the selected post. Every item of a thread is a post, so the cursor is always on one.
		if s.mode == modePost {
			s.replyTo, _ = s.cursorPost()
		}

		return s, s.openComposer()
	case reactMsg:
		if post, ok := s.cursorPost(); ok {
			s.reactTo, s.reaction = &post, ""
		}

		return s, nil
	case cancelReactMsg:
		return s, nil
	case reactWithMsg:
		if s.reactTo == nil {
			return s, nil
		}

		s.replyTo = *s.reactTo
		if s.threadEnd() && s.answers() == 1 && s.reaction == "" {
			s.reaction = msg.emoji
			return s, nil
		}

		s.reactTo, s.reaction = nil, ""
		return s, s.react(msg.emoji)
	case newPostMsg:
		var left tea.Cmd
		if s.mode == modePost {
			left = s.leave()
		}

		return s, tea.Batch(left, s.openComposer())
	case copyMsg:
		return s, tea.Batch(tea.SetClipboard(msg.text), s.content.status.Notice("copied "+msg.what))
	case authorMsg:
		return s, tea.Sequence(
			screen.Send(router.TargetMsg{Type: screen.TypeUser, Inner: screen.OpenUserMsg{Person: msg.owner, From: screen.TypeCommunity}}),
			screen.Send(screen.ChangeMsg{NewType: screen.TypeUser}))
	case editMsg:
		post, _ := s.cursorPost()
		s.editing = &post.Id
		s.setDraft(*post.Rich)
		s.original = s.content.field.Value()
		return s, s.openComposer()
	case closeMsg:
		// closing drops an edit, so changes ask first
		if s.edited() {
			s.confirmDiscard = true
			return s, nil
		}

		kept := s.editing == nil
		s.closeComposer()
		s.refresh()
		if kept && s.hasDraft(s.drafting) {
			return s, s.content.status.Notice("draft kept")
		}

		return s, nil
	case ui.WriteMsg:
		return s.Update(submitMsg{})
	case ui.QuitMsg:
		if !msg.Discard {
			return s.Update(closeMsg{})
		}

		s.content.field.SetValue("")
		s.closeComposer()
		s.refresh()
		return s, nil
	case filterMsg:
		s.content.filter.Start()
		return s, nil
	case filterDoneMsg:
		s.content.filter.Stop()
		return s, nil
	case clearFilterMsg:
		s.content.filter.Stop()
		s.content.filter.Clear()
		s.content.feed.Reset(s.feedItems()...)
		return s, s.peek()
	case menuMsg:
		s.menu = true
		return s, nil
	case closeMenuMsg:
		// the action already closed the menu
		return s, nil
	case completeMsg:
		found := s.suggestions()
		// the shortcode replaces the typed name after its colon, so the cursor ends up after it
		cursor := s.content.field.Cursor()
		s.content.field.Replace(cursor-len(s.shortcodeQuery()), cursor, found[min(s.suggestion, len(found)-1)].Name+":") //nolint:errcheck
		s.suggestion = 0
		return s, nil
	case mentionMsg:
		found := s.mentionSuggestions()
		query, _ := s.mentionQuery()
		// the token replaces the typed @ and name, and the space after it ends the mention
		cursor := s.content.field.Cursor()
		s.content.field.Replace(cursor-len(query)-1, cursor, s.mentionToken(found[min(s.suggestion, len(found)-1)])+" ") //nolint:errcheck
		s.suggestion = 0
		return s, nil
	case friendsMsg:
		// drop the friends of an account that logged out before they arrived
		if msg.user == s.user {
			s.friends = msg.friends
		}

		return s, nil
	case privateMsg:
		s.private = !s.private
		return s, nil
	case chooseMsg:
		if s.attaching {
			n := len(s.files)
			s.suggestion = (s.suggestion + msg.step + n) % n
			s.describeFile()
			return s, nil
		}

		n := len(s.suggestions()) + len(s.mentionSuggestions())
		s.suggestion = (s.suggestion + msg.step + n) % n
		return s, nil
	case hideSuggestionsMsg:
		s.hidden = s.typedQuery()
		return s, nil
	case discardMsg:
		if s.confirmDiscard {
			s.confirmDiscard = false
			if s.editing != nil {
				s.closeComposer()
				return s, nil
			}

			s.content.field.SetValue("")
			s.forgetDraft(s.drafting)
			return s, nil
		}

		s.confirmDiscard = true
		return s, nil
	case cancelDiscardMsg:
		s.confirmDiscard = false
		return s, nil
	case previewMsg:
		s.previewing, s.previewOffset = !s.previewing, 0
		if s.previewing {
			return s, s.loadMedia(media(richText(s.draft())))
		}

		return s, nil
	case deleteMsg:
		if s.confirmDelete {
			post, _ := s.cursorPost()
			s.confirmDelete, s.deleting = false, true
			return s, s.delete(post.Id)
		}

		s.confirmDelete = true
		return s, nil
	case shareMsg:
		s.sharing = true
		return s, s.share(s.details.Post.Descriptor(), !s.sharedByUser())
	case attachMsg:
		s.attaching = true
		prompt := s.content.prompt.Raw()
		prompt.SetValue(s.attachDir)
		prompt.CursorEnd()
		s.refreshFiles()
		s.content.field.Update(ui.UnfocusMsg{})
		_, cmd := s.content.prompt.Update(ui.FocusMsg{})
		return s, cmd
	case completePathMsg:
		s.completePath()
		return s, nil
	case attachDoneMsg:
		// enter on a directory opens it
		path := s.promptPath()
		dir, name := imagefile.Split(path)
		if dir != "" && name == "" {
			s.completePath()
			return s, nil
		}

		if dir != "" {
			s.attachDir = dir
		}

		return s, s.attach(true, func(progress *transfer) (string, error) {
			return s.service.upload(s.user, path, progress)
		})
	case cancelAttachMsg:
		return s, s.stopAttaching()
	case pasteImageMsg:
		return s, s.attach(false, func(progress *transfer) (string, error) {
			return s.service.uploadClipboard(s.user, progress)
		})
	case tea.PasteMsg:
		// image files dropped onto the composer upload in place of pasting their paths
		if !s.composing || s.previewing || s.locked() {
			break
		}

		paths := imagefile.Dropped(msg.Content)
		if paths == nil {
			break
		}

		var cmds []tea.Cmd
		if s.attaching {
			cmds = append(cmds, s.stopAttaching())
		}

		for _, path := range paths {
			cmds = append(cmds, s.attach(false, func(progress *transfer) (string, error) {
				return s.service.upload(s.user, path, progress)
			}))
		}

		return s, tea.Batch(cmds...)
	case ui.ClickMsg:
		// while the composer is open, a click keeps typing in it instead of selecting a post
		if s.composing {
			return s, nil
		}

		if left, _ := ui.Split(s.width); left > 0 && !s.picking {
			return s.clickPane(msg, msg.X < left)
		}
	case ui.UnfocusMsg:
		// a click while typing the path cancels attaching
		if s.attaching {
			s.stopAttaching()
			return s, nil
		}
	case attachedMsg:
		s.uploads--
		if s.uploads == 0 {
			s.transfers = nil
			s.content.status.Set("")
		}

		// a failed upload leaves the prompt open with its path, to fix it or try again
		if msg.err != nil {
			s.removeToken(msg.n)
			delete(s.images, msg.n)
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, s.focusComposer()
		}

		s.images[msg.n] = "![](" + msg.url + ")"
		if msg.prompt && s.attaching {
			s.stopAttaching()
		}

		cmd := s.focusComposer()
		if s.livePreview() {
			cmd = tea.Batch(cmd, s.loadMedia(media(richText(s.draft()))))
		}

		return s, cmd
	case cancelDeleteMsg:
		s.confirmDelete = false
		return s, nil
	case cancelThreadMsg:
		s.confirmThread = false
		return s, nil
	case submitMsg:
		// a second reply to a post in a thread starts a new one, so it asks first
		if s.threadEnd() && s.answers() == 1 && !s.confirmThread {
			s.confirmThread = true
			return s, nil
		}

		s.confirmThread = false
		return s, s.submit()
	case undoMsg:
		if !s.undoable() {
			return s, nil
		}

		return s, s.undo()
	case heldMsg:
		i := slices.IndexFunc(s.outbox, func(o outgoing) bool { return o.post.Id == msg.id && o.held })
		if i < 0 {
			return s, nil
		}

		return s, s.send(i)
	case screen.FlushMsg:
		s.saveComposer()
		return s, s.flush()
	case sentMsg:
		return s, s.sent(msg)
	case screen.SelfMsg:
		s.self = msg.Self
		return s, nil
	case listMsg:
		s.loadingMore = false
		s.content.status.Done()
		if msg.append {
			s.posts, s.next = append(s.posts, msg.page.Data...), msg.page.NextId
			s.content.feed.Set(s.feedItems()...)
			return s, nil
		}

		s.saveFeed(msg.page)
		s.merge(msg.page)
		clear(s.peeks)
		return s, s.peek()
	case detailsMsg:
		// drop details of a post left before they arrived. The post still open updates in place, so the cursor and any
		// draft stay.
		if s.mode != modePost || s.details.Post.Id != msg.details.Post.Id {
			return s, nil
		}

		s.picking, s.loaded = false, true
		s.details = msg.details
		s.replies = msg.details.Replies.Data
		s.repliesNext = msg.details.Replies.NextId
		// a refresh of the feed loads only its first page, so an older post takes changes from here
		if i := postIndex(s.posts, s.details.Post.Id); i >= 0 {
			post, now := &s.posts[i], s.details.Post
			post.Type, post.Rich, post.Owner, post.Edited, post.SharedBy = now.Type, now.Rich, now.Owner, now.Edited, now.SharedBy
			s.content.feed.Set(s.feedItems()...)
		}

		s.content.status.Done()
		s.content.thread.Set(s.threadItems()...)
		s.selectPending()
		return s, s.loadPictures()
	case imageMsg:
		// drop uploads of pictures that were left before downloading or got downloaded twice
		if p, ok := s.pictures[msg.url]; !ok || p.done {
			if msg.id != 0 {
				return s, raw(s.graphics.Delete(msg.id))
			}

			return s, nil
		}

		p := s.pictures[msg.url]
		p.img, p.math, p.done, p.id, p.cols, p.rows = msg.img, msg.math, true, msg.id, msg.cols, msg.rows
		if msg.drawing != "" {
			s.rendered[msg.key] = msg.drawing
		}

		// rebuild items so the thread shows the picture at its size
		placed := s.place(p)
		s.content.thread.Set(s.threadItems()...)
		return s, raw(msg.upload + placed)
	case repliesMsg:
		s.loadingMore = false
		// drop replies of a post left before they arrived
		if s.mode != modePost || s.details.Post.Id != msg.post {
			return s, nil
		}

		s.replies = append(s.replies, msg.page.Data...)
		s.repliesNext = msg.page.NextId
		s.content.status.Done()
		s.content.thread.Set(s.threadItems()...)
		return s, s.loadPictures()
	case doneMsg:
		s.submitting = false
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, s.focusComposer()
		}

		// the user may have left while it was saving, and write something else by now
		var focus tea.Cmd
		if s.editing == msg.edited {
			s.closeComposer()
		} else {
			focus = s.focusComposer()
		}

		cmd := s.reload()
		return s, tea.Batch(focus, cmd, s.content.status.Notice("saved"))
	case deletedMsg:
		s.deleting = false
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		// a post without replies is gone. The list doesn't know the replies, and its reload brings back a post that stays.
		if s.mode == modeList || msg.id == s.details.Post.Id && len(s.replies) == 0 {
			s.posts = slices.DeleteFunc(s.posts, func(post sdk.CommunityPost) bool { return post.Id == msg.id })
			s.content.feed.Set(s.feedItems()...)
		}

		// a deleted reply or parent stays in the thread marked as deleted, and so does a deleted post with replies.
		// Leaving the post before the delete finishes only reloads the list.
		if s.mode == modeList || msg.id != s.details.Post.Id || len(s.replies) > 0 {
			cmd := s.reload()
			return s, tea.Batch(cmd, s.content.status.Notice("deleted"))
		}

		if n := len(s.details.Upstream); n > 0 {
			parent := s.details.Upstream[n-1]
			freed := s.open(parent, s.details.Upstream[:n-1])
			cmd := s.loadDetails(parent.Descriptor())
			return s, tea.Batch(raw(freed), s.loadPictures(), cmd, s.content.status.Notice("deleted"))
		}

		model, back := s.Update(backMsg{})
		cmd := model.(Screen).loadList(nil)
		return model, tea.Batch(back, cmd, s.content.status.Notice("deleted"))
	case sharedMsg:
		s.sharing = false
		if msg.err != nil {
			s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
			return s, nil
		}

		what := "shared with your friends"
		if !msg.shared {
			what = "no longer shared"
		}

		cmd := s.reload()
		return s, tea.Batch(cmd, s.content.status.Notice(what))
	case failedMsg:
		s.loadingMore = false
		s.confirmDelete = false
		s.content.status.Set(ui.DangerStyle.Render(screen.ErrorText(msg.err)))
		return s, nil
	}

	// typing the filter narrows the list as the query changes
	if s.content.filter.Typing() {
		changed, cmd := s.content.filter.Update(msg)
		if changed {
			s.content.feed.Reset(s.feedItems()...)
			cmd = tea.Batch(cmd, s.peek())
		}

		return s, cmd
	}

	// the open composer takes typing and focus, and the list stays where it is
	if s.composing {
		// the preview has no field to type in, so moves and scrolls scroll a long draft
		if s.previewing && s.scrollPreview(msg) {
			return s, nil
		}

		if s.locked() {
			return s, nil
		}

		if s.attaching {
			typed := s.content.prompt.Value()
			_, cmd := s.content.prompt.Update(msg)
			if s.content.prompt.Value() != typed {
				s.refreshFiles()
			}

			return s, cmd
		}

		// typing a different shortcode or mention chooses its first suggestion again
		typed, text := s.typedQuery(), s.content.field.Value()
		_, cmd := s.content.field.Update(msg)
		if s.typedQuery() != typed {
			s.suggestion = 0
		}

		if s.content.field.Value() != text {
			cmd = tea.Batch(cmd, s.saveSoon())
		}

		return s, cmd
	}

	// moving to another post cancels the delete confirmation, which is for the selected post
	if ui.Moves(msg) {
		s.confirmDelete = false
	}

	// the wheel scrolls the pane under the pointer
	list := s.list()
	if wheel, ok := msg.(ui.WheelMsg); ok && !s.picking {
		if left, _ := ui.Split(s.width); left > 0 {
			list = s.content.thread
			if wheel.X < left {
				list = s.content.feed
			}
		}
	}

	_, cmd := list.Update(msg)
	if !ui.Moves(msg) {
		return s, cmd
	}

	cmd = tea.Batch(cmd, s.peek())
	// load the next page when the cursor gets close to the end, or the wheel scrolls the end on screen
	if list == s.list() && (list.Cursor() >= list.Len()-3 || list.AtEnd()) {
		model, more := s.Update(moreMsg{})
		return model, tea.Batch(cmd, more)
	}

	return s, cmd
}

// clickPane handles a click on a wide screen. A click on the pane without the keys opens what it shows: the clicked
// post of the feed, or the previewed post.
func (s Screen) clickPane(msg ui.ClickMsg, feed bool) (screen.Model, tea.Cmd) {
	switch {
	case feed == (s.mode == modeList):
		_, cmd := s.list().Update(msg)
		return s, tea.Batch(cmd, s.peek())
	case feed:
		s.content.feed.Update(msg)
		return s, tea.Batch(s.leaveFor(s.content.feed.Cursor()), screen.Send(ui.InteractMsg{}))
	case s.peeked != nil:
		s.content.thread.Update(msg)
		return s, screen.Send(OpenMsg{Post: s.peeked.Post})
	}

	return s, nil
}

// leaveFor goes back to the feed with item i selected.
func (s *Screen) leaveFor(i int) tea.Cmd {
	cmd := s.leave()
	s.content.feed.Select(i)
	return tea.Batch(cmd, s.peek())
}

func (s Screen) hasMore() bool {
	if s.mode == modePost {
		return s.repliesNext != nil
	}

	return s.next != nil
}
