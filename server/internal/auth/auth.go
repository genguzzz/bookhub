// Package auth: users, opaque tokens (only SHA-256 stored), middleware (docs/DESIGN.md §11).
package auth

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"bookhub/internal/logx"
	"bookhub/internal/model"
)

var log = logx.Logger("auth")

const CookieName = "bookhub_token"

type Service struct {
	db *sql.DB
}

func New(db *sql.DB) *Service { return &Service{db: db} }

// Principal is the authenticated caller.
type Principal struct {
	User    model.User
	TokenID int64
}

type ctxKey struct{}

func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user`).Scan(&n)
	return n == 0, err
}

// Setup creates the first (admin) user; conflict when any user exists.
func (s *Service) Setup(ctx context.Context, name, password, device string) (*model.LoginResult, error) {
	need, err := s.SetupRequired(ctx)
	if err != nil {
		return nil, err
	}
	if !need {
		return nil, model.Errorf(model.CodeConflict, "已经完成初始设置")
	}
	if _, err := s.CreateUser(ctx, name, password, "admin"); err != nil {
		return nil, err
	}
	return s.Login(ctx, name, password, device)
}

func (s *Service) CreateUser(ctx context.Context, name, password, role string) (*model.User, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(password) < 6 {
		return nil, model.Errorf(model.CodeBadRequest, "用户名不能为空，密码至少 6 位")
	}
	if role != "admin" && role != "user" {
		return nil, model.Errorf(model.CodeBadRequest, "角色只能是 admin 或 user")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO user (name, password_hash, role, created_at) VALUES (?, ?, ?, ?)`, name, string(hash), role, now.Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, model.Errorf(model.CodeConflict, "用户名已存在")
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &model.User{ID: id, Name: name, Role: role, CreatedAt: now.UTC()}, nil
}

// CheckPassword verifies a user's password (also used by OPDS Basic auth).
func (s *Service) CheckPassword(ctx context.Context, name, password string) (*model.User, error) {
	var u model.User
	var hash string
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, role, password_hash, created_at FROM user WHERE name = ?`, name).Scan(&u.ID, &u.Name, &u.Role, &hash, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeUnauthorized, "用户名或密码错误")
	}
	if err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return nil, model.Errorf(model.CodeUnauthorized, "用户名或密码错误")
	}
	u.CreatedAt = time.Unix(created, 0).UTC()
	return &u, nil
}

func (s *Service) Login(ctx context.Context, name, password, device string) (*model.LoginResult, error) {
	u, err := s.CheckPassword(ctx, name, password)
	if err != nil {
		return nil, err
	}
	if device == "" {
		device = "未命名设备"
	}
	tok, _, err := s.CreateToken(ctx, u.ID, device, "session")
	if err != nil {
		return nil, err
	}
	log.Info("login", "user", u.Name, "device", device)
	return &model.LoginResult{Token: tok, User: *u}, nil
}

// CreateToken returns the token value (shown once) and its row id.
func (s *Service) CreateToken(ctx context.Context, userID int64, name, kind string) (string, int64, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", 0, err
	}
	tok := "bh_" + base64.RawURLEncoding.EncodeToString(b)
	res, err := s.db.ExecContext(ctx, `INSERT INTO token (user_id, name, hash, kind, created_at) VALUES (?, ?, ?, ?, ?)`,
		userID, name, hashToken(tok), kind, time.Now().Unix())
	if err != nil {
		return "", 0, err
	}
	id, _ := res.LastInsertId()
	return tok, id, nil
}

func (s *Service) RevokeToken(ctx context.Context, userID, tokenID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM token WHERE id = ? AND user_id = ?`, tokenID, userID)
	return err
}

