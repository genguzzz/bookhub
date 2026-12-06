package metadata

// Author profiles (docs/DESIGN.md §8 "Index"): Wikidata finds the person (a human, P31 = Q5) and gives birth / death
// (P569 / P570), a photo (P18) and the dated works (P50 author or P170 creator, P577 / P571 dates); Wikipedia (zh,
// simplified variant; else en) gives the description and the bio. Douban's author pages are behind a challenge page
// from servers, so they are not used.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type PersonInfo struct {
	Wikidata    string `json:"wikidata"`
	Description string `json:"description"`
	Bio         string `json:"bio"`
	Born        string `json:"born"`
	Died        string `json:"died"`
	PhotoURL    string `json:"photoUrl"`
	Works       []Work `json:"works"`
}

type Work struct {
	Title string `json:"title"`
	Year  int    `json:"year,omitempty"`
	// Alt is the English title when the shown one is not, so a library copy in English matches the work.
	Alt string `json:"alt,omitempty"`
}

// wikiUA: Wikimedia asks API clients for a descriptive User-Agent.
const wikiUA = "bookhub/0.1 (self-hosted personal library; metadata lookup)"

func (r *Registry) wiki() *client {
	r.wikiOnce.Do(func() {
		r.wikiClient = newClient(r.cfg, "wikidata", time.Second) // faster bursts get HTTP 429
		r.wikiClient.ua = wikiUA
	})
	return r.wikiClient
}

type wdEntity struct {
	ID           string                            `json:"id"`
	Descriptions map[string]struct{ Value string } `json:"descriptions"`
	Sitelinks    map[string]struct{ Title string } `json:"sitelinks"`
	Claims       map[string][]struct {
		Mainsnak struct {
			Datavalue struct {
				Value json.RawMessage `json:"value"`
			} `json:"datavalue"`
		} `json:"mainsnak"`
	} `json:"claims"`
}

func (e *wdEntity) claim(p string) []json.RawMessage {
	out := []json.RawMessage{}
	for _, c := range e.Claims[p] {
		if len(c.Mainsnak.Datavalue.Value) > 0 {
			out = append(out, c.Mainsnak.Datavalue.Value)
		}
	}
	return out
}

func (e *wdEntity) itemIDs(p string) []string {
	out := []string{}
	for _, v := range e.claim(p) {
		var x struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(v, &x) == nil && x.ID != "" {
			out = append(out, x.ID)
		}
	}
	return out
}

// date of a time claim, as precise as Wikidata knows it: YYYY, YYYY-MM or YYYY-MM-DD.
func (e *wdEntity) date(p string) string {
	for _, v := range e.claim(p) {
		var x struct {
			Time      string `json:"time"`
			Precision int    `json:"precision"`
		}
		if json.Unmarshal(v, &x) != nil || len(x.Time) < 11 {
			continue
		}
		t := strings.TrimPrefix(x.Time, "+")
		switch {
		case x.Precision >= 11:
			return t[:10]
		case x.Precision == 10:
			return t[:7]
		default:
			return t[:4]
		}
	}
	return ""
}

func (e *wdEntity) desc() string {
	for _, l := range []string{"zh-cn", "zh-hans", "zh", "en"} {
		if d, ok := e.Descriptions[l]; ok && d.Value != "" {
			return d.Value
		}
	}
	return ""
}

