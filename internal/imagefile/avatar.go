package imagefile

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
)

const (
	// maxAvatarSource limits the size of an image picked as an avatar. It gets smaller before the upload.
	maxAvatarSource = 50_000_000
	// avatarSide is the largest side of an uploaded avatar in pixels.
	avatarSide = 1024
)

// Avatar returns the center square of the image at a typed path, encoded for upload, and its file name. The web
// stretches avatars that aren't square.
func Avatar(path string) (name string, data []byte, err error) {
	path, err = Clean(path)
	if err != nil {
		return "", nil, err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, fmt.Errorf("failed to open image: %w", err)
	}

	img, format, err := square(raw)
	if err != nil {
		return "", nil, err
	}

	var b bytes.Buffer
	switch format {
	case "gif":
		err = squareGIF(&b, raw)
	case "jpeg":
		err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 90})
	default:
		err = png.Encode(&b, img)
	}

	if err != nil {
		return "", nil, fmt.Errorf("failed to crop image: %w", err)
	}

	if b.Len() > MaxBytes {
		return "", nil, fmt.Errorf("image is %.1f MB, over the %d MB limit", float64(b.Len())/1_000_000, MaxBytes/1_000_000)
	}

	return filepath.Base(path), b.Bytes(), nil
}

// square decodes raw and returns its center square, at most avatarSide pixels wide and turned upright. Transparent
// parts become black, as on the web.
func square(raw []byte) (image.Image, string, error) {
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("failed to read image: %w", err)
	}

	from := center(img.Bounds())
	side := min(from.Dx(), avatarSide)
	out := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(out, out.Rect, image.Black, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Rect, img, from, draw.Over, nil)
	if format != "jpeg" {
		return out, format, nil
	}

	return upright(out, orientation(raw)), format, nil
}

// center returns the largest square in the middle of b.
func center(b image.Rectangle) image.Rectangle {
	n := min(b.Dx(), b.Dy())
	return image.Rect(0, 0, n, n).Add(b.Min).Add(image.Pt((b.Dx()-n)/2, (b.Dy()-n)/2))
}

// squareGIF writes the center square of the animation raw to b.
func squareGIF(b *bytes.Buffer, raw []byte) error {
	animation, err := gif.DecodeAll(bytes.NewReader(raw))
	if err != nil {
		return err
	}

	from := center(image.Rect(0, 0, animation.Config.Width, animation.Config.Height))
	animation.Config.Width, animation.Config.Height = from.Dx(), from.Dy()
	for i, frame := range animation.Image {
		part := frame.Rect.Intersect(from)
		if part.Empty() {
			// the frame changes nothing inside the square, but its delay still counts
			part = image.Rectangle{Min: from.Min, Max: from.Min.Add(image.Pt(1, 1))}
			frame = image.NewPaletted(part, color.Palette{color.Transparent})
		}

		cut := *frame.SubImage(part).(*image.Paletted)
		cut.Rect = cut.Rect.Sub(from.Min)
		animation.Image[i] = &cut
	}

	return gif.EncodeAll(b, animation)
}

// upright turns a square image the way its EXIF orientation asks. Phones store photos unrotated.
func upright(img *image.RGBA, orientation int) image.Image {
	if orientation < 2 || orientation > 8 {
		return img
	}

	last := img.Rect.Dx() - 1
	out := image.NewRGBA(img.Rect)
	for y := range last + 1 {
		for x := range last + 1 {
			from := [...]image.Point{
				2: {last - x, y}, 3: {last - x, last - y}, 4: {x, last - y},
				5: {y, x}, 6: {y, last - x}, 7: {last - y, last - x}, 8: {last - y, x},
			}[orientation]
			out.SetRGBA(x, y, img.RGBAAt(from.X, from.Y))
		}
	}

	return out
}

// orientation returns the EXIF orientation of a jpeg, from 1 to 8, or 1 when it has none.
func orientation(raw []byte) int {
	for at := 2; at+4 <= len(raw) && raw[at] == 0xFF; {
		end := at + 2 + int(binary.BigEndian.Uint16(raw[at+2:]))
		// the image data comes after all the headers
		if raw[at+1] == 0xDA || end > len(raw) || end < at+4 {
			break
		}

		if exif, ok := bytes.CutPrefix(raw[at+4:end], []byte("Exif\x00\x00")); ok && raw[at+1] == 0xE1 {
			return tiffOrientation(exif)
		}

		at = end
	}

	return 1
}

// tiffOrientation reads the orientation tag from the first directory of EXIF data.
func tiffOrientation(exif []byte) int {
	if len(exif) < 8 {
		return 1
	}

	var order binary.ByteOrder = binary.BigEndian
	if string(exif[:2]) == "II" {
		order = binary.LittleEndian
	}

	at := int(order.Uint32(exif[4:]))
	if at+2 > len(exif) {
		return 1
	}

	for entry := at + 2; entry+12 <= len(exif) && entry < at+2+12*int(order.Uint16(exif[at:])); entry += 12 {
		if order.Uint16(exif[entry:]) == 0x0112 {
			return int(order.Uint16(exif[entry+8:]))
		}
	}

	return 1
}
