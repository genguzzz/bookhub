// Package store holds small DB-backed stores shared across packages.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"bookhub/internal/model"
)

// SourceStore implements model.SourceStore on table source_state.
type SourceStore struct{ db *sql.DB }

func NewSourceStore(db *sql.DB) *SourceStore { return &SourceStore{db: db} }

func (s *SourceStore) Get(ctx context.Context, sourceID, key string, dst any) (bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM source_state WHERE source_id = ? AND key = ?`, sourceID, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), dst)
}

func (s *SourceStore) Put(ctx context.Context, sourceID, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO source_state (source_id, key, value, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (source_id, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		sourceID, key, string(b), time.Now().Unix())
	return err
}

func (s *SourceStore) Delete(ctx context.Context, sourceID, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM source_state WHERE source_id = ? AND key = ?`, sourceID, key)
	return err
}

var _ model.SourceStore = (*SourceStore)(nil)
