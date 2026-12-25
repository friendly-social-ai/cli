package community

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
	"github.com/charmbracelet/x/ansi"
)

var (
	// imagePattern matches markdown image and captures its URL.
	imagePattern = regexp.MustCompile(`!\[[^\]]*\]\(([^)\s]+)\)`)
	// mediaTagPattern matches a video or audio HTML tag and captures the tag name and its URL. The web plays these tags
	// and glamour drops them.
	mediaTagPattern = regexp.MustCompile(`<(video|audio)\b[^>]*\ssrc=["'](https?://[^"'\s]+)["'][^>]*>(?:\s*</(?:video|audio)>)?`)
	// inlineLinkPattern matches markdown link and captures its text.
	inlineLinkPattern = regexp.MustCompile(`\[([^\]]*)\]\([^)\s]*\)`)
	// blockMarkPattern matches heading, quote and list marks starting a line.
	blockMarkPattern = regexp.MustCompile(`^(#{1,6}|>|[-*+]|\d+\.)\s+`)
	// headingPattern matches text that starts with a heading.
	headingPattern = regexp.MustCompile(`^#{1,6}\s`)
	// inlineMarks removes bold and code marks.
	inlineMarks = strings.NewReplacer("**", "", "__", "", "`", "")
	// emphasisPattern matches text between single stars or underscores and captures what comes before it and the text.
	emphasisPattern = regexp.MustCompile(`(^|[\s("'])(?:\*([^\s*](?:[^*]*[^\s*])?)\*|_([^\s_](?:[^_]*[^\s_])?)_)`)
	// entityPattern matches the markdown image that refers to an entity of rich text and captures its id.
	entityPattern = regexp.MustCompile(`!\[[^\]]*\]\(` + regexp.QuoteMeta(sdk.RichEntityURLPrefix) + `(\d+)\)`)
	// markdownEscaper escapes the characters that markdown can read as marks.
	markdownEscaper = strings.NewReplacer(markdownEscapes()...)
)

const (
	// mentionNameLimit is the most characters of a nickname a mention shows.
	mentionNameLimit = 20
)

// feedItems builds a button for each listed post.
func (s Screen) feedItems() []ui.Component {
	var items []ui.Component
	for _, post := range s.listed() {
		items = append(items, ui.NewButton(s.feedRow(post), screen.Send(OpenMsg{Post: post})))
	}

	return items
}

// threadItems builds the post of the thread and its replies, all in full.
func (s Screen) threadItems() []ui.Component {
	post, replies, ok := s.thread()
	if !ok {
		return nil
	}

	count := 0
	for _, reply := range replies {
		count += len(reply.Posts())
	}

	items := []ui.Component{ui.NewLabel(s.opened(post, count))}
	for _, reply := range replies {
		for i, post := range reply.Posts() {
			items = append(items, ui.NewButton(s.replyRow(post, i > 0), screen.Send(OpenMsg{Post: post})))
		}
	}

	return items
}

// linkItems builds a button for each link of the opened post while the user picks one.
func (s Screen) linkItems() []ui.Component {
	if !s.picking {
		return nil
	}

	var items []ui.Component
	for _, l := range links(postText(s.details.Post)) {
		title := ui.BoldStyle.Render(ansi.Truncate(l.label, s.textWidth(), "…"))
		if l.label != l.url {
			title += "\n" + ui.MutedStyle.Render(ansi.Truncate(l.url, s.textWidth(), "…"))
		}

		items = append(items, ui.NewButton(title, screen.Send(openLinkAction(l))))
	}

	return items
}

// actions builds keys available in the current state. While typing, only the keys that can't be text work.
func (s Screen) actions() []ui.Action {
	if s.composer.open && s.composer.locked() {
		return nil
	}

	if s.picking {
		l := links(postText(s.details.Post))[s.content.links.Cursor()]
		return []ui.Action{
			{Key: keys.Bind("open", keys.Navigation.Open)},
			{Key: keys.Bind("copy link", keys.Community.Copy), Msg: copyMsg{text: l.url, what: "link"}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelPickMsg{}},
		}
	}

	if s.content.filter.Typing() {
		return []ui.Action{
			{Key: keys.Bind("done", keys.Common.Confirm), Msg: filterDoneMsg{}},
			{Key: keys.Bind("clear", keys.Common.Cancel), Msg: clearFilterMsg{}},
		}
	}

	if s.composer.open {
		return s.composer.actions(s.livePreview())
	}

	if s.reactTo != nil {
		return s.reactions()
	}

	if s.confirmDelete {
		return []ui.Action{
			{Key: keys.Bind("delete", keys.Community.Delete), Msg: deleteMsg{}},
			{Key: keys.Bind("keep", keys.Common.Cancel), Msg: cancelDeleteMsg{}},
		}
	}

	if s.mode == modeList {
		return s.feedActions()
	}

	return s.threadActions()
}

