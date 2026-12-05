package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"bookhub/internal/auth"
	"bookhub/internal/model"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Warn("encode response failed", "err", err)
	}
}

// writeError renders the error body of docs/API.md. Internal errors are logged with their cause;
// clients only see the message.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
		return // the client went away (closed the reader, left the page): nothing to answer, nothing failed
	}
	ue := model.AsUserError(err)
	status := ue.HTTPStatus()
	// 503 unavailable is a known state the user can act on (a source not set up), not a server fault
	if status >= 500 && ue.Code != model.CodeNotImplemented && ue.Code != model.CodeUnavailable {
		log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	} else if ue.Err != nil {
		log.Warn("request failed", "method", r.Method, "path", r.URL.Path, "code", ue.Code, "err", ue.Err)
	}
	writeJSON(w, status, map[string]any{"error": ue})
}

// decode reads a JSON body (max 1 MiB) into dst.
func decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		return model.Errorf(model.CodeBadRequest, "请求格式不正确：%v", err)
	}
	return nil
}

func idParam(r *http.Request, name string) (int64, error) {
	v, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil || v <= 0 {
		return 0, model.Errorf(model.CodeBadRequest, "无效的 %s", name)
	}
	return v, nil
}

func principal(r *http.Request) *auth.Principal { return auth.FromContext(r.Context()) }

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// an in-process call by the AI assistant's tools already carries the asking user (no network request can)
		if auth.FromContext(r.Context()) != nil {
			next.ServeHTTP(w, r)
			return
		}
		tok := auth.TokenFromRequest(r)
		if tok == "" {
			writeError(w, r, model.Errorf(model.CodeUnauthorized, "请先登录").WithAction(model.ActionReauth, "登录"))
			return
		}
		p, err := s.Auth.Authenticate(r.Context(), tok)
		if err != nil {
			writeError(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
}

func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := principal(r); p == nil || p.User.Role != "admin" {
			writeError(w, r, model.Errorf(model.CodeForbidden, "需要管理员权限"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// basicAuth guards OPDS: username + password, or username + API token as the password.
func (s *Server) basicAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, pass, ok := r.BasicAuth()
		if ok {
			if u, err := s.Auth.CheckPassword(r.Context(), name, pass); err == nil {
				next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), &auth.Principal{User: *u})))
				return
			}
			if p, err := s.Auth.Authenticate(r.Context(), pass); err == nil && p.User.Name == name {
				next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
				return
			}
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="bookhub", charset="UTF-8"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

// requestLog logs slow or failed requests only (the SSE stream is long-lived by design).
func requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		next.ServeHTTP(ww, r)
		d := time.Since(start)
		if r.URL.Path == "/api/events" || r.URL.Path == "/api/ai/chat" || strings.HasSuffix(r.URL.Path, "/stream") && strings.HasPrefix(r.URL.Path, "/api/ai/") {
			return // long-lived streams; a failed turn logs itself (mod=ai)
		}
		if ww.Status() >= 500 || d > 3*time.Second {
			log.Warn("request", "method", r.Method, "path", r.URL.Path, "status", ww.Status(), "ms", d.Milliseconds())
		}
	})
}
