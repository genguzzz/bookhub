package formats

import (
	"archive/zip"
	"errors"
	"io"
	"path"
	"strings"

	"bookhub/internal/model"
)

type opfText struct {
	ID    string `xml:"id,attr"`
	Value string `xml:",chardata"`
}

type opfCreator struct {
	ID     string `xml:"id,attr"`
	Role   string `xml:"role,attr"`
	FileAs string `xml:"file-as,attr"`
	Value  string `xml:",chardata"`
}

type opfIdent struct {
	ID     string `xml:"id,attr"`
	Scheme string `xml:"scheme,attr"`
	Value  string `xml:",chardata"`
}

type opfMeta struct {
	Name     string `xml:"name,attr"`
	Content  string `xml:"content,attr"`
	Property string `xml:"property,attr"`
	Refines  string `xml:"refines,attr"`
	ID       string `xml:"id,attr"`
	Value    string `xml:",chardata"`
}

type opfItem struct {
	ID         string `xml:"id,attr"`
	Href       string `xml:"href,attr"`
	MediaType  string `xml:"media-type,attr"`
	Properties string `xml:"properties,attr"`
}

type opfPackage struct {
	Metadata struct {
		Titles       []opfText    `xml:"title"`
		Creators     []opfCreator `xml:"creator"`
		Contributors []opfCreator `xml:"contributor"`
		Descriptions []string     `xml:"description"`
		Languages    []string     `xml:"language"`
		Publishers   []string     `xml:"publisher"`
		Dates        []string     `xml:"date"`
		Identifiers  []opfIdent   `xml:"identifier"`
		Subjects     []string     `xml:"subject"`
		Metas        []opfMeta    `xml:"meta"`
	} `xml:"metadata"`
	Manifest []opfItem `xml:"manifest>item"`
	Spine    []struct {
		IDRef string `xml:"idref,attr"`
	} `xml:"spine>itemref"`
}

type epubBook struct {
	zr      *zip.Reader
	opfPath string
	pkg     opfPackage
}

func zipEntry(zr *zip.Reader, name string) *zip.File {
	for _, f := range zr.File {
		if f.Name == name {
			return f
		}
	}
	lower := strings.ToLower(name)
	for _, f := range zr.File {
		if strings.ToLower(f.Name) == lower {
			return f
		}
	}
	return nil
}

func readZipEntry(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, limit))
}

func openEPUB(zr *zip.Reader) (*epubBook, error) {
	opfPath := ""
	if c := zipEntry(zr, "META-INF/container.xml"); c != nil {
		rc, err := c.Open()
		if err == nil {
			var cont struct {
				Rootfiles []struct {
					FullPath string `xml:"full-path,attr"`
				} `xml:"rootfiles>rootfile"`
			}
			newXMLDecoder(rc).Decode(&cont)
			rc.Close()
			if len(cont.Rootfiles) > 0 {
				opfPath = cont.Rootfiles[0].FullPath
			}
		}
	}
	if opfPath == "" {
		for _, f := range zr.File {
			if strings.HasSuffix(strings.ToLower(f.Name), ".opf") {
				opfPath = f.Name
				break
			}
		}
	}
	f := zipEntry(zr, opfPath)
	if f == nil {
		return nil, errors.New("epub: no OPF package file")
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b := &epubBook{zr: zr, opfPath: opfPath}
	if err := newXMLDecoder(rc).Decode(&b.pkg); err != nil {
		return nil, errors.New("epub: OPF unreadable: " + err.Error())
	}
	return b, nil
}

func (b *epubBook) href(h string) string {
	h, _, _ = strings.Cut(h, "#")
	if dec, err := urlUnescape(h); err == nil {
		h = dec
	}
	return path.Join(path.Dir(b.opfPath), h)
}

func urlUnescape(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	var out []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			var v byte
			for _, c := range []byte(s[i+1 : i+3]) {
				v <<= 4
				switch {
				case c >= '0' && c <= '9':
					v |= c - '0'
				case c >= 'a' && c <= 'f':
					v |= c - 'a' + 10
				case c >= 'A' && c <= 'F':
					v |= c - 'A' + 10
				default:
					return s, errors.New("bad escape")
				}
			}
			out = append(out, v)
			i += 2
			continue
		}
		out = append(out, s[i])
	}
	return string(out), nil
}

var opfRoles = map[string]string{"aut": "author", "trl": "translator", "ill": "illustrator", "edt": "editor"}

