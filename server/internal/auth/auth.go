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
	db           *sql.DB
	defaultQuota int // book quota of new non-admin users (BOOKHUB_DEFAULT_QUOTA)
}

func New(db *sql.DB, defaultQuota int) *Service { return &Service{db: db, defaultQuota: defaultQuota} }

// userCols / scanUser read the public fields of a user row (alias u).
const userCols = `u.id, u.name, u.email, u.role, u.created_at`

func scanUser(sc interface{ Scan(...any) error }, extra ...any) (*model.User, error) {
	var u model.User
	var email sql.NullString
	var created int64
	if err := sc.Scan(append([]any{&u.ID, &u.Name, &email, &u.Role, &created}, extra...)...); err != nil {
		return nil, err
	}
	if email.Valid {
		u.Email = &email.String
	}
	u.CreatedAt = time.Unix(created, 0).UTC()
	return &u, nil
}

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
	if _, err := s.CreateUser(ctx, NewUser{Name: name, Password: password, Role: "admin"}); err != nil {
		return nil, err
	}
	return s.Login(ctx, name, password, device)
}

// NewUser is a user to create (first setup, registration, the admin console).
type NewUser struct {
	Name, Email, Password, Role string
	Quota                       *int  // works; nil = the default for users (admins are unlimited)
	Unlimited                   bool  // a user without quota
	InviteID                    int64 // registration
}

// CreateUser inserts a user; tx may be nil (registration runs it in its transaction).
func (s *Service) CreateUser(ctx context.Context, in NewUser) (*model.User, error) {
	return s.createUser(ctx, s.db, in)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Service) createUser(ctx context.Context, db execer, in NewUser) (*model.User, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len(in.Password) < 6 {
		return nil, model.Errorf(model.CodeBadRequest, "用户名不能为空，密码至少 6 位")
	}
	if strings.Contains(name, "@") {
		return nil, model.Errorf(model.CodeBadRequest, "用户名不能包含 @")
	}
	if in.Role != "admin" && in.Role != "user" {
		return nil, model.Errorf(model.CodeBadRequest, "角色只能是 admin 或 user")
	}
	var email any
	if e := strings.TrimSpace(in.Email); e != "" {
		if !validEmail(e) {
			return nil, model.Errorf(model.CodeBadRequest, "邮箱格式不正确")
		}
		email = e
	}
	var quota any
	switch {
	case in.Role == "admin" || in.Unlimited:
	case in.Quota != nil:
		if *in.Quota < 0 {
			return nil, model.Errorf(model.CodeBadRequest, "额度不能是负数")
		}
		quota = *in.Quota
	default:
		quota = s.defaultQuota
	}
	var invite any
	if in.InviteID > 0 {
		invite = in.InviteID
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	res, err := db.ExecContext(ctx, `INSERT INTO user (name, email, password_hash, role, book_quota, invite_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		name, email, string(hash), in.Role, quota, invite, now.Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			if strings.Contains(err.Error(), "email") {
				return nil, model.Errorf(model.CodeEmailTaken, "这个邮箱已经注册过")
			}
			return nil, model.Errorf(model.CodeConflict, "用户名已存在")
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	u := &model.User{ID: id, Name: name, Role: in.Role, CreatedAt: now.Truncate(time.Second).UTC()}
	if email != nil {
		e := email.(string)
		u.Email = &e
	}
	log.Info("user created", "user", name, "role", in.Role, "invite", in.InviteID)
	return u, nil
}

// CheckPassword verifies a user's password; name may be the user name or the email (also used by OPDS Basic auth).
func (s *Service) CheckPassword(ctx context.Context, name, password string) (*model.User, error) {
	var hash string
	var disabled bool
	name = strings.TrimSpace(name)
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+`, u.password_hash, u.disabled FROM user u
		WHERE u.name = ? OR (u.email = ? COLLATE NOCASE) ORDER BY u.name = ? DESC LIMIT 1`, name, name, name), &hash, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeUnauthorized, "用户名或密码错误")
	}
	if err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return nil, model.Errorf(model.CodeUnauthorized, "用户名或密码错误")
	}
	if disabled {
		log.Info("login of a disabled account refused", "user", u.Name)
		return nil, model.Errorf(model.CodeAccountDisabled, "这个账号已停用，请联系管理员")
	}
	return u, nil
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
	s.touch(ctx, u.ID)
	log.Info("login", "user", u.Name, "device", device)
	return &model.LoginResult{Token: tok, User: *u}, nil
}

// LoginAs opens a session for an account whose owner another service has vouched for (single sign-on). An empty name
// is the first admin.
func (s *Service) LoginAs(ctx context.Context, name, device string) (*model.LoginResult, error) {
	var disabled bool
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+`, u.disabled FROM user u
		WHERE u.name = ? OR (? = '' AND u.role = 'admin') ORDER BY u.id LIMIT 1`, name, name), &disabled)
	if errors.Is(err, sql.ErrNoRows) || err == nil && disabled {
		return nil, model.Errorf(model.CodeUnauthorized, "统一登录对应的账号不存在或已停用")
	}
	if err != nil {
		return nil, err
	}
	tok, _, err := s.CreateToken(ctx, u.ID, device, "session")
	if err != nil {
		return nil, err
	}
	s.touch(ctx, u.ID)
	log.Info("login through single sign-on", "user", u.Name, "device", device)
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

// Authenticate resolves a token value to its principal. Disabling an account deletes its tokens, so a disabled
// user has none left to present.
func (s *Service) Authenticate(ctx context.Context, tok string) (*Principal, error) {
	var p Principal
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+`, t.id FROM token t JOIN user u ON u.id = t.user_id WHERE t.hash = ? AND u.disabled = 0`, hashToken(tok)), &p.TokenID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.Errorf(model.CodeUnauthorized, "登录已失效，请重新登录").WithAction(model.ActionReauth, "重新登录")
	}
	if err != nil {
		return nil, err
	}
	p.User = *u
	// last_used_at at minute granularity to avoid a write per request
	s.db.ExecContext(ctx, `UPDATE token SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`, time.Now().Unix(), p.TokenID, time.Now().Unix()-60)
	s.touch(ctx, u.ID)
	return &p, nil
}

// seenEvery: last_seen_at (and the day of activity) is written at most this often per user.
const seenEvery = 5 * time.Minute

// touch records that the user is active: user.last_seen_at and the day in user_activity (admin statistics).
func (s *Service) touch(ctx context.Context, userID int64) {
	now := time.Now()
	res, err := s.db.ExecContext(ctx, `UPDATE user SET last_seen_at = ? WHERE id = ? AND (last_seen_at IS NULL OR last_seen_at < ?)`,
		now.UnixMilli(), userID, now.Add(-seenEvery).UnixMilli())
	if err != nil {
		log.Warn("last seen not recorded", "user", userID, "err", err)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.db.ExecContext(ctx, `INSERT OR IGNORE INTO user_activity (user_id, day) VALUES (?, ?)`, userID, now.UTC().Format("2006-01-02"))
	}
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
