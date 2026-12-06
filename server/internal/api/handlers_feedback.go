package api

// App logs and feedback (docs/API.md §Logs and feedback).
// Logs: the app uploads its log files (Me → Report a problem, Upload logs, or automatically on the launch after an
// abnormal exit); each upload is $DATA_DIR/logs/<id>.log plus <id>.json (device, version, reason, user).
// Feedback: one JSON file per report in $DATA_DIR/feedback, optionally linking an uploaded log.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"bookhub/internal/auth"
	"bookhub/internal/model"
)

const maxLogBytes = 4 << 20

var reLogID = regexp.MustCompile(`^[0-9a-f]{8}$`)

func newShortID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) logsDir() string     { return filepath.Join(s.Cfg.DataDir, "logs") }
func (s *Server) feedbackDir() string { return filepath.Join(s.Cfg.DataDir, "feedback") }

// optionalUser returns the caller's user name when the request carries a valid token ("" otherwise).
// Log upload works without login: a crash can happen before the user has signed in.
func (s *Server) optionalUser(r *http.Request) string {
	if p := principal(r); p != nil {
		return p.User.Name
	}
	tok := auth.TokenFromRequest(r)
	if tok == "" {
		return ""
	}
	if p, err := s.Auth.Authenticate(r.Context(), tok); err == nil {
		return p.User.Name
	}
	return ""
}

type logUpload struct {
	Log  string         `json:"log"`
	Meta map[string]any `json:"meta"`
}

// POST /api/logs {log, meta} → {id}
func (s *Server) logUpload(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxLogBytes+64<<10))
	if err != nil {
		writeError(w, r, model.Errorf(model.CodeBadRequest, "读取日志失败：%v", err))
		return
	}
	var b logUpload
	if err := json.Unmarshal(body, &b); err != nil || strings.TrimSpace(b.Log) == "" {
		writeError(w, r, model.Errorf(model.CodeBadRequest, "日志内容为空或格式不对"))
		return
	}
	if len(b.Log) > maxLogBytes {
		b.Log = b.Log[len(b.Log)-maxLogBytes:]
	}
	if b.Meta == nil {
		b.Meta = map[string]any{}
	}
	id := newShortID()
	b.Meta["at"] = time.Now().UTC().Format(time.RFC3339)
	b.Meta["user"] = s.optionalUser(r)
	b.Meta["bytes"] = len(b.Log)
	meta, _ := json.MarshalIndent(b.Meta, "", " ")
	if err := os.MkdirAll(s.logsDir(), 0o700); err == nil {
		err = os.WriteFile(filepath.Join(s.logsDir(), id+".log"), []byte(b.Log), 0o600)
		if err == nil {
			err = os.WriteFile(filepath.Join(s.logsDir(), id+".json"), meta, 0o600)
		}
	}
	if err != nil {
		writeError(w, r, model.Errorf(model.CodeInternal, "保存日志失败").Wrap(err))
		return
	}
	log.Info("app log uploaded", "id", id, "bytes", len(b.Log), "reason", b.Meta["reason"], "user", b.Meta["user"])
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

// GET /api/admin/logs → newest 50 uploads (meta only)
func (s *Server) logList(r *http.Request) (any, error) {
	entries, _ := os.ReadDir(s.logsDir())
	out := []map[string]any{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.logsDir(), e.Name()))
		if err != nil {
			continue
		}
		m := map[string]any{}
		_ = json.Unmarshal(raw, &m)
		m["id"] = strings.TrimSuffix(e.Name(), ".json")
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return asString(out[i]["at"]) > asString(out[j]["at"]) })
	if len(out) > 50 {
		out = out[:50]
	}
	return out, nil
}

// GET /api/admin/logs/{id}?grep=&tail= → text/plain
func (s *Server) logGet(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !reLogID.MatchString(id) {
		writeError(w, r, model.Errorf(model.CodeBadRequest, "无效的日志编号"))
		return
	}
	raw, err := os.ReadFile(filepath.Join(s.logsDir(), id+".log"))
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, r, model.Errorf(model.CodeNotFound, "没有这个日志"))
		return
	} else if err != nil {
		writeError(w, r, model.Errorf(model.CodeInternal, "读取日志失败").Wrap(err))
		return
	}
	needle := strings.ToLower(r.URL.Query().Get("grep"))
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	if tail <= 0 {
		tail = 2000
	}
	lines := []string{}
	for _, l := range strings.Split(string(raw), "\n") {
		if l != "" && (needle == "" || strings.Contains(strings.ToLower(l), needle)) {
			lines = append(lines, l)
		}
	}
	if len(lines) > tail {
		lines = lines[len(lines)-tail:]
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, strings.Join(lines, "\n")+"\n")
}

var feedbackKinds = []string{"闪退崩溃", "下载失败", "打开太慢", "翻页卡顿", "文字模糊", "排版问题", "书籍信息错误", "找不到书", "界面问题", "其他"}

type feedback struct {
	ID      string   `json:"id"`
	At      string   `json:"at"`
	User    string   `json:"user"`
	Status  string   `json:"status"` // open | done | wontfix
	Kinds   []string `json:"kinds"`
	Text    string   `json:"text"`
	BookID  int64    `json:"bookId,omitempty"`
	Title   string   `json:"title,omitempty"`
	LogID   string   `json:"logId,omitempty"`
	Version string   `json:"version,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// GET /api/feedback/kinds
func (s *Server) feedbackKindsList(r *http.Request) (any, error) { return feedbackKinds, nil }

// POST /api/feedback {kinds, text, bookId?, title?, logId?, version?} → feedback
func (s *Server) feedbackCreate(r *http.Request) (any, error) {
	var b feedback
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	b.Text = strings.TrimSpace(b.Text)
	if len(b.Kinds) == 0 && b.Text == "" {
		return nil, model.Errorf(model.CodeBadRequest, "请选择问题类型或写几句描述")
	}
	if len(b.Text) > 4000 {
		b.Text = b.Text[:4000]
	}
	if b.LogID != "" && !reLogID.MatchString(b.LogID) {
		b.LogID = ""
	}
	b.ID, b.At, b.Status, b.Note = newShortID(), time.Now().UTC().Format(time.RFC3339), "open", ""
	b.User = principal(r).User.Name
	raw, _ := json.MarshalIndent(b, "", " ")
	if err := os.MkdirAll(s.feedbackDir(), 0o700); err != nil {
		return nil, model.Errorf(model.CodeInternal, "保存反馈失败").Wrap(err)
	}
	if err := os.WriteFile(filepath.Join(s.feedbackDir(), b.ID+".json"), raw, 0o600); err != nil {
		return nil, model.Errorf(model.CodeInternal, "保存反馈失败").Wrap(err)
	}
	log.Info("feedback received", "id", b.ID, "kinds", strings.Join(b.Kinds, ","), "logId", b.LogID, "user", b.User)
	return b, nil
}

// GET /api/feedback → the caller's reports (admins see everyone's), newest first
func (s *Server) feedbackList(r *http.Request) (any, error) {
	p := principal(r)
	entries, _ := os.ReadDir(s.feedbackDir())
	out := []feedback{}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(s.feedbackDir(), e.Name()))
		if err != nil {
			continue
		}
		var f feedback
		if json.Unmarshal(raw, &f) != nil {
			continue
		}
		if p.User.Role != "admin" && f.User != p.User.Name {
			continue
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out, nil
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}
