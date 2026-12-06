package ai

// Chats in SQLite (ai_chat, ai_message): per user; the conversation itself is the Agent SDK session in agentd
// (session_id, resumed each turn), messages are what the clients draw.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bookhub/internal/model"
)

// Step is one piece of an answer, in order (API: AiStep).
type Step struct {
	T      string `json:"t"` // text | think | tool
	V      string `json:"v,omitempty"`
	MS     int64  `json:"ms,omitempty"`
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Label  string `json:"label,omitempty"`
	Input  string `json:"input,omitempty"`
	OK     *bool  `json:"ok,omitempty"`
	Output string `json:"output,omitempty"`
}

// Message is one question or answer (API: AiMessage).
type Message struct {
	ID        int64            `json:"id"`
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	Steps     []Step           `json:"steps"`
	Cards     map[string]*Card `json:"cards,omitempty"`
	Error     string           `json:"error,omitempty"`
	Model     string           `json:"model,omitempty"`
	LatencyMS int64            `json:"latencyMs,omitempty"`
	Usage     *Usage           `json:"usage,omitempty"`
	CostUSD   *float64         `json:"costUsd,omitempty"`
	CreatedAt string           `json:"createdAt"`
}

// ChatSummary is a row of GET /api/ai/chats.
type ChatSummary struct {
	ID        int64   `json:"id"`
	Title     string  `json:"title"`
	UpdatedAt string  `json:"updatedAt"`
	CostUSD   float64 `json:"costUsd"`
	Running   bool    `json:"running"`
}

// Chat is GET /api/ai/chats/{id}.
type Chat struct {
	ID          int64     `json:"id"`
	Title       string    `json:"title"`
	Running     bool      `json:"running"`
	Interrupted bool      `json:"interrupted"` // the last question has no answer (server restarted mid-turn): offer Retry
	Messages    []Message `json:"messages"`
}

type chatRow struct {
	id, userID int64
	title      string
	sessionID  string
	state      *chatState
}

type chatStore struct{ db *sql.DB }

var errNoChat = model.Errorf(model.CodeNotFound, "没有这个对话")