// feedActions builds keys of the feed. The footer shows the first ones, so the most used come first.
func (s Screen) feedActions() []ui.Action {
	write := "new post"
	if s.hasDraft(sdk.CommunityPostId{}) {
		write = "continue draft"
	}

	var actions []ui.Action
	post, ok := s.selected()
	ok = ok && !unsent(post)
	if ok {
		actions = append(actions, ui.Action{Key: keys.Bind("read", keys.Navigation.Open)})
	}

	if s.undoable() {
		actions = append(actions, ui.Action{Key: keys.Bind("undo", keys.Common.Undo), Msg: undoMsg{}})
	}

	actions = append(actions, ui.Action{Key: keys.Bind(write, keys.Community.NewPost), Msg: composeMsg{}})
	if s.content.filter.Query() != "" {
		actions = append(actions, ui.Action{Key: keys.Bind("clear filter", keys.Common.Cancel), Msg: clearFilterMsg{}})
	}

	actions = append(actions,
		ui.Action{Key: keys.Bind("filter", keys.Common.Filter), Msg: filterMsg{}},
		ui.Action{Key: keys.Bind("refresh", keys.Common.Refresh), Msg: refreshMsg{}})
	if ok {
		actions = append(actions, screen.PaneActions(s.width)...)
		actions = append(actions, s.postActions(post)...)
	}

	return actions
}

// threadActions builds keys of the opened post and its replies, the most used first like feedActions.
func (s Screen) threadActions() []ui.Action {
	write := "reply"
	if post, ok := s.cursorPost(); ok && s.hasDraft(post.Id) {
		write = "continue draft"
	}

	post, _ := s.cursorPost()
	var actions []ui.Action
	if !unsent(post) {
		actions = append(actions, ui.Action{Key: keys.Bind(write, keys.Community.Reply), Msg: composeMsg{}})
	}

	if s.undoable() {
		actions = append(actions, ui.Action{Key: keys.Bind("undo", keys.Common.Undo), Msg: undoMsg{}})
	}

	first := s.content.thread.Cursor() == 0
	if !first && !unsent(post) {
		actions = append(actions, ui.Action{Key: keys.Bind("open", keys.Navigation.Open)})
	}

	// h goes up one level. From the top of the thread it goes back to where the post was opened. Two or more levels
	// deep, H opens the root of the thread.
	desc := "back"
	if len(s.details.Upstream) > 0 || len(s.stack) > 0 {
		desc = "to parent"
	}

	actions = append(actions, ui.Action{Key: keys.Bind(desc, keys.Navigation.Back, keys.Common.Cancel), Msg: backMsg{}})
	if len(s.details.Upstream) > 1 {
		actions = append(actions, ui.Action{Key: keys.Bind("to root", keys.Community.Root), Msg: rootMsg{}})
	}

	if s.owns(post) && !post.Deleted() && !unsent(post) {
		actions = append(actions, ui.Action{Key: keys.Bind("edit", keys.Community.Edit), Msg: editMsg{}})
		if !s.deleting {
			actions = append(actions, ui.Action{Key: keys.Bind("delete", keys.Community.Delete), Msg: deleteMsg{}})
		}
	}

	if first && s.shareable() && !s.sharing {
		desc := "share"
		if s.sharedByUser() {
			desc = "unshare"
		}

		actions = append(actions, ui.Action{Key: keys.Bind(desc, keys.Community.Share), Msg: shareMsg{}})
	}

	// with the cursor on the opened post, a single link opens right away and several open a picker
	if first {
		switch found := links(postText(post)); len(found) {
		case 0:
		case 1:
			desc := "open link"
			if found[0].image {
				desc = "open image"
			}

			actions = append(actions, ui.Action{Key: keys.Bind(desc, keys.Community.Links), Msg: openLinkAction(found[0])})
		default:
			actions = append(actions, ui.Action{Key: keys.Bind("links", keys.Community.Links), Msg: pickMsg{}})
		}
	}

	actions = append(actions, s.postActions(post)...)
	// J and K skip the rest of a long post and of a chain
	if s.answers() > 0 {
		actions = append(actions,
			ui.Action{Key: keys.Bind("next reply", keys.Community.NextReply), Msg: replyJumpMsg{direction: ui.DirectionDown}},
			ui.Action{Key: keys.Bind("previous reply", keys.Community.PreviousReply), Msg: replyJumpMsg{direction: ui.DirectionUp}})
	}

	return append(actions, ui.Action{Key: keys.Bind("refresh", keys.Common.Refresh), Msg: refreshMsg{}})
}

