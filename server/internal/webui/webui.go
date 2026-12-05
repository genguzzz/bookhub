// Package webui serves the embedded web SPA at / and the reader bundle at /reader/.
// web/ builds into dist/, reader/ builds into reader/ (both gitignored except .gitkeep).
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

//go:embed all:reader
var readerFS embed.FS

const notBuilt = `<!doctype html><meta charset="utf-8"><title>书库</title><p>网页界面还没有构建：在 web/ 运行 npm run build。</p>`

// SPA serves files from dist and falls back to index.html for client routes. head may add tags to the page's
// <head> for a path (link previews of share links); its output must be escaped HTML.
func SPA(head func(r *http.Request) string) http.Handler {
	sub, _ := fs.Sub(distFS, "dist")
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if st, err := fs.Stat(sub, p); err == nil && !st.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(notBuilt))
			return
		}
		if extra := head(r); extra != "" {
			index = []byte(strings.Replace(string(index), "</head>", extra+"</head>", 1))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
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

// Reader serves the reader bundle under /reader/ (mount with http.StripPrefix("/reader", …)).
func Reader() http.Handler {
	sub, _ := fs.Sub(readerFS, "reader")
	csp := readerCSP(sub)
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}
