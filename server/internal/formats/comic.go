package formats

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nwaples/rardecode/v2"
)

// ComicInfo is the ComicRack metadata file (ComicInfo.xml) inside CBZ/CBR files and image folders.
type ComicInfo struct {
	Title       string `xml:"Title"`
	Series      string `xml:"Series"`
	Number      string `xml:"Number"`
	Volume      string `xml:"Volume"`
	Count       string `xml:"Count"`
	Summary     string `xml:"Summary"`
	Year        string `xml:"Year"`
	Month       string `xml:"Month"`
	Day         string `xml:"Day"`
	Writer      string `xml:"Writer"`
	Penciller   string `xml:"Penciller"`
	Translator  string `xml:"Translator"`
	Editor      string `xml:"Editor"`
	Publisher   string `xml:"Publisher"`
	Genre       string `xml:"Genre"`
	Tags        string `xml:"Tags"`
	Web         string `xml:"Web"`
	PageCount   string `xml:"PageCount"`
	LanguageISO string `xml:"LanguageISO"`
	Manga       string `xml:"Manga"`
	GTIN        string `xml:"GTIN"`
}

func parseComicInfo(b []byte) (*ComicInfo, error) {
	var ci ComicInfo
	if err := newXMLDecoder(bytes.NewReader(b)).Decode(&ci); err != nil {
		return nil, err
	}
	return &ci, nil
}

func splitPeople(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '、' || r == '，' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (ci *ComicInfo) extracted() *Extracted {
	e := &Extracted{Identifiers: map[string]string{}}
	e.Title = strings.TrimSpace(ci.Title)
	e.Series = strings.TrimSpace(ci.Series)
	// Number = a chapter of the Volume, if any; only a Volume = the volume (tankobon) itself
	e.SeriesIndex = parseFloatPtr(ci.Number)
	if e.SeriesIndex != nil {
		e.Unit = "chapter"
		e.Volume = parseFloatPtr(ci.Volume)
	} else if e.SeriesIndex = parseFloatPtr(ci.Volume); e.SeriesIndex != nil {
		e.Unit = "volume"
	}
	e.Description = HTMLToText(ci.Summary)
	e.Authors = splitPeople(ci.Writer)
	for _, n := range splitPeople(ci.Penciller) {
		e.People = append(e.People, personRef(n, "illustrator"))
	}
	for _, n := range splitPeople(ci.Translator) {
		e.People = append(e.People, personRef(n, "translator"))
	}
	for _, n := range splitPeople(ci.Editor) {
		e.People = append(e.People, personRef(n, "editor"))
	}
	e.Publisher = strings.TrimSpace(ci.Publisher)
	if y := strings.TrimSpace(ci.Year); y != "" {
		e.Published = y
		if m, err := strconv.Atoi(strings.TrimSpace(ci.Month)); err == nil && m > 0 {
			e.Published += fmt.Sprintf("-%02d", m)
			if d, err := strconv.Atoi(strings.TrimSpace(ci.Day)); err == nil && d > 0 {
				e.Published += fmt.Sprintf("-%02d", d)
			}
		}
	}
	e.Language = NormalizeLanguage(ci.LanguageISO)
	e.Tags = append(splitPeople(ci.Genre), splitPeople(ci.Tags)...)
	e.PageCount, _ = strconv.Atoi(strings.TrimSpace(ci.PageCount))
	e.RTL = strings.EqualFold(strings.TrimSpace(ci.Manga), "YesAndRightToLeft")
	e.ISBN = CleanISBN(ci.GTIN)
	if w := strings.TrimSpace(ci.Web); w != "" {
		e.Identifiers["web"] = w
	}
	return e
}

// PageSource gives indexed access to the page images of a comic file (CBZ, CBR, image folder).
type PageSource interface {
	Names() []string // page image names in reading order
	Open(i int) (io.ReadCloser, error)
	Close() error
	comicInfo() []byte // ComicInfo.xml content or nil
}

// OpenPages opens the pages of a comic file or folder.
func OpenPages(p, formatID string) (PageSource, error) {
	switch formatID {
	case "cbz":
		return openZipPages(p)
	case "cbr":
		return openRarPages(p)
	case "folder":
		return openFolderPages(p)
	}
	return nil, fmt.Errorf("format %s has no page images", formatID)
}

type zipPages struct {
	zr    *zip.ReadCloser
	files []*zip.File
	info  *zip.File
}

func openZipPages(p string) (*zipPages, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, err
	}
	z := &zipPages{zr: zr}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		if IsImageName(f.Name) {
			z.files = append(z.files, f)
		} else if strings.EqualFold(filepath.Base(f.Name), "ComicInfo.xml") {
			z.info = f
		}
	}
	sortFilesNatural(z.files)
	return z, nil
}

