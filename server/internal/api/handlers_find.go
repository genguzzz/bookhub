package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"bookhub/internal/model"
)

// Find downloads (docs/API.md §7): GET /api/sources/{id}/items/{itemId}/find?q= — from an item of any source (in practice a
// recommendation index: Douban Books, Bangumi …) search every enabled, set-up download source of the item's kind in
// parallel and return each source's first page or its error, plus whether the library already has the book. The
// list of sources comes from the registry, so a new download source shows up here without changes.

const findTimeout = 40 * time.Second

type findAuthor struct {
	Name     string `json:"name"`
	PersonID *int64 `json:"personId"`
}

type findGroup struct {
	SourceID   string             `json:"sourceId"`
	SourceName string             `json:"sourceName"`
	Items      []model.SourceItem `json:"items"`
	Total      *int               `json:"total"`
	HasMore    bool               `json:"hasMore"`
	Error      *model.UserError   `json:"error"`
}

type findResult struct {
	Query     string           `json:"query"`
	Queries   []string         `json:"queries"`
	Kind      model.Kind       `json:"kind"`
	InLibrary *model.InLibrary `json:"inLibrary"`
	InStore   *model.InStore   `json:"inStore"`
	Authors   []findAuthor     `json:"authors"`
	Groups    []findGroup      `json:"groups"`
}

var (
	findBracketRE = regexp.MustCompile(`[（(【\[《〈][^）)】\]》〉]*[）)】\]》〉]`)
	findSpaceRE   = regexp.MustCompile(`\s+`)
)

// cleanTitle drops edition notes in brackets ("(Commemorative edition)", "(3-volume set)", "[US]", in Chinese) that download sites rarely carry.
func cleanTitle(s string) string {
	out := strings.TrimSpace(findSpaceRE.ReplaceAllString(findBracketRE.ReplaceAllString(s, " "), " "))
	if out == "" {
		return strings.TrimSpace(s)
	}
	return out
}

// findQueries: the default query first (ebooks: title + first author, comics: title), then other useful ones.
func findQueries(d *model.SourceDetail) []string {
	title := cleanTitle(d.Title)
	var out []string
	add := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" || len([]rune(q)) > 120 {
			return
		}
		for _, x := range out {
			if x == q {
				return
			}
		}
		out = append(out, q)
	}
	author := ""
	if len(d.Authors) > 0 {
		author = cleanTitle(d.Authors[0])
	}
	if d.Kind == model.KindEbook && author != "" {
		add(title + " " + author)
	}
	add(title)
	for _, t := range d.AltTitles {
		if len(out) >= 6 {
			break
		}
		add(cleanTitle(t))
	}
	if d.ISBN != "" && d.Kind == model.KindEbook {
		add(d.ISBN)
	}
	return out
}

func (s *Server) sourceItemFind(r *http.Request) (any, error) {
	_, info, err := s.source(r)
	if err != nil {
		return nil, err
	}
	d, err := s.Sources.Detail(r.Context(), info.ID, chi.URLParam(r, "itemId"))
	if err != nil {
		return nil, sourceErr(err)
	}
	res := findResult{Queries: findQueries(d), Kind: d.Kind, Authors: []findAuthor{}, Groups: []findGroup{}}
	res.Query = strings.TrimSpace(r.URL.Query().Get("q"))
	if res.Query == "" && len(res.Queries) > 0 {
		res.Query = res.Queries[0]
	}
	if res.Query == "" {
		return nil, model.Errorf(model.CodeBadRequest, "没有可以搜索的书名")
	}

	// already on the server: the item's own match (source link / MD5 / ISBN), else ISBN or title + author; in the
	// caller's library (inLibrary) or not (inStore)
	items := []model.SourceItem{d.SourceItem}
	s.fillInLibrary(r, items)
	res.InLibrary, res.InStore = items[0].InLibrary, items[0].InStore
	if res.InLibrary == nil && res.InStore == nil {
		res.InLibrary, res.InStore = s.Library.SplitMatch(r.Context(), uid(r),
			s.Library.MatchItem(r.Context(), d.Kind, d.ISBN, append([]string{d.Title}, d.AltTitles...), d.Authors))
	}
	persons := s.Library.PersonIDs(r.Context(), uid(r), d.Authors)
	for _, a := range d.Authors {
		fa := findAuthor{Name: a}
		if id, ok := persons[a]; ok {
			fa.PersonID = &id
		}
		res.Authors = append(res.Authors, fa)
	}

	// every enabled download source of the kind that can search and is set up, in registry order
	var targets []model.SourceInfo
	for _, si := range s.Sources.List(r.Context()) {
		if si.ID == info.ID || si.Kind != d.Kind || !si.Enabled || si.Caps.Index || !si.Caps.Search || !si.Caps.Download {
			continue
		}
		if si.Status.State == model.SourceNeedsSetup || si.Status.State == model.SourceDisabled {
			continue
		}
		targets = append(targets, si)
	}
	res.Groups = make([]findGroup, len(targets))
	ctx, cancel := context.WithTimeout(r.Context(), findTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for i, si := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g := findGroup{SourceID: si.ID, SourceName: si.Name, Items: []model.SourceItem{}}
			p, err := s.Sources.Search(ctx, si.ID, model.Query{Q: res.Query, Page: 1, Filters: map[string][]string{}})
			if err != nil {
				g.Error = model.AsUserError(sourceErr(err))
				log.Warn("find: source failed", "source", si.ID, "q", res.Query, "code", g.Error.Code, "err", err)
			} else {
				s.fillInLibrary(r, p.Items)
				g.Total, g.HasMore = p.Total, p.HasMore
				if p.Items != nil {
					g.Items = p.Items
				}
			}
			res.Groups[i] = g
		}()
	}
	wg.Wait()
	return res, nil
}
