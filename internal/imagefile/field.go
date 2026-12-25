package imagefile

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/keys"
	"git.getfriend.ly/ai/cli/internal/person"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// Messages produced by key actions of the field.
type (
	// chooseMsg moves the chosen completion by step
	chooseMsg struct{ step int }
	// completeMsg puts the chosen completion into the field
	completeMsg struct{}
	// hideMsg hides the completions until the path changes
	hideMsg struct{}
)

// LoadedMsg carries the preview of the image at path. id is 0 when it failed to load or the terminal has no graphics.
type LoadedMsg struct {
	path   string
	id     uint32
	upload string
}

// current is the text of the field while the avatar stays as it is. Any edit replaces the whole text.
const current = "current picture"

// maxOptions is the most completions the field shows at once.
const maxOptions = 8

// Field is the avatar field of a form. It takes the path of an image, typed with completions or dropped onto the
// terminal. Face previews the image.
type Field struct {
	*ui.Field
	label  string
	screen screen.Type
	faces  *person.Faces

	focused bool
	// files completes the typed path, and hidden hides them
	files  []string
	chosen int
	hidden bool

	// info describes the image at path shown, and id is its preview, 0 until it loads
	info  string
	shown string
	id    uint32
}

// NewField creates new Field of the form on a screen.
func NewField(label string, on screen.Type, faces *person.Faces) *Field {
	input := textinput.New()
	input.Prompt = ""
	input.Placeholder = "path to an image, or drop a file here"
	field := &Field{Field: ui.NewField(input), label: label, screen: on, faces: faces}
	field.Check = func(text string) string {
		if text == "" || text == current {
			return ""
		}

		info, err := Describe(text, maxAvatarSource)
		if err != nil {
			return err.Error()
		}

		if info == "" {
			return "no image there"
		}

		return ""
	}

	return field
}

// Reset fills the field for a user, who may have an avatar already. The command frees the preview.
func (f *Field) Reset(avatar *sdk.FileDescriptor) tea.Cmd {
	text := ""
	if avatar != nil {
		text = current
	}

	return f.Pick(text)
}

// Pick replaces the text with path and loads its preview.
func (f *Field) Pick(path string) tea.Cmd {
	f.Set(path)
	f.Raw().CursorEnd()
	return f.refresh()
}

func (f *Field) Update(msg tea.Msg) (ui.Component, tea.Cmd) {
	switch msg := msg.(type) {
	case chooseMsg:
		f.chosen = (f.chosen + msg.step + len(f.files)) % len(f.files)
		return f, f.preview()
	case completeMsg:
		return f, f.Pick(f.path())
	case hideMsg:
		f.hidden = true
		return f, f.preview()
	case ui.FocusMsg:
		f.focused = true
	case ui.UnfocusMsg:
		f.focused = false
	}

	before := f.Value()
	if before == current {
		f.Raw().CursorEnd()
	}

	_, cmd := f.Field.Update(msg)
	after := f.Value()
	if after == before {
		return f, cmd
	}

	if before == current {
		typed, added := strings.CutPrefix(after, current)
		if !added {
			typed = ""
		}

		return f, tea.Batch(cmd, f.Pick(typed))
	}

	return f, tea.Batch(cmd, f.refresh())
}

// refresh completes the typed path. A path that already names a file or a folder in full has nothing to complete.
func (f *Field) refresh() tea.Cmd {
	f.files, f.chosen, f.hidden = nil, 0, false
	if text := f.Value(); text != "" && text != current {
		f.files = Completions(text)
		if slices.Contains(f.files, text[strings.LastIndex(text, "/")+1:]) {
			f.files = nil
		}
	}

	return f.preview()
}

// completing reports whether the completions show.
func (f *Field) completing() bool {
	return f.focused && !f.hidden && len(f.files) > 0
}

// path returns the chosen completion, or the typed path when there are none.
func (f *Field) path() string {
	typed := f.Value()
	if !f.completing() {
		return typed
	}

	return typed[:strings.LastIndex(typed, "/")+1] + f.files[f.chosen]
}

