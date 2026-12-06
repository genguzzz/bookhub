package library

// Share links (docs/DESIGN.md §15 "Share links"): a book, a series or a collection opened at /s/{token} without an account.
// The token is the only key (16 random base62 characters); a password (bcrypt) and an expiry are optional. Public
// cover and file URLs name the share and check that the cover or file belongs to it, so a link never opens anything
// else in the library. Revoking deletes the row.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"bookhub/internal/model"
)

type ShareInput struct {
	Kind     string `json:"kind"`     // book | series | collection
	TargetID int64  `json:"targetId"` //
	// ExpiresIn in seconds; 0 or absent = never.
	ExpiresIn     int64   `json:"expiresIn"`
	AllowDownload *bool   `json:"allowDownload"`
	Password      *string `json:"password"` // "" or absent = none
}

type SharePatch struct {
	ExpiresIn     *int64  `json:"expiresIn"` // 0 = never; absent = unchanged
	AllowDownload *bool   `json:"allowDownload"`
	Password      *string `json:"password"` // "" = remove; absent = unchanged
}

const tokenChars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func newToken() (string, error) {
	b := make([]byte, 16)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(tokenChars))))
		if err != nil {
			return "", err
		}
		b[i] = tokenChars[n.Int64()]
	}
	return string(b), nil
}

type shareRow struct {
	id, targetID, userID int64
	token, kind          string
	allowDownload        bool
	pwHash               sql.NullString
	expiresAt, lastView  sql.NullInt64
	views                int
	createdAt            int64
	owner                string
}

const shareCols = `s.id, s.token, s.kind, s.target_id, s.user_id, s.allow_download, s.password_hash, s.expires_at, s.views, s.last_viewed_at, s.created_at, u.name`

func scanShare(sc interface{ Scan(...any) error }) (*shareRow, error) {
	var r shareRow
	err := sc.Scan(&r.id, &r.token, &r.kind, &r.targetID, &r.userID, &r.allowDownload, &r.pwHash, &r.expiresAt, &r.views, &r.lastView, &r.createdAt, &r.owner)
	return &r, err
}

func (r *shareRow) expired() bool {
	return r.expiresAt.Valid && time.Now().Unix() >= r.expiresAt.Int64
}

// key is what a password share's public URLs carry (?k=): derived from the token and the password hash, so changing
// the password ends old keys.
func (r *shareRow) key() string {
	if !r.pwHash.Valid {
		return ""
	}
	sum := sha256.Sum256([]byte(r.token + ":" + r.pwHash.String))
	return hex.EncodeToString(sum[:12])
}

// target checks the user may share it and gives its title and cover.
func (m *Manager) shareTarget(ctx context.Context, userID int64, kind string, id int64) (string, *model.CoverRef, error) {
	switch kind {
	case "book":
		sums, err := m.Summaries(ctx, userID, []int64{id})
		if err != nil || len(sums) == 0 {
			return "", nil, model.Errorf(model.CodeNotFound, "未找到这本书")
		}
		return sums[0].Title, sums[0].Cover, nil
	case "collection":
		c, err := m.collRow(ctx, userID, id)
		if err != nil {
			return "", nil, err
		}
		var cover *model.CoverRef
		if p, err := m.Books(ctx, userID, BookQuery{Collection: fmt.Sprint(id), Limit: 1}); err == nil && len(p.Items) > 0 {
			cover = p.Items[0].Cover
		}
		return c.name, cover, nil
	case "series":
		sums, err := m.seriesSummaries(ctx, userID, []int64{id})
		if err != nil || len(sums) == 0 {
			return "", nil, model.Errorf(model.CodeNotFound, "未找到这个系列")
		}
		return sums[0].Name, sums[0].Cover, nil
	}
	return "", nil, model.Errorf(model.CodeBadRequest, "只能分享书、系列或书单")
}

func (m *Manager) toShare(ctx context.Context, userID int64, r *shareRow) *model.Share {
	s := &model.Share{ID: r.id, Token: r.token, URL: m.cfg.BaseURL + "/s/" + r.token, Kind: r.kind, TargetID: r.targetID,
		AllowDownload: r.allowDownload, HasPassword: r.pwHash.Valid, Views: r.views, CreatedAt: time.Unix(r.createdAt, 0).UTC(), CreatedBy: r.owner,
		Expired: r.expired()}
	if r.expiresAt.Valid {
		t := time.Unix(r.expiresAt.Int64, 0).UTC()
		s.ExpiresAt = &t
	}
	if r.lastView.Valid {
		t := time.Unix(r.lastView.Int64, 0).UTC()
		s.LastViewedAt = &t
	}
	s.Title, s.Cover, _ = m.shareTarget(ctx, r.userID, r.kind, r.targetID)
	if s.Title == "" {
		s.Title = "（已删除）"
	}
	return s
}

