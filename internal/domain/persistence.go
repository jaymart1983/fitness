package domain

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
)

// fitnessRoleFromAuthRole maps an auth.users role + email into a canonical Fitness RBAC role.
// Canonical auth.users.role stays in {'admin', 'member'}; non-admin auth users default to 'client'.
func fitnessRoleFromAuthRole(authRole, email string) string {
	if isBootstrapAdminEmail(email) {
		return RoleAdmin
	}
	r := strings.ToLower(strings.TrimSpace(authRole))
	if isValidRole(r) {
		return r
	}
	return RoleClient
}

// authRoleFromFitnessRole maps a granular Fitness RBAC role into the canonical platform
// auth.users.role contract: 'admin' -> 'admin'; any non-admin ('trainer', 'client', 'support') -> 'member'.
func authRoleFromFitnessRole(fitnessRole string) string {
	if normalizeProfileRole(fitnessRole) == RoleAdmin {
		return RoleAdmin
	}
	return "member"
}

// newEntityUUID returns a canonical RFC-4122 v4 UUID when Postgres persistence is enabled,
// preserving deterministic prefixed IDs for fast in-memory unit tests (DB == nil).
func (s *Service) newEntityUUID(prefix string) string {
	if s.deps.DB != nil {
		return newUUIDv4()
	}
	n := 12
	if strings.HasSuffix(prefix, "ovr-") {
		n = 10
	}
	return prefix + newID()[:n]
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

func formatUUID(b [16]byte) string {
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func isValidUUID(raw string) bool {
	s := strings.TrimSpace(raw)
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// toStableUUID returns raw lowercased if it is already a valid RFC-4122 UUID,
// otherwise derives a deterministic RFC-4122 v5-style UUID from sha256("fitness-id:" + raw).
func toStableUUID(raw string) string {
	s := strings.TrimSpace(raw)
	if isValidUUID(s) {
		return strings.ToLower(s)
	}
	sum := sha256.Sum256([]byte("fitness-id:" + s))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

func nullableUUID(raw string) any {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	return toStableUUID(s)
}

// seedStarterLibraryIfEmpty seeds the starter global workouts and generic equipment catalog
// into Postgres ONLY when the database currently has zero workouts or zero equipment catalog rows.
// Starter IDs are converted to deterministic UUIDs so in-memory keys match Postgres UUID primary keys.
func (s *Service) seedStarterLibraryIfEmpty() bool {
	s.mu.RLock()
	needWorkouts := len(s.workouts) == 0
	needEquipment := len(s.equipmentCatalog) == 0
	s.mu.RUnlock()

	if !needWorkouts && !needEquipment {
		return false
	}

	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	if needWorkouts && len(s.workouts) == 0 {
		starters := []Workout{
			{
				ID:                toStableUUID("wkt-goblet-squat"),
				TrainerID:         "trainer-default",
				Title:             "Goblet Squat",
				Description:       "Lower-body strength staple emphasizing upright torso and deep hip mobility.",
				Category:          "Lower Body",
				Difficulty:        "beginner",
				Visibility:        "global",
				DefaultSets:       3,
				DefaultReps:       10,
				DefaultWeight:     35,
				WeightUnit:        "lb",
				AssignAllClients:  true,
				CoachingCues:      []string{"Hold dumbbell tight to chest", "Drive knees out over toes", "Control 3-second eccentric"},
				RequiredEquipment: []string{"Dumbbell", "Kettlebell"},
				CreatedAt:         now,
			},
			{
				ID:                toStableUUID("wkt-db-rdl"),
				TrainerID:         "trainer-default",
				Title:             "Dumbbell Romanian Deadlift",
				Description:       "Posterior chain hinge targeting hamstrings and glutes.",
				Category:          "Posterior Chain",
				Difficulty:        "intermediate",
				Visibility:        "global",
				DefaultSets:       3,
				DefaultReps:       10,
				DefaultWeight:     40,
				WeightUnit:        "lb",
				AssignAllClients:  true,
				CoachingCues:      []string{"Soft knee unlock", "Push hips straight back", "Keep dumbbells shaving thighs"},
				RequiredEquipment: []string{"Dumbbells"},
				CreatedAt:         now,
			},
			{
				ID:                toStableUUID("wkt-incline-press"),
				TrainerID:         "trainer-default",
				Title:             "Incline Dumbbell Press",
				Description:       "Upper chest and shoulder pressing strength.",
				Category:          "Upper Push",
				Difficulty:        "intermediate",
				Visibility:        "global",
				DefaultSets:       3,
				DefaultReps:       8,
				DefaultWeight:     30,
				WeightUnit:        "lb",
				AssignAllClients:  true,
				CoachingCues:      []string{"Set bench to 30 degrees", "Tuck elbows ~45 degrees", "Pause 1s at bottom"},
				RequiredEquipment: []string{"Dumbbells", "Adjustable Bench"},
				CreatedAt:         now,
			},
			{
				ID:                toStableUUID("wkt-bodyweight-pushup"),
				TrainerID:         "trainer-default",
				Title:             "Tempo Push-Up",
				Description:       "Bodyweight upper push requiring zero gym equipment.",
				Category:          "Upper Push",
				Difficulty:        "beginner",
				Visibility:        "global",
				DefaultSets:       3,
				DefaultReps:       12,
				DefaultWeight:     0,
				WeightUnit:        "lb",
				AssignAllClients:  true,
				CoachingCues:      []string{"Brace core in straight line", "3-second descent", "Full lockout at top"},
				RequiredEquipment: []string{},
				CreatedAt:         now,
			},
		}
		for i := range starters {
			w := starters[i]
			s.workouts[w.ID] = &w
		}
	}

	if needEquipment && len(s.equipmentCatalog) == 0 {
		genericEquip := []EquipmentCatalogItem{
			{ID: toStableUUID("eqcat-dumbbells"), Scope: "global", Name: "Dumbbells", Category: "Free Weights", Description: "Fixed or adjustable dumbbells for unilateral and bilateral resistance training.", CreatedAt: now, UpdatedAt: now},
			{ID: toStableUUID("eqcat-kettlebell"), Scope: "global", Name: "Kettlebell", Category: "Free Weights", Description: "Cast-iron or competition kettlebell for ballistic and strength movements.", CreatedAt: now, UpdatedAt: now},
			{ID: toStableUUID("eqcat-barbell"), Scope: "global", Name: "Barbell & Plates", Category: "Free Weights", Description: "Standard Olympic barbell with weight plates.", CreatedAt: now, UpdatedAt: now},
			{ID: toStableUUID("eqcat-bench"), Scope: "global", Name: "Adjustable Bench", Category: "Benches & Racks", Description: "Flat/incline/decline weight bench.", CreatedAt: now, UpdatedAt: now},
			{ID: toStableUUID("eqcat-jump-rope"), Scope: "global", Name: "Jump Rope", Category: "Cardio", Description: "Speed or beaded jump rope for conditioning.", CreatedAt: now, UpdatedAt: now},
			{ID: toStableUUID("eqcat-mat"), Scope: "global", Name: "Exercise Mat", Category: "Mobility", Description: "Cushioned floor mat for core work and stretching.", CreatedAt: now, UpdatedAt: now},
			{ID: toStableUUID("eqcat-cable-machine"), Scope: "global", Name: "Cable Machine", Category: "Machines", Description: "Functional trainer or adjustable pulley cable stack for constant-tension movements.", CreatedAt: now, UpdatedAt: now},
			{ID: toStableUUID("eqcat-pullup-bar"), Scope: "global", Name: "Pull-Up Bar", Category: "Benches & Racks", Description: "Wall-mounted, doorway, or rack-mounted overhead pull-up bar.", CreatedAt: now, UpdatedAt: now},
			{ID: toStableUUID("eqcat-squat-rack"), Scope: "global", Name: "Squat Rack", Category: "Benches & Racks", Description: "Power rack, half rack, or squat stand with safety pins/arms.", CreatedAt: now, UpdatedAt: now},
			{ID: toStableUUID("eqcat-resistance-bands"), Scope: "global", Name: "Resistance Bands", Category: "Accessories", Description: "Loop, mini, or handle elastic resistance bands for mobility and progressive resistance.", CreatedAt: now, UpdatedAt: now},
		}
		for i := range genericEquip {
			item := genericEquip[i]
			s.equipmentCatalog[item.ID] = &item
		}
	}

	return true
}

// persistMiddleware wraps all /api/fitness/* HTTP routes when DB != nil:
//   - Syncs newly logged-in auth.users rows before serving Admin/Trainer/Summary directory endpoints.
//   - Buffers mutating responses (POST/PUT/PATCH/DELETE) and atomically flushes all 22 fitness.*
//     tables to Postgres BEFORE returning the response to the caller.
func (s *Service) persistMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.deps.DB == nil {
			next.ServeHTTP(w, r)
			return
		}

		// Ensure newly logged-in auth.users rows are hydrated into fitness.profiles before
		// directory, admin, or coaching summary requests run.
		switch {
		case r.URL.Path == "/api/fitness/admin/overview",
			r.URL.Path == "/api/fitness/admin/accounts",
			strings.HasPrefix(r.URL.Path, "/api/fitness/admin/accounts/"),
			r.URL.Path == "/api/fitness/clients",
			r.URL.Path == "/api/fitness/summary",
			r.URL.Path == "/api/fitness/worklist":
			if err := s.syncAuthUsersFromDB(r.Context()); err != nil {
				s.deps.Logger.Error("fitness.persistence.auth_sync_failed", "path", r.URL.Path, "err", err)
			}
		}

		isMutating := r.Method == http.MethodPost ||
			r.Method == http.MethodPut ||
			r.Method == http.MethodPatch ||
			r.Method == http.MethodDelete

		if !isMutating {
			next.ServeHTTP(w, r)
			return
		}

		rec := newResponseBuffer()
		next.ServeHTTP(rec, r)

		if rec.status >= 200 && rec.status < 400 {
			if err := s.flushAllToDB(r.Context()); err != nil {
				s.deps.Logger.Error("fitness.persistence.flush_failed", "method", r.Method, "path", r.URL.Path, "err", err)
				http.Error(w, "failed to persist fitness data", http.StatusInternalServerError)
				return
			}
		}

		copyHeaders(w.Header(), rec.header)
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
	})
}

// syncAuthUserRoleToDB persists role and display_name changes from Fitness Admin (or invite rekey)
// back to auth.users while strictly honoring the auth.users.role contract ('admin' | 'member').
// Granular Fitness RBAC roles ('admin', 'trainer', 'client', 'support') persist in fitness.profiles.role.
func (s *Service) syncAuthUserRoleToDB(ctx context.Context, userID, email, role, displayName string) error {
	if s.deps.DB == nil {
		return nil
	}
	authRole := authRoleFromFitnessRole(role)
	userID = strings.TrimSpace(userID)
	email = strings.ToLower(strings.TrimSpace(email))
	displayName = strings.TrimSpace(displayName)

	s.dbMu.Lock()
	defer s.dbMu.Unlock()

	_, err := s.deps.DB.Exec(ctx, `
		UPDATE auth.users
		SET role = $1,
		    display_name = CASE WHEN $2 <> '' THEN $2 ELSE display_name END,
		    updated_at = now()
		WHERE id::text = $3 OR ($4 <> '' AND lower(email) = $4)
	`, authRole, displayName, userID, email)
	return err
}

type authUserRow struct {
	ID          string
	Email       string
	DisplayName string
	Role        string
	UpdatedAt   time.Time
}

type authRoleSyncOp struct {
	UserID      string
	Email       string
	Role        string
	DisplayName string
}

// syncAuthUsersFromDB reads every active row from auth.users and ensures a matching,
// role-synced Profile exists in s.profiles (rekeying any pre-provisioned email matches).
func (s *Service) syncAuthUsersFromDB(ctx context.Context) error {
	if s.deps.DB == nil {
		return nil
	}

	rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, email, display_name, role, updated_at
		FROM auth.users
		WHERE active = TRUE
		ORDER BY created_at ASC
	`)
	if err != nil {
		return fmt.Errorf("query auth.users: %w", err)
	}
	defer rows.Close()

	var authUsers []authUserRow
	for rows.Next() {
		var au authUserRow
		if err := rows.Scan(&au.ID, &au.Email, &au.DisplayName, &au.Role, &au.UpdatedAt); err != nil {
			return fmt.Errorf("scan auth.users: %w", err)
		}
		authUsers = append(authUsers, au)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate auth.users: %w", err)
	}

	changed := false
	var roleSyncOps []authRoleSyncOp

	s.mu.Lock()
	for _, au := range authUsers {
		lowerEmail := strings.ToLower(strings.TrimSpace(au.Email))
		name := strings.TrimSpace(au.DisplayName)
		if name == "" {
			name = lowerEmail
		}

		if existing, ok := s.profiles[au.ID]; ok {
			if existing.Email == "" && lowerEmail != "" {
				existing.Email = lowerEmail
				changed = true
			}
			if existing.DisplayName == "" && name != "" {
				existing.DisplayName = name
				changed = true
			}
			if isBootstrapAdminEmail(lowerEmail) && existing.Role != RoleAdmin {
				existing.Role = RoleAdmin
				existing.Unlinked = false
				existing.TrainerID = ""
				existing.StatusBadge = "Available"
				existing.UpdatedAt = time.Now().UTC()
				changed = true
				roleSyncOps = append(roleSyncOps, authRoleSyncOp{
					UserID:      existing.UserID,
					Email:       existing.Email,
					Role:        existing.Role,
					DisplayName: existing.DisplayName,
				})
			}
			continue
		}

		// Rekey a pre-provisioned profile matching this auth.users email if one exists.
		var rekeyed bool
		for oldID, existing := range s.profiles {
			if oldID != au.ID && isPreProvisionedID(oldID) && lowerEmail != "" && strings.ToLower(strings.TrimSpace(existing.Email)) == lowerEmail {
				s.rekeyInvitedClientLocked(oldID, &auth.User{
					ID:          au.ID,
					Email:       lowerEmail,
					DisplayName: name,
					Role:        au.Role,
				}, existing)
				if isBootstrapAdminEmail(lowerEmail) && existing.Role != RoleAdmin {
					existing.Role = RoleAdmin
					existing.Unlinked = false
					existing.TrainerID = ""
				}
				changed = true
				rekeyed = true
				if strings.ToLower(strings.TrimSpace(au.Role)) != authRoleFromFitnessRole(existing.Role) {
					roleSyncOps = append(roleSyncOps, authRoleSyncOp{
						UserID:      existing.UserID,
						Email:       existing.Email,
						Role:        existing.Role,
						DisplayName: existing.DisplayName,
					})
				}
				break
			}
		}
		if rekeyed {
			continue
		}

		role := fitnessRoleFromAuthRole(au.Role, lowerEmail)
		statusBadge := "On Track"
		unlinked := false
		switch role {
		case RoleClient:
			unlinked = true
		case RoleAdmin, RoleTrainer:
			statusBadge = "Available"
		case RoleSupport:
			statusBadge = "Support"
		}

		p := &Profile{
			UserID:            au.ID,
			Email:             lowerEmail,
			DisplayName:       name,
			Role:              role,
			Unlinked:          unlinked,
			StatusBadge:       statusBadge,
			AvailableForCalls: role != RoleSupport,
			PreferredChannels: []string{"app", "email", "sms"},
			UpdatedAt:         nonZeroTime(au.UpdatedAt, time.Now().UTC()),
		}
		s.profiles[au.ID] = p
		changed = true

		if strings.ToLower(strings.TrimSpace(au.Role)) != authRoleFromFitnessRole(role) {
			roleSyncOps = append(roleSyncOps, authRoleSyncOp{
				UserID:      p.UserID,
				Email:       p.Email,
				Role:        p.Role,
				DisplayName: p.DisplayName,
			})
		}
	}
	s.mu.Unlock()

	if changed {
		if err := s.flushAllToDB(ctx); err != nil {
			return fmt.Errorf("flush hydrated auth users: %w", err)
		}
	}
	for _, op := range roleSyncOps {
		if err := s.syncAuthUserRoleToDB(ctx, op.UserID, op.Email, op.Role, op.DisplayName); err != nil {
			s.deps.Logger.Error("fitness.persistence.auth_role_reconcile_failed", "user_id", op.UserID, "err", err)
		}
	}
	return nil
}

// hydrateFromDB loads all 22 fitness.* tables from Postgres into memory on startup,
// then hydrates and reconciles active auth.users rows into fitness.profiles.
func (s *Service) hydrateFromDB(ctx context.Context) error {
	if s.deps.DB == nil {
		return nil
	}

	profiles := make(map[string]*Profile)
	groups := make(map[string]*ClientGroup)
	loginHistory := make(map[string][]*LoginHistoryEntry)
	trainerNotes := make(map[string][]*TrainerClientNote)
	messageThreads := make(map[string]*MessageThread)
	messages := make(map[string][]*Message)
	scheduledMessages := make(map[string]*ScheduledMessage)
	programs := make(map[string]*Program)
	programEntries := make(map[string][]*ProgramEntry)
	programWorkoutGroups := make(map[string][]*ProgramWorkoutGroup)
	programRecurringSchedules := make(map[string][]*ProgramRecurringSchedule)
	programHistory := make(map[string][]*ProgramHistoryEvent)
	sessions := make(map[string]*ScheduledSession)
	sessionLogs := make(map[string][]*SessionWorkoutLog)
	workouts := make(map[string]*Workout)
	equipment := make(map[string]*EquipmentItem)
	equipmentCatalog := make(map[string]*EquipmentCatalogItem)
	equipmentIntake := make(map[string]*EquipmentIntakeItem)
	formChecks := make(map[string]*FormCheck)
	reminders := make(map[string]*Reminder)

	// 1. fitness.profiles
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT user_id, email, display_name, role, phone_number, trainer_id,
		       available_for_calls, ai_auto_reply, preferred_channels, goals, notes,
		       status_badge, status_note, shared_with_trainer_ids,
		       address, avatar_asset_id, preferred_gym_name, preferred_gym_address,
		       preferred_gym_lat, preferred_gym_lng,
		       opt_out_email, opt_out_sms, opt_out_chat,
		       chat_mirror_email, chat_mirror_sms, unlinked,
		       invited_by_trainer_id, payment_summary,
		       health_concerns, health_disclaimer_accepted_at,
		       gym_type, gym_notes, gym_media_json, onboarding_completed_at,
		       updated_at
		FROM fitness.profiles
	`); err != nil {
		return fmt.Errorf("hydrate fitness.profiles: %w", err)
	} else {
		for rows.Next() {
			p := &Profile{}
			var gymMediaJSON []byte
			if err := rows.Scan(
				&p.UserID, &p.Email, &p.DisplayName, &p.Role, &p.PhoneNumber, &p.TrainerID,
				&p.AvailableForCalls, &p.AIAutoReply, &p.PreferredChannels, &p.Goals, &p.Notes,
				&p.StatusBadge, &p.StatusNote, &p.SharedWithTrainerIDs,
				&p.Address, &p.AvatarAssetID, &p.PreferredGymName, &p.PreferredGymAddress,
				&p.PreferredGymLat, &p.PreferredGymLng,
				&p.OptOutEmail, &p.OptOutSMS, &p.OptOutChat,
				&p.ChatMirrorEmail, &p.ChatMirrorSMS, &p.Unlinked,
				&p.InvitedByTrainerID, &p.PaymentSummary,
				&p.HealthConcerns, &p.HealthDisclaimerAcceptedAt,
				&p.GymType, &p.GymNotes, &gymMediaJSON, &p.OnboardingCompletedAt,
				&p.UpdatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.profiles: %w", err)
			}
			if len(gymMediaJSON) > 0 {
				_ = json.Unmarshal(gymMediaJSON, &p.GymMedia)
			}
			profiles[p.UserID] = p
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.profiles: %w", err)
		}
		rows.Close()
	}

	// 2. fitness.login_history
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, user_id, provider, ip_address, user_agent, location, logged_in_at
		FROM fitness.login_history
		ORDER BY logged_in_at DESC
	`); err != nil {
		return fmt.Errorf("hydrate fitness.login_history: %w", err)
	} else {
		for rows.Next() {
			e := &LoginHistoryEntry{}
			if err := rows.Scan(&e.ID, &e.UserID, &e.Provider, &e.IPAddress, &e.UserAgent, &e.Location, &e.LoggedInAt); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.login_history: %w", err)
			}
			if len(loginHistory[e.UserID]) < 25 {
				loginHistory[e.UserID] = append(loginHistory[e.UserID], e)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.login_history: %w", err)
		}
		rows.Close()
	}

	// 3. fitness.trainer_client_notes
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, client_id, trainer_id, author_name, body, pinned, created_at, updated_at
		FROM fitness.trainer_client_notes
		ORDER BY pinned DESC, updated_at DESC
	`); err != nil {
		return fmt.Errorf("hydrate fitness.trainer_client_notes: %w", err)
	} else {
		for rows.Next() {
			n := &TrainerClientNote{}
			if err := rows.Scan(&n.ID, &n.ClientID, &n.TrainerID, &n.AuthorName, &n.Body, &n.Pinned, &n.CreatedAt, &n.UpdatedAt); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.trainer_client_notes: %w", err)
			}
			trainerNotes[n.ClientID] = append(trainerNotes[n.ClientID], n)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.trainer_client_notes: %w", err)
		}
		rows.Close()
	}

	// 4. fitness.client_groups & 5. fitness.client_group_members
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, trainer_id, name, description, kind, gym_name, created_at, updated_at
		FROM fitness.client_groups
	`); err != nil {
		return fmt.Errorf("hydrate fitness.client_groups: %w", err)
	} else {
		for rows.Next() {
			g := &ClientGroup{ClientIDs: []string{}}
			if err := rows.Scan(&g.ID, &g.TrainerID, &g.Name, &g.Description, &g.Kind, &g.GymName, &g.CreatedAt, &g.UpdatedAt); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.client_groups: %w", err)
			}
			groups[g.ID] = g
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.client_groups: %w", err)
		}
		rows.Close()
	}
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT group_id::text, client_id
		FROM fitness.client_group_members
		ORDER BY added_at ASC, client_id ASC
	`); err != nil {
		return fmt.Errorf("hydrate fitness.client_group_members: %w", err)
	} else {
		for rows.Next() {
			var gid, cid string
			if err := rows.Scan(&gid, &cid); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.client_group_members: %w", err)
			}
			if g, ok := groups[gid]; ok && !slices.Contains(g.ClientIDs, cid) {
				g.ClientIDs = append(g.ClientIDs, cid)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.client_group_members: %w", err)
		}
		rows.Close()
	}

	// 6. fitness.workouts & 7. fitness.workout_assignments
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, trainer_id, title, description, category, difficulty,
		       coaching_cues, required_equipment, video_asset_id, thumbnail_asset_id,
		       edit_project_json, created_at,
		       visibility, default_sets, default_reps, default_weight, weight_unit,
		       photo_asset_ids, audio_asset_id, assign_all_clients,
		       assigned_client_ids, assigned_group_ids, archived
		FROM fitness.workouts
	`); err != nil {
		return fmt.Errorf("hydrate fitness.workouts: %w", err)
	} else {
		for rows.Next() {
			w := &Workout{}
			var editProj []byte
			if err := rows.Scan(
				&w.ID, &w.TrainerID, &w.Title, &w.Description, &w.Category, &w.Difficulty,
				&w.CoachingCues, &w.RequiredEquipment, &w.VideoAssetID, &w.ThumbnailAssetID,
				&editProj, &w.CreatedAt,
				&w.Visibility, &w.DefaultSets, &w.DefaultReps, &w.DefaultWeight, &w.WeightUnit,
				&w.PhotoAssetIDs, &w.AudioAssetID, &w.AssignAllClients,
				&w.AssignedClientIDs, &w.AssignedGroupIDs, &w.Archived,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.workouts: %w", err)
			}
			if len(editProj) > 0 && string(editProj) != "{}" {
				var m map[string]any
				if json.Unmarshal(editProj, &m) == nil && len(m) > 0 {
					w.EditProjectJSON = m
				}
			}
			workouts[w.ID] = w
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.workouts: %w", err)
		}
		rows.Close()
	}
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT workout_id::text, target_kind, target_id
		FROM fitness.workout_assignments
	`); err != nil {
		return fmt.Errorf("hydrate fitness.workout_assignments: %w", err)
	} else {
		for rows.Next() {
			var wid, kind, tid string
			if err := rows.Scan(&wid, &kind, &tid); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.workout_assignments: %w", err)
			}
			if w, ok := workouts[wid]; ok {
				switch kind {
				case "all":
					w.AssignAllClients = true
				case "client":
					if tid != "" && !slices.Contains(w.AssignedClientIDs, tid) {
						w.AssignedClientIDs = append(w.AssignedClientIDs, tid)
					}
				case "group":
					if tid != "" && !slices.Contains(w.AssignedGroupIDs, tid) {
						w.AssignedGroupIDs = append(w.AssignedGroupIDs, tid)
					}
				}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.workout_assignments: %w", err)
		}
		rows.Close()
	}

	// 8. fitness.equipment_catalog
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, scope, COALESCE(parent_global_id::text, ''), trainer_id,
		       name, category, description, brand_variations, photo_asset_ids,
		       trainer_comments, created_at, updated_at
		FROM fitness.equipment_catalog
	`); err != nil {
		return fmt.Errorf("hydrate fitness.equipment_catalog: %w", err)
	} else {
		for rows.Next() {
			item := &EquipmentCatalogItem{}
			var brandVars, comments []byte
			if err := rows.Scan(
				&item.ID, &item.Scope, &item.ParentGlobalID, &item.TrainerID,
				&item.Name, &item.Category, &item.Description, &brandVars,
				&item.PhotoAssetIDs, &comments, &item.CreatedAt, &item.UpdatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.equipment_catalog: %w", err)
			}
			if len(brandVars) > 0 {
				_ = json.Unmarshal(brandVars, &item.BrandVariations)
			}
			if len(comments) > 0 {
				_ = json.Unmarshal(comments, &item.TrainerComments)
			}
			equipmentCatalog[item.ID] = item
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.equipment_catalog: %w", err)
		}
		rows.Close()
	}

	// 9. fitness.client_equipment
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, client_id, catalog_id, name, category, details,
		       photo_asset_id, detected_by_ai, confirmed, created_at
		FROM fitness.client_equipment
	`); err != nil {
		return fmt.Errorf("hydrate fitness.client_equipment: %w", err)
	} else {
		for rows.Next() {
			eq := &EquipmentItem{}
			if err := rows.Scan(
				&eq.ID, &eq.ClientID, &eq.CatalogID, &eq.Name, &eq.Category, &eq.Details,
				&eq.PhotoAssetID, &eq.DetectedByAI, &eq.Confirmed, &eq.CreatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.client_equipment: %w", err)
			}
			equipment[eq.ID] = eq
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.client_equipment: %w", err)
		}
		rows.Close()
	}

	// 10. fitness.equipment_intake_queue
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, client_id, trainer_id, media_asset_ids, client_notes,
		       ai_suggested_name, ai_suggested_category, ai_suggested_details,
		       COALESCE(matched_equipment_id::text, ''), confidence, status,
		       reviewer_notes, created_at, reviewed_at
		FROM fitness.equipment_intake_queue
	`); err != nil {
		return fmt.Errorf("hydrate fitness.equipment_intake_queue: %w", err)
	} else {
		for rows.Next() {
			sub := &EquipmentIntakeItem{}
			if err := rows.Scan(
				&sub.ID, &sub.ClientID, &sub.TrainerID, &sub.MediaAssetIDs, &sub.ClientNotes,
				&sub.AISuggestedName, &sub.AISuggestedCategory, &sub.AISuggestedDetails,
				&sub.MatchedEquipmentID, &sub.Confidence, &sub.Status,
				&sub.ReviewerNotes, &sub.CreatedAt, &sub.ReviewedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.equipment_intake_queue: %w", err)
			}
			equipmentIntake[sub.ID] = sub
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.equipment_intake_queue: %w", err)
		}
		rows.Close()
	}

	// 11. fitness.programs
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, trainer_id, client_id, name, goal, weeks, active, created_at,
		       statement, recurrence_rule, needs_plan_update, updated_at,
		       last_reviewed_at, review_interval_days, schedule_workouts
		FROM fitness.programs
	`); err != nil {
		return fmt.Errorf("hydrate fitness.programs: %w", err)
	} else {
		for rows.Next() {
			p := &Program{}
			var recJSON, schedWktsJSON []byte
			if err := rows.Scan(
				&p.ID, &p.TrainerID, &p.ClientID, &p.Name, &p.Goal, &p.Weeks, &p.Active, &p.CreatedAt,
				&p.Statement, &recJSON, &p.NeedsPlanUpdate, &p.UpdatedAt,
				&p.LastReviewedAt, &p.ReviewIntervalDays, &schedWktsJSON,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.programs: %w", err)
			}
			p.RecurrenceRule = unmarshalRecurrenceRule(recJSON)
			if len(schedWktsJSON) > 0 {
				_ = json.Unmarshal(schedWktsJSON, &p.ScheduleWorkouts)
			}
			programs[p.ID] = p
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.programs: %w", err)
		}
		rows.Close()
	}

	// 12. fitness.program_entries
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, COALESCE(program_id::text, ''), client_id, trainer_id,
		       entry_type, author_id, author_name, title, body, recurrence_rule, created_at
		FROM fitness.program_entries
		ORDER BY created_at DESC
	`); err != nil {
		return fmt.Errorf("hydrate fitness.program_entries: %w", err)
	} else {
		for rows.Next() {
			e := &ProgramEntry{}
			var recJSON []byte
			if err := rows.Scan(
				&e.ID, &e.ProgramID, &e.ClientID, &e.TrainerID,
				&e.EntryType, &e.AuthorID, &e.AuthorName, &e.Title, &e.Body, &recJSON, &e.CreatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.program_entries: %w", err)
			}
			e.RecurrenceRule = unmarshalRecurrenceRule(recJSON)
			programEntries[e.ClientID] = append(programEntries[e.ClientID], e)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.program_entries: %w", err)
		}
		rows.Close()
	}

	// 13. fitness.program_workout_groups
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id, program_id::text, name, description, sort_order, workouts_json, created_at, updated_at
		FROM fitness.program_workout_groups
		ORDER BY sort_order ASC, created_at ASC
	`); err != nil {
		return fmt.Errorf("hydrate fitness.program_workout_groups: %w", err)
	} else {
		for rows.Next() {
			g := &ProgramWorkoutGroup{}
			var wktsJSON []byte
			if err := rows.Scan(&g.ID, &g.ProgramID, &g.Name, &g.Description, &g.SortOrder, &wktsJSON, &g.CreatedAt, &g.UpdatedAt); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.program_workout_groups: %w", err)
			}
			if len(wktsJSON) > 0 {
				_ = json.Unmarshal(wktsJSON, &g.Workouts)
			}
			programWorkoutGroups[g.ProgramID] = append(programWorkoutGroups[g.ProgramID], g)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.program_workout_groups: %w", err)
		}
		rows.Close()
	}

	// 14. fitness.program_recurring_schedules
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id, program_id::text, group_id, group_name, name, workout_item_ids,
		       days_of_week, start_time, duration_minutes, interval_weeks, start_week,
		       TO_CHAR(start_date, 'YYYY-MM-DD'), COALESCE(TO_CHAR(end_date, 'YYYY-MM-DD'), ''),
		       weeks, active, created_at, updated_at
		FROM fitness.program_recurring_schedules
		WHERE deleted_at IS NULL
		ORDER BY created_at ASC
	`); err != nil {
		return fmt.Errorf("hydrate fitness.program_recurring_schedules: %w", err)
	} else {
		for rows.Next() {
			rs := &ProgramRecurringSchedule{}
			var itemIDsJSON, daysJSON []byte
			if err := rows.Scan(
				&rs.ID, &rs.ProgramID, &rs.GroupID, &rs.GroupName, &rs.Name, &itemIDsJSON,
				&daysJSON, &rs.StartTime, &rs.DurationMinutes, &rs.IntervalWeeks, &rs.StartWeek,
				&rs.StartDate, &rs.EndDate, &rs.Weeks, &rs.Active, &rs.CreatedAt, &rs.UpdatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.program_recurring_schedules: %w", err)
			}
			if len(itemIDsJSON) > 0 {
				_ = json.Unmarshal(itemIDsJSON, &rs.WorkoutItemIDs)
			}
			if len(daysJSON) > 0 {
				_ = json.Unmarshal(daysJSON, &rs.DaysOfWeek)
			}
			programRecurringSchedules[rs.ProgramID] = append(programRecurringSchedules[rs.ProgramID], rs)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.program_recurring_schedules: %w", err)
		}
		rows.Close()
	}

	// 15. fitness.program_history_events
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id, program_id::text, client_id, actor_id, actor_name,
		       event_type, summary, details_json, created_at
		FROM fitness.program_history_events
		ORDER BY created_at DESC
	`); err != nil {
		return fmt.Errorf("hydrate fitness.program_history_events: %w", err)
	} else {
		for rows.Next() {
			ev := &ProgramHistoryEvent{}
			var detailsJSON []byte
			if err := rows.Scan(
				&ev.ID, &ev.ProgramID, &ev.ClientID, &ev.ActorID, &ev.ActorName,
				&ev.EventType, &ev.Summary, &detailsJSON, &ev.CreatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.program_history_events: %w", err)
			}
			if len(detailsJSON) > 0 && string(detailsJSON) != "{}" {
				var m map[string]any
				if json.Unmarshal(detailsJSON, &m) == nil && len(m) > 0 {
					ev.Details = m
				}
			}
			programHistory[ev.ProgramID] = append(programHistory[ev.ProgramID], ev)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.program_history_events: %w", err)
		}
		rows.Close()
	}

	// 16. fitness.scheduled_sessions
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, COALESCE(program_id::text, ''), recurring_schedule_id, workout_group_id,
		       client_id, trainer_id, COALESCE(workout_id::text, ''), workout_title,
		       TO_CHAR(scheduled_date, 'YYYY-MM-DD'), start_time, duration_minutes, status,
		       training_mode, in_person, conducted_by_trainer_id, conducted_by_trainer_name, in_person_started_at,
		       trainer_reviewed, trainer_reviewed_at, trainer_reviewed_by_id, trainer_reviewed_by_name,
		       is_self_scheduled, ai_generated, focus_text, focus_video_asset_id, focus_audio_asset_id,
		       primary_workouts, optional_workouts, sets_reps, notes, completed, completed_at,
		       checked_in_at, checkin_lat, checkin_lng, checkin_distance_m, checkin_verified,
		       canceled_reason, form_check_media_ids, created_at, updated_at
		FROM fitness.scheduled_sessions
	`); err != nil {
		return fmt.Errorf("hydrate fitness.scheduled_sessions: %w", err)
	} else {
		for rows.Next() {
			ses := &ScheduledSession{}
			var primaryJSON, optionalJSON []byte
			if err := rows.Scan(
				&ses.ID, &ses.ProgramID, &ses.RecurringScheduleID, &ses.WorkoutGroupID,
				&ses.ClientID, &ses.TrainerID, &ses.WorkoutID, &ses.WorkoutTitle,
				&ses.ScheduledDate, &ses.StartTime, &ses.DurationMinutes, &ses.Status,
				&ses.TrainingMode, &ses.InPerson, &ses.ConductedByTrainerID, &ses.ConductedByTrainerName, &ses.InPersonStartedAt,
				&ses.TrainerReviewed, &ses.TrainerReviewedAt, &ses.TrainerReviewedByID, &ses.TrainerReviewedByName,
				&ses.IsSelfScheduled, &ses.AIGenerated, &ses.FocusText, &ses.FocusVideoAssetID, &ses.FocusAudioAssetID,
				&primaryJSON, &optionalJSON, &ses.SetsReps, &ses.Notes, &ses.Completed, &ses.CompletedAt,
				&ses.CheckedInAt, &ses.CheckInLat, &ses.CheckInLng, &ses.CheckInDistanceM, &ses.CheckInVerified,
				&ses.CanceledReason, &ses.FormCheckMediaIDs, &ses.CreatedAt, &ses.UpdatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.scheduled_sessions: %w", err)
			}
			if len(primaryJSON) > 0 {
				_ = json.Unmarshal(primaryJSON, &ses.PrimaryWorkouts)
			}
			if len(optionalJSON) > 0 {
				_ = json.Unmarshal(optionalJSON, &ses.OptionalWorkouts)
			}
			sessions[ses.ID] = ses
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.scheduled_sessions: %w", err)
		}
		rows.Close()
	}

	// 17. fitness.session_workout_logs
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, COALESCE(session_id::text, ''), client_id, workout_id, workout_title,
		       is_optional, target_sets, target_reps, target_weight,
		       recorded_sets, recorded_reps, recorded_weight, unit,
		       used_prior_numbers, completed, skipped, skip_reason,
		       logged_by_user_id, logged_by_role, added_by_role, added_by_user_id,
		       notes, recorded_at
		FROM fitness.session_workout_logs
		ORDER BY recorded_at ASC
	`); err != nil {
		return fmt.Errorf("hydrate fitness.session_workout_logs: %w", err)
	} else {
		for rows.Next() {
			lg := &SessionWorkoutLog{}
			if err := rows.Scan(
				&lg.ID, &lg.SessionID, &lg.ClientID, &lg.WorkoutID, &lg.WorkoutTitle,
				&lg.IsOptional, &lg.TargetSets, &lg.TargetReps, &lg.TargetWeight,
				&lg.RecordedSets, &lg.RecordedReps, &lg.RecordedWeight, &lg.Unit,
				&lg.UsedPriorNumbers, &lg.Completed, &lg.Skipped, &lg.SkipReason,
				&lg.LoggedByUserID, &lg.LoggedByRole, &lg.AddedByRole, &lg.AddedByUserID,
				&lg.Notes, &lg.RecordedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.session_workout_logs: %w", err)
			}
			sessionLogs[lg.SessionID] = append(sessionLogs[lg.SessionID], lg)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.session_workout_logs: %w", err)
		}
		rows.Close()
	}

	// 18. fitness.message_threads
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, trainer_id, client_id, channel, subject, priority,
		       session_id, replied_via_chat, last_message_at, created_at
		FROM fitness.message_threads
	`); err != nil {
		return fmt.Errorf("hydrate fitness.message_threads: %w", err)
	} else {
		for rows.Next() {
			th := &MessageThread{}
			if err := rows.Scan(
				&th.ID, &th.TrainerID, &th.ClientID, &th.Channel, &th.Subject, &th.Priority,
				&th.SessionID, &th.RepliedViaChat, &th.LastMessageAt, &th.CreatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.message_threads: %w", err)
			}
			messageThreads[th.ID] = th
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.message_threads: %w", err)
		}
		rows.Close()
	}

	// 19. fitness.messages
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, thread_id::text, client_id, trainer_id, sender_id, sender_name,
		       sender_role, channel, body, reply_context, in_workout_session_id,
		       priority, mirrored_channels, external_message_id, created_at
		FROM fitness.messages
		ORDER BY created_at ASC
	`); err != nil {
		return fmt.Errorf("hydrate fitness.messages: %w", err)
	} else {
		for rows.Next() {
			m := &Message{}
			if err := rows.Scan(
				&m.ID, &m.ThreadID, &m.ClientID, &m.TrainerID, &m.SenderID, &m.SenderName,
				&m.SenderRole, &m.Channel, &m.Body, &m.ReplyContext, &m.InWorkoutSessionID,
				&m.Priority, &m.MirroredChannels, &m.ExternalMessageID, &m.CreatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.messages: %w", err)
			}
			messages[m.ThreadID] = append(messages[m.ThreadID], m)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.messages: %w", err)
		}
		rows.Close()
	}

	// 20. fitness.scheduled_messages
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, trainer_id, target_scope, target_group_id, target_client_ids,
		       channels, subject, body, trigger_kind, send_at, relative_offset_minutes,
		       active, last_dispatched_at, created_at
		FROM fitness.scheduled_messages
	`); err != nil {
		return fmt.Errorf("hydrate fitness.scheduled_messages: %w", err)
	} else {
		for rows.Next() {
			sm := &ScheduledMessage{}
			if err := rows.Scan(
				&sm.ID, &sm.TrainerID, &sm.TargetScope, &sm.TargetGroupID, &sm.TargetClientIDs,
				&sm.Channels, &sm.Subject, &sm.Body, &sm.TriggerKind, &sm.SendAt, &sm.RelativeOffsetMinutes,
				&sm.Active, &sm.LastDispatchedAt, &sm.CreatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.scheduled_messages: %w", err)
			}
			scheduledMessages[sm.ID] = sm
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.scheduled_messages: %w", err)
		}
		rows.Close()
	}

	// 21. fitness.form_checks
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, client_id, trainer_id, workout_id, workout_title, session_id,
		       media_asset_id, client_notes, ai_evaluation, trainer_feedback,
		       status, created_at, reviewed_at
		FROM fitness.form_checks
	`); err != nil {
		return fmt.Errorf("hydrate fitness.form_checks: %w", err)
	} else {
		for rows.Next() {
			fc := &FormCheck{}
			if err := rows.Scan(
				&fc.ID, &fc.ClientID, &fc.TrainerID, &fc.WorkoutID, &fc.WorkoutTitle, &fc.SessionID,
				&fc.MediaAssetID, &fc.ClientNotes, &fc.AIEvaluation, &fc.TrainerFeedback,
				&fc.Status, &fc.CreatedAt, &fc.ReviewedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.form_checks: %w", err)
			}
			formChecks[fc.ID] = fc
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.form_checks: %w", err)
		}
		rows.Close()
	}

	// 22. fitness.reminders
	if rows, err := s.deps.DB.Query(ctx, `
		SELECT id::text, trainer_id, client_id, kind, title, message,
		       schedule_time, days_of_week, channels, active, last_sent_at, created_at
		FROM fitness.reminders
	`); err != nil {
		return fmt.Errorf("hydrate fitness.reminders: %w", err)
	} else {
		for rows.Next() {
			rem := &Reminder{}
			if err := rows.Scan(
				&rem.ID, &rem.TrainerID, &rem.ClientID, &rem.Kind, &rem.Title, &rem.Message,
				&rem.ScheduleTime, &rem.DaysOfWeek, &rem.Channels, &rem.Active, &rem.LastSentAt, &rem.CreatedAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan fitness.reminders: %w", err)
			}
			reminders[rem.ID] = rem
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate fitness.reminders: %w", err)
		}
		rows.Close()
	}

	s.mu.Lock()
	s.profiles = profiles
	s.groups = groups
	s.loginHistory = loginHistory
	s.trainerNotes = trainerNotes
	s.messageThreads = messageThreads
	s.messages = messages
	s.scheduledMessages = scheduledMessages
	s.programs = programs
	s.programEntries = programEntries
	s.programWorkoutGroups = programWorkoutGroups
	s.programRecurringSchedules = programRecurringSchedules
	s.programHistory = programHistory
	s.sessions = sessions
	s.sessionLogs = sessionLogs
	s.workouts = workouts
	s.equipment = equipment
	s.equipmentCatalog = equipmentCatalog
	s.equipmentIntake = equipmentIntake
	s.formCheck = formChecks
	s.reminders = reminders
	s.mu.Unlock()

	if err := s.syncAuthUsersFromDB(ctx); err != nil {
		return fmt.Errorf("sync auth.users on startup: %w", err)
	}
	return nil
}

