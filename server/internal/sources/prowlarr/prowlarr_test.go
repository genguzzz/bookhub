package prowlarr

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"bookhub/internal/config"
	"bookhub/internal/model"
)

// benc encodes strings, ints, lists and maps (keys sorted) for test .torrent files.
func benc(v any) string {
	switch x := v.(type) {
	case string:
		return strconv.Itoa(len(x)) + ":" + x
	case int:
		return "i" + strconv.Itoa(x) + "e"
	case []any:
		s := "l"
		for _, e := range x {
			s += benc(e)
		}
		return s + "e"
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		s := "d"
		for _, k := range keys {
			s += benc(k) + benc(x[k])
		}
		return s + "e"
	}
	panic(fmt.Sprintf("benc %T", v))
}

func testTorrent() (data []byte, hash string) {
	info := map[string]any{"name": "Asimov Collection", "piece length": 16384, "pieces": strings.Repeat("x", 20), "files": []any{
		map[string]any{"length": 1000, "path": []any{"Foundation.epub"}},
		map[string]any{"length": 2000, "path": []any{"sub", "I, Robot.pdf"}},
		map[string]any{"length": 10, "path": []any{"Torrent downloaded from x.txt"}},
		map[string]any{"length": 5, "path": []any{".pad", "0"}, "attr": "p"},
	}}
	sum := sha1.Sum([]byte(benc(info)))
	return []byte(benc(map[string]any{"announce": "http://t/a", "info": info})), hex.EncodeToString(sum[:])
}

func TestParseTorrent(t *testing.T) {
	data, hash := testTorrent()
	tf, err := ParseTorrent(data)
	if err != nil {
		t.Fatal(err)
	}
	if tf.InfoHash != hash || tf.Name != "Asimov Collection" || len(tf.Files) != 3 || tf.Files[1].Path != "Asimov Collection/sub/I, Robot.pdf" || tf.Files[1].Size != 2000 {
		t.Fatalf("parsed: %+v", tf)
	}
	single := benc(map[string]any{"info": map[string]any{"name": "a.epub", "length": 7, "piece length": 1, "pieces": ""}})
	if tf, err := ParseTorrent([]byte(single)); err != nil || len(tf.Files) != 1 || tf.Files[0].Path != "a.epub" {
		t.Fatalf("single: %+v %v", tf, err)
	}
	for _, bad := range []string{"", "d", "le", "d4:infoi1ee", "d4:info" + strings.Repeat("l", 100)} {
		if _, err := ParseTorrent([]byte(bad)); err == nil {
			t.Fatalf("%q must fail", bad)
		}
	}
}

func TestHashes(t *testing.T) {
	if h := MagnetHash("magnet:?xt=urn:btih:K2GKJKIZTQXL5R7ME6V3P74UJBFBGAWO&dn=x"); h != "568ca4a9199c2ebec7ec27abb7ff94484a1302ce" {
		t.Fatalf("base32: %s", h)
	}
	if h := MagnetHash("magnet:?xt=urn:btih:389F70745F9CB0F5CAAFC2D78FD30929686A8222"); h != "389f70745f9cb0f5caafc2d78fd30929686a8222" {
		t.Fatalf("hex: %s", h)
	}
}

func TestRanking(t *testing.T) {
	if r := relevance("进击的巨人", "[x] 進擊的巨人 第01-34卷"); r < 0.5 {
		t.Fatalf("traditional title must stay: %v", r)
	}
	if r := relevance("三体", "Dungeon Crawler Carl EPUB"); r != 0 {
		t.Fatalf("unrelated: %v", r)
	}
	if classify("Tintin [CBZ]", []int{7020}) != model.KindComic || classify("Dune EPUB", []int{7020}) != model.KindEbook ||
		classify("Hikaru no Go", []int{7030}) != model.KindComic || classify("One Piece 1200", []int{7000}) != "" {
		t.Fatal("classify")
	}
	if v := VolumeNumber("进击的巨人 第12卷"); v == nil || *v != 12 {
		t.Fatalf("vol: %v", v)
	}
	if v := VolumeNumber("Berserk v05 (Digital)"); v == nil || *v != 5 {
		t.Fatalf("vol v05: %v", v)
	}
}

type fakeProwlarr struct {
	*httptest.Server
	searches int
}

const key = "k-123"

