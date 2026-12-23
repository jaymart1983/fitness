package domain

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
)

// WorkoutView enriches a stored Workout with global catalog metadata, author status,
// permissions, resolved equipment catalog IDs, and client-specific prior session logs.
type WorkoutView struct {
	Workout
	IsGlobal            bool                `json:"is_global"`
	AuthorName          string              `json:"author_name"`
	AuthorActive        bool                `json:"author_active"`
	EquipmentCatalogIDs []string            `json:"equipment_catalog_ids,omitempty"`
	CanEdit             bool                `json:"can_edit"`
	CanDelete           bool                `json:"can_delete"`
	PriorLogs           []SessionWorkoutLog `json:"prior_logs,omitempty"`
	LatestLog           *SessionWorkoutLog  `json:"latest_log,omitempty"`
}

// workoutEquipmentOption is a lightweight summary of an equipment catalog item
// for the n+1 equipment multi-select picker on the Workouts page.
type workoutEquipmentOption struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Scope    string `json:"scope"`
}

type workoutUpsertRequest struct {
	Title             string         `json:"title"`
	Description       string         `json:"description"`
	Category          string         `json:"category"`
	Difficulty        string         `json:"difficulty"`
	Visibility        string         `json:"visibility"`
	IsGlobal          *bool          `json:"is_global"`
	DefaultSets       int            `json:"default_sets"`
	DefaultReps       int            `json:"default_reps"`
	DefaultWeight     float64        `json:"default_weight"`
	WeightUnit        string         `json:"weight_unit"`
	CoachingCues      []string       `json:"coaching_cues"`
	RequiredEquipment []string       `json:"required_equipment"`
	EquipmentIDs      []string       `json:"equipment_ids"`
	VideoAssetID      string         `json:"video_asset_id"`
	ThumbnailAssetID  string         `json:"thumbnail_asset_id"`
	PhotoAssetIDs     []string       `json:"photo_asset_ids"`
	AudioAssetID      string         `json:"audio_asset_id"`
	AssignAllClients  bool           `json:"assign_all_clients"`
	AssignedClientIDs []string       `json:"assigned_client_ids"`
	AssignedGroupIDs  []string       `json:"assigned_group_ids"`
	EditProjectJSON   map[string]any `json:"edit_project_json"`
}

