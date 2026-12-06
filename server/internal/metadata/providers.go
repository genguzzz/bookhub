package metadata

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/model"
)

// ---- Open Library ----

type openLibrary struct{ c *client }

func newOpenLibrary(cfg *config.Config) *openLibrary {
	return &openLibrary{c: newClient(cfg, "openlibrary", 0)}
}

func (p *openLibrary) Info() ProviderInfo {
	return ProviderInfo{ID: "openlibrary", Name: "Open Library", Kinds: []model.Kind{model.KindEbook}, Languages: []string{}, Configured: true}
}

type olDoc struct {
	Key        string   `json:"key"`
	Title      string   `json:"title"`
	Subtitle   string   `json:"subtitle"`
	AuthorName []string `json:"author_name"`
	FirstYear  int      `json:"first_publish_year"`
	Publisher  []string `json:"publisher"`
	ISBN       []string `json:"isbn"`
	CoverI     int      `json:"cover_i"`
	Language   []string `json:"language"`
	Subject    []string `json:"subject"`
	Series     []string `json:"series"`
}

func (p *openLibrary) Search(ctx context.Context, q Query) ([]model.Candidate, error) {
	v := url.Values{}
	if q.ISBN != "" {
		v.Set("isbn", q.ISBN)
	} else {
		v.Set("title", q.Title)
		if q.Author != "" {
			v.Set("author", q.Author)
		}
	}
	v.Set("limit", "10")
	v.Set("fields", "key,title,subtitle,author_name,first_publish_year,publisher,isbn,cover_i,language,subject,series")
	var res struct {
		Docs []olDoc `json:"docs"`
	}
	if err := p.c.getJSON(ctx, "https://openlibrary.org/search.json?"+v.Encode(), &res); err != nil {
		return nil, err
	}
	out := []model.Candidate{}
	for _, d := range res.Docs {
		out = append(out, p.candidate(d))
	}
	return out, nil
}

