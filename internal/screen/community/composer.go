package community

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/imagefile"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

const (
	// suggestionLimit is the number of shortcodes the composer suggests at once.
	suggestionLimit = 6
	// charLimit is the most characters a post may have.
	charLimit = 10240
)

var (
	// shortcodeQueryPattern matches a shortcode being typed at the end of text and captures its name. The colon starts
	// a word, so times like 10:30 and links don't count.
	shortcodeQueryPattern = regexp.MustCompile(`(?:^|\s):([A-Za-z0-9_+-]{2,})$`)
	// mentionQueryPattern matches a mention being typed at the end of text and captures the start of the nickname. The @
	// starts a word, so e-mail addresses don't count.
	mentionQueryPattern = regexp.MustCompile(`(?:^|\s)@([^\s@\[\]]*)$`)
	// mentionTokenPattern matches the [@nickname] token that stands for a mention in the draft.
	mentionTokenPattern = regexp.MustCompile(`\[@[^\]\n]+\]`)
	// tokenPattern matches the [image N] token that stands for an image in the draft and captures its number.
	tokenPattern = regexp.MustCompile(`\[image (\d+)\]`)
)

// Messages of keys that change only the composer.
type (
	menuMsg            struct{}
	closeMenuMsg       struct{}
	attachMsg          struct{}
	completePathMsg    struct{}
	cancelAttachMsg    struct{}
	cancelDiscardMsg   struct{}
	cancelThreadMsg    struct{}
	completeMsg        struct{}
	mentionMsg         struct{}
	privateMsg         struct{}
	hideSuggestionsMsg struct{}
	// chooseMsg moves the chosen shortcode suggestion by step
	chooseMsg struct{ step int }
)

// composer is the text field for new posts, replies and edits, with its menu, suggestions and prompt to attach images.
// The screen opens it, sends what it holds and keeps its drafts.
type composer struct {
	field *ui.Editor
	// prompt takes the path of an image to attach
	prompt *ui.Field

	open bool
	// editing is the post it edits and replyTo the post it replies to. Both are nil for a new post.
	editing *sdk.CommunityPostId
	replyTo *sdk.CommunityPost
	// original is the text of the edited post before any change
	original string
	// private makes a new post visible only to its owner and the users it mentions. It stays with the draft, and counts
	// only while the draft mentions someone.
	private bool
	// submitting is true while an edit saves. The composer takes no keys while it saves or an upload runs.
	submitting bool

	// previewing shows the draft rendered as markdown in place of the text field, from line previewOffset
	previewing    bool
	previewOffset int
	// menu shows the composer actions with single keys in place of typing
	menu bool
	// confirmDiscard asks to press the key again before the draft is gone
	confirmDiscard bool
	// confirmThread asks to send again before a reply starts a new thread
	confirmThread bool

	// suggestion is the chosen shortcode, mention or path completion. hidden is the query, with its : or @, that esc hid
	// suggestions for.
	suggestion int
	hidden     string
	// mentions holds the friends of the draft mention tokens by token. friends are the ones it suggests.
	mentions map[string]sdk.UserDetails
	friends  []sdk.UserDetails

	// images holds markdown of draft images by the number of their [image N] token, "" while uploading. nextImage
	// numbers the next one, and uploads counts uploads in flight.
	images    map[int]string
	nextImage int
	uploads   int
	// transfers counts the bytes of the running uploads, and of the ones that finished while others still run
	transfers []*transfer
	// attaching shows the prompt. files are completions of the path typed into it, and fileInfo describes the file it
	// points to. The prompt starts in attachDir, the directory of the last attached file.
	attaching bool
	files     []string
	fileInfo  string
	attachDir string
}

// newComposer returns a closed composer that indents by indent spaces.
func newComposer(indent int) composer {
	input := textinput.New()
	input.Prompt = ""
	input.Placeholder = "path to a png, jpeg or gif, or drop a file here"
	prompt := ui.NewField(input)
	prompt.Title = "attach image"
	return composer{
		field:     ui.NewEditor(indent, charLimit),
		prompt:    prompt,
		images:    make(map[int]string),
		mentions:  make(map[string]sdk.UserDetails),
		attachDir: "~/",
	}
}

