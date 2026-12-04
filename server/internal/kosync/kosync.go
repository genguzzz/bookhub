// Package kosync implements the KOReader progress sync protocol at /kosync (docs/API.md §12).
// Positions are stored as KOReader sends them; our clients only see them as a percentage hint.
package kosync

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"bookhub/internal/logx"
)

var log = logx.Logger("kosync")

// Authenticator resolves KOReader credentials (implemented by auth.Service).
type Authenticator interface {
	KOSyncUser(ctx context.Context, username, key string) (int64, bool)
}

type Handler struct {
	db   *sql.DB
	auth Authenticator
}

func New(db *sql.DB, a Authenticator) *Handler { return &Handler{db: db, auth: a} }

func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	r.Post("/users/create", h.create)
	r.Get("/users/auth", h.withUser(h.authOK))
	r.Put("/syncs/progress", h.withUser(h.put))
	r.Get("/syncs/progress/{document}", h.withUser(h.get))
	return r
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusPaymentRequired, map[string]string{"message": "请在书库设置里创建 KOReader 账号"})
}

func (h *Handler) withUser(next func(w http.ResponseWriter, r *http.Request, userID int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, key := r.Header.Get("x-auth-user"), r.Header.Get("x-auth-key")
		id, ok := h.auth.KOSyncUser(r.Context(), user, key)
		if user == "" || !ok {
			log.Warn("kosync auth failed", "user", user)
			reply(w, http.StatusUnauthorized, map[string]string{"message": "Unauthorized"})
			return
		}
		next(w, r, id)
	}
}

func (h *Handler) authOK(w http.ResponseWriter, r *http.Request, _ int64) {
	reply(w, 200, map[string]string{"authorized": "OK"})
}

type progress struct {
	Document   string  `json:"document"`
	Progress   string  `json:"progress"`
	Percentage float64 `json:"percentage"`
	Device     string  `json:"device"`
	DeviceID   string  `json:"device_id"`
	Timestamp  int64   `json:"timestamp,omitempty"`
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request, userID int64) {
	var p progress
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&p); err != nil || strings.TrimSpace(p.Document) == "" {
		reply(w, http.StatusBadRequest, map[string]string{"message": "Invalid request"})
		return
	}
	now := time.Now().Unix()
	_, err := h.db.ExecContext(r.Context(), `INSERT INTO kosync_progress (user_id, document, progress, percentage, device, device_id, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, document) DO UPDATE SET progress = excluded.progress, percentage = excluded.percentage, device = excluded.device,
		device_id = excluded.device_id, updated_at = excluded.updated_at`, userID, p.Document, p.Progress, p.Percentage, p.Device, p.DeviceID, now)
	if err != nil {
		log.Error("kosync save failed", "err", err)
		reply(w, http.StatusInternalServerError, map[string]string{"message": "Internal error"})
		return
	}
	reply(w, 200, map[string]any{"document": p.Document, "timestamp": now})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request, userID int64) {
	doc := chi.URLParam(r, "document")
	var p progress
	err := h.db.QueryRowContext(r.Context(), `SELECT document, progress, percentage, device, device_id, updated_at FROM kosync_progress WHERE user_id = ? AND document = ?`, userID, doc).
		Scan(&p.Document, &p.Progress, &p.Percentage, &p.Device, &p.DeviceID, &p.Timestamp)
	if errors.Is(err, sql.ErrNoRows) {
		reply(w, 200, map[string]any{})
		return
	}
	if err != nil {
		reply(w, http.StatusInternalServerError, map[string]string{"message": "Internal error"})
		return
	}
	reply(w, 200, p)
}