func (p *openLibrary) candidate(d olDoc) model.Candidate {
	id := strings.TrimPrefix(d.Key, "/works/")
	c := model.Candidate{Provider: "openlibrary", ID: id, Title: d.Title, Subtitle: strPtr(d.Subtitle), Authors: d.AuthorName, Tags: firstN(d.Subject, 8)}
	if d.FirstYear > 0 {
		c.PublishedDate = strPtr(strconv.Itoa(d.FirstYear))
	}
	if len(d.Publisher) > 0 {
		c.Publisher = strPtr(d.Publisher[0])
	}
	for _, i := range d.ISBN {
		if len(i) == 13 {
			c.ISBN = strPtr(i)
			break
		}
	}
	if c.ISBN == nil && len(d.ISBN) > 0 {
		c.ISBN = strPtr(d.ISBN[0])
	}
	if d.CoverI > 0 {
		c.CoverURL = strPtr(fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", d.CoverI))
	}
	if len(d.Language) > 0 {
		c.Language = strPtr(langFrom3(d.Language[0]))
	}
	if len(d.Series) > 0 {
		c.Series = &model.CandidateSeries{Name: d.Series[0]}
	}
	c.URL = strPtr("https://openlibrary.org/works/" + id)
	return c
}

func (p *openLibrary) Get(ctx context.Context, id string) (*model.Candidate, error) {
	var w struct {
		Title       string   `json:"title"`
		Subtitle    string   `json:"subtitle"`
		Description any      `json:"description"`
		Covers      []int    `json:"covers"`
		Subjects    []string `json:"subjects"`
	}
	if err := p.c.getJSON(ctx, "https://openlibrary.org/works/"+url.PathEscape(id)+".json", &w); err != nil {
		return nil, err
	}
	c := &model.Candidate{Provider: "openlibrary", ID: id, Title: w.Title, Subtitle: strPtr(w.Subtitle), Tags: firstN(w.Subjects, 8), URL: strPtr("https://openlibrary.org/works/" + id)}
	switch d := w.Description.(type) {
	case string:
		c.Description = strPtr(d)
	case map[string]any:
		if s, ok := d["value"].(string); ok {
			c.Description = strPtr(s)
		}
	}
	if len(w.Covers) > 0 && w.Covers[0] > 0 {
		c.CoverURL = strPtr(fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", w.Covers[0]))
	}
	return c, nil
}

func langFrom3(s string) string {
	switch s {
	case "chi", "zho":
		return "zh"
	case "eng":
		return "en"
	case "jpn":
		return "ja"
	case "fre":
		return "fr"
	case "ger":
		return "de"
	}
	return s
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		s = s[:n]
	}
	if s == nil {
		return []string{}
	}
	return s
}

// ---- Google Books ----

type googleBooks struct {
	c   *client
	key string
}

func newGoogleBooks(cfg *config.Config) *googleBooks {
	return &googleBooks{c: newClient(cfg, "googlebooks", 0), key: cfg.GoogleBooksKey}
}

func (p *googleBooks) Info() ProviderInfo {
	return ProviderInfo{ID: "googlebooks", Name: "Google Books", Kinds: []model.Kind{model.KindEbook}, Languages: []string{}, NeedsKey: false, Configured: true}
}

type gbVolume struct {
	ID         string `json:"id"`
	VolumeInfo struct {
		Title               string   `json:"title"`
		Subtitle            string   `json:"subtitle"`
		Authors             []string `json:"authors"`
		Publisher           string   `json:"publisher"`
		PublishedDate       string   `json:"publishedDate"`
		Description         string   `json:"description"`
		IndustryIdentifiers []struct {
			Type       string `json:"type"`
			Identifier string `json:"identifier"`
		} `json:"industryIdentifiers"`
		Categories []string          `json:"categories"`
		Language   string            `json:"language"`
		ImageLinks map[string]string `json:"imageLinks"`
		InfoLink   string            `json:"infoLink"`
	} `json:"volumeInfo"`
}

func (p *googleBooks) url(path string, v url.Values) string {
	if p.key != "" {
		v.Set("key", p.key)
	}
	return "https://www.googleapis.com/books/v1/" + path + "?" + v.Encode()
}

func (p *googleBooks) Search(ctx context.Context, q Query) ([]model.Candidate, error) {
	v := url.Values{}
	if q.ISBN != "" {
		v.Set("q", "isbn:"+q.ISBN)
	} else {
		s := "intitle:" + q.Title
		if q.Author != "" {
			s += " inauthor:" + q.Author
		}
		v.Set("q", s)
	}
	v.Set("maxResults", "10")
	var res struct {
		Items []gbVolume `json:"items"`
	}
	if err := p.c.getJSON(ctx, p.url("volumes", v), &res); err != nil {
		return nil, err
	}
	out := []model.Candidate{}
	for _, it := range res.Items {
		out = append(out, gbCandidate(it))
	}
	return out, nil
}

func gbCandidate(it gbVolume) model.Candidate {
	vi := it.VolumeInfo
	c := model.Candidate{Provider: "googlebooks", ID: it.ID, Title: vi.Title, Subtitle: strPtr(vi.Subtitle), Authors: vi.Authors,
		Publisher: strPtr(vi.Publisher), PublishedDate: strPtr(vi.PublishedDate), Description: strPtr(stripTags(vi.Description)),
		Language: strPtr(vi.Language), Tags: firstN(vi.Categories, 8), URL: strPtr(vi.InfoLink)}
	for _, id := range vi.IndustryIdentifiers {
		if id.Type == "ISBN_13" || (id.Type == "ISBN_10" && c.ISBN == nil) {
			c.ISBN = strPtr(id.Identifier)
		}
	}
	for _, k := range []string{"extraLarge", "large", "medium", "thumbnail", "smallThumbnail"} {
		if u := vi.ImageLinks[k]; u != "" {
			u = strings.Replace(u, "http://", "https://", 1)
			u = strings.Replace(u, "&edge=curl", "", 1)
			c.CoverURL = &u
			break
		}
	}
	return c
}

func (p *googleBooks) Get(ctx context.Context, id string) (*model.Candidate, error) {
	var it gbVolume
	if err := p.c.getJSON(ctx, p.url("volumes/"+url.PathEscape(id), url.Values{}), &it); err != nil {
		return nil, err
	}
	c := gbCandidate(it)
	return &c, nil
}

var tagRE = regexp.MustCompile(`<[^>]+>`)
var brRE = regexp.MustCompile(`(?i)<br\s*/?>|</p>`)

func stripTags(s string) string {
	s = brRE.ReplaceAllString(s, "\n")
	s = tagRE.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	var out []string
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n\n")
}

// ---- Douban Books (subject_suggest + subject page, 1 request/s) ----

type douban struct{ c *client }

func newDouban(cfg *config.Config) *douban {
	c := newClient(cfg, "douban", time.Second)
	c.ua = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"
	return &douban{c: c}
}

func (p *douban) Info() ProviderInfo {
	return ProviderInfo{ID: "douban", Name: "豆瓣读书", Kinds: []model.Kind{model.KindEbook}, Languages: []string{"zh"}, Configured: true}
}

func (p *douban) Search(ctx context.Context, q Query) ([]model.Candidate, error) {
	// subject_suggest finds titles, not ISBNs; /isbn/{isbn}/ redirects to the book's page
	if q.ISBN != "" {
		c, err := p.page(ctx, "https://book.douban.com/isbn/"+url.PathEscape(q.ISBN)+"/", "")
		if err == nil {
			c.Score = 1
			return []model.Candidate{*c}, nil
		}
		var he *httpError
		if !errors.As(err, &he) || he.status != http.StatusNotFound {
			return nil, err
		}
		if q.Title == "" {
			return []model.Candidate{}, nil
		}
	}
	term := q.Title
	var res []struct {
		Title      string `json:"title"`
		URL        string `json:"url"`
		Pic        string `json:"pic"`
		AuthorName string `json:"author_name"`
		Year       string `json:"year"`
		Type       string `json:"type"`
		ID         string `json:"id"`
	}
	if err := p.c.getJSON(ctx, "https://book.douban.com/j/subject_suggest?q="+url.QueryEscape(term), &res); err != nil {
		return nil, err
	}
	out := []model.Candidate{}
	for _, r := range res {
		if r.Type != "" && r.Type != "b" {
			continue
		}
		c := model.Candidate{Provider: "douban", ID: r.ID, Title: r.Title, PublishedDate: strPtr(r.Year), CoverURL: strPtr(strings.Replace(r.Pic, "/s/", "/l/", 1)),
			URL: strPtr(r.URL), Authors: splitNames(r.AuthorName), Tags: []string{}, Language: strPtr("zh")}
		out = append(out, c)
	}
	return out, nil
}

var (
	dbTitleRE = regexp.MustCompile(`<span property="v:itemreviewed">([^<]*)</span>`)
	dbInfoRE  = regexp.MustCompile(`(?s)<div id="info"[^>]*>(.*?)</div>`)
	dbIntroRE = regexp.MustCompile(`(?s)<div class="intro">(.*?)</div>`)
	dbCoverRE = regexp.MustCompile(`(?s)id="mainpic".*?<img src="([^"]+)"`)
	// the tags Douban members use most, in the page's ad-targeting script: criteria = '7:<tag>|7:<tag>|…|3:/subject/…/' (e.g. 7:science fiction|7:Liu Cixin)
	dbCriteriaRE = regexp.MustCompile(`criteria = '([^']*)'`)
	dbRatingRE   = regexp.MustCompile(`property="v:average">\s*([0-9.]+)\s*<`)
	dbVotesRE    = regexp.MustCompile(`property="v:votes">(\d+)<`)
	dbOgURLRE    = regexp.MustCompile(`og:url" content="https://book\.douban\.com/subject/(\d+)/`)
	// shelf words members tag their own copies with, not what the book is about
	dbShelfRE = regexp.MustCompile(`已读|已讀|想读|在读|拥有|已購|已购|未读|收藏|藏书|藏書|书单|书架|kindle|电子书|電子書|待读|再读|重读|装箱|[0-9]|区$|^.$`)
	brSplitRE = regexp.MustCompile(`(?i)<br\s*/?>`)
	wsRE      = regexp.MustCompile(`\s+`)
)

func (p *douban) Get(ctx context.Context, id string) (*model.Candidate, error) {
	if _, err := strconv.Atoi(id); err != nil {
		return nil, fmt.Errorf("bad douban id %q", id)
	}
	return p.page(ctx, "https://book.douban.com/subject/"+id+"/", id)
}

// page reads a subject page (id "" = read it from the page, for /isbn/ redirects).
func (p *douban) page(ctx context.Context, u, id string) (*model.Candidate, error) {
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	b, err := p.c.do(ctx, req)
	if err != nil {
		return nil, err
	}
	return ParseDoubanSubject(string(b), id)
}

// ParseDoubanSubject reads a book.douban.com/subject/{id}/ page (id "" = take it from the page's og:url). The
// Douban Books index source (sources/douban) uses it for its item details too.
func ParseDoubanSubject(page, id string) (*model.Candidate, error) {
	if id == "" {
		m := dbOgURLRE.FindStringSubmatch(page)
		if m == nil {
			return nil, fmt.Errorf("douban page without subject id (blocked or changed)")
		}
		id = m[1]
	}
	u := "https://book.douban.com/subject/" + id + "/"
	c := &model.Candidate{Provider: "douban", ID: id, URL: &u, Tags: []string{}, Authors: []string{}, Language: strPtr("zh")}
	if m := dbTitleRE.FindStringSubmatch(page); m != nil {
		c.Title = strings.TrimSpace(html.UnescapeString(m[1]))
	}
	if c.Title == "" {
		return nil, fmt.Errorf("douban page without title (blocked or changed)")
	}
	if m := dbInfoRE.FindStringSubmatch(page); m != nil {
		for _, seg := range brSplitRE.Split(m[1], -1) {
			line := strings.TrimSpace(wsRE.ReplaceAllString(html.UnescapeString(tagRE.ReplaceAllString(seg, "")), " "))
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			switch k {
			case "作者":
				c.Authors = splitNames(v)
			case "出版社":
				c.Publisher = strPtr(v)
			case "副标题":
				c.Subtitle = strPtr(v)
			case "出版年", "出版时间": // the page says the second form (publication date) since 2026
				c.PublishedDate = strPtr(normDate(v))
			case "ISBN":
				c.ISBN = strPtr(v)
			case "丛书":
				c.Series = &model.CandidateSeries{Name: v}
			}
		}
	}
	best := ""
	for _, m := range dbIntroRE.FindAllStringSubmatch(page, -1) {
		if t := stripTags(m[1]); len(t) > len(best) {
			best = t
		}
	}
	c.Description = strPtr(best)
	if m := dbCoverRE.FindStringSubmatch(page); m != nil {
		c.CoverURL = strPtr(m[1])
	}
	c.Tags = doubanTags(page, c)
	if m := dbRatingRE.FindStringSubmatch(page); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > 0 {
			// a rating from a handful of votes says little
			if vm := dbVotesRE.FindStringSubmatch(page); vm == nil || len(vm[1]) >= 2 {
				c.Rating = &v
			}
		}
	}
	return c, nil
}