func (m *Manager) CreateShare(ctx context.Context, userID int64, in ShareInput) (*model.Share, error) {
	if _, _, err := m.shareTarget(ctx, userID, in.Kind, in.TargetID); err != nil {
		return nil, err
	}
	if in.ExpiresIn < 0 {
		return nil, model.Errorf(model.CodeBadRequest, "过期时间不对")
	}
	token, err := newToken()
	if err != nil {
		return nil, err
	}
	var expires, hash any
	if in.ExpiresIn > 0 {
		expires = time.Now().Unix() + in.ExpiresIn
	}
	if in.Password != nil && strings.TrimSpace(*in.Password) != "" {
		h, err := bcrypt.GenerateFromPassword([]byte(strings.TrimSpace(*in.Password)), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		hash = string(h)
	}
	allow := in.AllowDownload == nil || *in.AllowDownload
	res, err := m.db.ExecContext(ctx, `INSERT INTO share (token, kind, target_id, user_id, allow_download, password_hash, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		token, in.Kind, in.TargetID, userID, allow, hash, expires, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	log.Info("share created", "share", id, "kind", in.Kind, "target", in.TargetID, "expires", in.ExpiresIn, "password", hash != nil)
	return m.Share(ctx, userID, true, id)
}

// Shares lists the user's shares (an admin: everyone's), newest first; kind/target narrow it to one book or list.
func (m *Manager) Shares(ctx context.Context, userID int64, admin bool, kind string, targetID int64) ([]*model.Share, error) {
	q := `SELECT ` + shareCols + ` FROM share s JOIN user u ON u.id = s.user_id WHERE 1 = 1`
	args := []any{}
	if !admin {
		q += ` AND s.user_id = ?`
		args = append(args, userID)
	}
	if kind != "" {
		q += ` AND s.kind = ? AND s.target_id = ?`
		args = append(args, kind, targetID)
	}
	rows, err := m.db.QueryContext(ctx, q+` ORDER BY s.created_at DESC, s.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	var list []*shareRow
	for rows.Next() {
		r, err := scanShare(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	rows.Close()
	out := make([]*model.Share, 0, len(list))
	for _, r := range list {
		out = append(out, m.toShare(ctx, userID, r))
	}
	return out, nil
}

func (m *Manager) shareRowByID(ctx context.Context, userID int64, admin bool, id int64) (*shareRow, error) {
	r, err := scanShare(m.db.QueryRowContext(ctx, `SELECT `+shareCols+` FROM share s JOIN user u ON u.id = s.user_id WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !admin && r.userID != userID) {
		return nil, model.Errorf(model.CodeNotFound, "没有这个分享")
	}
	return r, err
}

func (m *Manager) Share(ctx context.Context, userID int64, admin bool, id int64) (*model.Share, error) {
	r, err := m.shareRowByID(ctx, userID, admin, id)
	if err != nil {
		return nil, err
	}
	return m.toShare(ctx, userID, r), nil
}

func (m *Manager) UpdateShare(ctx context.Context, userID int64, admin bool, id int64, p SharePatch) (*model.Share, error) {
	if _, err := m.shareRowByID(ctx, userID, admin, id); err != nil {
		return nil, err
	}
	set := func(col string, v any) error {
		_, err := m.db.ExecContext(ctx, `UPDATE share SET `+col+` = ? WHERE id = ?`, v, id)
		return err
	}
	if p.ExpiresIn != nil {
		var v any
		if *p.ExpiresIn > 0 {
			v = time.Now().Unix() + *p.ExpiresIn
		}
		if err := set("expires_at", v); err != nil {
			return nil, err
		}
	}
	if p.AllowDownload != nil {
		if err := set("allow_download", *p.AllowDownload); err != nil {
			return nil, err
		}
	}
	if p.Password != nil {
		var v any
		if pw := strings.TrimSpace(*p.Password); pw != "" {
			h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
			if err != nil {
				return nil, err
			}
			v = string(h)
		}
		if err := set("password_hash", v); err != nil {
			return nil, err
		}
	}
	return m.Share(ctx, userID, admin, id)
}

func (m *Manager) DeleteShare(ctx context.Context, userID int64, admin bool, id int64) error {
	if _, err := m.shareRowByID(ctx, userID, admin, id); err != nil {
		return err
	}
	_, err := m.db.ExecContext(ctx, `DELETE FROM share WHERE id = ?`, id)
	log.Info("share revoked", "share", id)
	return err
}

// ---------- public side ----------

// openShare finds a live share by token and checks the password (pw) or the key (key) a password share needs.
func (m *Manager) openShare(ctx context.Context, token, pw, key string) (*shareRow, error) {
	r, err := scanShare(m.db.QueryRowContext(ctx, `SELECT `+shareCols+` FROM share s JOIN user u ON u.id = s.user_id WHERE s.token = ?`, token))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeShareExpired, "这个分享链接已失效")
	}
	if err != nil {
		return nil, err
	}
	if r.expired() {
		return nil, model.Errorf(model.CodeShareExpired, "这个分享链接已过期")
	}
	if r.pwHash.Valid {
		ok := (key != "" && key == r.key()) || (pw != "" && bcrypt.CompareHashAndPassword([]byte(r.pwHash.String), []byte(pw)) == nil)
		if !ok {
			msg := "这个分享需要密码"
			if pw != "" {
				msg = "密码不对"
			}
			return nil, model.Errorf(model.CodeSharePassword, "%s", msg)
		}
	}
	return r, nil
}

func (r *shareRow) publicURL(path string) string {
	u := "/api/public/shares/" + r.token + path
	if k := r.key(); k != "" {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + "k=" + k
	}
	return u
}

// shareBooks is the book ids a share opens: its book, or its list's books (owner's view, up to 500).
func (m *Manager) shareBooks(ctx context.Context, r *shareRow) ([]int64, error) {
	if r.kind == "book" {
		return []int64{r.targetID}, nil
	}
	if r.kind == "series" {
		return collectIDs(m.db.QueryContext(ctx, `SELECT id FROM book WHERE series_id = ? AND deleted_at IS NULL
			ORDER BY series_index IS NULL, series_index, sort_title`, r.targetID))
	}
	ids := []int64{}
	for off := 0; off < 500; off += 200 {
		p, err := m.Books(ctx, r.userID, BookQuery{Collection: fmt.Sprint(r.targetID), Offset: off, Limit: 200})
		if err != nil {
			return nil, err
		}
		for _, b := range p.Items {
			ids = append(ids, b.ID)
		}
		if len(p.Items) < 200 {
			break
		}
	}
	return ids, nil
}

func (m *Manager) inShare(ctx context.Context, r *shareRow, bookID int64) error {
	ids, err := m.shareBooks(ctx, r)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if id == bookID {
			return nil
		}
	}
	return model.Errorf(model.CodeNotFound, "分享里没有这本书")
}

// PublicShare is the share page's data; a view is counted.
func (m *Manager) PublicShare(ctx context.Context, token, pw, key string) (*model.PublicShare, error) {
	r, err := m.openShare(ctx, token, pw, key)
	if err != nil {
		return nil, err
	}
	m.db.ExecContext(ctx, `UPDATE share SET views = views + 1, last_viewed_at = ? WHERE id = ?`, time.Now().Unix(), r.id)
	out := &model.PublicShare{Token: r.token, Kind: r.kind, SharedBy: r.owner, AllowDownload: r.allowDownload, Key: r.key()}
	if r.expiresAt.Valid {
		t := time.Unix(r.expiresAt.Int64, 0).UTC()
		out.ExpiresAt = &t
	}
	if r.kind == "book" {
		b, err := m.publicBook(ctx, r, r.targetID)
		if err != nil {
			return nil, err
		}
		out.Book, out.Title = b, b.Title
		return out, nil
	}
	if r.kind == "series" {
		ps, err := m.publicSeries(ctx, r)
		if err != nil {
			return nil, err
		}
		out.Series, out.Title = ps, ps.Name
		return out, nil
	}
	c, err := m.collRow(ctx, r.userID, r.targetID)
	if err != nil {
		return nil, model.Errorf(model.CodeShareExpired, "分享的书单已删除")
	}
	pc := &model.PublicCollection{Name: c.name, Books: []model.PublicBookCard{}}
	ids, err := m.shareBooks(ctx, r)
	if err != nil {
		return nil, err
	}
	sums, err := m.Summaries(ctx, r.userID, ids)
	if err != nil {
		return nil, err
	}
	pc.Books = m.publicCards(ctx, r, sums)
	out.Collection, out.Title = pc, c.name
	return out, nil
}

func (m *Manager) publicCards(ctx context.Context, r *shareRow, sums []model.BookSummary) []model.PublicBookCard {
	out := []model.PublicBookCard{}
	for _, b := range sums {
		card := model.PublicBookCard{ID: b.ID, Kind: b.Kind, Title: b.Title, Authors: []string{}, CoverURL: m.publicCover(ctx, r, b.ID),
			Unit: b.Unit, Volume: b.Volume}
		if b.Series != nil {
			card.Index = b.Series.Index
		}
		for _, a := range b.Authors {
			card.Authors = append(card.Authors, a.Name)
		}
		out = append(out, card)
	}
	return out
}

func (m *Manager) publicSeries(ctx context.Context, r *shareRow) (*model.PublicSeries, error) {
	sums, err := m.seriesSummaries(ctx, r.userID, []int64{r.targetID})
	if err != nil || len(sums) == 0 {
		return nil, model.Errorf(model.CodeShareExpired, "分享的系列已删除")
	}
	s := sums[0]
	ps := &model.PublicSeries{Name: s.Name, Status: s.Status, Authors: []string{}}
	var desc sql.NullString
	m.db.QueryRowContext(ctx, `SELECT description FROM series WHERE id = ?`, r.targetID).Scan(&desc)
	ps.Description = strp(desc)
	for _, a := range s.Authors {
		ps.Authors = append(ps.Authors, a.Name)
	}
	ids, err := m.shareBooks(ctx, r)
	if err != nil {
		return nil, err
	}
	books, err := m.Summaries(ctx, r.userID, ids)
	if err != nil {
		return nil, err
	}
	ps.Books = m.publicCards(ctx, r, books)
	for _, b := range ps.Books {
		if b.CoverURL != nil {
			ps.CoverURL = b.CoverURL
			break
		}
	}
	return ps, nil
}

// PublicBook is one book of a share (a book share's own, or one of a list's).
func (m *Manager) PublicBook(ctx context.Context, token, pw, key string, bookID int64) (*model.PublicBook, error) {
	r, err := m.openShare(ctx, token, pw, key)
	if err != nil {
		return nil, err
	}
	if err := m.inShare(ctx, r, bookID); err != nil {
		return nil, err
	}
	return m.publicBook(ctx, r, bookID)
}

func (m *Manager) publicCover(ctx context.Context, r *shareRow, bookID int64) *string {
	var cid sql.NullInt64
	m.db.QueryRowContext(ctx, `SELECT cover_id FROM book WHERE id = ?`, bookID).Scan(&cid)
	if !cid.Valid {
		return nil
	}
	u := r.publicURL(fmt.Sprintf("/covers/%d", cid.Int64))
	return &u
}

func (m *Manager) publicBook(ctx context.Context, r *shareRow, bookID int64) (*model.PublicBook, error) {
	b, err := m.Book(ctx, r.userID, bookID)
	if err != nil || b.DeletedAt != nil {
		return nil, model.Errorf(model.CodeShareExpired, "分享的书已删除")
	}
	pb := &model.PublicBook{ID: b.ID, Kind: b.Kind, Title: b.Title, Subtitle: b.Subtitle, Authors: []string{}, Description: b.Description,
		Publisher: b.Publisher, PublishedDate: b.PublishedDate, Language: b.Language, Tags: b.Tags, Genres: b.Genres, Rating: b.Rating,
		RatingSource: b.RatingSource, ReadingDirection: b.ReadingDirection, Files: []model.PublicFile{}, CoverURL: m.publicCover(ctx, r, bookID)}
	for _, p := range b.People {
		if p.Role == "author" {
			pb.Authors = append(pb.Authors, p.Name)
		}
	}
	if b.Series != nil {
		pb.Series = &b.Series.Name
	}
	for _, f := range b.Files {
		if f.Status != "ok" {
			continue
		}
		pf := model.PublicFile{ID: f.ID, Format: f.Format, Size: f.Size, Engine: f.Engine, URL: r.publicURL(fmt.Sprintf("/files/%d", f.ID))}
		if f.Engine == "comic" {
			if ps, err := m.Pages(ctx, f.ID); err == nil {
				pf.Pages = &model.PublicPages{Count: ps.Count, URL: r.publicURL(fmt.Sprintf("/files/%d/pages/{index}", f.ID))}
			}
		}
		pb.Files = append(pb.Files, pf)
	}
	return pb, nil
}

// PublicCoverPath serves a cover of a book in the share.
func (m *Manager) PublicCoverPath(ctx context.Context, token, key string, coverID int64, width int) (string, string, error) {
	r, err := m.openShare(ctx, token, "", key)
	if err != nil {
		return "", "", err
	}
	ids, err := m.shareBooks(ctx, r)
	if err != nil {
		return "", "", err
	}
	ok := false
	for _, id := range ids {
		var cid sql.NullInt64
		m.db.QueryRowContext(ctx, `SELECT cover_id FROM book WHERE id = ?`, id).Scan(&cid)
		if cid.Valid && cid.Int64 == coverID {
			ok = true
			break
		}
	}
	if !ok {
		return "", "", model.Errorf(model.CodeNotFound, "没有这张封面")
	}
	return m.covers.File(ctx, coverID, width)
}

// PublicFile checks a file belongs to a book of the share; download = an attachment, which needs allowDownload
// (reading online reads the same bytes, so a share always allows reading).
func (m *Manager) PublicFile(ctx context.Context, token, key string, fileID int64, download bool) (*FileRow, string, string, error) {
	r, err := m.openShare(ctx, token, "", key)
	if err != nil {
		return nil, "", "", err
	}
	if download && !r.allowDownload {
		return nil, "", "", model.Errorf(model.CodeForbidden, "这个分享不允许下载")
	}
	f, err := m.File(ctx, fileID)
	if err != nil {
		return nil, "", "", err
	}
	if err := m.inShare(ctx, r, f.BookID); err != nil {
		return nil, "", "", err
	}
	return m.ContentPath(ctx, fileID)
}

// PublicPage serves a page of a comic file of the share (w > 0 = scaled to that width).
func (m *Manager) PublicPage(ctx context.Context, token, key string, fileID int64, index, w int) ([]byte, string, error) {
	r, err := m.openShare(ctx, token, "", key)
	if err != nil {
		return nil, "", err
	}
	f, err := m.File(ctx, fileID)
	if err != nil {
		return nil, "", err
	}
	if err := m.inShare(ctx, r, f.BookID); err != nil {
		return nil, "", err
	}
	return m.Page(ctx, fileID, index, w)
}

// ShareMeta is what the server puts in the share page's <head> for link previews (title, description, cover).
func (m *Manager) ShareMeta(ctx context.Context, token string) (title, desc, cover string, ok bool) {
	r, err := scanShare(m.db.QueryRowContext(ctx, `SELECT `+shareCols+` FROM share s JOIN user u ON u.id = s.user_id WHERE s.token = ?`, token))
	if err != nil || r.expired() {
		return "", "", "", false
	}
	if r.pwHash.Valid { // nothing about a password share leaks into previews
		return "需要密码的分享", "打开链接并输入密码查看", "", true
	}
	if r.kind == "book" {
		b, err := m.publicBook(ctx, r, r.targetID)
		if err != nil {
			return "", "", "", false
		}
		d := strings.Join(b.Authors, "、")
		if b.Description != nil {
			d = strings.TrimSpace(d + " · " + truncate(*b.Description, 120))
		}
		c := ""
		if b.CoverURL != nil {
			c = m.cfg.BaseURL + *b.CoverURL + "?w=640"
		}
		return b.Title, d, c, true
	}
	if r.kind == "series" {
		ps, err := m.publicSeries(ctx, r)
		if err != nil {
			return "", "", "", false
		}
		d := fmt.Sprintf("%s · 共 %d %s", strings.Join(ps.Authors, "、"), len(ps.Books), unitWord(ps.Books))
		if ps.Description != nil {
			d += " · " + truncate(*ps.Description, 100)
		}
		img := ""
		if ps.CoverURL != nil {
			img = m.cfg.BaseURL + *ps.CoverURL + "?w=640"
		}
		return ps.Name, strings.TrimPrefix(d, " · "), img, true
	}
	c, err := m.collRow(ctx, r.userID, r.targetID)
	if err != nil {
		return "", "", "", false
	}
	ids, _ := m.shareBooks(ctx, r)
	img := ""
	if len(ids) > 0 {
		if u := m.publicCover(ctx, r, ids[0]); u != nil {
			img = m.cfg.BaseURL + *u + "?w=640"
		}
	}
	return "书单：" + c.name, fmt.Sprintf("%s 分享的书单，共 %d 本", r.owner, len(ids)), img, true
}

// unitWord is the counter for a list of books: the chapter counter for chapters, the volume counter for volumes, else the book counter.
func unitWord(books []model.PublicBookCard) string {
	ch, vol := 0, 0
	for _, b := range books {
		switch b.Unit {
		case "chapter":
			ch++
		case "volume":
			vol++
		}
	}
	switch {
	case ch > 0 && ch >= vol:
		return "话"
	case vol > 0:
		return "卷"
	}
	return "本"
}

func truncate(s string, n int) string {
	rs := []rune(strings.Join(strings.Fields(s), " "))
	if len(rs) <= n {
		return string(rs)
	}
	return string(rs[:n]) + "…"
}