// emojis are the quick replies the web offers, in its order. reactionKeys pick them.
var emojis = []string{"❤️", "🔥", "👍", "🤝", "😁", "🎉", "🤯", "👀", "🥰", "🥺", "😭", "😇", "💯", "✅", "🫡"}

const reactionKeys = "123456789abcdef"

// reactions builds a key for each quick reply, or the keys that confirm the picked one when it starts a new thread.
func (s Screen) reactions() []ui.Action {
	cancel := ui.Action{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelReactMsg{}}
	if s.reaction != "" {
		return []ui.Action{{Key: keys.Bind("send", keys.Common.Confirm), Msg: reactWithMsg{emoji: s.reaction}}, cancel}
	}

	var actions []ui.Action
	for i, emoji := range emojis {
		k := reactionKeys[i : i+1]
		actions = append(actions, ui.Action{Key: key.NewBinding(key.WithKeys(k), key.WithHelp(k, emoji)), Msg: reactWithMsg{emoji: emoji}})
	}

	return append(actions, cancel)
}

// postActions builds keys that work on any selected post.
func (s Screen) postActions(post sdk.CommunityPost) []ui.Action {
	if post.Deleted() || unsent(post) {
		return nil
	}

	var actions []ui.Action
	// whether a reply starts a new thread depends on the other replies, so they have to load first
	if s.mode == modeList || s.loaded {
		actions = append(actions, ui.Action{Key: keys.Bind("react", keys.Community.React), Msg: reactMsg{}})
	}

	actions = append(actions, ui.Action{Key: keys.Bind("copy text", keys.Community.Copy), Msg: copyMsg{text: postText(post), what: "post"}})
	if post.Owner != nil && !s.owns(post) {
		actions = append(actions, ui.Action{Key: keys.Bind("author", keys.Community.Author), Msg: authorMsg{owner: *post.Owner}})
	}

	return actions
}

const newThreadQuestion = "This reply starts a new thread, which can make the conversation harder to follow. Send it?"

// Choice reports whether Question is a menu to choose from, not a confirmation.
func (s Screen) Choice() bool {
	return s.reactTo != nil && s.reaction == "" || s.composer.open && s.composer.menu
}

// Question returns what the screen asks to confirm, or "".
func (s Screen) Question() string {
	switch {
	case s.reactTo != nil && s.reaction != "":
		return newThreadQuestion
	case s.reactTo != nil:
		author, _ := metaParts(*s.reactTo)
		return "Reply to " + author + " with"
	case s.confirmDelete:
		return "Delete this post?"
	case s.composer.open:
		return s.composer.question()
	}

	return ""
}

// Entries returns what the palette opens from any screen.
func (s Screen) Entries() []screen.Entry {
	return []screen.Entry{{Title: "new post", Note: keys.Community.NewPost.Key(), Open: func(screen.Type) tea.Cmd {
		return tea.Sequence(
			screen.Send(screen.ChangeMsg{NewType: screen.TypeCommunity}),
			screen.Send(router.TargetMsg{Type: screen.TypeCommunity, Inner: newPostMsg{}}))
	}}}
}

// Reselect describes what picking the community tab again does, for the router to show with the tab key. It is
// empty in the feed, with the composer open, and where h already goes to the feed.
func (s Screen) Reselect() string {
	if s.mode == modeList || s.composer.open || s.from == "" && len(s.details.Upstream) == 0 && len(s.stack) == 0 {
		return ""
	}

	return "to feed"
}

// openLinkAction returns the message that opens l. Images open in the image viewer, other links in the browser.
func openLinkAction(l link) tea.Msg {
	if l.image {
		return openImageMsg{url: l.url}
	}

	return openLinkMsg{url: l.url}
}

func (s Screen) Keys() []key.Binding {
	return ui.Keys(s.actions())
}

// Typing reports whether the composer or the filter takes typed text. The menu, the preview and the discard
// confirmation don't.
func (s Screen) Typing() bool {
	return s.composer.typing() || s.content.filter.Typing()
}

// Unsaved reports whether there are changes to a post. Drafts are saved.
func (s Screen) Unsaved() bool {
	return s.composer.edited()
}

