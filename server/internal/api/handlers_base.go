package api

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"bookhub/internal/auth"
	"bookhub/internal/model"
	"bookhub/internal/sso"
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "version": s.Version, "time": time.Now().UTC()})
}

func (s *Server) authState(w http.ResponseWriter, r *http.Request) {
	need, err := s.Auth.SetupRequired(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	// registration needs an invite code (docs/MULTIUSER.md)
	writeJSON(w, 200, map[string]any{"setupRequired": need, "registration": "invite"})
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Device   string `json:"device"`
}

func (s *Server) authSetup(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if err := decode(r, &c); err != nil {
		writeError(w, r, err)
		return
	}
	res, err := s.Auth.Setup(r.Context(), c.Username, c.Password, c.Device)
	if err != nil {
		writeError(w, r, err)
		return
	}
	setTokenCookie(w, r, res.Token)
	writeJSON(w, 200, res)
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if err := decode(r, &c); err != nil {
		writeError(w, r, err)
		return
	}
	res, err := s.Auth.Login(r.Context(), c.Username, c.Password, c.Device)
	if err != nil {
		writeError(w, r, err)
		return
	}
	setTokenCookie(w, r, res.Token)
	writeJSON(w, 200, res)
}

// sso signs the configured account in through the OpenID Connect provider (docs/API.md "Single sign-on").
func (s *Server) sso() *sso.Handler {
	h, err := sso.New(s.Cfg.SSO, sso.Options{
		SignIn: func(w http.ResponseWriter, r *http.Request) error {
			res, err := s.Auth.LoginAs(r.Context(), s.Cfg.SSOUser, "网页（统一登录）")
			if err == nil {
				setTokenCookie(w, r, res.Token)
			}
			return err
		},
		AppToken: func(r *http.Request) (any, error) {
			return s.Auth.LoginAs(r.Context(), s.Cfg.SSOUser, "App（统一登录）")
		},
		AppRedirects: []string{"bookhub://sso"},
		Login:        "/login",
	})
	if err != nil {
		log.Error("single sign-on stays off", "err", err)
	}
	return h
}

func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := s.Auth.RevokeToken(r.Context(), p.User.ID, p.TokenID); err != nil {
		writeError(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	w.WriteHeader(http.StatusNoContent)
}

func setTokenCookie(w http.ResponseWriter, r *http.Request, tok string) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", MaxAge: 365 * 24 * 3600,
	})
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	s.Hub.ServeSSE(w, r, principal(r).User.ID, isAdmin(r))
}

func (s *Server) metadataProviders(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.Meta.List())
}

func (s *Server) sourcesList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.Sources.List(r.Context()))
}

func (s *Server) sourceGet(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	info, ok := s.Sources.Info(r.Context(), id)
	if !ok {
		writeError(w, r, model.Errorf(model.CodeNotFound, "没有这个来源：%s", id))
		return
	}
	settings := []model.SourceSetting{}
	if src, ok := s.Sources.Get(id); ok {
		if c, ok := src.(model.Configurable); ok {
			settings = c.Settings()
		}
	}
	writeJSON(w, 200, struct {
		model.SourceInfo
		Settings []model.SourceSetting `json:"settings"`
	}{info, settings})
}

func (s *Server) tasksList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.Tasks.List(r.Context(), ownerFilter(r), q.Get("state"), q.Get("kind"), 50)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, 200, list)
}
