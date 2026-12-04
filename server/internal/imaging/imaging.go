// Package imaging decodes, resizes and re-encodes images in pure Go (covers, thumbnails, comic pages).
package imaging

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"

	_ "image/gif"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Decode decodes JPEG, PNG, GIF or WebP.
func Decode(b []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	return img, nil
}

// Size reads only the header of an image.
func Size(r io.Reader) (int, int, error) {
	c, _, err := image.DecodeConfig(r)
	if err != nil {
		return 0, 0, err
	}
	return c.Width, c.Height, nil
}

// ResizeWidth scales img to width w keeping the aspect ratio (never upscales).
func ResizeWidth(img image.Image, w int) image.Image {
	b := img.Bounds()
	if w <= 0 || b.Dx() <= w {
		return img
	}
	h := max(1, b.Dy()*w/b.Dx())
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// JPEG encodes img as JPEG (quality 85), flattening transparency onto white.
func JPEG(img image.Image) ([]byte, error) {
	if o, ok := img.(interface{ Opaque() bool }); ok && !o.Opaque() {
		bg := image.NewRGBA(img.Bounds())
		draw.Draw(bg, bg.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(bg, bg.Bounds(), img, img.Bounds().Min, draw.Over)
		img = bg
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// AverageColor returns the mean colour as "#RRGGBB" (sampled on a small grid).
func AverageColor(img image.Image) string {
	b := img.Bounds()
	var r, g, bl, n uint64
	stepX, stepY := max(1, b.Dx()/32), max(1, b.Dy()/32)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			r += uint64(cr >> 8)
			g += uint64(cg >> 8)
			bl += uint64(cb >> 8)
			n++
		}
	}
	if n == 0 {
		return "#808080"
	}
	return fmt.Sprintf("#%02X%02X%02X", r/n, g/n, bl/n)
}