// Badge returns the number of new posts for the tab, empty when there are none.
func (s Screen) Badge() string {
	if s.fresh > 0 {
		return strconv.Itoa(s.fresh)
	}

	return ""
}

// Progress returns how much of the image uploads is sent, from 0 to 1. ok is false when none runs.
func (s Screen) Progress() (done float64, ok bool) {
	return s.composer.progress()
}

// News returns the number of posts that a refresh would add.
func (s Screen) News() int {
	return s.fresh
}

// Context names what the screen shows besides the list, for the help panel title.
func (s Screen) Context() string {
	switch {
	case s.composer.open:
		return "composer"
	case s.picking:
		return "links"
	case s.mode == modePost:
		return "post"
	}

	return ""
}

// Position returns the selected item, counting from 1, and the number of items. The footer shows both. In a thread only
// the replies count, so the opened post is 0.
func (s Screen) Position() (int, int) {
	list := s.list()
	if s.mode == modePost && !s.picking {
		return list.Cursor(), list.Len() - 1
	}

	return list.Cursor() + 1, list.Len()
}

func (s Screen) Status() *ui.Status {
	return s.content.status
}

// feedWidth returns the width of the feed text.
func (s Screen) feedWidth() int {
	return ui.ListWidth(s.width)
}

// textWidth returns the width of the thread text.
func (s Screen) textWidth() int {
	return ui.ReadingWidth(s.width)
}

// mediaWidth returns the width images fit into. A reply in a chain has the least room, and every image fits there.
func (s Screen) mediaWidth() int {
	return max(s.textWidth()-person.Gutter-2, 10)
}

const (
	// excerptRows is the number of text lines a post takes in the feed beside its preview.
	excerptRows = 2
	// feedRows is the number of text lines a post takes in the feed when there is no preview.
	feedRows = 6
)

// feedRow renders post for the feed: its author and time, the start of its text and who replied.
func (s Screen) feedRow(post sdk.CommunityPost) string {
	width := s.feedWidth() - person.Gutter
	text := excerpt(post, width, excerptRows)
	if !s.wide() {
		text = opening(s.markdown, post, width, feedRows)
	}

	lines := []string{ui.Spread(s.meta(post), ui.MutedStyle.Render(Age(post.Instant)), width), text}
	if len(post.ReplyPreviews) > 0 {
		lines = append(lines, ui.MutedStyle.Render(ansi.Truncate("↳ "+person.Names(post.ReplyPreviews), width, "…")))
	}

	return s.faces.Beside(post.Owner, strings.Join(lines, "\n"))
}

// opening renders the first rows lines of post as markdown. A longer post ends in an ellipsis.
func opening(markdown *ui.Markdown, post sdk.CommunityPost, width, rows int) string {
	if post.Deleted() {
		return ui.MutedStyle.Render("this post was deleted")
	}

	lines := strings.Split(renderBody(markdown, postText(post), width, nil), "\n")
	if len(lines) <= rows {
		return strings.Join(lines, "\n")
	}

	lines = lines[:rows-1]
	for len(lines) > 1 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}

	return strings.Join(lines, "\n") + ansi.ResetStyle + "\n" + ui.MutedStyle.Render("…")
}

// replyRow renders a reply in full. A reply inside a chain is indented under the first one.
func (s Screen) replyRow(post sdk.CommunityPost, chained bool) string {
	indent := ""
	if chained {
		indent = lipgloss.NewStyle().Foreground(ui.ColorBorder).Render("│ ")
	}

	width := s.textWidth() - person.Gutter - lipgloss.Width(indent)
	head := ansi.Truncate(s.meta(post)+"  "+ui.MutedStyle.Render(Age(post.Instant)), width, "…")
	view := s.faces.Beside(post.Owner, head+"\n"+s.postBody(post, width))
	return indent + strings.ReplaceAll(view, "\n", "\n"+indent)
}

// meta returns styledMeta of post with a mark for an unsent reply to it.
func (s Screen) meta(post sdk.CommunityPost) string {
	switch {
	case unsent(post):
		return styledMeta(post) + "  " + ui.MutedStyle.Render("sending")
	case s.hasDraft(post.Id):
		return styledMeta(post) + "  " + ui.AccentStyle.Render("draft")
	}

	return styledMeta(post)
}

// styledMeta returns the author of post in bold, its tags and a dot when it has a new reply.
func styledMeta(post sdk.CommunityPost) string {
	author, _ := metaParts(post)
	meta := ui.BoldStyle.Render(author) + ui.Frozen(!post.Deleted() && post.Owner.IsFrozen)
	if post.NewUnreadId != nil {
		meta += " " + ui.AccentStyle.Render("●")
	}

	if tags := tags(post); len(tags) > 0 {
		meta += "  " + ui.MutedStyle.Render(strings.Join(tags, " · "))
	}

	return meta
}