// LookupPerson finds a person by name. found=false (no error) when Wikidata has no human of that name.
func (r *Registry) LookupPerson(ctx context.Context, name string) (*PersonInfo, bool, error) {
	c := r.wiki()
	var s struct {
		Search []struct {
			ID string `json:"id"`
		} `json:"search"`
	}
	q := url.Values{"action": {"wbsearchentities"}, "search": {name}, "language": {"zh"}, "uselang": {"zh-cn"}, "type": {"item"},
		"limit": {"7"}, "format": {"json"}}
	if err := c.getJSON(ctx, "https://www.wikidata.org/w/api.php?"+q.Encode(), &s); err != nil {
		return nil, false, err
	}
	if len(s.Search) == 0 {
		return nil, false, nil
	}
	ids := make([]string, 0, len(s.Search))
	for _, x := range s.Search {
		ids = append(ids, x.ID)
	}
	var got struct {
		Entities map[string]wdEntity `json:"entities"`
	}
	q = url.Values{"action": {"wbgetentities"}, "ids": {strings.Join(ids, "|")}, "props": {"claims|sitelinks|descriptions"},
		"languages": {"zh-cn|zh-hans|zh|en"}, "format": {"json"}}
	if err := c.getJSON(ctx, "https://www.wikidata.org/w/api.php?"+q.Encode(), &got); err != nil {
		return nil, false, err
	}
	// search order is relevance order: the first human wins; among humans one with a creative occupation first
	var pick *wdEntity
	for _, id := range ids {
		e, ok := got.Entities[id]
		if !ok || !contains(e.itemIDs("P31"), "Q5") {
			continue
		}
		if pick == nil {
			ee := e
			pick = &ee
		}
		if len(e.claim("P800")) > 0 || hasCreativeJob(e.itemIDs("P106")) {
			ee := e
			pick = &ee
			break
		}
	}
	if pick == nil {
		return nil, false, nil
	}
	info := &PersonInfo{Wikidata: pick.ID, Description: pick.desc(), Born: pick.date("P569"), Died: pick.date("P570"), Works: []Work{}}
	for _, site := range []string{"zhwiki", "enwiki"} {
		sl, ok := pick.Sitelinks[site]
		if !ok {
			continue
		}
		sum, err := r.wikiSummary(ctx, strings.TrimSuffix(site, "wiki"), sl.Title)
		if err != nil {
			log.Warn("wikipedia summary failed", "wiki", site, "title", sl.Title, "err", err)
			continue
		}
		info.Bio = sum.Extract
		if sum.Description != "" && (site == "zhwiki" || info.Description == "") {
			info.Description = sum.Description
		}
		if sum.Thumbnail.Source != "" {
			info.PhotoURL = sum.Thumbnail.Source
		}
		break
	}
	if info.PhotoURL == "" {
		for _, v := range pick.claim("P18") {
			var file string
			if json.Unmarshal(v, &file) == nil && file != "" {
				info.PhotoURL = "https://commons.wikimedia.org/wiki/Special:FilePath/" + url.PathEscape(file) + "?width=400"
				break
			}
		}
	}
	works, err := r.wikiWorks(ctx, pick.ID)
	if err != nil {
		log.Warn("wikidata works failed", "person", pick.ID, "err", err)
	} else {
		info.Works = works
	}
	return info, true, nil
}

// occupations that write or draw: writer, novelist, poet, author, mangaka, illustrator, screenwriter, essayist, journalist,
// historian, philosopher, comics artist, science writer
var creativeJobs = []string{"Q36180", "Q6625963", "Q49757", "Q482980", "Q191633", "Q644687", "Q28389", "Q11774202", "Q1930187",
	"Q201788", "Q4964182", "Q715301", "Q3745071"}

func hasCreativeJob(ids []string) bool {
	for _, id := range ids {
		if contains(creativeJobs, id) {
			return true
		}
	}
	return false
}

type wikiSum struct {
	Description string `json:"description"`
	Extract     string `json:"extract"`
	Thumbnail   struct {
		Source string `json:"source"`
	} `json:"thumbnail"`
}

func (r *Registry) wikiSummary(ctx context.Context, lang, title string) (*wikiSum, error) {
	u := fmt.Sprintf("https://%s.wikipedia.org/api/rest_v1/page/summary/%s", lang, url.PathEscape(strings.ReplaceAll(title, " ", "_")))
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	req.Header.Set("Accept", "application/json")
	if lang == "zh" {
		req.Header.Set("Accept-Language", "zh-cn") // simplified variant
	}
	b, err := r.wiki().do(ctx, req)
	if err != nil {
		return nil, err
	}
	var s wikiSum
	return &s, json.Unmarshal(b, &s)
}