// close hides the composer. The text stays, except for an edit.
func (c *composer) close() {
	c.stopAttaching()
	c.open, c.previewing, c.menu, c.confirmDiscard, c.confirmThread = false, false, false, false, false
	c.suggestion, c.hidden = 0, ""
	c.field.Update(ui.UnfocusMsg{})
	if c.editing != nil {
		c.editing = nil
		c.field.SetValue("")
	}
}

// drafting reports whether it holds a draft to keep. An edit isn't one.
func (c composer) drafting() bool {
	return c.open && c.editing == nil
}

// draftID returns the post that the draft replies to, or the zero id for a new post.
func (c composer) draftID() sdk.CommunityPostId {
	if c.replyTo == nil {
		return sdk.CommunityPostId{}
	}

	return c.replyTo.Id
}

// edited reports whether it holds changes to a post.
func (c composer) edited() bool {
	return c.open && c.editing != nil && c.field.Value() != c.original
}

// writesPost reports whether it writes a new post, and not a reply or an edit.
func (c composer) writesPost() bool {
	return c.editing == nil && c.replyTo == nil
}

// privatePost reports whether the draft posts as a private post: a new post marked private that mentions someone.
func (c composer) privatePost() bool {
	return c.writesPost() && c.private && len(c.draft().Entities) > 0
}

// locked reports whether an upload or the post is running. A locked composer takes no keys.
func (c composer) locked() bool {
	return c.submitting || c.uploads > 0
}

// typing reports whether it takes typed text. The menu, the preview and the questions don't.
func (c composer) typing() bool {
	return c.open && !c.previewing && !c.confirmDiscard && !c.confirmThread && !c.menu
}

// unfocus dims the text field and path prompt while the composer is locked.
func (c composer) unfocus() {
	c.field.Update(ui.UnfocusMsg{})
	c.prompt.Update(ui.UnfocusMsg{})
}

// focus moves typing back once the composer unlocks. It focuses the path prompt while attaching, and the text field
// otherwise.
func (c composer) focus() tea.Cmd {
	if !c.open || c.locked() {
		return nil
	}

	if c.attaching {
		_, cmd := c.prompt.Update(ui.FocusMsg{})
		return cmd
	}

	_, cmd := c.field.Update(ui.FocusMsg{})
	return cmd
}

// update handles the messages that change only the composer. ok is false for any other message.
func (c *composer) update(msg tea.Msg) (cmd tea.Cmd, ok bool) {
	switch msg := msg.(type) {
	case menuMsg:
		c.menu = true
	case closeMenuMsg:
		// the action already closed the menu
	case attachMsg:
		return c.startAttaching(), true
	case completePathMsg:
		c.completePath()
	case cancelAttachMsg:
		return c.stopAttaching(), true
	case ui.UnfocusMsg:
		// a click while typing the path cancels attaching
		if !c.attaching {
			return nil, false
		}

		c.stopAttaching()
	case cancelDiscardMsg:
		c.confirmDiscard = false
	case cancelThreadMsg:
		c.confirmThread = false
	case completeMsg:
		found := c.suggestions()
		// the shortcode replaces the typed name after its colon, so the cursor ends up after it
		cursor := c.field.Cursor()
		c.field.Replace(cursor-len(c.shortcodeQuery()), cursor, found[min(c.suggestion, len(found)-1)].Name+":") //nolint:errcheck
		c.suggestion = 0
	case mentionMsg:
		found := c.mentionSuggestions()
		query, _ := c.mentionQuery()
		// the token replaces the typed @ and name, and the space after it ends the mention
		cursor := c.field.Cursor()
		c.field.Replace(cursor-len(query)-1, cursor, c.mentionToken(found[min(c.suggestion, len(found)-1)])+" ") //nolint:errcheck
		c.suggestion = 0
	case privateMsg:
		c.private = !c.private
	case chooseMsg:
		if c.attaching {
			n := len(c.files)
			c.suggestion = (c.suggestion + msg.step + n) % n
			c.describeFile()
			break
		}

		n := len(c.suggestions()) + len(c.mentionSuggestions())
		c.suggestion = (c.suggestion + msg.step + n) % n
	case hideSuggestionsMsg:
		c.hidden = c.typedQuery()
	default:
		return nil, false
	}

	return nil, true
}

