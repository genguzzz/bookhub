package formats

import (
	"archive/zip"
	"bytes"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// TXT books carry no metadata; the title comes from the file name ("<title> author: <author>" with the Chinese author label, or "<author> - <title>", is split).
var txtAuthorRE = regexp.MustCompile(`^(.+?)\s*[（(]?\s*作者[：:]\s*(.+?)\s*[）)]?$`)

func txtMetadata(p string) (*Extracted, error) {
	stem := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	e := &Extracted{Identifiers: map[string]string{}, Title: stem}
	if m := txtAuthorRE.FindStringSubmatch(stem); m != nil {
		e.Title, e.Authors = strings.TrimSpace(m[1]), []string{strings.TrimSpace(m[2])}
	}
	e.Title = strings.Trim(e.Title, "《》 ")
	head := make([]byte, 64<<10)
	f, err := os.Open(p)
	if err == nil {
		n, _ := f.Read(head)
		f.Close()
		if text := DecodeText(head[:n]); hasHan(text) {
			e.Language = "zh"
		}
	}
	return e, nil
}

func hasHan(s string) bool {
	n := 0
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			n++
			if n > 20 {
				return true
			}
		}
	}
	return false
}

// DecodeText returns UTF-8 text from UTF-8 (with or without BOM), UTF-16 BOM or GB18030 bytes.
func DecodeText(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return string(b[3:])
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}), bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		le := b[0] == 0xFF
		var r []rune
		for i := 2; i+1 < len(b); i += 2 {
			if le {
				r = append(r, rune(uint16(b[i])|uint16(b[i+1])<<8))
			} else {
				r = append(r, rune(uint16(b[i])<<8|uint16(b[i+1])))
			}
		}
		return string(r)
	}
	// a truncated multi-byte sequence at the end is fine for UTF-8 detection
	probe := b
	for i := 0; i < 3 && len(probe) > 0 && !utf8.Valid(probe); i++ {
		probe = probe[:len(probe)-1]
	}
	if utf8.Valid(probe) {
		return string(b)
	}
	out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b)
	if err != nil {
		return strings.ToValidUTF8(string(b), "�")
	}
	return string(out)
}

var chapterRE = regexp.MustCompile(`^\s*(第[0-9０-９零一二三四五六七八九十百千万两〇]+[章回节卷集部篇]|[Cc]hapter\s+\d+|序章|序言|楔子|引子|尾声|后记|番外)`)

// isHeading: a short line starting like "Chapter 1" (in Chinese or English) that is not a sentence (does not end in a full stop).
func isHeading(t string) bool {
	if utf8.RuneCountInString(t) > 40 || !chapterRE.MatchString(t) {
		return false
	}
	return !strings.ContainsAny(string([]rune(t)[utf8.RuneCountInString(t)-1:]), "。！？…”，；.!?,;")
}

// TxtToEPUB converts a plain-text book to an EPUB at dst, splitting chapters on headings such as
// "Chapter 1" in Chinese or English (or into parts of ~300 lines when there are none).
func TxtToEPUB(src, dst, title, author string) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	text := strings.ReplaceAll(DecodeText(raw), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	type chapter struct {
		title string
		lines []string
	}
	var chs []chapter
	cur := chapter{title: "开始"}
	for _, l := range lines {
		t := strings.TrimSpace(strings.TrimLeft(l, "　"))
		if t == "" {
			continue
		}
		if isHeading(t) {
			if len(cur.lines) > 0 || cur.title != "开始" {
				chs = append(chs, cur)
			}
			cur = chapter{title: t}
			continue
		}
		cur.lines = append(cur.lines, t)
	}
	chs = append(chs, cur)
	if len(chs) == 1 && len(chs[0].lines) > 600 {
		all := chs[0].lines
		chs = nil
		for i := 0; i < len(all); i += 300 {
			end := min(i+300, len(all))
			chs = append(chs, chapter{title: fmt.Sprintf("第 %d 部分", i/300+1), lines: all[i:end]})
		}
	}
	lang := "en"
	if hasHan(text[:min(len(text), 64<<10)]) {
		lang = "zh"
	}
	tmp := dst + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	z := zip.NewWriter(f)
	w, _ := z.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	w.Write([]byte("application/epub+zip"))
	write := func(name, body string) {
		w, _ := z.Create(name)
		w.Write([]byte(body))
	}
	write("META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)
	esc := html.EscapeString
	var manifest, spine, nav strings.Builder
	for i, c := range chs {
		var body strings.Builder
		for _, l := range c.lines {
			body.WriteString("<p>" + esc(l) + "</p>\n")
		}
		name := fmt.Sprintf("c%04d.xhtml", i+1)
		write("OEBPS/"+name, `<?xml version="1.0" encoding="utf-8"?><!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml" xml:lang="`+lang+`"><head><title>`+esc(c.title)+`</title></head><body><h2>`+esc(c.title)+"</h2>\n"+body.String()+"</body></html>")
		fmt.Fprintf(&manifest, `<item id="c%d" href="%s" media-type="application/xhtml+xml"/>`, i+1, name)
		fmt.Fprintf(&spine, `<itemref idref="c%d"/>`, i+1)
		fmt.Fprintf(&nav, `<li><a href="%s">%s</a></li>`, name, esc(c.title))
	}
	write("OEBPS/nav.xhtml", `<?xml version="1.0" encoding="utf-8"?><!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>目录</title></head><body><nav epub:type="toc"><ol>`+nav.String()+`</ol></nav></body></html>`)
	creator := ""
	if author != "" {
		creator = "<dc:creator>" + esc(author) + "</dc:creator>"
	}
	write("OEBPS/content.opf", `<?xml version="1.0" encoding="utf-8"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="uid">bookhub-txt</dc:identifier><dc:title>`+esc(title)+`</dc:title>`+creator+`<dc:language>`+lang+`</dc:language><meta property="dcterms:modified">2000-01-01T00:00:00Z</meta></metadata><manifest><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>`+manifest.String()+`</manifest><spine>`+spine.String()+`</spine></package>`)
	if err := z.Close(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