// tags returns the labels of post: private, edited and who shared it.
func tags(post sdk.CommunityPost) []string {
	var tags []string
	if post.Private {
		tags = append(tags, "private")
	}

	if post.Edited {
		tags = append(tags, "edited")
	}

	if sharers := post.SharedBy; len(sharers) > 0 {
		via := "via " + sharers[0].Nickname.Value()
		if len(sharers) > 1 {
			via += fmt.Sprintf(" +%d", len(sharers)-1)
		}

		tags = append(tags, via)
	}

	return tags
}

// Age returns the time since t without the word ago, like 5m.
func Age(t time.Time) string {
	return strings.TrimPrefix(strings.TrimSuffix(Ago(t), " ago"), "just ")
}

func metaParts(post sdk.CommunityPost) (string, string) {
	if post.Deleted() {
		return "[deleted]", Ago(post.Instant)
	}

	parts := append([]string{Ago(post.Instant)}, tags(post)...)
	if previews := post.ReplyPreviews; len(previews) > 0 {
		replies := "replies from " + previews[0].Nickname.Value()
		if len(previews) > 1 {
			replies += fmt.Sprintf(" +%d", len(previews)-1)
		}

		parts = append(parts, replies)
	}

	return post.Owner.Nickname.Value(), strings.Join(parts, " · ")
}

// Preview returns details of post and its first line, each on its own line and cut to width. The user and profile
// screens list the posts of owner with it. When someone else wrote post, the details start with the author's nickname.
func Preview(post sdk.CommunityPost, owner sdk.UserId, width int) string {
	author, details := metaParts(post)
	if post.Owner != nil && post.Owner.Id != owner {
		details = author + " · " + details
	}

	return ui.MutedStyle.Render(ansi.Truncate(details, width, "…")) + "\n" + ansi.Truncate(FirstLine(post), width, "…")
}

// postText returns the markdown of post with mentions in bold, "" when it was deleted.
func postText(post sdk.CommunityPost) string {
	if post.Rich == nil {
		return ""
	}

	return richText(*post.Rich)
}

// richText returns the markdown of rich with mentions in bold.
func richText(rich sdk.RichDetails) string {
	return mentions(rich, func(user sdk.UserDetails) string {
		return "**@" + markdownEscaper.Replace(mentionName(user)) + "**"
	})
}

// mentionName returns the nickname a mention shows, cut to mentionNameLimit characters like the web.
func mentionName(user sdk.UserDetails) string {
	name := []rune(user.Nickname.Value())
	if len(name) > mentionNameLimit {
		return string(name[:mentionNameLimit]) + "…"
	}

	return string(name)
}

// mentions returns the markdown of rich with each mention written by format from the mentioned user. A reference to an
// unknown entity shows nothing, as on the web.
func mentions(rich sdk.RichDetails, format func(user sdk.UserDetails) string) string {
	return entityPattern.ReplaceAllStringFunc(rich.Markdown, func(ref string) string {
		id, _ := strconv.ParseInt(entityPattern.FindStringSubmatch(ref)[1], 10, 64)
		entity, ok := rich.Entities[sdk.NewRichEntityId(id)]
		if !ok || entity.Type != "mention" || entity.User == nil {
			return ""
		}

		return format(*entity.User)
	})
}

