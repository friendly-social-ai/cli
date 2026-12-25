package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/draw"
)

// maxImagePixels limits the size of a decoded image, enough for a 24 megapixel photo. A small file can hold a huge
// image, and a pixel takes up to 4 bytes in memory, or 8 with 16-bit colors.
const maxImagePixels = 25_000_000

// decoding lets one image decode at a time, so a post with many large ones doesn't hold them all in memory.
var decoding sync.Mutex

// DecodeImage decodes a png, jpeg or gif from the server, shrunk to the size Upload sends to the terminal.
func DecodeImage(data []byte) (image.Image, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to decode image: %w", err)
	}

	pixels := int64(config.Width) * int64(config.Height)
	if config.ColorModel == color.RGBA64Model || config.ColorModel == color.NRGBA64Model {
		pixels *= 2
	}

	if pixels > maxImagePixels {
		return nil, fmt.Errorf("image is too large: %dx%d pixels", config.Width, config.Height)
	}

	decoding.Lock()
	defer decoding.Unlock()

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to decode image: %w", err)
	}

	return downscale(img, maxGraphicsSide), nil
}

// thumbnailSide is the largest side of a Thumbnail in pixels. RenderImage draws one pixel per column.
const thumbnailSide = 320

// Thumbnail returns img shrunk to the detail that RenderImage can show, for keeping in memory.
func Thumbnail(img image.Image) image.Image {
	return downscale(img, thumbnailSide)
}

// Round returns the center square of img scaled to side pixels and cut to a circle.
func Round(img image.Image, side int) image.Image {
	b := img.Bounds()
	n := min(b.Dx(), b.Dy())
	from := image.Rect(0, 0, n, n).Add(b.Min).Add(image.Pt((b.Dx()-n)/2, (b.Dy()-n)/2))
	out := image.NewNRGBA(image.Rect(0, 0, side, side))
	draw.CatmullRom.Scale(out, out.Rect, img, from, draw.Src, nil)

	r := float64(side) / 2
	for y := range side {
		for x := range side {
			// the edge fades over one pixel
			inside := r - math.Hypot(float64(x)+0.5-r, float64(y)+0.5-r)
			c := out.NRGBAAt(x, y)
			out.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(float64(c.A) * max(min(inside+0.5, 1), 0))})
		}
	}

	return out
}

// RenderImage draws img with half-block characters, each cell holding two vertically stacked pixels.
// Result fits into width cells and maxRows lines keeping aspect ratio. Requires truecolor terminal.
func RenderImage(img image.Image, width, maxRows int) string {
	bounds := img.Bounds()
	if bounds.Dx() == 0 || bounds.Dy() == 0 || width <= 0 || maxRows <= 0 {
		return ""
	}

	w := min(width, bounds.Dx())
	h := bounds.Dy() * w / bounds.Dx()
	if h > maxRows*2 {
		h = maxRows * 2
		w = max(bounds.Dx()*h/bounds.Dy(), 1)
	}
	h = max(h+h%2, 2)

	var b strings.Builder
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x++ {
			tr, tg, tb, _ := average(img, bounds, x, y, w, h)
			br, bg, bb, _ := average(img, bounds, x, y+1, w, h)
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", tr, tg, tb, br, bg, bb)
		}

		b.WriteString("\x1b[0m")
		if y+2 < h {
			b.WriteByte('\n')
		}
	}

	return b.String()
}

// average returns mean alpha-premultiplied color of source pixels covered by cell (x, y) of w*h grid.
// Ignoring alpha of the result composites it over black.
func average(img image.Image, bounds image.Rectangle, x, y, w, h int) (uint8, uint8, uint8, uint8) {
	x0 := bounds.Min.X + x*bounds.Dx()/w
	x1 := max(bounds.Min.X+(x+1)*bounds.Dx()/w, x0+1)
	y0 := bounds.Min.Y + y*bounds.Dy()/h
	y1 := max(bounds.Min.Y+(y+1)*bounds.Dy()/h, y0+1)

	// At allocates for each pixel, which doubles the memory of a large image. The images of the standard library also
	// have RGBA64At, which doesn't.
	at := func(x, y int) color.RGBA64 { return color.RGBA64Model.Convert(img.At(x, y)).(color.RGBA64) }
	if img, ok := img.(image.RGBA64Image); ok {
		at = img.RGBA64At
	}

	var r, g, b, a, n uint64
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			c := at(px, py)
			r, g, b, a, n = r+uint64(c.R), g+uint64(c.G), b+uint64(c.B), a+uint64(c.A), n+1
		}
	}

	return uint8(r / n >> 8), uint8(g / n >> 8), uint8(b / n >> 8), uint8(a / n >> 8)
}