func (s *Service) registerWorkoutRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	// Workout Library:
	// - Trainer: sees Global Catalog + own Private workouts. Supports ?scope=all|global|private,
	//   ?client_id=...&match_equipment=1, ?assigned_only=1, and ?q=...
	// - Client: read-only view of ONLY workouts assigned to them (via assign_all_clients,
	//   assigned_client_ids, or assigned_group_ids), enriched with their own prior session logs.
	mux.Handle("GET /api/fitness/workouts", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)

		clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
		groupID := strings.TrimSpace(r.URL.Query().Get("group_id"))
		matchEquip := r.URL.Query().Get("match_equipment") == "1"
		assignedOnly := r.URL.Query().Get("assigned_only") == "1"
		scopeFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
		if scopeFilter == "" {
			scopeFilter = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("visibility")))
		}
		if scopeFilter == "" {
			scopeFilter = "all"
		}
		query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

		if clientID != "" && !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		// For clients, always scope to themselves; support sees global workout library with zero client scope.
		targetClientID := clientID
		if !canManageWorkoutLibrary(me) {
			targetClientID = me.UserID
		}

		var groupClientIDs map[string]bool
		if isCoachProfile(me) && groupID != "" && clientID == "" {
			allowed, code, msg := s.resolveScopeClientIDs(me, "", groupID)
			if code != http.StatusOK {
				http.Error(w, msg, code)
				return
			}
			groupClientIDs = allowed
		}

		s.mu.RLock()
		var clientEquip []*EquipmentItem
		if targetClientID != "" && matchEquip && hasCapability(me, CapClientData) {
			for _, eq := range s.equipment {
				if eq.ClientID == targetClientID {
					clientEquip = append(clientEquip, eq)
				}
			}
		}

		var targetClientProfile *Profile
		if targetClientID != "" && hasCapability(me, CapClientData) {
			targetClientProfile = s.profiles[targetClientID]
		}

		out := make([]WorkoutView, 0, len(s.workouts))
		for _, wkt := range s.workouts {
			if wkt.Archived {
				continue
			}

			isGlobal := strings.EqualFold(wkt.Visibility, "global")

			if !canManageWorkoutLibrary(me) {
				// Client read-only view: ONLY workouts assigned to this client.
				if !s.isWorkoutAssignedToClientLocked(wkt, targetClientProfile, me.UserID) {
					continue
				}
			} else if isSupportProfile(me) {
				// Support role: full access to built workouts in the library, zero client-specific scoping.
				if scopeFilter == "global" && !isGlobal {
					continue
				}
				if scopeFilter == "private" && isGlobal {
					continue
				}
			} else {
				// Trainer / Admin view: Global Catalog + own Private workouts only.
				if !isGlobal && wkt.TrainerID != me.UserID {
					continue
				}
				switch scopeFilter {
				case "global":
					if !isGlobal {
						continue
					}
				case "private":
					if isGlobal || wkt.TrainerID != me.UserID {
						continue
					}
				}
				if assignedOnly {
					if targetClientID != "" && !s.isWorkoutAssignedToClientLocked(wkt, targetClientProfile, targetClientID) {
						continue
					}
					if groupID != "" && !s.isWorkoutAssignedToGroupLocked(wkt, groupID, groupClientIDs) {
						continue
					}
				}
			}

			if targetClientID != "" && matchEquip && !workoutMatchesClientEquipment(wkt, clientEquip) {
				continue
			}
			if query != "" && !workoutMatchesQuery(wkt, query) {
				continue
			}

			out = append(out, s.buildWorkoutViewLocked(wkt, me, targetClientID))
		}

		equipCatalog := s.listWorkoutEquipmentOptionsLocked(me)
		s.mu.RUnlock()

		slices.SortFunc(out, func(a, b WorkoutView) int {
			return b.CreatedAt.Compare(a.CreatedAt)
		})

		writeJSON(w, http.StatusOK, map[string]any{
			"workouts":           out,
			"filtered_by_client": targetClientID != "" && matchEquip,
			"equipment_count":    len(clientEquip),
			"equipment_catalog":  equipCatalog,
		})
	})))

	mux.Handle("GET /api/fitness/workouts/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		id := strings.TrimSpace(r.PathValue("id"))

		s.mu.RLock()
		wkt, ok := s.workouts[id]
		if !ok || wkt.Archived {
			s.mu.RUnlock()
			http.Error(w, "workout not found", http.StatusNotFound)
			return
		}
		isGlobal := strings.EqualFold(wkt.Visibility, "global")
		targetClientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
		if !canManageWorkoutLibrary(me) {
			targetClientID = me.UserID
			if !s.isWorkoutAssignedToClientLocked(wkt, s.profiles[me.UserID], me.UserID) {
				s.mu.RUnlock()
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		} else if isSupportProfile(me) {
			targetClientID = ""
		} else {
			if !isGlobal && wkt.TrainerID != me.UserID {
				s.mu.RUnlock()
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if targetClientID != "" && !s.canAccessClientLocked(me, targetClientID) {
				s.mu.RUnlock()
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		view := s.buildWorkoutViewLocked(wkt, me, targetClientID)
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, view)
	})))

	mux.Handle("POST /api/fitness/workouts", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !canManageWorkoutLibrary(me) {
			http.Error(w, "forbidden: workout library write access required", http.StatusForbidden)
			return
		}

		var req workoutUpsertRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			http.Error(w, "title is required", http.StatusBadRequest)
			return
		}

		visibility := normalizeWorkoutVisibility(req.Visibility, req.IsGlobal, "private")
		category := strings.TrimSpace(req.Category)
		if category == "" {
			category = "Strength"
		}
		difficulty := strings.TrimSpace(req.Difficulty)
		if difficulty == "" {
			difficulty = "intermediate"
		}
		weightUnit := strings.ToLower(strings.TrimSpace(req.WeightUnit))
		if weightUnit != "kg" {
			weightUnit = "lb"
		}

		s.mu.Lock()
		resolvedEquip := s.resolveEquipmentNamesLocked(req.RequiredEquipment, req.EquipmentIDs)
		assignedClients := workoutDedupeStrings(req.AssignedClientIDs)
		assignedGroups := workoutDedupeStrings(req.AssignedGroupIDs)
		if req.AssignAllClients {
			assignedClients = nil
			assignedGroups = nil
		}

		wkt := &Workout{
			ID:                "wkt-" + newID()[:12],
			TrainerID:         me.UserID,
			Title:             title,
			Description:       strings.TrimSpace(req.Description),
			Category:          category,
			Difficulty:        difficulty,
			Visibility:        visibility,
			DefaultSets:       max(0, req.DefaultSets),
			DefaultReps:       max(0, req.DefaultReps),
			DefaultWeight:     workoutMaxFloat(0, req.DefaultWeight),
			WeightUnit:        weightUnit,
			CoachingCues:      workoutDedupeStrings(req.CoachingCues),
			RequiredEquipment: resolvedEquip,
			VideoAssetID:      strings.TrimSpace(req.VideoAssetID),
			ThumbnailAssetID:  strings.TrimSpace(req.ThumbnailAssetID),
			PhotoAssetIDs:     workoutDedupeStrings(req.PhotoAssetIDs),
			AudioAssetID:      strings.TrimSpace(req.AudioAssetID),
			AssignAllClients:  req.AssignAllClients,
			AssignedClientIDs: assignedClients,
			AssignedGroupIDs:  assignedGroups,
			EditProjectJSON:   workoutCloneAnyMap(req.EditProjectJSON),
			CreatedAt:         time.Now().UTC(),
		}
		s.workouts[wkt.ID] = wkt
		view := s.buildWorkoutViewLocked(wkt, me, "")
		s.mu.Unlock()

		writeJSON(w, http.StatusCreated, view)
	})))

	updateHandler := reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !canManageWorkoutLibrary(me) {
			http.Error(w, "forbidden: workout library write access required", http.StatusForbidden)
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))

		var req workoutUpsertRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		s.mu.Lock()
		existing, ok := s.workouts[id]
		if !ok || existing.Archived {
			s.mu.Unlock()
			http.Error(w, "workout not found", http.StatusNotFound)
			return
		}
		if existing.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "forbidden: only the authoring trainer can edit this workout", http.StatusForbidden)
			return
		}

		nextVis := normalizeWorkoutVisibility(req.Visibility, req.IsGlobal, existing.Visibility)
		if strings.EqualFold(existing.Visibility, "global") && nextVis != "global" {
			s.mu.Unlock()
			http.Error(w, "forbidden: global catalog workouts are permanent and cannot be unpublished", http.StatusForbidden)
			return
		}

		if title := strings.TrimSpace(req.Title); title != "" {
			existing.Title = title
		}
		existing.Description = strings.TrimSpace(req.Description)
		if cat := strings.TrimSpace(req.Category); cat != "" {
			existing.Category = cat
		}
		if diff := strings.TrimSpace(req.Difficulty); diff != "" {
			existing.Difficulty = diff
		}
		existing.Visibility = nextVis
		existing.DefaultSets = max(0, req.DefaultSets)
		existing.DefaultReps = max(0, req.DefaultReps)
		existing.DefaultWeight = workoutMaxFloat(0, req.DefaultWeight)
		if unit := strings.ToLower(strings.TrimSpace(req.WeightUnit)); unit == "kg" || unit == "lb" {
			existing.WeightUnit = unit
		}
		existing.CoachingCues = workoutDedupeStrings(req.CoachingCues)
		existing.RequiredEquipment = s.resolveEquipmentNamesLocked(req.RequiredEquipment, req.EquipmentIDs)
		existing.VideoAssetID = strings.TrimSpace(req.VideoAssetID)
		existing.ThumbnailAssetID = strings.TrimSpace(req.ThumbnailAssetID)
		existing.PhotoAssetIDs = workoutDedupeStrings(req.PhotoAssetIDs)
		existing.AudioAssetID = strings.TrimSpace(req.AudioAssetID)
		existing.AssignAllClients = req.AssignAllClients
		if req.AssignAllClients {
			existing.AssignedClientIDs = nil
			existing.AssignedGroupIDs = nil
		} else {
			existing.AssignedClientIDs = workoutDedupeStrings(req.AssignedClientIDs)
			existing.AssignedGroupIDs = workoutDedupeStrings(req.AssignedGroupIDs)
		}
		if req.EditProjectJSON != nil {
			existing.EditProjectJSON = workoutCloneAnyMap(req.EditProjectJSON)
		}

		view := s.buildWorkoutViewLocked(existing, me, "")
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, view)
	}))
	mux.Handle("PUT /api/fitness/workouts/{id}", updateHandler)
	mux.Handle("PATCH /api/fitness/workouts/{id}", updateHandler)

	mux.Handle("DELETE /api/fitness/workouts/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !canManageWorkoutLibrary(me) {
			http.Error(w, "forbidden: workout library write access required", http.StatusForbidden)
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))

		s.mu.Lock()
		existing, ok := s.workouts[id]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "workout not found", http.StatusNotFound)
			return
		}
		if strings.EqualFold(existing.Visibility, "global") {
			s.mu.Unlock()
			http.Error(w, "forbidden: global catalog workouts are permanent and cannot be deleted", http.StatusForbidden)
			return
		}
		if existing.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "forbidden: cannot delete another trainer's private workout", http.StatusForbidden)
			return
		}
		delete(s.workouts, id)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))
}

