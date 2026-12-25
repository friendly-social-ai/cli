package community

import (
	"log/slog"
	"os"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/browser"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	"git.getfriend.ly/ai/cli/internal/store"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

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
	pickMsg         struct{}
	cancelPickMsg   struct{}
	openLinkMsg     struct{ url string }
	openImageMsg    struct{ url string }
	cancelDeleteMsg struct{}
	refreshMsg      struct{}
	moreMsg         struct{}
	backMsg         struct{}
	rootMsg         struct{}
	deleteMsg       struct{}
	shareMsg        struct{}
	reactMsg        struct{}
	cancelReactMsg  struct{}
	// reactWithMsg replies to the post picked by reactMsg with emoji
	reactWithMsg   struct{ emoji string }
	filterMsg      struct{}
	filterDoneMsg  struct{}
	clearFilterMsg struct{}
	authorMsg      struct{ owner sdk.UserDetails }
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
	failedMsg struct{ err error }
)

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
	faces    *person.Faces
	pictures *pictures
	markdown *ui.Markdown
	user     *sdk.Authorization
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

	// reactTo is the post that gets a quick reply while the user picks one. reaction is the picked emoji while it waits
	// for a confirmation.
	reactTo  *sdk.CommunityPost
	reaction string

	composer composer
	// drafts keeps unsent drafts by the post they reply to. A new post has the zero id.
	drafts map[sdk.CommunityPostId]sdk.RichDetails
	// saving is true while typed text waits to be saved
	saving bool
	// loaded tells that the details of the opened post arrived
	loaded bool
	// outbox holds the posts and replies that aren't on the server yet, oldest first. queued counts them to number the
	// next one.
	outbox []outgoing
	queued int64

	confirmDelete bool
	// deleting hides delete while a delete runs
	deleting bool
	// sharing hides share while a share or unshare runs
	sharing     bool
	loadingMore bool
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
		service:  service,
		faces:    faces,
		pictures: newPictures(service, graphics, hideImages),
		markdown: ui.NewMarkdown(),
		composer: newComposer(indent),
		drafts:   make(map[sdk.CommunityPostId]sdk.RichDetails),
		peeks:    make(map[sdk.CommunityPostId]*sdk.CommunityPostDetails),
		peeking:  make(map[sdk.CommunityPostId]bool),
	}

	result.content.status = ui.NewStatus()
	result.content.filter = ui.NewFilter()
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

// react sends emoji as a reply to replyTo. A draft in the composer stays.
func (s *Screen) react(replyTo sdk.CommunityPost, emoji string) tea.Cmd {
	o := outgoing{replyTo: &replyTo, thread: replyTo.Id, reaction: true}
	if s.mode == modePost {
		o.thread, o.continueThread = s.details.Post.Id, s.continues(replyTo)
	}

	return s.queue(o, sdk.RichDetails{Markdown: emoji})
}

// answers returns the number of replies to the opened post, with the ones that are still sending.
func (s Screen) answers() int {
	_, replies, _ := s.thread()
	return len(replies)
}

// continues reports whether a reply to replyTo is the next post of the thread and not a split.
func (s Screen) continues(replyTo sdk.CommunityPost) bool {
	return s.threadEnd(replyTo) && s.answers() == 0
}

// threadEnd reports whether replyTo is the opened post and has parents, as the web checks before a reply continues or
// splits a thread.
func (s Screen) threadEnd(replyTo sdk.CommunityPost) bool {
	return s.mode == modePost && replyTo.Id == s.details.Post.Id && len(s.details.Upstream) > 0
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
	s.composer.field.SetValue("")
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
	s.composer.field.SetValue("")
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

// loadMedia loads images and display math at the size the screen has room for.
func (s Screen) loadMedia(found []medium) tea.Cmd {
	return s.pictures.load(found, s.mediaWidth(), s.imageRows())
}

// dropPictures forgets pictures the thread doesn't use. It returns the sequence that frees them, for tea.Raw.
func (s Screen) dropPictures() string {
	return s.pictures.keep(s.threadMedia())
}

// imageRows returns the most rows an image takes, half of the screen.
func (s Screen) imageRows() int {
	return max(s.height/2, 4)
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
	s.composer.field.SetValue("")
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
	s.composer.field.SetValue("")
	s.content.status.Set("")
	s.content.feed.Set(s.feedItems()...)
	s.pending = &root
	s.selectPending()
	peek := s.peek()
	return tea.Batch(raw(s.dropPictures()), peek)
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
	if cmd, ok := s.write(msg); ok {
		return s, cmd
	}

	switch msg := msg.(type) {
	case ui.ActionMsg:
		action := ui.Dispatch(s.actions(), msg)
		// any other key drops pending confirmations
		if _, ok := action.(deleteMsg); !ok {
			s.confirmDelete = false
		}

		if _, ok := action.(discardMsg); !ok {
			s.composer.confirmDiscard = false
		}

		if _, ok := action.(submitMsg); !ok {
			s.composer.confirmThread = false
		}

		if _, ok := action.(reactWithMsg); !ok {
			s.reactTo, s.reaction = nil, ""
		}

		// any key closes the menu, whether it chose something or not
		s.composer.menu = false
		if action == nil {
			return s, nil
		}

		return s, screen.Send(action)
	case tea.WindowSizeMsg:
		s.width = msg.Width
		s.height = msg.Height
		peek := s.peek()
		placed := s.pictures.resize(s.mediaWidth(), s.imageRows())
		s.refresh()
		return s, tea.Batch(raw(placed), peek)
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

		s.user, s.self, s.outbox, s.composer.friends = nil, nil, nil, nil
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
		s.composer.private = false
		s.confirmDelete, s.loadingMore = false, false
		s.composer.field.SetValue("")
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
		if s.mode == modeList || s.composer.open {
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

		replyTo := *s.reactTo
		if s.threadEnd(replyTo) && s.answers() == 1 && s.reaction == "" {
			s.reaction = msg.emoji
			return s, nil
		}

		s.reactTo, s.reaction = nil, ""
		return s, s.react(replyTo, msg.emoji)
	case copyMsg:
		return s, tea.Batch(tea.SetClipboard(msg.text), s.content.status.Notice("copied "+msg.what))
	case authorMsg:
		return s, tea.Sequence(
			screen.Send(router.TargetMsg{Type: screen.TypeUser, Inner: screen.OpenUserMsg{Person: msg.owner, From: screen.TypeCommunity}}),
			screen.Send(screen.ChangeMsg{NewType: screen.TypeUser}))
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
	case ui.ClickMsg:
		// while the composer is open, a click keeps typing in it instead of selecting a post
		if s.composer.open {
			return s, nil
		}

		if left, _ := ui.Split(s.width); left > 0 && !s.picking {
			return s.clickPane(msg, msg.X < left)
		}
	case cancelDeleteMsg:
		s.confirmDelete = false
		return s, nil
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
		seq, ok := s.pictures.put(msg, s.mediaWidth(), s.imageRows())
		if ok {
			// rebuild items so the thread shows the picture
			s.content.thread.Set(s.threadItems()...)
		}

		return s, raw(seq)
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
	if s.composer.open {
		return s, s.typeText(msg)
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
