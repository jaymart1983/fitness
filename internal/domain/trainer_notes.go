package domain

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
)

const maxTrainerNoteLength = 4000

func (s *Service) registerTrainerNoteRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	mux.Handle("GET /api/fitness/clients/{id}/notes", reqAuth(http.HandlerFunc(s.handleListTrainerClientNotes)))
	mux.Handle("POST /api/fitness/clients/{id}/notes", reqAuth(http.HandlerFunc(s.handleCreateTrainerClientNote)))
	mux.Handle("PUT /api/fitness/clients/{id}/notes/{noteId}", reqAuth(http.HandlerFunc(s.handleUpdateTrainerClientNote)))
	mux.Handle("PATCH /api/fitness/clients/{id}/notes/{noteId}", reqAuth(http.HandlerFunc(s.handleUpdateTrainerClientNote)))
	mux.Handle("DELETE /api/fitness/clients/{id}/notes/{noteId}", reqAuth(http.HandlerFunc(s.handleDeleteTrainerClientNote)))
}

func (s *Service) handleListTrainerClientNotes(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	clientID := r.PathValue("id")
	if !s.canManageClientNotes(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.RLock()
	raw := s.trainerNotes[clientID]
	out := make([]*TrainerClientNote, 0, len(raw))
	for _, n := range raw {
		cp := *n
		out = append(out, &cp)
	}
	s.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})

	writeJSON(w, http.StatusOK, map[string]any{"notes": out})
}

func (s *Service) handleCreateTrainerClientNote(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	clientID := r.PathValue("id")
	if !s.canManageClientNotes(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var req struct {
		Body   string `json:"body"`
		Pinned bool   `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		http.Error(w, "note body is required", http.StatusBadRequest)
		return
	}
	if len(body) > maxTrainerNoteLength {
		http.Error(w, "note body exceeds maximum length", http.StatusBadRequest)
		return
	}

	now := time.Now().UTC()
	note := &TrainerClientNote{
		ID:         "tnote-" + newID()[:12],
		ClientID:   clientID,
		TrainerID:  me.UserID,
		AuthorName: me.DisplayName,
		Body:       body,
		Pinned:     req.Pinned,
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	s.mu.Lock()
	s.trainerNotes[clientID] = append([]*TrainerClientNote{note}, s.trainerNotes[clientID]...)
	cp := *note
	s.mu.Unlock()

	writeJSON(w, http.StatusCreated, &cp)
}

func (s *Service) handleUpdateTrainerClientNote(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	clientID := r.PathValue("id")
	noteID := r.PathValue("noteId")
	if !s.canManageClientNotes(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var req struct {
		Body   *string `json:"body"`
		Pinned *bool   `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.Body == nil && req.Pinned == nil {
		http.Error(w, "nothing to update", http.StatusBadRequest)
		return
	}
	var trimmed string
	if req.Body != nil {
		trimmed = strings.TrimSpace(*req.Body)
		if trimmed == "" {
			http.Error(w, "note body cannot be empty", http.StatusBadRequest)
			return
		}
		if len(trimmed) > maxTrainerNoteLength {
			http.Error(w, "note body exceeds maximum length", http.StatusBadRequest)
			return
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range s.trainerNotes[clientID] {
		if n.ID == noteID {
			if req.Body != nil {
				n.Body = trimmed
			}
			if req.Pinned != nil {
				n.Pinned = *req.Pinned
			}
			n.UpdatedAt = time.Now().UTC()
			cp := *n
			writeJSON(w, http.StatusOK, &cp)
			return
		}
	}
	http.Error(w, "note not found", http.StatusNotFound)
}

func (s *Service) handleDeleteTrainerClientNote(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	clientID := r.PathValue("id")
	noteID := r.PathValue("noteId")
	if !s.canManageClientNotes(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	list := s.trainerNotes[clientID]
	idx := -1
	for i, n := range list {
		if n.ID == noteID {
			idx = i
			break
		}
	}
	if idx == -1 {
		s.mu.Unlock()
		http.Error(w, "note not found", http.StatusNotFound)
		return
	}
	s.trainerNotes[clientID] = append(list[:idx], list[idx+1:]...)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": noteID})
}
