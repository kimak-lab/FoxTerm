// Package picture makes images small enough for an issue, and without anything but what they show.
package picture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"

	"foxterm/protocol/api"
)

const (
	// MaxSource is how many bytes an image can have before it is made smaller.
	MaxSource = 20 << 20
	// maxPixels keeps a small file from taking all memory. A phone has up to 50 million.
	maxPixels = 64_000_000
)

var (
	ErrKind = errors.New("Only PNG and JPEG images work.")
	ErrSize = errors.New("Image is too large. The limit is 20 MB.")
)

// Prepare returns an image that a server takes. Everything else in the file is gone, such as where a photo was taken. A photo
// is turned the way that its camera has said.
func Prepare(data []byte) ([]byte, error) {
	if len(data) > MaxSource {
		return nil, ErrSize
	}
	img, format, err := read(data)
	if err != nil {
		return nil, err
	}
	if format == "jpeg" {
		img = turn(img, orientation(data))
	}
	b := img.Bounds()
	scale := min(1, float64(api.MaxImageSide)/float64(max(b.Dx(), b.Dy())), math.Sqrt(api.MaxImagePixels/float64(b.Dx()*b.Dy())))
	for range 20 {
		small := shrink(img, scale)
		if format == "png" {
			out, err := asPNG(small)
			if err != nil || len(out) <= api.MaxImage {
				return out, err
			}
		}
		// A photo that somebody has saved as PNG.
		for _, quality := range []int{90, 80} {
			out, err := asJPEG(small, quality)
			if err != nil || len(out) <= api.MaxImage {
				return out, err
			}
		}
		format, scale = "jpeg", scale*0.8
	}
	return nil, ErrSize
}

// Again makes the same image new. Whatever somebody has put into the file does not get to what shows it.
func Again(data []byte) (out []byte, kind string, err error) {
	kind, _, _, ok := api.CheckImage(data)
	if !ok {
		return nil, "", ErrKind
	}
	img, _, err := read(data)
	if err != nil {
		return nil, "", err
	}
	if kind == "image/png" {
		out, err = asPNG(img)
	} else {
		out, err = asJPEG(img, 92)
	}
	return out, kind, err
}

func read(data []byte) (image.Image, string, error) {
	c, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" && format != "jpeg" {
		return nil, "", ErrKind
	}
	if c.Width < 1 || c.Height < 1 || c.Width > maxPixels/c.Height {
		return nil, "", ErrSize
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", ErrKind
	}
	return img, format, nil
}

func asPNG(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	err := png.Encode(&b, img)
	return b.Bytes(), err
}

func asJPEG(img image.Image, quality int) ([]byte, error) {
	if o, ok := img.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		// JPEG has no transparency, and would make it black.
		b := img.Bounds()
		white := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(white, white.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(white, white.Bounds(), img, b.Min, draw.Over)
		img = white
	}
	var b bytes.Buffer
	err := jpeg.Encode(&b, img, &jpeg.Options{Quality: quality})
	return b.Bytes(), err
}

// shrink makes each pixel the average of those that it takes the place of.
func shrink(img image.Image, scale float64) image.Image {
	b := img.Bounds()
	w, h := max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))
	if scale >= 1 {
		return img
	}
	// One row of the result at a time, so that there is never a second large image.
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	rows := image.NewRGBA(image.Rect(0, 0, b.Dx(), (b.Dy()+h-1)/h+1))
	for y := range h {
		from, to := y*b.Dy()/h, max((y+1)*b.Dy()/h, y*b.Dy()/h+1)
		draw.Draw(rows, image.Rect(0, 0, b.Dx(), to-from), img, image.Pt(b.Min.X, b.Min.Y+from), draw.Src)
		for x := range w {
			left, right := x*b.Dx()/w, max((x+1)*b.Dx()/w, x*b.Dx()/w+1)
			var sum [4]int
			for r := range to - from {
				line := rows.Pix[r*rows.Stride:]
				for c := left; c < right; c++ {
					for n := range sum {
						sum[n] += int(line[c*4+n])
					}
				}
			}
			count := (to - from) * (right - left)
			for n := range sum {
				out.Pix[y*out.Stride+x*4+n] = uint8((sum[n] + count/2) / count)
			}
		}
	}
	return out
}

// turn makes an image upright. The numbers are those of Exif.
func turn(img image.Image, how int) image.Image {
	if how < 2 || how > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	in := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(in, in.Bounds(), img, b.Min, draw.Src)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if how >= 5 {
		out = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			var tx, ty int
			switch how {
			case 2:
				tx, ty = w-1-x, y
			case 3:
				tx, ty = w-1-x, h-1-y
			case 4:
				tx, ty = x, h-1-y
			case 5:
				tx, ty = y, x
			case 6:
				tx, ty = h-1-y, x
			case 7:
				tx, ty = h-1-y, w-1-x
			case 8:
				tx, ty = y, w-1-x
			}
			copy(out.Pix[ty*out.Stride+tx*4:][:4], in.Pix[y*in.Stride+x*4:][:4])
		}
	}
	return out
}

// orientation finds how a camera was held, or returns 1. It reads only the headers, and nothing in them is trusted.
func orientation(data []byte) int {
	for at := 2; at+4 <= len(data) && data[at] == 0xff; {
		kind, size := data[at+1], int(binary.BigEndian.Uint16(data[at+2:]))
		if kind == 0xda || size < 2 || at+2+size > len(data) {
			break // the image itself
		}
		part := data[at+4 : at+2+size]
		at += 2 + size
		if kind != 0xe1 || len(part) < 14 || string(part[:6]) != "Exif\x00\x00" {
			continue
		}
		tiff := part[6:]
		var order binary.ByteOrder = binary.LittleEndian
		if string(tiff[:2]) == "MM" {
			order = binary.BigEndian
		}
		list := int64(order.Uint32(tiff[4:]))
		if list+2 > int64(len(tiff)) {
			break
		}
		for n := range int64(order.Uint16(tiff[list:])) {
			e := list + 2 + 12*n
			if e+12 > int64(len(tiff)) {
				break
			}
			if order.Uint16(tiff[e:]) == 0x0112 {
				return int(order.Uint16(tiff[e+8:]))
			}
		}
		break
	}
	return 1
}