// markdownEscapes returns pairs for strings.NewReplacer that put a backslash before each ASCII punctuation character,
// all of which markdown lets a backslash escape.
func markdownEscapes() []string {
	var pairs []string
	for _, r := range "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~" {
		pairs = append(pairs, string(r), `\`+string(r))
	}

	return pairs
}

// FirstLine returns the first line of post text for previews. It shows images as [image], video and audio as [video]
// and [audio], removes markdown marks, shows math as Unicode and turns shortcodes into emoji. A post that starts with
// display math shows that math on one line.
func FirstLine(post sdk.CommunityPost) string {
	if post.Deleted() {
		return "this post was deleted"
	}

	text := mentions(*post.Rich, func(user sdk.UserDetails) string { return "@" + mentionName(user) })
	text = mediaTagPattern.ReplaceAllString(text, "[$1]")
	text = strings.TrimSpace(imagePattern.ReplaceAllString(text, "[image]"))
	if blocks := ui.DisplayMath(text); len(blocks) > 0 && blocks[0].Start == 0 {
		return ui.PlainDisplayMath(blocks[0].TeX)
	}

	line, _, _ := strings.Cut(text, "\n")
	return plainLine(line)
}

// plainLine returns a line of markdown without its marks.
func plainLine(line string) string {
	line = blockMarkPattern.ReplaceAllString(line, "")
	line = inlineMarks.Replace(ui.PlainMath(inlineLinkPattern.ReplaceAllString(line, "$1")))
	return ui.Emojize(emphasisPattern.ReplaceAllString(line, "$1$2$3"))
}

// excerpt returns the start of post text without markdown marks, wrapped to width and cut to rows lines. A heading at
// its start shows in bold.
func excerpt(post sdk.CommunityPost, width, rows int) string {
	first := FirstLine(post)
	if post.Deleted() {
		return ui.MutedStyle.Render(ansi.Truncate(first, width, "…"))
	}

	lines := strings.Split(ansi.Wrap(first, width, ""), "\n")
	text := strings.TrimSpace(post.Rich.Markdown)
	// text after display math would repeat parts of the math, so the math shows alone
	if blocks := ui.DisplayMath(text); len(blocks) == 0 || blocks[0].Start > 0 {
		text = mentions(*post.Rich, func(user sdk.UserDetails) string { return "@" + mentionName(user) })
		text = imagePattern.ReplaceAllString(mediaTagPattern.ReplaceAllString(text, "[$1]"), "[image]")
		_, rest, _ := strings.Cut(strings.TrimSpace(text), "\n")
		for line := range strings.SplitSeq(rest, "\n") {
			if len(lines) > rows {
				break
			}

			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "```") && line != "$$" {
				lines = append(lines, strings.Split(ansi.Wrap(plainLine(line), width, ""), "\n")...)
			}
		}
	}

	if len(lines) > rows {
		lines = lines[:rows]
		lines[rows-1] = ansi.Truncate(lines[rows-1], width-1, "") + "…"
	}

	if headingPattern.MatchString(text) {
		lines[0] = ui.BoldStyle.Render(lines[0])
	}

	return strings.Join(lines, "\n")
}

// Ago returns a short relative time for t, like "5m ago" or "3d ago", or its date when older than a week. Dates of past
// years include the year.
func Ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case t.Local().Year() != time.Now().Year():
		return t.Local().Format("Jan 2, 2006")
	}

	return t.Local().Format("Jan 2")
}

// freshNotice renders the number of new posts and the key that loads them.
func (s Screen) freshNotice() string {
	posts := "posts"
	if s.fresh == 1 {
		posts = "post"
	}

	return ui.AccentStyle.Render(fmt.Sprintf("↑ %d new %s", s.fresh, posts)) + ui.MutedStyle.Render(" · "+keys.Common.Refresh.Key()+" to load")
}

// parentLimit is the number of nearest parents shown above the opened post. Older ones show as a count.
const parentLimit = 3

// parents renders the parents of the opened post, nearest last. View shows them above the list.
func (s Screen) parents() string {
	upstream := s.details.Upstream
	var lines []string
	if hidden := len(upstream) - parentLimit; hidden > 0 {
		lines = append(lines, "  "+ui.MutedStyle.Render(fmt.Sprintf("↑ %d more · root %d levels up", hidden, len(upstream))))
		upstream = upstream[hidden:]
	}

	for i, post := range upstream {
		// the nearest parent is what the opened post replies to, so it shows more on a screen with room
		if i == len(upstream)-1 && s.height >= 20 {
			lines = append(lines, "  "+strings.ReplaceAll(parent(s.faces, post, s.textWidth()), "\n", "\n  "))
			continue
		}

		author, _ := metaParts(post)
		lines = append(lines, "  "+ui.MutedStyle.Render(ansi.Truncate("↑ "+author+": "+FirstLine(post), s.textWidth(), "…")))
	}

	return strings.Join(lines, "\n")
}

// parent renders the start of the post that another one replies to.
func parent(faces *person.Faces, post sdk.CommunityPost, width int) string {
	width -= person.Gutter
	return faces.Beside(post.Owner, ansi.Truncate(styledMeta(post)+"  "+ui.MutedStyle.Render(Age(post.Instant)), width, "…")+
		"\n"+excerpt(post, width, 3))
}

