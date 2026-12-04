package formats

import (
	"archive/zip"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"
)

type fb2Author struct {
	First    string `xml:"first-name"`
	Middle   string `xml:"middle-name"`
	Last     string `xml:"last-name"`
	Nickname string `xml:"nickname"`
}

func (a fb2Author) name() string {
	n := strings.Join(strings.Fields(strings.Join([]string{a.First, a.Middle, a.Last}, " ")), " ")
	if n == "" {
		n = strings.TrimSpace(a.Nickname)
	}
	return n
}

type fb2Doc struct {
	TitleInfo struct {
		Genres     []string    `xml:"genre"`
		Authors    []fb2Author `xml:"author"`
		Translator []fb2Author `xml:"translator"`
		BookTitle  string      `xml:"book-title"`
		Annotation struct {
			Inner string `xml:",innerxml"`
		} `xml:"annotation"`
		Lang     string `xml:"lang"`
		Sequence []struct {
			Name   string `xml:"name,attr"`
			Number string `xml:"number,attr"`
		} `xml:"sequence"`
		Coverpage struct {
			Images []struct {
				Href string `xml:"href,attr"`
			} `xml:"image"`
		} `xml:"coverpage"`
	} `xml:"description>title-info"`
	PublishInfo struct {
		Publisher string `xml:"publisher"`
		Year      string `xml:"year"`
		ISBN      string `xml:"isbn"`
	} `xml:"description>publish-info"`
	Binaries []struct {
		ID          string `xml:"id,attr"`
		ContentType string `xml:"content-type,attr"`
		Data        string `xml:",chardata"`
	} `xml:"binary"`
}

func openFB2(p string) (*fb2Doc, error) {
	var r io.Reader
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r = f
	head := make([]byte, 4)
	io.ReadFull(f, head)
	f.Seek(0, io.SeekStart)
	if string(head) == "PK\x03\x04" {
		zr, err := zip.OpenReader(p)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		var entry *zip.File
		for _, e := range zr.File {
			if strings.HasSuffix(strings.ToLower(e.Name), ".fb2") {
				entry = e
				break
			}
		}
		if entry == nil {
			return nil, errors.New("fbz: no .fb2 inside")
		}
		rc, err := entry.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		r = rc
	}
	var d fb2Doc
	if err := newXMLDecoder(io.LimitReader(r, 256<<20)).Decode(&d); err != nil {
		return nil, err
	}
	return &d, nil
}

func fb2Metadata(p string) (*Extracted, error) {
	d, err := openFB2(p)
	if err != nil {
		return nil, err
	}
	ti := d.TitleInfo
	e := &Extracted{Identifiers: map[string]string{}}
	e.Title = strings.TrimSpace(ti.BookTitle)
	for _, a := range ti.Authors {
		if n := a.name(); n != "" {
			e.Authors = append(e.Authors, n)
		}
	}
	for _, a := range ti.Translator {
		if n := a.name(); n != "" {
			e.People = append(e.People, personRef(n, "translator"))
		}
	}
	e.Description = HTMLToText(ti.Annotation.Inner)
	e.Language = NormalizeLanguage(ti.Lang)
	e.Tags = ti.Genres
	if len(ti.Sequence) > 0 {
		e.Series = strings.TrimSpace(ti.Sequence[0].Name)
		e.SeriesIndex = parseFloatPtr(ti.Sequence[0].Number)
	}
	e.Publisher = strings.TrimSpace(d.PublishInfo.Publisher)
	e.Published = NormalizeDate(d.PublishInfo.Year)
	e.ISBN = CleanISBN(d.PublishInfo.ISBN)
	return e, nil
}

func fb2Cover(p string) ([]byte, string, error) {
	d, err := openFB2(p)
	if err != nil {
		return nil, "", err
	}
	if len(d.TitleInfo.Coverpage.Images) == 0 {
		return nil, "", ErrNoCover
	}
	id := strings.TrimPrefix(d.TitleInfo.Coverpage.Images[0].Href, "#")
	for _, b := range d.Binaries {
		if b.ID == id {
			data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(b.Data), ""))
			if err != nil {
				return nil, "", err
			}
			if ext := imageExt(data); ext != "" {
				return data, ext, nil
			}
		}
	}
	return nil, "", ErrNoCover
}
