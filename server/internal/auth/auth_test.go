package auth

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"bookhub/internal/db"
	"bookhub/internal/model"
)

func setup(t *testing.T) (*Service, context.Context) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	return New(d, 200), ctx
}

func code(err error) string {
	var ue *model.UserError
	if errors.As(err, &ue) {
		return ue.Code
	}
	return ""
}

// Invite lifecycle: create, register (name from the email, made unique), used up, expired, disabled, unknown.
func TestInvitesAndRegistration(t *testing.T) {
	s, ctx := setup(t)
	admin, err := s.Setup(ctx, "admin", "adminpass", "t")
	if err != nil {
		t.Fatal(err)
	}
	q := 5
	two := 2
	list, err := s.CreateInvites(ctx, admin.User.ID, InviteInput{Count: 3, MaxUses: &two, Quota: &q})
	if err != nil || len(list) != 3 {
		t.Fatalf("create: %v %+v", err, list)
	}
	code0 := list[0].Code
	if len(code0) != 11 || code0[5] != '-' || list[0].Status != "active" {
		t.Fatalf("code shape: %+v", list[0])
	}
	for _, c := range code0 {
		if c == '0' || c == 'O' || c == '1' || c == 'I' || c == 'L' {
			t.Fatalf("ambiguous character in %s", code0)
		}
	}
	if _, err := s.Register(ctx, "bad-email", "password1", code0, ""); code(err) != model.CodeBadRequest {
		t.Fatalf("bad email: %v", err)
	}
	if _, err := s.Register(ctx, "amy@example.com", "short", code0, ""); code(err) != model.CodeBadRequest {
		t.Fatalf("short password: %v", err)
	}
	if _, err := s.Register(ctx, "amy@example.com", "password1", "AAAAA-BBBBB", ""); code(err) != model.CodeInviteInvalid {
		t.Fatalf("unknown code: %v", err)
	}
	// case and dash do not matter
	lower := []byte(code0[:5] + code0[6:])
	for i := range lower {
		if lower[i] >= 'A' && lower[i] <= 'Z' {
			lower[i] += 'a' - 'A'
		}
	}
	res, err := s.Register(ctx, "amy@example.com", "password1", string(lower), "phone")
	if err != nil || res.Token == "" || res.User.Name != "amy" || res.User.Email == nil || res.User.Role != "user" {
		t.Fatalf("register: %v %+v", err, res)
	}
	if _, err := s.Register(ctx, "AMY@example.com", "password1", code0, ""); code(err) != model.CodeEmailTaken {
		t.Fatalf("email taken: %v", err)
	}
	res2, err := s.Register(ctx, "amy@other.org", "password1", code0, "")
	if err != nil || res2.User.Name != "amy2" {
		t.Fatalf("unique name: %v %+v", err, res2)
	}
	if _, err := s.Register(ctx, "bo@example.com", "password1", code0, ""); code(err) != model.CodeInviteInvalid {
		t.Fatalf("used-up code: %v", err)
	}
	users, _ := s.AdminUsers(ctx)
	var amy *AdminUser
	for i := range users {
		if users[i].Name == "amy" {
			amy = &users[i]
		}
	}
	if amy == nil || amy.Quota.Limit == nil || *amy.Quota.Limit != 5 || amy.Invite == nil || amy.Invite.Code != code0 {
		t.Fatalf("amy as the admin sees her: %+v", amy)
	}
	all, _ := s.Invites(ctx)
	for _, in := range all {
		if in.ID == list[0].ID && (in.Status != "used" || len(in.Users) != 2) {
			t.Fatalf("used invite: %+v", in)
		}
	}

	// disabled, expired
	if _, err := s.SetInviteDisabled(ctx, list[1].ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, "cy@example.com", "password1", list[1].Code, ""); code(err) != model.CodeInviteInvalid {
		t.Fatalf("disabled code: %v", err)
	}
	s.db.Exec(`UPDATE invite SET expires_at = 1 WHERE id = ?`, list[2].ID)
	if _, err := s.Register(ctx, "cy@example.com", "password1", list[2].Code, ""); code(err) != model.CodeInviteInvalid {
		t.Fatalf("expired code: %v", err)
	}
	if in, _ := s.invite(ctx, list[2].ID); in.Status != "expired" {
		t.Fatalf("status: %s", in.Status)
	}
	// only unused codes can be deleted
	if err := s.DeleteInvite(ctx, list[0].ID); code(err) != model.CodeConflict {
		t.Fatalf("delete used: %v", err)
	}
	if err := s.DeleteInvite(ctx, list[2].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateInvites(ctx, admin.User.ID, InviteInput{Count: 101}); code(err) != model.CodeBadRequest {
		t.Fatalf("count limit: %v", err)
	}
	// a new invite without quota gives the default
	def, _ := s.CreateInvites(ctx, admin.User.ID, InviteInput{Count: 1})
	r3, err := s.Register(ctx, "dee@example.com", "password1", def[0].Code, "")
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := s.adminUser(ctx, r3.User.ID); u.Quota.Limit == nil || *u.Quota.Limit != 200 {
		t.Fatalf("default quota: %+v", u.Quota)
	}
}

// Login by name or email; a disabled account cannot log in and loses its sessions; delete and demote guards.
func TestLoginDisableAndGuards(t *testing.T) {
	s, ctx := setup(t)
	admin, _ := s.Setup(ctx, "admin", "adminpass", "t")
	u, err := s.AdminCreateUser(ctx, NewUser{Name: "eve", Email: "eve@example.com", Password: "secret12"})
	if err != nil || u.Role != "user" || u.Quota.Limit == nil || *u.Quota.Limit != 200 {
		t.Fatalf("create: %v %+v", err, u)
	}
	byName, err := s.Login(ctx, "eve", "secret12", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, "EVE@example.com", "secret12", ""); err != nil {
		t.Fatalf("login by email: %v", err)
	}
	if _, err := s.Login(ctx, "eve@example.com", "wrong", ""); code(err) != model.CodeUnauthorized {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := s.Authenticate(ctx, byName.Token); err != nil {
		t.Fatal(err)
	}
	var seen int64
	s.db.QueryRow(`SELECT COALESCE(last_seen_at, 0) FROM user WHERE id = ?`, u.ID).Scan(&seen)
	if seen == 0 {
		t.Fatal("last_seen_at not set")
	}

	dis := true
	if _, err := s.UpdateUser(ctx, admin.User.ID, u.ID, UserPatch{Disabled: &dis}, map[string]json.RawMessage{"disabled": nil}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, byName.Token); code(err) != model.CodeUnauthorized {
		t.Fatalf("a disabled user's session still works: %v", err)
	}
	_, err = s.Login(ctx, "eve", "secret12", "")
	if ue := model.AsUserError(err); ue.Code != model.CodeAccountDisabled || ue.HTTPStatus() != 403 {
		t.Fatalf("disabled login: %v", err)
	}

	// quota: null = unlimited
	up, err := s.UpdateUser(ctx, admin.User.ID, u.ID, UserPatch{}, map[string]json.RawMessage{"quota": json.RawMessage("null")})
	if err != nil || up.Quota.Limit != nil {
		t.Fatalf("unlimited: %v %+v", err, up)
	}
	// guards
	if err := s.DeleteUser(ctx, admin.User.ID, admin.User.ID); code(err) != model.CodeBadRequest {
		t.Fatalf("delete yourself: %v", err)
	}
	user := "user"
	if _, err := s.UpdateUser(ctx, admin.User.ID, admin.User.ID, UserPatch{Role: &user}, map[string]json.RawMessage{"role": nil}); code(err) != model.CodeBadRequest {
		t.Fatalf("demote yourself: %v", err)
	}
	if _, err := s.UpdateUser(ctx, admin.User.ID, admin.User.ID, UserPatch{Disabled: &dis}, map[string]json.RawMessage{"disabled": nil}); code(err) != model.CodeBadRequest {
		t.Fatalf("disable yourself: %v", err)
	}
	second, _ := s.AdminCreateUser(ctx, NewUser{Name: "root2", Password: "secret12", Role: "admin"})
	if second.Quota.Limit != nil {
		t.Fatalf("admin with quota: %+v", second.Quota)
	}
	// with two admins one may go; the last one stays
	if err := s.DeleteUser(ctx, second.ID, admin.User.ID); err != nil {
		t.Fatalf("delete one of two admins: %v", err)
	}
	if err := s.DeleteUser(ctx, u.ID, second.ID); code(err) != model.CodeBadRequest {
		t.Fatalf("delete the last admin: %v", err)
	}
	if err := s.DeleteUser(ctx, second.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	st, err := s.Stats(ctx)
	if err != nil || st.Users != 1 || len(st.Daily) != 30 {
		t.Fatalf("stats: %v %+v", err, st)
	}
}