// repliesHeading renders what goes between a post and its replies: a line, their count and, for a post that others
// shared, why some can be missing.
func repliesHeading(post sdk.CommunityPost, replies int, more bool, width int) string {
	count := fmt.Sprintf("%d replies", replies)
	switch {
	case replies == 0:
		count = "no replies yet"
	case more:
		count = fmt.Sprintf("%d+ replies", replies)
	case replies == 1:
		count = "1 reply"
	}

	heading := ui.Rule(width) + "\n" + ui.MutedStyle.Render(count)
	if len(post.SharedBy) > 0 {
		heading += ui.MutedStyle.Render(ansi.Truncate(" · shared beyond friends, you see replies from your network", width-lipgloss.Width(count), "…"))
	}

	return heading
}

// repliesKnown reports whether the replies of the thread have loaded, and whether there are more pages of them.
func (s Screen) repliesKnown() (known, more bool) {
	if s.mode == modePost {
		return s.loaded, s.repliesNext != nil
	}

	details, known := s.peeks[s.peeked.Post.Id]
	return known, known && details.Replies.NextId != nil
}

// opened renders the post of the thread in full, as its first item, with a heading under it for the replies.
func (s Screen) opened(post sdk.CommunityPost, replies int) string {
	width := s.textWidth()
	if s.mode == modePost {
		// reading it clears the dot
		post.NewUnreadId = nil
	}

	head := s.faces.Beside(post.Owner, ansi.Truncate(s.meta(post), width-person.Gutter, "…")+"\n"+ui.MutedStyle.Render(Ago(post.Instant)))
	view := head + "\n\n" + s.postBody(post, width)
	if known, more := s.repliesKnown(); known {
		view += "\n\n" + repliesHeading(post, replies, more, width)
	}

	return view
}

// postBody renders the text of post in full, wrapped to width.
func (s Screen) postBody(post sdk.CommunityPost, width int) string {
	if post.Deleted() {
		return ui.MutedStyle.Render("this post was deleted")
	}

	return s.body(postText(post), width)
}

// body renders post text as markdown wrapped to width and draws its images and display math in place.
func (s Screen) body(text string, width int) string {
	return renderBody(s.markdown, text, width, func(m medium, src string) string {
		if !m.math {
			return s.pictures.image(m.key, s.mediaWidth(), s.imageRows())
		}

		// math shows as text until it is drawn
		drawing, ok := s.pictures.math(m.key, width)
		if !ok {
			return s.markdown.Render(src, width)
		}

		return drawing
	})
}

// renderBody renders post text as markdown wrapped to width. draw renders each image and display math, given its source. A
// nil draw shows images as [image] and math as text. Video and audio show as links.
func renderBody(markdown *ui.Markdown, text string, width int, draw func(m medium, src string) string) string {
	if draw == nil {
		draw = func(m medium, src string) string {
			if m.math {
				return markdown.Render(src, width)
			}

			return ui.MutedStyle.Render("[image]")
		}
	}

	text = mediaTagPattern.ReplaceAllString(text, "[$1]($2)")
	var parts []string
	last := 0
	for _, m := range media(text) {
		if segment := strings.TrimSpace(text[last:m.start]); segment != "" {
			parts = append(parts, markdown.Render(segment, width))
		}

		parts = append(parts, draw(m, text[m.start:m.end]))
		last = m.end
	}

	if segment := strings.TrimSpace(text[last:]); segment != "" {
		parts = append(parts, markdown.Render(segment, width))
	}

	return strings.Join(parts, "\n")
}

// Reading renders a post with what it replies to and its replies, for a pane beside a list on another screen. Images
// show as [image]. Nil details mean they didn't load yet, and the post shows alone.
func Reading(faces *person.Faces, markdown *ui.Markdown, post sdk.CommunityPost, details *sdk.CommunityPostDetails, width int) string {
	var parts []string
	if details != nil {
		post = details.Post
		if n := len(details.Upstream); n > 0 {
			parts = append(parts, parent(faces, details.Upstream[n-1], width), ui.Rule(width))
		}
	}

	parts = append(parts, faces.Beside(post.Owner, ansi.Truncate(styledMeta(post), width-person.Gutter, "…")+"\n"+ui.MutedStyle.Render(Ago(post.Instant))))
	if post.Deleted() {
		parts = append(parts, ui.MutedStyle.Render("this post was deleted"))
	} else {
		parts = append(parts, renderBody(markdown, postText(post), width, nil))
	}

	if details != nil {
		var replies []string
		for _, reply := range details.Replies.Data {
			for _, post := range reply.Posts() {
				replies = append(replies, parent(faces, post, width))
			}
		}

		parts = append(parts, repliesHeading(post, len(replies), details.Replies.NextId != nil, width))
		parts = append(parts, replies...)
	}

	return strings.Join(parts, "\n\n")
}