type domainSnapshot struct {
	profiles                  []Profile
	loginHistory              []LoginHistoryEntry
	trainerNotes              []TrainerClientNote
	groups                    []ClientGroup
	workouts                  []Workout
	equipmentCatalog          []EquipmentCatalogItem
	equipment                 []EquipmentItem
	equipmentIntake           []EquipmentIntakeItem
	programs                  []Program
	programEntries            []ProgramEntry
	programWorkoutGroups      []ProgramWorkoutGroup
	programRecurringSchedules []ProgramRecurringSchedule
	programHistory            []ProgramHistoryEvent
	sessions                  []ScheduledSession
	sessionLogs               []SessionWorkoutLog
	messageThreads            []MessageThread
	messages                  []Message
	scheduledMessages         []ScheduledMessage
	formChecks                []FormCheck
	reminders                 []Reminder
}

func (s *Service) takeSnapshot() domainSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var snap domainSnapshot

	for _, p := range s.profiles {
		snap.profiles = append(snap.profiles, *cloneProfile(p))
	}
	for _, list := range s.loginHistory {
		for _, e := range list {
			snap.loginHistory = append(snap.loginHistory, *e)
		}
	}
	for _, list := range s.trainerNotes {
		for _, n := range list {
			snap.trainerNotes = append(snap.trainerNotes, *n)
		}
	}
	for _, g := range s.groups {
		cp := *g
		cp.ClientIDs = append([]string(nil), g.ClientIDs...)
		snap.groups = append(snap.groups, cp)
	}
	for _, w := range s.workouts {
		cp := *w
		cp.CoachingCues = append([]string(nil), w.CoachingCues...)
		cp.RequiredEquipment = append([]string(nil), w.RequiredEquipment...)
		cp.PhotoAssetIDs = append([]string(nil), w.PhotoAssetIDs...)
		cp.AssignedClientIDs = append([]string(nil), w.AssignedClientIDs...)
		cp.AssignedGroupIDs = append([]string(nil), w.AssignedGroupIDs...)
		snap.workouts = append(snap.workouts, cp)
	}
	for _, item := range s.equipmentCatalog {
		cp := *item
		cp.BrandVariations = append([]EquipmentBrandVariation(nil), item.BrandVariations...)
		cp.PhotoAssetIDs = append([]string(nil), item.PhotoAssetIDs...)
		cp.TrainerComments = append([]EquipmentComment(nil), item.TrainerComments...)
		snap.equipmentCatalog = append(snap.equipmentCatalog, cp)
	}
	for _, eq := range s.equipment {
		snap.equipment = append(snap.equipment, *eq)
	}
	for _, sub := range s.equipmentIntake {
		cp := *sub
		cp.MediaAssetIDs = append([]string(nil), sub.MediaAssetIDs...)
		snap.equipmentIntake = append(snap.equipmentIntake, cp)
	}
	for _, p := range s.programs {
		cp := *p
		cp.ScheduleWorkouts = append([]ProgramScheduledWorkout(nil), p.ScheduleWorkouts...)
		snap.programs = append(snap.programs, cp)
	}
	for _, list := range s.programEntries {
		for _, e := range list {
			snap.programEntries = append(snap.programEntries, *e)
		}
	}
	for _, list := range s.programWorkoutGroups {
		for _, g := range list {
			cp := *g
			cp.Workouts = append([]ProgramGroupWorkout(nil), g.Workouts...)
			snap.programWorkoutGroups = append(snap.programWorkoutGroups, cp)
		}
	}
	for _, list := range s.programRecurringSchedules {
		for _, rs := range list {
			cp := *rs
			cp.WorkoutItemIDs = append([]string(nil), rs.WorkoutItemIDs...)
			cp.DaysOfWeek = append([]string(nil), rs.DaysOfWeek...)
			snap.programRecurringSchedules = append(snap.programRecurringSchedules, cp)
		}
	}
	for _, list := range s.programHistory {
		for _, ev := range list {
			snap.programHistory = append(snap.programHistory, *ev)
		}
	}
	for _, ses := range s.sessions {
		cp := *ses
		cp.PrimaryWorkouts = append([]SessionWorkoutItem(nil), ses.PrimaryWorkouts...)
		cp.OptionalWorkouts = append([]SessionWorkoutItem(nil), ses.OptionalWorkouts...)
		cp.FormCheckMediaIDs = append([]string(nil), ses.FormCheckMediaIDs...)
		snap.sessions = append(snap.sessions, cp)
	}
	for _, list := range s.sessionLogs {
		for _, lg := range list {
			snap.sessionLogs = append(snap.sessionLogs, *lg)
		}
	}
	for _, th := range s.messageThreads {
		snap.messageThreads = append(snap.messageThreads, *th)
	}
	for _, list := range s.messages {
		for _, m := range list {
			cp := *m
			cp.MirroredChannels = append([]string(nil), m.MirroredChannels...)
			snap.messages = append(snap.messages, cp)
		}
	}
	for _, sm := range s.scheduledMessages {
		cp := *sm
		cp.TargetClientIDs = append([]string(nil), sm.TargetClientIDs...)
		cp.Channels = append([]string(nil), sm.Channels...)
		snap.scheduledMessages = append(snap.scheduledMessages, cp)
	}
	for _, fc := range s.formCheck {
		snap.formChecks = append(snap.formChecks, *fc)
	}
	for _, rem := range s.reminders {
		cp := *rem
		cp.DaysOfWeek = append([]string(nil), rem.DaysOfWeek...)
		cp.Channels = append([]string(nil), rem.Channels...)
		snap.reminders = append(snap.reminders, cp)
	}

	return snap
}