func sortFilesNatural(files []*zip.File) {
	names := make([]string, len(files))
	idx := map[string]*zip.File{}
	for i, f := range files {
		names[i] = f.Name
		idx[f.Name] = f
	}
	sortNatural(names)
	for i, n := range names {
		files[i] = idx[n]
	}
}

func (z *zipPages) Names() []string {
	out := make([]string, len(z.files))
	for i, f := range z.files {
		out[i] = f.Name
	}
	return out
}
func (z *zipPages) Open(i int) (io.ReadCloser, error) {
	if i < 0 || i >= len(z.files) {
		return nil, os.ErrNotExist
	}
	return z.files[i].Open()
}
func (z *zipPages) Close() error { return z.zr.Close() }
func (z *zipPages) comicInfo() []byte {
	if z.info == nil {
		return nil
	}
	b, _ := readZipEntry(z.info, 1<<20)
	return b
}

// rarPages: RAR is a stream format, so opening page i reads the archive up to that entry.
type rarPages struct {
	path  string
	names []string
	info  []byte
}

func openRarPages(p string) (*rarPages, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rr, err := rardecode.NewReader(f)
	if err != nil {
		return nil, err
	}
	r := &rarPages{path: p}
	for {
		h, err := rr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("rar: %w", err)
		}
		if h.IsDir {
			continue
		}
		if IsImageName(h.Name) {
			r.names = append(r.names, h.Name)
		} else if strings.EqualFold(filepath.Base(h.Name), "ComicInfo.xml") {
			r.info, _ = io.ReadAll(io.LimitReader(rr, 1<<20))
		}
	}
	sortNatural(r.names)
	return r, nil
}