// medium is an image or display math of post text, at bytes start to end. key is the image URL, or mathKey of the
// TeX.
type medium struct {
	start, end int
	key        string
	math       bool
	tex        string
}

// media returns the images and display math of text in order. An image inside display math belongs to the math.
func media(text string) []medium {
	var out []medium
	blocks := ui.DisplayMath(text)
	for _, b := range blocks {
		out = append(out, medium{start: b.Start, end: b.End, key: mathKey(b.TeX), math: true, tex: b.TeX})
	}

	for _, match := range imagePattern.FindAllStringSubmatchIndex(text, -1) {
		inside := func(b ui.MathBlock) bool { return match[0] < b.End && b.Start < match[1] }
		if !slices.ContainsFunc(blocks, inside) {
			out = append(out, medium{start: match[0], end: match[1], key: text[match[2]:match[3]]})
		}
	}

	slices.SortFunc(out, func(a, b medium) int { return a.start - b.start })
	return out
}

// mathKey returns the key of display math in pictures, apart from image URLs.
func mathKey(tex string) string {
	return "math:" + strings.TrimSpace(tex)
}

func (s Screen) View() string {
	if s.user == nil {
		return ui.MutedStyle.Render("log in to see community")
	}

	if s.mode == modeList && len(s.posts) == 0 && s.fresh == 0 && !s.composer.open {
		if s.content.status.Value() != "" {
			return ""
		}

		return ui.Empty(s.width, s.height, "no posts yet", keys.Community.NewPost.Key(), "to write the first one")
	}

	left, _ := ui.Split(s.width)
	reading := s.mode == modePost
	s.content.feed.SetActive(!reading)
	s.content.thread.SetActive(reading)
	switch {
	case left > 0:
		return ui.Columns(s.feedView(left), s.threadView(), left, s.height)
	case reading:
		return s.threadView()
	}

	return s.feedView(s.width)
}

// feedView renders the feed under the notice of new posts and the filter.
func (s Screen) feedView(width int) string {
	var top []string
	if s.fresh > 0 {
		top = append(top, "  "+s.freshNotice())
	}

	if filter := s.content.filter.View(width); filter != "" {
		top = append(top, filter)
	}

	if s.content.filter.Query() != "" && len(s.listed()) == 0 {
		top = append(top, "  "+ui.MutedStyle.Render("no posts match"))
	}

	s.content.feed.SetWidth(width)
	return s.under(top, s.content.feed)
}

// threadView renders the thread under its parents, or the links of the opened post while the user picks one. A new
// post written on a wide screen takes the place of the preview.
func (s Screen) threadView() string {
	switch {
	case s.composer.open && s.mode == modeList:
		view := s.composerView()
		if s.composer.previewing {
			return view
		}

		// the field is at the top here, so popups go under it
		top := lipgloss.Height(s.composer.field.View())
		return ui.Overlay(ui.Clip(view, s.width, s.height), strings.Join(s.composer.popups(s.textWidth(), s.height-top), "\n"), 0, top)
	case s.picking:
		return s.under([]string{"  " + ui.MutedStyle.Render("links in this post")}, s.content.links)
	case s.mode == modePost && len(s.details.Upstream) > 0:
		return s.under([]string{s.parents()}, s.content.thread)
	}

	view := s.under(nil, s.content.thread)
	if s.mode == modeList {
		return ui.More(view, s.content.thread.Below())
	}

	return view
}

// under renders the parts of top and then list, with blank lines between them. The composer is docked at the bottom
// when it belongs to the list. The list gets the rows that are left.
func (s Screen) under(top []string, list *ui.List) string {
	head := ""
	if len(top) > 0 {
		head = strings.Join(top, "\n\n") + "\n\n"
	}

	// on a wide screen a new post is written in the other pane
	dock := ""
	if s.composer.open && list == s.list() && (s.mode == modePost || !s.wide()) {
		dock = s.composerView()
	}

	above := strings.Count(head, "\n")
	room := s.height - above
	if dock != "" {
		room -= lipgloss.Height(dock) + 1
	}

	list.SetHeight(max(room, 1))
	list.SetTop(above)
	view := head + list.View()
	if dock == "" {
		return view
	}

	view = ui.Clip(view, s.width, above+max(room, 1)) + "\n\n" + dock
	if s.composer.previewing {
		return view
	}

	// popups float over the list, so the composer stays in place while they come and go
	bottom := above + max(room, 1) + 1
	popups := s.composer.popups(s.textWidth(), bottom)
	slices.Reverse(popups)
	box := strings.Join(popups, "\n")
	return ui.Overlay(view, box, 0, bottom-lipgloss.Height(box))
}
