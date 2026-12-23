package domain

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
)

func (s *Service) registerProgramRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	mux.Handle("GET /api/fitness/programs", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed, code, msg := s.resolveScopeClientIDs(me, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}
		s.mu.RLock()
		out := make([]*Program, 0)
		for _, p := range s.programs {
			if !allowed[p.ClientID] {
				continue
			}
			cp := *p
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"programs": out})
	})))

	mux.Handle("POST /api/fitness/programs", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		var req Program
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Name) == "" {
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
		if !s.canAccessClient(me, req.ClientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		req.ID = "prg-" + newID()[:12]
		req.TrainerID = u.ID
		if req.Weeks <= 0 {
			req.Weeks = 4
		}
		req.Active = true
		req.CreatedAt = time.Now().UTC()
		req.UpdatedAt = req.CreatedAt
		s.mu.Lock()
		s.programs[req.ID] = &req
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, req)
	})))
}
