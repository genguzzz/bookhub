package api

import (
	"net/http"

	"bookhub/internal/auth"
	"bookhub/internal/model"
)

// Accounts, personal libraries and the admin console (docs/MULTIUSER.md, docs/API.md §1).

func isAdmin(r *http.Request) bool { p := principal(r); return p != nil && p.User.Role == "admin" }

// ownerFilter is the user id a list is limited to: the caller, or 0 (everything) for an admin.
func ownerFilter(r *http.Request) int64 {
	if isAdmin(r) {
		return 0
	}
	return uid(r)
}

func (s *Server) authRegister(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email      string `json:"email"`
		Password   string `json:"password"`
		InviteCode string `json:"inviteCode"`
		Device     string `json:"device"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	res, err := s.Auth.Register(r.Context(), in.Email, in.Password, in.InviteCode, in.Device)
	if err != nil {
		writeError(w, r, err)
		return
	}
	setTokenCookie(w, r, res.Token)
	writeJSON(w, 200, res)
}

func (s *Server) me(r *http.Request) (any, error) {
	q, err := s.Library.Quota(r.Context(), uid(r))
	if err != nil {
		return nil, err
	}
	return model.Me{User: principal(r).User, Quota: q}, nil
}

type libraryResult struct {
	Added   *int        `json:"added,omitempty"`
	Removed *int        `json:"removed,omitempty"`
	Quota   model.Quota `json:"quota"`
}

func (s *Server) withQuota(r *http.Request, n int, added bool) (any, error) {
	q, err := s.Library.Quota(r.Context(), uid(r))
	if err != nil {
		return nil, err
	}
	if added {
		return libraryResult{Added: &n, Quota: q}, nil
	}
	return libraryResult{Removed: &n, Quota: q}, nil
}

// myLibraryAdd is POST /api/me/library { bookIds?, seriesId? }: store books join the caller's library.
func (s *Server) myLibraryAdd(r *http.Request) (any, error) {
	var in struct {
		BookIDs  []int64 `json:"bookIds"`
		SeriesID *int64  `json:"seriesId"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	var n int
	var err error
	switch {
	case in.SeriesID != nil && len(in.BookIDs) > 0:
		return nil, model.Errorf(model.CodeBadRequest, "bookIds 和 seriesId 只能给一个")
	case in.SeriesID != nil:
		n, err = s.Library.AddSeriesToLibrary(r.Context(), uid(r), *in.SeriesID)
	case len(in.BookIDs) > 0:
		n, err = s.Library.AddToLibrary(r.Context(), uid(r), in.BookIDs)
	default:
		return nil, model.Errorf(model.CodeBadRequest, "需要 bookIds 或 seriesId")
	}
	if err != nil {
		return nil, err
	}
	return s.withQuota(r, n, true)
}

func (s *Server) myLibraryRemoveBook(r *http.Request, id int64) (any, error) {
	n, err := s.Library.RemoveFromLibrary(r.Context(), uid(r), []int64{id})
	if err != nil {
		return nil, err
	}
	return s.withQuota(r, n, false)
}

func (s *Server) myLibraryRemoveSeries(r *http.Request, id int64) (any, error) {
	n, err := s.Library.RemoveSeriesFromLibrary(r.Context(), uid(r), id)
	if err != nil {
		return nil, err
	}
	return s.withQuota(r, n, false)
}

// ---- admin ----

func (s *Server) adminUsers(r *http.Request) (any, error) { return s.Auth.AdminUsers(r.Context()) }

func (s *Server) adminUserCreate(r *http.Request) (any, error) {
	var in struct {
		Name     string  `json:"name"`
		Email    *string `json:"email"`
		Password string  `json:"password"`
		Role     string  `json:"role"`
		Quota    *int    `json:"quota"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	nu := auth.NewUser{Name: in.Name, Password: in.Password, Role: in.Role, Quota: in.Quota}
	if in.Email != nil {
		nu.Email = *in.Email
	}
	return s.Auth.AdminCreateUser(r.Context(), nu)
}

func (s *Server) adminUserPatch(r *http.Request, id int64) (any, error) {
	var p auth.UserPatch
	raw, err := decodeRaw(r, &p)
	if err != nil {
		return nil, err
	}
	return s.Auth.UpdateUser(r.Context(), uid(r), id, p, raw)
}

func (s *Server) adminUserDelete(r *http.Request, id int64) (any, error) {
	return nil, s.Auth.DeleteUser(r.Context(), uid(r), id)
}

func (s *Server) adminStats(r *http.Request) (any, error) { return s.Auth.Stats(r.Context()) }

func (s *Server) adminInvites(r *http.Request) (any, error) { return s.Auth.Invites(r.Context()) }

func (s *Server) adminInviteCreate(r *http.Request) (any, error) {
	var in auth.InviteInput
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return s.Auth.CreateInvites(r.Context(), uid(r), in)
}

func (s *Server) adminInvitePatch(r *http.Request, id int64) (any, error) {
	var in struct {
		Disabled *bool `json:"disabled"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Disabled == nil {
		return nil, model.Errorf(model.CodeBadRequest, "需要 disabled")
	}
	return s.Auth.SetInviteDisabled(r.Context(), id, *in.Disabled)
}

func (s *Server) adminInviteDelete(r *http.Request, id int64) (any, error) {
	return nil, s.Auth.DeleteInvite(r.Context(), id)
}
