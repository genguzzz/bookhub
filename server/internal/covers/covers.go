// Package covers stores cover images by content hash (data/covers/<h[0:2]>/<hash><ext>) and serves
// thumbnails at fixed widths, generated on demand and cached (data/covers/thumbs/<w>/<hash>.jpg).
package covers

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"bookhub/internal/imaging"
	"bookhub/internal/model"
)

// Widths are the thumbnail sizes clients may ask for (docs/API.md CoverRef).
var Widths = []int{160, 320, 640}

type Store struct {
	dir string
	db  *sql.DB
}

func New(dir string, db *sql.DB) *Store { return &Store{dir: dir, db: db} }

type Cover struct {
	ID     int64
	Hash   string
	Ext    string
	Width  int
	Height int
	Color  *string
}

// Save stores an image and returns its cover id (an existing row when the same image is stored).
func (s *Store) Save(ctx context.Context, data []byte, ext, source string) (int64, error) {
	img, err := imaging.Decode(data)
	if err != nil {
		return 0, model.Errorf(model.CodeBadRequest, "封面不是可识别的图片").Wrap(err)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	var id int64
	err = s.db.QueryRowContext(ctx, `SELECT id FROM cover WHERE hash = ?`, hash).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if ext == "" || ext == ".jpeg" {
		ext = ".jpg"
	}
	p := s.path(hash, ext)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return 0, err
	}
	b := img.Bounds()
	color := imaging.AverageColor(img)
	res, err := s.db.ExecContext(ctx, `INSERT INTO cover (hash, ext, source, width, height, color) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (hash) DO NOTHING`, hash, ext, source, b.Dx(), b.Dy(), color)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		err = s.db.QueryRowContext(ctx, `SELECT id FROM cover WHERE hash = ?`, hash).Scan(&id)
		return id, err
	}
	return res.LastInsertId()
}

func (s *Store) path(hash, ext string) string {
	return filepath.Join(s.dir, hash[:2], hash+ext)
}

func (s *Store) Get(ctx context.Context, id int64) (*Cover, error) {
	c := Cover{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT hash, ext, width, height, color FROM cover WHERE id = ?`, id).Scan(&c.Hash, &c.Ext, &c.Width, &c.Height, &c.Color)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeNotFound, "没有这张封面")
	}
	return &c, err
}

// File returns the path and MIME type of the cover at width w (0 = original), creating the
// thumbnail when it does not exist yet.
func (s *Store) File(ctx context.Context, id int64, w int) (string, string, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return "", "", err
	}
	orig := s.path(c.Hash, c.Ext)
	if w <= 0 || w >= c.Width {
		return orig, mimeOf(c.Ext), nil
	}
	allowed := false
	for _, x := range Widths {
		if x == w {
			allowed = true
		}
	}
	if !allowed {
		return "", "", model.Errorf(model.CodeBadRequest, "缩略图宽度只能是 160、320 或 640")
	}
	thumb := filepath.Join(s.dir, "thumbs", fmt.Sprint(w), c.Hash+".jpg")
	if _, err := os.Stat(thumb); err == nil {
		return thumb, "image/jpeg", nil
	}
	data, err := os.ReadFile(orig)
	if err != nil {
		return "", "", fmt.Errorf("cover %d original missing: %w", id, err)
	}
	img, err := imaging.Decode(data)
	if err != nil {
		return "", "", err
	}
	out, err := imaging.JPEG(imaging.ResizeWidth(img, w))
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Dir(thumb), 0o755); err != nil {
		return "", "", err
	}
	tmp := thumb + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return "", "", err
	}
	return thumb, "image/jpeg", os.Rename(tmp, thumb)
}

func mimeOf(ext string) string {
	switch ext {
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return "image/jpeg"
}

// Ref builds the CoverRef of docs/API.md.
func Ref(id int64, hash string, w, h int, color *string) *model.CoverRef {
	return &model.CoverRef{URL: fmt.Sprintf("/api/covers/%d?v=%s", id, hash[:8]), Width: w, Height: h, Color: color}
}
