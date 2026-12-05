// Package formats is the format registry: the only place that lists supported file formats,
// how to recognise them (extension + magic bytes), which reader engine opens them, and which
// extractors read their metadata and cover (docs/DESIGN.md §4).
package formats

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"

	"bookhub/internal/model"
)

type Engine string

const (
	EngineFoliate Engine = "foliate"
	EngineComic   Engine = "comic"
	EnginePDF     Engine = "pdf"
)

// Extracted is what a metadata extractor finds inside a file.
type Extracted struct {
	Title       string
	Subtitle    string
	Authors     []string
	People      []model.PersonRef // translators, illustrators (Name + Role; ID unused)
	Description string
	Language    string
	Publisher   string
	Published   string
	ISBN        string
	Series      string
	SeriesIndex *float64
	Unit        string   // book | volume | chapter ("" = book)
	Volume      *float64 // the volume a chapter belongs to
	Tags        []string
	PageCount   int
	RTL         bool
	Identifiers map[string]string // provider -> value (douban, isbn, …)
}

// Format is one registry entry.
type Format struct {
	ID         string
	Extensions []string // lower case, with dot; first is canonical
	MIME       string
	Kind       model.Kind
	Engine     Engine
	// Match reports whether the head bytes (first 4 KiB) and the file identify this format.
	Match func(head []byte, f *os.File) bool
	// Metadata and Cover may be nil (not supported for the format). Implemented by the core builder.
	Metadata func(path string) (*Extracted, error)
	Cover    func(path string) (data []byte, ext string, err error)
}

// Registry, in detection order (more specific first). The single list of formats.
var Registry = []*Format{
	{ID: "epub", Extensions: []string{".epub", ".kepub"}, MIME: "application/epub+zip", Kind: model.KindEbook, Engine: EngineFoliate, Match: zipWithMimetype("application/epub+zip"), Metadata: epubMetadata, Cover: epubCover},
	{ID: "cbz", Extensions: []string{".cbz", ".zip"}, MIME: "application/vnd.comicbook+zip", Kind: model.KindComic, Engine: EngineComic, Match: zipOfImages, Metadata: comicMetadata("cbz"), Cover: comicCover("cbz")},
	{ID: "cbr", Extensions: []string{".cbr", ".rar"}, MIME: "application/vnd.comicbook-rar", Kind: model.KindComic, Engine: EngineComic, Match: prefix("Rar!\x1a\x07"), Metadata: comicMetadata("cbr"), Cover: comicCover("cbr")},
	{ID: "pdf", Extensions: []string{".pdf"}, MIME: "application/pdf", Kind: model.KindEbook, Engine: EnginePDF, Match: prefix("%PDF"), Metadata: pdfMetadata},
	{ID: "azw3", Extensions: []string{".azw3", ".azw"}, MIME: "application/vnd.amazon.ebook", Kind: model.KindEbook, Engine: EngineFoliate, Match: mobiWithExt(".azw3", ".azw"), Metadata: mobiMetadata, Cover: mobiCover},
	{ID: "mobi", Extensions: []string{".mobi", ".prc"}, MIME: "application/x-mobipocket-ebook", Kind: model.KindEbook, Engine: EngineFoliate, Match: mobi, Metadata: mobiMetadata, Cover: mobiCover},
	{ID: "fb2", Extensions: []string{".fb2"}, MIME: "application/x-fictionbook+xml", Kind: model.KindEbook, Engine: EngineFoliate, Match: contains("<FictionBook"), Metadata: fb2Metadata, Cover: fb2Cover},
	{ID: "fbz", Extensions: []string{".fbz", ".fb2.zip"}, MIME: "application/x-zip-compressed-fb2", Kind: model.KindEbook, Engine: EngineFoliate, Match: zipWithSuffix(".fb2"), Metadata: fb2Metadata, Cover: fb2Cover},
	{ID: "txt", Extensions: []string{".txt"}, MIME: "text/plain; charset=utf-8", Kind: model.KindEbook, Engine: EngineFoliate, Match: textWithExt(".txt"), Metadata: txtMetadata},
	// A folder of page images is a comic book (comic libraries only). It has no Match: the scanner
	// recognises folders with FolderImages, never by file content.
	{ID: "folder", Extensions: nil, MIME: "inode/directory", Kind: model.KindComic, Engine: EngineComic, Metadata: comicMetadata("folder"), Cover: comicCover("folder")},
}

// Unsupported formats are recognised so the user gets a clear message instead of "unknown file".
var Unsupported = map[string]string{
	".cb7":  "CB7（7z 压缩）暂不支持，请转换为 CBZ",
	".7z":   "7z 压缩包暂不支持",
	".djvu": "DjVu 暂不支持",
}

func ByID(id string) *Format {
	for _, f := range Registry {
		if f.ID == id {
			return f
		}
	}
	return nil
}

// ByExtension returns the format a file name claims to be (no content check).
func ByExtension(name string) *Format {
	lower := strings.ToLower(name)
	for _, f := range Registry {
		for _, e := range f.Extensions {
			if strings.HasSuffix(lower, e) {
				return f
			}
		}
	}
	return nil
}

// MinTextSize: smaller .txt files in a download pack are notes ("Downloaded from …"), not books.
const MinTextSize = 16 << 10

