package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"bookhub/internal/model"
)

// The admin console (docs/MULTIUSER.md §3 Admin): users with their usage, server statistics.

// AdminUser is one row of GET /api/admin/users.
type AdminUser struct {
	model.User
	Disabled   bool        `json:"disabled"`
	Quota      model.Quota `json:"quota"`
	LastSeenAt *time.Time  `json:"lastSeenAt"`
	Invite     *InviteRef  `json:"invite"`
	Stats      UserStats   `json:"stats"`
}

type InviteRef struct {
	Code string  `json:"code"`
	Note *string `json:"note"`
}

type UserStats struct {
	Works       int `json:"works"`
	Books       int `json:"books"`
	Reading     int `json:"reading"`
	Finished    int `json:"finished"`
	Annotations int `json:"annotations"`
	Downloads   int `json:"downloads"`
}

// worksOf counts a user's works (a series once), the quota's unit.
const worksOf = `(SELECT COUNT(DISTINCT CASE WHEN b.series_id IS NULL THEN 'b' || b.id ELSE 's' || b.series_id END)
	FROM user_book ub JOIN book b ON b.id = ub.book_id WHERE ub.user_id = u.id AND b.deleted_at IS NULL)`

// AdminUsers lists every user with quota, last activity, invite and usage.
func (s *Service) AdminUsers(ctx context.Context) ([]AdminUser, error) { return s.adminUsers(ctx, 0) }

