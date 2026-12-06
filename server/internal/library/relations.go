package library

import (
	"context"

	"bookhub/internal/model"
)

// Series relations (docs/DESIGN.md §3 "Works, volumes and chapters"): sequel / prequel / spin-off / side story / adaptation / related.
// Each relation is stored from both sides; inverse gives the other side's kind.
var relationKinds = map[string]string{
	"sequel": "prequel", "prequel": "sequel", "spin_off": "spin_off", "side_story": "side_story",
	"adaptation": "adaptation", "other": "other",
}

func (m *Manager) seriesRelations(ctx context.Context, userID, id int64) ([]model.SeriesRelation, error) {
	out := []model.SeriesRelation{}
	rows, err := m.db.QueryContext(ctx, `SELECT r.related_id, r.kind FROM series_relation r JOIN series s ON s.id = r.related_id
		WHERE r.series_id = ? ORDER BY CASE r.kind WHEN 'prequel' THEN 0 WHEN 'sequel' THEN 1 ELSE 2 END, s.sort_name`, id)
	if err != nil {
		return nil, err
	}
	var ids []int64
	kinds := map[int64]string{}
	for rows.Next() {
		var rid int64
		var kind string
		if err := rows.Scan(&rid, &kind); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, rid)
		kinds[rid] = kind
	}
	rows.Close()
	sums, err := m.seriesSummaries(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	by := map[int64]model.SeriesSummary{}
	for _, s := range sums {
		by[s.ID] = s
	}
	for _, rid := range ids {
		if s, ok := by[rid]; ok {
			out = append(out, model.SeriesRelation{Kind: kinds[rid], Series: s})
		}
	}
	return out, nil
}

// SetSeriesRelation records "related is <kind> of id" (sequel = related continues id) and the inverse.
func (m *Manager) SetSeriesRelation(ctx context.Context, userID, id, related int64, kind string) (*model.Series, error) {
	inv, ok := relationKinds[kind]
	if !ok {
		return nil, model.Errorf(model.CodeBadRequest, "不支持的关联类型：%s", kind)
	}
	if id == related {
		return nil, model.Errorf(model.CodeBadRequest, "不能关联到自己")
	}
	var n int
	m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM series WHERE id IN (?, ?)`, id, related).Scan(&n)
	if n != 2 {
		return nil, model.Errorf(model.CodeNotFound, "没有这个系列")
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	const up = `INSERT INTO series_relation (series_id, related_id, kind) VALUES (?, ?, ?)
		ON CONFLICT (series_id, related_id) DO UPDATE SET kind = excluded.kind`
	if _, err := tx.ExecContext(ctx, up, id, related, kind); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, up, related, id, inv); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return m.Series(ctx, userID, id)
}

func (m *Manager) DeleteSeriesRelation(ctx context.Context, userID, id, related int64) (*model.Series, error) {
	if _, err := m.db.ExecContext(ctx, `DELETE FROM series_relation WHERE (series_id = ? AND related_id = ?) OR (series_id = ? AND related_id = ?)`,
		id, related, related, id); err != nil {
		return nil, err
	}
	return m.Series(ctx, userID, id)
}
