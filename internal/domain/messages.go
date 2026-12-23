package domain

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/chat"
)

func (s *Service) registerMessageRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	// Form Checks (client_id / group_id scoped + access-checked)
	mux.Handle("GET /api/fitness/form-checks", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed, code, msg := s.resolveScopeClientIDs(me, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}
		s.mu.RLock()
		out := make([]*FormCheck, 0)
		for _, fc := range s.formCheck {
			if !allowed[fc.ClientID] {
				continue
			}
			cp := *fc
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		slices.SortFunc(out, func(a, b *FormCheck) int { return b.CreatedAt.Compare(a.CreatedAt) })
		writeJSON(w, http.StatusOK, map[string]any{"form_checks": out})
	})))

	mux.Handle("POST /api/fitness/form-checks", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		prof := s.ensureProfile(u)
		var req struct {
			ClientID     string `json:"client_id"`
			WorkoutID    string `json:"workout_id"`
			WorkoutTitle string `json:"workout_title"`
			SessionID    string `json:"session_id"`
			MediaAssetID string `json:"media_asset_id"`
			ClientNotes  string `json:"client_notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.MediaAssetID == "" {
			http.Error(w, "media_asset_id is required", http.StatusBadRequest)
			return
		}
		clientID := req.ClientID
		if clientID == "" {
			clientID = u.ID
		}
		var cues []string
		title := req.WorkoutTitle
		s.mu.RLock()
		if wkt, ok := s.workouts[req.WorkoutID]; ok {
			cues = wkt.CoachingCues
			if title == "" {
				title = wkt.Title
			}
		}
		s.mu.RUnlock()
		if title == "" {
			title = "Exercise Form Check"
		}

		var blob *MediaBlob
		if s.deps.Media != nil {
			if asset, data, err := s.deps.Media.ReadAsset(req.MediaAssetID, 20<<20); err == nil {
				blob = &MediaBlob{ContentType: asset.ContentType, Data: data}
			}
		}
		aiEval, _ := s.gemini.EvaluateFormMedia(r.Context(), title, cues, req.ClientNotes, blob)

		trainerID := prof.TrainerID
		if trainerID == "" {
			trainerID = "trainer-default"
		}
		fc := &FormCheck{
			ID:           "fc-" + newID()[:12],
			ClientID:     clientID,
			TrainerID:    trainerID,
			WorkoutID:    req.WorkoutID,
			WorkoutTitle: title,
			SessionID:    req.SessionID,
			MediaAssetID: req.MediaAssetID,
			ClientNotes:  req.ClientNotes,
			AIEvaluation: aiEval,
			Status:       "pending",
			CreatedAt:    time.Now().UTC(),
		}
		s.mu.Lock()
		s.formCheck[fc.ID] = fc
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, fc)
	})))

	mux.Handle("POST /api/fitness/form-checks/{id}/review", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		var req struct {
			TrainerFeedback string `json:"trainer_feedback"`
			PostToChat      bool   `json:"post_to_chat"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		fc, ok := s.formCheck[r.PathValue("id")]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "form check not found", http.StatusNotFound)
			return
		}
		now := time.Now().UTC()
		fc.TrainerFeedback = strings.TrimSpace(req.TrainerFeedback)
		fc.Status = "reviewed"
		fc.ReviewedAt = &now
		cp := *fc
		s.mu.Unlock()

		if req.PostToChat && s.deps.Chat != nil && cp.TrainerFeedback != "" {
			room := s.deps.Chat.EnsureRoom("Coaching", "coaching", cp.ClientID, []string{u.ID, cp.ClientID}, nil)
			_, _ = s.deps.Chat.PostMessage(r.Context(), chat.Message{
				RoomID:       room.ID,
				SenderUserID: u.ID,
				SenderName:   u.DisplayName,
				SenderRole:   "trainer",
				Channel:      "app",
				Body:         fmt.Sprintf("**Form Check Feedback (%s):**\n%s", cp.WorkoutTitle, cp.TrainerFeedback),
				Status:       "sent",
			})
		}
		writeJSON(w, http.StatusOK, cp)
	})))

	// Scheduled Reminders (client_id / group_id scoped + access-checked)
	mux.Handle("GET /api/fitness/reminders", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed, code, msg := s.resolveScopeClientIDs(me, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}
		s.mu.RLock()
		out := make([]*Reminder, 0)
		for _, rem := range s.reminders {
			if !allowed[rem.ClientID] {
				continue
			}
			cp := *rem
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"reminders": out})
	})))

	mux.Handle("POST /api/fitness/reminders", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		var req Reminder
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Message) == "" {
			http.Error(w, "title and message are required", http.StatusBadRequest)
			return
		}
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
		if !s.canAccessClient(me, req.ClientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		req.ID = "rem-" + newID()[:12]
		req.TrainerID = u.ID
		if req.Kind == "" {
			req.Kind = "session"
		}
		if req.ScheduleTime == "" {
			req.ScheduleTime = "08:00"
		}
		if len(req.Channels) == 0 {
			req.Channels = []string{"sms", "email"}
		}
		req.Active = true
		req.CreatedAt = time.Now().UTC()
		s.mu.Lock()
		s.reminders[req.ID] = &req
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, req)
	})))

	mux.Handle("POST /api/fitness/reminders/{id}/send-now", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		rem, ok := s.reminders[r.PathValue("id")]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "reminder not found", http.StatusNotFound)
			return
		}
		now := time.Now().UTC()
		rem.LastSentAt = &now
		cp := *rem
		s.mu.Unlock()
		s.sendReminder(r.Context(), &cp)
		writeJSON(w, http.StatusOK, cp)
	})))

	mux.Handle("DELETE /api/fitness/reminders/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		delete(s.reminders, r.PathValue("id"))
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))
}
