package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"bookhub/internal/covers"
	"bookhub/internal/model"
)

type SmartRule struct {
	All []RuleTerm `json:"all"`
}

type RuleTerm struct {
	Field string          `json:"field"` // tag | person | series | library | format | language | status | addedWithinDays
	Op    string          `json:"op"`    // is | not
	Value json.RawMessage `json:"value"` // string | number
}

func (t RuleTerm) str() string {
	var s string
	if json.Unmarshal(t.Value, &s) == nil {
		return s
	}
	var f float64
	if json.Unmarshal(t.Value, &f) == nil {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return string(t.Value)
}

type Collection struct {
	ID        int64            `json:"id"`
	Name      string           `json:"name"`
	Kind      string           `json:"kind"`
	Shared    bool             `json:"shared"`
	Rule      *SmartRule       `json:"rule"`
	BookCount int              `json:"bookCount"`
	Covers    []model.CoverRef `json:"covers"`
	UpdatedAt time.Time        `json:"updatedAt"`
}

// ruleSQL compiles a smart rule into a condition over book b.
func ruleSQL(r *SmartRule, userID int64) (string, []any, error) {
	w := &where{}
	if r == nil || len(r.All) == 0 {
		return "1=1", nil, nil
	}
	for _, t := range r.All {
		v := t.str()
		var c string
		var a []any
		switch t.Field {
		case "tag":
			c, a = tagCond(v)
		case "person":
			c, a = personCond(v)
		case "series":
			if id, err := strconv.ParseInt(v, 10, 64); err == nil {
				c, a = "b.series_id = ?", []any{id}
			} else {
				c, a = "EXISTS (SELECT 1 FROM series s WHERE s.id = b.series_id AND s.name = ?)", []any{v}
			}
		case "library": // id, or the library's name as the UI shows it
			if id, err := strconv.ParseInt(v, 10, 64); err == nil {
				c, a = "b.library_id = ?", []any{id}
			} else {
				c, a = "b.library_id IN (SELECT id FROM library WHERE name = ? COLLATE NOCASE)", []any{strings.TrimSpace(v)}
			}
		case "format": // format id; the UI shows it upper case (EPUB)
			c, a = "EXISTS (SELECT 1 FROM book_file f WHERE f.book_id = b.id AND f.format = ?)", []any{strings.ToLower(strings.TrimSpace(v))}
		case "language":
			c, a = "b.language = ?", []any{v}
		case "status":
			var err error
			if c, a, err = statusCond(v, userID); err != nil {
				return "", nil, err
			}
		case "addedWithinDays":
			days, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return "", nil, model.Errorf(model.CodeBadRequest, "addedWithinDays 需要数字")
			}
			c, a = "b.added_at >= ?", []any{time.Now().Add(-time.Duration(days*24) * time.Hour).Unix()}
		default:
			return "", nil, model.Errorf(model.CodeBadRequest, "智能书单不支持条件：%s", t.Field)
		}
		switch t.Op {
		case "is", "":
		case "not":
			c = "NOT (" + c + ")"
		default:
			return "", nil, model.Errorf(model.CodeBadRequest, "条件只能是 is 或 not")
		}
		w.add(c, a...)
	}
	return w.sql(), w.args, nil
}

type collRow struct {
	id, owner int64
	name      string
	kind      string
	shared    bool
	rule      *SmartRule
	updated   int64
}

func (m *Manager) collRow(ctx context.Context, userID, id int64) (*collRow, error) {
	var c collRow
	var owner sql.NullInt64
	var rule sql.NullString
	err := m.db.QueryRowContext(ctx, `SELECT id, user_id, name, kind, shared, rule, updated_at FROM collection WHERE id = ? AND (user_id = ? OR shared = 1)`, id, userID).
		Scan(&c.id, &owner, &c.name, &c.kind, &c.shared, &rule, &c.updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "没有这个书单")
	}
	if err != nil {
		return nil, err
	}
	c.owner = owner.Int64
	if rule.Valid {
		json.Unmarshal([]byte(rule.String), &c.rule)
	}
	return &c, nil
}