// input gives msg to the text field, or to the path prompt while attaching. changed reports whether it changed the
// text.
func (c *composer) input(msg tea.Msg) (cmd tea.Cmd, changed bool) {
	if c.attaching {
		typed := c.prompt.Value()
		_, cmd := c.prompt.Update(msg)
		if c.prompt.Value() != typed {
			c.refreshFiles()
		}

		return cmd, false
	}

	// typing a different shortcode or mention chooses its first suggestion again
	typed, text := c.typedQuery(), c.field.Value()
	_, cmd = c.field.Update(msg)
	if c.typedQuery() != typed {
		c.suggestion = 0
	}

	return cmd, c.field.Value() != text
}

// startAttaching shows the path prompt and moves typing to it.
func (c *composer) startAttaching() tea.Cmd {
	c.attaching = true
	prompt := c.prompt.Raw()
	prompt.SetValue(c.attachDir)
	prompt.CursorEnd()
	c.refreshFiles()
	c.field.Update(ui.UnfocusMsg{})
	_, cmd := c.prompt.Update(ui.FocusMsg{})
	return cmd
}

// stopAttaching hides path prompt and moves typing back to the text field.
func (c *composer) stopAttaching() tea.Cmd {
	c.attaching = false
	c.prompt.Update(ui.UnfocusMsg{})
	_, cmd := c.field.Update(ui.FocusMsg{})
	return cmd
}

// addImage puts an [image N] token at the cursor for an image that starts to upload, and returns its number and the
// counter of its bytes. The token stands for the image until the upload ends.
func (c *composer) addImage() (int, *transfer, error) {
	text, cursor := c.field.Value(), c.field.Cursor()
	// numbering starts over once the draft has no images
	if c.uploads == 0 && !tokenPattern.MatchString(text) {
		clear(c.images)
		c.nextImage = 0
	}

	c.nextImage++
	n := c.nextImage
	token := fmt.Sprintf("[image %d]\n", n)
	if cursor > 0 && text[cursor-1] != '\n' {
		token = "\n" + token
	}

	if err := c.field.Replace(cursor, cursor, token); err != nil {
		return 0, nil, fmt.Errorf("draft too long for another image")
	}

	c.images[n] = ""
	c.uploads++
	progress := &transfer{}
	c.transfers = append(c.transfers, progress)
	c.unfocus()
	return n, progress, nil
}

// dropImage removes image n from the draft, with the line break after its token, keeping the cursor in place.
func (c *composer) dropImage(n int) {
	pattern := regexp.MustCompile(fmt.Sprintf(`\[image %d\]\n?`, n))
	if found := pattern.FindStringIndex(c.field.Value()); found != nil {
		c.field.Replace(found[0], found[1], "") //nolint:errcheck
	}

	delete(c.images, n)
}

// progress returns how much of the image uploads is sent, from 0 to 1. ok is false when none runs.
func (c composer) progress() (done float64, ok bool) {
	var sent, size int64
	for _, t := range c.transfers {
		sent += t.sent.Load()
		size += t.size.Load()
	}

	if size == 0 {
		return 0, len(c.transfers) > 0
	}

	return float64(sent) / float64(size), true
}

// draft returns the draft as rich text. Image tokens turn into their markdown, except tokens of uploads in flight, and
// mention tokens into references to their entities.
func (c composer) draft() sdk.RichDetails {
	text := tokenPattern.ReplaceAllStringFunc(c.field.Value(), func(token string) string {
		n, _ := strconv.Atoi(tokenPattern.FindStringSubmatch(token)[1])
		if markdown := c.images[n]; markdown != "" {
			return markdown
		}

		return token
	})

	rich := sdk.RichDetails{Entities: make(map[sdk.RichEntityId]sdk.RichEntityDetails)}
	rich.Markdown = mentionTokenPattern.ReplaceAllStringFunc(text, func(token string) string {
		user, ok := c.mentions[token]
		if !ok {
			return token
		}

		id := sdk.NewRichEntityId(int64(len(rich.Entities)))
		rich.Entities[id] = sdk.RichEntityDetails{Type: "mention", User: &user}
		return id.Markdown()
	})

	return rich
}

// setDraft fills the text field with rich, showing its mentions and images as tokens.
func (c *composer) setDraft(rich sdk.RichDetails) {
	if c.uploads == 0 {
		clear(c.images)
		c.nextImage = 0
	}

	clear(c.mentions)
	text := mentions(rich, c.mentionToken)
	c.field.SetValue(imagePattern.ReplaceAllStringFunc(text, func(markdown string) string {
		c.nextImage++
		c.images[c.nextImage] = markdown
		return fmt.Sprintf("[image %d]", c.nextImage)
	}))
}

