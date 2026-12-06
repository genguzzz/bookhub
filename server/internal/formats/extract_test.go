package formats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookhub/internal/testutil"
)

func TestEPUBMetadataAndCover(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.epub")
	if err := testutil.EPUB(p, "三体", "刘慈欣", "zh-CN", "地球往事", 1); err != nil {
		t.Fatal(err)
	}
	f, err := Detect(p)
	if err != nil || f.ID != "epub" {
		t.Fatalf("detect: %v %v", f, err)
	}
	e, err := f.Extract(p)
	if err != nil {
		t.Fatal(err)
	}
	if e.Title != "三体" || len(e.Authors) != 1 || e.Authors[0] != "刘慈欣" || e.Language != "zh" || e.Series != "地球往事" ||
		e.SeriesIndex == nil || *e.SeriesIndex != 1 || e.ISBN != "9787536692930" || e.Description != "Line one" || len(e.Tags) != 1 {
		t.Fatalf("unexpected metadata: %+v", e)
	}
	data, ext, err := f.Cover(p)
	if err != nil || ext != ".png" || len(data) == 0 {
		t.Fatalf("cover: %v %s", err, ext)
	}
}

func TestComicInfoAndPageOrder(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.cbz")
	if err := testutil.CBZ(p, "示例", 3, 11); err != nil {
		t.Fatal(err)
	}
	f, _ := Detect(p)
	e, err := f.Extract(p)
	if err != nil {
		t.Fatal(err)
	}
	if e.Series != "示例" || *e.SeriesIndex != 3 || e.PageCount != 11 || !e.RTL || len(e.Authors) != 2 {
		t.Fatalf("comicinfo: %+v", e)
	}
	ps, err := OpenPages(p, "cbz")
	if err != nil {
		t.Fatal(err)
	}
	defer ps.Close()
	names := ps.Names()
	if names[0] != "p1.png" || names[1] != "p2.png" || names[10] != "p11.png" {
		t.Fatalf("natural order: %v", names)
	}
}

func TestPDFInfo(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.pdf")
	body := "%PDF-1.4\n1 0 obj << /Type /Pages /Kids [] /Count 7 >> endobj\n2 0 obj << /Title (Alice \\(PDF\\) (sample)) /Author <FEFF5218614876>  >> endobj\n%%EOF"
	os.WriteFile(p, []byte(body), 0o644)
	f, _ := Detect(p)
	e, err := f.Extract(p)
	if err != nil {
		t.Fatal(err)
	}
	if e.Title != "Alice (PDF) (sample)" || len(e.Authors) != 1 || e.Authors[0] != "刘慈" || e.PageCount != 7 {
		t.Fatalf("pdf: %+v %q", e, e.Authors)
	}
}

func TestFB2(t *testing.T) {
	p := filepath.Join(t.TempDir(), "b.fb2")
	os.WriteFile(p, []byte(`<?xml version="1.0" encoding="utf-8"?><FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">
<description><title-info><genre>sf</genre><author><first-name>Ivan</first-name><last-name>Petrov</last-name></author><book-title>Звезда</book-title>
<annotation><p>About</p></annotation><lang>ru</lang><sequence name="Cycle" number="2"/><coverpage><image l:href="#c.png"/></coverpage></title-info>
<publish-info><publisher>P</publisher><year>2001</year><isbn>5-17-012345-6</isbn></publish-info></description><body><p>x</p></body>
<binary id="c.png" content-type="image/png">iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==</binary></FictionBook>`), 0o644)
	f, err := Detect(p)
	if err != nil || f.ID != "fb2" {
		t.Fatalf("detect %v %v", f, err)
	}
	e, _ := f.Extract(p)
	if e.Title != "Звезда" || e.Authors[0] != "Ivan Petrov" || e.Series != "Cycle" || *e.SeriesIndex != 2 || e.Language != "ru" || e.ISBN != "5170123456" {
		t.Fatalf("fb2: %+v", e)
	}
	if _, ext, err := f.Cover(p); err != nil || ext != ".png" {
		t.Fatalf("fb2 cover: %v", err)
	}
}

func TestTxtToEPUB(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "书名 作者：某人.txt")
	os.WriteFile(src, []byte("序言文字\n第一章 开始\n内容一。\n第二章内容。\n第二章 继续\n内容二。\n"), 0o644)
	f, _ := Detect(src)
	e, _ := f.Extract(src)
	if e.Title != "书名" || len(e.Authors) != 1 || e.Authors[0] != "某人" {
		t.Fatalf("txt name: %+v", e)
	}
	out := filepath.Join(dir, "o.epub")
	if err := TxtToEPUB(src, out, e.Title, "某人"); err != nil {
		t.Fatal(err)
	}
	if ff, err := Detect(out); err != nil || ff.ID != "epub" {
		t.Fatalf("converted file not an epub: %v", err)
	}
	ee, _ := ByID("epub").Extract(out)
	if ee.Title != "书名" {
		t.Fatalf("converted title %q", ee.Title)
	}
	ps, _ := openEPUBFile(out)
	if !strings.Contains(strings.Join(ps, "|"), "第二章 继续") || strings.Contains(strings.Join(ps, "|"), "第二章内容") {
		t.Fatalf("chapters: %v", ps)
	}
}

func TestDecodeGBK(t *testing.T) {
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4} // "zhongwen" (Chinese) in GBK
	if DecodeText(gbk) != "中文" {
		t.Fatalf("gbk decode: %q", DecodeText(gbk))
	}
}