// preview loads the image at path, and frees the last preview when there is no image.
func (f *Field) preview() tea.Cmd {
	path := f.path()
	f.info = ""
	if path != "" && path != current {
		// Check shows the error
		f.info, _ = Describe(path, maxAvatarSource)
	}

	if f.info == "" {
		f.shown = ""
		return f.show(0)
	}

	if path == f.shown {
		return nil
	}

	f.shown = path
	return func() tea.Msg {
		id, upload := f.load(path)
		return router.TargetMsg{Type: f.screen, Inner: LoadedMsg{path: path, id: id, upload: upload}}
	}
}

// load uploads the preview of the image at path. The id is 0 when that fails, and saving shows the error.
func (f *Field) load(path string) (id uint32, upload string) {
	path, err := Clean(path)
	if err != nil {
		return 0, ""
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, ""
	}

	img, _, err := square(raw)
	if err != nil {
		return 0, ""
	}

	return f.faces.Preview(img)
}

// Show draws a loaded preview. It drops one for an earlier path.
func (f *Field) Show(msg LoadedMsg) tea.Cmd {
	if msg.path != f.shown {
		return f.faces.Forget(msg.id)
	}

	return tea.Sequence(tea.Raw(msg.upload), f.show(msg.id))
}

// show replaces the preview and frees the last one.
func (f *Field) show(id uint32) tea.Cmd {
	last := f.id
	f.id = id
	return f.faces.Forget(last)
}

// Face draws the small avatar as it will look: the picked image, the avatar user has, or initials of name.
func (f *Field) Face(name string, user *sdk.UserDetails) string {
	switch {
	case f.id != 0:
		return ui.Placeholder(f.id, person.Small.Cols, person.Small.Rows)
	case f.Value() == current:
		return f.faces.View(user, person.Small)
	case user != nil:
		return person.Initials(name, user.Id.Value(), person.Small)
	}

	return person.Initials(name, 0, person.Small)
}

// Actions returns the keys of the completions, or nil while none show.
func (f *Field) Actions() []ui.Action {
	if !f.completing() {
		return nil
	}

	desc := "pick"
	if strings.HasSuffix(f.path(), "/") {
		desc = "open"
	}

	return []ui.Action{
		{Key: keys.Bind(desc, keys.Common.Complete, keys.Common.Confirm), Msg: completeMsg{}},
		{Key: keys.Bind("next", keys.Common.NextSuggestion), Msg: chooseMsg{step: 1}},
		{Key: keys.Bind("previous", keys.Common.PreviousSuggestion), Msg: chooseMsg{step: -1}},
		{Key: keys.Bind("hide", keys.Common.Cancel), Msg: hideMsg{}},
	}
}

// View renders the field with what it holds in the title.
func (f *Field) View() string {
	f.Title = f.label
	switch {
	case f.Value() == current:
		f.Title += " · backspace removes it"
	case f.info != "" && !f.completing():
		f.Title += " · " + f.info
	}

	return f.Field.View()
}

// Over draws the completions over a form of width x height. The field starts at line y of the form, and the
// completions go under it, or above it when there is more room.
func (f *Field) Over(form string, y, width, height int) string {
	if !f.completing() {
		return form
	}

	options := make([]ui.Option, len(f.files))
	for i, name := range f.files {
		options[i].Text = name
	}

	below, inner := y+lipgloss.Height(f.View()), min(width-4, ui.FormWidth)
	room := max(height-below, y)
	typed := f.Value()
	popup := ui.Popup(ui.MutedStyle.Render(f.info), options, typed[strings.LastIndex(typed, "/")+1:], f.chosen,
		max(min(maxOptions, room-2), 1), inner-6)
	if room > height-below {
		below = y - lipgloss.Height(popup)
	}

	// Overlay draws only over lines that are there
	form += strings.Repeat("\n", max(height-lipgloss.Height(form), 0))
	return ui.Overlay(form, popup, (width-inner)/2+2, below)
}

// Upload sends the picked image with send, one of the uploads of the SDK. It returns nil when no image is picked.
func Upload(path string, send func(name string, data *bytes.Reader) (*sdk.FileDescriptor, error)) (*sdk.FileDescriptor, error) {
	if path == "" {
		return nil, nil
	}

	name, data, err := Avatar(path)
	if err != nil {
		return nil, err
	}

	file, err := send(name, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to upload picture: %w", err)
	}

	return file, nil
}
