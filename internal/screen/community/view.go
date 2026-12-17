package community

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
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
	// inlineMarks removes bold and code marks.
	inlineMarks = strings.NewReplacer("**", "", "__", "", "`", "")
	// shortcodeQueryPattern matches a shortcode being typed at the end of text and captures its name. The colon starts
	// a word, so times like 10:30 and links don't count.
	shortcodeQueryPattern = regexp.MustCompile(`(?:^|\s):([A-Za-z0-9_+-]{2,})$`)
	// entityPattern matches the markdown image that refers to an entity of rich text and captures its id.
	entityPattern = regexp.MustCompile(`!\[[^\]]*\]\(` + regexp.QuoteMeta(sdk.RichEntityURLPrefix) + `(\d+)\)`)
	// markdownEscaper escapes the characters that markdown can read as marks.
	markdownEscaper = strings.NewReplacer(markdownEscapes()...)
	// mentionQueryPattern matches a mention being typed at the end of text and captures the start of the nickname. The @
	// starts a word, so e-mail addresses don't count.
	mentionQueryPattern = regexp.MustCompile(`(?:^|\s)@([^\s@\[\]]*)$`)
	// mentionTokenPattern matches the [@nickname] token that stands for a mention in the draft.
	mentionTokenPattern = regexp.MustCompile(`\[@[^\]\n]+\]`)
	// tokenPattern matches the [image N] token that stands for an image in the draft and captures its number.
	tokenPattern = regexp.MustCompile(`\[image (\d+)\]`)
)

const (
	// suggestionLimit is the number of shortcodes the composer suggests at once.
	suggestionLimit = 6
	// charLimit is the most characters a post may have.
	charLimit = 10240
	// mentionNameLimit is the most characters of a nickname a mention shows.
	mentionNameLimit = 20
)

// items builds elements of the current mode. List mode shows posts. Post mode shows the opened post and its replies.
// View shows the parents above the list.
func (s Screen) items() []ui.Component {
	var items []ui.Component
	if s.picking {
		for _, l := range links(postText(s.details.Post)) {
			title := ui.BoldStyle.Render(ansi.Truncate(l.label, s.textWidth(), "…"))
			if l.label != l.url {
				title += "\n" + ui.MutedStyle.Render(ansi.Truncate(l.url, s.textWidth(), "…"))
			}

			items = append(items, ui.NewButton(title, screen.Send(openLinkAction(l))))
		}

		return items
	}

	if s.mode == modeList {
		for _, post := range s.listed() {
			items = append(items, s.postButton(post, ""))
		}

		return items
	}

	items = append(items, ui.NewLabel(s.opened()))
	for _, reply := range s.replies {
		for i, post := range reply.Posts() {
			indent := ""
			if i > 0 {
				indent = ui.MutedStyle.Render("│ ")
			}

			items = append(items, s.postButton(post, indent))
		}
	}

	return items
}

