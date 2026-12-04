package sample

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"bookhub/internal/model"
)

func setup(t *testing.T) string {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "books"), 0o755)
	os.WriteFile(filepath.Join(dir, "books", "桃花源记.epub"), []byte("PK\x03\x04hello"), 0o644)
	os.MkdirAll(filepath.Join(dir, "comics", "星海漫游", "第2话"), 0o755)
	os.MkdirAll(filepath.Join(dir, "comics", "星海漫游", "第10话"), 0o755)
	os.WriteFile(filepath.Join(dir, "comics", "星海漫游", "第2话", "001.png"), []byte("png1"), 0o644)
	os.WriteFile(filepath.Join(dir, "comics", "星海漫游", "第2话", "002.png"), []byte("png2"), 0o644)
	return dir
}

func TestEbook(t *testing.T) {
	dir := setup(t)
	s := New(filepath.Join(dir, "books"))
	ctx := context.Background()
	p, err := s.Search(ctx, model.Query{Q: "桃花", Page: 1})
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	d, err := s.Detail(ctx, p.Items[0].ID)
	if err != nil || len(d.Variants) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	dl, err := s.Fetch(ctx, d.ID, d.Variants[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	rc, total, err := dl.Open(ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "hello" || total != 9 {
		t.Errorf("got %q %d", b, total)
	}
	if _, err := s.Detail(ctx, "Li4"); err == nil { // ".."
		t.Error("traversal accepted")
	}
	if _, err := New(filepath.Join(dir, "missing")).Search(ctx, model.Query{}); err == nil {
		t.Error("missing dir should fail")
	}
}

func TestComic(t *testing.T) {
	dir := setup(t)
	s := NewComic(filepath.Join(dir, "comics"))
	ctx := context.Background()
	p, err := s.Search(ctx, model.Query{Page: 1})
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	d, err := s.Detail(ctx, p.Items[0].ID)
	if err != nil || len(d.Chapters) != 2 || d.Chapters[0].Title != "第2话" {
		t.Fatalf("%+v %v", d, err)
	}
	pages, err := s.Pages(ctx, d.ID, d.Chapters[0].ID)
	if err != nil || len(pages) != 2 {
		t.Fatalf("%+v %v", pages, err)
	}
	rc, ct, err := s.FetchPage(ctx, pages[1])
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "png2" || ct != "image/png" {
		t.Errorf("%q %s", b, ct)
	}
	if _, _, err := s.FetchPage(ctx, model.PageRef{Ref: "../../etc/passwd"}); err == nil {
		t.Error("traversal accepted")
	}
}
