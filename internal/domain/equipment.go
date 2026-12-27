package domain

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
)

// EquipmentBrandPhoto is the JSON projection of a brand/variation photo entry.
type EquipmentBrandPhoto struct {
	AssetID string `json:"asset_id"`
	Brand   string `json:"brand"`
	Caption string `json:"caption,omitempty"`
	AddedBy string `json:"added_by,omitempty"`
}

// EquipmentCommentView is the JSON projection of a trainer comment entry.
type EquipmentCommentView struct {
	ID          string    `json:"id"`
	TrainerID   string    `json:"trainer_id"`
	TrainerName string    `json:"trainer_name"`
	Text        string    `json:"text"`
	CreatedAt   time.Time `json:"created_at"`
}

// EquipmentCatalogView enriches EquipmentCatalogItem with canonical + convenience fields
// for brand_photos, comments, and overrides_global_id.
type EquipmentCatalogView struct {
	EquipmentCatalogItem
	OverridesGlobalID string                 `json:"overrides_global_id,omitempty"`
	BrandPhotos       []EquipmentBrandPhoto  `json:"brand_photos"`
	Comments          []EquipmentCommentView `json:"comments"`
}

// EquipmentSubmissionView enriches EquipmentIntakeItem with resolved display names.
type EquipmentSubmissionView struct {
	EquipmentIntakeItem
	ClientName           string `json:"client_name,omitempty"`
	MatchedEquipmentName string `json:"matched_equipment_name,omitempty"`
	MatchedScope         string `json:"matched_scope,omitempty"`
}

