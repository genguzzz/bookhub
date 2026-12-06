// Package opds serves the OPDS 1.2 catalogue at /opds (docs/API.md §11), HTTP Basic auth, with
// OpenSearch and Page Streaming (PSE) for comics.
package opds

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"bookhub/internal/auth"
	"bookhub/internal/config"
	"bookhub/internal/formats"
	"bookhub/internal/library"
	"bookhub/internal/logx"
	"bookhub/internal/model"
)

var log = logx.Logger("opds")

const (
	pageSize    = 50
	navType     = "application/atom+xml;profile=opds-catalog;kind=navigation"
	acqType     = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	relAcquire  = "http://opds-spec.org/acquisition"
	relImage    = "http://opds-spec.org/image"
	relThumb    = "http://opds-spec.org/image/thumbnail"
	relPSE      = "http://vaemendis.net/opds-pse/stream"
	nsAtom      = "http://www.w3.org/2005/Atom"
	nsDC        = "http://purl.org/dc/terms/"
	nsOPDS      = "http://opds-spec.org/2010/catalog"
	nsPSE       = "http://vaemendis.net/opds-pse/ns"
	nsOpenSearc = "http://a9.com/-/spec/opensearch/1.1/"
)

type Handler struct {
	cfg *config.Config
	lib *library.Manager
}

func New(cfg *config.Config, lib *library.Manager) *Handler { return &Handler{cfg: cfg, lib: lib} }

// Routes is mounted at /opds behind Basic auth by the api router.
func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	r.Get("/", h.root)
	r.Get("/search.xml", h.openSearch)
	r.Get("/search", h.search)
	r.Get("/recent", h.recent)
	r.Get("/continue", h.continueReading)
	r.Get("/libraries/{id}", h.libraryFeed)
	r.Get("/series", h.seriesNav)
	r.Get("/series/{id}", h.seriesFeed)
	r.Get("/authors", h.authorsNav)
	r.Get("/authors/{id}", h.authorFeed)
	r.Get("/files/{fileId}", h.file)
	r.Get("/files/{fileId}/pages/{index}", h.page)
	r.Get("/covers/{coverId}", h.cover)
	return r
}

type link struct {
	Rel      string `xml:"rel,attr,omitempty"`
	Href     string `xml:"href,attr"`
	Type     string `xml:"type,attr,omitempty"`
	Title    string `xml:"title,attr,omitempty"`
	PSECount int    `xml:"pse:count,attr,omitempty"`
}

type author struct {
	Name string `xml:"name"`
	URI  string `xml:"uri,omitempty"`
}

