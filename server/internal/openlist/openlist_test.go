package openlist_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bookhub/internal/openlist"
	"bookhub/internal/openlist/openlisttest"
)

func TestClient(t *testing.T) {
	fake := openlisttest.New(t.TempDir())
	defer fake.Close()
	tokFile := filepath.Join(t.TempDir(), "openlist.env")
	os.WriteFile(tokFile, []byte("# token\nOPENLIST_TOKEN="+openlisttest.Token+"\n"), 0o600)
	c := openlist.New(openlist.Options{URL: fake.URL, PublicURL: "https://files.example.com/", TokenFile: tokFile})
	ctx := context.Background()

	if err := c.Mkdir(ctx, "/115/书库/新 书"); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "a.epub")
	os.WriteFile(src, []byte("0123456789"), 0o644)
	if err := c.Put(ctx, src, "/115/书库/新 书/a b.epub"); err != nil {
		t.Fatal(err)
	}
	ents, err := c.List(ctx, "/115/书库/新 书", true)
	if err != nil || len(ents) != 1 || ents[0].Name != "a b.epub" || ents[0].Size != 10 || ents[0].IsDir {
		t.Fatalf("list: %v %+v", err, ents)
	}
	e, err := c.Get(ctx, "/115/书库/新 书/a b.epub")
	if err != nil || e.Sign == "" || e.Modified.IsZero() {
		t.Fatalf("get: %v %+v", err, e)
	}
	link, err := c.PublicLink(ctx, "/115/书库/新 书/a b.epub")
	if err != nil || !strings.HasPrefix(link.URL, "https://files.example.com/d/115/%E4%B9%A6%E5%BA%93/%E6%96%B0%20%E4%B9%A6/a%20b.epub?sign=") || link.ExpiresAt != nil {
		t.Fatalf("link: %v %+v", err, link)
	}
	var buf bytes.Buffer
	n, err := c.Download(ctx, "/115/书库/新 书/a b.epub", &buf)
	if err != nil || n != 10 || buf.String() != "0123456789" || fake.Downloads.Load() != 1 {
		t.Fatalf("download (302 to UA-bound CDN): %v %d %q", err, n, buf.String())
	}
	if _, err := c.Get(ctx, "/115/nope"); !openlist.IsNotFound(err) {
		t.Fatalf("missing path: %v", err)
	}
	if err := c.Remove(ctx, "/115/书库/新 书", "a b.epub"); err != nil {
		t.Fatal(err)
	}
	if ents, _ := c.List(ctx, "/115/书库/新 书", false); len(ents) != 0 {
		t.Fatalf("after remove: %+v", ents)
	}
	// a parent that does not exist fails the upload with OpenList's error
	if err := c.Put(ctx, src, "/115/none/x.epub"); err == nil {
		t.Fatal("put into a missing folder should fail")
	}
	// wrong token
	bad := openlist.New(openlist.Options{URL: fake.URL, Token: "wrong"})
	if _, err := bad.List(ctx, "/115", false); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("bad token: %v", err)
	}
}
