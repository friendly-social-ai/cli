package community

import (
	"context"
	"fmt"
	"image"
	"log/slog"
	"strings"

	tea "charm.land/bubbletea/v2"
	"git.getfriend.ly/ai/cli/internal/router"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/ui"
)

// maxDownloads is the number of post images that load at once.
const maxDownloads = 4

// imageMsg carries a loaded image or rendered display math. img is nil when that failed.
type imageMsg struct {
	url        string
	img        image.Image
	math       bool
	id         uint32
	cols, rows int
	upload     string
	// drawing is the half-block drawing of img when there are no terminal graphics, kept in rendered under key
	drawing, key string
}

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

// pictures loads and draws the images and display math of the posts on screen. The screen copies share it.
type pictures struct {
	service  *Service
	graphics *ui.Graphics
	// hidden shows images as [image] without downloading them
	hidden bool
	// loaded holds images by URL and display math by mathKey, rendered caches half-block drawings of images by URL
	// and size
	loaded   map[string]*picture
	rendered map[string]string
	// slots is full while maxDownloads images load
	slots chan struct{}
}

func newPictures(service *Service, graphics *ui.Graphics, hidden bool) *pictures {
	return &pictures{
		service:  service,
		graphics: graphics,
		hidden:   hidden,
		loaded:   make(map[string]*picture),
		rendered: make(map[string]string),
		slots:    make(chan struct{}, maxDownloads),
	}
}

// load downloads images and renders display math to fit width x rows cells, skipping the ones loaded already. Math
// needs terminal graphics, since half-blocks are too coarse for it, and shows as text without them. Images load from
// the top, maxDownloads at a time, since a thread can have hundreds of large ones.
func (p *pictures) load(found []medium, width, rows int) tea.Cmd {
	if p.hidden {
		return nil
	}

	var cmds []tea.Cmd
	var queues [maxDownloads][]tea.Cmd
	images := 0
	for _, m := range found {
		if _, ok := p.loaded[m.key]; ok || m.math && p.graphics == nil {
			continue
		}

		ctx, cancel := context.WithCancel(context.Background())
		p.loaded[m.key] = &picture{cancel: cancel}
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
				case p.slots <- struct{}{}:
					defer func() { <-p.slots }()
				case <-ctx.Done():
				}

				msg.img, _ = p.service.image(ctx, m.key)
				// the user left, and may have come back and started it again
				if ctx.Err() != nil {
					return nil
				}
			}

			// draw or upload the image here, off the update loop, since both take milliseconds
			switch {
			case msg.img != nil && p.graphics != nil:
				msg.cols, msg.rows = cells(msg.img, m.math, width, rows)
				msg.id, msg.upload, _ = p.graphics.Upload(msg.img, msg.cols, msg.rows)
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

// put keeps the loaded picture of msg at the size that fits width x rows cells. It returns the sequence that shows it,
// for tea.Raw. ok is false for a picture that was dropped before it loaded, or loaded twice, and the sequence frees it.
func (p *pictures) put(msg imageMsg, width, rows int) (seq string, ok bool) {
	pic, ok := p.loaded[msg.url]
	if !ok || pic.done {
		if msg.id != 0 {
			seq = p.graphics.Delete(msg.id)
		}

		return seq, false
	}

	pic.img, pic.math, pic.done, pic.id, pic.cols, pic.rows = msg.img, msg.math, true, msg.id, msg.cols, msg.rows
	if msg.drawing != "" {
		p.rendered[msg.key] = msg.drawing
	}

	return msg.upload + p.place(pic, width, rows), true
}

// resize fits all pictures into width x rows cells. It returns the sequence for tea.Raw.
func (p *pictures) resize(width, rows int) string {
	var placed strings.Builder
	for _, pic := range p.loaded {
		placed.WriteString(p.place(pic, width, rows))
	}

	return placed.String()
}

// place resizes uploaded picture pic to fit width x rows cells. It returns the sequence for tea.Raw.
func (p *pictures) place(pic *picture, width, rows int) string {
	if pic.id == 0 {
		return ""
	}

	cols, rows := cells(pic.img, pic.math, width, rows)
	if cols == pic.cols && rows == pic.rows {
		return ""
	}

	pic.cols, pic.rows = cols, rows
	return p.graphics.Place(pic.id, cols, rows)
}

// keep forgets the pictures that aren't in used and stops their downloads. It returns the sequence that frees their
// uploads, for tea.Raw.
func (p *pictures) keep(used []medium) string {
	keep := make(map[string]bool)
	for _, m := range used {
		keep[m.key] = true
	}

	var freed strings.Builder
	for url, pic := range p.loaded {
		if keep[url] {
			continue
		}

		pic.cancel()
		if pic.id != 0 {
			freed.WriteString(p.graphics.Delete(pic.id))
		}
		delete(p.loaded, url)
	}

	clear(p.rendered)
	return freed.String()
}

// math draws display math with key centered in width, as the web does. ok is false until it is ready, or when it can't
// be drawn.
func (p *pictures) math(key string, width int) (drawing string, ok bool) {
	pic, ok := p.loaded[key]
	if !ok || pic.id == 0 {
		return "", false
	}

	indent := strings.Repeat(" ", max(width-pic.cols, 0)/2)
	return indent + strings.ReplaceAll(ui.Placeholder(pic.id, pic.cols, pic.rows), "\n", "\n"+indent), true
}

// image draws the image at url to fit width x rows cells, or says why it doesn't show.
func (p *pictures) image(url string, width, rows int) string {
	pic, ok := p.loaded[url]
	switch {
	case p.hidden:
		return ui.MutedStyle.Render("[image]")
	case !ok || !pic.done:
		return ui.MutedStyle.Render("[loading image]")
	case pic.img == nil:
		return ui.MutedStyle.Render("[image unavailable]")
	case pic.id != 0:
		return ui.Placeholder(pic.id, pic.cols, pic.rows)
	}

	key := renderedKey(url, width, rows)
	if drawing, ok := p.rendered[key]; ok {
		return drawing
	}

	drawing := ui.RenderImage(pic.img, width, rows)
	p.rendered[key] = drawing
	return drawing
}

// renderedKey returns the key of the half-block drawing of url that fits width x rows cells.
func renderedKey(url string, width, rows int) string {
	return fmt.Sprintf("%s@%dx%d", url, width, rows)
}

// cells returns the size in cells of a picture on a screen width cells wide. Math keeps the size of the text around
// it, and an image fills the width up to rows.
func cells(img image.Image, math bool, width, rows int) (int, int) {
	if math {
		return ui.MathCells(img, width)
	}

	return ui.Fit(img, width, rows)
}