// ForLibrary returns the format of a file worth importing into a library of this kind, judged by its name and size
// (no content check; nil = skip). Used to pick the book files of a torrent: an ebook library takes ebook formats, a
// comic library comic formats and PDF.
func ForLibrary(kind model.Kind, name string, size int64) *Format {
	f := ByExtension(name)
	if f == nil || f.ID == "folder" || (f.ID == "txt" && size < MinTextSize) {
		return nil
	}
	if f.Kind == kind || (kind == model.KindComic && f.ID == "pdf") {
		return f
	}
	return nil
}

// Detect identifies a file by its content. It returns a *model.UserError (unsupported_format)
// naming what was found when nothing matches.
func Detect(path string) (*Format, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	head := make([]byte, 4096)
	n, _ := io.ReadFull(fh, head)
	head = head[:n]
	for _, f := range Registry {
		if f.Match != nil && f.Match(head, fh) {
			return f, nil
		}
	}
	if msg, ok := Unsupported[strings.ToLower(filepath.Ext(path))]; ok {
		return nil, model.Errorf(model.CodeUnsupportedFormat, "%s", msg)
	}
	return nil, model.Errorf(model.CodeUnsupportedFormat, "不是支持的电子书或漫画格式（检测到：%s）", sniff(head))
}

// Extract runs the format's metadata extractor (an empty result when it has none).
func (f *Format) Extract(path string) (*Extracted, error) {
	if f.Metadata == nil {
		return &Extracted{Identifiers: map[string]string{}}, nil
	}
	e, err := f.Metadata(path)
	if e != nil && e.Identifiers == nil {
		e.Identifiers = map[string]string{}
	}
	return e, err
}

// IsBookFile reports whether a file name has an extension the scanner looks at.
func IsBookFile(name string) bool {
	if strings.HasPrefix(filepath.Base(name), ".") {
		return false
	}
	if ByExtension(name) != nil {
		return true
	}
	_, unsupported := Unsupported[strings.ToLower(filepath.Ext(name))]
	return unsupported
}

// --- matchers ---

func prefix(p string) func([]byte, *os.File) bool {
	return func(h []byte, _ *os.File) bool { return bytes.HasPrefix(h, []byte(p)) }
}

func contains(s string) func([]byte, *os.File) bool {
	return func(h []byte, _ *os.File) bool { return bytes.Contains(h, []byte(s)) }
}

func isMobi(h []byte) bool { return len(h) >= 68 && string(h[60:68]) == "BOOKMOBI" }

func mobi(h []byte, _ *os.File) bool { return isMobi(h) }

func mobiWithExt(exts ...string) func([]byte, *os.File) bool {
	return func(h []byte, f *os.File) bool {
		if !isMobi(h) {
			return false
		}
		e := strings.ToLower(filepath.Ext(f.Name()))
		for _, x := range exts {
			if e == x {
				return true
			}
		}
		return false
	}
}

func textWithExt(ext string) func([]byte, *os.File) bool {
	return func(h []byte, f *os.File) bool {
		return strings.EqualFold(filepath.Ext(f.Name()), ext) && !bytes.Contains(h, []byte{0})
	}
}

func openZip(h []byte, f *os.File) *zip.Reader {
	if !bytes.HasPrefix(h, []byte("PK\x03\x04")) {
		return nil
	}
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return nil
	}
	return zr
}

func zipWithMimetype(mime string) func([]byte, *os.File) bool {
	return func(h []byte, f *os.File) bool {
		// EPUB: the first entry is an uncompressed "mimetype" file; its content follows the 30-byte header + name.
		if bytes.HasPrefix(h, []byte("PK\x03\x04")) && len(h) > 38 && string(h[30:38]) == "mimetype" {
			return bytes.Contains(h[38:min(len(h), 38+64)], []byte(mime))
		}
		zr := openZip(h, f)
		if zr == nil {
			return false
		}
		for _, e := range zr.File {
			if e.Name == "mimetype" {
				rc, err := e.Open()
				if err != nil {
					return false
				}
				b, _ := io.ReadAll(io.LimitReader(rc, 64))
				rc.Close()
				return strings.TrimSpace(string(b)) == mime
			}
		}
		return false
	}
}

func zipWithSuffix(suffix string) func([]byte, *os.File) bool {
	return func(h []byte, f *os.File) bool {
		zr := openZip(h, f)
		if zr == nil {
			return false
		}
		for _, e := range zr.File {
			if strings.HasSuffix(strings.ToLower(e.Name), suffix) {
				return true
			}
		}
		return false
	}
}

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".avif": true}

// IsImageName reports whether a zip entry is a comic page image.
func IsImageName(name string) bool {
	return imageExts[strings.ToLower(filepath.Ext(name))] && !strings.HasPrefix(filepath.Base(name), ".")
}

func zipOfImages(h []byte, f *os.File) bool {
	zr := openZip(h, f)
	if zr == nil {
		return false
	}
	images := 0
	for _, e := range zr.File {
		if IsImageName(e.Name) {
			images++
		}
	}
	return images > 0
}

func sniff(h []byte) string {
	switch {
	case len(h) == 0:
		return "空文件"
	case bytes.HasPrefix(h, []byte("PK\x03\x04")):
		return "ZIP 压缩包"
	case bytes.HasPrefix(h, []byte("Rar!")):
		return "RAR 压缩包"
	case bytes.HasPrefix(h, []byte("7z\xBC\xAF")):
		return "7z 压缩包"
	case bytes.Contains(bytes.ToLower(h[:min(len(h), 512)]), []byte("<html")):
		return "网页（HTML），可能是下载链接失效或需要登录"
	default:
		return "未知类型"
	}
}