func (s chatStore) create(ctx context.Context, userID int64, title string) (int64, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `INSERT INTO ai_chat (user_id, title, created_at, updated_at) VALUES (?, ?, ?, ?)`, userID, title, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s chatStore) row(ctx context.Context, userID, id int64) (*chatRow, error) {
	var r chatRow
	var sess sql.NullString
	var refs, cards string
	err := s.db.QueryRowContext(ctx, `SELECT id, user_id, title, session_id, refs, cards FROM ai_chat WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&r.id, &r.userID, &r.title, &sess, &refs, &cards)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoChat
	}
	if err != nil {
		return nil, err
	}
	r.sessionID = sess.String
	r.state = &chatState{Refs: map[string]*sourceRef{}}
	json.Unmarshal([]byte(refs), &r.state.Refs)
	json.Unmarshal([]byte(cards), &r.state.Cards)
	return &r, nil
}

func (s chatStore) setSession(ctx context.Context, id int64, session string) {
	if _, err := s.db.ExecContext(ctx, `UPDATE ai_chat SET session_id = ? WHERE id = ?`, session, id); err != nil {
		log.Error("chat save failed", "chat", id, "err", err)
	}
}

func (s chatStore) saveState(ctx context.Context, id int64, st *chatState) {
	st.mu.Lock()
	refs, _ := json.Marshal(st.Refs)
	cards, _ := json.Marshal(st.Cards)
	st.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, `UPDATE ai_chat SET refs = ?, cards = ?, updated_at = ? WHERE id = ?`, string(refs), string(cards), time.Now().UnixMilli(), id); err != nil {
		log.Error("chat save failed", "chat", id, "err", err)
	}
}

func (s chatStore) addMessage(ctx context.Context, chatID int64, m *Message) error {
	steps, _ := json.Marshal(m.Steps)
	var cards, usage any
	if len(m.Cards) > 0 {
		b, _ := json.Marshal(m.Cards)
		cards = string(b)
	}
	if m.Usage != nil {
		b, _ := json.Marshal(m.Usage)
		usage = string(b)
	}
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `INSERT INTO ai_message (chat_id, role, content, steps, cards, error, model, latency_ms, usage, cost_usd, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, chatID, m.Role, m.Content, string(steps), cards, nullStr(m.Error), nullStr(m.Model),
		nullInt(m.LatencyMS), usage, m.CostUSD, now)
	if err != nil {
		log.Error("chat save failed", "chat", chatID, "err", err)
		return err
	}
	m.ID, _ = res.LastInsertId()
	m.CreatedAt = msTime(now)
	s.db.ExecContext(ctx, `UPDATE ai_chat SET updated_at = ? WHERE id = ?`, now, chatID)
	return nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

func (s chatStore) messages(ctx context.Context, chatID int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, role, content, steps, cards, error, model, latency_ms, usage, cost_usd, created_at FROM ai_message WHERE chat_id = ? ORDER BY id`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var steps string
		var cards, errS, mdl, usage sql.NullString
		var lat sql.NullInt64
		var cost sql.NullFloat64
		var created int64
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &steps, &cards, &errS, &mdl, &lat, &usage, &cost, &created); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(steps), &m.Steps)
		if m.Steps == nil {
			m.Steps = []Step{}
		}
		if cards.Valid {
			json.Unmarshal([]byte(cards.String), &m.Cards)
		}
		if usage.Valid {
			m.Usage = &Usage{}
			json.Unmarshal([]byte(usage.String), m.Usage)
		}
		if cost.Valid {
			c := cost.Float64
			m.CostUSD = &c
		}
		m.Error, m.Model, m.LatencyMS, m.CreatedAt = errS.String, mdl.String, lat.Int64, msTime(created)
		out = append(out, m)
	}
	return out, rows.Err()
}

// dropTrailingAnswers removes the answers after the last question (retry) and returns that question.
func (s chatStore) dropTrailingAnswers(ctx context.Context, chatID int64) (string, error) {
	var id int64
	var q string
	err := s.db.QueryRowContext(ctx, `SELECT id, content FROM ai_message WHERE chat_id = ? AND role = 'user' ORDER BY id DESC LIMIT 1`, chatID).Scan(&id, &q)
	if errors.Is(err, sql.ErrNoRows) {
		return "", model.Errorf(model.CodeBadRequest, "没有可以重试的问题")
	}
	if err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM ai_message WHERE chat_id = ? AND id > ?`, chatID, id)
	return q, err
}

func (s chatStore) list(ctx context.Context, userID int64) ([]ChatSummary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.title, c.updated_at, COALESCE((SELECT SUM(cost_usd) FROM ai_message m WHERE m.chat_id = c.id), 0)
		FROM ai_chat c WHERE c.user_id = ? ORDER BY c.updated_at DESC LIMIT 200`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatSummary{}
	for rows.Next() {
		var c ChatSummary
		var upd int64
		if err := rows.Scan(&c.ID, &c.Title, &upd, &c.CostUSD); err != nil {
			return nil, err
		}
		c.UpdatedAt = msTime(upd)
		c.CostUSD = float64(int64(c.CostUSD*10000+0.5)) / 10000
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s chatStore) delete(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ai_chat WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNoChat
	}
	return nil
}

// ---------- past conversations, for list_chats / read_chat ----------

// plain is a message as text; ```cards blocks become their titles in order ("[Cards: 1. <The Three-Body Problem> (book:12) …]", in Chinese),
// so "the first one you recommended last time" resolves.
func plain(m Message) string {
	text := m.Content
	if text == "" {
		for _, s := range m.Steps {
			if s.T == "text" {
				text += s.V + "\n"
			}
		}
	}
	return blockRe.ReplaceAllStringFunc(text, func(b string) string {
		var parts []string
		for i, r := range refsIn(b) {
			t := ""
			if c := m.Cards[r]; c != nil {
				t = "《" + c.Title + "》"
			}
			parts = append(parts, fmt.Sprintf("%d.%s(%s)", i+1, t, r))
		}
		return "[卡片：" + strings.Join(parts, " ") + "]"
	})
}

func (s chatStore) search(ctx context.Context, userID int64, query string, limit int, current int64) (any, error) {
	list, err := s.list(ctx, userID)
	if err != nil {
		return nil, err
	}
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return r == ' ' || r == ',' || r == '，' || r == '、' })
	row := func(c ChatSummary, hit string) map[string]any {
		r := map[string]any{"id": c.ID, "title": c.Title, "updated": localDate(c.UpdatedAt)}
		if c.ID == current {
			r["current"] = true
		}
		if hit != "" {
			r["hit"] = hit
		}
		return r
	}
	out := []map[string]any{}
	if len(words) == 0 {
		for i, c := range list {
			if i >= limit {
				break
			}
			out = append(out, row(c, ""))
		}
		return out, nil
	}
	for _, c := range list {
		found := false
		for _, w := range words {
			if strings.Contains(strings.ToLower(c.Title), w) {
				found = true
			}
		}
		hit := ""
		msgs, _ := s.messages(ctx, c.ID)
		for _, m := range msgs {
			t := plain(m)
			low := strings.ToLower(t)
			for _, w := range words {
				if i := strings.Index(low, w); i >= 0 {
					rs := []rune(t)
					ri := len([]rune(t[:i]))
					a, b := max(0, ri-40), min(len(rs), ri+80)
					who := "答"
					if m.Role == "user" {
						who = "问"
					}
					hit = who + "：…" + strings.Join(strings.Fields(string(rs[a:b])), " ") + "…"
					found = true
					break
				}
			}
			if hit != "" {
				break
			}
		}
		if found {
			out = append(out, row(c, hit))
		}
		if len(out) >= limit {
			break
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	recent := []map[string]any{}
	for i, c := range list {
		if i >= min(limit, 8) {
			break
		}
		recent = append(recent, row(c, ""))
	}
	return map[string]any{"noMatch": "对话里没有「" + query + "」。最近的对话：", "recent": recent}, nil
}

func (s chatStore) readText(ctx context.Context, userID, id int64, maxChars int) (any, error) {
	r, err := s.row(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	msgs, err := s.messages(ctx, id)
	if err != nil {
		return nil, err
	}
	var parts []string
	for _, m := range msgs {
		who := "助手"
		if m.Role == "user" {
			who = "主人"
		}
		parts = append(parts, who+"："+plain(m))
	}
	text := strings.Join(parts, "\n\n")
	if rs := []rune(text); len(rs) > maxChars {
		text = "…（前面略）\n" + string(rs[len(rs)-maxChars:])
	}
	return map[string]any{"id": r.id, "title": r.title, "text": text}, nil
}

func (s chatStore) recent(ctx context.Context, userID, except int64, n int) []recentChat {
	list, _ := s.list(ctx, userID)
	var out []recentChat
	for _, c := range list {
		if c.ID == except {
			continue
		}
		if len(out) >= n {
			break
		}
		out = append(out, recentChat{c.ID, c.Title, localDate(c.UpdatedAt)})
	}
	return out
}
