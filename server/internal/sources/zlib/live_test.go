//go:build live

package zlib

// Live check against the real site: go test -tags live -run Live ./internal/sources/zlib/
// Needs ZLIB_ENV_FILE (and the proxy env when the host needs one); state goes to
// $BOOKHUB_LIVE_DIR (default /tmp/bookhub-live/zlib). ZLIB_LIVE_DOWNLOAD=1 also downloads one file
// (counts against the account's daily limit).

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"bookhub/internal/config"
	"bookhub/internal/logx"
	"bookhub/internal/model"
)

func TestLive(t *testing.T) {
	logx.Setup("debug")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("BOOKHUB_LIVE_DIR")
	if dir == "" {
		dir = "/tmp/bookhub-live/zlib"
	}
	s, err := New(Deps{Config: cfg, Dir: dir, Log: logx.Logger("zlib")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	t.Logf("status before: %s %v", s.Status(ctx).State, s.Status(ctx).Details)
	q := os.Getenv("ZLIB_LIVE_Q")
	if q == "" {
		q = "三体"
	}
	page, err := s.Search(ctx, model.Query{Q: q, Page: 1, Filters: map[string][]string{"extensions": {"epub"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("search %q: %d items, hasMore=%v", q, len(page.Items), page.HasMore)
	if len(page.Items) == 0 {
		t.Fatal("no results")
	}
	for _, it := range page.Items[:min(3, len(page.Items))] {
		t.Logf("  %s | %s | %v | %v", it.ID, it.Title, it.Authors, it.Formats)
	}
	// smallest item for the download check
	pick := page.Items[0]
	for _, it := range page.Items {
		if it.Size != nil && (pick.Size == nil || *it.Size < *pick.Size) {
			pick = it
		}
	}
	d, err := s.Detail(ctx, pick.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("detail: %s | isbn=%s | variants=%+v | extra=%d", d.Title, d.ISBN, d.Variants, len(d.Extra))
	if os.Getenv("ZLIB_LIVE_DOWNLOAD") != "1" || len(d.Variants) == 0 {
		t.Logf("status after: %s %v", s.Status(ctx).State, s.Status(ctx).Details)
		return
	}
	dl, err := s.Fetch(ctx, d.ID, d.Variants[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	rc, total, err := dl.Open(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.Create(dir + "/download.bin")
	n, err := io.Copy(f, rc)
	rc.Close()
	f.Close()
	t.Logf("download %s format=%s total=%d got=%d err=%v", dl.Filename, dl.Format, total, n, err)
	if total > 1<<16 {
		rc, t2, err := dl.Open(ctx, total-1000)
		if err != nil {
			t.Fatalf("resume: %v", err)
		}
		m, _ := io.Copy(io.Discard, rc)
		rc.Close()
		t.Logf("resume from %d: total=%d got=%d", total-1000, t2, m)
	}
	t.Logf("status after: %s %v", s.Status(ctx).State, s.Status(ctx).Details)
}