// Authenticate resolves a token value to its principal.
func (s *Service) Authenticate(ctx context.Context, tok string) (*Principal, error) {
	var p Principal
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT t.id, u.id, u.name, u.role, u.created_at FROM token t JOIN user u ON u.id = t.user_id WHERE t.hash = ?`, hashToken(tok)).
		Scan(&p.TokenID, &p.User.ID, &p.User.Name, &p.User.Role, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeUnauthorized, "登录已失效，请重新登录").WithAction(model.ActionReauth, "重新登录")
	}
	if err != nil {
		return nil, err
	}
	p.User.CreatedAt = time.Unix(created, 0).UTC()
	// last_used_at at minute granularity to avoid a write per request
	s.db.ExecContext(ctx, `UPDATE token SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`, time.Now().Unix(), p.TokenID, time.Now().Unix()-60)
	return &p, nil
}

// TokenFromRequest reads the Bearer header or the cookie.
func TokenFromRequest(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	if c, err := r.Cookie(CookieName); err == nil {
		return c.Value
	}
	return ""
}

// WithPrincipal stores p in ctx (used by the middleware in the api package).
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// ChangePassword checks the old password and sets a new one.
func (s *Service) ChangePassword(ctx context.Context, userID int64, old, next string) error {
	var name string
	if err := s.db.QueryRowContext(ctx, `SELECT name FROM user WHERE id = ?`, userID).Scan(&name); err != nil {
		return err
	}
	if _, err := s.CheckPassword(ctx, name, old); err != nil {
		return model.Errorf(model.CodeBadRequest, "原密码不正确")
	}
	if len(next) < 6 {
		return model.Errorf(model.CodeBadRequest, "新密码至少 6 位")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE user SET password_hash = ? WHERE id = ?`, string(hash), userID)
	if err == nil {
		log.Info("password changed", "user", name)
	}
	return err
}

func (s *Service) Tokens(ctx context.Context, userID, currentID int64) ([]model.ApiToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, kind, created_at, last_used_at FROM token WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ApiToken{}
	for rows.Next() {
		var t model.ApiToken
		var created int64
		var used sql.NullInt64
		if err := rows.Scan(&t.ID, &t.Name, &t.Kind, &created, &used); err != nil {
			return nil, err
		}
		t.CreatedAt = time.Unix(created, 0).UTC()
		if used.Valid {
			u := time.Unix(used.Int64, 0).UTC()
			t.LastUsedAt = &u
		}
		t.Current = t.ID == currentID
		out = append(out, t)
	}
	return out, rows.Err()
}

// Token returns one token row of a user.
func (s *Service) Token(ctx context.Context, userID, id int64) (*model.ApiToken, error) {
	list, err := s.Tokens(ctx, userID, 0)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, model.Errorf(model.CodeNotFound, "没有这个令牌")
}

func (s *Service) DeleteToken(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM token WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Errorf(model.CodeNotFound, "没有这个令牌")
	}
	return nil
}

func (s *Service) Users(ctx context.Context) ([]model.User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, role, created_at FROM user ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.User{}
	for rows.Next() {
		var u model.User
		var created int64
		rows.Scan(&u.ID, &u.Name, &u.Role, &created)
		u.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Service) DeleteUser(ctx context.Context, actorID, id int64) error {
	if actorID == id {
		return model.Errorf(model.CodeBadRequest, "不能删除自己")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM user WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Errorf(model.CodeNotFound, "没有这个用户")
	}
	log.Info("user deleted", "id", id)
	return nil
}

// ---- KOReader sync account (docs/API.md §12): KOReader sends MD5(password) as its key ----

func (s *Service) KOSyncAccount(ctx context.Context, userID int64) (*string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT username FROM kosync_user WHERE user_id = ?`, userID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &name, err
}

func (s *Service) SetKOSyncAccount(ctx context.Context, userID int64, username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return model.Errorf(model.CodeBadRequest, "用户名和密码不能为空")
	}
	sum := md5.Sum([]byte(password))
	hash, err := bcrypt.GenerateFromPassword([]byte(hex.EncodeToString(sum[:])), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO kosync_user (user_id, username, key_hash) VALUES (?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET username = excluded.username, key_hash = excluded.key_hash`, userID, username, string(hash))
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return model.Errorf(model.CodeConflict, "这个 KOReader 用户名已被使用")
	}
	return err
}

// KOSyncUser resolves a KOReader user + key (the MD5 hex of the KOReader password).
func (s *Service) KOSyncUser(ctx context.Context, username, key string) (int64, bool) {
	var id int64
	var hash string
	if s.db.QueryRowContext(ctx, `SELECT user_id, key_hash FROM kosync_user WHERE username = ?`, username).Scan(&id, &hash) != nil {
		return 0, false
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(strings.ToLower(key))) != nil {
		return 0, false
	}
	return id, true
}