// doubanTags: the members' tags without shelf words and without the book's own title, authors and publisher.
func doubanTags(page string, c *model.Candidate) []string {
	out := []string{}
	m := dbCriteriaRE.FindStringSubmatch(page)
	if m == nil {
		return out
	}
	skip := map[string]bool{strings.ToLower(c.Title): true}
	for _, a := range c.Authors {
		skip[strings.ToLower(a)] = true
	}
	if c.Publisher != nil {
		skip[strings.ToLower(*c.Publisher)] = true
	}
	for _, part := range strings.Split(m[1], "|") {
		k, v, ok := strings.Cut(part, ":")
		if !ok || k != "7" {
			continue
		}
		v = strings.TrimSpace(html.UnescapeString(v))
		if v == "" || skip[strings.ToLower(v)] || dbShelfRE.MatchString(strings.ToLower(v)) {
			continue
		}
		out = append(out, v)
		if len(out) == 8 {
			break
		}
	}
	return out
}

var dateRE = regexp.MustCompile(`(\d{4})(?:[-年./](\d{1,2}))?(?:[-月./](\d{1,2}))?`)

func normDate(s string) string {
	m := dateRE.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	out := m[1]
	if m[2] != "" {
		n, _ := strconv.Atoi(m[2])
		out += fmt.Sprintf("-%02d", n)
		if m[3] != "" {
			d, _ := strconv.Atoi(m[3])
			out += fmt.Sprintf("-%02d", d)
		}
	}
	return out
}

