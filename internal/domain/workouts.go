package domain

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
)

func (s *Service) registerWorkoutRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	// Workout Library (supports ?client_id=...&match_equipment=1 to filter by client's available equipment!)
	mux.Handle("GET /api/fitness/workouts", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
		matchEquip := r.URL.Query().Get("match_equipment") == "1"
		if clientID != "" && !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		s.mu.RLock()
		var clientEquip []*EquipmentItem
		if clientID != "" && matchEquip {
			for _, eq := range s.equipment {
				if eq.ClientID == clientID {
					clientEquip = append(clientEquip, eq)
				}
			}
		}
		out := make([]*Workout, 0, len(s.workouts))
		for _, wkt := range s.workouts {
			if clientID != "" && matchEquip && !workoutMatchesClientEquipment(wkt, clientEquip) {
				continue
			}
			cp := *wkt
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		slices.SortFunc(out, func(a, b *Workout) int { return b.CreatedAt.Compare(a.CreatedAt) })
		writeJSON(w, http.StatusOK, map[string]any{
			"workouts":           out,
			"filtered_by_client": clientID != "" && matchEquip,
			"equipment_count":    len(clientEquip),
		})
	})))

	mux.Handle("POST /api/fitness/workouts", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		var req Workout
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Title) == "" {
			http.Error(w, "title is required", http.StatusBadRequest)
			return
		}
		req.ID = "wkt-" + newID()[:12]
		req.TrainerID = u.ID
		req.CreatedAt = time.Now().UTC()
		if req.Category == "" {
			req.Category = "Strength"
		}
		if req.Difficulty == "" {
			req.Difficulty = "intermediate"
		}
		if req.Visibility == "" {
			req.Visibility = "private"
		}
		s.mu.Lock()
		s.workouts[req.ID] = &req
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, req)
	})))

	mux.Handle("DELETE /api/fitness/workouts/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		delete(s.workouts, r.PathValue("id"))
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))
}
