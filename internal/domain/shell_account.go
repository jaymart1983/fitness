package domain

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/comms"
)

func (s *Service) registerShellRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	// Summary (optionally scoped to ?client_id=... or ?group_id=...)
	mux.Handle("GET /api/fitness/summary", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		prof := s.ensureProfileWithRequest(u, r)
		allowed, code, msg := s.resolveScopeClientIDs(prof, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}

		s.mu.RLock()
		workoutCount := len(s.workouts)
		programCount := 0
		for _, p := range s.programs {
			if allowed[p.ClientID] {
				programCount++
			}
		}
		sessionCount := 0
		for _, ses := range s.sessions {
			if allowed[ses.ClientID] {
				sessionCount++
			}
		}
		equipCount := 0
		for _, eq := range s.equipment {
			if allowed[eq.ClientID] {
				equipCount++
			}
		}
		pendingChecks := 0
		for _, fc := range s.formCheck {
			if fc.Status == "pending" && allowed[fc.ClientID] {
				pendingChecks++
			}
		}
		unlinkedCount := 0
		if isCoachProfile(prof) {
			for _, p := range s.profiles {
				if p.Role == RoleClient && p.Unlinked {
					unlinkedCount++
				}
			}
		}
		var assignedTrainer *AssignedTrainerSummary
		var onboarding *OnboardingStatus
		if liveProf, ok := s.profiles[prof.UserID]; ok {
			assignedTrainer = s.assignedTrainerSummaryLocked(liveProf)
			if liveProf.Role == RoleClient {
				st := s.computeOnboardingStatusLocked(liveProf)
				onboarding = &st
			}
		}
		s.mu.RUnlock()

		var commsProviders map[comms.Channel]string
		if s.deps.Comms != nil {
			commsProviders = s.deps.Comms.ProviderStatus()
		}

		ssoEnabled, ssoApps := s.householdSSOAppsFor(u, prof)

		writeJSON(w, http.StatusOK, map[string]any{
			"app":               "Fitness",
			"slug":              "fitness",
			"profile":           prof,
			"assigned_trainer":  assignedTrainer,
			"onboarding":        onboarding,
			"capabilities":      capabilitiesForRole(prof.Role),
			"can_preview_roles": isAdminProfile(prof) || isBootstrapAdminUser(u),
			"sso_enabled":       ssoEnabled,
			"sso_apps":          ssoApps,
			"workout_count":     workoutCount,
			"program_count":     programCount,
			"session_count":     sessionCount,
			"equipment_count":   equipCount,
			"pending_checks":    pendingChecks,
			"unlinked_count":    unlinkedCount,
			"comms_providers":   commsProviders,
			"ai_enabled":        s.gemini.IsConfigured(),
		})
	})))

	// Trainer Profile Column Directory: my_clients, unlinked_clients, other_clients, trainers, manual_groups, auto_gym_groups
	mux.Handle("GET /api/fitness/clients", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		if !isCoachProfile(me) {
			writeJSON(w, http.StatusOK, map[string]any{
				"my_clients":       []ClientRosterEntry{},
				"unlinked_clients": []ClientRosterEntry{},
				"other_clients":    []ClientRosterEntry{},
				"trainers":         []*Profile{},
				"manual_groups":    []ClientGroup{},
				"auto_gym_groups":  []ClientGroup{},
			})
			return
		}

		s.mu.RLock()
		myClients := make([]ClientRosterEntry, 0)
		unlinkedClients := make([]ClientRosterEntry, 0)
		otherClients := make([]ClientRosterEntry, 0)
		trainers := make([]*Profile, 0)

		for _, p := range s.profiles {
			if isCoachProfile(p) {
				trainers = append(trainers, cloneProfile(p))
				continue
			}
			if p.Role != RoleClient {
				continue
			}
			if p.Unlinked {
				uEquipCount := 0
				for _, eq := range s.equipment {
					if eq.ClientID == p.UserID {
						uEquipCount++
					}
				}
				uEntry := ClientRosterEntry{
					UserID:                p.UserID,
					DisplayName:           p.DisplayName,
					Email:                 p.Email,
					PhoneNumber:           p.PhoneNumber,
					AvatarAssetID:         p.AvatarAssetID,
					PreferredGymName:      p.PreferredGymName,
					PreferredGymAddress:   p.PreferredGymAddress,
					GymType:               p.GymType,
					GymNotes:              p.GymNotes,
					GymMedia:              append([]GymMediaItem(nil), p.GymMedia...),
					Unlinked:              true,
					StatusBadge:           "Unlinked",
					Goals:                 p.Goals,
					OnboardingCompletedAt: p.OnboardingCompletedAt,
					EquipmentCount:        uEquipCount,
					CanAccess:             false,
					IsOwner:               false,
				}
				// Strict Health RBAC: only Admins (not unassigned trainers) see unlinked clients' health_concerns.
				if canViewHealthConcerns(me, p) {
					uEntry.HealthConcerns = p.HealthConcerns
					uEntry.HealthDisclaimerAcceptedAt = p.HealthDisclaimerAcceptedAt
				}
				unlinkedClients = append(unlinkedClients, uEntry)
				continue
			}

			trainerName := "Trainer"
			if tProf, ok := s.profiles[p.TrainerID]; ok {
				trainerName = tProf.DisplayName
			}
			isOwner := p.TrainerID == me.UserID
			canAccess := isOwner || slices.Contains(p.SharedWithTrainerIDs, me.UserID)

			entry := ClientRosterEntry{
				UserID:              p.UserID,
				DisplayName:         p.DisplayName,
				AvatarAssetID:       p.AvatarAssetID,
				PreferredGymName:    p.PreferredGymName,
				PreferredGymAddress: p.PreferredGymAddress,
				TrainerID:           p.TrainerID,
				TrainerName:         trainerName,
				StatusBadge:         p.StatusBadge,
				CanAccess:           canAccess,
				IsOwner:             isOwner,
			}
			if canAccess {
				entry.Email = p.Email
				entry.PhoneNumber = p.PhoneNumber
				entry.OptOutEmail = p.OptOutEmail
				entry.OptOutSMS = p.OptOutSMS
				entry.OptOutChat = p.OptOutChat
				entry.ChatMirrorEmail = p.ChatMirrorEmail
				entry.ChatMirrorSMS = p.ChatMirrorSMS
				entry.SharedWithTrainerIDs = append([]string(nil), p.SharedWithTrainerIDs...)
				entry.StatusNote = p.StatusNote
				entry.Goals = p.Goals
				entry.GymType = p.GymType
				entry.GymNotes = p.GymNotes
				entry.GymMedia = append([]GymMediaItem(nil), p.GymMedia...)
				entry.OnboardingCompletedAt = p.OnboardingCompletedAt
				if canViewHealthConcerns(me, p) {
					entry.HealthConcerns = p.HealthConcerns
					entry.HealthDisclaimerAcceptedAt = p.HealthDisclaimerAcceptedAt
				}
				entry.AIAutoReply = p.AIAutoReply
				for _, eq := range s.equipment {
					if eq.ClientID == p.UserID {
						entry.EquipmentCount++
					}
				}
				for _, fc := range s.formCheck {
					if fc.ClientID == p.UserID && fc.Status == "pending" {
						entry.PendingChecks++
					}
				}
				for _, ses := range s.sessions {
					if ses.ClientID == p.UserID && !ses.Completed && ses.Status != "canceled" {
						entry.UpcomingSessions++
					}
				}
				if s.deps.Chat != nil {
					pids := append([]string{p.TrainerID, p.UserID}, p.SharedWithTrainerIDs...)
					room := s.deps.Chat.EnsureRoom(fmt.Sprintf("Coaching: %s", p.DisplayName), "coaching", p.UserID, pids, map[string]any{"client_id": p.UserID})
					entry.RoomID = room.ID
				}
				myClients = append(myClients, entry)
			} else {
				otherClients = append(otherClients, entry)
			}
		}

		manualGroups := s.listManualGroupsLocked(me.UserID)
		autoGymGroups := s.deriveAutoGymGroupsLocked(me)
		s.mu.RUnlock()

		slices.SortFunc(myClients, func(a, b ClientRosterEntry) int { return strings.Compare(a.DisplayName, b.DisplayName) })
		slices.SortFunc(unlinkedClients, func(a, b ClientRosterEntry) int { return strings.Compare(a.DisplayName, b.DisplayName) })
		slices.SortFunc(otherClients, func(a, b ClientRosterEntry) int { return strings.Compare(a.DisplayName, b.DisplayName) })

		writeJSON(w, http.StatusOK, map[string]any{
			"my_clients":       myClients,
			"unlinked_clients": unlinkedClients,
			"other_clients":    otherClients,
			"trainers":         trainers,
			"manual_groups":    manualGroups,
			"auto_gym_groups":  autoGymGroups,
		})
	})))

	// Trainer adds a new client -> auto-assigned to that trainer.
	mux.Handle("POST /api/fitness/clients", reqAuth(http.HandlerFunc(s.handleCreateOrInviteClient)))

	// Trainer pre-adds / invites a client by email and/or phone number.
	// Auto-assigns immediately if a matching unlinked client already registered,
	// or creates a pre-assigned record that links automatically on first login.
	mux.Handle("POST /api/fitness/clients/invite", reqAuth(http.HandlerFunc(s.handleCreateOrInviteClient)))

	// Trainer claims an unlinked client from the top of the Profile Column.
	mux.Handle("POST /api/fitness/clients/{id}/claim", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		if !isCoachProfile(me) {
			http.Error(w, "only trainers can claim unlinked clients", http.StatusForbidden)
			return
		}
		clientID := r.PathValue("id")
		s.mu.Lock()
		client, ok := s.profiles[clientID]
		if !ok || client.Role != "client" {
			s.mu.Unlock()
			http.Error(w, "client not found", http.StatusNotFound)
			return
		}
		if !client.Unlinked && client.TrainerID != "" && client.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "client is already assigned to another trainer", http.StatusConflict)
			return
		}
		client.TrainerID = me.UserID
		client.Unlinked = false
		if client.StatusBadge == "" || client.StatusBadge == "Unlinked" {
			client.StatusBadge = "On Track"
		}
		client.UpdatedAt = time.Now().UTC()
		s.transferIntakeThreadsLocked(client.UserID, me.UserID)
		snap := cloneProfile(client)
		s.mu.Unlock()

		var roomID string
		if s.deps.Chat != nil {
			room := s.deps.Chat.EnsureRoom(
				fmt.Sprintf("Coaching: %s", snap.DisplayName),
				"coaching",
				snap.UserID,
				[]string{me.UserID, snap.UserID},
				map[string]any{"client_id": snap.UserID},
			)
			roomID = room.ID
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"client":  snap,
			"room_id": roomID,
		})
	})))

	// Managing trainer shares or unshares a client with another trainer.
	mux.Handle("POST /api/fitness/clients/{id}/share", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID := r.PathValue("id")
		var req struct {
			TrainerID string `json:"trainer_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.TrainerID) == "" {
			http.Error(w, "trainer_id is required", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		client, ok := s.profiles[clientID]
		if !ok || client.Role != "client" {
			s.mu.Unlock()
			http.Error(w, "client not found", http.StatusNotFound)
			return
		}
		if client.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "only the managing trainer can share this client", http.StatusForbidden)
			return
		}
		if !slices.Contains(client.SharedWithTrainerIDs, req.TrainerID) {
			client.SharedWithTrainerIDs = append(client.SharedWithTrainerIDs, req.TrainerID)
		}
		snap := cloneProfile(client)
		s.mu.Unlock()

		if s.deps.Chat != nil {
			pids := append([]string{snap.TrainerID, snap.UserID}, snap.SharedWithTrainerIDs...)
			s.deps.Chat.EnsureRoom(fmt.Sprintf("Coaching: %s", snap.DisplayName), "coaching", snap.UserID, pids, map[string]any{"client_id": snap.UserID})
		}
		writeJSON(w, http.StatusOK, snap)
	})))

	mux.Handle("DELETE /api/fitness/clients/{id}/share/{trainerId}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID := r.PathValue("id")
		targetTrainer := r.PathValue("trainerId")
		s.mu.Lock()
		client, ok := s.profiles[clientID]
		if !ok || client.Role != "client" {
			s.mu.Unlock()
			http.Error(w, "client not found", http.StatusNotFound)
			return
		}
		if client.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "only the managing trainer can revoke sharing", http.StatusForbidden)
			return
		}
		client.SharedWithTrainerIDs = slices.DeleteFunc(client.SharedWithTrainerIDs, func(id string) bool {
			return id == targetTrainer
		})
		snap := cloneProfile(client)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, snap)
	})))

	// Manual Groups & Automatic Gym Groups
	mux.Handle("GET /api/fitness/groups", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		if !isCoachProfile(me) {
			writeJSON(w, http.StatusOK, map[string]any{
				"manual_groups":   []ClientGroup{},
				"auto_gym_groups": []ClientGroup{},
			})
			return
		}
		s.mu.RLock()
		manual := s.listManualGroupsLocked(me.UserID)
		autoGym := s.deriveAutoGymGroupsLocked(me)
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"manual_groups":   manual,
			"auto_gym_groups": autoGym,
		})
	})))

	mux.Handle("POST /api/fitness/groups", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		if !isCoachProfile(me) {
			http.Error(w, "only trainers can create groups", http.StatusForbidden)
			return
		}
		var req struct {
			Name        string   `json:"name"`
			Description string   `json:"description"`
			ClientIDs   []string `json:"client_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}
		allowed := s.accessibleClientIDs(me)
		cleanMembers := make([]string, 0, len(req.ClientIDs))
		for _, cid := range req.ClientIDs {
			cid = strings.TrimSpace(cid)
			if cid != "" && allowed[cid] && !slices.Contains(cleanMembers, cid) {
				cleanMembers = append(cleanMembers, cid)
			}
		}
		now := time.Now().UTC()
		grp := &ClientGroup{
			ID:          s.newEntityUUID("grp-"),
			TrainerID:   me.UserID,
			Name:        name,
			Description: strings.TrimSpace(req.Description),
			Kind:        "manual",
			ClientIDs:   cleanMembers,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		s.mu.Lock()
		s.groups[grp.ID] = grp
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, grp)
	})))

	mux.Handle("PUT /api/fitness/groups/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		if !isCoachProfile(me) {
			http.Error(w, "only trainers can update groups", http.StatusForbidden)
			return
		}
		grpID := r.PathValue("id")
		var req struct {
			Name        *string  `json:"name"`
			Description *string  `json:"description"`
			ClientIDs   []string `json:"client_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		allowed := s.accessibleClientIDs(me)
		s.mu.Lock()
		grp, ok := s.groups[grpID]
		if !ok || grp.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "group not found", http.StatusNotFound)
			return
		}
		if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
			grp.Name = strings.TrimSpace(*req.Name)
		}
		if req.Description != nil {
			grp.Description = strings.TrimSpace(*req.Description)
		}
		if req.ClientIDs != nil {
			clean := make([]string, 0, len(req.ClientIDs))
			for _, cid := range req.ClientIDs {
				cid = strings.TrimSpace(cid)
				if cid != "" && allowed[cid] && !slices.Contains(clean, cid) {
					clean = append(clean, cid)
				}
			}
			grp.ClientIDs = clean
		}
		grp.UpdatedAt = time.Now().UTC()
		cp := *grp
		cp.ClientIDs = append([]string(nil), grp.ClientIDs...)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, cp)
	})))

	mux.Handle("DELETE /api/fitness/groups/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		if !isCoachProfile(me) {
			http.Error(w, "only trainers can delete groups", http.StatusForbidden)
			return
		}
		grpID := r.PathValue("id")
		s.mu.Lock()
		grp, ok := s.groups[grpID]
		if !ok || grp.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "group not found", http.StatusNotFound)
			return
		}
		delete(s.groups, grpID)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))

	// Client Onboarding Checklist & My Gym Endpoints
	mux.Handle("GET /api/fitness/onboarding", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		if !hasCapability(me, CapClientData) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		s.mu.RLock()
		p := s.profiles[me.UserID]
		var assigned *AssignedTrainerSummary
		var status OnboardingStatus
		var snap *Profile
		var eqList []*EquipmentItem
		if p != nil {
			assigned = s.assignedTrainerSummaryLocked(p)
			status = s.computeOnboardingStatusLocked(p)
			snap = cloneProfile(p)
		}
		for _, eq := range s.equipment {
			if eq.ClientID == me.UserID {
				cp := *eq
				eqList = append(eqList, &cp)
			}
		}
		s.mu.RUnlock()
		if eqList == nil {
			eqList = []*EquipmentItem{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"profile":           snap,
			"assigned_trainer":  assigned,
			"onboarding":        status,
			"equipment":         eqList,
			"health_disclaimer": HealthDisclaimerText,
		})
	})))

	mux.Handle("PUT /api/fitness/onboarding", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		if !hasCapability(me, CapClientData) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			DisplayName            *string         `json:"display_name"`
			PhoneNumber            *string         `json:"phone_number"`
			Address                *string         `json:"address"`
			Goals                  *string         `json:"goals"`
			HealthConcerns         *string         `json:"health_concerns"`
			AcceptHealthDisclaimer *bool           `json:"accept_health_disclaimer"`
			GymType                *string         `json:"gym_type"`
			PreferredGymName       *string         `json:"preferred_gym_name"`
			PreferredGymAddress    *string         `json:"preferred_gym_address"`
			PreferredGymLat        *float64        `json:"preferred_gym_lat"`
			PreferredGymLng        *float64        `json:"preferred_gym_lng"`
			GymNotes               *string         `json:"gym_notes"`
			GymMedia               *[]GymMediaItem `json:"gym_media"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		s.mu.Lock()
		p, ok := s.profiles[me.UserID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "profile not found", http.StatusNotFound)
			return
		}
		if req.HealthConcerns != nil && strings.TrimSpace(*req.HealthConcerns) != "" {
			acceptedNow := req.AcceptHealthDisclaimer != nil && *req.AcceptHealthDisclaimer
			if !acceptedNow && p.HealthDisclaimerAcceptedAt == nil {
				s.mu.Unlock()
				http.Error(w, "health privacy disclaimer must be accepted before saving health concerns", http.StatusBadRequest)
				return
			}
		}
		if req.DisplayName != nil && strings.TrimSpace(*req.DisplayName) != "" {
			p.DisplayName = strings.TrimSpace(*req.DisplayName)
		}
		if req.PhoneNumber != nil {
			p.PhoneNumber = strings.TrimSpace(*req.PhoneNumber)
		}
		if req.Address != nil {
			p.Address = strings.TrimSpace(*req.Address)
		}
		if req.Goals != nil {
			p.Goals = strings.TrimSpace(*req.Goals)
		}
		if req.AcceptHealthDisclaimer != nil && *req.AcceptHealthDisclaimer {
			if p.HealthDisclaimerAcceptedAt == nil {
				now := time.Now().UTC()
				p.HealthDisclaimerAcceptedAt = &now
			}
		}
		if req.HealthConcerns != nil {
			p.HealthConcerns = strings.TrimSpace(*req.HealthConcerns)
		}
		if req.GymType != nil {
			p.GymType = normalizeGymType(*req.GymType)
		}
		if req.PreferredGymName != nil {
			p.PreferredGymName = strings.TrimSpace(*req.PreferredGymName)
		}
		if req.PreferredGymAddress != nil {
			p.PreferredGymAddress = strings.TrimSpace(*req.PreferredGymAddress)
		}
		if req.PreferredGymLat != nil {
			v := *req.PreferredGymLat
			p.PreferredGymLat = &v
		}
		if req.PreferredGymLng != nil {
			v := *req.PreferredGymLng
			p.PreferredGymLng = &v
		}
		if req.GymNotes != nil {
			p.GymNotes = strings.TrimSpace(*req.GymNotes)
		}
		if req.GymMedia != nil {
			p.GymMedia = sanitizeGymMediaItems(*req.GymMedia)
		}

		autoAssigned := s.autoAssignByPhoneLocked(p)
		if autoAssigned && p.TrainerID != "" {
			s.transferIntakeThreadsLocked(p.UserID, p.TrainerID)
		}
		p.UpdatedAt = time.Now().UTC()
		status := s.refreshOnboardingCompletedLocked(p)
		assigned := s.assignedTrainerSummaryLocked(p)
		snap := s.cloneProfileWithLoginsLocked(p)
		s.mu.Unlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"profile":           snap,
			"assigned_trainer":  assigned,
			"onboarding":        status,
			"auto_assigned":     autoAssigned,
			"health_disclaimer": HealthDisclaimerText,
		})
	})))

	// Trainer / Admin inspection of a client's onboarding details, Goals, My Gym & media,
	// and (strictly when authorized) Health Concerns. Denied to support, other clients, and unassigned trainers.
	mux.Handle("GET /api/fitness/clients/{id}/onboarding", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		targetID := strings.TrimSpace(r.PathValue("id"))
		if targetID == "" {
			http.Error(w, "client id is required", http.StatusBadRequest)
			return
		}
		if isSupportProfile(me) {
			http.Error(w, "forbidden: support role cannot access client health or onboarding data", http.StatusForbidden)
			return
		}
		if !isCoachProfile(me) && me.UserID != targetID {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		s.mu.RLock()
		target, ok := s.profiles[targetID]
		if !ok {
			s.mu.RUnlock()
			http.Error(w, "client not found", http.StatusNotFound)
			return
		}
		isAccessible := me.UserID == targetID ||
			isAdminProfile(me) ||
			(target.TrainerID == me.UserID || slices.Contains(target.SharedWithTrainerIDs, me.UserID)) ||
			(isCoachProfile(me) && target.Role == RoleClient && target.Unlinked)
		if !isAccessible {
			s.mu.RUnlock()
			http.Error(w, "forbidden: client not accessible", http.StatusForbidden)
			return
		}
		canViewHealth := canViewHealthConcerns(me, target)
		snap := sanitizeProfileForViewer(me, target)
		status := s.computeOnboardingStatusLocked(target)
		assigned := s.assignedTrainerSummaryLocked(target)
		eqList := make([]*EquipmentItem, 0)
		for _, eq := range s.equipment {
			if eq.ClientID == targetID {
				cp := *eq
				eqList = append(eqList, &cp)
			}
		}
		s.mu.RUnlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"profile":                  snap,
			"assigned_trainer":         assigned,
			"onboarding":               status,
			"equipment":                eqList,
			"can_view_health_concerns": canViewHealth,
			"health_disclaimer":        HealthDisclaimerText,
		})
	})))

	// Account & Security Endpoints (Issue #1)
	mux.Handle("GET /api/fitness/account", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		prof := s.ensureProfileWithRequest(u, r)
		writeJSON(w, http.StatusOK, map[string]any{
			"account":           prof,
			"capabilities":      capabilitiesForRole(prof.Role),
			"can_preview_roles": isAdminProfile(prof) || isBootstrapAdminUser(u),
			"logins":            prof.LoginHistory,
		})
	})))

	mux.Handle("PUT /api/fitness/account", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		var req struct {
			DisplayName         *string  `json:"display_name"`
			Email               *string  `json:"email"`
			Address             *string  `json:"address"`
			PhoneNumber         *string  `json:"phone_number"`
			AvatarAssetID       *string  `json:"avatar_asset_id"`
			PreferredGymName    *string  `json:"preferred_gym_name"`
			PreferredGymAddress *string  `json:"preferred_gym_address"`
			PreferredGymLat     *float64 `json:"preferred_gym_lat"`
			PreferredGymLng     *float64 `json:"preferred_gym_lng"`
			OptOutEmail         *bool    `json:"opt_out_email"`
			OptOutSMS           *bool    `json:"opt_out_sms"`
			OptOutChat          *bool    `json:"opt_out_chat"`
			ChatMirrorEmail     *bool    `json:"chat_mirror_email"`
			ChatMirrorSMS       *bool    `json:"chat_mirror_sms"`
			AvailableForCalls      *bool           `json:"available_for_calls"`
			Goals                  *string         `json:"goals"`
			HealthConcerns         *string         `json:"health_concerns"`
			AcceptHealthDisclaimer *bool           `json:"accept_health_disclaimer"`
			GymType                *string         `json:"gym_type"`
			GymNotes               *string         `json:"gym_notes"`
			GymMedia               *[]GymMediaItem `json:"gym_media"`
			PaymentSummary         *string         `json:"payment_summary"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		s.mu.Lock()
		p, ok := s.profiles[me.UserID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "account not found", http.StatusNotFound)
			return
		}
		if req.DisplayName != nil && strings.TrimSpace(*req.DisplayName) != "" {
			p.DisplayName = strings.TrimSpace(*req.DisplayName)
		}
		if req.Email != nil && strings.TrimSpace(*req.Email) != "" {
			p.Email = strings.ToLower(strings.TrimSpace(*req.Email))
		}
		if req.Address != nil {
			p.Address = strings.TrimSpace(*req.Address)
		}
		if req.PhoneNumber != nil {
			p.PhoneNumber = strings.TrimSpace(*req.PhoneNumber)
		}
		if req.AvatarAssetID != nil {
			p.AvatarAssetID = strings.TrimSpace(*req.AvatarAssetID)
		}
		if req.PreferredGymName != nil {
			p.PreferredGymName = strings.TrimSpace(*req.PreferredGymName)
		}
		if req.PreferredGymAddress != nil {
			p.PreferredGymAddress = strings.TrimSpace(*req.PreferredGymAddress)
		}
		if req.PreferredGymLat != nil {
			v := *req.PreferredGymLat
			p.PreferredGymLat = &v
		}
		if req.PreferredGymLng != nil {
			v := *req.PreferredGymLng
			p.PreferredGymLng = &v
		}
		if req.OptOutEmail != nil {
			p.OptOutEmail = *req.OptOutEmail
		}
		if req.OptOutSMS != nil {
			p.OptOutSMS = *req.OptOutSMS
		}
		if req.OptOutChat != nil {
			p.OptOutChat = *req.OptOutChat
		}
		if req.ChatMirrorEmail != nil {
			p.ChatMirrorEmail = *req.ChatMirrorEmail
		}
		if req.ChatMirrorSMS != nil {
			p.ChatMirrorSMS = *req.ChatMirrorSMS
		}
		if req.AvailableForCalls != nil {
			p.AvailableForCalls = *req.AvailableForCalls
		}
		if req.Goals != nil {
			p.Goals = strings.TrimSpace(*req.Goals)
		}
		if req.AcceptHealthDisclaimer != nil && *req.AcceptHealthDisclaimer {
			if p.HealthDisclaimerAcceptedAt == nil {
				now := time.Now().UTC()
				p.HealthDisclaimerAcceptedAt = &now
			}
		}
		if req.HealthConcerns != nil {
			hc := strings.TrimSpace(*req.HealthConcerns)
			if hc != "" && p.HealthDisclaimerAcceptedAt == nil {
				s.mu.Unlock()
				http.Error(w, "health privacy disclaimer must be accepted before saving health concerns", http.StatusBadRequest)
				return
			}
			p.HealthConcerns = hc
		}
		if req.GymType != nil {
			p.GymType = normalizeGymType(*req.GymType)
		}
		if req.GymNotes != nil {
			p.GymNotes = strings.TrimSpace(*req.GymNotes)
		}
		if req.GymMedia != nil {
			p.GymMedia = sanitizeGymMediaItems(*req.GymMedia)
		}
		if req.PaymentSummary != nil {
			p.PaymentSummary = strings.TrimSpace(*req.PaymentSummary)
		}

		// If an unlinked client enters a phone number matching a trainer's pre-added invite,
		// automatically link and assign them to that trainer!
		autoAssigned := s.autoAssignByPhoneLocked(p)
		if autoAssigned && p.TrainerID != "" {
			s.transferIntakeThreadsLocked(p.UserID, p.TrainerID)
		}

		p.UpdatedAt = time.Now().UTC()
		s.refreshOnboardingCompletedLocked(p)
		snap := s.cloneProfileWithLoginsLocked(p)
		s.mu.Unlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"account":       snap,
			"auto_assigned": autoAssigned,
		})
	})))

	mux.Handle("GET /api/fitness/account/logins", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		prof := s.ensureProfileWithRequest(u, r)
		logins := prof.LoginHistory
		if logins == nil {
			logins = []LoginHistoryEntry{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"logins": logins})
	})))

	// Global Notifications (messages, form checks, unlinked clients, pending intake items)
	mux.Handle("GET /api/fitness/notifications", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfileWithRequest(u, r)
		allowed := s.accessibleClientIDs(me)

		items := make([]NotificationItem, 0)

		// 1. Recent client messages across accessible coaching rooms.
		if s.deps.Chat != nil && hasCapability(me, CapClientData) {
			rooms := s.deps.Chat.ListRoomsForUser(me.UserID, isCoachProfile(me))
			for _, rm := range rooms {
				if rm.EntityType != "coaching" || !allowed[rm.EntityID] {
					continue
				}
				msgs := s.deps.Chat.ListMessages(rm.ID, false)
				for i := len(msgs) - 1; i >= 0; i-- {
					m := msgs[i]
					if isCoachProfile(me) && m.SenderRole == "client" {
						items = append(items, NotificationItem{
							ID:         "msg-" + m.ID,
							Kind:       "message",
							ClientID:   rm.EntityID,
							ClientName: m.SenderName,
							RoomID:     rm.ID,
							Title:      fmt.Sprintf("Message from %s", m.SenderName),
							Snippet:    truncate(m.Body, 90),
							Channel:    m.Channel,
							LinkURL:    "/messages",
							CreatedAt:  m.CreatedAt,
						})
						break
					}
					if me.Role == "client" && m.SenderRole == "trainer" && m.Status == "sent" {
						items = append(items, NotificationItem{
							ID:         "msg-" + m.ID,
							Kind:       "message",
							ClientID:   me.UserID,
							ClientName: m.SenderName,
							RoomID:     rm.ID,
							Title:      fmt.Sprintf("Message from %s", m.SenderName),
							Snippet:    truncate(m.Body, 90),
							Channel:    m.Channel,
							LinkURL:    "/messages",
							CreatedAt:  m.CreatedAt,
						})
						break
					}
				}
			}
		}

		s.mu.RLock()
		// 2. Pending form checks from accessible clients.
		for _, fc := range s.formCheck {
			if fc.Status != "pending" || !allowed[fc.ClientID] {
				continue
			}
			cName := fc.ClientID
			if p, ok := s.profiles[fc.ClientID]; ok {
				cName = p.DisplayName
			}
			items = append(items, NotificationItem{
				ID:         "fc-" + fc.ID,
				Kind:       "form_check",
				ClientID:   fc.ClientID,
				ClientName: cName,
				Title:      fmt.Sprintf("Form Check: %s", fc.WorkoutTitle),
				Snippet:    truncate(fc.ClientNotes, 90),
				LinkURL:    "/messages",
				CreatedAt:  fc.CreatedAt,
			})
		}

		// 3. Unlinked clients awaiting trainer claim (trainers/admins only).
		if isCoachProfile(me) {
			for _, p := range s.profiles {
				if p.Role == "client" && p.Unlinked {
					items = append(items, NotificationItem{
						ID:         "unlinked-" + p.UserID,
						Kind:       "unlinked_client",
						ClientID:   p.UserID,
						ClientName: p.DisplayName,
						Title:      fmt.Sprintf("Unlinked Client: %s", p.DisplayName),
						Snippet:    "Looking for a trainer — click Claim in the Profile Column.",
						Priority:   "high",
						LinkURL:    "/",
						CreatedAt:  p.UpdatedAt,
					})
				}
			}
			// 4. Pending client equipment intake items (Issue #7 hook).
			for _, intake := range s.equipmentIntake {
				if intake.Status == "pending" && allowed[intake.ClientID] {
					cName := intake.ClientID
					if p, ok := s.profiles[intake.ClientID]; ok {
						cName = p.DisplayName
					}
					items = append(items, NotificationItem{
						ID:         "intake-" + intake.ID,
						Kind:       "equipment_intake",
						ClientID:   intake.ClientID,
						ClientName: cName,
						Title:      fmt.Sprintf("Equipment Review: %s", intake.AISuggestedName),
						Snippet:    truncate(intake.ClientNotes, 90),
						LinkURL:    "/equipment",
						CreatedAt:  intake.CreatedAt,
					})
				}
			}
		}
		s.mu.RUnlock()

		slices.SortFunc(items, func(a, b NotificationItem) int { return b.CreatedAt.Compare(a.CreatedAt) })
		writeJSON(w, http.StatusOK, map[string]any{
			"notifications": items,
			"unread_count":  len(items),
		})
	})))

	mux.Handle("GET /api/fitness/profiles", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if isSupportProfile(me) {
			http.Error(w, "forbidden: support role cannot list client profiles", http.StatusForbidden)
			return
		}
		s.mu.RLock()
		out := make([]*Profile, 0, len(s.profiles))
		for _, p := range s.profiles {
			if !isCoachProfile(me) && p.UserID != me.UserID {
				continue
			}
			out = append(out, sanitizeProfileForViewer(me, p))
		}
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"profiles": out})
	})))

	mux.Handle("PUT /api/fitness/profiles/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		targetID := r.PathValue("id")
		if targetID != me.UserID && !s.canAccessClient(me, targetID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Role                *string  `json:"role"`
			Address             *string  `json:"address"`
			PhoneNumber         *string  `json:"phone_number"`
			AvatarAssetID       *string  `json:"avatar_asset_id"`
			PreferredGymName    *string  `json:"preferred_gym_name"`
			PreferredGymAddress *string  `json:"preferred_gym_address"`
			PreferredGymLat     *float64 `json:"preferred_gym_lat"`
			PreferredGymLng     *float64 `json:"preferred_gym_lng"`
			OptOutEmail         *bool    `json:"opt_out_email"`
			OptOutSMS           *bool    `json:"opt_out_sms"`
			OptOutChat          *bool    `json:"opt_out_chat"`
			ChatMirrorEmail     *bool    `json:"chat_mirror_email"`
			ChatMirrorSMS       *bool    `json:"chat_mirror_sms"`
			AvailableForCalls   *bool    `json:"available_for_calls"`
			AIAutoReply         *bool    `json:"ai_auto_reply"`
			PreferredChannels   []string `json:"preferred_channels"`
			StatusBadge         *string  `json:"status_badge"`
			StatusNote          *string  `json:"status_note"`
			Goals               *string  `json:"goals"`
			Notes               *string  `json:"notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		p, ok := s.profiles[targetID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "profile not found", http.StatusNotFound)
			return
		}
		if req.Role != nil {
			nextRole := strings.ToLower(strings.TrimSpace(*req.Role))
			if nextRole == RoleAdmin && !isAdminProfile(me) && !isBootstrapAdminUser(u) {
				s.mu.Unlock()
				http.Error(w, "forbidden: cannot self-assign admin role", http.StatusForbidden)
				return
			}
			if isValidRole(nextRole) {
				p.Role = nextRole
			}
		}
		if req.Address != nil {
			p.Address = strings.TrimSpace(*req.Address)
		}
		if req.PhoneNumber != nil {
			p.PhoneNumber = strings.TrimSpace(*req.PhoneNumber)
		}
		if req.AvatarAssetID != nil {
			p.AvatarAssetID = strings.TrimSpace(*req.AvatarAssetID)
		}
		if req.PreferredGymName != nil {
			p.PreferredGymName = strings.TrimSpace(*req.PreferredGymName)
		}
		if req.PreferredGymAddress != nil {
			p.PreferredGymAddress = strings.TrimSpace(*req.PreferredGymAddress)
		}
		if req.PreferredGymLat != nil {
			v := *req.PreferredGymLat
			p.PreferredGymLat = &v
		}
		if req.PreferredGymLng != nil {
			v := *req.PreferredGymLng
			p.PreferredGymLng = &v
		}
		if req.OptOutEmail != nil {
			p.OptOutEmail = *req.OptOutEmail
		}
		if req.OptOutSMS != nil {
			p.OptOutSMS = *req.OptOutSMS
		}
		if req.OptOutChat != nil {
			p.OptOutChat = *req.OptOutChat
		}
		if req.ChatMirrorEmail != nil {
			p.ChatMirrorEmail = *req.ChatMirrorEmail
		}
		if req.ChatMirrorSMS != nil {
			p.ChatMirrorSMS = *req.ChatMirrorSMS
		}
		if req.AvailableForCalls != nil {
			p.AvailableForCalls = *req.AvailableForCalls
		}
		if req.AIAutoReply != nil {
			p.AIAutoReply = *req.AIAutoReply
		}
		if req.PreferredChannels != nil {
			p.PreferredChannels = req.PreferredChannels
		}
		if req.StatusBadge != nil {
			p.StatusBadge = strings.TrimSpace(*req.StatusBadge)
		}
		if req.StatusNote != nil {
			p.StatusNote = strings.TrimSpace(*req.StatusNote)
		}
		if req.Goals != nil {
			p.Goals = strings.TrimSpace(*req.Goals)
		}
		if req.Notes != nil {
			p.Notes = strings.TrimSpace(*req.Notes)
		}
		p.UpdatedAt = time.Now().UTC()
		snap := cloneProfile(p)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, snap)
	})))
}