var (
	qidRE    = regexp.MustCompile(`^Q\d+$`)
	volumeRE = regexp.MustCompile(`(?i)\b(volume|vol\.)\s*\d+|第\s*[0-9一二三四五六七八九十百]+\s*[卷巻冊册]`)
)

func hasCJK(s string) bool {
	for _, r := range s {
		if r >= 0x3040 && r <= 0x9FFF {
			return true
		}
	}
	return false
}

// wikiWorks: works the person wrote (P50) or created (P170), labelled in Chinese where Wikidata has it, oldest
// first; a work Wikidata knows only by its id is left out, and one title appears once (its earliest date).
func (r *Registry) wikiWorks(ctx context.Context, qid string) ([]Work, error) {
	if !qidRE.MatchString(qid) {
		return nil, fmt.Errorf("bad wikidata id %q", qid)
	}
	sparql := `SELECT ?w ?wLabel (MIN(?d) AS ?date) (SAMPLE(?en) AS ?enLabel) WHERE {
  { ?w wdt:P50 wd:` + qid + ` } UNION { ?w wdt:P170 wd:` + qid + ` }
  # written works, literary works and comics; not editions or translations (P629), not photos or paintings
  ?w wdt:P31/wdt:P279* ?type . VALUES ?type { wd:Q47461344 wd:Q7725634 wd:Q1004 wd:Q21198342 wd:Q571 }
  FILTER NOT EXISTS { ?w wdt:P629 ?original }
  OPTIONAL { ?w wdt:P577 ?d } OPTIONAL { ?w wdt:P571 ?d }
  OPTIONAL { ?w rdfs:label ?en FILTER(LANG(?en) = "en") }
  SERVICE wikibase:label { bd:serviceParam wikibase:language "zh-cn,zh-hans,zh,en". ?w rdfs:label ?wLabel }
} GROUP BY ?w ?wLabel LIMIT 300`
	var res struct {
		Results struct {
			Bindings []map[string]struct{ Value string } `json:"bindings"`
		} `json:"results"`
	}
	if err := r.wiki().getJSON(ctx, "https://query.wikidata.org/sparql?"+url.Values{"format": {"json"}, "query": {sparql}}.Encode(), &res); err != nil {
		return nil, err
	}
	// single volumes of a series are filed as works too ("One Piece, Volume 3: …")
	cjk := 0
	for _, b := range res.Results.Bindings {
		if hasCJK(b["wLabel"].Value) {
			cjk++
		}
	}
	// an author whose works are mostly known by Chinese/Japanese titles: an English-only entry is a translation
	dropLatin := cjk*2 > len(res.Results.Bindings)
	best := map[string]Work{}
	for _, b := range res.Results.Bindings {
		title := strings.TrimSpace(b["wLabel"].Value)
		if title == "" || qidRE.MatchString(title) || volumeRE.MatchString(title) || (dropLatin && !hasCJK(title)) {
			continue
		}
		w := Work{Title: title}
		if en := strings.TrimSpace(b["enLabel"].Value); en != "" && en != title {
			w.Alt = en
		}
		if d := b["date"].Value; len(d) >= 4 {
			w.Year, _ = strconv.Atoi(strings.TrimPrefix(d, "+")[:4])
		}
		key := strings.ToLower(title)
		if old, ok := best[key]; !ok || (w.Year > 0 && (old.Year == 0 || w.Year < old.Year)) {
			best[key] = w
		}
	}
	out := make([]Work, 0, len(best))
	for _, w := range best {
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool {
		yi, yj := out[i].Year, out[j].Year
		if yi == 0 {
			yi = 9999
		}
		if yj == 0 {
			yj = 9999
		}
		if yi != yj {
			return yi < yj
		}
		return out[i].Title < out[j].Title
	})
	return out, nil
}

// FetchImage downloads a person photo (Wikimedia) through the wiki client.
func (r *Registry) FetchImage(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	return r.wiki().do(ctx, req)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
