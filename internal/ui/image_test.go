package ui

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
)

// pngFile returns an empty png that claims to be w x h pixels.
func pngFile(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}

	// the size is in the header chunk, after the signature and the chunk length and type
	data := b.Bytes()
	binary.BigEndian.PutUint32(data[16:], uint32(w))
	binary.BigEndian.PutUint32(data[20:], uint32(h))
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func TestDecodeImageTooLargeFails(t *testing.T) {
	_, err := DecodeImage(pngFile(t, 100_000, 100_000))
	if want := "image is too large: 100000x100000 pixels"; err == nil || err.Error() != want {
		t.Errorf("DecodeImage() = %v, want %q", err, want)
	}
}

func TestDecodeImageShrinks(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2560, 1280))); err != nil {
		t.Fatal(err)
	}

	img, err := DecodeImage(b.Bytes())
	if err != nil {
		t.Fatalf("DecodeImage() = %v", err)
	}

	if got, want := img.Bounds().Size(), image.Pt(1280, 640); got != want {
		t.Errorf("DecodeImage() size = %v, want %v", got, want)
	}
}