func (r *rarPages) Names() []string { return r.names }
func (r *rarPages) Open(i int) (io.ReadCloser, error) {
	if i < 0 || i >= len(r.names) {
		return nil, os.ErrNotExist
	}
	f, err := os.Open(r.path)
	if err != nil {
		return nil, err
	}
	rr, err := rardecode.NewReader(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	for {
		h, err := rr.Next()
		if err != nil {
			f.Close()
			return nil, err
		}
		if h.Name == r.names[i] {
			b, err := io.ReadAll(io.LimitReader(rr, 128<<20))
			f.Close()
			if err != nil {
				return nil, err
			}
			return io.NopCloser(bytes.NewReader(b)), nil
		}
	}
}
func (r *rarPages) Close() error      { return nil }
func (r *rarPages) comicInfo() []byte { return r.info }

type folderPages struct {
	dir   string
	names []string
}

// FolderImages lists the page images directly inside dir (natural order).
func FolderImages(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range ents {
		if !e.IsDir() && IsImageName(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sortNatural(names)
	return names, nil
}

func openFolderPages(dir string) (*folderPages, error) {
	names, err := FolderImages(dir)
	if err != nil {
		return nil, err
	}
	return &folderPages{dir: dir, names: names}, nil
}

func (f *folderPages) Names() []string { return f.names }
func (f *folderPages) Open(i int) (io.ReadCloser, error) {
	if i < 0 || i >= len(f.names) {
		return nil, os.ErrNotExist
	}
	return os.Open(filepath.Join(f.dir, f.names[i]))
}
func (f *folderPages) Close() error { return nil }
func (f *folderPages) comicInfo() []byte {
	b, _ := os.ReadFile(filepath.Join(f.dir, "ComicInfo.xml"))
	return b
}

func comicMetadata(formatID string) func(string) (*Extracted, error) {
	return func(p string) (*Extracted, error) {
		ps, err := OpenPages(p, formatID)
		if err != nil {
			return nil, err
		}
		defer ps.Close()
		e := &Extracted{Identifiers: map[string]string{}}
		if b := ps.comicInfo(); b != nil {
			if ci, err := parseComicInfo(b); err == nil {
				e = ci.extracted()
			}
		}
		e.PageCount = len(ps.Names())
		return e, nil
	}
}

func comicCover(formatID string) func(string) ([]byte, string, error) {
	return func(p string) ([]byte, string, error) {
		ps, err := OpenPages(p, formatID)
		if err != nil {
			return nil, "", err
		}
		defer ps.Close()
		names := ps.Names()
		if len(names) == 0 {
			return nil, "", ErrNoCover
		}
		idx := 0
		for i, n := range names {
			if strings.HasPrefix(strings.ToLower(filepath.Base(n)), "cover") {
				idx = i
				break
			}
		}
		rc, err := ps.Open(idx)
		if err != nil {
			return nil, "", err
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, 64<<20))
		if err != nil {
			return nil, "", err
		}
		ext := imageExt(b)
		if ext == "" {
			ext = strings.ToLower(filepath.Ext(names[idx]))
		}
		return b, ext, nil
	}
}

// ComicInfoXML renders a ComicInfo.xml for packed chapter downloads.
func ComicInfoXML(ci ComicInfo) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<ComicInfo xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema">` + "\n")
	field := func(name, v string) {
		if v = strings.TrimSpace(v); v != "" {
			b.WriteString("  <" + name + ">")
			xmlEscape(&b, v)
			b.WriteString("</" + name + ">\n")
		}
	}
	field("Title", ci.Title)
	field("Series", ci.Series)
	field("Number", ci.Number)
	field("Volume", ci.Volume)
	field("Summary", ci.Summary)
	field("Year", ci.Year)
	field("Writer", ci.Writer)
	field("Penciller", ci.Penciller)
	field("Publisher", ci.Publisher)
	field("Genre", ci.Genre)
	field("Tags", ci.Tags)
	field("Web", ci.Web)
	field("PageCount", ci.PageCount)
	field("LanguageISO", ci.LanguageISO)
	field("Manga", ci.Manga)
	b.WriteString("</ComicInfo>\n")
	return b.Bytes()
}

func xmlEscape(b *bytes.Buffer, s string) {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	b.WriteString(r.Replace(s))
}

// ExtractRarImages unpacks the page images of a CBR into dir as 0001.ext, 0002.ext … (reading
// order) in one sequential pass; RAR has no random access, so readers use the unpacked copy.
func ExtractRarImages(p, dir string) error {
	ps, err := openRarPages(p)
	if err != nil {
		return err
	}
	order := map[string]int{}
	for i, n := range ps.names {
		order[n] = i
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	rr, err := rardecode.NewReader(f)
	if err != nil {
		return err
	}
	tmp := dir + ".tmp"
	os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	for {
		h, err := rr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			os.RemoveAll(tmp)
			return err
		}
		i, ok := order[h.Name]
		if !ok {
			continue
		}
		out, err := os.Create(filepath.Join(tmp, fmt.Sprintf("%04d%s", i+1, strings.ToLower(filepath.Ext(h.Name)))))
		if err != nil {
			os.RemoveAll(tmp)
			return err
		}
		_, err = io.Copy(out, io.LimitReader(rr, 128<<20))
		out.Close()
		if err != nil {
			os.RemoveAll(tmp)
			return err
		}
	}
	os.RemoveAll(dir)
	return os.Rename(tmp, dir)
}
