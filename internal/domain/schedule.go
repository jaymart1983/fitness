package domain

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
)

func (s *Service) registerScheduleRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	mux.Handle("GET /api/fitness/schedule", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed, code, msg := s.resolveScopeClientIDs(me, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}
		s.mu.RLock()
		out := make([]*ScheduledSession, 0)
		for _, ses := range s.sessions {
			if !allowed[ses.ClientID] {
				continue
			}
			cp := *ses
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		slices.SortFunc(out, func(a, b *ScheduledSession) int {
			return strings.Compare(a.ScheduledDate, b.ScheduledDate)
		})
		writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
	})))

	mux.Handle("POST /api/fitness/schedule", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		var req ScheduledSession
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
		if !s.canAccessClient(me, req.ClientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		req.ID = "ses-" + newID()[:12]
		req.TrainerID = u.ID
		if req.ScheduledDate == "" {
			req.ScheduledDate = time.Now().Format("2006-01-02")
		}
		if req.Status == "" {
			req.Status = "scheduled"
		}
		if req.WorkoutTitle == "" && req.WorkoutID != "" {
			s.mu.RLock()
			if wkt, ok := s.workouts[req.WorkoutID]; ok {
				req.WorkoutTitle = wkt.Title
			}
			s.mu.RUnlock()
		}
		req.CreatedAt = time.Now().UTC()
		req.UpdatedAt = req.CreatedAt
		s.mu.Lock()
		s.sessions[req.ID] = &req
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, req)
	})))

	mux.Handle("PATCH /api/fitness/schedule/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Completed *bool   `json:"completed"`
			Notes     *string `json:"notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		ses, ok := s.sessions[r.PathValue("id")]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		if req.Completed != nil {
			ses.Completed = *req.Completed
			if ses.Completed {
				now := time.Now().UTC()
				ses.CompletedAt = &now
				ses.Status = "completed"
			} else {
				ses.CompletedAt = nil
				ses.Status = "scheduled"
			}
		}
		if req.Notes != nil {
			ses.Notes = strings.TrimSpace(*req.Notes)
		}
		ses.UpdatedAt = time.Now().UTC()
		cp := *ses
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, cp)
	})))
}
