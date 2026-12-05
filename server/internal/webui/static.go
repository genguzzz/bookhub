package webui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"
)

// static serves the files of an embedded tree compressed and with strong ETags. Each compressible file is
// compressed once (brotli and gzip, at the best levels: the work is paid once per process), in the background
// right after start, so the first visitor after a deploy normally already gets the small copy. A repeat visit
// revalidates with If-None-Match and gets 304.
type static struct {
	fsys  fs.FS
	mu    sync.Mutex
	files map[string]*asset
}

type asset struct {
	once     sync.Once
	raw      []byte
	br, gz   []byte
	etag     string
	ctype    string
	err      error
	compress bool
}

func newStatic(fsys fs.FS) *static {
	s := &static{fsys: fsys, files: map[string]*asset{}}
	go fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			s.get(p)
		}
		return nil
	})
	return s
}

var compressible = map[string]bool{
	".html": true, ".js": true, ".mjs": true, ".css": true, ".svg": true, ".json": true, ".txt": true,
	".map": true, ".wasm": true, ".xml": true, ".webmanifest": true, ".bcmap": true, ".ttf": true, ".otf": true,
}

// get loads (once) the file at p; nil when there is none.
func (s *static) get(p string) *asset {
	s.mu.Lock()
	a := s.files[p]
	if a == nil {
		if st, err := fs.Stat(s.fsys, p); err != nil || st.IsDir() {
			s.mu.Unlock()
			return nil
		}
		a = &asset{}
		s.files[p] = a
	}
	s.mu.Unlock()
	a.once.Do(func() {
		a.raw, a.err = fs.ReadFile(s.fsys, p)
		if a.err != nil {
			return
		}
		sum := sha256.Sum256(a.raw)
		a.etag = `"` + hex.EncodeToString(sum[:12]) + `"`
		ext := strings.ToLower(path.Ext(p))
		a.ctype = mime.TypeByExtension(ext)
		if a.ctype == "" {
			a.ctype = http.DetectContentType(a.raw)
		}
		if compressible[ext] && len(a.raw) > 1024 {
			a.compress = true
			var b bytes.Buffer
			w := brotli.NewWriterLevel(&b, brotli.BestCompression)
			w.Write(a.raw)
			w.Close()
			a.br = b.Bytes()
			var g bytes.Buffer
			gw, _ := gzip.NewWriterLevel(&g, gzip.BestCompression)
			gw.Write(a.raw)
			gw.Close()
			a.gz = g.Bytes()
		}
	})
	if a.err != nil {
		return nil
	}
	return a
}

// version is a short content hash of the file at p ("" when missing): the reader page URL carries it.
func (s *static) version(p string) string {
	if a := s.get(p); a != nil {
		return strings.Trim(a.etag, `"`)[:12]
	}
	return ""
}

// serve writes the file at p with cacheControl; false when there is no such file.
func (s *static) serve(w http.ResponseWriter, r *http.Request, p, cacheControl string) bool {
	a := s.get(p)
	if a == nil {
		return false
	}
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	h.Set("Cache-Control", cacheControl)
	h.Set("Vary", "Accept-Encoding")
	body, etag := a.raw, a.etag
	if a.compress {
		ae := r.Header.Get("Accept-Encoding")
		switch {
		case strings.Contains(ae, "br"):
			body, etag = a.br, strings.TrimSuffix(a.etag, `"`)+`-br"`
			h.Set("Content-Encoding", "br")
		case strings.Contains(ae, "gzip"):
			body, etag = a.gz, strings.TrimSuffix(a.etag, `"`)+`-gz"`
			h.Set("Content-Encoding", "gzip")
		}
	}
	h.Set("ETag", etag)
	if inm := r.Header.Get("If-None-Match"); inm != "" && strings.Contains(inm, etag) {
		h.Del("Content-Encoding")
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	if r.Method == http.MethodHead {
		return true
	}
	w.Write(body)
	return true
}
