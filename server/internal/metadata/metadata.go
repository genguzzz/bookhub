// Package metadata: metadata providers behind one registry (docs/DESIGN.md §8). Each provider
// failure is reported per provider (ProviderResult.Error); nothing falls through silently.
package metadata

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
)

var log = logx.Logger("metadata")

type Query struct {
	Title    string
	Author   string
	ISBN     string
	Kind     model.Kind
	Language string // "zh", "en", …; picks the provider order
}

func (q Query) key() string {
	h := sha1.Sum([]byte(strings.Join([]string{q.Title, q.Author, q.ISBN, string(q.Kind)}, "\x00")))
	return hex.EncodeToString(h[:8])
}

type ProviderInfo struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Kinds      []model.Kind `json:"kinds"`
	Languages  []string     `json:"languages"` // empty = any; listed languages put the provider first
	NeedsKey   bool         `json:"needsKey"`
	Configured bool         `json:"configured"`
}

type Provider interface {
	Info() ProviderInfo
	Search(ctx context.Context, q Query) ([]model.Candidate, error)
	Get(ctx context.Context, id string) (*model.Candidate, error)
}

// Registry is the only list of providers, in default priority order:
// zh books: douban, googlebooks, openlibrary · other books: openlibrary, googlebooks ·
// comics: bangumi, anilist. (Embedded OPF / ComicInfo come from the format registry.)
type Registry struct {
	cfg       *config.Config
	db        *sql.DB // metadata_cache
	providers []Provider

	wikiOnce   sync.Once
	wikiClient *client // Wikidata / Wikipedia (people.go)
}

func NewRegistry(cfg *config.Config, db *sql.DB) *Registry {
	return &Registry{cfg: cfg, db: db, providers: []Provider{
		newDouban(cfg),
		newOpenLibrary(cfg),
		newGoogleBooks(cfg),
		newBangumi(cfg),
		newAniList(cfg),
	}}
}

func (r *Registry) List() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, p.Info())
	}
	return out
}

func (r *Registry) provider(id string) Provider {
	for _, p := range r.providers {
		if p.Info().ID == id {
			return p
		}
	}
	return nil
}

func hasKind(ks []model.Kind, k model.Kind) bool {
	for _, x := range ks {
		if x == k {
			return true
		}
	}
	return false
}

func hasLang(ls []string, l string) bool {
	for _, x := range ls {
		if x == l {
			return true
		}
	}
	return false
}

// pick returns the providers for a query: the requested ids, or every configured provider of the
// kind whose languages are open or match (language-specific ones first).
func (r *Registry) pick(q Query, ids []string) []Provider {
	var out []Provider
	if len(ids) > 0 {
		for _, id := range ids {
			if p := r.provider(id); p != nil {
				out = append(out, p)
			}
		}
		return out
	}
	for _, p := range r.providers {
		inf := p.Info()
		if !hasKind(inf.Kinds, q.Kind) || !inf.Configured {
			continue
		}
		if len(inf.Languages) > 0 && !hasLang(inf.Languages, q.Language) {
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return len(out[i].Info().Languages) > 0 && len(out[j].Info().Languages) == 0
	})
	return out
}

// Search asks the providers for q (all suitable ones when ids is empty) in parallel and returns one
// result per provider, each with its own error.
func (r *Registry) Search(ctx context.Context, q Query, ids []string) []model.ProviderResult {
	ps := r.pick(q, ids)
	out := make([]model.ProviderResult, len(ps))
	var wg sync.WaitGroup
	for i, p := range ps {
		wg.Add(1)
		go func(i int, p Provider) {
			defer wg.Done()
			inf := p.Info()
			res := model.ProviderResult{Provider: inf.ID, ProviderName: inf.Name, Candidates: []model.Candidate{}}
			cands, err := r.search(ctx, p, q)
			if err != nil {
				msg := inf.Name + "：未能获取（" + shortErr(err) + "）"
				res.Error = &msg
				log.Warn("provider search failed", "provider", inf.ID, "title", q.Title, "err", err)
			} else {
				res.OK = true
				for i := range cands {
					cands[i].Score = score(q, &cands[i])
					if cands[i].Tags == nil {
						cands[i].Tags = []string{}
					}
					if cands[i].Authors == nil {
						cands[i].Authors = []string{}
					}
				}
				sort.SliceStable(cands, func(a, b int) bool { return cands[a].Score > cands[b].Score })
				res.Candidates = cands
			}
			out[i] = res
		}(i, p)
	}
	wg.Wait()
	return out
}