// DeactivateTrainer marks a trainer profile as deactivated and archives their private
// workouts while strictly preserving all Global Catalog workouts they authored.
func (s *Service) DeactivateTrainer(trainerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.profiles[trainerID]; ok {
		p.StatusBadge = "Deactivated"
		p.UpdatedAt = time.Now().UTC()
	}
	for _, wkt := range s.workouts {
		if wkt.TrainerID != trainerID {
			continue
		}
		if strings.EqualFold(wkt.Visibility, "global") {
			// Permanent Global Catalog protection: never delete or archive global workouts.
			continue
		}
		wkt.Archived = true
	}
}

func (s *Service) buildWorkoutViewLocked(wkt *Workout, viewer *Profile, clientIDForLogs string) WorkoutView {
	cp := cloneWorkout(wkt)
	isGlobal := strings.EqualFold(cp.Visibility, "global")
	authorName, authorActive := s.resolveWorkoutAuthorLocked(cp.TrainerID)

	canEdit := canManageWorkoutLibrary(viewer) && (cp.TrainerID == viewer.UserID || isSupportProfile(viewer) || isAdminProfile(viewer))
	canDelete := canEdit && !isGlobal

	view := WorkoutView{
		Workout:             cp,
		IsGlobal:            isGlobal,
		AuthorName:          authorName,
		AuthorActive:        authorActive,
		EquipmentCatalogIDs: s.resolveEquipmentCatalogIDsLocked(cp.RequiredEquipment),
		CanEdit:             canEdit,
		CanDelete:           canDelete,
	}

	if clientIDForLogs != "" {
		logs := s.clientWorkoutLogsLocked(clientIDForLogs, cp.ID)
		if len(logs) > 0 {
			view.PriorLogs = logs
			latest := logs[0]
			view.LatestLog = &latest
		}
	}
	return view
}