var nameSplitRE = regexp.MustCompile(`\s*[/、,，;；]\s*`)

func splitNames(s string) []string {
	out := []string{}
	for _, p := range nameSplitRE.Split(s, -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ---- Bangumi (comics) ----

type bangumi struct{ c *client }

func newBangumi(cfg *config.Config) *bangumi {
	return &bangumi{c: newClient(cfg, "bangumi", 500*time.Millisecond)}
}

func (p *bangumi) Info() ProviderInfo {
	return ProviderInfo{ID: "bangumi", Name: "Bangumi 番组计划", Kinds: []model.Kind{model.KindComic, model.KindEbook}, Languages: []string{}, Configured: true}
}

type bgmSubject struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	NameCN   string `json:"name_cn"`
	Summary  string `json:"summary"`
	Date     string `json:"date"`
	Platform string `json:"platform"`
	Images   struct {
		Large string `json:"large"`
	} `json:"images"`
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Infobox []struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	} `json:"infobox"`
	Volumes int `json:"volumes"`
}

func (s bgmSubject) candidate() model.Candidate {
	title := s.NameCN
	if title == "" {
		title = s.Name
	}
	id := strconv.Itoa(s.ID)
	c := model.Candidate{Provider: "bangumi", ID: id, Title: title, Description: strPtr(s.Summary), PublishedDate: strPtr(s.Date),
		CoverURL: strPtr(s.Images.Large), URL: strPtr("https://bgm.tv/subject/" + id), Tags: []string{}, Authors: []string{}}
	if s.NameCN != "" && s.Name != "" && s.Name != s.NameCN {
		c.Subtitle = strPtr(s.Name)
	}
	for i, t := range s.Tags {
		if i >= 8 {
			break
		}
		c.Tags = append(c.Tags, t.Name)
	}
	for _, ib := range s.Infobox {
		v, _ := ib.Value.(string)
		switch ib.Key {
		case "作者", "作画", "原作":
			if len(c.Authors) == 0 || ib.Key == "作者" {
				c.Authors = splitNames(v)
			}
		case "出版社":
			c.Publisher = strPtr(v)
		case "ISBN":
			c.ISBN = strPtr(v)
		}
	}
	return c
}

