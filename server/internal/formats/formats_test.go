package formats

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func writeZip(t *testing.T, path string, files map[string]string, first string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	if first != "" {
		w, _ := z.CreateHeader(&zip.FileHeader{Name: first, Method: zip.Store})
		w.Write([]byte(files[first]))
	}
	for n, c := range files {
		if n == first {
			continue
		}
		w, _ := z.Create(n)
		w.Write([]byte(c))
	}
	z.Close()
	f.Close()
}

func TestDetect(t *testing.T) {
	dir := t.TempDir()
	epub := filepath.Join(dir, "a.epub")
	writeZip(t, epub, map[string]string{"mimetype": "application/epub+zip", "OEBPS/content.opf": "<package/>"}, "mimetype")
	cbz := filepath.Join(dir, "b.cbz")
	writeZip(t, cbz, map[string]string{"001.png": "x", "ComicInfo.xml": "<ComicInfo/>"}, "")
	pdf := filepath.Join(dir, "c.pdf")
	os.WriteFile(pdf, []byte("%PDF-1.4\n%%EOF\n"), 0o644)
	html := filepath.Join(dir, "d.epub")
	os.WriteFile(html, []byte("<html><body>limit</body></html>"), 0o644)

	for path, want := range map[string]string{epub: "epub", cbz: "cbz", pdf: "pdf"} {
		f, err := Detect(path)
		if err != nil || f.ID != want {
			t.Errorf("%s: got %v %v, want %s", filepath.Base(path), f, err, want)
		}
	}
	if _, err := Detect(html); err == nil {
		t.Errorf("html disguised as epub must fail")
	}
}