func (s *Service) adminUsers(ctx context.Context, only int64) ([]AdminUser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userCols+`, u.disabled, u.book_quota, u.last_seen_at, i.code, i.note, `+worksOf+`,
		(SELECT COUNT(*) FROM user_book ub JOIN book b ON b.id = ub.book_id WHERE ub.user_id = u.id AND b.deleted_at IS NULL),
		(SELECT COUNT(*) FROM read_progress rp JOIN user_book ub ON ub.user_id = rp.user_id AND ub.book_id = rp.book_id WHERE rp.user_id = u.id AND rp.finished = 0 AND rp.percentage > 0),
		(SELECT COUNT(*) FROM read_progress rp JOIN user_book ub ON ub.user_id = rp.user_id AND ub.book_id = rp.book_id WHERE rp.user_id = u.id AND rp.finished = 1),
		(SELECT COUNT(*) FROM annotation a WHERE a.user_id = u.id),
		(SELECT COUNT(*) FROM task t WHERE t.user_id = u.id AND t.kind = 'download' AND t.status = 'done')
		FROM user u LEFT JOIN invite i ON i.id = u.invite_id WHERE (? = 0 OR u.id = ?) ORDER BY u.id`, only, only)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminUser{}
	for rows.Next() {
		var a AdminUser
		var quota, seen sql.NullInt64
		var code, note sql.NullString
		u, err := scanUser(rows, &a.Disabled, &quota, &seen, &code, &note, &a.Quota.Used,
			&a.Stats.Books, &a.Stats.Reading, &a.Stats.Finished, &a.Stats.Annotations, &a.Stats.Downloads)
		if err != nil {
			return nil, err
		}
		a.User = *u
		a.Stats.Works = a.Quota.Used
		if quota.Valid {
			q := int(quota.Int64)
			a.Quota.Limit = &q
		}
		if seen.Valid {
			t := time.UnixMilli(seen.Int64).UTC()
			a.LastSeenAt = &t
		}
		if code.Valid {
			a.Invite = &InviteRef{Code: showCode(code.String)}
			if note.Valid {
				a.Invite.Note = &note.String
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Service) adminUser(ctx context.Context, id int64) (*AdminUser, error) {
	list, err := s.adminUsers(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, model.Errorf(model.CodeNotFound, "没有这个用户")
	}
	return &list[0], nil
}

// AdminCreateUser is POST /api/admin/users.
func (s *Service) AdminCreateUser(ctx context.Context, in NewUser) (*AdminUser, error) {
	if in.Role == "" {
		in.Role = "user"
	}
	u, err := s.CreateUser(ctx, in)
	if err != nil {
		return nil, err
	}
	return s.adminUser(ctx, u.ID)
}

// UserPatch is PATCH /api/admin/users/{id}; raw tells whether quota was sent (null = unlimited).
type UserPatch struct {
	Quota    *int    `json:"quota"`
	Role     *string `json:"role"`
	Disabled *bool   `json:"disabled"`
	Password *string `json:"password"`
}

// activeAdmins counts admins that can sign in, other than except.
func (s *Service) activeAdmins(ctx context.Context, except int64) int {
	var n int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user WHERE role = 'admin' AND disabled = 0 AND id != ?`, except).Scan(&n)
	return n
}

// UpdateUser changes quota, role, disabled state or password. An admin cannot disable or demote themselves, and the
// last active admin stays one. Disabling signs the user out everywhere.
func (s *Service) UpdateUser(ctx context.Context, actorID, id int64, p UserPatch, raw map[string]json.RawMessage) (*AdminUser, error) {
	cur, err := s.adminUser(ctx, id)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var execErr error
	exec := func(q string, args ...any) {
		if execErr == nil {
			_, execErr = tx.ExecContext(ctx, q, args...)
		}
	}
	role := cur.Role
	if p.Role != nil && *p.Role != cur.Role {
		if *p.Role != "admin" && *p.Role != "user" {
			return nil, model.Errorf(model.CodeBadRequest, "角色只能是 admin 或 user")
		}
		if cur.Role == "admin" && id == actorID {
			return nil, model.Errorf(model.CodeBadRequest, "不能取消自己的管理员身份")
		}
		if cur.Role == "admin" && s.activeAdmins(ctx, id) == 0 {
			return nil, model.Errorf(model.CodeBadRequest, "至少要保留一个管理员")
		}
		role = *p.Role
		exec(`UPDATE user SET role = ? WHERE id = ?`, role, id)
		if role == "admin" { // admins are unlimited
			exec(`UPDATE user SET book_quota = NULL WHERE id = ?`, id)
		} else if _, sent := raw["quota"]; !sent {
			exec(`UPDATE user SET book_quota = ? WHERE id = ?`, s.defaultQuota, id)
		}
	}
	if _, sent := raw["quota"]; sent {
		if role == "admin" && p.Quota != nil {
			return nil, model.Errorf(model.CodeBadRequest, "管理员不限额度")
		}
		var q any
		if p.Quota != nil {
			if *p.Quota < 0 {
				return nil, model.Errorf(model.CodeBadRequest, "额度不能是负数")
			}
			q = *p.Quota
		}
		exec(`UPDATE user SET book_quota = ? WHERE id = ?`, q, id)
	}
	if p.Disabled != nil && *p.Disabled != cur.Disabled {
		if *p.Disabled {
			if id == actorID {
				return nil, model.Errorf(model.CodeBadRequest, "不能停用自己")
			}
			if role == "admin" && s.activeAdmins(ctx, id) == 0 {
				return nil, model.Errorf(model.CodeBadRequest, "至少要保留一个可用的管理员")
			}
			exec(`DELETE FROM token WHERE user_id = ?`, id)
		}
		exec(`UPDATE user SET disabled = ? WHERE id = ?`, *p.Disabled, id)
	}
	if p.Password != nil {
		if len(*p.Password) < 6 {
			return nil, model.Errorf(model.CodeBadRequest, "密码至少 6 位")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(*p.Password), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		exec(`UPDATE user SET password_hash = ? WHERE id = ?`, string(hash), id)
	}
	if execErr != nil {
		return nil, execErr
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	keys := []string{}
	for k := range raw {
		keys = append(keys, k)
	}
	log.Info("user updated", "user", cur.Name, "by", actorID, "fields", strings.Join(keys, ","))
	return s.adminUser(ctx, id)
}

// DeleteUser removes a user with their progress, notes, lists and library (the store keeps the books). Not
// yourself, not the last admin.
func (s *Service) DeleteUser(ctx context.Context, actorID, id int64) error {
	if actorID == id {
		return model.Errorf(model.CodeBadRequest, "不能删除自己")
	}
	cur, err := s.adminUser(ctx, id)
	if err != nil {
		return err
	}
	if cur.Role == "admin" && s.activeAdmins(ctx, id) == 0 {
		return model.Errorf(model.CodeBadRequest, "至少要保留一个管理员")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM user WHERE id = ?`, id); err != nil {
		return err
	}
	log.Info("user deleted", "user", cur.Name, "id", id, "by", actorID)
	return nil
}

// Stats is GET /api/admin/stats.
type Stats struct {
	Users           int       `json:"users"`
	ActiveUsers7d   int       `json:"activeUsers7d"`
	Registrations7d int       `json:"registrations7d"`
	StoreBooks      int       `json:"storeBooks"`
	StoreWorks      int       `json:"storeWorks"`
	StoreBytes      int64     `json:"storeBytes"`
	PersonalBooks   int       `json:"personalBooks"`
	Downloads7d     int       `json:"downloads7d"`
	Daily           []StatDay `json:"daily"`
	TopBooks        []TopBook `json:"topBooks"`
}

type StatDay struct {
	Date          string `json:"date"` // YYYY-MM-DD (UTC)
	Registrations int    `json:"registrations"`
	ActiveUsers   int    `json:"activeUsers"`
	Downloads     int    `json:"downloads"`
}

type TopBook struct {
	BookID int64  `json:"bookId"`
	Title  string `json:"title"`
	Users  int    `json:"users"`
}

// Stats sums up users, the store and activity; daily covers the last 30 days (UTC), oldest first.
func (s *Service) Stats(ctx context.Context) (*Stats, error) {
	now := time.Now().UTC()
	weekAgo := now.Add(-7 * 24 * time.Hour)
	st := &Stats{Daily: []StatDay{}, TopBooks: []TopBook{}}
	q := func(dst any, query string, args ...any) error {
		return s.db.QueryRowContext(ctx, query, args...).Scan(dst)
	}
	for _, c := range []struct {
		dst   any
		query string
		args  []any
	}{
		{&st.Users, `SELECT COUNT(*) FROM user`, nil},
		{&st.ActiveUsers7d, `SELECT COUNT(DISTINCT user_id) FROM user_activity WHERE day >= ?`, []any{weekAgo.Format("2006-01-02")}},
		{&st.Registrations7d, `SELECT COUNT(*) FROM user WHERE created_at >= ?`, []any{weekAgo.Unix()}},
		{&st.StoreBooks, `SELECT COUNT(*) FROM book WHERE deleted_at IS NULL`, nil},
		{&st.StoreWorks, `SELECT COUNT(DISTINCT CASE WHEN series_id IS NULL THEN 'b' || id ELSE 's' || series_id END) FROM book WHERE deleted_at IS NULL`, nil},
		{&st.StoreBytes, `SELECT COALESCE(SUM(f.size), 0) FROM book_file f JOIN book b ON b.id = f.book_id WHERE b.deleted_at IS NULL AND f.status != 'missing'`, nil},
		{&st.PersonalBooks, `SELECT COUNT(*) FROM user_book ub JOIN book b ON b.id = ub.book_id WHERE b.deleted_at IS NULL`, nil},
		{&st.Downloads7d, `SELECT COUNT(*) FROM task WHERE kind = 'download' AND status = 'done' AND created_at >= ?`, []any{weekAgo.UnixMilli()}},
	} {
		if err := q(c.dst, c.query, c.args...); err != nil {
			return nil, err
		}
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -29)
	byDay := map[string]*StatDay{}
	for i := 0; i < 30; i++ {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		st.Daily = append(st.Daily, StatDay{Date: d})
	}
	for i := range st.Daily {
		byDay[st.Daily[i].Date] = &st.Daily[i]
	}
	count := func(query string, arg any, set func(d *StatDay, n int)) error {
		rows, err := s.db.QueryContext(ctx, query, arg)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var day string
			var n int
			if err := rows.Scan(&day, &n); err != nil {
				return err
			}
			if d := byDay[day]; d != nil {
				set(d, n)
			}
		}
		return rows.Err()
	}
	if err := count(`SELECT date(created_at, 'unixepoch'), COUNT(*) FROM user WHERE created_at >= ? GROUP BY 1`, start.Unix(),
		func(d *StatDay, n int) { d.Registrations = n }); err != nil {
		return nil, err
	}
	if err := count(`SELECT day, COUNT(*) FROM user_activity WHERE day >= ? GROUP BY day`, start.Format("2006-01-02"),
		func(d *StatDay, n int) { d.ActiveUsers = n }); err != nil {
		return nil, err
	}
	if err := count(`SELECT date(created_at / 1000, 'unixepoch'), COUNT(*) FROM task WHERE kind = 'download' AND status = 'done' AND created_at >= ? GROUP BY 1`,
		start.UnixMilli(), func(d *StatDay, n int) { d.Downloads = n }); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b.id, b.title, COUNT(*) FROM user_book ub JOIN book b ON b.id = ub.book_id WHERE b.deleted_at IS NULL
		GROUP BY b.id ORDER BY COUNT(*) DESC, b.id DESC LIMIT 10`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t TopBook
		if err := rows.Scan(&t.BookID, &t.Title, &t.Users); err != nil {
			return nil, err
		}
		st.TopBooks = append(st.TopBooks, t)
	}
	return st, rows.Err()
}