func (s *Service) resolveWorkoutAuthorLocked(trainerID string) (string, bool) {
	if trainerID == "" {
		return "Former Trainer", false
	}
	p, ok := s.profiles[trainerID]
	if !ok {
		return "Former Trainer", false
	}
	statusLower := strings.ToLower(strings.TrimSpace(p.StatusBadge))
	inactive := !isCoachProfile(p) || statusLower == "deactivated" || statusLower == "inactive"
	name := strings.TrimSpace(p.DisplayName)
	if name == "" {
		name = "Trainer"
	}
	if inactive {
		return name + " (Inactive)", false
	}
	return name, true
}

func (s *Service) isWorkoutAssignedToClientLocked(wkt *Workout, client *Profile, clientID string) bool {
	if wkt == nil || clientID == "" {
		return false
	}
	// 1. Explicit client assignment always grants access.
	if slices.Contains(wkt.AssignedClientIDs, clientID) {
		return true
	}
	// 2. ALL Clients assignment automatically grants access to all current & future clients.
	if wkt.AssignAllClients {
		if strings.EqualFold(wkt.Visibility, "global") {
			return true
		}
		// Private workout assigned to ALL applies to all clients of the authoring trainer.
		if client != nil && (client.TrainerID == wkt.TrainerID || slices.Contains(client.SharedWithTrainerIDs, wkt.TrainerID)) {
			return true
		}
	}
	// 3. Group assignment (manual groups or automatic gym groups).
	if len(wkt.AssignedGroupIDs) > 0 {
		gymKey := ""
		if client != nil && strings.TrimSpace(client.PreferredGymName) != "" {
			gymKey = "gym:" + strings.ToLower(strings.TrimSpace(client.PreferredGymName))
		}
		for _, gid := range wkt.AssignedGroupIDs {
			if gymKey != "" && gid == gymKey {
				return true
			}
			if g, ok := s.groups[gid]; ok && slices.Contains(g.ClientIDs, clientID) {
				return true
			}
		}
	}
	return false
}

