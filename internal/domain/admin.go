package domain

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
)

// AdminTrainerSummary exposes a trainer or admin account in the Admin directory.
type AdminTrainerSummary struct {
	UserID        string    `json:"user_id"`
	DisplayName   string    `json:"display_name"`
	Email         string    `json:"email"`
	PhoneNumber   string    `json:"phone_number,omitempty"`
	Role          string    `json:"role"`
	StatusBadge   string    `json:"status_badge"`
	ClientCount   int       `json:"client_count"`
	PreProvisioned bool     `json:"pre_provisioned"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// AdminClientSummary exposes client profile names and trainer assignment metadata for Admin management,
// kept cleanly separated from the admin's own personal coaching profile.
type AdminClientSummary struct {
	UserID               string    `json:"user_id"`
	DisplayName          string    `json:"display_name"`
	Email                string    `json:"email"`
	PhoneNumber          string    `json:"phone_number,omitempty"`
	PreferredGymName     string    `json:"preferred_gym_name,omitempty"`
	StatusBadge          string    `json:"status_badge"`
	Unlinked             bool      `json:"unlinked"`
	TrainerID            string    `json:"trainer_id,omitempty"`
	TrainerName          string    `json:"trainer_name,omitempty"`
	SharedWithTrainerIDs []string  `json:"shared_with_trainer_ids,omitempty"`
	PreProvisioned       bool      `json:"pre_provisioned"`
	UpdatedAt            time.Time `json:"updated_at"`
}

func (s *Service) registerAdminRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	mux.Handle("GET /api/fitness/admin/overview", reqAuth(http.HandlerFunc(s.handleAdminOverview)))
	mux.Handle("POST /api/fitness/admin/accounts", reqAuth(http.HandlerFunc(s.handleAdminCreateAccount)))
	mux.Handle("PATCH /api/fitness/admin/accounts/{id}", reqAuth(http.HandlerFunc(s.handleAdminUpdateAccount)))
}

func isPreProvisionedID(id string) bool {
	return strings.HasPrefix(id, "cli-") ||
		strings.HasPrefix(id, "inv-") ||
		strings.HasPrefix(id, "trn-") ||
		strings.HasPrefix(id, "sup-") ||
		strings.HasPrefix(id, "adm-")
}

func (s *Service) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfileWithRequest(u, r)
	if !hasCapability(me, CapAdminPanel) {
		http.Error(w, "forbidden: administrator access required", http.StatusForbidden)
		return
	}

	s.mu.RLock()
	clientCounts := make(map[string]int)
	for _, p := range s.profiles {
		if p.Role == RoleClient && !p.Unlinked && p.TrainerID != "" {
			clientCounts[p.TrainerID]++
		}
	}

	admins := make([]AdminTrainerSummary, 0)
	trainers := make([]AdminTrainerSummary, 0)
	clients := make([]AdminClientSummary, 0)
	supportUsers := make([]AdminTrainerSummary, 0)

	for _, p := range s.profiles {
		switch p.Role {
		case RoleAdmin:
			admins = append(admins, AdminTrainerSummary{
				UserID:         p.UserID,
				DisplayName:    p.DisplayName,
				Email:          p.Email,
				PhoneNumber:    p.PhoneNumber,
				Role:           p.Role,
				StatusBadge:    p.StatusBadge,
				ClientCount:    clientCounts[p.UserID],
				PreProvisioned: isPreProvisionedID(p.UserID),
				UpdatedAt:      p.UpdatedAt,
			})
		case RoleTrainer:
			trainers = append(trainers, AdminTrainerSummary{
				UserID:         p.UserID,
				DisplayName:    p.DisplayName,
				Email:          p.Email,
				PhoneNumber:    p.PhoneNumber,
				Role:           p.Role,
				StatusBadge:    p.StatusBadge,
				ClientCount:    clientCounts[p.UserID],
				PreProvisioned: isPreProvisionedID(p.UserID),
				UpdatedAt:      p.UpdatedAt,
			})
		case RoleSupport:
			supportUsers = append(supportUsers, AdminTrainerSummary{
				UserID:         p.UserID,
				DisplayName:    p.DisplayName,
				Email:          p.Email,
				PhoneNumber:    p.PhoneNumber,
				Role:           p.Role,
				StatusBadge:    p.StatusBadge,
				PreProvisioned: isPreProvisionedID(p.UserID),
				UpdatedAt:      p.UpdatedAt,
			})
		case RoleClient:
			trainerName := ""
			if p.TrainerID != "" {
				if tr, ok := s.profiles[p.TrainerID]; ok {
					trainerName = tr.DisplayName
				}
			}
			clients = append(clients, AdminClientSummary{
				UserID:               p.UserID,
				DisplayName:          p.DisplayName,
				Email:                p.Email,
				PhoneNumber:          p.PhoneNumber,
				PreferredGymName:     p.PreferredGymName,
				StatusBadge:          p.StatusBadge,
				Unlinked:             p.Unlinked,
				TrainerID:            p.TrainerID,
				TrainerName:          trainerName,
				SharedWithTrainerIDs: append([]string(nil), p.SharedWithTrainerIDs...),
				PreProvisioned:       isPreProvisionedID(p.UserID),
				UpdatedAt:            p.UpdatedAt,
			})
		}
	}
	s.mu.RUnlock()

	slices.SortFunc(admins, func(a, b AdminTrainerSummary) int { return strings.Compare(a.DisplayName, b.DisplayName) })
	slices.SortFunc(trainers, func(a, b AdminTrainerSummary) int { return strings.Compare(a.DisplayName, b.DisplayName) })
	slices.SortFunc(supportUsers, func(a, b AdminTrainerSummary) int { return strings.Compare(a.DisplayName, b.DisplayName) })
	slices.SortFunc(clients, func(a, b AdminClientSummary) int { return strings.Compare(a.DisplayName, b.DisplayName) })

	writeJSON(w, http.StatusOK, map[string]any{
		"admins":        admins,
		"trainers":      trainers,
		"clients":       clients,
		"support_users": supportUsers,
		"role_matrix": map[string][]string{
			RoleAdmin:   capabilitiesForRole(RoleAdmin),
			RoleTrainer: capabilitiesForRole(RoleTrainer),
			RoleClient:  capabilitiesForRole(RoleClient),
			RoleSupport: capabilitiesForRole(RoleSupport),
		},
	})
}

func (s *Service) handleAdminCreateAccount(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfileWithRequest(u, r)
	if !hasCapability(me, CapAdminPanel) {
		http.Error(w, "forbidden: administrator access required", http.StatusForbidden)
		return
	}

	var req struct {
		DisplayName      string `json:"display_name"`
		Email            string `json:"email"`
		PhoneNumber      string `json:"phone_number"`
		Role             string `json:"role"` // "trainer" | "client" | "support" | "admin"
		TrainerID        string `json:"trainer_id"`
		PreferredGymName string `json:"preferred_gym_name"`
		Goals            string `json:"goals"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	req.DisplayName = strings.TrimSpace(req.DisplayName)
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	req.PhoneNumber = strings.TrimSpace(req.PhoneNumber)
	req.Role = strings.ToLower(strings.TrimSpace(req.Role))
	req.TrainerID = strings.TrimSpace(req.TrainerID)
	req.PreferredGymName = strings.TrimSpace(req.PreferredGymName)
	req.Goals = strings.TrimSpace(req.Goals)

	if !isValidRole(req.Role) {
		http.Error(w, "role must be one of: admin, trainer, client, support", http.StatusBadRequest)
		return
	}
	if req.DisplayName == "" && req.Email == "" {
		http.Error(w, "display_name or email is required", http.StatusBadRequest)
		return
	}
	if req.DisplayName == "" {
		req.DisplayName = req.Email
	}

	s.mu.Lock()
	if req.Email != "" {
		for _, existing := range s.profiles {
			if strings.ToLower(strings.TrimSpace(existing.Email)) == req.Email {
				s.mu.Unlock()
				http.Error(w, "an account with this email already exists; update it instead", http.StatusConflict)
				return
			}
		}
	}

	if req.Role == RoleClient && req.TrainerID != "" {
		tr, ok := s.profiles[req.TrainerID]
		if !ok || !isCoachProfile(tr) {
			s.mu.Unlock()
			http.Error(w, "trainer_id must reference an existing trainer or admin", http.StatusBadRequest)
			return
		}
	}

	prefix := "cli-"
	statusBadge := "On Track"
	switch req.Role {
	case RoleTrainer:
		prefix = "trn-"
		statusBadge = "Available"
	case RoleAdmin:
		prefix = "adm-"
		statusBadge = "Available"
	case RoleSupport:
		prefix = "sup-"
		statusBadge = "Support"
	}

	now := time.Now().UTC()
	p := &Profile{
		UserID:            prefix + newID()[:10],
		Email:             req.Email,
		DisplayName:       req.DisplayName,
		Role:              req.Role,
		PhoneNumber:       req.PhoneNumber,
		PreferredGymName:  req.PreferredGymName,
		Goals:             req.Goals,
		StatusBadge:       statusBadge,
		AvailableForCalls: req.Role != RoleSupport,
		PreferredChannels: []string{"app", "email", "sms"},
		UpdatedAt:         now,
	}
	if req.Role == RoleClient {
		if req.TrainerID != "" {
			p.TrainerID = req.TrainerID
			p.InvitedByTrainerID = req.TrainerID
			p.Unlinked = false
		} else {
			p.Unlinked = true
		}
	}

	s.profiles[p.UserID] = p
	snap := cloneProfile(p)
	s.mu.Unlock()

	if s.deps.DB != nil {
		if err := s.syncAuthUserRoleToDB(r.Context(), snap.UserID, snap.Email, snap.Role, snap.DisplayName); err != nil {
			s.deps.Logger.Error("fitness.persistence.admin_create_auth_sync_failed", "user_id", snap.UserID, "err", err)
		}
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"account": snap,
	})
}

