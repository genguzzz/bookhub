// Package webui serves the embedded web SPA at / and the reader bundle at /reader/.
// web/ builds into dist/, reader/ builds into reader/ (both gitignored except .gitkeep).
package webui

import (
	"compress/gzip"
	"embed"
	"io/fs"
	"net/http"
	"strings"
	"sync"
)

//go:embed all:dist
var distFS embed.FS

//go:embed all:reader
var readerFS embed.FS

const notBuilt = `<!doctype html><meta charset="utf-8"><title>书库</title><p>网页界面还没有构建：在 web/ 运行 npm run build。</p>`

// SPA serves files from dist and falls back to index.html for client routes. head may add tags to the page's
// <head> for a path (link previews of share links); its output must be escaped HTML. Hashed assets are cached for
// good; every page names the current reader page (a versioned, cacheable URL) and lets the browser prefetch it.
func SPA(head func(r *http.Request) string) http.Handler {
	sub, _ := fs.Sub(distFS, "dist")
	st := newStatic(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" && p != "index.html" {
			cc := "public, max-age=86400"
			if strings.HasPrefix(p, "assets/") {
				cc = "public, max-age=31536000, immutable"
			}
			if st.serve(w, r, p, cc) {
				return
			}
		}
		index, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(notBuilt))
			return
		}
		extra := ""
		if u := ReaderURL(); u != "" {
			extra += `<meta name="bookhub-reader" content="` + u + `"><link rel="prefetch" href="` + u + `">`
		}
		extra += head(r)
		index = []byte(strings.Replace(string(index), "</head>", extra+"</head>", 1))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		writeMaybeGzip(w, r, index)
	})
}

func writeMaybeGzip(w http.ResponseWriter, r *http.Request, b []byte) {
	w.Header().Set("Vary", "Accept-Encoding")
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Write(b)
		return
	}
	w.Header().Set("Content-Encoding", "gzip")
	gw := gzip.NewWriter(w)
	gw.Write(b)
	gw.Close()
}

var reader = sync.OnceValue(func() *static {
	sub, _ := fs.Sub(readerFS, "reader")
	return newStatic(sub)
})

// ReaderURL is the reader page with its content version ("" when the reader is not built): cached for good, a new
// build gets a new URL.
func ReaderURL() string {
	if v := reader().version("reader.html"); v != "" {
		return "/reader/reader.html?v=" + v
	}
	return ""
}

// readerCSP: book content never runs scripts; resources come from blob:/data: (docs/READER.md §2).
// 'wasm-unsafe-eval' lets the PDF.js worker compile its JBIG2/JPEG 2000 decoders (pdf/wasm/).
// The single-file bundle's inline scripts are allowed by hash only: the reader build writes one
// 'sha256-…' source per line to csp-hashes.txt next to reader.html. Without that file no inline
// script runs (the reader page then fails visibly instead of running with a weaker policy).
func readerCSP(sub fs.FS) string {
	hashes := ""
	if b, err := fs.ReadFile(sub, "csp-hashes.txt"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				hashes += " '" + strings.Trim(l, "'") + "'"
			}
		}
	}
	return "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'" + hashes +
		"; style-src 'self' 'unsafe-inline' blob: data:; img-src 'self' blob: data: https:; font-src 'self' blob: data:" +
		"; connect-src 'self' blob: data:; frame-src 'self' blob:; worker-src 'self' blob:"
}

// Reader serves the reader bundle under /reader/ (mount with http.StripPrefix("/reader", …)). The page under its
// versioned URL (ReaderURL) is immutable; everything else revalidates by ETag.
func Reader() http.Handler {
	st := reader()
	sub, _ := fs.Sub(readerFS, "reader")
	csp := readerCSP(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		w.Header().Set("Content-Security-Policy", csp)
		cc := "no-cache"
		if p == "reader.html" && r.URL.Query().Get("v") != "" && r.URL.Query().Get("v") == st.version(p) {
			cc = "public, max-age=31536000, immutable"
		}
		if !st.serve(w, r, p, cc) {
			http.NotFound(w, r)
		}
	})
}