// mentionToken returns the token that stands for a mention of user in the draft. Friends whose cut nicknames match get
// numbered tokens.
func (c composer) mentionToken(user sdk.UserDetails) string {
	label := "@" + strings.NewReplacer("]", "", "\n", " ").Replace(mentionName(user))
	token := "[" + label + "]"
	for n := 2; ; n++ {
		if known, ok := c.mentions[token]; !ok || known.Id == user.Id {
			break
		}

		token = fmt.Sprintf("[%s %d]", label, n)
	}

	c.mentions[token] = user
	return token
}

// path returns the chosen completion of the attach prompt, or the typed path when there are no completions.
func (c composer) path() string {
	typed := c.prompt.Value()
	if len(c.files) == 0 {
		return typed
	}

	dir, _ := imagefile.Split(typed)
	return dir + c.files[min(c.suggestion, len(c.files)-1)]
}

// atFolder reports whether the attach prompt points to a folder.
func (c composer) atFolder() bool {
	dir, name := imagefile.Split(c.path())
	return dir != "" && name == ""
}

// completePath puts the chosen completion into the attach prompt.
func (c *composer) completePath() {
	prompt := c.prompt.Raw()
	prompt.SetValue(c.path())
	prompt.CursorEnd()
	c.refreshFiles()
}

// refreshFiles completes the path typed into the attach prompt and describes the file it points to.
func (c *composer) refreshFiles() {
	c.files, c.suggestion = imagefile.Completions(c.prompt.Value()), 0
	c.describeFile()
}

// describeFile describes the file the attach prompt points to, or why it can't be attached.
func (c *composer) describeFile() {
	info, err := imagefile.Describe(c.path(), imagefile.MaxBytes)
	switch {
	case err != nil:
		c.fileInfo = ui.DangerStyle.Render(err.Error())
	case info != "":
		c.fileInfo = ui.MutedStyle.Render(info)
	default:
		c.fileInfo = ""
	}
}

// shortcodeQuery returns the name of the shortcode being typed before the cursor, like sm for :sm, or "" when there is
// none. It needs two characters, as one would match too many.
func (c composer) shortcodeQuery() string {
	match := shortcodeQueryPattern.FindStringSubmatch(c.typedLine())
	if match == nil {
		return ""
	}

	return match[1]
}

// mentionQuery returns the start of the nickname typed after @ before the cursor, and whether there is a mention being
// typed. A bare @ starts one with an empty query.
func (c composer) mentionQuery() (string, bool) {
	match := mentionQueryPattern.FindStringSubmatch(c.typedLine())
	if match == nil {
		return "", false
	}

	return match[1], true
}

// typedLine returns the line of the cursor up to it.
func (c composer) typedLine() string {
	text, cursor := c.field.Value(), c.field.Cursor()
	return text[strings.LastIndexByte(text[:cursor], '\n')+1 : cursor]
}

// typedQuery returns the shortcode or mention being typed with its : or @, or "" when there is none.
func (c composer) typedQuery() string {
	if query := c.shortcodeQuery(); query != "" {
		return ":" + query
	}

	if query, ok := c.mentionQuery(); ok {
		return "@" + query
	}

	return ""
}

// suggesting reports whether it suggests shortcodes and mentions, which it does while typing in insert mode.
func (c composer) suggesting() bool {
	return c.typing() && !c.attaching && c.field.Inserting()
}

// suggestions returns shortcodes for the one being typed, unless esc hid them.
func (c composer) suggestions() []ui.Shortcode {
	if !c.suggesting() {
		return nil
	}

	query := c.shortcodeQuery()
	if query == "" || ":"+query == c.hidden {
		return nil
	}

	return ui.SuggestShortcodes(query, suggestionLimit)
}

// mentionSuggestions returns up to suggestionLimit friends whose nicknames contain the mention being typed, ignoring
// case, unless esc hid them.
func (c composer) mentionSuggestions() []sdk.UserDetails {
	if !c.suggesting() {
		return nil
	}

	query, ok := c.mentionQuery()
	if !ok || "@"+query == c.hidden {
		return nil
	}

	// a name that starts with the query goes first, then one with a word that does
	ranks := make([][]sdk.UserDetails, 3)
	for _, friend := range c.friends {
		if rank, ok := ui.Fuzzy(query, friend.Nickname.Value()); ok && rank < len(ranks) {
			ranks[rank] = append(ranks[rank], friend)
		}
	}

	found := slices.Concat(ranks...)
	return found[:min(len(found), suggestionLimit)]
}

