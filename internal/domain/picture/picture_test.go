package picture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"

	"foxterm/protocol/api"
)

// photo is red on the left and blue on the right, with a note about how the camera was held and where.
func photo(t *testing.T, how uint16, order binary.AppendByteOrder) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 40 {
				c = color.RGBA{0, 0, 255, 255}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	tiff := []byte("II*\x00")
	if order.String() == "BigEndian" {
		tiff = []byte("MM\x00*")
	}
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 1)
	tiff = order.AppendUint16(tiff, 0x0112)
	tiff = order.AppendUint16(tiff, 3)
	tiff = order.AppendUint32(tiff, 1)
	tiff = order.AppendUint16(tiff, how)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	part := append([]byte("Exif\x00\x00"), append(tiff, "SECRET-PLACE"...)...)
	head := binary.BigEndian.AppendUint16([]byte{0xff, 0xd8, 0xff, 0xe1}, uint16(len(part)+2))
	return append(append(head, part...), b.Bytes()[2:]...)
}

func TestPhotos(t *testing.T) {
	for how, red := range map[uint16]image.Point{1: {5, 20}, 2: {75, 20}, 3: {75, 20}, 4: {5, 20}, 5: {20, 5}, 6: {20, 5}, 7: {20, 75}, 8: {20, 75}, 99: {5, 20}} {
		for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
			in := photo(t, how, order)
			if !bytes.Contains(in, []byte("SECRET-PLACE")) {
				t.Fatal("the test has no place")
			}
			out, err := Prepare(in)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(out, []byte("SECRET")) || bytes.Contains(out, []byte("Exif")) {
				t.Error("it still says where it was")
			}
			img, _, err := image.Decode(bytes.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			if r, _, b, _ := img.At(red.X, red.Y).RGBA(); r < 0xc000 || b > 0x4000 {
				t.Errorf("%d: %d %d at %v of %v", how, r, b, red, img.Bounds())
			}
		}
	}
	// Half of any file is no photo, and nothing stops the app.
	in := photo(t, 6, binary.BigEndian)
	for n := range in {
		orientation(in[:n])
	}
}

func noise(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.NewChaCha8([32]byte{})
	_, _ = r.Read(img.Pix)
	return img
}

func TestSmaller(t *testing.T) {
	for what, img := range map[string]image.Image{"much in it": noise(1500, 1200), "long": image.NewGray(image.Rect(0, 0, 9000, 10)), "thin": image.NewGray(image.Rect(0, 0, 3, 8200)), "small": noise(10, 10)} {
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		out, err := Prepare(b.Bytes())
		if err != nil {
			t.Error(what, err)
			continue
		}
		kind, w, h, ok := api.CheckImage(out)
		if !ok || what == "small" && (kind != "image/png" || w != 10 || h != 10) {
			t.Error(what, len(out), kind, w, h)
		}
		if again, k, err := Again(out); err != nil || k != kind || len(again) == 0 {
			t.Error(what, k, err)
		}
	}
	// What is transparent does not become black.
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	out, err := asJPEG(img, 90)
	if err != nil {
		t.Fatal(err)
	}
	back, _, _ := image.Decode(bytes.NewReader(out))
	if r, _, _, _ := back.At(4, 4).RGBA(); r < 0xf000 {
		t.Error("it is", r)
	}
	// The average of black and white is gray.
	two := image.NewGray(image.Rect(0, 0, 4, 2))
	for i := range two.Pix {
		two.Pix[i] = uint8(i % 2 * 255)
	}
	if r, _, _, _ := shrink(two, 0.5).At(0, 0).RGBA(); r < 0x7000 || r > 0x9000 {
		t.Error("it is", r)
	}
}

func TestNoImages(t *testing.T) {
	// A file of a few bytes that says to be 30,000 pixels wide and high.
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	bomb := b.Bytes()
	binary.BigEndian.PutUint32(bomb[16:], 30_000)
	binary.BigEndian.PutUint32(bomb[20:], 30_000)
	binary.BigEndian.PutUint32(bomb[29:], crc32.ChecksumIEEE(bomb[12:29]))
	for what, c := range map[string]struct {
		in   []byte
		want error
	}{"SVG": {[]byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), ErrKind}, "GIF": {[]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), ErrKind}, "nothing": {nil, ErrKind}, "bomb": {bomb, ErrSize}, "large file": {make([]byte, MaxSource+1), ErrSize}, "half": {photo(t, 1, binary.BigEndian)[:400], ErrKind}} {
		if _, err := Prepare(c.in); !errors.Is(err, c.want) {
			t.Error(what, err)
		}
		if _, _, err := Again(c.in); err == nil {
			t.Error(what, "is shown")
		}
	}
}
