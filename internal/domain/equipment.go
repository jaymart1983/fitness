package domain

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
)

func (s *Service) registerEquipmentRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	mux.Handle("GET /api/fitness/equipment", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed, code, msg := s.resolveScopeClientIDs(me, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}
		s.mu.RLock()
		out := make([]*EquipmentItem, 0)
		for _, eq := range s.equipment {
			if !allowed[eq.ClientID] {
				continue
			}
			cp := *eq
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"equipment": out})
	})))

	mux.Handle("POST /api/fitness/equipment", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		var req EquipmentItem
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
		req.ID = "eq-" + newID()[:12]
		req.Confirmed = true
		req.CreatedAt = time.Now().UTC()
		s.mu.Lock()
		s.equipment[req.ID] = &req
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, req)
	})))

	mux.Handle("DELETE /api/fitness/equipment/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		delete(s.equipment, r.PathValue("id"))
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))

	mux.Handle("POST /api/fitness/equipment/scan", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		var req struct {
			ClientID      string   `json:"client_id"`
			MediaAssetIDs []string `json:"media_asset_ids"`
			Notes         string   `json:"notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		clientID := req.ClientID
		if clientID == "" {
			clientID = u.ID
		}
		if !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var blobs []MediaBlob
		if s.deps.Media != nil {
			for _, id := range req.MediaAssetIDs {
				if asset, data, err := s.deps.Media.ReadAsset(id, 20<<20); err == nil {
					blobs = append(blobs, MediaBlob{ContentType: asset.ContentType, Data: data})
				}
			}
		}
		detected, err := s.gemini.AnalyzeEquipmentMedia(r.Context(), blobs, req.Notes)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		var photoID string
		if len(req.MediaAssetIDs) > 0 {
			photoID = req.MediaAssetIDs[0]
		}
		created := make([]*EquipmentItem, 0, len(detected))
		now := time.Now().UTC()
		s.mu.Lock()
		for _, item := range detected {
			eq := &EquipmentItem{
				ID:           "eq-" + newID()[:12],
				ClientID:     clientID,
				Name:         item.Name,
				Category:     item.Category,
				Details:      item.Details,
				PhotoAssetID: photoID,
				DetectedByAI: true,
				Confirmed:    true,
				CreatedAt:    now,
			}
			s.equipment[eq.ID] = eq
			cp := *eq
			created = append(created, &cp)
		}
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, map[string]any{"detected": created})
	})))
}