// actions builds keys of the open composer. While typing, only the keys that can't be text work. livePreview tells
// that the draft already shows as a post, so it needs no preview.
func (c composer) actions(livePreview bool) []ui.Action {
	switch {
	case c.attaching:
		return c.attachActions()
	case c.confirmDiscard:
		return []ui.Action{
			{Key: keys.Bind("discard", keys.Community.Discard), Msg: discardMsg{}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelDiscardMsg{}},
		}
	case c.confirmThread:
		return []ui.Action{
			{Key: keys.Bind("send", keys.Common.Confirm, keys.Community.Post), Msg: submitMsg{}},
			{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelThreadMsg{}},
		}
	case c.menu:
		return c.menuActions(livePreview)
	}

	post := ui.Action{Key: keys.Bind(c.submitLabel(), keys.Community.Post), Msg: submitMsg{}}
	if c.previewing {
		return []ui.Action{{Key: keys.Bind("edit", keys.Common.Cancel, keys.Community.Preview), Msg: previewMsg{}}, post}
	}

	var insert ui.Action
	if found := c.suggestions(); len(found) > 0 {
		name := ":" + found[min(c.suggestion, len(found)-1)].Name + ":"
		insert = ui.Action{Key: keys.Bind("insert "+name, keys.Common.Complete, keys.Common.Confirm), Msg: completeMsg{}}
	} else if found := c.mentionSuggestions(); len(found) > 0 {
		name := "@" + found[min(c.suggestion, len(found)-1)].Nickname.Value()
		insert = ui.Action{Key: keys.Bind("mention "+name, keys.Common.Complete, keys.Common.Confirm), Msg: mentionMsg{}}
	}

	menu := ui.Action{Key: keys.Bind("menu", keys.Community.Menu), Msg: menuMsg{}}
	if insert.Msg != nil {
		return []ui.Action{
			insert,
			{Key: keys.Bind("hide", keys.Common.Cancel), Msg: hideSuggestionsMsg{}},
			post,
			{Key: keys.Bind("next", keys.Common.NextSuggestion), Msg: chooseMsg{step: 1}},
			{Key: keys.Bind("previous", keys.Common.PreviousSuggestion), Msg: chooseMsg{step: -1}},
			menu,
		}
	}

	var actions []ui.Action
	if c.field.Value() != "" {
		actions = append(actions, post)
	}

	actions = append(actions, menu)
	// esc goes to the text field until it is in normal mode with no command typed
	if c.field.Idle() {
		actions = append(actions, ui.Action{Key: keys.Bind("close", keys.Common.Cancel), Msg: closeMsg{}})
	}

	return actions
}

// attachActions builds keys of the path prompt.
func (c composer) attachActions() []ui.Action {
	desc := "attach"
	if c.atFolder() {
		desc = "open"
	}

	actions := []ui.Action{{Key: keys.Bind(desc, keys.Common.Confirm), Msg: attachDoneMsg{}}}
	if len(c.files) > 0 {
		actions = append(actions,
			ui.Action{Key: keys.Bind("complete", keys.Common.Complete), Msg: completePathMsg{}},
			ui.Action{Key: keys.Bind("next", keys.Common.NextSuggestion), Msg: chooseMsg{step: 1}},
			ui.Action{Key: keys.Bind("previous", keys.Common.PreviousSuggestion), Msg: chooseMsg{step: -1}})
	}

	return append(actions, ui.Action{Key: keys.Bind("cancel", keys.Common.Cancel), Msg: cancelAttachMsg{}})
}