// collectionCond is the book condition of a collection (manual: membership, smart: its rule).
func (m *Manager) collectionCond(ctx context.Context, userID, id int64) (string, []any, bool, error) {
	c, err := m.collRow(ctx, userID, id)
	if err != nil {
		return "", nil, false, err
	}
	if c.kind == "manual" {
		return "EXISTS (SELECT 1 FROM collection_item ci WHERE ci.collection_id = ? AND ci.book_id = b.id)", []any{id}, true, nil
	}
	s, a, err := ruleSQL(c.rule, userID)
	return s, a, false, err
}

func (m *Manager) toCollection(ctx context.Context, userID int64, c *collRow) (*Collection, error) {
	out := &Collection{ID: c.id, Name: c.name, Kind: c.kind, Shared: c.shared, Rule: c.rule, UpdatedAt: unix(c.updated), Covers: []model.CoverRef{}}
	cond, args, manual, err := m.collectionCond(ctx, userID, c.id)
	if err != nil {
		return nil, err
	}
	// items outside the user's library are hidden (a shared list shows each user their own books of it)
	cond = member + " AND " + cond
	args = append([]any{userID}, args...)
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book b WHERE b.deleted_at IS NULL AND `+cond, args...).Scan(&out.BookCount)
	order := "b.added_at DESC"
	if manual {
		order = fmt.Sprintf("(SELECT position FROM collection_item ci WHERE ci.collection_id = %d AND ci.book_id = b.id)", c.id)
	}
	rows, err := m.db.QueryContext(ctx, `SELECT c.id, c.hash, c.width, c.height, c.color FROM book b JOIN cover c ON c.id = b.cover_id
		WHERE b.deleted_at IS NULL AND `+cond+` ORDER BY `+order+` LIMIT 4`, args...)
	if err == nil {
		for rows.Next() {
			var id int64
			var hash string
			var w, h int
			var color sql.NullString
			rows.Scan(&id, &hash, &w, &h, &color)
			out.Covers = append(out.Covers, *covers.Ref(id, hash, w, h, strp(color)))
		}
		rows.Close()
	}
	return out, nil
}

func (m *Manager) Collections(ctx context.Context, userID int64) ([]*Collection, error) {
	ids, err := collectIDs(m.db.QueryContext(ctx, `SELECT id FROM collection WHERE user_id = ? OR shared = 1 ORDER BY name`, userID))
	if err != nil {
		return nil, err
	}
	out := []*Collection{}
	for _, id := range ids {
		c, err := m.collRow(ctx, userID, id)
		if err != nil {
			return nil, err
		}
		cc, err := m.toCollection(ctx, userID, c)
		if err != nil {
			return nil, err
		}
		out = append(out, cc)
	}
	return out, nil
}

type CollectionInput struct {
	Name   *string    `json:"name"`
	Kind   *string    `json:"kind"`
	Shared *bool      `json:"shared"`
	Rule   *SmartRule `json:"rule"`
}

func (m *Manager) CreateCollection(ctx context.Context, userID int64, in CollectionInput) (*Collection, error) {
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		return nil, model.Errorf(model.CodeBadRequest, "书单名称不能为空")
	}
	kind := "manual"
	if in.Kind != nil {
		kind = *in.Kind
	}
	if kind != "manual" && kind != "smart" {
		return nil, model.Errorf(model.CodeBadRequest, "书单类型只能是 manual 或 smart")
	}
	var rule any
	if kind == "smart" {
		if in.Rule == nil {
			return nil, model.Errorf(model.CodeBadRequest, "智能书单需要条件")
		}
		if _, _, err := ruleSQL(in.Rule, userID); err != nil {
			return nil, err
		}
		rule = toJSON(in.Rule)
	}
	shared := in.Shared != nil && *in.Shared
	now := time.Now().Unix()
	res, err := m.db.ExecContext(ctx, `INSERT INTO collection (user_id, shared, name, kind, rule, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		userID, shared, strings.TrimSpace(*in.Name), kind, rule, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	c, err := m.collRow(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	return m.toCollection(ctx, userID, c)
}

func (m *Manager) ownCollection(ctx context.Context, userID, id int64) (*collRow, error) {
	c, err := m.collRow(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if c.owner != userID {
		return nil, model.Errorf(model.CodeForbidden, "只能修改自己的书单")
	}
	return c, nil
}

func (m *Manager) UpdateCollection(ctx context.Context, userID, id int64, in CollectionInput) (*Collection, error) {
	c, err := m.ownCollection(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		if strings.TrimSpace(*in.Name) == "" {
			return nil, model.Errorf(model.CodeBadRequest, "书单名称不能为空")
		}
		c.name = strings.TrimSpace(*in.Name)
	}
	if in.Shared != nil {
		c.shared = *in.Shared
	}
	var rule any
	if c.rule != nil {
		rule = toJSON(c.rule)
	}
	if in.Rule != nil {
		if c.kind != "smart" {
			return nil, model.Errorf(model.CodeBadRequest, "只有智能书单有条件")
		}
		if _, _, err := ruleSQL(in.Rule, userID); err != nil {
			return nil, err
		}
		c.rule = in.Rule
		rule = toJSON(in.Rule)
	}
	if _, err := m.db.ExecContext(ctx, `UPDATE collection SET name = ?, shared = ?, rule = ?, updated_at = ? WHERE id = ?`, c.name, c.shared, rule, time.Now().Unix(), id); err != nil {
		return nil, err
	}
	c, err = m.collRow(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	return m.toCollection(ctx, userID, c)
}

func (m *Manager) DeleteCollection(ctx context.Context, userID, id int64) error {
	if _, err := m.ownCollection(ctx, userID, id); err != nil {
		return err
	}
	_, err := m.db.ExecContext(ctx, `DELETE FROM collection WHERE id = ?`, id)
	return err
}

func (m *Manager) manualCollection(ctx context.Context, userID, id int64) error {
	c, err := m.collRow(ctx, userID, id)
	if err != nil {
		return err
	}
	if c.kind != "manual" {
		return model.Errorf(model.CodeBadRequest, "智能书单的内容由条件决定")
	}
	if c.owner != userID && !c.shared {
		return model.Errorf(model.CodeForbidden, "只能修改自己的书单")
	}
	return nil
}

func (m *Manager) AddToCollection(ctx context.Context, userID, id int64, bookIDs []int64) error {
	if err := m.manualCollection(ctx, userID, id); err != nil {
		return err
	}
	var pos int
	m.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) FROM collection_item WHERE collection_id = ?`, id).Scan(&pos)
	for _, b := range bookIDs {
		pos++
		// only books of the user's library
		if _, err := m.db.ExecContext(ctx, `INSERT OR IGNORE INTO collection_item (collection_id, book_id, position) SELECT ?, b.id, ? FROM book b WHERE b.id = ? AND `+member, id, pos, b, userID); err != nil {
			return err
		}
	}
	m.db.ExecContext(ctx, `UPDATE collection SET updated_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return nil
}

func (m *Manager) RemoveFromCollection(ctx context.Context, userID, id int64, bookIDs []int64) error {
	if err := m.manualCollection(ctx, userID, id); err != nil {
		return err
	}
	if len(bookIDs) == 0 {
		return nil
	}
	_, err := m.db.ExecContext(ctx, `DELETE FROM collection_item WHERE collection_id = ? AND book_id IN (`+placeholders(len(bookIDs))+`)`, append([]any{id}, int64Args(bookIDs)...)...)
	m.db.ExecContext(ctx, `UPDATE collection SET updated_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

func (m *Manager) OrderCollection(ctx context.Context, userID, id int64, bookIDs []int64) error {
	if err := m.manualCollection(ctx, userID, id); err != nil {
		return err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, b := range bookIDs {
		if _, err := tx.ExecContext(ctx, `UPDATE collection_item SET position = ? WHERE collection_id = ? AND book_id = ?`, i+1, id, b); err != nil {
			return err
		}
	}
	return tx.Commit()
}
