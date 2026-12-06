package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"bookhub/internal/model"
)

// Registration by email + password + a mandatory invite code, and the invite codes themselves (docs/MULTIUSER.md).

// inviteAlphabet has no 0/O/1/I/L: a code read aloud or typed from a photo cannot be misread.
const inviteAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

const inviteLen = 10

// normCode is how codes are compared: upper case, without the display dash and spaces.
func normCode(c string) string {
	return strings.NewReplacer("-", "", " ", "").Replace(strings.ToUpper(strings.TrimSpace(c)))
}

// showCode groups a stored code as XXXXX-XXXXX.
func showCode(c string) string {
	if len(c) != inviteLen {
		return c
	}
	return c[:5] + "-" + c[5:]
}

func newCode() (string, error) {
	b := make([]byte, inviteLen)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(inviteAlphabet))))
		if err != nil {
			return "", err
		}
		b[i] = inviteAlphabet[n.Int64()]
	}
	return string(b), nil
}

func validEmail(e string) bool {
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && strings.Contains(e[strings.LastIndex(e, "@"):], ".")
}

// Register creates a user from an invite and signs them in. Name = the part of the email before "@", made unique
// with a number.
func (s *Service) Register(ctx context.Context, email, password, code, device string) (*model.LoginResult, error) {
	email = strings.TrimSpace(email)
	if !validEmail(email) {
		return nil, model.Errorf(model.CodeBadRequest, "邮箱格式不正确")
	}
	if len(password) < 8 {
		return nil, model.Errorf(model.CodeBadRequest, "密码至少 8 位")
	}
	var n int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user WHERE email = ? COLLATE NOCASE`, email).Scan(&n)
	if n > 0 {
		return nil, model.Errorf(model.CodeEmailTaken, "这个邮箱已经注册过，可以直接登录")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id, maxUses, uses int64
	var quota, expires sql.NullInt64
	var disabled bool
	err = tx.QueryRowContext(ctx, `SELECT id, max_uses, uses, quota, expires_at, disabled FROM invite WHERE code = ?`, normCode(code)).
		Scan(&id, &maxUses, &uses, &quota, &expires, &disabled)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		log.Info("register: unknown invite code", "email", email)
		return nil, model.Errorf(model.CodeInviteInvalid, "邀请码不存在，请检查后重新输入")
	case err != nil:
		return nil, err
	case disabled:
		log.Info("register: invite disabled", "invite", id)
		return nil, model.Errorf(model.CodeInviteInvalid, "邀请码已停用")
	case uses >= maxUses:
		log.Info("register: invite used up", "invite", id)
		return nil, model.Errorf(model.CodeInviteInvalid, "邀请码已用完")
	case expires.Valid && time.Now().Unix() >= expires.Int64:
		log.Info("register: invite expired", "invite", id)
		return nil, model.Errorf(model.CodeInviteInvalid, "邀请码已过期")
	}
	base := strings.TrimSpace(email[:strings.LastIndex(email, "@")])
	name := base
	for i := 2; ; i++ {
		var taken int
		tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM user WHERE name = ?`, name).Scan(&taken)
		if taken == 0 {
			break
		}
		name = fmt.Sprintf("%s%d", base, i)
	}
	in := NewUser{Name: name, Email: email, Password: password, Role: "user", InviteID: id}
	if quota.Valid {
		q := int(quota.Int64)
		in.Quota = &q
	}
	if _, err := s.createUser(ctx, tx, in); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE invite SET uses = uses + 1 WHERE id = ?`, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	log.Info("registered", "user", name, "invite", id)
	return s.Login(ctx, email, password, device)
}

// Invite is an invite code as the admin console shows it.
type Invite struct {
	ID        int64         `json:"id"`
	Code      string        `json:"code"` // XXXXX-XXXXX
	Note      *string       `json:"note"`
	MaxUses   int           `json:"maxUses"`
	Uses      int           `json:"uses"`
	Quota     *int          `json:"quota"`
	ExpiresAt *time.Time    `json:"expiresAt"`
	Disabled  bool          `json:"disabled"`
	CreatedAt time.Time     `json:"createdAt"`
	Status    string        `json:"status"` // active | used | expired | disabled
	Users     []InviteeUser `json:"users"`
}

type InviteeUser struct {
	ID    int64     `json:"id"`
	Name  string    `json:"name"`
	Email *string   `json:"email"`
	At    time.Time `json:"at"`
}

// InviteInput is POST /api/admin/invites.
type InviteInput struct {
	Count         int     `json:"count"`
	MaxUses       *int    `json:"maxUses"`
	ExpiresInDays *int    `json:"expiresInDays"`
	Quota         *int    `json:"quota"`
	Note          *string `json:"note"`
}

// CreateInvites makes count codes (1–100) with the same settings.
func (s *Service) CreateInvites(ctx context.Context, adminID int64, in InviteInput) ([]Invite, error) {
	if in.Count < 1 || in.Count > 100 {
		return nil, model.Errorf(model.CodeBadRequest, "一次可以生成 1 到 100 个邀请码")
	}
	uses := 1
	if in.MaxUses != nil {
		uses = *in.MaxUses
	}
	if uses < 1 {
		return nil, model.Errorf(model.CodeBadRequest, "每个邀请码至少能用 1 次")
	}
	var expires, quota, note any
	if in.ExpiresInDays != nil {
		if *in.ExpiresInDays < 1 {
			return nil, model.Errorf(model.CodeBadRequest, "有效期至少 1 天")
		}
		expires = time.Now().Add(time.Duration(*in.ExpiresInDays) * 24 * time.Hour).Unix()
	}
	if in.Quota != nil {
		if *in.Quota < 0 {
			return nil, model.Errorf(model.CodeBadRequest, "额度不能是负数")
		}
		quota = *in.Quota
	}
	if in.Note != nil && strings.TrimSpace(*in.Note) != "" {
		note = strings.TrimSpace(*in.Note)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var ids []int64
	now := time.Now().Unix()
	for len(ids) < in.Count {
		code, err := newCode()
		if err != nil {
			return nil, err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO invite (code, note, max_uses, quota, expires_at, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			code, note, uses, quota, expires, adminID, now)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				continue // a collision of random codes: draw again
			}
			return nil, err
		}
		id, _ := res.LastInsertId()
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	log.Info("invites created", "count", len(ids), "maxUses", uses, "by", adminID)
	return s.invites(ctx, ids)
}

// Invites lists every invite code, newest first, with who registered with it.
func (s *Service) Invites(ctx context.Context) ([]Invite, error) { return s.invites(ctx, nil) }

func (s *Service) invites(ctx context.Context, ids []int64) ([]Invite, error) {
	q := `SELECT id, code, note, max_uses, uses, quota, expires_at, disabled, created_at FROM invite`
	var args []any
	if ids != nil {
		q += ` WHERE id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	out := []Invite{}
	now := time.Now()
	for rows.Next() {
		var in Invite
		var note sql.NullString
		var quota, expires sql.NullInt64
		var created int64
		if err := rows.Scan(&in.ID, &in.Code, &note, &in.MaxUses, &in.Uses, &quota, &expires, &in.Disabled, &created); err != nil {
			rows.Close()
			return nil, err
		}
		in.Code = showCode(in.Code)
		if note.Valid {
			in.Note = &note.String
		}
		if quota.Valid {
			q := int(quota.Int64)
			in.Quota = &q
		}
		if expires.Valid {
			t := time.Unix(expires.Int64, 0).UTC()
			in.ExpiresAt = &t
		}
		in.CreatedAt = time.Unix(created, 0).UTC()
		switch {
		case in.Disabled:
			in.Status = "disabled"
		case in.Uses >= in.MaxUses:
			in.Status = "used"
		case in.ExpiresAt != nil && !now.Before(*in.ExpiresAt):
			in.Status = "expired"
		default:
			in.Status = "active"
		}
		in.Users = []InviteeUser{}
		out = append(out, in)
	}
	rows.Close()
	byID := map[int64]*Invite{}
	for i := range out {
		byID[out[i].ID] = &out[i]
	}
	urows, err := s.db.QueryContext(ctx, `SELECT u.id, u.name, u.email, u.created_at, u.invite_id FROM user u WHERE u.invite_id IS NOT NULL ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer urows.Close()
	for urows.Next() {
		var u InviteeUser
		var email sql.NullString
		var at, inv int64
		if err := urows.Scan(&u.ID, &u.Name, &email, &at, &inv); err != nil {
			return nil, err
		}
		if email.Valid {
			u.Email = &email.String
		}
		u.At = time.Unix(at, 0).UTC()
		if in := byID[inv]; in != nil {
			in.Users = append(in.Users, u)
		}
	}
	return out, urows.Err()
}

func (s *Service) invite(ctx context.Context, id int64) (*Invite, error) {
	list, err := s.invites(ctx, []int64{id})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, model.Errorf(model.CodeNotFound, "没有这个邀请码")
	}
	return &list[0], nil
}

// SetInviteDisabled is PATCH /api/admin/invites/{id}.
func (s *Service) SetInviteDisabled(ctx context.Context, id int64, disabled bool) (*Invite, error) {
	if _, err := s.invite(ctx, id); err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE invite SET disabled = ? WHERE id = ?`, disabled, id); err != nil {
		return nil, err
	}
	log.Info("invite updated", "invite", id, "disabled", disabled)
	return s.invite(ctx, id)
}

// DeleteInvite removes a code nobody registered with (a used one can only be disabled: it says who came with it).
func (s *Service) DeleteInvite(ctx context.Context, id int64) error {
	in, err := s.invite(ctx, id)
	if err != nil {
		return err
	}
	if in.Uses > 0 {
		return model.Errorf(model.CodeConflict, "这个邀请码已经有人用过，只能停用")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM invite WHERE id = ?`, id); err != nil {
		return err
	}
	log.Info("invite deleted", "invite", id)
	return nil
}
