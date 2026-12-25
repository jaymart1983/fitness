package domain

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
)

// canUseHouseholdSwitcher enforces strict Fitness isolation: only household Administrators
// may view federated household peer apps or launch cross-app SSO handoffs.
// External Trainer, Client, and Support accounts remain strictly isolated inside Fitness.
func (s *Service) canUseHouseholdSwitcher(u *auth.User, prof *Profile) bool {
	if u == nil {
		return false
	}
	if isBootstrapAdminUser(u) {
		return true
	}
	if prof == nil {
		prof = s.ensureProfile(u)
	}
	return isAdminProfile(prof)
}

func (s *Service) householdSSOAppsFor(u *auth.User, prof *Profile) (bool, []config.SSOAppConfig) {
	if s.deps.Config == nil || !s.canUseHouseholdSwitcher(u, prof) {
		return false, []config.SSOAppConfig{}
	}
	enabled := s.deps.Config.SSOIssuerActive()
	if !enabled || len(s.deps.Config.SSOApps) == 0 {
		return enabled, []config.SSOAppConfig{}
	}
	out := make([]config.SSOAppConfig, len(s.deps.Config.SSOApps))
	copy(out, s.deps.Config.SSOApps)
	return true, out
}

// MountProtectedAuthRoutes mounts platform auth routes (/auth/*, /api/me, /api/me/*,
// /api/users/*, and optional /.well-known/jwks.json) on mux behind Fitness's household
// App Switcher isolation guard.
func (s *Service) MountProtectedAuthRoutes(mux *http.ServeMux, authMux http.Handler) {
	guarded := s.WrapAuthHandler(authMux)
	mux.Handle("/auth/", guarded)
	mux.Handle("/api/me", guarded)
	mux.Handle("/api/me/", guarded)
	mux.Handle("/api/users/", guarded)
	if s.deps.Auth != nil && s.deps.Auth.SSOSigner() != nil {
		mux.Handle("GET /.well-known/jwks.json", authMux)
	}
}

// WrapAuthHandler enforces server-side household App Switcher isolation on platform auth routes:
//   - /auth/sso/launch returns 403 Forbidden for authenticated non-admin users (Trainers, Clients, Support).
//   - /api/me strips sso_apps, sso_targets, and forces sso_enabled=false for non-admin users.
//   - /auth/sso/handoff, /auth/google/start, /auth/google/callback, /auth/config, and /.well-known/jwks.json
//     pass straight through unchanged.
func (s *Service) WrapAuthHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/sso/launch":
			if s.deps.Auth != nil {
				if u, err := s.deps.Auth.AuthenticateRequest(r); err == nil && !s.canUseHouseholdSwitcher(u, nil) {
					w.Header().Set("Cache-Control", "no-store")
					if r.Method == http.MethodPost {
						writeJSON(w, http.StatusForbidden, map[string]any{
							"error": "forbidden: app switcher is restricted to household administrators",
						})
						return
					}
					http.Error(w, "forbidden: app switcher is restricted to household administrators", http.StatusForbidden)
					return
				}
			}
			next.ServeHTTP(w, r)
			return

		case "/api/me":
			if s.deps.Auth != nil {
				if u, err := s.deps.Auth.AuthenticateRequest(r); err == nil && !s.canUseHouseholdSwitcher(u, nil) {
					rec := newResponseBuffer()
					next.ServeHTTP(rec, r)
					copyHeaders(w.Header(), rec.header)
					var payload map[string]any
					if rec.status == http.StatusOK && json.Unmarshal(rec.body.Bytes(), &payload) == nil {
						payload["sso_enabled"] = false
						payload["sso_apps"] = []config.SSOAppConfig{}
						payload["sso_targets"] = []string{}
						w.Header().Del("Content-Length")
						writeJSON(w, http.StatusOK, payload)
						return
					}
					w.WriteHeader(rec.status)
					_, _ = w.Write(rec.body.Bytes())
					return
				}
			}
			next.ServeHTTP(w, r)
			return

		default:
			next.ServeHTTP(w, r)
		}
	})
}

type responseBuffer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newResponseBuffer() *responseBuffer {
	return &responseBuffer{
		header: make(http.Header),
		status: http.StatusOK,
	}
}

func (b *responseBuffer) Header() http.Header         { return b.header }
func (b *responseBuffer) WriteHeader(code int)        { b.status = code }
func (b *responseBuffer) Write(p []byte) (int, error) { return b.body.Write(p) }

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}
