// Package person draws users: their avatars and their profile cards.
package person

import (
	"context"
	"image"
	"io"
	"log/slog"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
	"github.com/charmbracelet/x/ansi"
)

const (
	// maxAvatarBytes limits the download of an avatar.
	maxAvatarBytes = 10 << 20
	// maxDownloads is the number of avatars that download at once.
	maxDownloads = 4
)

// Size is the size of an avatar in cells.
type Size struct{ Cols, Rows int }

// Small goes beside a post, and Large on a profile card.
var (
	Small = Size{Cols: 4, Rows: 2}
	Large = Size{Cols: 10, Rows: 5}
)

// Gutter is the width a small avatar takes with the space after it.
var Gutter = Small.Cols + 1

type faceKey struct {
	file int64
	size Size
}

// LoadedMsg carries an avatar uploaded to the terminal. id is 0 when it failed to load.
type LoadedMsg struct {
	key    faceKey
	id     uint32
	upload string
}

// WantedMsg reports that a drawn avatar waits for its download.
type WantedMsg struct{}

// Faces draws avatars with terminal graphics. Users without an avatar show as colored initials, and so does everyone
// when the terminal has no graphics. All its methods run on the update loop.
type Faces struct {
	client   *sdk.Client
	graphics *ui.Graphics
	// markdown renders descriptions
	markdown *ui.Markdown
	// ids holds the uploaded image of an avatar, 0 while it loads or after it failed
	ids   map[faceKey]uint32
	queue []tea.Cmd
	// wanted has a value while queue has downloads that Load didn't start
	wanted chan struct{}
	slots  chan struct{}
}

// NewFaces creates Faces. With nil graphics it draws initials only.
func NewFaces(client *sdk.Client, graphics *ui.Graphics) *Faces {
	return &Faces{
		client:   client,
		graphics: graphics,
		markdown: ui.NewMarkdown(),
		ids:      make(map[faceKey]uint32),
		wanted:   make(chan struct{}, 1),
		slots:    make(chan struct{}, maxDownloads),
	}
}

// View draws the avatar of user, or their initials until it loads. The first call for an avatar queues its download.
func (f *Faces) View(user *sdk.UserDetails, size Size) string {
	if user == nil {
		return Initials("?", 0, size)
	}

	if f.graphics != nil && user.Avatar != nil {
		key := faceKey{file: user.Avatar.Id.Value(), size: size}
		id, known := f.ids[key]
		if id != 0 {
			return ui.Placeholder(id, size.Cols, size.Rows)
		}

		if !known {
			f.ids[key] = 0
			f.queue = append(f.queue, f.download(key, user.Avatar))
			select {
			case f.wanted <- struct{}{}:
			default:
			}
		}
	}

	return Initials(user.Nickname.Value(), user.Id.Value(), size)
}

// Wait returns the command that delivers WantedMsg once a drawn avatar needs its download.
func (f *Faces) Wait() tea.Cmd {
	return func() tea.Msg {
		<-f.wanted
		return WantedMsg{}
	}
}

// Load returns the command that downloads the queued avatars.
func (f *Faces) Load() tea.Cmd {
	cmds := f.queue
	f.queue = nil
	return tea.Batch(cmds...)
}

// Put keeps a loaded avatar and returns the command that sends it to the terminal.
func (f *Faces) Put(msg LoadedMsg) tea.Cmd {
	if msg.id == 0 {
		return nil
	}

	f.ids[msg.key] = msg.id
	return tea.Raw(msg.upload)
}

// download returns the command that loads file and uploads it as key. On failure it only logs the error, and the
// initials stay.
func (f *Faces) download(key faceKey, file *sdk.FileDescriptor) tea.Cmd {
	return func() tea.Msg {
		f.slots <- struct{}{}
		defer func() { <-f.slots }()

		body, err := f.client.DownloadFile(context.Background(), file)
		if err != nil {
			slog.Warn("avatar", "err", err)
			return LoadedMsg{key: key}
		}
		defer body.Close() //nolint:errcheck

		data, err := io.ReadAll(io.LimitReader(body, maxAvatarBytes))
		if err != nil {
			slog.Warn("avatar", "err", err)
			return LoadedMsg{key: key}
		}

		img, err := ui.DecodeImage(data)
		if err != nil {
			slog.Warn("avatar", "err", err)
			return LoadedMsg{key: key}
		}

		id, upload, err := f.graphics.Upload(ui.Round(img, key.size.Cols*32), key.size.Cols, key.size.Rows)
		if err != nil {
			slog.Warn("avatar", "err", err)
		}

		return LoadedMsg{key: key, id: id, upload: upload}
	}
}

// Preview uploads img as a small avatar. It returns the image ID and the sequence that sends it to the terminal, or 0
// when the terminal has no graphics.
func (f *Faces) Preview(img image.Image) (uint32, string) {
	if f.graphics == nil {
		return 0, ""
	}

	id, upload, err := f.graphics.Upload(ui.Round(img, Small.Cols*32), Small.Cols, Small.Rows)
	if err != nil {
		slog.Warn("avatar preview", "err", err)
	}

	return id, upload
}

// Forget returns the command that frees a preview.
func (f *Faces) Forget(id uint32) tea.Cmd {
	if id == 0 {
		return nil
	}

	return tea.Raw(f.graphics.Delete(id))
}

// Beside puts the small avatar of user to the left of body. A shorter body gets empty lines, so the picture isn't cut.
func (f *Faces) Beside(user *sdk.UserDetails, body string) string {
	face := strings.Split(f.View(user, Small), "\n")
	lines := strings.Split(body, "\n")
	for len(lines) < Small.Rows {
		lines = append(lines, "")
	}

	for i := range lines {
		if i < len(face) {
			lines[i] = face[i] + " " + lines[i]
		} else {
			lines[i] = strings.Repeat(" ", Gutter) + lines[i]
		}
	}

	return strings.Join(lines, "\n")
}

// tints color initials by user. They are light enough for ink on any terminal background.
var tints = []string{"#8FB8DE", "#E0A872", "#9CC79A", "#D79AC0", "#C9B867", "#8FCBC4", "#B7A6E0", "#E29A8F"}

// ink is the color of initials on a tint.
const ink = "#1B1B1B"

// Initials draws the first letters of the first two words of name on the tint of user id. The small size takes only
// its first line.
func Initials(name string, id int64, size Size) string {
	letters := ""
	for i, word := range strings.Fields(name) {
		if i == 2 {
			break
		}

		cluster, _ := ansi.FirstGraphemeCluster(word, ansi.GraphemeWidth)
		letters += strings.Map(unicode.ToUpper, cluster)
	}

	letters = ansi.Truncate(letters, size.Cols, "")
	style := lipgloss.NewStyle().
		Background(lipgloss.Color(tints[int(id%int64(len(tints))+int64(len(tints)))%len(tints)])).
		Foreground(lipgloss.Color(ink)).
		Bold(true).
		Width(size.Cols).
		Align(lipgloss.Center)
	if size == Small {
		return style.Render(letters) + "\n" + strings.Repeat(" ", size.Cols)
	}

	return style.Height(size.Rows).AlignVertical(lipgloss.Center).Render(letters)
}
