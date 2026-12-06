package ai

// The assistant's memory of each user: lightweight, local, fast recall (no vector store).
//   profile — core memory, always in the turn context: stable taste and rules (≤ 12 short items).
//   fact / reading / event / plan — archival: searched, never dumped. Each turn the entries most relevant to the
//   question are recalled into <recalled>; memory_search digs further.
// After Letta/MemGPT (core vs archival), mem0 (update instead of duplicating) and Claude's memory tool (check before
// writing, edit by id). Scoring: character-bigram overlap (works for Chinese without a tokenizer) + tag hits +
// recency + use. Stored in ai_memory, per user.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"bookhub/internal/model"
)

var MemoryKinds = []string{"profile", "fact", "reading", "event", "plan"}

const (
	maxMemories = 400
	maxProfile  = 12
)

// Memory is one entry (API: AiMemory).
type Memory struct {
	ID        int64    `json:"id"`
	Kind      string   `json:"kind"`
	Text      string   `json:"text"`
	Tags      []string `json:"tags"`
	By        string   `json:"by"` // ai | owner
	Hits      int      `json:"hits"`
	CreatedAt string   `json:"createdAt"`
	UpdatedAt string   `json:"updatedAt"`
	updated   int64
}

func validKind(k string) bool {
	for _, x := range MemoryKinds {
		if x == k {
			return true
		}
	}
	return false
}

// ---------- scoring ----------

func grams(s string) map[string]bool {
	s = strings.ToLower(norm.NFKC.String(s))
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = nil
		}
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			flush()
			continue
		}
		cur = append(cur, r)
	}
	flush()
	out := map[string]bool{}
	for _, w := range words {
		rs := []rune(w)
		latin := true
		for _, r := range rs {
			if r > unicode.MaxASCII {
				latin = false
				break
			}
		}
		if latin {
			out[w] = true // latin words whole
			continue
		}
		for i := 0; i+1 < len(rs); i++ {
			out[string(rs[i:i+2])] = true // CJK: bigrams
		}
		if len(rs) == 1 {
			out[w] = true
		}
	}
	return out
}

func overlap(q, d map[string]bool) float64 {
	if len(q) == 0 || len(d) == 0 {
		return 0
	}
	n := 0
	for g := range q {
		if d[g] {
			n++
		}
	}
	return float64(n) / math.Sqrt(float64(len(q)*len(d)))
}

func similar(a, b string) float64 { return overlap(grams(a), grams(b)) }

// rel (text overlap + tag hit) decides whether a memory matches; recency and use only order the matches.
func score(m *Memory, q map[string]bool, qText string, now time.Time) (rel, rank float64) {
	rel = overlap(q, grams(m.Text+" "+strings.Join(m.Tags, " ")))
	low := strings.ToLower(qText)
	// a short query ("cat", "Three-Body" in Chinese: 1–2 characters) has no bigram in common with a longer text that contains it
	if q := strings.TrimSpace(low); q != "" && len([]rune(q)) <= 4 && strings.Contains(strings.ToLower(m.Text), q) {
		rel += 0.5
	}
	for _, t := range m.Tags {
		if t != "" && strings.Contains(low, strings.ToLower(t)) {
			rel += 0.35
			break
		}
	}
	age := now.Sub(time.UnixMilli(m.updated)).Hours() / 24
	rank = rel + 0.15*math.Exp(-age/60) + math.Min(0.1, float64(m.Hits)*0.01)
	return
}

// ---------- store ----------

type memStore struct{ db *sql.DB }

func (s memStore) all(ctx context.Context, userID int64) ([]*Memory, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, text, tags, by, hits, created_at, updated_at FROM ai_memory WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Memory
	for rows.Next() {
		var m Memory
		var tags string
		var created int64
		if err := rows.Scan(&m.ID, &m.Kind, &m.Text, &tags, &m.By, &m.Hits, &created, &m.updated); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(tags), &m.Tags)
		if m.Tags == nil {
			m.Tags = []string{}
		}
		m.CreatedAt = msTime(created)
		m.UpdatedAt = msTime(m.updated)
		out = append(out, &m)
	}
	return out, rows.Err()
}

// Profile is the core memory, oldest first.
func (s memStore) Profile(ctx context.Context, userID int64) ([]*Memory, error) {
	all, err := s.all(ctx, userID)
	var out []*Memory
	for _, m := range all {
		if m.Kind == "profile" {
			out = append(out, m)
		}
	}
	return out, err
}

// Recall returns the archival memories most relevant to a question and counts the hit.
func (s memStore) Recall(ctx context.Context, userID int64, query string, n int) ([]*Memory, error) {
	all, err := s.all(ctx, userID)
	if err != nil {
		return nil, err
	}
	q := grams(query)
	now := time.Now()
	type hit struct {
		m    *Memory
		rank float64
	}
	var hits []hit
	for _, m := range all {
		if m.Kind == "profile" {
			continue
		}
		if rel, rank := score(m, q, query, now); rel > 0.15 {
			hits = append(hits, hit{m, rank})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].rank > hits[j].rank })
	if len(hits) > n {
		hits = hits[:n]
	}
	out := make([]*Memory, len(hits))
	for i, h := range hits {
		out[i] = h.m
		s.db.ExecContext(ctx, `UPDATE ai_memory SET hits = hits + 1, used_at = ? WHERE id = ?`, now.UnixMilli(), h.m.ID)
	}
	return out, nil
}