func (s *Service) handleCreateOrInviteClient(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfileWithRequest(u, r)
	if !isCoachProfile(me) {
		http.Error(w, "only trainers can add or invite clients", http.StatusForbidden)
		return
	}
	var req struct {
		DisplayName         string `json:"display_name"`
		Email               string `json:"email"`
		PhoneNumber         string `json:"phone_number"`
		PreferredGymName    string `json:"preferred_gym_name"`
		PreferredGymAddress string `json:"preferred_gym_address"`
		Goals               string `json:"goals"`
		StatusBadge         string `json:"status_badge"`
		StatusNote          string `json:"status_note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	phone := strings.TrimSpace(req.PhoneNumber)
	normPhone := normalizePhone(phone)
	name := strings.TrimSpace(req.DisplayName)
	if name == "" {
		if email != "" {
			name = strings.Split(email, "@")[0]
		} else if phone != "" {
			name = phone
		} else {
			http.Error(w, "display_name, email, or phone_number is required", http.StatusBadRequest)
			return
		}
	}
	badge := strings.TrimSpace(req.StatusBadge)
	if badge == "" {
		badge = "On Track"
	}

	now := time.Now().UTC()
	s.mu.Lock()
	// If an unlinked client already registered with matching email or phone, auto-assign them immediately.
	for _, existing := range s.profiles {
		if existing.Role != "client" || !existing.Unlinked {
			continue
		}
		emailMatch := email != "" && strings.EqualFold(existing.Email, email)
		phoneMatch := normPhone != "" && existing.PhoneNumber != "" && normalizePhone(existing.PhoneNumber) == normPhone
		if emailMatch || phoneMatch {
			existing.TrainerID = me.UserID
			existing.InvitedByTrainerID = me.UserID
			existing.Unlinked = false
			if existing.StatusBadge == "" || existing.StatusBadge == "Unlinked" {
				existing.StatusBadge = badge
			}
			if req.Goals != "" && existing.Goals == "" {
				existing.Goals = strings.TrimSpace(req.Goals)
			}
			if req.PreferredGymName != "" && existing.PreferredGymName == "" {
				existing.PreferredGymName = strings.TrimSpace(req.PreferredGymName)
			}
			existing.UpdatedAt = now
			snap := cloneProfile(existing)
			s.mu.Unlock()

			var roomID string
			if s.deps.Chat != nil {
				room := s.deps.Chat.EnsureRoom(
					fmt.Sprintf("Coaching: %s", snap.DisplayName),
					"coaching",
					snap.UserID,
					[]string{me.UserID, snap.UserID},
					map[string]any{"client_id": snap.UserID},
				)
				roomID = room.ID
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"client":        snap,
				"room_id":       roomID,
				"auto_assigned": true,
			})
			return
		}
	}

	clientID := "cli-" + newID()[:12]
	prof := &Profile{
		UserID:              clientID,
		Email:               email,
		DisplayName:         name,
		Role:                "client",
		PhoneNumber:         phone,
		PreferredGymName:    strings.TrimSpace(req.PreferredGymName),
		PreferredGymAddress: strings.TrimSpace(req.PreferredGymAddress),
		TrainerID:           me.UserID,
		InvitedByTrainerID:  me.UserID,
		Unlinked:            false,
		StatusBadge:         badge,
		StatusNote:          strings.TrimSpace(req.StatusNote),
		Goals:               strings.TrimSpace(req.Goals),
		AvailableForCalls:   true,
		AIAutoReply:         false,
		PreferredChannels:   []string{"app", "email", "sms"},
		UpdatedAt:           now,
	}
	s.profiles[clientID] = prof
	snap := cloneProfile(prof)
	s.mu.Unlock()

	var roomID string
	if s.deps.Chat != nil {
		room := s.deps.Chat.EnsureRoom(
			fmt.Sprintf("Coaching: %s", prof.DisplayName),
			"coaching",
			clientID,
			[]string{me.UserID, clientID},
			map[string]any{"client_id": clientID},
		)
		roomID = room.ID
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client":        snap,
		"room_id":       roomID,
		"auto_assigned": false,
	})
}

func (s *Service) listManualGroupsLocked(trainerID string) []ClientGroup {
	out := make([]ClientGroup, 0)
	for _, g := range s.groups {
		if g.TrainerID != trainerID {
			continue
		}
		cp := *g
		cp.ClientIDs = append([]string(nil), g.ClientIDs...)
		out = append(out, cp)
	}
	slices.SortFunc(out, func(a, b ClientGroup) int { return strings.Compare(a.Name, b.Name) })
	return out
}
