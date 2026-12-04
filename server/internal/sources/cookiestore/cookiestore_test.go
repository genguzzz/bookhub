package cookiestore

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJar(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.json")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://zh.z-library.sk/eapi/book/search")
	err = j.Update(u, []string{
		"__diamwall=0x1; Path=/; Max-Age=300; Domain=.z-library.sk; Secure",
		"host=1; Path=/",
		"gone=1; Path=/; Max-Age=-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if h := j.Header(u); h != "__diamwall=0x1; host=1" && h != "host=1; __diamwall=0x1" {
		t.Fatalf("header %q", h)
	}
	other, _ := url.Parse("https://z-library.sk/")
	if h := j.Header(other); h != "__diamwall=0x1" {
		t.Fatalf("parent-domain header %q", h)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", fi, err)
	}
	j2, _ := Open(path)
	if _, ok := j2.Get("__diamwall"); !ok {
		t.Fatal("not persisted")
	}
	j2.Merge([]Cookie{{Name: "old", Value: "x", Domain: ".z-library.sk", Expires: time.Now().Add(-time.Hour)}})
	if _, ok := j2.Get("old"); ok {
		t.Fatal("expired cookie returned")
	}
	j2.Delete("__diamwall")
	if _, ok := j2.Get("__diamwall"); ok {
		t.Fatal("not deleted")
	}
}
