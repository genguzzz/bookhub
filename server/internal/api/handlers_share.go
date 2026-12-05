package api

// Share links (docs/API.md "Shares"): management for signed-in users, and the public endpoints a link opens.

import (
	"html"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"bookhub/internal/library"
	"bookhub/internal/model"
)

func isAdminReq(r *http.Request) bool {
	p := principal(r)
	return p != nil && p.User.Role == "admin"
}

func (s *Server) shares(r *http.Request) (any, error) {
	q := r.URL.Query()
	target, _ := strconv.ParseInt(q.Get("targetId"), 10, 64)
	return s.Library.Shares(r.Context(), uid(r), isAdminReq(r), q.Get("kind"), target)
}

func (s *Server) shareCreate(r *http.Request) (any, error) {
	var in library.ShareInput
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.Library.CreateShare(r.Context(), uid(r), in)
}

func (s *Server) sharePatch(r *http.Request, id int64) (any, error) {
	var in library.SharePatch
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.Library.UpdateShare(r.Context(), uid(r), isAdminReq(r), id, in)
}

func (s *Server) shareDelete(r *http.Request, id int64) (any, error) {
	return nil, s.Library.DeleteShare(r.Context(), uid(r), isAdminReq(r), id)
}

// ---- public: no account; the token (and a password share's password or key) is the access ----

func sharePassword(r *http.Request) string { return r.Header.Get("X-Share-Password") }

func (s *Server) publicShare(r *http.Request) (any, error) {
	return s.Library.PublicShare(r.Context(), chi.URLParam(r, "token"), sharePassword(r), r.URL.Query().Get("k"))
}

func (s *Server) publicShareBook(r *http.Request) (any, error) {
	id, err := idParam(r, "bookId")
	if err != nil {
		return nil, err
	}
	return s.Library.PublicBook(r.Context(), chi.URLParam(r, "token"), sharePassword(r), r.URL.Query().Get("k"), id)
}

func (s *Server) publicShareCover(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "coverId")
	if err != nil {
		writeError(w, r, err)
		return
	}
	p, mt, err := s.Library.PublicCoverPath(r.Context(), chi.URLParam(r, "token"), r.URL.Query().Get("k"), id, qInt(r, "w", 0))
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, p)
}

func (s *Server) publicShareFile(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "fileId")
	if err != nil {
		writeError(w, r, err)
		return
	}
	download := r.URL.Query().Get("download") == "1"
	f, p, mt, err := s.Library.PublicFile(r.Context(), chi.URLParam(r, "token"), r.URL.Query().Get("k"), id, download)
	if err != nil {
		writeError(w, r, err)
		return
	}
	serveFile(w, r, f, p, mt, download)
}

func (s *Server) publicSharePage(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "fileId")
	if err != nil {
		writeError(w, r, err)
		return
	}
	idx, err := strconv.Atoi(chi.URLParam(r, "index"))
	if err != nil {
		writeError(w, r, model.Errorf(model.CodeBadRequest, "页码无效"))
		return
	}
	data, mt, err := s.Library.PublicPage(r.Context(), chi.URLParam(r, "token"), r.URL.Query().Get("k"), id, idx, qInt(r, "w", 0))
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write(data)
}

// shareHead gives the share page's <head> tags for link previews (WeChat, iMessage, Slack read Open Graph).
func (s *Server) shareHead(r *http.Request) string {
	token, ok := strings.CutPrefix(r.URL.Path, "/s/")
	if !ok {
		return ""
	}
	token, _, _ = strings.Cut(token, "/")
	title, desc, cover, found := s.Library.ShareMeta(r.Context(), token)
	if !found {
		return ""
	}
	e := html.EscapeString
	out := `<meta property="og:type" content="book"><meta property="og:site_name" content="书库">` +
		`<meta property="og:title" content="` + e(title) + `"><meta name="description" content="` + e(desc) + `">` +
		`<meta property="og:description" content="` + e(desc) + `"><title>` + e(title) + ` · 书库</title>`
	if cover != "" {
		out += `<meta property="og:image" content="` + e(cover) + `"><meta name="twitter:card" content="summary_large_image">`
	}
	return out
}