func newFake(t *testing.T) *fakeProwlarr {
	data, _ := testTorrent()
	f := &fakeProwlarr{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != key && r.URL.Query().Get("apikey") != key {
			w.WriteHeader(401)
			return
		}
		base := "http://" + r.Host
		switch {
		case r.URL.Path == "/api/v1/indexer":
			json.NewEncoder(w).Encode([]map[string]any{
				{"id": 1, "name": "TPB (API Added)", "enable": true, "protocol": "torrent", "capabilities": map[string]any{"categories": []map[string]any{{"id": 7000, "subCategories": []map[string]any{{"id": 7020}}}}}},
				{"id": 2, "name": "dmhy", "enable": true, "protocol": "torrent", "capabilities": map[string]any{"categories": []map[string]any{{"id": 2000, "subCategories": []map[string]any{{"id": 7030}}}}}},
				{"id": 3, "name": "Movies", "enable": true, "protocol": "torrent", "capabilities": map[string]any{"categories": []map[string]any{{"id": 2000}}}},
				{"id": 4, "name": "Off", "enable": false, "protocol": "torrent", "capabilities": map[string]any{"categories": []map[string]any{{"id": 7000}}}},
			})
		case r.URL.Path == "/api/v1/search":
			f.searches++
			q := r.URL.Query()
			if len(q["categories"]) != 3 {
				t.Errorf("categories: %v", q["categories"])
			}
			var out []map[string]any
			switch q.Get("indexerIds") {
			case "1":
				out = []map[string]any{
					{"guid": "magnet:?xt=urn:btih:389F70745F9CB0F5CAAFC2D78FD30929686A8222&dn=x", "title": "Asimov Foundation EPUB", "size": 1 << 20, "seeders": 50, "leechers": 2,
						"indexer": "TPB (API Added)", "indexerId": 1, "publishDate": "2020-01-02T00:00:00Z", "infoHash": "389F70745F9CB0F5CAAFC2D78FD30929686A8222",
						"magnetUrl": base + "/1/download?apikey=" + key + "&link=abc", "categories": []map[string]any{{"id": 7020}}},
					{"guid": "magnet:?xt=urn:btih:1111111111111111111111111111111111111111", "title": "Some Unrelated Top Book", "size": 1000, "seeders": 900,
						"indexer": "TPB (API Added)", "indexerId": 1, "categories": []map[string]any{{"id": 7020}}},
					{"guid": "magnet:?xt=urn:btih:4444444444444444444444444444444444444444", "title": "Asimov Foundation [Audiobook] MP3", "size": 1 << 28, "seeders": 99,
						"indexer": "TPB (API Added)", "indexerId": 1, "categories": []map[string]any{{"id": 7020}}},
					{"guid": "magnet:?xt=urn:btih:2222222222222222222222222222222222222222", "title": "Asimov Complete DVD ISO", "size": 8 << 30, "seeders": 60,
						"indexer": "TPB (API Added)", "indexerId": 1, "categories": []map[string]any{{"id": 7020}}},
				}
			case "2":
				out = []map[string]any{
					{"guid": "https://dmhy/view/1", "title": "Asimov Collection", "size": 3010, "seeders": 5, "indexer": "dmhy", "indexerId": 2,
						"downloadUrl": base + "/2/download?apikey=" + key + "&link=torrent", "categories": []map[string]any{{"id": 7000}}},
					{"guid": "https://dmhy/view/2", "title": "Asimov 漫画 第01-03卷", "size": 5000, "seeders": 8, "indexer": "dmhy", "indexerId": 2,
						"magnetUrl": base + "/2/download?apikey=" + key + "&link=magnet", "categories": []map[string]any{{"id": 7030}}},
				}
			default:
				t.Errorf("unexpected indexer %s", q.Get("indexerIds"))
			}
			json.NewEncoder(w).Encode(out)
		case r.URL.Path == "/2/download" && r.URL.Query().Get("link") == "torrent":
			w.Header().Set("Content-Type", "application/x-bittorrent")
			w.Write(data)
		case r.URL.Path == "/2/download" && r.URL.Query().Get("link") == "magnet":
			http.Redirect(w, r, "magnet:?xt=urn:btih:3333333333333333333333333333333333333333&dn=c", http.StatusMovedPermanently)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

type memStore map[string][]byte

func (m memStore) Get(_ context.Context, src, k string, dst any) (bool, error) {
	b, ok := m[src+"/"+k]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(b, dst)
}
func (m memStore) Put(_ context.Context, src, k string, v any) error {
	b, _ := json.Marshal(v)
	m[src+"/"+k] = b
	return nil
}
func (m memStore) Delete(_ context.Context, src, k string) error { delete(m, src+"/"+k); return nil }

func TestSearchDetailTorrent(t *testing.T) {
	f := newFake(t)
	keyFile := filepath.Join(t.TempDir(), "config.xml")
	os.WriteFile(keyFile, []byte("<Config>\n  <ApiKey>"+key+"</ApiKey>\n</Config>"), 0o600)
	cfg := &config.Config{ProwlarrURL: f.URL, ProwlarrAPIKeyFile: keyFile}
	store := memStore{}
	b := ForConfig(Deps{Config: cfg, Store: store})
	if ForConfig(Deps{Config: cfg}) != b {
		t.Fatal("one backend per config")
	}
	eb, cm := b.Source(model.KindEbook), b.Source(model.KindComic)
	ctx := context.Background()

	page, err := eb.Search(ctx, model.Query{Q: "asimov", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, it := range page.Items {
		titles = append(titles, it.Title)
	}
	// unrelated top-list answer dropped, the DVD image ranked below despite more seeders
	if strings.Join(titles, "|") != "Asimov Foundation EPUB|Asimov Collection|Asimov Complete DVD ISO" {
		t.Fatalf("ebook results: %v", titles)
	}
	top := page.Items[0]
	if top.ID != "389f70745f9cb0f5caafc2d78fd30929686a8222" || top.Torrent == nil || top.Torrent.Seeders != 50 || top.Torrent.Indexer != "TPB" ||
		len(top.Formats) != 1 || top.Formats[0] != "epub" || *top.Size != 1<<20 {
		t.Fatalf("item: %+v %+v", top, top.Torrent)
	}
	cpage, err := cm.Search(ctx, model.Query{Q: "asimov", Page: 1})
	if err != nil || len(cpage.Items) != 2 || cpage.Items[0].Kind != model.KindComic || cpage.Items[1].Title != "Asimov Collection" { // 7000 only: listed by both
		t.Fatalf("comic results: %+v %v", cpage, err)
	}
	if f.searches != 2 {
		t.Fatalf("both kinds must share one search per indexer: %d", f.searches)
	}

	// magnet in the result: no request, no file list, one "all" variant
	d, err := eb.Detail(ctx, top.ID)
	if err != nil || len(d.Variants) != 1 || d.Variants[0].ID != "all" || d.Variants[0].Format != "epub" {
		t.Fatalf("magnet detail: %+v %v", d, err)
	}
	tor, err := eb.Torrent(ctx, top.ID)
	if err != nil || tor.InfoHash != top.ID || !strings.HasPrefix(tor.Magnet, "magnet:") || tor.File != nil {
		t.Fatalf("magnet torrent: %+v %v", tor, err)
	}

	// a .torrent through Prowlarr: file list → variants for the book files only
	coll := page.Items[1]
	d, err = eb.Detail(ctx, coll.ID)
	if err != nil {
		t.Fatal(err)
	}
	var vids []string
	for _, v := range d.Variants {
		vids = append(vids, v.ID+":"+v.Format)
	}
	if strings.Join(vids, ",") != "all:epub,f0:epub,f1:pdf" || *d.Variants[0].Size != 3000 {
		t.Fatalf("variants: %v", vids)
	}
	_, hash := testTorrent()
	tor, err = eb.Torrent(ctx, coll.ID)
	if err != nil || tor.InfoHash != hash || len(tor.File) == 0 || tor.Magnet != "" {
		t.Fatalf("file torrent: %v %v", tor, err)
	}

	// a magnet behind a Prowlarr redirect; the comic detail lists one "all" chapter
	cd, err := cm.Detail(ctx, cpage.Items[0].ID)
	if err != nil || len(cd.Chapters) != 1 || cd.Chapters[0].ID != "all" {
		t.Fatalf("comic detail: %+v %v", cd, err)
	}
	tor, err = cm.Torrent(ctx, cpage.Items[0].ID)
	if err != nil || tor.InfoHash != "3333333333333333333333333333333333333333" {
		t.Fatalf("redirect magnet: %+v %v", tor, err)
	}

	// after a restart the record comes from the store (saved when the detail was opened)
	b2 := &Backend{d: b.d, client: b.client, raw: b.raw, indexers: b.indexers, searches: b.searches, torrents: b.torrents, seen: map[string]seenRecord{}}
	if _, err := b2.Source(model.KindEbook).Torrent(ctx, top.ID); err != nil {
		t.Fatalf("stored record: %v", err)
	}
	if _, err := b2.Source(model.KindEbook).Detail(ctx, "ffff"); err == nil {
		t.Fatal("unknown id must fail")
	}
	// the stored record carries no API key
	for k, v := range store {
		if strings.Contains(string(v), key) {
			t.Fatalf("API key stored in %s", k)
		}
	}
}

func TestNotConfigured(t *testing.T) {
	s := ForConfig(Deps{Config: &config.Config{}}).Source(model.KindEbook)
	if st := s.Status(context.Background()); st.State != model.SourceNeedsSetup {
		t.Fatalf("status: %+v", st)
	}
	if _, err := s.Search(context.Background(), model.Query{Q: "x"}); err == nil {
		t.Fatal("search must fail")
	}
}