func (p *bangumi) Search(ctx context.Context, q Query) ([]model.Candidate, error) {
	var res struct {
		Data []bgmSubject `json:"data"`
	}
	body := map[string]any{"keyword": q.Title, "sort": "match", "filter": map[string]any{"type": []int{1}}}
	if err := p.c.postJSON(ctx, "https://api.bgm.tv/v0/search/subjects?limit=10", body, &res); err != nil {
		return nil, err
	}
	out := []model.Candidate{}
	for _, s := range res.Data {
		c := s.candidate()
		if q.Kind == model.KindEbook && s.Platform == "漫画" {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

func (p *bangumi) Get(ctx context.Context, id string) (*model.Candidate, error) {
	var s bgmSubject
	if err := p.c.getJSON(ctx, "https://api.bgm.tv/v0/subjects/"+url.PathEscape(id), &s); err != nil {
		return nil, err
	}
	c := s.candidate()
	return &c, nil
}

// ---- AniList (comics) ----

type aniList struct{ c *client }

func newAniList(cfg *config.Config) *aniList {
	return &aniList{c: newClient(cfg, "anilist", 700*time.Millisecond)}
}

func (p *aniList) Info() ProviderInfo {
	return ProviderInfo{ID: "anilist", Name: "AniList", Kinds: []model.Kind{model.KindComic}, Languages: []string{}, Configured: true}
}

const aniFields = `id siteUrl title { romaji english native } description(asHtml: false) startDate { year month day }
coverImage { extraLarge large } genres volumes staff(perPage: 4, sort: RELEVANCE) { edges { role node { name { full native } } } }`

type aniMedia struct {
	ID      int    `json:"id"`
	SiteURL string `json:"siteUrl"`
	Title   struct {
		Romaji, English, Native string
	} `json:"title"`
	Description string `json:"description"`
	StartDate   struct {
		Year, Month, Day int
	} `json:"startDate"`
	CoverImage struct {
		ExtraLarge string `json:"extraLarge"`
		Large      string `json:"large"`
	} `json:"coverImage"`
	Genres []string `json:"genres"`
	Staff  struct {
		Edges []struct {
			Role string `json:"role"`
			Node struct {
				Name struct {
					Full, Native string
				} `json:"name"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"staff"`
}

func (m aniMedia) candidate() model.Candidate {
	title := m.Title.Native
	if title == "" {
		title = m.Title.Romaji
	}
	id := strconv.Itoa(m.ID)
	c := model.Candidate{Provider: "anilist", ID: id, Title: title, Description: strPtr(stripTags(m.Description)), URL: strPtr(m.SiteURL),
		Tags: firstN(m.Genres, 8), Authors: []string{}}
	if alt := firstNonEmptyStr(m.Title.English, m.Title.Romaji); alt != "" && alt != title {
		c.Subtitle = strPtr(alt)
	}
	if m.StartDate.Year > 0 {
		d := strconv.Itoa(m.StartDate.Year)
		if m.StartDate.Month > 0 {
			d += fmt.Sprintf("-%02d", m.StartDate.Month)
		}
		c.PublishedDate = &d
	}
	c.CoverURL = strPtr(firstNonEmptyStr(m.CoverImage.ExtraLarge, m.CoverImage.Large))
	for _, e := range m.Staff.Edges {
		if strings.Contains(e.Role, "Story") || strings.Contains(e.Role, "Art") {
			n := firstNonEmptyStr(e.Node.Name.Native, e.Node.Name.Full)
			if n != "" {
				c.Authors = append(c.Authors, n)
			}
		}
	}
	return c
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func (p *aniList) Search(ctx context.Context, q Query) ([]model.Candidate, error) {
	var res struct {
		Data struct {
			Page struct {
				Media []aniMedia `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	body := map[string]any{"query": `query ($s: String) { Page(perPage: 10) { media(search: $s, type: MANGA) { ` + aniFields + ` } } }`, "variables": map[string]any{"s": q.Title}}
	if err := p.c.postJSON(ctx, "https://graphql.anilist.co", body, &res); err != nil {
		return nil, err
	}
	out := []model.Candidate{}
	for _, m := range res.Data.Page.Media {
		out = append(out, m.candidate())
	}
	return out, nil
}

func (p *aniList) Get(ctx context.Context, id string) (*model.Candidate, error) {
	n, err := strconv.Atoi(id)
	if err != nil {
		return nil, err
	}
	var res struct {
		Data struct {
			Media aniMedia `json:"Media"`
		} `json:"data"`
	}
	body := map[string]any{"query": `query ($id: Int) { Media(id: $id, type: MANGA) { ` + aniFields + ` } }`, "variables": map[string]any{"id": n}}
	if err := p.c.postJSON(ctx, "https://graphql.anilist.co", body, &res); err != nil {
		return nil, err
	}
	c := res.Data.Media.candidate()
	return &c, nil
}