// flushAllToDB atomically persists the full in-memory domain snapshot across all 22 fitness.*
// tables in a single Postgres transaction, reconciling both upserts and deletions cleanly.
func (s *Service) flushAllToDB(ctx context.Context) error {
	if s.deps.DB == nil {
		return nil
	}

	snap := s.takeSnapshot()

	s.dbMu.Lock()
	defer s.dbMu.Unlock()

	tx, err := s.deps.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin persistence tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()

	// Build FK existence sets for UUID-referenced parent tables.
	workoutUUIDs := make(map[string]bool, len(snap.workouts))
	for _, w := range snap.workouts {
		workoutUUIDs[toStableUUID(w.ID)] = true
	}
	catalogUUIDs := make(map[string]bool, len(snap.equipmentCatalog))
	for _, c := range snap.equipmentCatalog {
		catalogUUIDs[toStableUUID(c.ID)] = true
	}
	programUUIDs := make(map[string]bool, len(snap.programs))
	for _, p := range snap.programs {
		programUUIDs[toStableUUID(p.ID)] = true
	}
	sessionUUIDs := make(map[string]bool, len(snap.sessions))
	for _, ses := range snap.sessions {
		sessionUUIDs[toStableUUID(ses.ID)] = true
	}
	threadUUIDs := make(map[string]bool, len(snap.messageThreads))
	for _, th := range snap.messageThreads {
		threadUUIDs[toStableUUID(th.ID)] = true
	}

	// ---------- 1. fitness.profiles ----------
	profileIDs := make([]string, 0, len(snap.profiles))
	for _, p := range snap.profiles {
		profileIDs = append(profileIDs, p.UserID)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.profiles (
				user_id, email, display_name, role, phone_number, trainer_id,
				available_for_calls, ai_auto_reply, preferred_channels, goals, notes,
				status_badge, status_note, shared_with_trainer_ids,
				address, avatar_asset_id, preferred_gym_name, preferred_gym_address,
				preferred_gym_lat, preferred_gym_lng,
				opt_out_email, opt_out_sms, opt_out_chat,
				chat_mirror_email, chat_mirror_sms, unlinked,
				invited_by_trainer_id, payment_summary,
				health_concerns, health_disclaimer_accepted_at,
				gym_type, gym_notes, gym_media_json, onboarding_completed_at,
				updated_at
			) VALUES (
				$1,$2,$3,$4,$5,$6,
				$7,$8,$9,$10,$11,
				$12,$13,$14,
				$15,$16,$17,$18,
				$19,$20,
				$21,$22,$23,
				$24,$25,$26,
				$27,$28,
				$29,$30,
				$31,$32,$33::jsonb,$34,
				$35
			)
			ON CONFLICT (user_id) DO UPDATE SET
				email = EXCLUDED.email,
				display_name = EXCLUDED.display_name,
				role = EXCLUDED.role,
				phone_number = EXCLUDED.phone_number,
				trainer_id = EXCLUDED.trainer_id,
				available_for_calls = EXCLUDED.available_for_calls,
				ai_auto_reply = EXCLUDED.ai_auto_reply,
				preferred_channels = EXCLUDED.preferred_channels,
				goals = EXCLUDED.goals,
				notes = EXCLUDED.notes,
				status_badge = EXCLUDED.status_badge,
				status_note = EXCLUDED.status_note,
				shared_with_trainer_ids = EXCLUDED.shared_with_trainer_ids,
				address = EXCLUDED.address,
				avatar_asset_id = EXCLUDED.avatar_asset_id,
				preferred_gym_name = EXCLUDED.preferred_gym_name,
				preferred_gym_address = EXCLUDED.preferred_gym_address,
				preferred_gym_lat = EXCLUDED.preferred_gym_lat,
				preferred_gym_lng = EXCLUDED.preferred_gym_lng,
				opt_out_email = EXCLUDED.opt_out_email,
				opt_out_sms = EXCLUDED.opt_out_sms,
				opt_out_chat = EXCLUDED.opt_out_chat,
				chat_mirror_email = EXCLUDED.chat_mirror_email,
				chat_mirror_sms = EXCLUDED.chat_mirror_sms,
				unlinked = EXCLUDED.unlinked,
				invited_by_trainer_id = EXCLUDED.invited_by_trainer_id,
				payment_summary = EXCLUDED.payment_summary,
				health_concerns = EXCLUDED.health_concerns,
				health_disclaimer_accepted_at = EXCLUDED.health_disclaimer_accepted_at,
				gym_type = EXCLUDED.gym_type,
				gym_notes = EXCLUDED.gym_notes,
				gym_media_json = EXCLUDED.gym_media_json,
				onboarding_completed_at = EXCLUDED.onboarding_completed_at,
				updated_at = EXCLUDED.updated_at
		`,
			p.UserID, p.Email, p.DisplayName, normalizeProfileRole(p.Role), p.PhoneNumber, p.TrainerID,
			p.AvailableForCalls, p.AIAutoReply, nonNilStrings(p.PreferredChannels), p.Goals, p.Notes,
			firstNonEmpty(p.StatusBadge, "On Track"), p.StatusNote, nonNilStrings(p.SharedWithTrainerIDs),
			p.Address, p.AvatarAssetID, p.PreferredGymName, p.PreferredGymAddress,
			p.PreferredGymLat, p.PreferredGymLng,
			p.OptOutEmail, p.OptOutSMS, p.OptOutChat,
			p.ChatMirrorEmail, p.ChatMirrorSMS, p.Unlinked,
			p.InvitedByTrainerID, p.PaymentSummary,
			p.HealthConcerns, p.HealthDisclaimerAcceptedAt,
			normalizeGymType(p.GymType), p.GymNotes, marshalJSONBytes(p.GymMedia, "[]"), p.OnboardingCompletedAt,
			nonZeroTime(p.UpdatedAt, now),
		); err != nil {
			return fmt.Errorf("upsert fitness.profiles(%s): %w", p.UserID, err)
		}
	}

	// ---------- 2. fitness.login_history ----------
	loginIDs := make([]string, 0, len(snap.loginHistory))
	for _, e := range snap.loginHistory {
		uid := toStableUUID(e.ID)
		loginIDs = append(loginIDs, uid)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.login_history (id, user_id, provider, ip_address, user_agent, location, logged_in_at)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (id) DO UPDATE SET
				user_id = EXCLUDED.user_id,
				provider = EXCLUDED.provider,
				ip_address = EXCLUDED.ip_address,
				user_agent = EXCLUDED.user_agent,
				location = EXCLUDED.location,
				logged_in_at = EXCLUDED.logged_in_at
		`, uid, e.UserID, firstNonEmpty(e.Provider, "google"), e.IPAddress, e.UserAgent, e.Location, nonZeroTime(e.LoggedInAt, now)); err != nil {
			return fmt.Errorf("upsert fitness.login_history: %w", err)
		}
	}

	// ---------- 3. fitness.trainer_client_notes ----------
	noteIDs := make([]string, 0, len(snap.trainerNotes))
	for _, n := range snap.trainerNotes {
		uid := toStableUUID(n.ID)
		noteIDs = append(noteIDs, uid)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.trainer_client_notes (id, client_id, trainer_id, author_name, body, pinned, created_at, updated_at)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (id) DO UPDATE SET
				client_id = EXCLUDED.client_id,
				trainer_id = EXCLUDED.trainer_id,
				author_name = EXCLUDED.author_name,
				body = EXCLUDED.body,
				pinned = EXCLUDED.pinned,
				updated_at = EXCLUDED.updated_at
		`, uid, n.ClientID, n.TrainerID, n.AuthorName, n.Body, n.Pinned, nonZeroTime(n.CreatedAt, now), nonZeroTime(n.UpdatedAt, now)); err != nil {
			return fmt.Errorf("upsert fitness.trainer_client_notes: %w", err)
		}
	}

	// ---------- 4. fitness.client_groups & 5. fitness.client_group_members ----------
	groupIDs := make([]string, 0, len(snap.groups))
	for _, g := range snap.groups {
		uid := toStableUUID(g.ID)
		groupIDs = append(groupIDs, uid)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.client_groups (id, trainer_id, name, description, kind, gym_name, created_at, updated_at)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (id) DO UPDATE SET
				trainer_id = EXCLUDED.trainer_id,
				name = EXCLUDED.name,
				description = EXCLUDED.description,
				kind = EXCLUDED.kind,
				gym_name = EXCLUDED.gym_name,
				updated_at = EXCLUDED.updated_at
		`, uid, g.TrainerID, g.Name, g.Description, normalizeGroupKind(g.Kind), g.GymName, nonZeroTime(g.CreatedAt, now), nonZeroTime(g.UpdatedAt, now)); err != nil {
			return fmt.Errorf("upsert fitness.client_groups: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM fitness.client_group_members`); err != nil {
		return fmt.Errorf("clear fitness.client_group_members: %w", err)
	}
	for _, g := range snap.groups {
		uid := toStableUUID(g.ID)
		for _, cid := range g.ClientIDs {
			if strings.TrimSpace(cid) == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO fitness.client_group_members (group_id, client_id)
				VALUES ($1::uuid, $2)
				ON CONFLICT (group_id, client_id) DO NOTHING
			`, uid, cid); err != nil {
				return fmt.Errorf("insert fitness.client_group_members: %w", err)
			}
		}
	}

	// ---------- 6. fitness.workouts & 7. fitness.workout_assignments ----------
	wktIDs := make([]string, 0, len(snap.workouts))
	for _, w := range snap.workouts {
		uid := toStableUUID(w.ID)
		wktIDs = append(wktIDs, uid)
		editProj := marshalJSONBytes(w.EditProjectJSON, "{}")
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.workouts (
				id, trainer_id, title, description, category, difficulty,
				coaching_cues, required_equipment, video_asset_id, thumbnail_asset_id,
				edit_project_json, created_at, updated_at,
				visibility, default_sets, default_reps, default_weight, weight_unit,
				photo_asset_ids, audio_asset_id, assign_all_clients,
				assigned_client_ids, assigned_group_ids, archived
			) VALUES (
				$1::uuid,$2,$3,$4,$5,$6,
				$7,$8,$9,$10,
				$11::jsonb,$12,$13,
				$14,$15,$16,$17,$18,
				$19,$20,$21,
				$22,$23,$24
			)
			ON CONFLICT (id) DO UPDATE SET
				trainer_id = EXCLUDED.trainer_id,
				title = EXCLUDED.title,
				description = EXCLUDED.description,
				category = EXCLUDED.category,
				difficulty = EXCLUDED.difficulty,
				coaching_cues = EXCLUDED.coaching_cues,
				required_equipment = EXCLUDED.required_equipment,
				video_asset_id = EXCLUDED.video_asset_id,
				thumbnail_asset_id = EXCLUDED.thumbnail_asset_id,
				edit_project_json = EXCLUDED.edit_project_json,
				updated_at = EXCLUDED.updated_at,
				visibility = EXCLUDED.visibility,
				default_sets = EXCLUDED.default_sets,
				default_reps = EXCLUDED.default_reps,
				default_weight = EXCLUDED.default_weight,
				weight_unit = EXCLUDED.weight_unit,
				photo_asset_ids = EXCLUDED.photo_asset_ids,
				audio_asset_id = EXCLUDED.audio_asset_id,
				assign_all_clients = EXCLUDED.assign_all_clients,
				assigned_client_ids = EXCLUDED.assigned_client_ids,
				assigned_group_ids = EXCLUDED.assigned_group_ids,
				archived = EXCLUDED.archived
		`,
			uid, w.TrainerID, w.Title, w.Description, firstNonEmpty(w.Category, "strength"), firstNonEmpty(w.Difficulty, "intermediate"),
			nonNilStrings(w.CoachingCues), nonNilStrings(w.RequiredEquipment), w.VideoAssetID, w.ThumbnailAssetID,
			editProj, nonZeroTime(w.CreatedAt, now), now,
			dbWorkoutVisibility(w.Visibility), w.DefaultSets, w.DefaultReps, w.DefaultWeight, firstNonEmpty(w.WeightUnit, "lb"),
			nonNilStrings(w.PhotoAssetIDs), w.AudioAssetID, w.AssignAllClients,
			nonNilStrings(w.AssignedClientIDs), nonNilStrings(w.AssignedGroupIDs), w.Archived,
		); err != nil {
			return fmt.Errorf("upsert fitness.workouts: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM fitness.workout_assignments`); err != nil {
		return fmt.Errorf("clear fitness.workout_assignments: %w", err)
	}
	for _, w := range snap.workouts {
		uid := toStableUUID(w.ID)
		if w.AssignAllClients {
			if _, err := tx.Exec(ctx, `
				INSERT INTO fitness.workout_assignments (workout_id, target_kind, target_id)
				VALUES ($1::uuid, 'all', '')
				ON CONFLICT (workout_id, target_kind, target_id) DO NOTHING
			`, uid); err != nil {
				return fmt.Errorf("insert fitness.workout_assignments(all): %w", err)
			}
		}
		for _, cid := range w.AssignedClientIDs {
			if strings.TrimSpace(cid) == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO fitness.workout_assignments (workout_id, target_kind, target_id)
				VALUES ($1::uuid, 'client', $2)
				ON CONFLICT (workout_id, target_kind, target_id) DO NOTHING
			`, uid, cid); err != nil {
				return fmt.Errorf("insert fitness.workout_assignments(client): %w", err)
			}
		}
		for _, gid := range w.AssignedGroupIDs {
			if strings.TrimSpace(gid) == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO fitness.workout_assignments (workout_id, target_kind, target_id)
				VALUES ($1::uuid, 'group', $2)
				ON CONFLICT (workout_id, target_kind, target_id) DO NOTHING
			`, uid, gid); err != nil {
				return fmt.Errorf("insert fitness.workout_assignments(group): %w", err)
			}
		}
	}

	// ---------- 8. fitness.equipment_catalog (globals first for parent_global_id FK) ----------
	sortedCatalog := make([]EquipmentCatalogItem, len(snap.equipmentCatalog))
	copy(sortedCatalog, snap.equipmentCatalog)
	slices.SortFunc(sortedCatalog, func(a, b EquipmentCatalogItem) int {
		aRank := 1
		if a.Scope == "global" {
			aRank = 0
		}
		bRank := 1
		if b.Scope == "global" {
			bRank = 0
		}
		if aRank != bRank {
			return aRank - bRank
		}
		return strings.Compare(a.ID, b.ID)
	})
	catIDs := make([]string, 0, len(sortedCatalog))
	for _, item := range sortedCatalog {
		uid := toStableUUID(item.ID)
		catIDs = append(catIDs, uid)
		var parentID any
		if item.ParentGlobalID != "" {
			puid := toStableUUID(item.ParentGlobalID)
			if catalogUUIDs[puid] {
				parentID = puid
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.equipment_catalog (
				id, scope, parent_global_id, trainer_id, name, category, description,
				brand_variations, photo_asset_ids, trainer_comments, created_at, updated_at
			) VALUES (
				$1::uuid,$2,$3::uuid,$4,$5,$6,$7,
				$8::jsonb,$9,$10::jsonb,$11,$12
			)
			ON CONFLICT (id) DO UPDATE SET
				scope = EXCLUDED.scope,
				parent_global_id = EXCLUDED.parent_global_id,
				trainer_id = EXCLUDED.trainer_id,
				name = EXCLUDED.name,
				category = EXCLUDED.category,
				description = EXCLUDED.description,
				brand_variations = EXCLUDED.brand_variations,
				photo_asset_ids = EXCLUDED.photo_asset_ids,
				trainer_comments = EXCLUDED.trainer_comments,
				updated_at = EXCLUDED.updated_at
		`,
			uid, normalizeEquipmentScope(item.Scope), parentID, item.TrainerID, item.Name,
			firstNonEmpty(item.Category, "general"), item.Description,
			marshalJSONBytes(item.BrandVariations, "[]"), nonNilStrings(item.PhotoAssetIDs),
			marshalJSONBytes(item.TrainerComments, "[]"), nonZeroTime(item.CreatedAt, now), nonZeroTime(item.UpdatedAt, now),
		); err != nil {
			return fmt.Errorf("upsert fitness.equipment_catalog: %w", err)
		}
	}

	// ---------- 9. fitness.client_equipment ----------
	clientEqIDs := make([]string, 0, len(snap.equipment))
	for _, eq := range snap.equipment {
		uid := toStableUUID(eq.ID)
		clientEqIDs = append(clientEqIDs, uid)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.client_equipment (
				id, client_id, catalog_id, name, category, details,
				photo_asset_id, detected_by_ai, confirmed, created_at
			) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10)
			ON CONFLICT (id) DO UPDATE SET
				client_id = EXCLUDED.client_id,
				catalog_id = EXCLUDED.catalog_id,
				name = EXCLUDED.name,
				category = EXCLUDED.category,
				details = EXCLUDED.details,
				photo_asset_id = EXCLUDED.photo_asset_id,
				detected_by_ai = EXCLUDED.detected_by_ai,
				confirmed = EXCLUDED.confirmed
		`, uid, eq.ClientID, eq.CatalogID, eq.Name, firstNonEmpty(eq.Category, "general"), eq.Details, eq.PhotoAssetID, eq.DetectedByAI, eq.Confirmed, nonZeroTime(eq.CreatedAt, now)); err != nil {
			return fmt.Errorf("upsert fitness.client_equipment: %w", err)
		}
	}

	// ---------- 10. fitness.equipment_intake_queue ----------
	intakeIDs := make([]string, 0, len(snap.equipmentIntake))
	for _, sub := range snap.equipmentIntake {
		uid := toStableUUID(sub.ID)
		intakeIDs = append(intakeIDs, uid)
		var matchedID any
		if sub.MatchedEquipmentID != "" {
			muid := toStableUUID(sub.MatchedEquipmentID)
			if catalogUUIDs[muid] {
				matchedID = muid
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.equipment_intake_queue (
				id, client_id, trainer_id, media_asset_ids, client_notes,
				ai_suggested_name, ai_suggested_category, ai_suggested_details,
				matched_equipment_id, confidence, status, reviewer_notes, created_at, reviewed_at
			) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9::uuid,$10,$11,$12,$13,$14)
			ON CONFLICT (id) DO UPDATE SET
				client_id = EXCLUDED.client_id,
				trainer_id = EXCLUDED.trainer_id,
				media_asset_ids = EXCLUDED.media_asset_ids,
				client_notes = EXCLUDED.client_notes,
				ai_suggested_name = EXCLUDED.ai_suggested_name,
				ai_suggested_category = EXCLUDED.ai_suggested_category,
				ai_suggested_details = EXCLUDED.ai_suggested_details,
				matched_equipment_id = EXCLUDED.matched_equipment_id,
				confidence = EXCLUDED.confidence,
				status = EXCLUDED.status,
				reviewer_notes = EXCLUDED.reviewer_notes,
				reviewed_at = EXCLUDED.reviewed_at
		`,
			uid, sub.ClientID, sub.TrainerID, nonNilStrings(sub.MediaAssetIDs), sub.ClientNotes,
			sub.AISuggestedName, firstNonEmpty(sub.AISuggestedCategory, "general"), sub.AISuggestedDetails,
			matchedID, sub.Confidence, normalizeIntakeStatus(sub.Status), sub.ReviewerNotes,
			nonZeroTime(sub.CreatedAt, now), sub.ReviewedAt,
		); err != nil {
			return fmt.Errorf("upsert fitness.equipment_intake_queue: %w", err)
		}
	}

	// ---------- 11. fitness.programs ----------
	progIDs := make([]string, 0, len(snap.programs))
	for _, p := range snap.programs {
		uid := toStableUUID(p.ID)
		progIDs = append(progIDs, uid)
		reviewDays := p.ReviewIntervalDays
		if reviewDays <= 0 {
			reviewDays = 90
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.programs (
				id, trainer_id, client_id, name, goal, weeks, active, created_at,
				statement, recurrence_rule, needs_plan_update, updated_at,
				last_reviewed_at, review_interval_days, schedule_workouts
			) VALUES (
				$1::uuid,$2,$3,$4,$5,$6,$7,$8,
				$9,$10::jsonb,$11,$12,
				$13,$14,$15::jsonb
			)
			ON CONFLICT (id) DO UPDATE SET
				trainer_id = EXCLUDED.trainer_id,
				client_id = EXCLUDED.client_id,
				name = EXCLUDED.name,
				goal = EXCLUDED.goal,
				weeks = EXCLUDED.weeks,
				active = EXCLUDED.active,
				statement = EXCLUDED.statement,
				recurrence_rule = EXCLUDED.recurrence_rule,
				needs_plan_update = EXCLUDED.needs_plan_update,
				updated_at = EXCLUDED.updated_at,
				last_reviewed_at = EXCLUDED.last_reviewed_at,
				review_interval_days = EXCLUDED.review_interval_days,
				schedule_workouts = EXCLUDED.schedule_workouts
		`,
			uid, p.TrainerID, p.ClientID, p.Name, p.Goal, p.Weeks, p.Active, nonZeroTime(p.CreatedAt, now),
			p.Statement, marshalJSONBytes(p.RecurrenceRule, "{}"), p.NeedsPlanUpdate, nonZeroTime(p.UpdatedAt, nonZeroTime(p.CreatedAt, now)),
			p.LastReviewedAt, reviewDays, marshalJSONBytes(p.ScheduleWorkouts, "[]"),
		); err != nil {
			return fmt.Errorf("upsert fitness.programs: %w", err)
		}
	}

	// ---------- 12. fitness.program_entries ----------
	entryIDs := make([]string, 0, len(snap.programEntries))
	for _, e := range snap.programEntries {
		uid := toStableUUID(e.ID)
		entryIDs = append(entryIDs, uid)
		var pid any
		if e.ProgramID != "" {
			puid := toStableUUID(e.ProgramID)
			if programUUIDs[puid] {
				pid = puid
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.program_entries (
				id, program_id, client_id, trainer_id, entry_type,
				author_id, author_name, title, body, recurrence_rule, created_at
			) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11)
			ON CONFLICT (id) DO UPDATE SET
				program_id = EXCLUDED.program_id,
				client_id = EXCLUDED.client_id,
				trainer_id = EXCLUDED.trainer_id,
				entry_type = EXCLUDED.entry_type,
				author_id = EXCLUDED.author_id,
				author_name = EXCLUDED.author_name,
				title = EXCLUDED.title,
				body = EXCLUDED.body,
				recurrence_rule = EXCLUDED.recurrence_rule
		`,
			uid, pid, e.ClientID, e.TrainerID, normalizeProgramEntryType(e.EntryType),
			e.AuthorID, e.AuthorName, e.Title, e.Body, marshalJSONBytes(e.RecurrenceRule, "{}"), nonZeroTime(e.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("upsert fitness.program_entries: %w", err)
		}
	}

	// ---------- 13. fitness.program_workout_groups ----------
	pwgIDs := make([]string, 0, len(snap.programWorkoutGroups))
	for _, g := range snap.programWorkoutGroups {
		puid := toStableUUID(g.ProgramID)
		if !programUUIDs[puid] {
			continue
		}
		pwgIDs = append(pwgIDs, g.ID)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.program_workout_groups (
				id, program_id, name, description, sort_order, workouts_json, created_at, updated_at
			) VALUES ($1,$2::uuid,$3,$4,$5,$6::jsonb,$7,$8)
			ON CONFLICT (id) DO UPDATE SET
				program_id = EXCLUDED.program_id,
				name = EXCLUDED.name,
				description = EXCLUDED.description,
				sort_order = EXCLUDED.sort_order,
				workouts_json = EXCLUDED.workouts_json,
				updated_at = EXCLUDED.updated_at
		`, g.ID, puid, g.Name, g.Description, g.SortOrder, marshalJSONBytes(g.Workouts, "[]"), nonZeroTime(g.CreatedAt, now), nonZeroTime(g.UpdatedAt, now)); err != nil {
			return fmt.Errorf("upsert fitness.program_workout_groups: %w", err)
		}
	}

	// ---------- 14. fitness.program_recurring_schedules ----------
	prsIDs := make([]string, 0, len(snap.programRecurringSchedules))
	for _, rs := range snap.programRecurringSchedules {
		puid := toStableUUID(rs.ProgramID)
		if !programUUIDs[puid] {
			continue
		}
		prsIDs = append(prsIDs, rs.ID)
		startDate := strings.TrimSpace(rs.StartDate)
		if startDate == "" {
			startDate = nonZeroTime(rs.CreatedAt, now).Format("2006-01-02")
		}
		var endDate any
		if ed := strings.TrimSpace(rs.EndDate); ed != "" {
			endDate = ed
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.program_recurring_schedules (
				id, program_id, group_id, group_name, name, workout_item_ids,
				days_of_week, start_time, duration_minutes, interval_weeks, start_week,
				start_date, end_date, weeks, active, deleted_at, created_at, updated_at
			) VALUES (
				$1,$2::uuid,$3,$4,$5,$6::jsonb,
				$7::jsonb,$8,$9,$10,$11,
				$12::date,$13::date,$14,$15,NULL,$16,$17
			)
			ON CONFLICT (id) DO UPDATE SET
				program_id = EXCLUDED.program_id,
				group_id = EXCLUDED.group_id,
				group_name = EXCLUDED.group_name,
				name = EXCLUDED.name,
				workout_item_ids = EXCLUDED.workout_item_ids,
				days_of_week = EXCLUDED.days_of_week,
				start_time = EXCLUDED.start_time,
				duration_minutes = EXCLUDED.duration_minutes,
				interval_weeks = EXCLUDED.interval_weeks,
				start_week = EXCLUDED.start_week,
				start_date = EXCLUDED.start_date,
				end_date = EXCLUDED.end_date,
				weeks = EXCLUDED.weeks,
				active = EXCLUDED.active,
				deleted_at = NULL,
				updated_at = EXCLUDED.updated_at
		`,
			rs.ID, puid, rs.GroupID, rs.GroupName, rs.Name, marshalJSONBytes(rs.WorkoutItemIDs, "[]"),
			marshalJSONBytes(rs.DaysOfWeek, "[]"), firstNonEmpty(rs.StartTime, "09:00"), rs.DurationMinutes,
			max(rs.IntervalWeeks, 1), max(rs.StartWeek, 1),
			startDate, endDate, rs.Weeks, rs.Active, nonZeroTime(rs.CreatedAt, now), nonZeroTime(rs.UpdatedAt, now),
		); err != nil {
			return fmt.Errorf("upsert fitness.program_recurring_schedules: %w", err)
		}
	}

	// ---------- 15. fitness.program_history_events ----------
	phistIDs := make([]string, 0, len(snap.programHistory))
	for _, ev := range snap.programHistory {
		puid := toStableUUID(ev.ProgramID)
		if !programUUIDs[puid] {
			continue
		}
		phistIDs = append(phistIDs, ev.ID)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.program_history_events (
				id, program_id, client_id, actor_id, actor_name,
				event_type, summary, details_json, created_at
			) VALUES ($1,$2::uuid,$3,$4,$5,$6,$7,$8::jsonb,$9)
			ON CONFLICT (id) DO UPDATE SET
				program_id = EXCLUDED.program_id,
				client_id = EXCLUDED.client_id,
				actor_id = EXCLUDED.actor_id,
				actor_name = EXCLUDED.actor_name,
				event_type = EXCLUDED.event_type,
				summary = EXCLUDED.summary,
				details_json = EXCLUDED.details_json
		`, ev.ID, puid, ev.ClientID, ev.ActorID, ev.ActorName, ev.EventType, ev.Summary, marshalJSONBytes(ev.Details, "{}"), nonZeroTime(ev.CreatedAt, now)); err != nil {
			return fmt.Errorf("upsert fitness.program_history_events: %w", err)
		}
	}

	// ---------- 16. fitness.scheduled_sessions ----------
	sesIDs := make([]string, 0, len(snap.sessions))
	for _, ses := range snap.sessions {
		uid := toStableUUID(ses.ID)
		sesIDs = append(sesIDs, uid)
		var pid any
		if ses.ProgramID != "" {
			puid := toStableUUID(ses.ProgramID)
			if programUUIDs[puid] {
				pid = puid
			}
		}
		var wid any
		if ses.WorkoutID != "" {
			wuid := toStableUUID(ses.WorkoutID)
			if workoutUUIDs[wuid] {
				wid = wuid
			}
		}
		schedDate := strings.TrimSpace(ses.ScheduledDate)
		if schedDate == "" {
			schedDate = nonZeroTime(ses.CreatedAt, now).Format("2006-01-02")
		}
		dur := ses.DurationMinutes
		if dur <= 0 {
			dur = 60
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.scheduled_sessions (
				id, program_id, recurring_schedule_id, workout_group_id,
				client_id, trainer_id, workout_id, workout_title,
				scheduled_date, start_time, duration_minutes, status,
				training_mode, in_person, conducted_by_trainer_id, conducted_by_trainer_name, in_person_started_at,
				trainer_reviewed, trainer_reviewed_at, trainer_reviewed_by_id, trainer_reviewed_by_name,
				is_self_scheduled, ai_generated, focus_text, focus_video_asset_id, focus_audio_asset_id,
				primary_workouts, optional_workouts, sets_reps, notes, completed, completed_at,
				checked_in_at, checkin_lat, checkin_lng, checkin_distance_m, checkin_verified,
				canceled_reason, form_check_media_ids, created_at, updated_at
			) VALUES (
				$1::uuid,$2::uuid,$3,$4,
				$5,$6,$7::uuid,$8,
				$9::date,$10,$11,$12,
				$13,$14,$15,$16,$17,
				$18,$19,$20,$21,
				$22,$23,$24,$25,$26,
				$27::jsonb,$28::jsonb,$29,$30,$31,$32,
				$33,$34,$35,$36,$37,
				$38,$39,$40,$41
			)
			ON CONFLICT (id) DO UPDATE SET
				program_id = EXCLUDED.program_id,
				recurring_schedule_id = EXCLUDED.recurring_schedule_id,
				workout_group_id = EXCLUDED.workout_group_id,
				client_id = EXCLUDED.client_id,
				trainer_id = EXCLUDED.trainer_id,
				workout_id = EXCLUDED.workout_id,
				workout_title = EXCLUDED.workout_title,
				scheduled_date = EXCLUDED.scheduled_date,
				start_time = EXCLUDED.start_time,
				duration_minutes = EXCLUDED.duration_minutes,
				status = EXCLUDED.status,
				training_mode = EXCLUDED.training_mode,
				in_person = EXCLUDED.in_person,
				conducted_by_trainer_id = EXCLUDED.conducted_by_trainer_id,
				conducted_by_trainer_name = EXCLUDED.conducted_by_trainer_name,
				in_person_started_at = EXCLUDED.in_person_started_at,
				trainer_reviewed = EXCLUDED.trainer_reviewed,
				trainer_reviewed_at = EXCLUDED.trainer_reviewed_at,
				trainer_reviewed_by_id = EXCLUDED.trainer_reviewed_by_id,
				trainer_reviewed_by_name = EXCLUDED.trainer_reviewed_by_name,
				is_self_scheduled = EXCLUDED.is_self_scheduled,
				ai_generated = EXCLUDED.ai_generated,
				focus_text = EXCLUDED.focus_text,
				focus_video_asset_id = EXCLUDED.focus_video_asset_id,
				focus_audio_asset_id = EXCLUDED.focus_audio_asset_id,
				primary_workouts = EXCLUDED.primary_workouts,
				optional_workouts = EXCLUDED.optional_workouts,
				sets_reps = EXCLUDED.sets_reps,
				notes = EXCLUDED.notes,
				completed = EXCLUDED.completed,
				completed_at = EXCLUDED.completed_at,
				checked_in_at = EXCLUDED.checked_in_at,
				checkin_lat = EXCLUDED.checkin_lat,
				checkin_lng = EXCLUDED.checkin_lng,
				checkin_distance_m = EXCLUDED.checkin_distance_m,
				checkin_verified = EXCLUDED.checkin_verified,
				canceled_reason = EXCLUDED.canceled_reason,
				form_check_media_ids = EXCLUDED.form_check_media_ids,
				updated_at = EXCLUDED.updated_at
		`,
			uid, pid, ses.RecurringScheduleID, ses.WorkoutGroupID,
			ses.ClientID, ses.TrainerID, wid, ses.WorkoutTitle,
			schedDate, firstNonEmpty(ses.StartTime, "09:00"), dur, normalizeSessionStatus(ses.Status, ses.Completed),
			normalizeTrainingMode(ses.TrainingMode, ses.InPerson), ses.InPerson, ses.ConductedByTrainerID, ses.ConductedByTrainerName, ses.InPersonStartedAt,
			ses.TrainerReviewed, ses.TrainerReviewedAt, ses.TrainerReviewedByID, ses.TrainerReviewedByName,
			ses.IsSelfScheduled, ses.AIGenerated, ses.FocusText, ses.FocusVideoAssetID, ses.FocusAudioAssetID,
			marshalJSONBytes(ses.PrimaryWorkouts, "[]"), marshalJSONBytes(ses.OptionalWorkouts, "[]"),
			ses.SetsReps, ses.Notes, ses.Completed, ses.CompletedAt,
			ses.CheckedInAt, ses.CheckInLat, ses.CheckInLng, ses.CheckInDistanceM, ses.CheckInVerified,
			ses.CanceledReason, nonNilStrings(ses.FormCheckMediaIDs), nonZeroTime(ses.CreatedAt, now), nonZeroTime(ses.UpdatedAt, nonZeroTime(ses.CreatedAt, now)),
		); err != nil {
			return fmt.Errorf("upsert fitness.scheduled_sessions: %w", err)
		}
	}

	// ---------- 17. fitness.session_workout_logs ----------
	slogIDs := make([]string, 0, len(snap.sessionLogs))
	for _, lg := range snap.sessionLogs {
		uid := toStableUUID(lg.ID)
		slogIDs = append(slogIDs, uid)
		var sid any
		if lg.SessionID != "" {
			suid := toStableUUID(lg.SessionID)
			if sessionUUIDs[suid] {
				sid = suid
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.session_workout_logs (
				id, session_id, client_id, workout_id, workout_title,
				is_optional, target_sets, target_reps, target_weight,
				recorded_sets, recorded_reps, recorded_weight, unit,
				used_prior_numbers, completed, skipped, skip_reason,
				logged_by_user_id, logged_by_role, added_by_role, added_by_user_id,
				notes, recorded_at
			) VALUES (
				$1::uuid,$2::uuid,$3,$4,$5,
				$6,$7,$8,$9,
				$10,$11,$12,$13,
				$14,$15,$16,$17,
				$18,$19,$20,$21,
				$22,$23
			)
			ON CONFLICT (id) DO UPDATE SET
				session_id = EXCLUDED.session_id,
				client_id = EXCLUDED.client_id,
				workout_id = EXCLUDED.workout_id,
				workout_title = EXCLUDED.workout_title,
				is_optional = EXCLUDED.is_optional,
				target_sets = EXCLUDED.target_sets,
				target_reps = EXCLUDED.target_reps,
				target_weight = EXCLUDED.target_weight,
				recorded_sets = EXCLUDED.recorded_sets,
				recorded_reps = EXCLUDED.recorded_reps,
				recorded_weight = EXCLUDED.recorded_weight,
				unit = EXCLUDED.unit,
				used_prior_numbers = EXCLUDED.used_prior_numbers,
				completed = EXCLUDED.completed,
				skipped = EXCLUDED.skipped,
				skip_reason = EXCLUDED.skip_reason,
				logged_by_user_id = EXCLUDED.logged_by_user_id,
				logged_by_role = EXCLUDED.logged_by_role,
				added_by_role = EXCLUDED.added_by_role,
				added_by_user_id = EXCLUDED.added_by_user_id,
				notes = EXCLUDED.notes,
				recorded_at = EXCLUDED.recorded_at
		`,
			uid, sid, lg.ClientID, lg.WorkoutID, lg.WorkoutTitle,
			lg.IsOptional, lg.TargetSets, lg.TargetReps, lg.TargetWeight,
			lg.RecordedSets, lg.RecordedReps, lg.RecordedWeight, firstNonEmpty(lg.Unit, "lb"),
			lg.UsedPriorNumbers, lg.Completed, lg.Skipped, lg.SkipReason,
			lg.LoggedByUserID, lg.LoggedByRole, lg.AddedByRole, lg.AddedByUserID,
			lg.Notes, nonZeroTime(lg.RecordedAt, now),
		); err != nil {
			return fmt.Errorf("upsert fitness.session_workout_logs: %w", err)
		}
	}

	// ---------- 18. fitness.message_threads ----------
	thIDs := make([]string, 0, len(snap.messageThreads))
	for _, th := range snap.messageThreads {
		uid := toStableUUID(th.ID)
		thIDs = append(thIDs, uid)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.message_threads (
				id, trainer_id, client_id, channel, subject, priority,
				session_id, replied_via_chat, last_message_at, created_at
			) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10)
			ON CONFLICT (id) DO UPDATE SET
				trainer_id = EXCLUDED.trainer_id,
				client_id = EXCLUDED.client_id,
				channel = EXCLUDED.channel,
				subject = EXCLUDED.subject,
				priority = EXCLUDED.priority,
				session_id = EXCLUDED.session_id,
				replied_via_chat = EXCLUDED.replied_via_chat,
				last_message_at = EXCLUDED.last_message_at
		`,
			uid, th.TrainerID, th.ClientID, dbMessageChannel(th.Channel), th.Subject,
			normalizeMessagePriority(th.Priority), th.SessionID, th.RepliedViaChat,
			nonZeroTime(th.LastMessageAt, now), nonZeroTime(th.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("upsert fitness.message_threads: %w", err)
		}
	}

	// ---------- 19. fitness.messages ----------
	msgIDs := make([]string, 0, len(snap.messages))
	for _, m := range snap.messages {
		tuid := toStableUUID(m.ThreadID)
		if !threadUUIDs[tuid] {
			continue
		}
		uid := toStableUUID(m.ID)
		msgIDs = append(msgIDs, uid)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.messages (
				id, thread_id, client_id, trainer_id, sender_id, sender_name,
				sender_role, channel, body, reply_context, in_workout_session_id,
				priority, mirrored_channels, external_message_id, created_at
			) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
			ON CONFLICT (id) DO UPDATE SET
				thread_id = EXCLUDED.thread_id,
				client_id = EXCLUDED.client_id,
				trainer_id = EXCLUDED.trainer_id,
				sender_id = EXCLUDED.sender_id,
				sender_name = EXCLUDED.sender_name,
				sender_role = EXCLUDED.sender_role,
				channel = EXCLUDED.channel,
				body = EXCLUDED.body,
				reply_context = EXCLUDED.reply_context,
				in_workout_session_id = EXCLUDED.in_workout_session_id,
				priority = EXCLUDED.priority,
				mirrored_channels = EXCLUDED.mirrored_channels,
				external_message_id = EXCLUDED.external_message_id
		`,
			uid, tuid, m.ClientID, m.TrainerID, m.SenderID, m.SenderName,
			normalizeMessageSenderRole(m.SenderRole), dbMessageChannel(m.Channel),
			m.Body, m.ReplyContext, m.InWorkoutSessionID, normalizeMessagePriority(m.Priority),
			nonNilStrings(m.MirroredChannels), m.ExternalMessageID, nonZeroTime(m.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("upsert fitness.messages: %w", err)
		}
	}

	// ---------- 20. fitness.scheduled_messages ----------
	smsgIDs := make([]string, 0, len(snap.scheduledMessages))
	for _, sm := range snap.scheduledMessages {
		uid := toStableUUID(sm.ID)
		smsgIDs = append(smsgIDs, uid)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.scheduled_messages (
				id, trainer_id, target_scope, target_group_id, target_client_ids,
				channels, subject, body, trigger_kind, send_at, relative_offset_minutes,
				active, last_dispatched_at, created_at
			) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
			ON CONFLICT (id) DO UPDATE SET
				trainer_id = EXCLUDED.trainer_id,
				target_scope = EXCLUDED.target_scope,
				target_group_id = EXCLUDED.target_group_id,
				target_client_ids = EXCLUDED.target_client_ids,
				channels = EXCLUDED.channels,
				subject = EXCLUDED.subject,
				body = EXCLUDED.body,
				trigger_kind = EXCLUDED.trigger_kind,
				send_at = EXCLUDED.send_at,
				relative_offset_minutes = EXCLUDED.relative_offset_minutes,
				active = EXCLUDED.active,
				last_dispatched_at = EXCLUDED.last_dispatched_at
		`,
			uid, sm.TrainerID, normalizeScheduledMessageScope(sm.TargetScope), sm.TargetGroupID,
			nonNilStrings(sm.TargetClientIDs), nonNilStrings(sm.Channels), sm.Subject, sm.Body,
			normalizeScheduledMessageTrigger(sm.TriggerKind), sm.SendAt, sm.RelativeOffsetMinutes,
			sm.Active, sm.LastDispatchedAt, nonZeroTime(sm.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("upsert fitness.scheduled_messages: %w", err)
		}
	}

	// ---------- 21. fitness.form_checks ----------
	fcIDs := make([]string, 0, len(snap.formChecks))
	for _, fc := range snap.formChecks {
		uid := toStableUUID(fc.ID)
		fcIDs = append(fcIDs, uid)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.form_checks (
				id, client_id, trainer_id, workout_id, workout_title, session_id,
				media_asset_id, client_notes, ai_evaluation, trainer_feedback,
				status, created_at, reviewed_at
			) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
			ON CONFLICT (id) DO UPDATE SET
				client_id = EXCLUDED.client_id,
				trainer_id = EXCLUDED.trainer_id,
				workout_id = EXCLUDED.workout_id,
				workout_title = EXCLUDED.workout_title,
				session_id = EXCLUDED.session_id,
				media_asset_id = EXCLUDED.media_asset_id,
				client_notes = EXCLUDED.client_notes,
				ai_evaluation = EXCLUDED.ai_evaluation,
				trainer_feedback = EXCLUDED.trainer_feedback,
				status = EXCLUDED.status,
				reviewed_at = EXCLUDED.reviewed_at
		`,
			uid, fc.ClientID, fc.TrainerID, fc.WorkoutID, fc.WorkoutTitle, fc.SessionID,
			fc.MediaAssetID, fc.ClientNotes, fc.AIEvaluation, fc.TrainerFeedback,
			normalizeFormCheckStatus(fc.Status), nonZeroTime(fc.CreatedAt, now), fc.ReviewedAt,
		); err != nil {
			return fmt.Errorf("upsert fitness.form_checks: %w", err)
		}
	}

	// ---------- 22. fitness.reminders ----------
	remIDs := make([]string, 0, len(snap.reminders))
	for _, rem := range snap.reminders {
		uid := toStableUUID(rem.ID)
		remIDs = append(remIDs, uid)
		if _, err := tx.Exec(ctx, `
			INSERT INTO fitness.reminders (
				id, trainer_id, client_id, kind, title, message,
				schedule_time, days_of_week, channels, active, last_sent_at, created_at
			) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
			ON CONFLICT (id) DO UPDATE SET
				trainer_id = EXCLUDED.trainer_id,
				client_id = EXCLUDED.client_id,
				kind = EXCLUDED.kind,
				title = EXCLUDED.title,
				message = EXCLUDED.message,
				schedule_time = EXCLUDED.schedule_time,
				days_of_week = EXCLUDED.days_of_week,
				channels = EXCLUDED.channels,
				active = EXCLUDED.active,
				last_sent_at = EXCLUDED.last_sent_at
		`,
			uid, rem.TrainerID, rem.ClientID, normalizeReminderKind(rem.Kind), rem.Title, rem.Message,
			firstNonEmpty(rem.ScheduleTime, "08:00"), nonNilStrings(rem.DaysOfWeek), nonNilStrings(rem.Channels),
			rem.Active, rem.LastSentAt, nonZeroTime(rem.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("upsert fitness.reminders: %w", err)
		}
	}

	// ---------- Delete Reconciliation (reverse FK order) ----------
	pruneUUID := func(table string, ids []string) error {
		_, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE NOT (id = ANY($1::uuid[]))", nonNilStrings(ids))
		if err != nil {
			return fmt.Errorf("prune %s: %w", table, err)
		}
		return nil
	}
	pruneText := func(table, col string, ids []string) error {
		_, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE NOT ("+col+" = ANY($1::text[]))", nonNilStrings(ids))
		if err != nil {
			return fmt.Errorf("prune %s: %w", table, err)
		}
		return nil
	}

	for _, step := range []func() error{
		func() error { return pruneUUID("fitness.session_workout_logs", slogIDs) },
		func() error { return pruneUUID("fitness.scheduled_sessions", sesIDs) },
		func() error { return pruneText("fitness.program_history_events", "id", phistIDs) },
		func() error { return pruneText("fitness.program_recurring_schedules", "id", prsIDs) },
		func() error { return pruneText("fitness.program_workout_groups", "id", pwgIDs) },
		func() error { return pruneUUID("fitness.program_entries", entryIDs) },
		func() error { return pruneUUID("fitness.programs", progIDs) },
		func() error { return pruneUUID("fitness.messages", msgIDs) },
		func() error { return pruneUUID("fitness.message_threads", thIDs) },
		func() error { return pruneUUID("fitness.scheduled_messages", smsgIDs) },
		func() error { return pruneUUID("fitness.equipment_intake_queue", intakeIDs) },
		func() error { return pruneUUID("fitness.client_equipment", clientEqIDs) },
		func() error { return pruneUUID("fitness.equipment_catalog", catIDs) },
		func() error { return pruneUUID("fitness.workouts", wktIDs) },
		func() error { return pruneUUID("fitness.client_groups", groupIDs) },
		func() error { return pruneUUID("fitness.trainer_client_notes", noteIDs) },
		func() error { return pruneUUID("fitness.login_history", loginIDs) },
		func() error { return pruneUUID("fitness.form_checks", fcIDs) },
		func() error { return pruneUUID("fitness.reminders", remIDs) },
		func() error { return pruneText("fitness.profiles", "user_id", profileIDs) },
	} {
		if err := step(); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit persistence tx: %w", err)
	}
	return nil
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func nonZeroTime(t, fallback time.Time) time.Time {
	if t.IsZero() {
		return fallback
	}
	return t.UTC()
}

func marshalJSONBytes(v any, empty string) []byte {
	if v == nil {
		return []byte(empty)
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return []byte(empty)
	}
	return b
}

func unmarshalRecurrenceRule(raw []byte) *RecurrenceRule {
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		return nil
	}
	var rr RecurrenceRule
	if err := json.Unmarshal(raw, &rr); err != nil {
		return nil
	}
	if len(rr.DaysOfWeek) == 0 && rr.StartTime == "" && rr.DurationMinutes == 0 &&
		rr.StartDate == "" && rr.EndDate == "" && rr.Months == 0 && len(rr.Workouts) == 0 {
		return nil
	}
	return &rr
}

func normalizeProfileRole(role string) string {
	r := strings.ToLower(strings.TrimSpace(role))
	if isValidRole(r) {
		return r
	}
	return RoleClient
}

func normalizeGroupKind(kind string) string {
	if strings.EqualFold(strings.TrimSpace(kind), "gym") {
		return "gym"
	}
	return "manual"
}

func dbWorkoutVisibility(vis string) string {
	if strings.EqualFold(strings.TrimSpace(vis), "global") {
		return "global"
	}
	return "private"
}

func normalizeEquipmentScope(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "global":
		return "global"
	case "override":
		return "override"
	default:
		return "private"
	}
}

func normalizeIntakeStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "approved", "merged", "rejected":
		return strings.ToLower(strings.TrimSpace(status))
	default:
		return "pending"
	}
}

func normalizeProgramEntryType(t string) string {
	if strings.EqualFold(strings.TrimSpace(t), "client_goal") {
		return "client_goal"
	}
	return "trainer_plan"
}

func normalizeSessionStatus(status string, completed bool) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "scheduled", "in_progress", "completed", "canceled", "rescheduled":
		return strings.ToLower(strings.TrimSpace(status))
	}
	if completed {
		return "completed"
	}
	return "scheduled"
}

func normalizeTrainingMode(mode string, inPerson bool) string {
	if strings.EqualFold(strings.TrimSpace(mode), "in_person") || inPerson {
		return "in_person"
	}
	return "independent"
}

func dbMessageChannel(ch string) string {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "email", "sms", "chat":
		return strings.ToLower(strings.TrimSpace(ch))
	default:
		return "chat"
	}
}

func normalizeMessagePriority(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "normal", "high", "in_workout":
		return strings.ToLower(strings.TrimSpace(p))
	default:
		return "normal"
	}
}

func normalizeMessageSenderRole(r string) string {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "client", "system":
		return strings.ToLower(strings.TrimSpace(r))
	default:
		return "trainer"
	}
}

func normalizeScheduledMessageScope(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "all", "group", "clients":
		return strings.ToLower(strings.TrimSpace(scope))
	default:
		return "clients"
	}
}

func normalizeScheduledMessageTrigger(kind string) string {
	if strings.EqualFold(strings.TrimSpace(kind), "before_workout") {
		return "before_workout"
	}
	return "fixed"
}

func normalizeFormCheckStatus(status string) string {
	if strings.EqualFold(strings.TrimSpace(status), "reviewed") {
		return "reviewed"
	}
	return "pending"
}

func normalizeReminderKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "session", "hydration", "nutrition", "checkin":
		return strings.ToLower(strings.TrimSpace(kind))
	default:
		return "session"
	}
}