func (s *Service) seedGlobalEquipmentDefaults() {
	now := time.Now().UTC()
	extras := []EquipmentCatalogItem{
		{
			ID:          "eqcat-cable-machine",
			Scope:       "global",
			Name:        "Cable Machine",
			Category:    "Machines",
			Description: "Functional trainer or adjustable pulley cable stack for constant-tension movements.",
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "eqcat-pullup-bar",
			Scope:       "global",
			Name:        "Pull-Up Bar",
			Category:    "Benches & Racks",
			Description: "Wall-mounted, doorway, or rack-mounted overhead pull-up bar.",
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "eqcat-squat-rack",
			Scope:       "global",
			Name:        "Squat Rack",
			Category:    "Benches & Racks",
			Description: "Power rack, half rack, or squat stand with safety pins/arms.",
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			ID:          "eqcat-resistance-bands",
			Scope:       "global",
			Name:        "Resistance Bands",
			Category:    "Accessories",
			Description: "Loop, mini, or handle elastic resistance bands for mobility and progressive resistance.",
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range extras {
		item := extras[i]
		if _, exists := s.equipmentCatalog[item.ID]; !exists {
			s.equipmentCatalog[item.ID] = &item
		}
	}
}

func (s *Service) registerEquipmentRoutes(mux *http.ServeMux) {
	if s.deps.DB == nil {
		s.seedGlobalEquipmentDefaults()
	}
	reqAuth := s.deps.Auth.RequireAuth

	// GET /api/fitness/equipment — returns scoped client equipment, resolved global+private+override catalog,
	// and visible client AI intake submissions.
	mux.Handle("GET /api/fitness/equipment", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed, code, msg := s.resolveScopeClientIDs(me, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}

		s.mu.RLock()
		clientItems := make([]*EquipmentItem, 0)
		for _, eq := range s.equipment {
			if !allowed[eq.ClientID] {
				continue
			}
			cp := *eq
			clientItems = append(clientItems, &cp)
		}
		slices.SortFunc(clientItems, func(a, b *EquipmentItem) int {
			if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
				return c
			}
			return b.CreatedAt.Compare(a.CreatedAt)
		})

		catalogTrainerID := me.UserID
		if !isCoachProfile(me) {
			catalogTrainerID = me.TrainerID
		}
		catalog := s.resolveCatalogForTrainerLocked(catalogTrainerID)

		includeAllSubs := !isCoachProfile(me) || strings.EqualFold(r.URL.Query().Get("status"), "all")
		submissions, pendingCount := s.listSubmissionsLocked(me, allowed, includeAllSubs, r.URL.Query().Get("status"))
		s.mu.RUnlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"equipment":     clientItems,
			"catalog":       catalog,
			"submissions":   submissions,
			"pending_count": pendingCount,
		})
	})))

	// POST /api/fitness/my-gym/equipment — Authenticated client picks an item from the global catalog
	// OR adds a custom equipment item to their own My Gym inventory (never publishes to the global catalog).
	mux.Handle("POST /api/fitness/my-gym/equipment", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !hasCapability(me, CapClientData) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			CatalogID string `json:"catalog_id"`
			Name      string `json:"name"`
			Category  string `json:"category"`
			Details   string `json:"details"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		now := time.Now().UTC()
		s.mu.Lock()
		catID := strings.TrimSpace(req.CatalogID)
		name := strings.TrimSpace(req.Name)
		category := strings.TrimSpace(req.Category)
		details := strings.TrimSpace(req.Details)
		photoID := ""

		if catID != "" {
			cat, ok := s.equipmentCatalog[catID]
			if !ok {
				s.mu.Unlock()
				http.Error(w, "catalog equipment not found", http.StatusNotFound)
				return
			}
			// Deduplicate if client already added this catalog item.
			for _, existing := range s.equipment {
				if existing.ClientID == me.UserID && existing.CatalogID == cat.ID {
					cp := *existing
					s.mu.Unlock()
					writeJSON(w, http.StatusOK, cp)
					return
				}
			}
			if name == "" {
				name = cat.Name
			}
			if category == "" {
				category = cat.Category
			}
			if details == "" {
				details = cat.Description
			}
			if len(cat.PhotoAssetIDs) > 0 {
				photoID = cat.PhotoAssetIDs[0]
			}
		}
		if name == "" {
			s.mu.Unlock()
			http.Error(w, "name or catalog_id is required", http.StatusBadRequest)
			return
		}
		if category == "" {
			category = "General"
		}

		eq := &EquipmentItem{
			ID:           s.newEntityUUID("eq-"),
			ClientID:     me.UserID,
			CatalogID:    catID,
			Name:         name,
			Category:     category,
			Details:      details,
			PhotoAssetID: photoID,
			Confirmed:    true,
			CreatedAt:    now,
		}
		s.equipment[eq.ID] = eq
		if p, ok := s.profiles[me.UserID]; ok {
			p.UpdatedAt = now
			s.refreshOnboardingCompletedLocked(p)
		}
		cp := *eq
		s.mu.Unlock()

		writeJSON(w, http.StatusCreated, cp)
	})))

	// DELETE /api/fitness/my-gym/equipment/{id} — Authenticated client removes an equipment item from their own My Gym.
	mux.Handle("DELETE /api/fitness/my-gym/equipment/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !hasCapability(me, CapClientData) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))
		s.mu.Lock()
		eq, ok := s.equipment[id]
		if !ok {
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		if eq.ClientID != me.UserID && !s.canAccessClient(me, eq.ClientID) {
			s.mu.Unlock()
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		delete(s.equipment, id)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))

	// POST /api/fitness/equipment — Trainer/Admin/Support creation of Global or Private catalog equipment
	// (and optional client assignment for coaches). Clients receive 403 Forbidden.
	mux.Handle("POST /api/fitness/equipment", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !canManageEquipmentLibrary(me) {
			http.Error(w, "forbidden: clients cannot directly publish equipment; upload gym media for trainer review", http.StatusForbidden)
			return
		}

		var req struct {
			ClientID        string                    `json:"client_id"`
			CatalogID       string                    `json:"catalog_id"`
			Name            string                    `json:"name"`
			Category        string                    `json:"category"`
			Description     string                    `json:"description"`
			Details         string                    `json:"details"`
			Scope           string                    `json:"scope"`      // "global" | "private"
			Visibility      string                    `json:"visibility"` // alias for scope
			PhotoAssetID    string                    `json:"photo_asset_id"`
			PhotoAssetIDs   []string                  `json:"photo_asset_ids"`
			BrandVariations []EquipmentBrandVariation `json:"brand_variations"`
			BrandPhotos     []EquipmentBrandPhoto     `json:"brand_photos"`
			Comment         string                    `json:"comment"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		clientID := strings.TrimSpace(req.ClientID)
		if clientID != "" && !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden: client not accessible", http.StatusForbidden)
			return
		}

		now := time.Now().UTC()

		// Optional shortcut: link an existing catalog item directly to a client's equipment list.
		if catID := strings.TrimSpace(req.CatalogID); catID != "" && clientID != "" && strings.TrimSpace(req.Name) == "" {
			s.mu.Lock()
			cat, ok := s.equipmentCatalog[catID]
			if !ok {
				s.mu.Unlock()
				http.Error(w, "catalog equipment not found", http.StatusNotFound)
				return
			}
			photoID := strings.TrimSpace(req.PhotoAssetID)
			if photoID == "" && len(cat.PhotoAssetIDs) > 0 {
				photoID = cat.PhotoAssetIDs[0]
			}
			details := strings.TrimSpace(req.Details)
			if details == "" {
				details = cat.Description
			}
			eq := &EquipmentItem{
				ID:           s.newEntityUUID("eq-"),
				ClientID:     clientID,
				CatalogID:    cat.ID,
				Name:         cat.Name,
				Category:     cat.Category,
				Details:      details,
				PhotoAssetID: photoID,
				Confirmed:    true,
				CreatedAt:    now,
			}
			s.equipment[eq.ID] = eq
			cp := *eq
			s.mu.Unlock()
			writeJSON(w, http.StatusCreated, cp)
			return
		}

		name := strings.TrimSpace(req.Name)
		if name == "" {
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}
		category := strings.TrimSpace(req.Category)
		if category == "" {
			category = "General"
		}
		description := strings.TrimSpace(req.Description)
		if description == "" {
			description = strings.TrimSpace(req.Details)
		}
		scope := strings.ToLower(strings.TrimSpace(req.Scope))
		if scope == "" {
			scope = strings.ToLower(strings.TrimSpace(req.Visibility))
		}
		if scope != "global" {
			scope = "private"
		}

		variations := mergeBrandInputs(req.BrandVariations, req.BrandPhotos, me.DisplayName)
		photoIDs := collectPhotoIDs(req.PhotoAssetID, req.PhotoAssetIDs, variations)

		var comments []EquipmentComment
		if c := strings.TrimSpace(req.Comment); c != "" {
			comments = append(comments, EquipmentComment{
				ID:         "eqc-" + newID()[:10],
				TrainerID:  me.UserID,
				AuthorName: me.DisplayName,
				Body:       c,
				CreatedAt:  now,
			})
		}

		catItem := &EquipmentCatalogItem{
			ID:              s.newEntityUUID("eqcat-"),
			Scope:           scope,
			TrainerID:       me.UserID,
			Name:            name,
			Category:        category,
			Description:     description,
			BrandVariations: variations,
			PhotoAssetIDs:   photoIDs,
			TrainerComments: comments,
			CreatedAt:       now,
			UpdatedAt:       now,
		}

		var createdClientEq *EquipmentItem
		s.mu.Lock()
		s.equipmentCatalog[catItem.ID] = catItem
		if clientID != "" {
			firstPhoto := ""
			if len(photoIDs) > 0 {
				firstPhoto = photoIDs[0]
			}
			eq := &EquipmentItem{
				ID:           s.newEntityUUID("eq-"),
				ClientID:     clientID,
				CatalogID:    catItem.ID,
				Name:         catItem.Name,
				Category:     catItem.Category,
				Details:      catItem.Description,
				PhotoAssetID: firstPhoto,
				Confirmed:    true,
				CreatedAt:    now,
			}
			s.equipment[eq.ID] = eq
			cp := *eq
			createdClientEq = &cp
		}
		view := toCatalogView(catItem)
		s.mu.Unlock()

		if createdClientEq != nil {
			writeJSON(w, http.StatusCreated, map[string]any{
				"catalog_item":     view,
				"client_equipment": createdClientEq,
				"id":               view.ID,
				"scope":            view.Scope,
				"name":             view.Name,
			})
			return
		}
		writeJSON(w, http.StatusCreated, view)
	})))

	// POST /api/fitness/equipment/{id}/override — Trainer creates (or updates) a private override
	// of a Global equipment item. Other trainers continue seeing the unmodified Global item.
	mux.Handle("POST /api/fitness/equipment/{id}/override", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !canManageEquipmentLibrary(me) {
			http.Error(w, "forbidden: only trainers can override global equipment", http.StatusForbidden)
			return
		}

		globalID := strings.TrimSpace(r.PathValue("id"))
		var req struct {
			Name            string                    `json:"name"`
			Category        string                    `json:"category"`
			Description     string                    `json:"description"`
			Details         string                    `json:"details"`
			BrandVariations []EquipmentBrandVariation `json:"brand_variations"`
			BrandPhotos     []EquipmentBrandPhoto     `json:"brand_photos"`
			PhotoAssetIDs   []string                  `json:"photo_asset_ids"`
			Comment         string                    `json:"comment"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		now := time.Now().UTC()
		s.mu.Lock()
		base, ok := s.equipmentCatalog[globalID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "equipment not found", http.StatusNotFound)
			return
		}
		if base.Scope != "global" {
			// If trainer passed their own existing override ID, resolve to its ParentGlobalID.
			if base.Scope == "override" && base.TrainerID == me.UserID && base.ParentGlobalID != "" {
				if parent, exists := s.equipmentCatalog[base.ParentGlobalID]; exists {
					base = parent
					globalID = parent.ID
				}
			} else {
				s.mu.Unlock()
				http.Error(w, "only global equipment items can be overridden", http.StatusBadRequest)
				return
			}
		}

		// Find existing override for this trainer + globalID, or clone a fresh private override.
		var ovr *EquipmentCatalogItem
		status := http.StatusCreated
		for _, item := range s.equipmentCatalog {
			if item.Scope == "override" && item.TrainerID == me.UserID && item.ParentGlobalID == globalID {
				ovr = item
				status = http.StatusOK
				break
			}
		}
		if ovr == nil {
			ovr = &EquipmentCatalogItem{
				ID:              s.newEntityUUID("eqcat-ovr-"),
				Scope:           "override",
				ParentGlobalID:  base.ID,
				TrainerID:       me.UserID,
				Name:            base.Name,
				Category:        base.Category,
				Description:     base.Description,
				BrandVariations: append([]EquipmentBrandVariation(nil), base.BrandVariations...),
				PhotoAssetIDs:   append([]string(nil), base.PhotoAssetIDs...),
				TrainerComments: append([]EquipmentComment(nil), base.TrainerComments...),
				CreatedAt:       now,
				UpdatedAt:       now,
			}
			s.equipmentCatalog[ovr.ID] = ovr
		}

		if n := strings.TrimSpace(req.Name); n != "" {
			ovr.Name = n
		}
		if c := strings.TrimSpace(req.Category); c != "" {
			ovr.Category = c
		}
		desc := strings.TrimSpace(req.Description)
		if desc == "" {
			desc = strings.TrimSpace(req.Details)
		}
		if desc != "" {
			ovr.Description = desc
		}
		if extraVars := mergeBrandInputs(req.BrandVariations, req.BrandPhotos, me.DisplayName); len(extraVars) > 0 {
			ovr.BrandVariations = append(ovr.BrandVariations, extraVars...)
			ovr.PhotoAssetIDs = collectPhotoIDs("", append(ovr.PhotoAssetIDs, req.PhotoAssetIDs...), ovr.BrandVariations)
		} else if len(req.PhotoAssetIDs) > 0 {
			ovr.PhotoAssetIDs = collectPhotoIDs("", append(ovr.PhotoAssetIDs, req.PhotoAssetIDs...), ovr.BrandVariations)
		}
		if comment := strings.TrimSpace(req.Comment); comment != "" {
			ovr.TrainerComments = append(ovr.TrainerComments, EquipmentComment{
				ID:         "eqc-" + newID()[:10],
				TrainerID:  me.UserID,
				AuthorName: me.DisplayName,
				Body:       comment,
				CreatedAt:  now,
			})
		}
		ovr.UpdatedAt = now
		view := toCatalogView(ovr)
		s.mu.Unlock()

		writeJSON(w, status, view)
	})))

	// POST /api/fitness/equipment/{id}/contribute — Trainer adds brand-variation photo(s)
	// and/or trainer comment(s) directly to a Global (or own Private/Override) item without forking.
	mux.Handle("POST /api/fitness/equipment/{id}/contribute", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !canManageEquipmentLibrary(me) {
			http.Error(w, "forbidden: only trainers can contribute to equipment items", http.StatusForbidden)
			return
		}

		itemID := strings.TrimSpace(r.PathValue("id"))
		var req struct {
			Brand           string                    `json:"brand"`
			Model           string                    `json:"model"`
			Caption         string                    `json:"caption"`
			AssetID         string                    `json:"asset_id"`
			PhotoAssetID    string                    `json:"photo_asset_id"`
			BrandVariations []EquipmentBrandVariation `json:"brand_variations"`
			BrandPhotos     []EquipmentBrandPhoto     `json:"brand_photos"`
			Comment         string                    `json:"comment"`
			Text            string                    `json:"text"`
			Body            string                    `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		addedVariations := mergeBrandInputs(req.BrandVariations, req.BrandPhotos, me.DisplayName)
		singleAsset := strings.TrimSpace(req.AssetID)
		if singleAsset == "" {
			singleAsset = strings.TrimSpace(req.PhotoAssetID)
		}
		singleBrand := strings.TrimSpace(req.Brand)
		singleCaption := strings.TrimSpace(req.Caption)
		if singleCaption == "" {
			singleCaption = strings.TrimSpace(req.Model)
		}
		if singleBrand != "" || singleAsset != "" || singleCaption != "" {
			if singleBrand == "" {
				singleBrand = "Variation"
			}
			addedVariations = append(addedVariations, EquipmentBrandVariation{
				Brand:        singleBrand,
				Model:        singleCaption,
				PhotoAssetID: singleAsset,
				AddedBy:      me.DisplayName,
			})
		}

		commentText := strings.TrimSpace(req.Comment)
		if commentText == "" {
			commentText = strings.TrimSpace(req.Text)
		}
		if commentText == "" {
			commentText = strings.TrimSpace(req.Body)
		}

		if len(addedVariations) == 0 && commentText == "" {
			http.Error(w, "brand photo/variation or comment text is required", http.StatusBadRequest)
			return
		}

		now := time.Now().UTC()
		s.mu.Lock()
		item, ok := s.equipmentCatalog[itemID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "equipment not found", http.StatusNotFound)
			return
		}
		if item.Scope != "global" && item.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "forbidden: cannot contribute to another trainer's private equipment", http.StatusForbidden)
			return
		}

		if len(addedVariations) > 0 {
			item.BrandVariations = append(item.BrandVariations, addedVariations...)
			item.PhotoAssetIDs = collectPhotoIDs("", item.PhotoAssetIDs, item.BrandVariations)
		}
		if commentText != "" {
			item.TrainerComments = append(item.TrainerComments, EquipmentComment{
				ID:         "eqc-" + newID()[:10],
				TrainerID:  me.UserID,
				AuthorName: me.DisplayName,
				Body:       commentText,
				CreatedAt:  now,
			})
		}
		item.UpdatedAt = now
		view := toCatalogView(item)
		s.mu.Unlock()

		writeJSON(w, http.StatusOK, view)
	})))

	// DELETE /api/fitness/equipment/{id} — Trainer removes a client equipment item OR their own private/override catalog entry.
	mux.Handle("DELETE /api/fitness/equipment/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !canManageEquipmentLibrary(me) {
			http.Error(w, "forbidden: only trainers can delete equipment", http.StatusForbidden)
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))

		s.mu.Lock()
		if eq, ok := s.equipment[id]; ok {
			clientID := eq.ClientID
			s.mu.Unlock()
			if !s.canAccessClient(me, clientID) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			s.mu.Lock()
			delete(s.equipment, id)
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		if cat, ok := s.equipmentCatalog[id]; ok {
			if cat.Scope == "global" {
				s.mu.Unlock()
				http.Error(w, "forbidden: global catalog equipment cannot be deleted; create a private override instead", http.StatusForbidden)
				return
			}
			if cat.TrainerID != me.UserID {
				s.mu.Unlock()
				http.Error(w, "forbidden: cannot delete another trainer's equipment", http.StatusForbidden)
				return
			}
			delete(s.equipmentCatalog, id)
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))

	// POST /api/fitness/equipment/scan — Client (or Trainer) uploads gym photos/video;
	// Gemini AI parses equipment, attempts to match existing Global/Private catalog entries
	// or drafts a new entry, and queues pending items in the Trainer Review Queue.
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
		clientID := strings.TrimSpace(req.ClientID)
		if !isCoachProfile(me) || clientID == "" {
			clientID = me.UserID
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

		now := time.Now().UTC()
		mediaIDs := make([]string, 0, len(req.MediaAssetIDs))
		for _, id := range req.MediaAssetIDs {
			if trimmed := strings.TrimSpace(id); trimmed != "" {
				mediaIDs = append(mediaIDs, trimmed)
			}
		}

		s.mu.Lock()
		trainerID := "trainer-default"
		clientName := clientID
		if cp, ok := s.profiles[clientID]; ok {
			if cp.DisplayName != "" {
				clientName = cp.DisplayName
			}
			if cp.TrainerID != "" {
				trainerID = cp.TrainerID
			}
		}
		if isCoachProfile(me) {
			trainerID = me.UserID
		}

		created := make([]EquipmentSubmissionView, 0, len(detected))
		for _, item := range detected {
			matchedID, confidence := s.matchCatalogEquipmentLocked(item.Name, item.Category, trainerID)
			sub := &EquipmentIntakeItem{
				ID:                  s.newEntityUUID("eqsub-"),
				ClientID:            clientID,
				TrainerID:           trainerID,
				MediaAssetIDs:       append([]string(nil), mediaIDs...),
				ClientNotes:         strings.TrimSpace(req.Notes),
				AISuggestedName:     strings.TrimSpace(item.Name),
				AISuggestedCategory: strings.TrimSpace(item.Category),
				AISuggestedDetails:  strings.TrimSpace(item.Details),
				MatchedEquipmentID:  matchedID,
				Confidence:          confidence,
				Status:              "pending",
				CreatedAt:           now,
			}
			if sub.AISuggestedCategory == "" {
				sub.AISuggestedCategory = "General"
			}
			s.equipmentIntake[sub.ID] = sub
			created = append(created, s.toSubmissionViewLocked(sub))
		}
		s.mu.Unlock()

		if s.deps.Notify != nil && len(created) > 0 && trainerID != "" && trainerID != me.UserID {
			s.deps.Notify.Send(r.Context(), notify.Notification{
				UserID:  trainerID,
				Title:   fmt.Sprintf("Equipment Review Queue (%d new)", len(created)),
				Body:    fmt.Sprintf("%s uploaded gym media for review.", clientName),
				LinkURL: "/equipment",
				Level:   "info",
			})
		}

		writeJSON(w, http.StatusCreated, map[string]any{
			"status":      "pending_review",
			"submissions": created,
			"detected":    created,
		})
	})))

	// GET /api/fitness/equipment/submissions — Trainer review queue (and Client status view).
	mux.Handle("GET /api/fitness/equipment/submissions", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed, code, msg := s.resolveScopeClientIDs(me, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}
		statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
		includeAll := !isCoachProfile(me) || strings.EqualFold(statusFilter, "all")

		s.mu.RLock()
		submissions, pendingCount := s.listSubmissionsLocked(me, allowed, includeAll, statusFilter)
		s.mu.RUnlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"submissions":   submissions,
			"pending_count": pendingCount,
		})
	})))

	// POST /api/fitness/equipment/submissions/{id}/decide — Trainer approves as new Global/Private,
	// merges into existing Global/Private equipment (attaching client brand photo), edits details, or rejects/deletes.
	mux.Handle("POST /api/fitness/equipment/submissions/{id}/decide", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			http.Error(w, "forbidden: only trainers can review equipment submissions", http.StatusForbidden)
			return
		}

		subID := strings.TrimSpace(r.PathValue("id"))
		var req struct {
			Action            string `json:"action"` // "approve_new" | "approve" | "merge" | "reject" | "delete"
			Scope             string `json:"scope"`  // "global" | "private"
			TargetEquipmentID string `json:"target_equipment_id"`
			Name              string `json:"name"`
			Category          string `json:"category"`
			Details           string `json:"details"`
			Brand             string `json:"brand"`
			Caption           string `json:"caption"`
			ReviewerNotes     string `json:"reviewer_notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		action := strings.ToLower(strings.TrimSpace(req.Action))
		if action == "" {
			http.Error(w, "action is required (approve_new, merge, reject, delete)", http.StatusBadRequest)
			return
		}

		s.mu.Lock()
		sub, ok := s.equipmentIntake[subID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "submission not found", http.StatusNotFound)
			return
		}
		clientID := sub.ClientID
		subTrainerID := sub.TrainerID
		s.mu.Unlock()

		if subTrainerID != me.UserID && !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden: client submission not accessible", http.StatusForbidden)
			return
		}

		now := time.Now().UTC()

		switch action {
		case "delete":
			s.mu.Lock()
			delete(s.equipmentIntake, subID)
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": subID})
			return

		case "reject":
			s.mu.Lock()
			sub = s.equipmentIntake[subID]
			if sub == nil {
				s.mu.Unlock()
				http.Error(w, "submission not found", http.StatusNotFound)
				return
			}
			sub.Status = "rejected"
			sub.ReviewerNotes = strings.TrimSpace(req.ReviewerNotes)
			sub.ReviewedAt = &now
			view := s.toSubmissionViewLocked(sub)
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"submission": view})
			return

		case "approve_new", "approve":
			scope := strings.ToLower(strings.TrimSpace(req.Scope))
			if scope != "global" {
				scope = "private"
			}
			s.mu.Lock()
			sub = s.equipmentIntake[subID]
			if sub == nil {
				s.mu.Unlock()
				http.Error(w, "submission not found", http.StatusNotFound)
				return
			}
			name := strings.TrimSpace(req.Name)
			if name == "" {
				name = sub.AISuggestedName
			}
			if name == "" {
				s.mu.Unlock()
				http.Error(w, "equipment name is required", http.StatusBadRequest)
				return
			}
			category := strings.TrimSpace(req.Category)
			if category == "" {
				category = sub.AISuggestedCategory
			}
			if category == "" {
				category = "General"
			}
			details := strings.TrimSpace(req.Details)
			if details == "" {
				details = sub.AISuggestedDetails
			}

			brand := strings.TrimSpace(req.Brand)
			caption := strings.TrimSpace(req.Caption)
			if caption == "" {
				caption = details
			}
			var variations []EquipmentBrandVariation
			for _, assetID := range sub.MediaAssetIDs {
				b := brand
				if b == "" {
					b = "Client Gym Photo"
				}
				variations = append(variations, EquipmentBrandVariation{
					Brand:        b,
					Model:        caption,
					PhotoAssetID: assetID,
					AddedBy:      me.DisplayName,
				})
			}
			if len(variations) == 0 && brand != "" {
				variations = append(variations, EquipmentBrandVariation{
					Brand:   brand,
					Model:   caption,
					AddedBy: me.DisplayName,
				})
			}

			catItem := &EquipmentCatalogItem{
				ID:              s.newEntityUUID("eqcat-"),
				Scope:           scope,
				TrainerID:       me.UserID,
				Name:            name,
				Category:        category,
				Description:     details,
				BrandVariations: variations,
				PhotoAssetIDs:   collectPhotoIDs("", sub.MediaAssetIDs, variations),
				CreatedAt:       now,
				UpdatedAt:       now,
			}
			s.equipmentCatalog[catItem.ID] = catItem

			clientEq := s.ensureClientEquipmentLocked(sub.ClientID, catItem, details, firstNonEmptyEquipAsset(sub.MediaAssetIDs), true, now)

			sub.AISuggestedName = name
			sub.AISuggestedCategory = category
			sub.AISuggestedDetails = details
			sub.MatchedEquipmentID = catItem.ID
			sub.Status = "approved"
			sub.ReviewerNotes = strings.TrimSpace(req.ReviewerNotes)
			sub.ReviewedAt = &now

			subView := s.toSubmissionViewLocked(sub)
			catView := toCatalogView(catItem)
			eqCopy := *clientEq
			s.mu.Unlock()

			writeJSON(w, http.StatusOK, map[string]any{
				"submission":       subView,
				"catalog_item":     catView,
				"client_equipment": eqCopy,
			})
			return

		case "merge":
			s.mu.Lock()
			sub = s.equipmentIntake[subID]
			if sub == nil {
				s.mu.Unlock()
				http.Error(w, "submission not found", http.StatusNotFound)
				return
			}
			targetID := strings.TrimSpace(req.TargetEquipmentID)
			if targetID == "" {
				targetID = sub.MatchedEquipmentID
			}
			if targetID == "" {
				s.mu.Unlock()
				http.Error(w, "target_equipment_id is required to merge", http.StatusBadRequest)
				return
			}
			target, exists := s.equipmentCatalog[targetID]
			if !exists {
				s.mu.Unlock()
				http.Error(w, "target equipment not found", http.StatusNotFound)
				return
			}
			if target.Scope != "global" && target.TrainerID != me.UserID {
				s.mu.Unlock()
				http.Error(w, "forbidden: cannot merge into another trainer's private equipment", http.StatusForbidden)
				return
			}

			details := strings.TrimSpace(req.Details)
			if details == "" {
				details = sub.AISuggestedDetails
			}
			brand := strings.TrimSpace(req.Brand)
			if brand == "" {
				brand = "Client Gym Photo"
			}
			caption := strings.TrimSpace(req.Caption)
			if caption == "" {
				caption = details
			}
			if len(sub.MediaAssetIDs) > 0 {
				for _, assetID := range sub.MediaAssetIDs {
					target.BrandVariations = append(target.BrandVariations, EquipmentBrandVariation{
						Brand:        brand,
						Model:        caption,
						PhotoAssetID: assetID,
						AddedBy:      me.DisplayName,
					})
				}
				target.PhotoAssetIDs = collectPhotoIDs("", append(target.PhotoAssetIDs, sub.MediaAssetIDs...), target.BrandVariations)
				target.UpdatedAt = now
			} else if strings.TrimSpace(req.Brand) != "" {
				target.BrandVariations = append(target.BrandVariations, EquipmentBrandVariation{
					Brand:   brand,
					Model:   caption,
					AddedBy: me.DisplayName,
				})
				target.UpdatedAt = now
			}

			clientEq := s.ensureClientEquipmentLocked(sub.ClientID, target, details, firstNonEmptyEquipAsset(sub.MediaAssetIDs), true, now)

			sub.MatchedEquipmentID = target.ID
			sub.Status = "merged"
			sub.ReviewerNotes = strings.TrimSpace(req.ReviewerNotes)
			sub.ReviewedAt = &now

			subView := s.toSubmissionViewLocked(sub)
			catView := toCatalogView(target)
			eqCopy := *clientEq
			s.mu.Unlock()

			writeJSON(w, http.StatusOK, map[string]any{
				"submission":       subView,
				"catalog_item":     catView,
				"client_equipment": eqCopy,
			})
			return

		default:
			http.Error(w, "unsupported action; expected approve_new, merge, reject, or delete", http.StatusBadRequest)
		}
	})))
}

// resolveCatalogForTrainerLocked returns the resolved catalog for a trainer:
// every Global item is replaced by the trainer's private Override if one exists,
// plus all Private items belonging to that trainer.
func (s *Service) resolveCatalogForTrainerLocked(trainerID string) []EquipmentCatalogView {
	overridesByGlobal := make(map[string]*EquipmentCatalogItem)
	if trainerID != "" {
		for _, item := range s.equipmentCatalog {
			if item.Scope == "override" && item.TrainerID == trainerID && item.ParentGlobalID != "" {
				overridesByGlobal[item.ParentGlobalID] = item
			}
		}
	}

	out := make([]EquipmentCatalogView, 0, len(s.equipmentCatalog))
	for _, item := range s.equipmentCatalog {
		switch item.Scope {
		case "global":
			if ovr, replaced := overridesByGlobal[item.ID]; replaced {
				out = append(out, toCatalogView(ovr))
			} else {
				out = append(out, toCatalogView(item))
			}
		case "private":
			if trainerID != "" && item.TrainerID == trainerID {
				out = append(out, toCatalogView(item))
			}
		}
	}

	slices.SortFunc(out, func(a, b EquipmentCatalogView) int {
		if c := strings.Compare(strings.ToLower(a.Category), strings.ToLower(b.Category)); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

func (s *Service) listSubmissionsLocked(actor *Profile, allowed map[string]bool, includeAll bool, statusFilter string) ([]EquipmentSubmissionView, int) {
	filter := strings.ToLower(strings.TrimSpace(statusFilter))
	out := make([]EquipmentSubmissionView, 0)
	pendingCount := 0
	for _, sub := range s.equipmentIntake {
		visible := allowed[sub.ClientID] || (isCoachProfile(actor) && sub.TrainerID == actor.UserID && len(allowed) == 0)
		if !visible {
			continue
		}
		if sub.Status == "pending" {
			pendingCount++
		}
		if filter != "" && filter != "all" {
			if sub.Status != filter {
				continue
			}
		} else if !includeAll && sub.Status != "pending" {
			continue
		}
		out = append(out, s.toSubmissionViewLocked(sub))
	}
	slices.SortFunc(out, func(a, b EquipmentSubmissionView) int {
		return b.CreatedAt.Compare(a.CreatedAt)
	})
	return out, pendingCount
}

func (s *Service) toSubmissionViewLocked(sub *EquipmentIntakeItem) EquipmentSubmissionView {
	cp := *sub
	cp.MediaAssetIDs = append([]string(nil), sub.MediaAssetIDs...)
	v := EquipmentSubmissionView{EquipmentIntakeItem: cp}
	if p, ok := s.profiles[sub.ClientID]; ok && p.DisplayName != "" {
		v.ClientName = p.DisplayName
	} else {
		v.ClientName = sub.ClientID
	}
	if sub.MatchedEquipmentID != "" {
		if cat, ok := s.equipmentCatalog[sub.MatchedEquipmentID]; ok {
			v.MatchedEquipmentName = cat.Name
			v.MatchedScope = cat.Scope
		}
	}
	return v
}

func (s *Service) ensureClientEquipmentLocked(clientID string, cat *EquipmentCatalogItem, details, photoID string, detectedByAI bool, now time.Time) *EquipmentItem {
	for _, existing := range s.equipment {
		if existing.ClientID == clientID && existing.CatalogID == cat.ID {
			if details != "" {
				existing.Details = details
			}
			if photoID != "" && existing.PhotoAssetID == "" {
				existing.PhotoAssetID = photoID
			}
			existing.Confirmed = true
			return existing
		}
	}
	if details == "" {
		details = cat.Description
	}
	if photoID == "" && len(cat.PhotoAssetIDs) > 0 {
		photoID = cat.PhotoAssetIDs[0]
	}
	eq := &EquipmentItem{
		ID:           s.newEntityUUID("eq-"),
		ClientID:     clientID,
		CatalogID:    cat.ID,
		Name:         cat.Name,
		Category:     cat.Category,
		Details:      details,
		PhotoAssetID: photoID,
		DetectedByAI: detectedByAI,
		Confirmed:    true,
		CreatedAt:    now,
	}
	s.equipment[eq.ID] = eq
	return eq
}

func (s *Service) matchCatalogEquipmentLocked(name, category, trainerID string) (string, float64) {
	detectedNorm := normalizeCatalogName(name)
	if detectedNorm == "" {
		return "", 0.5
	}
	detectedTokens := meaningfulTokens(detectedNorm)

	catalog := s.resolveCatalogForTrainerLocked(trainerID)
	bestID := ""
	bestScore := 0.0

	for _, item := range catalog {
		catNorm := normalizeCatalogName(item.Name)
		if catNorm == "" {
			continue
		}
		score := 0.0
		switch {
		case detectedNorm == catNorm:
			score = 0.96
		case strings.Contains(detectedNorm, catNorm) || strings.Contains(catNorm, detectedNorm):
			score = 0.88
		default:
			catTokens := meaningfulTokens(catNorm)
			overlap := 0
			for tok := range detectedTokens {
				if catTokens[tok] {
					overlap++
				}
			}
			if overlap > 0 {
				score = 0.78 + 0.04*float64(overlap)
				if score > 0.90 {
					score = 0.90
				}
			}
		}
		if score > 0 && strings.EqualFold(strings.TrimSpace(category), strings.TrimSpace(item.Category)) {
			score += 0.02
		}
		if score > bestScore {
			bestScore = score
			bestID = item.ID
		}
	}
	if bestScore >= 0.75 {
		if bestScore > 0.99 {
			bestScore = 0.99
		}
		return bestID, bestScore
	}
	return "", 0.62
}

func toCatalogView(item *EquipmentCatalogItem) EquipmentCatalogView {
	cp := *item
	cp.BrandVariations = append([]EquipmentBrandVariation(nil), item.BrandVariations...)
	cp.PhotoAssetIDs = append([]string(nil), item.PhotoAssetIDs...)
	cp.TrainerComments = append([]EquipmentComment(nil), item.TrainerComments...)

	photos := make([]EquipmentBrandPhoto, 0, len(cp.BrandVariations))
	for _, bv := range cp.BrandVariations {
		photos = append(photos, EquipmentBrandPhoto{
			AssetID: bv.PhotoAssetID,
			Brand:   bv.Brand,
			Caption: bv.Model,
			AddedBy: bv.AddedBy,
		})
	}
	comments := make([]EquipmentCommentView, 0, len(cp.TrainerComments))
	for _, c := range cp.TrainerComments {
		comments = append(comments, EquipmentCommentView{
			ID:          c.ID,
			TrainerID:   c.TrainerID,
			TrainerName: c.AuthorName,
			Text:        c.Body,
			CreatedAt:   c.CreatedAt,
		})
	}

	return EquipmentCatalogView{
		EquipmentCatalogItem: cp,
		OverridesGlobalID:    cp.ParentGlobalID,
		BrandPhotos:          photos,
		Comments:             comments,
	}
}

func mergeBrandInputs(vars []EquipmentBrandVariation, photos []EquipmentBrandPhoto, addedBy string) []EquipmentBrandVariation {
	out := make([]EquipmentBrandVariation, 0, len(vars)+len(photos))
	for _, v := range vars {
		if strings.TrimSpace(v.Brand) == "" && strings.TrimSpace(v.PhotoAssetID) == "" && strings.TrimSpace(v.Model) == "" {
			continue
		}
		if v.Brand == "" {
			v.Brand = "Variation"
		}
		if v.AddedBy == "" {
			v.AddedBy = addedBy
		}
		out = append(out, v)
	}
	for _, p := range photos {
		if strings.TrimSpace(p.Brand) == "" && strings.TrimSpace(p.AssetID) == "" && strings.TrimSpace(p.Caption) == "" {
			continue
		}
		brand := strings.TrimSpace(p.Brand)
		if brand == "" {
			brand = "Variation"
		}
		by := strings.TrimSpace(p.AddedBy)
		if by == "" {
			by = addedBy
		}
		out = append(out, EquipmentBrandVariation{
			Brand:        brand,
			Model:        strings.TrimSpace(p.Caption),
			PhotoAssetID: strings.TrimSpace(p.AssetID),
			AddedBy:      by,
		})
	}
	return out
}

func collectPhotoIDs(single string, existing []string, vars []EquipmentBrandVariation) []string {
	seen := make(map[string]bool)
	out := make([]string, 0)
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	add(single)
	for _, id := range existing {
		add(id)
	}
	for _, v := range vars {
		add(v.PhotoAssetID)
	}
	return out
}

func normalizeCatalogName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	replacer := strings.NewReplacer("/", " ", "&", " ", "-", " ", ",", " ", "(", " ", ")", " ")
	s = replacer.Replace(s)
	fields := strings.Fields(s)
	for i, f := range fields {
		if len(f) > 3 && strings.HasSuffix(f, "s") && !strings.HasSuffix(f, "ss") {
			fields[i] = strings.TrimSuffix(f, "s")
		}
	}
	return strings.Join(fields, " ")
}

func meaningfulTokens(norm string) map[string]bool {
	stop := map[string]bool{
		"and": true, "the": true, "with": true, "for": true,
		"adjustable": true, "flat": true, "incline": true, "decline": true,
		"standard": true, "home": true, "gym": true, "set": true, "pair": true,
		"plate": true, "weight": true,
	}
	out := make(map[string]bool)
	for _, tok := range strings.Fields(norm) {
		if len(tok) >= 3 && !stop[tok] {
			out[tok] = true
		}
	}
	return out
}

func firstNonEmptyEquipAsset(xs []string) string {
	for _, x := range xs {
		if trimmed := strings.TrimSpace(x); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