func (b *epubBook) metadata() *Extracted {
	md := &b.pkg.Metadata
	e := &Extracted{Identifiers: map[string]string{}}
	refines := map[string]map[string]string{} // id -> property -> value
	for _, m := range md.Metas {
		if m.Refines != "" {
			id := strings.TrimPrefix(m.Refines, "#")
			if refines[id] == nil {
				refines[id] = map[string]string{}
			}
			refines[id][m.Property] = strings.TrimSpace(m.Value)
		}
	}
	for _, t := range md.Titles {
		v := strings.TrimSpace(t.Value)
		if v == "" {
			continue
		}
		switch refines[t.ID]["title-type"] {
		case "subtitle":
			if e.Subtitle == "" {
				e.Subtitle = v
			}
		case "collection":
		default:
			if e.Title == "" {
				e.Title = v
			}
		}
	}
	addPerson := func(c opfCreator, def string) {
		name := strings.TrimSpace(c.Value)
		if name == "" {
			return
		}
		role := c.Role
		if role == "" {
			role = refines[c.ID]["role"]
		}
		r, ok := opfRoles[strings.ToLower(role)]
		if !ok {
			r = def
		}
		if r == "author" {
			e.Authors = append(e.Authors, name)
		} else if r != "" {
			e.People = append(e.People, model.PersonRef{Name: name, Role: r})
		}
	}
	for _, c := range md.Creators {
		addPerson(c, "author")
	}
	for _, c := range md.Contributors {
		addPerson(c, "")
	}
	if len(md.Descriptions) > 0 {
		e.Description = HTMLToText(md.Descriptions[0])
	}
	if len(md.Languages) > 0 {
		e.Language = NormalizeLanguage(md.Languages[0])
	}
	if len(md.Publishers) > 0 {
		e.Publisher = strings.TrimSpace(md.Publishers[0])
	}
	if len(md.Dates) > 0 {
		e.Published = NormalizeDate(md.Dates[0])
	}
	for _, id := range md.Identifiers {
		v := strings.TrimSpace(id.Value)
		lv := strings.ToLower(v)
		scheme := strings.ToLower(id.Scheme)
		switch {
		case scheme == "isbn" || strings.HasPrefix(lv, "urn:isbn:") || strings.HasPrefix(lv, "isbn:"):
			if isbn := CleanISBN(v); isbn != "" && e.ISBN == "" {
				e.ISBN = isbn
			}
		case scheme == "douban" || strings.HasPrefix(lv, "douban:"):
			e.Identifiers["douban"] = strings.TrimPrefix(lv, "douban:")
		case strings.HasPrefix(lv, "urn:uuid:") || scheme == "uuid":
		default:
			if isbn := CleanISBN(v); isbn != "" && len(strings.TrimSpace(v)) <= 17 && e.ISBN == "" {
				e.ISBN = isbn
			}
		}
	}
	for _, s := range md.Subjects {
		if s = strings.TrimSpace(s); s != "" {
			e.Tags = append(e.Tags, s)
		}
	}
	for _, m := range md.Metas {
		switch {
		case m.Name == "calibre:series" && e.Series == "":
			e.Series = strings.TrimSpace(m.Content)
		case m.Name == "calibre:series_index" && e.SeriesIndex == nil:
			e.SeriesIndex = parseFloatPtr(m.Content)
		case m.Property == "belongs-to-collection" && e.Series == "":
			e.Series = strings.TrimSpace(m.Value)
			if r := refines[m.ID]; r != nil {
				e.SeriesIndex = parseFloatPtr(r["group-position"])
			}
		case m.Property == "rendition:layout" && strings.TrimSpace(m.Value) == "pre-paginated":
		}
	}
	return e
}

func (b *epubBook) cover() ([]byte, string, error) {
	var item *opfItem
	for i := range b.pkg.Manifest {
		if strings.Contains(" "+b.pkg.Manifest[i].Properties+" ", " cover-image ") {
			item = &b.pkg.Manifest[i]
			break
		}
	}
	if item == nil {
		for _, m := range b.pkg.Metadata.Metas {
			if m.Name == "cover" {
				for i := range b.pkg.Manifest {
					if b.pkg.Manifest[i].ID == m.Content {
						item = &b.pkg.Manifest[i]
					}
				}
			}
		}
	}
	if item == nil {
		for i := range b.pkg.Manifest {
			it := &b.pkg.Manifest[i]
			if strings.HasPrefix(it.MediaType, "image/") && strings.Contains(strings.ToLower(it.ID+it.Href), "cover") {
				item = it
				break
			}
		}
	}
	if item == nil {
		for i := range b.pkg.Manifest {
			if strings.HasPrefix(b.pkg.Manifest[i].MediaType, "image/") {
				item = &b.pkg.Manifest[i]
				break
			}
		}
	}
	if item == nil || !strings.HasPrefix(item.MediaType, "image/") {
		return nil, "", ErrNoCover
	}
	f := zipEntry(b.zr, b.href(item.Href))
	if f == nil {
		return nil, "", ErrNoCover
	}
	data, err := readZipEntry(f, 32<<20)
	if err != nil {
		return nil, "", err
	}
	ext := imageExt(data)
	if ext == "" {
		return nil, "", ErrNoCover
	}
	return data, ext, nil
}

// ErrNoCover means the file has no usable embedded cover (not a failure).
var ErrNoCover = errors.New("no embedded cover")

func epubMetadata(p string) (*Extracted, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	b, err := openEPUB(&zr.Reader)
	if err != nil {
		return nil, err
	}
	return b.metadata(), nil
}

func epubCover(p string) ([]byte, string, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, "", err
	}
	defer zr.Close()
	b, err := openEPUB(&zr.Reader)
	if err != nil {
		return nil, "", err
	}
	return b.cover()
}

// NormalizeLanguage maps "zh-CN", "chi", "Chinese" … to a short code ("zh", "en", "ja").
func NormalizeLanguage(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	switch s {
	case "chi", "zho", "chinese", "中文", "简体中文", "繁体中文", "汉语":
		return "zh"
	case "eng", "english", "英文", "英语":
		return "en"
	case "jpn", "japanese", "日文", "日语":
		return "ja"
	case "kor", "korean":
		return "ko"
	case "fre", "fra", "french":
		return "fr"
	case "ger", "deu", "german":
		return "de"
	case "rus", "russian":
		return "ru"
	case "spa", "spanish":
		return "es"
	}
	if i := strings.IndexAny(s, "-_"); i > 0 {
		s = s[:i]
	}
	return s
}

// NormalizeDate keeps "YYYY", "YYYY-MM" or "YYYY-MM-DD" from an OPF/PDF/ComicInfo date.
func NormalizeDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		if s[:10] == "0101-01-01" {
			return ""
		}
		return s[:10]
	}
	if len(s) >= 7 && s[4] == '-' {
		return s[:7]
	}
	if len(s) >= 4 {
		y := s[:4]
		for _, c := range y {
			if c < '0' || c > '9' {
				return ""
			}
		}
		return y
	}
	return ""
}
