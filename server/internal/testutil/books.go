// Package testutil writes small book files for tests (no fixtures on disk).
package testutil

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

// PNG returns a w×h solid PNG.
func PNG(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

// EPUB writes an EPUB 3 with a cover image. series may be "".
func EPUB(path, title, author, lang, series string, index float64) error {
	os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	w, _ := z.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	w.Write([]byte("application/epub+zip"))
	add := func(name string, data []byte) {
		w, _ := z.Create(name)
		w.Write(data)
	}
	add("META-INF/container.xml", []byte(`<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`))
	add("OPS/cover.png", PNG(40, 60, color.RGBA{200, 100, 50, 255}))
	add("OPS/c1.xhtml", []byte(`<html xmlns="http://www.w3.org/1999/xhtml"><body><p>text</p></body></html>`))
	meta := ""
	if series != "" {
		meta = fmt.Sprintf(`<meta property="belongs-to-collection" id="s">%s</meta><meta refines="#s" property="group-position">%g</meta>`, series, index)
	}
	add("OPS/content.opf", []byte(fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:identifier id="uid">urn:uuid:%s</dc:identifier><dc:identifier>urn:isbn:978-7-5366-9293-0</dc:identifier>
<dc:title>%s</dc:title><dc:creator id="a">%s</dc:creator><meta refines="#a" property="role" scheme="marc:relators">aut</meta>
<dc:language>%s</dc:language><dc:description>&lt;p&gt;Line one&lt;/p&gt;</dc:description><dc:subject>科幻</dc:subject>%s
</metadata><manifest><item id="cover" href="cover.png" media-type="image/png" properties="cover-image"/><item id="c1" href="c1.xhtml" media-type="application/xhtml+xml"/></manifest>
<spine><itemref idref="c1"/></spine></package>`, title, title, author, lang, meta)))
	return z.Close()
}

// CBZ writes a comic archive with n pages and a ComicInfo.xml.
func CBZ(path, series string, number int, n int) error {
	os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	w, _ := z.Create("ComicInfo.xml")
	fmt.Fprintf(w, `<?xml version="1.0"?><ComicInfo><Series>%s</Series><Number>%d</Number><Title>第%d卷</Title><Writer>作者甲, 作者乙</Writer><Manga>YesAndRightToLeft</Manga></ComicInfo>`, series, number, number)
	for i := n; i >= 1; i-- { // reverse order on purpose: pages must be sorted naturally
		w, _ := z.Create(fmt.Sprintf("p%d.png", i))
		w.Write(PNG(30+i, 50, color.RGBA{uint8(i * 20), 80, 80, 255}))
	}
	return z.Close()
}