// actions builds keys available in the current state. While typing, only the keys that can't be text work.
func (s Screen) actions() []ui.Action {
	if s.composing && s.locked() {
		return nil
	}

	if s.attaching {
		desc := "attach"
		if strings.HasSuffix(s.promptPath(), "/") {
			desc = "open"
		}

		actions := []ui.Action{{Key: keys.Bind(desc, keys.Common.Confirm), Msg: attachDoneMsg{}}}

		if len(s.files) > 0 {
			actions = append(actions,
				ui.Action{Key: keys.Bind("complete", keys.Common.Complete), Msg: completePathMsg{}},
				ui.Action{Key: keys.Bind("next", keys.Common.NextSuggestion), Msg: chooseMsg{step: 1}},
				ui.Action{Key: keys.Bind("previous", keys.Common.PreviousSuggestion), Msg: chooseMsg{step: -1}})
		}

		return append(actions, ui.Action{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelAttachMsg{}})
	}

	if s.picking {
		l := links(postText(s.details.Post))[s.content.list.Cursor()]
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

	if s.composing && s.confirmDiscard {
		return []ui.Action{
			{Key: keys.Bind("confirm discard", keys.Community.Discard), Msg: discardMsg{}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelDiscardMsg{}},
		}
	}

	if s.composing && s.confirmThread {
		return []ui.Action{
			{Key: keys.Bind("send", keys.Common.Confirm, keys.Community.Post), Msg: submitMsg{}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelThreadMsg{}},
		}
	}

	if s.composing && s.menu {
		return s.menuActions()
	}

	if s.composing {
		post := ui.Action{Key: keys.Bind(s.submitLabel(), keys.Community.Post), Msg: submitMsg{}}
		if s.previewing {
			return []ui.Action{{Key: keys.Bind("edit", keys.Common.Cancel, keys.Community.Preview), Msg: previewMsg{}}, post}
		}

		var actions []ui.Action
		var insert ui.Action
		if found := s.suggestions(); len(found) > 0 {
			name := ":" + found[min(s.suggestion, len(found)-1)].Name + ":"
			insert = ui.Action{Key: keys.Bind("insert "+name, keys.Common.Complete, keys.Common.Confirm), Msg: completeMsg{}}
		} else if found := s.mentionSuggestions(); len(found) > 0 {
			name := "@" + found[min(s.suggestion, len(found)-1)].Nickname.Value()
			insert = ui.Action{Key: keys.Bind("mention "+name, keys.Common.Complete, keys.Common.Confirm), Msg: mentionMsg{}}
		}

		if insert.Msg != nil {
			return append(actions,
				insert,
				ui.Action{Key: keys.Bind("next", keys.Common.NextSuggestion), Msg: chooseMsg{step: 1}},
				ui.Action{Key: keys.Bind("previous", keys.Common.PreviousSuggestion), Msg: chooseMsg{step: -1}},
				ui.Action{Key: keys.Bind("hide", keys.Common.Cancel), Msg: hideSuggestionsMsg{}},
				post,
				ui.Action{Key: keys.Bind("menu", keys.Community.Menu), Msg: menuMsg{}})
		}

		if s.content.field.Value() != "" {
			actions = append(actions, post)
		}

		actions = append(actions, ui.Action{Key: keys.Bind("menu", keys.Community.Menu), Msg: menuMsg{}})
		// esc goes to the text field until it is in normal mode with no command typed
		if s.content.field.Idle() {
			actions = append(actions, ui.Action{Key: keys.Bind("close", keys.Common.Cancel), Msg: closeMsg{}})
		}

		return actions
	}

	var actions []ui.Action
	if s.content.list.Scrollable() {
		actions = append(actions, ui.Action{Key: keys.Hint("scroll", keys.Label(keys.Navigation.HalfPageDown, keys.Navigation.HalfPageUp, "/"))})
	}

	switch {
	case s.mode == modePost && s.content.list.Cursor() == 0:
		if s.details.Post.Deleted() {
			break
		}

		// with the cursor on the opened post, a single link opens right away and several open a picker
		switch found := links(postText(s.details.Post)); len(found) {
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
	case s.content.list.Len() > 0:
		actions = append(actions, ui.Action{Key: keys.Bind("open", keys.Navigation.Open)})
	}

	// J and K skip the rest of a chain, so they only differ from j and k when a reply is a chain
	if s.mode == modePost && len(s.replyStarts()) < s.content.list.Len() {
		actions = append(actions,
			ui.Action{Key: keys.Bind("next reply", keys.Community.NextReply), Msg: replyJumpMsg{direction: ui.DirectionDown}},
			ui.Action{Key: keys.Bind("previous reply", keys.Community.PreviousReply), Msg: replyJumpMsg{direction: ui.DirectionUp}})
	}

	if post, ok := s.cursorPost(); ok && !post.Deleted() {
		actions = append(actions, ui.Action{Key: keys.Bind("copy", keys.Community.Copy), Msg: copyMsg{text: postText(post), what: "post"}})
		if post.Owner != nil && !s.owns(post) {
			actions = append(actions, ui.Action{Key: keys.Bind("author", keys.Community.Author), Msg: authorMsg{owner: *post.Owner}})
		}
	}

	refresh := ui.Action{Key: keys.Bind("refresh", keys.Common.Refresh), Msg: refreshMsg{}}
	if s.mode == modeList {
		actions = append(actions,
			ui.Action{Key: keys.Bind("new post", keys.Community.NewPost), Msg: composeMsg{}},
			ui.Action{Key: keys.Bind("filter", keys.Common.Filter), Msg: filterMsg{}},
			refresh)
		if s.content.filter.Query() != "" {
			actions = append(actions, ui.Action{Key: keys.Bind("clear", keys.Common.Cancel), Msg: clearFilterMsg{}})
		}

		return actions
	}

	if s.confirmDelete {
		return append(actions,
			ui.Action{Key: keys.Bind("confirm delete", keys.Community.Delete), Msg: deleteMsg{}},
			ui.Action{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelDeleteMsg{}})
	}

	actions = append(actions, ui.Action{Key: keys.Bind("reply", keys.Community.Reply), Msg: composeMsg{}})
	if s.content.list.Cursor() == 0 && s.shareable() && !s.sharing {
		desc := "share"
		if s.sharedByUser() {
			desc = "unshare"
		}

		actions = append(actions, ui.Action{Key: keys.Bind(desc, keys.Community.Share), Msg: shareMsg{}})
	}

	if post, ok := s.cursorPost(); ok && s.owns(post) && !post.Deleted() {
		actions = append(actions, ui.Action{Key: keys.Bind("edit", keys.Community.Edit), Msg: editMsg{}})
		if !s.deleting {
			actions = append(actions, ui.Action{Key: keys.Bind("delete", keys.Community.Delete), Msg: deleteMsg{}})
		}
	}

	// h goes up one level. From the top of the thread it goes to the list. Two or more levels deep, H opens the root
	// of the thread.
	actions = append(actions, refresh)
	if len(s.details.Upstream) > 1 {
		return append(actions,
			ui.Action{Key: keys.Bind("to parent", keys.Navigation.Back, keys.Common.Cancel), Msg: backMsg{}},
			ui.Action{Key: keys.Bind("to root", keys.Community.Root), Msg: rootMsg{}})
	}

	if len(s.details.Upstream) > 0 || len(s.stack) > 0 {
		return append(actions, ui.Action{Key: keys.Bind("to parent", keys.Navigation.Back, keys.Common.Cancel), Msg: backMsg{}})
	}

	return append(actions, ui.Action{Key: keys.Bind("to list", keys.Navigation.Back, keys.Common.Cancel), Msg: backMsg{}})
}

// Reselect describes what picking the community tab again does, for the router to show with the tab key. It is
// empty in the list, with the composer open, and where h already goes to the list.
func (s Screen) Reselect() string {
	if s.mode == modeList || s.composing || len(s.details.Upstream) == 0 && len(s.stack) == 0 {
		return ""
	}

	return "to list"
}

// openLinkAction returns the message that opens l. Images open in the image viewer, other links in the browser.
func openLinkAction(l link) tea.Msg {
	if l.image {
		return openImageMsg{url: l.url}
	}

	return openLinkMsg{url: l.url}
}

func (s Screen) submitLabel() string {
	switch {
	case s.mode == modeList:
		return "post"
	case s.editing != nil:
		return "save"
	}

	return "reply"
}

func (s Screen) Keys() []key.Binding {
	return ui.Keys(s.actions())
}

// menuActions builds keys of the composer menu. Preview and discard need a draft, and private needs a mention.
func (s Screen) menuActions() []ui.Action {
	var actions []ui.Action
	if s.content.field.Value() != "" {
		actions = append(actions, ui.Action{Key: keys.Bind("preview", keys.Community.Preview), Msg: previewMsg{}})
	}

	actions = append(actions,
		ui.Action{Key: keys.Bind("attach image", keys.Community.Attach), Msg: attachMsg{}},
		ui.Action{Key: keys.Bind("paste image", keys.Community.PasteImage), Msg: pasteImageMsg{}})
	// as on the web, only a new post that mentions someone can be private
	if s.mode == modeList && len(s.draft().Entities) > 0 {
		desc := "make private"
		if s.private {
			desc = "make public"
		}

		actions = append(actions, ui.Action{Key: keys.Bind(desc, keys.Community.Private), Msg: privateMsg{}})
	}

	if s.content.field.Value() != "" {
		actions = append(actions, ui.Action{Key: keys.Bind("discard draft", keys.Community.Discard), Msg: discardMsg{}})
	}

	return append(actions, ui.Action{Key: keys.Bind("back", keys.Common.Cancel, keys.Community.Menu), Msg: closeMenuMsg{}})
}

// menuView renders the composer menu as a box of its keys.
func (s Screen) menuView() string {
	actions := s.menuActions()
	width := 0
	for _, action := range actions {
		width = max(width, lipgloss.Width(action.Key.Help().Key))
	}

	var lines []string
	for _, action := range actions {
		k := action.Key.Help().Key
		lines = append(lines, ui.AccentStyle.Render(k)+strings.Repeat(" ", width-lipgloss.Width(k)+2)+action.Key.Help().Desc)
	}

	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ui.ColorPrimary).
		Padding(0, 1).
		Render(strings.Join(lines, "\n"))
}

// Typing reports whether the composer or the filter takes typed text. The menu, the preview and the discard
// confirmation don't.
func (s Screen) Typing() bool {
	return s.composing && !s.previewing && !s.confirmDiscard && !s.confirmThread && !s.menu || s.content.filter.Typing()
}

// Unsaved reports whether the composer is open.
func (s Screen) Unsaved() bool {
	return s.composing
}

// Badge returns the number of new posts for the tab, empty when there are none.
func (s Screen) Badge() string {
	if s.fresh > 0 {
		return strconv.Itoa(s.fresh)
	}

	return ""
}

// Context names what the screen shows besides the list, for the help panel title.
func (s Screen) Context() string {
	switch {
	case s.composing:
		return "composer"
	case s.picking:
		return "links"
	case s.mode == modePost:
		return "post"
	}

	return ""
}

// Position returns the selected item, counting from 1, and the number of items. The footer shows both. In post mode,
// only the posts below the opened post count, so the opened post is 0.
func (s Screen) Position() (int, int) {
	if s.mode == modePost && !s.picking {
		return s.content.list.Cursor(), s.content.list.Len() - 1
	}

	return s.content.list.Cursor() + 1, s.content.list.Len()
}

func (s Screen) Status() *ui.Status {
	return s.content.status
}

func (s Screen) textWidth() int {
	if s.width == 0 {
		return 74
	}

	return max(s.width-6, 20)
}

func (s Screen) postButton(post sdk.CommunityPost, indent string) *ui.Button {
	width := s.textWidth() - lipgloss.Width(indent)
	line := FirstLine(post)
	if post.Deleted() {
		line = ui.MutedStyle.Render(line)
	}

	// a new reply shows as a dot after the meta, like the web. The meta truncates 2 cells earlier to make room for it.
	meta := styledMeta(post)
	if post.NewUnreadId != nil {
		meta = ansi.Truncate(meta, width-2, "…") + " " + ui.AccentStyle.Render("●")
	}

	title := indent + ansi.Truncate(meta, width, "…") + "\n" +
		indent + ansi.Truncate(line, width, "…")

	return ui.NewButton(title, screen.Send(OpenMsg{Post: post}))
}

// styledMeta returns author and details of post, with the author in bold.
func styledMeta(post sdk.CommunityPost) string {
	author, details := metaParts(post)
	return ui.BoldStyle.Render(author) + ui.Frozen(!post.Deleted() && post.Owner.IsFrozen) + ui.MutedStyle.Render(" · "+details)
}

func metaParts(post sdk.CommunityPost) (string, string) {
	if post.Deleted() {
		return "[deleted]", Ago(post.Instant)
	}

	parts := []string{Ago(post.Instant)}
	if post.Private {
		parts = append(parts, "private")
	}

	if post.Edited {
		parts = append(parts, "edited")
	}

	if sharers := post.SharedBy; len(sharers) > 0 {
		via := "via " + sharers[0].Nickname.Value()
		if len(sharers) > 1 {
			via += fmt.Sprintf(" +%d", len(sharers)-1)
		}

		parts = append(parts, via)
	}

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
	line = blockMarkPattern.ReplaceAllString(line, "")
	return ui.Emojize(inlineMarks.Replace(ui.PlainMath(inlineLinkPattern.ReplaceAllString(line, "$1"))))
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

func (s Screen) header() string {
	if s.picking {
		return ui.MutedStyle.Render("links in this post")
	}

	return ""
}

// attachment renders what belongs to the selected post under it in post mode: the reply or edit composer, or the
// delete confirmation. The new post composer belongs to no post and shows above the list.
func (s Screen) attachment() string {
	switch {
	case s.mode != modePost:
		return ""
	case s.composing:
		return s.composer()
	case s.confirmDelete:
		return ui.DangerStyle.Render("Delete this post? Press " + keys.Community.Delete.Key() + " again to confirm.")
	}

	return ""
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
		lines = append(lines, ui.MutedStyle.Render(fmt.Sprintf("↑ %d more · root %d levels up", hidden, len(upstream))))
		upstream = upstream[hidden:]
	}

	for _, post := range upstream {
		author, _ := metaParts(post)
		lines = append(lines, ui.MutedStyle.Render(ansi.Truncate("↑ "+author+": "+FirstLine(post), s.textWidth(), "…")))
	}

	return strings.Join(lines, "\n")
}

// opened renders the opened post in full, as the first item in post mode.
func (s Screen) opened() string {
	post := s.details.Post
	body := ui.MutedStyle.Render("this post was deleted")
	if !post.Deleted() {
		body = s.body(postText(post))
	}

	return ansi.Truncate(styledMeta(post), s.textWidth(), "…") + "\n" + body
}

// body renders post text as markdown wrapped to screen width and draws its images and display math in place. Video
// and audio show as links.
func (s Screen) body(text string) string {
	text = mediaTagPattern.ReplaceAllString(text, "[$1]($2)")
	var parts []string
	last := 0
	for _, m := range media(text) {
		if segment := strings.TrimSpace(text[last:m.start]); segment != "" {
			parts = append(parts, s.markdown.Render(segment, s.textWidth()))
		}

		if m.math {
			parts = append(parts, s.math(m.key, text[m.start:m.end]))
		} else {
			parts = append(parts, s.picture(m.key))
		}
		last = m.end
	}

	if segment := strings.TrimSpace(text[last:]); segment != "" {
		parts = append(parts, s.markdown.Render(segment, s.textWidth()))
	}

	return strings.Join(parts, "\n")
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

// math draws display math src centered, as the web does. It shows src rendered as markdown until the image is ready,
// or when it can't be drawn.
func (s Screen) math(key, src string) string {
	p, ok := s.pictures[key]
	if !ok || p.id == 0 {
		return s.markdown.Render(src, s.textWidth())
	}

	indent := strings.Repeat(" ", max(s.textWidth()-p.cols, 0)/2)
	return indent + strings.ReplaceAll(ui.Placeholder(p.id, p.cols, p.rows), "\n", "\n"+indent)
}

// renderedKey returns the key of the half-block drawing of url that fits width x rows cells.
func renderedKey(url string, width, rows int) string {
	return fmt.Sprintf("%s@%dx%d", url, width, rows)
}

func (s Screen) picture(url string) string {
	p, ok := s.pictures[url]
	switch {
	case s.hideImages:
		return ui.MutedStyle.Render("[image]")
	case !ok || !p.done:
		return ui.MutedStyle.Render("[loading image]")
	case p.img == nil:
		return ui.MutedStyle.Render("[image unavailable]")
	case p.id != 0:
		return ui.Placeholder(p.id, p.cols, p.rows)
	}

	rows := s.imageRows()
	key := renderedKey(url, s.textWidth(), rows)
	if drawing, ok := s.rendered[key]; ok {
		return drawing
	}

	drawing := ui.RenderImage(p.img, s.textWidth(), rows)
	s.rendered[key] = drawing
	return drawing
}

// composer renders the text field pinned above the list, and the path prompt or the menu below it.
func (s Screen) composer() string {
	// leave room for input border and padding
	s.content.field.SetWidth(s.textWidth() - 4)
	// the draft grows up to the rows the preview shows
	s.content.field.SetMaxRows(s.previewRows())
	// one cell narrower than the text field, since a single line input draws an extra cell for the cursor
	s.content.prompt.Raw().SetWidth(s.textWidth() - 5)

	title, placeholder := "new post", "Write a post"
	switch {
	case s.privatePost():
		title = "new private post"
	case s.editing != nil:
		title, placeholder = "edit post", "Edit your post"
	case s.mode == modePost:
		author, _ := metaParts(s.replyTo)
		title, placeholder = "reply to "+author, "Write a reply"
	}

	// the length shows past 999 characters, as on the web
	rich := s.draft()
	count := ""
	if n := utf8.RuneCountInString(rich.Markdown); n > 999 {
		count = fmt.Sprintf("%d / %d", n, charLimit)
	}

	post := ":w"
	if k := keys.Community.Post.Key(); k != "" {
		post = k + " or :w"
	}

	placeholder += " · " + post + " to post"

	s.content.field.Title, s.content.field.Note, s.content.field.Placeholder = title, count, placeholder
	parts := []string{s.content.field.View()}
	// the preview has no box, so its title goes above it
	if s.previewing {
		title += " · preview"
		if count != "" {
			title += " · " + count
		}

		parts = []string{ui.MutedStyle.Render(title), s.preview(richText(rich))}
	}

	switch {
	case s.attaching:
		parts = append(parts, s.content.prompt.View())
		if s.fileInfo != "" {
			parts = append(parts, s.fileInfo)
		}

		if len(s.files) > 0 {
			parts = append(parts, s.filesView())
		}
	case s.menu:
		parts = append(parts, s.menuView())
	case s.confirmDiscard:
		parts = append(parts, ui.DangerStyle.Render("Discard this draft? Press "+keys.Community.Discard.Key()+" again to confirm."))
	case s.confirmThread:
		parts = append(parts, ui.DangerStyle.Render("This reply starts a new thread, which can make the conversation harder to follow. Press "+keys.Common.Confirm.Key()+" to send."))
	}

	if found := s.suggestions(); len(found) > 0 {
		parts = append(parts, s.suggestionsView(found))
	}

	if found := s.mentionSuggestions(); len(found) > 0 {
		parts = append(parts, s.mentionsView(found))
	}

	return strings.Join(parts, "\n")
}

// privatePost reports whether the draft posts as a private post: a new post marked private that mentions someone.
func (s Screen) privatePost() bool {
	return s.mode == modeList && s.private && len(s.draft().Entities) > 0
}

// shortcodeQuery returns the name of the shortcode being typed before the cursor, like sm for :sm, or "" when there is
// none. It needs two characters, as one would match too many.
func (s Screen) shortcodeQuery() string {
	text, cursor := s.content.field.Value(), s.content.field.Cursor()
	match := shortcodeQueryPattern.FindStringSubmatch(text[strings.LastIndexByte(text[:cursor], '\n')+1 : cursor])
	if match == nil {
		return ""
	}

	return match[1]
}

// suggesting reports whether the composer suggests shortcodes and mentions, which it does while typing in insert mode.
func (s Screen) suggesting() bool {
	return s.composing && !s.previewing && !s.menu && !s.confirmDiscard && !s.confirmThread && !s.attaching && s.content.field.Inserting()
}

// suggestions returns shortcodes for the one being typed, unless esc hid them.
func (s Screen) suggestions() []ui.Shortcode {
	if !s.suggesting() {
		return nil
	}

	query := s.shortcodeQuery()
	if query == "" || ":"+query == s.hidden {
		return nil
	}

	return ui.SuggestShortcodes(query, suggestionLimit)
}

// mentionQuery returns the start of the nickname typed after @ before the cursor, and whether there is a mention being
// typed. A bare @ starts one with an empty query.
func (s Screen) mentionQuery() (string, bool) {
	text, cursor := s.content.field.Value(), s.content.field.Cursor()
	match := mentionQueryPattern.FindStringSubmatch(text[strings.LastIndexByte(text[:cursor], '\n')+1 : cursor])
	if match == nil {
		return "", false
	}

	return match[1], true
}

// mentionSuggestions returns up to suggestionLimit friends whose nicknames contain the mention being typed, ignoring
// case, unless esc hid them.
func (s Screen) mentionSuggestions() []sdk.UserDetails {
	if !s.suggesting() {
		return nil
	}

	query, ok := s.mentionQuery()
	if !ok || "@"+query == s.hidden {
		return nil
	}

	var found []sdk.UserDetails
	for _, friend := range s.friends {
		if len(found) == suggestionLimit {
			break
		}

		if strings.Contains(strings.ToLower(friend.Nickname.Value()), strings.ToLower(query)) {
			found = append(found, friend)
		}
	}

	return found
}

// typedQuery returns the shortcode or mention being typed with its : or @, or "" when there is none.
func (s Screen) typedQuery() string {
	if query := s.shortcodeQuery(); query != "" {
		return ":" + query
	}

	if query, ok := s.mentionQuery(); ok {
		return "@" + query
	}

	return ""
}

// filesView lists path completions with the chosen one marked, up to suggestionLimit around it.
func (s Screen) filesView() string {
	chosen := min(s.suggestion, len(s.files)-1)
	first := max(chosen-suggestionLimit+1, 0)
	last := min(first+suggestionLimit, len(s.files))
	var lines []string
	for i, name := range s.files[first:last] {
		name = ansi.Truncate(name, s.textWidth()-2, "…")
		if first+i == chosen {
			lines = append(lines, ui.AccentStyle.Render("› "+name))
		} else {
			lines = append(lines, ui.MutedStyle.Render("  "+name))
		}
	}

	if more := len(s.files) - last + first; more > 0 {
		lines = append(lines, ui.MutedStyle.Render(fmt.Sprintf("  %d more", more)))
	}

	return strings.Join(lines, "\n")
}

// suggestionsView lists found shortcodes with the chosen one marked. Emoji go last on their lines, so one that the
// terminal draws wider than measured shifts nothing.
func (s Screen) suggestionsView(found []ui.Shortcode) string {
	chosen := min(s.suggestion, len(found)-1)
	lines := make([]string, len(found))
	for i, shortcode := range found {
		name := ":" + shortcode.Name + ":"
		if i == chosen {
			lines[i] = ui.AccentStyle.Render("› "+name) + " " + shortcode.Emoji
		} else {
			lines[i] = ui.MutedStyle.Render("  "+name) + " " + shortcode.Emoji
		}
	}

	return strings.Join(lines, "\n")
}

// mentionsView lists found friends with the chosen one marked.
func (s Screen) mentionsView(found []sdk.UserDetails) string {
	chosen := min(s.suggestion, len(found)-1)
	lines := make([]string, len(found))
	for i, friend := range found {
		name := ansi.Truncate("@"+mentionName(friend), s.textWidth()-2, "…")
		if i == chosen {
			lines[i] = ui.AccentStyle.Render("› " + name)
		} else {
			lines[i] = ui.MutedStyle.Render("  " + name)
		}
	}

	return strings.Join(lines, "\n")
}

// previewRows returns the number of lines the preview shows at once, half of the screen like a clipped post.
func (s Screen) previewRows() int {
	return max(s.height/2, 5)
}

// preview renders text as the post will look, from line previewOffset. It cuts a longer draft to previewRows lines and
// adds a position indicator.
func (s Screen) preview(text string) string {
	body := s.body(text)
	lines := strings.Split(body, "\n")
	rows := s.previewRows()
	if len(lines) <= rows {
		return body
	}

	start := min(s.previewOffset, len(lines)-rows)
	indicator := ui.MutedStyle.Render(fmt.Sprintf("lines %d-%d of %d · %s scroll", start+1, start+rows, len(lines), keys.Label(keys.Navigation.Down, keys.Navigation.Up, "/")))
	return strings.Join(lines[start:start+rows], "\n") + "\n" + indicator
}

func (s Screen) View() string {
	if s.user == nil {
		return ui.MutedStyle.Render("log in to see community")
	}

	if s.mode == modeList && len(s.posts) == 0 && s.fresh == 0 && s.content.status.Value() == "" && !s.composing {
		return ui.Empty(s.width, s.height, "no posts yet", keys.Community.NewPost.Key(), "to write the first one")
	}

	var top []string
	if header := s.header(); header != "" {
		top = append(top, header)
	}

	if s.mode == modePost && !s.picking && len(s.details.Upstream) > 0 {
		top = append(top, s.parents())
	}

	if s.mode == modeList {
		if s.fresh > 0 {
			top = append(top, s.freshNotice())
		}

		if filter := s.content.filter.View(s.textWidth()); filter != "" {
			top = append(top, filter)
		}

		if s.content.filter.Query() != "" && len(s.listed()) == 0 {
			top = append(top, ui.MutedStyle.Render("no posts match"))
		}
	}

	if s.composing && s.mode == modeList {
		top = append(top, s.composer())
	}

	s.content.list.SetWidth(s.width)
	s.content.list.SetAttachment(s.attachment())
	if len(top) == 0 {
		s.content.list.SetHeight(s.height)
		s.content.list.SetTop(0)
		return s.content.list.View()
	}

	header := strings.Join(top, "\n\n")
	if s.height > 0 {
		s.content.list.SetHeight(max(s.height-lipgloss.Height(header)-1, 3))
	}
	// the list starts below the header and the blank line after it
	s.content.list.SetTop(lipgloss.Height(header) + 1)

	return lipgloss.JoinVertical(lipgloss.Left, header, "", s.content.list.View())
}