// menuActions builds keys of the menu. Preview and discard need a draft, and private needs a mention.
func (c composer) menuActions(livePreview bool) []ui.Action {
	var actions []ui.Action
	if c.field.Value() != "" && !livePreview {
		actions = append(actions, ui.Action{Key: keys.Bind("preview", keys.Community.Preview), Msg: previewMsg{}})
	}

	actions = append(actions,
		ui.Action{Key: keys.Bind("attach image", keys.Community.Attach), Msg: attachMsg{}},
		ui.Action{Key: keys.Bind("paste image", keys.Community.PasteImage), Msg: pasteImageMsg{}})
	// as on the web, only a new post that mentions someone can be private
	if c.writesPost() && len(c.draft().Entities) > 0 {
		desc := "make private"
		if c.private {
			desc = "make public"
		}

		actions = append(actions, ui.Action{Key: keys.Bind(desc, keys.Community.Private), Msg: privateMsg{}})
	}

	if c.field.Value() != "" {
		actions = append(actions, ui.Action{Key: keys.Bind("discard draft", keys.Community.Discard), Msg: discardMsg{}})
	}

	return append(actions, ui.Action{Key: keys.Bind("back", keys.Common.Cancel, keys.Community.Menu), Msg: closeMenuMsg{}})
}

func (c composer) submitLabel() string {
	switch {
	case c.editing != nil:
		return "save"
	case c.replyTo != nil:
		return "reply"
	}

	return "post"
}

// question returns what the open composer asks to confirm, or "".
func (c composer) question() string {
	switch {
	case c.menu:
		return "Draft"
	case c.confirmDiscard && c.editing != nil:
		return "Discard your changes?"
	case c.confirmDiscard:
		return "Discard this draft?"
	case c.confirmThread:
		return newThreadQuestion
	}

	return ""
}

// view renders the text field at width, growing up to rows. title names what it writes and note tells its state.
func (c composer) view(width, rows int) (view, title, note string) {
	// lines wrap where they will in the thread, and the border and padding take the margins around it
	c.field.SetWidth(width)
	c.field.SetMaxRows(rows)
	// one cell narrower than the text field, since a single line input draws an extra cell for the cursor
	c.prompt.Raw().SetWidth(width - 1)

	title, placeholder := "new post", "What's on your mind?"
	switch {
	case c.privatePost():
		title = "new private post"
	case c.editing != nil:
		title, placeholder = "edit post", "Edit your post"
	case c.replyTo != nil:
		author, _ := metaParts(*c.replyTo)
		title, placeholder = "reply to "+author+" · "+FirstLine(*c.replyTo), "Type your reply"
	}

	// the length shows past 999 characters, as on the web
	if n := utf8.RuneCountInString(c.draft().Markdown); n > 999 {
		note = fmt.Sprintf("%d / %d", n, charLimit)
	}

	if done, ok := c.progress(); ok {
		note = fmt.Sprintf("uploading %d%%", int(done*100))
	}

	if c.submitting {
		note = "saving"
	}

	post := ":w"
	if k := keys.Community.Post.Key(); k != "" {
		post = k + " or :w"
	}

	placeholder += " " + post + " sends, " + keys.Common.Cancel.Key() + " twice closes"
	c.field.Title, c.field.Note, c.field.Placeholder = title, note, placeholder
	return c.field.View(), title, note
}

// popups returns what floats next to the composer, the nearest first: the path prompt with its completions, or the
// suggestions for what is being typed. They fit into width x height cells.
func (c composer) popups(width, height int) []string {
	rows := max(min(suggestionLimit, height-2), 1)
	if c.attaching {
		popups := []string{c.prompt.View()}
		switch {
		case len(c.files) > 0:
			options := make([]ui.Option, len(c.files))
			for i, name := range c.files {
				options[i].Text = name
			}

			_, name := imagefile.Split(c.prompt.Value())
			rows = max(min(suggestionLimit, height-2-lipgloss.Height(popups[0])), 1)
			popups = append(popups, ui.Popup(c.fileInfo, options, name,
				min(c.suggestion, len(options)-1), rows, min(width, 60)))
		case c.fileInfo != "":
			popups = append(popups, ui.Box("", c.fileInfo, ui.ColorBorder))
		}

		return popups
	}

	var options []ui.Option
	query := c.typedQuery()
	for _, shortcode := range c.suggestions() {
		options = append(options, ui.Option{Text: ":" + shortcode.Name + ":", Note: shortcode.Emoji})
	}

	for _, friend := range c.mentionSuggestions() {
		about, _, _ := strings.Cut(friend.Description.Value(), "\n")
		options = append(options, ui.Option{Text: "@" + mentionName(friend), Note: ui.Emojize(about)})
	}

	if len(options) == 0 {
		return nil
	}

	return []string{ui.Popup("", options, query[1:], min(c.suggestion, len(options)-1), rows, min(width, 44))}
}