// Search ranks every memory (optionally of one kind) against a query; empty query = newest.
func (s memStore) Search(ctx context.Context, userID int64, query, kind string, limit int) ([]map[string]any, error) {
	all, err := s.all(ctx, userID)
	if err != nil {
		return nil, err
	}
	q := grams(query)
	now := time.Now()
	type hit struct {
		m    *Memory
		rank float64
	}
	var hits []hit
	for _, m := range all {
		if kind != "" && m.Kind != kind {
			continue
		}
		rel, rank := score(m, q, query, now)
		if strings.TrimSpace(query) != "" && rel <= 0.1 {
			continue
		}
		hits = append(hits, hit{m, rank})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].rank != hits[j].rank {
			return hits[i].rank > hits[j].rank
		}
		return hits[i].m.updated > hits[j].m.updated
	})
	out := []map[string]any{}
	for i, h := range hits {
		if i >= limit {
			break
		}
		out = append(out, map[string]any{"id": h.m.ID, "kind": h.m.Kind, "text": h.m.Text, "tags": h.m.Tags,
			"updated": h.m.UpdatedAt[:10], "score": math.Round(h.rank*100) / 100})
	}
	return out, nil
}

// Save adds a memory, or updates a near-duplicate of the same kind (similarity ≥ 0.72) or the one `replaces` names.
func (s memStore) Save(ctx context.Context, userID int64, text, kind string, tags []string, replaces int64, by string) (*Memory, string, error) {
	text = strings.TrimSpace(text)
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300])
	}
	if text == "" {
		return nil, "", model.Errorf(model.CodeBadRequest, "记忆内容是空的")
	}
	if !validKind(kind) {
		return nil, "", model.Errorf(model.CodeBadRequest, "记忆类型只能是 %s", strings.Join(MemoryKinds, " / "))
	}
	var clean []string
	seen := map[string]bool{}
	for _, t := range tags {
		if t = strings.TrimSpace(t); t != "" && !seen[t] && len(clean) < 6 {
			seen[t] = true
			clean = append(clean, t)
		}
	}
	if clean == nil {
		clean = []string{}
	}
	all, err := s.all(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	var hit *Memory
	for _, m := range all {
		if replaces > 0 && m.ID == replaces {
			hit = m
			break
		}
	}
	if replaces > 0 && hit == nil {
		return nil, "", model.Errorf(model.CodeNotFound, "没有记忆 %d", replaces)
	}
	if hit == nil {
		for _, m := range all {
			if m.Kind == kind && similar(m.Text, text) >= 0.72 {
				hit = m
				break
			}
		}
	}
	now := time.Now().UnixMilli()
	if hit != nil {
		if len(clean) == 0 {
			clean = hit.Tags
		}
		tj, _ := json.Marshal(clean)
		if _, err := s.db.ExecContext(ctx, `UPDATE ai_memory SET text = ?, kind = ?, tags = ?, by = ?, updated_at = ? WHERE id = ?`, text, kind, string(tj), by, now, hit.ID); err != nil {
			return nil, "", err
		}
		hit.Text, hit.Kind, hit.Tags, hit.By, hit.updated, hit.UpdatedAt = text, kind, clean, by, now, msTime(now)
		return hit, "updated", nil
	}
	profiles := 0
	for _, m := range all {
		if m.Kind == "profile" {
			profiles++
		}
	}
	if kind == "profile" && profiles >= maxProfile {
		return nil, "", model.Errorf(model.CodeConflict, "核心画像已有 %d 条：合并或用 replaces 替换一条，或存成 fact", maxProfile)
	}
	tj, _ := json.Marshal(clean)
	res, err := s.db.ExecContext(ctx, `INSERT INTO ai_memory (user_id, kind, text, tags, by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		userID, kind, text, string(tj), by, now, now)
	if err != nil {
		return nil, "", err
	}
	id, _ := res.LastInsertId()
	// over the cap: drop the least useful archival memories (never recalled, oldest)
	if len(all)+1 > maxMemories {
		s.db.ExecContext(ctx, `DELETE FROM ai_memory WHERE id IN (SELECT id FROM ai_memory WHERE user_id = ? AND kind != 'profile' ORDER BY hits, updated_at LIMIT ?)`,
			userID, len(all)+1-maxMemories)
	}
	return &Memory{ID: id, Kind: kind, Text: text, Tags: clean, By: by, CreatedAt: msTime(now), UpdatedAt: msTime(now), updated: now}, "added", nil
}

// Forget deletes one memory; false when it was not there.
func (s memStore) Forget(ctx context.Context, userID, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ai_memory WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// List is every memory for the Memory pane: profile first, then newest.
func (s memStore) List(ctx context.Context, userID int64) ([]*Memory, error) {
	all, err := s.all(ctx, userID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(all, func(i, j int) bool {
		pi, pj := all[i].Kind == "profile", all[j].Kind == "profile"
		if pi != pj {
			return pi
		}
		return all[i].updated > all[j].updated
	})
	if all == nil {
		all = []*Memory{}
	}
	return all, nil
}

func memLine(m *Memory) string {
	s := fmt.Sprintf("[%d", m.ID)
	if m.Kind != "profile" {
		s += " " + m.Kind
	}
	s += "] " + m.Text
	if len(m.Tags) > 0 {
		s += "  #" + strings.Join(m.Tags, " #")
	}
	return s
}

func msTime(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339) }