type content struct {
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type entry struct {
	Title    string   `xml:"title"`
	ID       string   `xml:"id"`
	Updated  string   `xml:"updated"`
	Authors  []author `xml:"author"`
	Language string   `xml:"dc:language,omitempty"`
	Issued   string   `xml:"dc:issued,omitempty"`
	Summary  *content `xml:"summary,omitempty"`
	Content  *content `xml:"content,omitempty"`
	Links    []link   `xml:"link"`
}

type feed struct {
	XMLName   xml.Name `xml:"feed"`
	Xmlns     string   `xml:"xmlns,attr"`
	XmlnsDC   string   `xml:"xmlns:dc,attr"`
	XmlnsOPDS string   `xml:"xmlns:opds,attr"`
	XmlnsPSE  string   `xml:"xmlns:pse,attr"`
	XmlnsOS   string   `xml:"xmlns:opensearch,attr"`
	ID        string   `xml:"id"`
	Title     string   `xml:"title"`
	Updated   string   `xml:"updated"`
	Author    author   `xml:"author"`
	Links     []link   `xml:"link"`
	Total     int      `xml:"opensearch:totalResults,omitempty"`
	Entries   []entry  `xml:"entry"`
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func newFeed(id, title, self, kind string) *feed {
	return &feed{Xmlns: nsAtom, XmlnsDC: nsDC, XmlnsOPDS: nsOPDS, XmlnsPSE: nsPSE, XmlnsOS: nsOpenSearc,
		ID: "urn:bookhub:" + id, Title: title, Updated: now(), Author: author{Name: "书库"},
		Links: []link{
			{Rel: "self", Href: self, Type: kind},
			{Rel: "start", Href: "/opds", Type: navType},
			{Rel: "search", Href: "/opds/search.xml", Type: "application/opensearchdescription+xml"},
		}}
}

func write(w http.ResponseWriter, f *feed, kind string) {
	w.Header().Set("Content-Type", kind+";charset=utf-8")
	w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", " ")
	if err := enc.Encode(f); err != nil {
		log.Warn("opds encode failed", "err", err)
	}
}

func fail(w http.ResponseWriter, err error) {
	ue := model.AsUserError(err)
	if ue.Code == model.CodeInternal {
		log.Error("opds request failed", "err", err)
	}
	http.Error(w, ue.Message, ue.HTTPStatus())
}

func userID(r *http.Request) int64 { return auth.FromContext(r.Context()).User.ID }

func navEntry(id, title, href, summary string) entry {
	e := entry{Title: title, ID: "urn:bookhub:" + id, Updated: now(), Links: []link{{Rel: "subsection", Href: href, Type: acqType}}}
	if summary != "" {
		e.Content = &content{Type: "text", Text: summary}
	}
	return e
}

func (h *Handler) root(w http.ResponseWriter, r *http.Request) {
	f := newFeed("root", "书库", "/opds", navType)
	f.Entries = append(f.Entries,
		navEntry("continue", "继续阅读", "/opds/continue", "没有读完的书"),
		navEntry("recent", "最近添加", "/opds/recent", ""),
	)
	libs, err := h.lib.LibrariesFor(r.Context(), userID(r))
	if err != nil {
		fail(w, err)
		return
	}
	for _, l := range libs {
		f.Entries = append(f.Entries, navEntry(fmt.Sprintf("library:%d", l.ID), l.Name, fmt.Sprintf("/opds/libraries/%d", l.ID), fmt.Sprintf("%d 本", l.BookCount)))
	}
	f.Entries = append(f.Entries, entry{Title: "系列", ID: "urn:bookhub:series", Updated: now(), Links: []link{{Rel: "subsection", Href: "/opds/series", Type: navType}}},
		entry{Title: "作者", ID: "urn:bookhub:authors", Updated: now(), Links: []link{{Rel: "subsection", Href: "/opds/authors", Type: navType}}})
	write(w, f, navType)
}

func (h *Handler) openSearch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/opensearchdescription+xml;charset=utf-8")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/">
 <ShortName>书库</ShortName>
 <Description>搜索书库</Description>
 <InputEncoding>UTF-8</InputEncoding>
 <OutputEncoding>UTF-8</OutputEncoding>
 <Url type="%s" template="/opds/search?q={searchTerms}"/>
</OpenSearchDescription>`, acqType)
}

func pageNum(r *http.Request) int {
	p, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if p < 1 {
		p = 1
	}
	return p
}

// bookFeed writes an acquisition feed for one page of books.
func (h *Handler) bookFeed(w http.ResponseWriter, r *http.Request, id, title, self string, paged *model.Paged[model.BookSummary]) {
	f := newFeed(id, title, self, acqType)
	f.Total = paged.Total
	page := paged.Offset/pageSize + 1
	if paged.Offset+len(paged.Items) < paged.Total {
		sep := "?"
		if strings.Contains(self, "?") {
			sep = "&"
		}
		f.Links = append(f.Links, link{Rel: "next", Href: fmt.Sprintf("%s%spage=%d", self, sep, page+1), Type: acqType})
	}
	for _, s := range paged.Items {
		e, err := h.bookEntry(r.Context(), userID(r), s.ID)
		if err != nil {
			continue
		}
		f.Entries = append(f.Entries, *e)
	}
	write(w, f, acqType)
}

func (h *Handler) bookEntry(ctx context.Context, uid, id int64) (*entry, error) {
	b, err := h.lib.Book(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	e := &entry{Title: b.Title, ID: fmt.Sprintf("urn:bookhub:book:%d", b.ID), Updated: b.UpdatedAt.Format(time.RFC3339)}
	for _, a := range b.Authors {
		e.Authors = append(e.Authors, author{Name: a.Name, URI: fmt.Sprintf("/opds/authors/%d", a.ID)})
	}
	if b.Language != nil {
		e.Language = *b.Language
	}
	if b.PublishedDate != nil {
		e.Issued = *b.PublishedDate
	}
	if b.Description != nil {
		d := *b.Description
		if r := []rune(d); len(r) > 600 {
			d = string(r[:600]) + "…"
		}
		e.Summary = &content{Type: "text", Text: d}
	}
	if b.Cover != nil {
		base := strings.Replace(b.Cover.URL, "/api/covers/", "/opds/covers/", 1)
		e.Links = append(e.Links, link{Rel: relImage, Href: base, Type: "image/jpeg"}, link{Rel: relThumb, Href: base + "&w=320", Type: "image/jpeg"})
	}
	for _, f := range b.Files {
		if f.Status != "ok" {
			continue
		}
		ff := formats.ByID(f.Format)
		if ff == nil {
			continue
		}
		if f.Format != "folder" {
			e.Links = append(e.Links, link{Rel: relAcquire, Href: fmt.Sprintf("/opds/files/%d", f.ID), Type: strings.Split(ff.MIME, ";")[0], Title: strings.ToUpper(f.Format)})
		}
		if ff.Engine == formats.EngineComic {
			if p, err := h.lib.Pages(ctx, f.ID); err == nil && p.Count > 0 {
				e.Links = append(e.Links, link{Rel: relPSE, Href: fmt.Sprintf("/opds/files/%d/pages/{pageNumber}?w={maxWidth}", f.ID), Type: "image/jpeg", PSECount: p.Count})
			}
		}
	}
	return e, nil
}

func (h *Handler) books(w http.ResponseWriter, r *http.Request, id, title, self string, q library.BookQuery) {
	q.Offset, q.Limit = (pageNum(r)-1)*pageSize, pageSize
	paged, err := h.lib.Books(r.Context(), userID(r), q)
	if err != nil {
		fail(w, err)
		return
	}
	h.bookFeed(w, r, id, title, self, paged)
}

func (h *Handler) recent(w http.ResponseWriter, r *http.Request) {
	h.books(w, r, "recent", "最近添加", "/opds/recent", library.BookQuery{Sort: "added"})
}

func (h *Handler) continueReading(w http.ResponseWriter, r *http.Request) {
	h.books(w, r, "continue", "继续阅读", "/opds/continue", library.BookQuery{Status: "reading", Sort: "recent"})
}

func (h *Handler) libraryFeed(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	n, _ := strconv.ParseInt(id, 10, 64)
	l, err := h.lib.LibraryFor(r.Context(), userID(r), n)
	if err != nil {
		fail(w, err)
		return
	}
	sort := "title"
	if l.Kind == model.KindComic {
		sort = "series"
	}
	h.books(w, r, "library:"+id, l.Name, "/opds/libraries/"+id, library.BookQuery{Library: id, Sort: sort})
}

func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	res, err := h.lib.Search(r.Context(), userID(r), q, "", "", pageSize)
	if err != nil {
		fail(w, err)
		return
	}
	paged := &model.Paged[model.BookSummary]{Items: res.Books, Total: len(res.Books), Limit: pageSize}
	h.bookFeed(w, r, "search", "搜索："+q, "/opds/search?q="+url.QueryEscape(q), paged)
}

func (h *Handler) seriesNav(w http.ResponseWriter, r *http.Request) {
	page := pageNum(r)
	res, err := h.lib.SeriesList(r.Context(), userID(r), library.SeriesQuery{Offset: (page - 1) * pageSize, Limit: pageSize})
	if err != nil {
		fail(w, err)
		return
	}
	f := newFeed("series", "系列", "/opds/series", navType)
	f.Total = res.Total
	if res.Offset+len(res.Items) < res.Total {
		f.Links = append(f.Links, link{Rel: "next", Href: fmt.Sprintf("/opds/series?page=%d", page+1), Type: navType})
	}
	for _, s := range res.Items {
		e := navEntry(fmt.Sprintf("series:%d", s.ID), s.Name, fmt.Sprintf("/opds/series/%d", s.ID), fmt.Sprintf("%d 本", s.BookCount))
		if s.Cover != nil {
			e.Links = append(e.Links, link{Rel: relThumb, Href: strings.Replace(s.Cover.URL, "/api/covers/", "/opds/covers/", 1) + "&w=320", Type: "image/jpeg"})
		}
		f.Entries = append(f.Entries, e)
	}
	write(w, f, navType)
}

func (h *Handler) seriesFeed(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	n, _ := strconv.ParseInt(id, 10, 64)
	s, err := h.lib.Series(r.Context(), userID(r), n)
	if err != nil {
		fail(w, err)
		return
	}
	h.books(w, r, "series:"+id, s.Name, "/opds/series/"+id, library.BookQuery{Series: id, Sort: "series", Order: "asc"})
}

func (h *Handler) authorsNav(w http.ResponseWriter, r *http.Request) {
	page := pageNum(r)
	res, err := h.lib.Persons(r.Context(), userID(r), "author", "", (page-1)*pageSize, pageSize)
	if err != nil {
		fail(w, err)
		return
	}
	f := newFeed("authors", "作者", "/opds/authors", navType)
	f.Total = res.Total
	if res.Offset+len(res.Items) < res.Total {
		f.Links = append(f.Links, link{Rel: "next", Href: fmt.Sprintf("/opds/authors?page=%d", page+1), Type: navType})
	}
	for _, p := range res.Items {
		f.Entries = append(f.Entries, navEntry(fmt.Sprintf("author:%d", p.ID), p.Name, fmt.Sprintf("/opds/authors/%d", p.ID), fmt.Sprintf("%d 本", p.BookCount)))
	}
	write(w, f, navType)
}

func (h *Handler) authorFeed(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	n, _ := strconv.ParseInt(id, 10, 64)
	p, err := h.lib.Person(r.Context(), userID(r), n)
	if err != nil {
		fail(w, err)
		return
	}
	h.books(w, r, "author:"+id, p.Name, "/opds/authors/"+id, library.BookQuery{Person: id, Sort: "title"})
}

// file serves the original file (OPDS readers open the real format, TXT included).
func (h *Handler) file(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.ParseInt(chi.URLParam(r, "fileId"), 10, 64)
	if err := h.lib.RequireFile(r.Context(), userID(r), n); err != nil {
		fail(w, err)
		return
	}
	f, err := h.lib.File(r.Context(), n)
	if err != nil {
		fail(w, err)
		return
	}
	ff := formats.ByID(f.Format)
	if ff == nil || f.Format == "folder" {
		http.Error(w, "not downloadable", http.StatusNotFound)
		return
	}
	p, err := h.lib.LocalFile(r.Context(), f)
	if err != nil {
		http.Error(w, "文件无法读取", http.StatusNotFound)
		return
	}
	fh, err := os.Open(p)
	if err != nil {
		http.Error(w, "文件已不在磁盘上", http.StatusNotFound)
		return
	}
	defer fh.Close()
	st, _ := fh.Stat()
	w.Header().Set("Content-Type", ff.MIME)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename*=UTF-8''%s`, urlEscape(st.Name())))
	http.ServeContent(w, r, "", st.ModTime(), fh)
}

func urlEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.ParseInt(chi.URLParam(r, "fileId"), 10, 64)
	idx, err := strconv.Atoi(chi.URLParam(r, "index"))
	if err != nil {
		http.Error(w, "bad page", http.StatusBadRequest)
		return
	}
	width, _ := strconv.Atoi(r.URL.Query().Get("w"))
	if err := h.lib.RequireFile(r.Context(), userID(r), n); err != nil {
		fail(w, err)
		return
	}
	data, mt, err := h.lib.Page(r.Context(), n, idx, width)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(data)
}

func (h *Handler) cover(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.ParseInt(chi.URLParam(r, "coverId"), 10, 64)
	width, _ := strconv.Atoi(r.URL.Query().Get("w"))
	if err := h.lib.RequireCover(r.Context(), userID(r), n); err != nil {
		fail(w, err)
		return
	}
	p, mt, err := h.lib.Covers().File(r.Context(), n, width)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, p)
}