func (s *Service) isWorkoutAssignedToGroupLocked(wkt *Workout, groupID string, groupClientIDs map[string]bool) bool {
	if wkt == nil {
		return false
	}
	if wkt.AssignAllClients || slices.Contains(wkt.AssignedGroupIDs, groupID) {
		return true
	}
	for cid := range groupClientIDs {
		if slices.Contains(wkt.AssignedClientIDs, cid) {
			return true
		}
	}
	return false
}

func (s *Service) clientWorkoutLogsLocked(clientID, workoutID string) []SessionWorkoutLog {
	if clientID == "" || workoutID == "" {
		return nil
	}
	seen := make(map[string]bool)
	var out []SessionWorkoutLog
	for _, entries := range s.sessionLogs {
		for _, entry := range entries {
			if entry == nil || entry.ClientID != clientID || entry.WorkoutID != workoutID {
				continue
			}
			if entry.ID != "" {
				if seen[entry.ID] {
					continue
				}
				seen[entry.ID] = true
			}
			out = append(out, *entry)
		}
	}
	slices.SortFunc(out, func(a, b SessionWorkoutLog) int {
		return b.RecordedAt.Compare(a.RecordedAt)
	})
	return out
}

func (s *Service) resolveEquipmentNamesLocked(names, ids []string) []string {
	var merged []string
	seen := make(map[string]bool)
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		key := strings.ToLower(v)
		if seen[key] {
			return
		}
		seen[key] = true
		merged = append(merged, v)
	}
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if item, ok := s.equipmentCatalog[id]; ok && strings.TrimSpace(item.Name) != "" {
			add(item.Name)
		} else {
			add(id)
		}
	}
	for _, raw := range names {
		val := strings.TrimSpace(raw)
		if val == "" {
			continue
		}
		if item, ok := s.equipmentCatalog[val]; ok && strings.TrimSpace(item.Name) != "" {
			add(item.Name)
		} else {
			add(val)
		}
	}
	if merged == nil {
		return []string{}
	}
	return merged
}