func shortErr(err error) string {
	var he *httpError
	if errors.As(err, &he) {
		return fmt.Sprintf("%d", he.status)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "超时"
	}
	s := err.Error()
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

func (r *Registry) search(ctx context.Context, p Provider, q Query) ([]model.Candidate, error) {
	id := p.Info().ID
	var cached []model.Candidate
	if r.cacheGet(ctx, id, "s:"+q.key(), 24*time.Hour, &cached) {
		return cached, nil
	}
	cands, err := p.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	r.cachePut(ctx, id, "s:"+q.key(), cands)
	for _, c := range cands {
		r.cachePut(ctx, id, "c:"+c.ID, c)
	}
	return cands, nil
}

// Get returns a candidate with full details (providers fetch details the search lacks).
func (r *Registry) Get(ctx context.Context, providerID, id string) (*model.Candidate, error) {
	p := r.provider(providerID)
	if p == nil {
		return nil, model.Errorf(model.CodeBadRequest, "没有这个元数据来源：%s", providerID)
	}
	var c model.Candidate
	if r.cacheGet(ctx, providerID, "d2:"+id, 30*24*time.Hour, &c) {
		return &c, nil
	}
	got, err := p.Get(ctx, id)
	if err != nil {
		return nil, model.Errorf(model.CodeSourceError, "%s：未能获取详情（%s）", p.Info().Name, shortErr(err)).WithAction(model.ActionRetry, "重试").Wrap(err)
	}
	// keep fields only the search result had
	var base model.Candidate
	if r.cacheGet(ctx, providerID, "c:"+id, 30*24*time.Hour, &base) {
		mergeCandidate(got, &base)
	}
	r.cachePut(ctx, providerID, "d2:"+id, got)
	return got, nil
}

func mergeCandidate(dst, src *model.Candidate) {
	if dst.Title == "" {
		dst.Title = src.Title
	}
	if len(dst.Authors) == 0 {
		dst.Authors = src.Authors
	}
	for _, f := range []struct{ d, s **string }{{&dst.Subtitle, &src.Subtitle}, {&dst.Publisher, &src.Publisher}, {&dst.PublishedDate, &src.PublishedDate},
		{&dst.ISBN, &src.ISBN}, {&dst.Description, &src.Description}, {&dst.CoverURL, &src.CoverURL}, {&dst.Language, &src.Language}, {&dst.URL, &src.URL}} {
		if *f.d == nil {
			*f.d = *f.s
		}
	}
	if dst.Series == nil {
		dst.Series = src.Series
	}
	if len(dst.Tags) == 0 {
		dst.Tags = src.Tags
	}
	if dst.Rating == nil {
		dst.Rating = src.Rating
	}
}

func (r *Registry) cacheGet(ctx context.Context, provider, key string, ttl time.Duration, dst any) bool {
	var v string
	var at int64
	if r.db.QueryRowContext(ctx, `SELECT value, fetched_at FROM metadata_cache WHERE provider = ? AND key = ?`, provider, key).Scan(&v, &at) != nil {
		return false
	}
	if time.Since(time.Unix(at, 0)) > ttl {
		return false
	}
	return json.Unmarshal([]byte(v), dst) == nil
}

func (r *Registry) cachePut(ctx context.Context, provider, key string, v any) {
	b, _ := json.Marshal(v)
	r.db.ExecContext(ctx, `INSERT INTO metadata_cache (provider, key, value, fetched_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (provider, key) DO UPDATE SET value = excluded.value, fetched_at = excluded.fetched_at`, provider, key, string(b), time.Now().Unix())
}

// ---- shared HTTP ----

type httpError struct {
	status int
	url    string
}

func (e *httpError) Error() string { return fmt.Sprintf("HTTP %d from %s", e.status, e.url) }

// client is the outbound HTTP client of one provider (proxy per provider id, rate limit).
type client struct {
	id       string
	hc       *http.Client
	ua       string
	mu       sync.Mutex
	interval time.Duration
	last     time.Time
}

func newClient(cfg *config.Config, id string, interval time.Duration) *client {
	return &client{id: id, interval: interval, ua: "bookhub/0.1 (personal library server)",
		hc: &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: cfg.ProxyFunc(id), ForceAttemptHTTP2: true}}}
}

func (c *client) do(ctx context.Context, req *http.Request) ([]byte, error) {
	if c.interval > 0 {
		c.mu.Lock()
		if wait := c.interval - time.Since(c.last); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				c.mu.Unlock()
				return nil, ctx.Err()
			}
		}
		c.last = time.Now()
		c.mu.Unlock()
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", c.ua)
	}
	resp, err := c.hc.Do(req.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, &httpError{status: resp.StatusCode, url: req.URL.Host + req.URL.Path}
	}
	return body, nil
}

func (c *client) getJSON(ctx context.Context, u string, dst any) error {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	b, err := c.do(ctx, req)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func (c *client) postJSON(ctx context.Context, u string, body any, dst any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, u, strings.NewReader(string(b)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	out, err := c.do(ctx, req)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, dst)
}

// ---- scoring ----

func normalize(s string) []rune {
	var out []rune
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out = append(out, r)
		}
	}
	return out
}

func bigrams(r []rune) map[string]bool {
	m := map[string]bool{}
	if len(r) == 1 {
		m[string(r)] = true
	}
	for i := 0; i+1 < len(r); i++ {
		m[string(r[i:i+2])] = true
	}
	return m
}

func similarity(a, b string) float64 {
	ra, rb := normalize(a), normalize(b)
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	if string(ra) == string(rb) {
		return 1
	}
	ba, bb := bigrams(ra), bigrams(rb)
	inter := 0
	for k := range ba {
		if bb[k] {
			inter++
		}
	}
	return float64(2*inter) / float64(len(ba)+len(bb))
}

// score is a 0..1 match confidence: ISBN equality, else title similarity with an author bonus.
func score(q Query, c *model.Candidate) float64 {
	if q.ISBN != "" && c.ISBN != nil && *c.ISBN == q.ISBN {
		return 1
	}
	s := similarity(q.Title, c.Title)
	if c.Subtitle != nil {
		s = max(s, similarity(q.Title, c.Title+*c.Subtitle))
	}
	if q.Author != "" && len(c.Authors) > 0 {
		best := 0.0
		for _, a := range c.Authors {
			best = max(best, similarity(q.Author, a))
		}
		s = s*0.75 + best*0.25
	}
	if s > 1 {
		s = 1
	}
	return float64(int(s*100)) / 100
}

func strPtr(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}