func (s *Service) handleAdminUpdateAccount(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfileWithRequest(u, r)
	if !hasCapability(me, CapAdminPanel) {
		http.Error(w, "forbidden: administrator access required", http.StatusForbidden)
		return
	}

	targetID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		DisplayName *string `json:"display_name"`
		Role        *string `json:"role"`
		TrainerID   *string `json:"trainer_id"`
		StatusBadge *string `json:"status_badge"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	target, ok := s.profiles[targetID]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "account not found", http.StatusNotFound)
		return
	}

	if req.DisplayName != nil && strings.TrimSpace(*req.DisplayName) != "" {
		target.DisplayName = strings.TrimSpace(*req.DisplayName)
	}
	if req.StatusBadge != nil && strings.TrimSpace(*req.StatusBadge) != "" {
		target.StatusBadge = strings.TrimSpace(*req.StatusBadge)
	}
	if req.Role != nil {
		nextRole := strings.ToLower(strings.TrimSpace(*req.Role))
		if !isValidRole(nextRole) {
			s.mu.Unlock()
			http.Error(w, "invalid role", http.StatusBadRequest)
			return
		}
		target.Role = nextRole
		if nextRole != RoleClient {
			target.Unlinked = false
			target.TrainerID = ""
		} else if target.TrainerID == "" {
			target.Unlinked = true
		}
	}
	if req.TrainerID != nil && target.Role == RoleClient {
		tid := strings.TrimSpace(*req.TrainerID)
		if tid == "" {
			target.TrainerID = ""
			target.Unlinked = true
		} else {
			tr, exists := s.profiles[tid]
			if !exists || !isCoachProfile(tr) {
				s.mu.Unlock()
				http.Error(w, "trainer_id must reference an existing trainer or admin", http.StatusBadRequest)
				return
			}
			target.TrainerID = tid
			target.Unlinked = false
			s.transferIntakeThreadsLocked(target.UserID, tid)
		}
	}
	target.UpdatedAt = time.Now().UTC()
	snap := cloneProfile(target)
	s.mu.Unlock()

	if s.deps.DB != nil {
		if err := s.syncAuthUserRoleToDB(r.Context(), snap.UserID, snap.Email, snap.Role, snap.DisplayName); err != nil {
			s.deps.Logger.Error("fitness.persistence.admin_update_auth_sync_failed", "user_id", snap.UserID, "err", err)
			http.Error(w, "failed to sync account role to auth store", http.StatusInternalServerError)
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"account": snap,
	})
}
