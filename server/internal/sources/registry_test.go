package sources

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
)

// memStore is an in-memory model.SourceStore for tests.
type memStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

func newMemStore() *memStore { return &memStore{m: map[string][]byte{}} }

func (s *memStore) Get(ctx context.Context, id, key string, dst any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.m[id+"/"+key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(b, dst)
}

func (s *memStore) Put(ctx context.Context, id, key string, v any) error {
	b, err := json.Marshal(v)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[id+"/"+key] = b
	return err
}

func (s *memStore) Delete(ctx context.Context, id, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, id+"/"+key)
	return nil
}

func testRegistry(t *testing.T, store model.SourceStore) *Registry {
	cfg := &config.Config{DataDir: t.TempDir(), SourceProxy: map[string]string{}}
	return New(Deps{Config: cfg, Store: store, Log: logx.Logger("test")})
}

func TestRegistryListAndEnabled(t *testing.T) {
	store := newMemStore()
	r := testRegistry(t, store)
	ctx := context.Background()
	list := r.List(ctx)
	want := []string{"zlib", "annas", "libgen", "mangadex", "baozi", "opds", "prowlarr", "prowlarr-comic", "douban", "weread", "openlibrary", "bangumi", "anilist"}
	if len(list) != len(want) {
		t.Fatalf("got %d sources", len(list))
	}
	for i, inf := range list {
		if inf.ID != want[i] || !inf.Enabled || inf.Filters == nil || inf.Hosts == nil || inf.Status.Details == nil || inf.Status.Actions == nil {
			t.Errorf("source %d = %+v", i, inf)
		}
	}
	if err := r.SetEnabled(ctx, "annas", false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Search(ctx, "annas", model.Query{Q: "x"}); err == nil {
		t.Error("disabled source searched")
	}
	// persisted across a restart
	r2 := testRegistry(t, store)
	if inf, _ := r2.Info(ctx, "annas"); inf.Enabled || inf.Status.State != model.SourceDisabled {
		t.Errorf("enabled flag not persisted: %+v", inf)
	}
	if _, err := r.Search(ctx, "nope", model.Query{Q: "x"}); err == nil {
		t.Error("unknown source accepted")
	}
}

// Recommendation indexes declare Caps.Index, never Download, and have no fetcher (docs/SOURCES.md "Indexes").
func TestIndexSources(t *testing.T) {
	r := testRegistry(t, newMemStore())
	n := 0
	for _, inf := range r.List(context.Background()) {
		s, _ := r.Get(inf.ID)
		_, ebook := s.(model.EbookFetcher)
		_, comic := s.(model.ComicFetcher)
		_, torrent := s.(model.TorrentFetcher)
		if inf.Caps.Index {
			n++
			if inf.Caps.Download || ebook || comic || !inf.Caps.Explore || !inf.Caps.Search {
				t.Errorf("index source %s: caps %+v fetcher %v/%v", inf.ID, inf.Caps, ebook, comic)
			}
		} else if inf.Caps.Download && !ebook && !comic && !torrent {
			t.Errorf("download source %s has no fetcher", inf.ID)
		}
	}
	if n != 5 {
		t.Errorf("%d index sources", n)
	}
}

func TestPageRefs(t *testing.T) {
	store := newMemStore()
	r := testRegistry(t, store)
	p := model.PageRef{Index: 3, Ref: "chapter/data/hash/x.png"}
	ref := r.EncodePageRef("mangadex", p)
	if !safe(ref) {
		t.Fatalf("ref not URL-safe: %q", ref)
	}
	got, err := r.DecodePageRef("mangadex", ref)
	if err != nil || got != p {
		t.Fatalf("decode = %+v %v", got, err)
	}
	if _, err := r.DecodePageRef("baozi", ref); err == nil {
		t.Error("ref accepted for another source")
	}
	if _, err := r.DecodePageRef("mangadex", ref[:len(ref)-2]+"AA"); err == nil {
		t.Error("tampered ref accepted")
	}
	// same key after restart
	r2 := testRegistry(t, store)
	if _, err := r2.DecodePageRef("mangadex", ref); err != nil {
		t.Errorf("key not persisted: %v", err)
	}
}

func safe(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~') {
			return false
		}
	}
	return true
}