func (s *Service) resolveEquipmentCatalogIDsLocked(required []string) []string {
	if len(required) == 0 {
		return nil
	}
	var ids []string
	seen := make(map[string]bool)
	for _, req := range required {
		reqNorm := normalizeEquipToken(req)
		if reqNorm == "" {
			continue
		}
		for _, item := range s.equipmentCatalog {
			if seen[item.ID] {
				continue
			}
			if strings.EqualFold(item.ID, req) || normalizeEquipToken(item.Name) == reqNorm {
				seen[item.ID] = true
				ids = append(ids, item.ID)
			}
		}
	}
	slices.Sort(ids)
	return ids
}

func (s *Service) listWorkoutEquipmentOptionsLocked(viewer *Profile) []workoutEquipmentOption {
	out := make([]workoutEquipmentOption, 0, len(s.equipmentCatalog))
	for _, item := range s.equipmentCatalog {
		if item.Scope == "global" || (viewer != nil && item.TrainerID == viewer.UserID) {
			out = append(out, workoutEquipmentOption{
				ID:       item.ID,
				Name:     item.Name,
				Category: item.Category,
				Scope:    item.Scope,
			})
		}
	}
	slices.SortFunc(out, func(a, b workoutEquipmentOption) int {
		if c := strings.Compare(a.Category, b.Category); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

func (s *Service) canAccessClientLocked(actor *Profile, clientID string) bool {
	if actor == nil || clientID == "" || !hasCapability(actor, CapClientData) {
		return false
	}
	if actor.UserID == clientID {
		return true
	}
	if !isCoachProfile(actor) {
		return false
	}
	client, ok := s.profiles[clientID]
	if !ok {
		return false
	}
	return client.TrainerID == actor.UserID || slices.Contains(client.SharedWithTrainerIDs, actor.UserID)
}

func normalizeWorkoutVisibility(vis string, isGlobal *bool, fallback string) string {
	if isGlobal != nil {
		if *isGlobal {
			return "global"
		}
		return "private"
	}
	switch strings.ToLower(strings.TrimSpace(vis)) {
	case "global":
		return "global"
	case "private":
		return "private"
	default:
		if strings.EqualFold(fallback, "global") {
			return "global"
		}
		return "private"
	}
}

func workoutMatchesQuery(wkt *Workout, q string) bool {
	if strings.Contains(strings.ToLower(wkt.Title), q) ||
		strings.Contains(strings.ToLower(wkt.Description), q) ||
		strings.Contains(strings.ToLower(wkt.Category), q) {
		return true
	}
	for _, eq := range wkt.RequiredEquipment {
		if strings.Contains(strings.ToLower(eq), q) {
			return true
		}
	}
	for _, cue := range wkt.CoachingCues {
		if strings.Contains(strings.ToLower(cue), q) {
			return true
		}
	}
	return false
}

func cloneWorkout(w *Workout) Workout {
	cp := *w
	cp.CoachingCues = append([]string(nil), w.CoachingCues...)
	if cp.CoachingCues == nil {
		cp.CoachingCues = []string{}
	}
	cp.RequiredEquipment = append([]string(nil), w.RequiredEquipment...)
	if cp.RequiredEquipment == nil {
		cp.RequiredEquipment = []string{}
	}
	cp.PhotoAssetIDs = append([]string(nil), w.PhotoAssetIDs...)
	cp.AssignedClientIDs = append([]string(nil), w.AssignedClientIDs...)
	cp.AssignedGroupIDs = append([]string(nil), w.AssignedGroupIDs...)
	cp.EditProjectJSON = workoutCloneAnyMap(w.EditProjectJSON)
	return cp
}

func workoutCloneAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	maps.Copy(dst, src)
	return dst
}

func workoutDedupeStrings(items []string) []string {
	if len(items) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func workoutMaxFloat(a, b float64) float64 {
	if b > a {
		return b
	}
	return a
}
