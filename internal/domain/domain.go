// Package domain implements the Fitness coaching application domain:
// global shell, profiles/groups/unlinked clients, omnichannel messages,
// reverse-chronological programs, calendar schedule & active workout mode,
// global/private workout library, global/override equipment catalog + AI intake,
// form checks, live WebRTC call hooks, and MCP tools.
package domain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/chat"
	"github.com/jaymart1983/homelab-ops/platform/pkg/comms"
	"github.com/jaymart1983/homelab-ops/platform/pkg/jobs"
	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
	"github.com/jaymart1983/homelab-ops/platform/pkg/rtc"
)

// Service owns the Fitness domain state and integrates with platform modules.
// All Issue #1-#7 collections are pre-initialized here so feature files can
// operate independently without editing domain.go.
type Service struct {
	deps      Dependencies
	gemini    *GeminiClient
	gymSearch *gymSearchService

	mu   sync.RWMutex
	dbMu sync.Mutex

	// Issue #1: Profiles, Groups, Login History, Trainer-Only Client Notes
	profiles     map[string]*Profile
	groups       map[string]*ClientGroup
	loginHistory map[string][]*LoginHistoryEntry
	trainerNotes map[string][]*TrainerClientNote

	// Issue #3: Omnichannel Messaging
	messageThreads    map[string]*MessageThread
	messages          map[string][]*Message
	scheduledMessages map[string]*ScheduledMessage

	// Issue #4: Programs, Reverse-Chronological Entries, Workout Groupings, Recurring Schedules & History
	programs                  map[string]*Program
	programEntries            map[string][]*ProgramEntry
	programWorkoutGroups      map[string][]*ProgramWorkoutGroup
	programRecurringSchedules map[string][]*ProgramRecurringSchedule
	programHistory            map[string][]*ProgramHistoryEvent

	// Issue #5: Scheduled Sessions & Workout Logs
	sessions    map[string]*ScheduledSession
	sessionLogs map[string][]*SessionWorkoutLog

	// Issue #6: Workout Library
	workouts map[string]*Workout

	// Issue #7: Equipment Inventory, Global/Override Catalog & AI Intake Queue
	equipment        map[string]*EquipmentItem
	equipmentCatalog map[string]*EquipmentCatalogItem
	equipmentIntake  map[string]*EquipmentIntakeItem

	// Legacy / Shared: Form Checks & Reminders
	formCheck map[string]*FormCheck
	reminders map[string]*Reminder
}

// Register creates the Fitness domain Service, seeds starter library data,
// wires omnichannel webhooks + AI assistant hooks + reminder jobs, and mounts HTTP + MCP routes.
func Register(mux *http.ServeMux, deps Dependencies) *Service {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	var apiKey, model string
	if deps.Config != nil {
		apiKey = deps.Config.GeminiAPIKey
		model = deps.Config.GeminiModel
	}
	svc := &Service{
		deps:              deps,
		gemini:            NewGeminiClient(apiKey, model),
		gymSearch:         newGymSearchService(),
		profiles:          make(map[string]*Profile),
		groups:            make(map[string]*ClientGroup),
		loginHistory:      make(map[string][]*LoginHistoryEntry),
		trainerNotes:      make(map[string][]*TrainerClientNote),
		messageThreads:    make(map[string]*MessageThread),
		messages:          make(map[string][]*Message),
		scheduledMessages: make(map[string]*ScheduledMessage),
		programs:                  make(map[string]*Program),
		programEntries:            make(map[string][]*ProgramEntry),
		programWorkoutGroups:      make(map[string][]*ProgramWorkoutGroup),
		programRecurringSchedules: make(map[string][]*ProgramRecurringSchedule),
		programHistory:            make(map[string][]*ProgramHistoryEvent),
		sessions:          make(map[string]*ScheduledSession),
		sessionLogs:       make(map[string][]*SessionWorkoutLog),
		workouts:          make(map[string]*Workout),
		equipment:         make(map[string]*EquipmentItem),
		equipmentCatalog:  make(map[string]*EquipmentCatalogItem),
		equipmentIntake:   make(map[string]*EquipmentIntakeItem),
		formCheck:         make(map[string]*FormCheck),
		reminders:         make(map[string]*Reminder),
	}
	if svc.deps.DB != nil {
		if err := svc.hydrateFromDB(context.Background()); err != nil {
			svc.deps.Logger.Error("fitness.persistence.startup_hydrate_failed", "err", err)
		}
		// Seed starter workouts and global equipment catalog only when the DB has none yet.
		seeded := svc.seedStarterLibraryIfEmpty()
		if seeded {
			if err := svc.flushAllToDB(context.Background()); err != nil {
				svc.deps.Logger.Error("fitness.persistence.seed_flush_failed", "err", err)
			}
		}
	} else {
		svc.seedStarterLibrary()
	}

	svc.wirePlatformHooks()

	apiMux := http.NewServeMux()
	svc.registerShellRoutes(apiMux)
	svc.registerAdminRoutes(apiMux)
	svc.registerTrainerNoteRoutes(apiMux)
	svc.registerWorkoutRoutes(apiMux)
	svc.registerProgramRoutes(apiMux)
	svc.registerScheduleRoutes(apiMux)
	svc.registerWorkListRoutes(apiMux)
	svc.registerEquipmentRoutes(apiMux)
	svc.registerGymSearchRoutes(apiMux)
	svc.registerMessageRoutes(apiMux)
	mux.Handle("/api/fitness/", svc.persistMiddleware(apiMux))

	svc.registerMCPTools()
	return svc
}

func (s *Service) seedStarterLibrary() {
	now := time.Now().UTC()
	s.profiles["trainer-default"] = &Profile{
		UserID:            "trainer-default",
		Email:             "coach@fitness.example.com",
		DisplayName:       "Coach Alex",
		Role:              "trainer",
		StatusBadge:       "Available",
		AvailableForCalls: true,
		PreferredChannels: []string{"app", "email", "sms"},
		UpdatedAt:         now,
	}

	starters := []Workout{
		{
			ID:                "wkt-goblet-squat",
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
			ID:                "wkt-db-rdl",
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
			ID:                "wkt-incline-press",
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
			ID:                "wkt-bodyweight-pushup",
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

	// Preload generic global equipment catalog items (Issue #7 baseline).
	genericEquip := []EquipmentCatalogItem{
		{ID: "eqcat-dumbbells", Scope: "global", Name: "Dumbbells", Category: "Free Weights", Description: "Fixed or adjustable dumbbells for unilateral and bilateral resistance training.", CreatedAt: now, UpdatedAt: now},
		{ID: "eqcat-kettlebell", Scope: "global", Name: "Kettlebell", Category: "Free Weights", Description: "Cast-iron or competition kettlebell for ballistic and strength movements.", CreatedAt: now, UpdatedAt: now},
		{ID: "eqcat-barbell", Scope: "global", Name: "Barbell & Plates", Category: "Free Weights", Description: "Standard Olympic barbell with weight plates.", CreatedAt: now, UpdatedAt: now},
		{ID: "eqcat-bench", Scope: "global", Name: "Adjustable Bench", Category: "Benches & Racks", Description: "Flat/incline/decline weight bench.", CreatedAt: now, UpdatedAt: now},
		{ID: "eqcat-jump-rope", Scope: "global", Name: "Jump Rope", Category: "Cardio", Description: "Speed or beaded jump rope for conditioning.", CreatedAt: now, UpdatedAt: now},
		{ID: "eqcat-mat", Scope: "global", Name: "Exercise Mat", Category: "Mobility", Description: "Cushioned floor mat for core work and stretching.", CreatedAt: now, UpdatedAt: now},
	}
	for i := range genericEquip {
		item := genericEquip[i]
		s.equipmentCatalog[item.ID] = &item
	}
}

// ensureProfile loads or creates a Profile for an authenticated user.
// If a trainer pre-added a client by matching email (or phone), the new user
// is automatically linked and assigned to that trainer. Otherwise, newly
// registered clients start as unlinked (looking for a trainer).
func (s *Service) ensureProfile(u *auth.User) *Profile {
	return s.ensureProfileWithRequest(u, nil)
}

func (s *Service) ensureProfileWithRequest(u *auth.User, r *http.Request) *Profile {
	var (
		snap              *Profile
		persistNeeded     bool
		syncAuthRole      bool
		syncAuthUserID    string
		syncAuthEmail     string
		syncAuthRoleValue string
		syncAuthName      string
	)

	s.mu.Lock()
	if p, ok := s.profiles[u.ID]; ok {
		if s.recordLoginLocked(u.ID, r) {
			persistNeeded = true
		}
		snap = s.cloneProfileWithLoginsLocked(p)
		s.mu.Unlock()
		if persistNeeded && s.deps.DB != nil {
			ctx := context.Background()
			if r != nil {
				ctx = r.Context()
			}
			if err := s.flushAllToDB(ctx); err != nil {
				s.deps.Logger.Error("fitness.persistence.login_flush_failed", "user_id", u.ID, "err", err)
			}
		}
		return snap
	}

	lowerEmail := strings.ToLower(strings.TrimSpace(u.Email))

	// Auto-Assignment / Pre-Provisioning: if a trainer or admin pre-added a client, trainer,
	// support, or admin record by email before first Google sign-in, link & preserve its role seamlessly.
	for oldID, existing := range s.profiles {
		if oldID != u.ID && isPreProvisionedID(oldID) && lowerEmail != "" && strings.ToLower(existing.Email) == lowerEmail {
			s.rekeyInvitedClientLocked(oldID, u, existing)
			// If env-bootstrapped admin email matches, ensure admin role is active.
			if isBootstrapAdminEmail(lowerEmail) && existing.Role != RoleAdmin {
				existing.Role = RoleAdmin
				existing.Unlinked = false
				existing.TrainerID = ""
			}
			s.recordLoginLocked(u.ID, r)
			snap = s.cloneProfileWithLoginsLocked(existing)
			persistNeeded = true
			syncAuthRole = true
			syncAuthUserID = existing.UserID
			syncAuthEmail = existing.Email
			syncAuthRoleValue = existing.Role
			syncAuthName = existing.DisplayName
			s.mu.Unlock()
			if s.deps.DB != nil {
				ctx := context.Background()
				if r != nil {
					ctx = r.Context()
				}
				if err := s.flushAllToDB(ctx); err != nil {
					s.deps.Logger.Error("fitness.persistence.rekey_flush_failed", "user_id", u.ID, "err", err)
				}
				if syncAuthRole {
					if err := s.syncAuthUserRoleToDB(ctx, syncAuthUserID, syncAuthEmail, syncAuthRoleValue, syncAuthName); err != nil {
						s.deps.Logger.Error("fitness.persistence.rekey_auth_role_sync_failed", "user_id", u.ID, "err", err)
					}
				}
			}
			return snap
		}
	}

	role := fitnessRoleFromAuthRole(u.Role, u.Email)
	name := u.DisplayName
	if name == "" {
		name = u.Email
	}

	trainerID := ""
	unlinked := false
	statusBadge := "On Track"
	if role == RoleClient {
		// Newly registered client who did not match any trainer's pre-added email/phone.
		unlinked = true
	} else if role == RoleAdmin || role == RoleTrainer {
		statusBadge = "Available"
	} else if role == RoleSupport {
		statusBadge = "Support"
	}

	p := &Profile{
		UserID:            u.ID,
		Email:             lowerEmail,
		DisplayName:       name,
		Role:              role,
		Address:           strings.TrimSpace(u.Profile.Address),
		PhoneNumber:       strings.TrimSpace(u.Profile.Phone),
		TrainerID:         trainerID,
		Unlinked:          unlinked,
		StatusBadge:       statusBadge,
		AvailableForCalls: role != RoleSupport,
		AIAutoReply:       false,
		PreferredChannels: []string{"app", "email", "sms"},
		UpdatedAt:         time.Now().UTC(),
	}
	s.profiles[u.ID] = p
	s.recordLoginLocked(u.ID, r)
	snap = s.cloneProfileWithLoginsLocked(p)
	persistNeeded = true
	s.mu.Unlock()

	if persistNeeded && s.deps.DB != nil {
		ctx := context.Background()
		if r != nil {
			ctx = r.Context()
		}
		if err := s.flushAllToDB(ctx); err != nil {
			s.deps.Logger.Error("fitness.persistence.profile_create_flush_failed", "user_id", u.ID, "err", err)
		}
	}

	if role == RoleClient && s.deps.Chat != nil {
		roomTrainer := trainerID
		if roomTrainer == "" {
			roomTrainer = "trainer-default"
		}
		s.deps.Chat.EnsureRoom(
			fmt.Sprintf("Coaching: %s", name),
			"coaching",
			u.ID,
			[]string{roomTrainer, u.ID},
			map[string]any{"client_id": u.ID},
		)
	}
	return snap
}

// rekeyInvitedClientLocked transfers a pre-added/pre-provisioned profile (oldID) to the real authenticated user ID.
func (s *Service) rekeyInvitedClientLocked(oldID string, u *auth.User, existing *Profile) {
	existing.UserID = u.ID
	if u.DisplayName != "" {
		existing.DisplayName = u.DisplayName
	}
	if u.Email != "" && existing.Email == "" {
		existing.Email = strings.ToLower(strings.TrimSpace(u.Email))
	}
	if existing.Role != RoleClient || existing.TrainerID != "" {
		existing.Unlinked = false
	}
	existing.UpdatedAt = time.Now().UTC()
	delete(s.profiles, oldID)
	s.profiles[u.ID] = existing

	// If a pre-provisioned trainer/admin rekeys on first login, update any clients assigned to oldID.
	for _, p := range s.profiles {
		if p.TrainerID == oldID {
			p.TrainerID = u.ID
		}
		if p.InvitedByTrainerID == oldID {
			p.InvitedByTrainerID = u.ID
		}
		for i, tid := range p.SharedWithTrainerIDs {
			if tid == oldID {
				p.SharedWithTrainerIDs[i] = u.ID
			}
		}
	}

	// Update any manual group membership referencing oldID.
	for _, g := range s.groups {
		if g.TrainerID == oldID {
			g.TrainerID = u.ID
		}
		for i, cid := range g.ClientIDs {
			if cid == oldID {
				g.ClientIDs[i] = u.ID
			}
		}
	}
	// Preserve any trainer-only client notes recorded before the client's first login.
	if notes, ok := s.trainerNotes[oldID]; ok && len(notes) > 0 {
		for _, n := range notes {
			n.ClientID = u.ID
		}
		s.trainerNotes[u.ID] = append(s.trainerNotes[u.ID], notes...)
		delete(s.trainerNotes, oldID)
	}
}

// autoAssignByPhoneLocked checks whether an unlinked client's phone number matches a trainer's
// pre-added client invite and automatically assigns the client to that trainer.
func (s *Service) autoAssignByPhoneLocked(p *Profile) bool {
	if p == nil || p.Role != "client" || !p.Unlinked || p.PhoneNumber == "" {
		return false
	}
	normPhone := normalizePhone(p.PhoneNumber)
	if normPhone == "" {
		return false
	}
	for inviteID, existing := range s.profiles {
		if inviteID == p.UserID || existing.Role != "client" || existing.TrainerID == "" {
			continue
		}
		if !strings.HasPrefix(inviteID, "cli-") && !strings.HasPrefix(inviteID, "inv-") {
			continue
		}
		if existing.PhoneNumber != "" && normalizePhone(existing.PhoneNumber) == normPhone {
			p.TrainerID = existing.TrainerID
			p.InvitedByTrainerID = existing.TrainerID
			p.Unlinked = false
			if p.Goals == "" && existing.Goals != "" {
				p.Goals = existing.Goals
			}
			if p.StatusNote == "" && existing.StatusNote != "" {
				p.StatusNote = existing.StatusNote
			}
			// Re-map any groups pointing to the placeholder invite ID.
			for _, g := range s.groups {
				for i, cid := range g.ClientIDs {
					if cid == inviteID {
						g.ClientIDs[i] = p.UserID
					}
				}
			}
			// Preserve any trainer-only client notes recorded on the placeholder invite.
			if notes, ok := s.trainerNotes[inviteID]; ok && len(notes) > 0 {
				for _, n := range notes {
					n.ClientID = p.UserID
				}
				s.trainerNotes[p.UserID] = append(s.trainerNotes[p.UserID], notes...)
				delete(s.trainerNotes, inviteID)
			}
			delete(s.profiles, inviteID)
			return true
		}
	}
	return false
}

func (s *Service) recordLoginLocked(userID string, r *http.Request) bool {
	if userID == "" {
		return false
	}
	now := time.Now().UTC()
	hist := s.loginHistory[userID]
	if len(hist) > 0 && now.Sub(hist[0].LoggedInAt) < 5*time.Minute {
		return false
	}
	ip := "127.0.0.1"
	ua := "Fitness Web App"
	if r != nil {
		if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); fwd != "" {
			ip = strings.TrimSpace(strings.Split(fwd, ",")[0])
		} else if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && host != "" {
			ip = host
		} else if r.RemoteAddr != "" {
			ip = r.RemoteAddr
		}
		if agent := strings.TrimSpace(r.Header.Get("User-Agent")); agent != "" {
			ua = agent
		}
	}
	entry := &LoginHistoryEntry{
		ID:         s.newEntityUUID("log-"),
		UserID:     userID,
		Provider:   "google",
		IPAddress:  ip,
		UserAgent:  ua,
		LoggedInAt: now,
	}
	s.loginHistory[userID] = append([]*LoginHistoryEntry{entry}, hist...)
	if len(s.loginHistory[userID]) > 25 {
		s.loginHistory[userID] = s.loginHistory[userID][:25]
	}
	return true
}

func (s *Service) cloneProfileWithLoginsLocked(p *Profile) *Profile {
	cp := cloneProfile(p)
	hist := s.loginHistory[p.UserID]
	if len(hist) > 0 {
		cp.LoginHistory = make([]LoginHistoryEntry, 0, len(hist))
		for _, h := range hist {
			cp.LoginHistory = append(cp.LoginHistory, *h)
		}
	}
	return cp
}

// canAccessClient checks capability-based multi-trainer ownership and explicit sharing rules:
//   - Support role NEVER has access to client-specific data.
//   - A client can access their own record.
//   - A managing trainer/admin (client.TrainerID == actor.UserID) has full access.
//   - Another trainer/admin has access ONLY if actor.UserID is in client.SharedWithTrainerIDs.
func (s *Service) canAccessClient(actor *Profile, clientID string) bool {
	if actor == nil || clientID == "" || !hasCapability(actor, CapClientData) {
		return false
	}
	if actor.UserID == clientID {
		return true
	}
	if !isCoachProfile(actor) {
		return false
	}
	s.mu.RLock()
	client, ok := s.profiles[clientID]
	s.mu.RUnlock()
	if !ok {
		return false
	}
	if client.TrainerID == actor.UserID {
		return true
	}
	return slices.Contains(client.SharedWithTrainerIDs, actor.UserID)
}

// canManageClientNotes enforces strict trainer/admin-only authorization for private client notes.
// Clients and support users can NEVER read or modify trainer notes — not even for their own clientID.
func (s *Service) canManageClientNotes(actor *Profile, clientID string) bool {
	if !isCoachProfile(actor) || clientID == "" || actor.UserID == clientID {
		return false
	}
	s.mu.RLock()
	client, ok := s.profiles[clientID]
	s.mu.RUnlock()
	if !ok || client.Role != RoleClient {
		return false
	}
	if client.TrainerID == actor.UserID {
		return true
	}
	return slices.Contains(client.SharedWithTrainerIDs, actor.UserID)
}

func (s *Service) accessibleClientIDs(actor *Profile) map[string]bool {
	out := make(map[string]bool)
	if actor == nil || !hasCapability(actor, CapClientData) {
		return out
	}
	if !isCoachProfile(actor) {
		out[actor.UserID] = true
		return out
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.Role != RoleClient || p.Unlinked {
			continue
		}
		if p.TrainerID == actor.UserID || slices.Contains(p.SharedWithTrainerIDs, actor.UserID) {
			out[p.UserID] = true
		}
	}
	return out
}

// deriveAutoGymGroupsLocked builds Automatic Gym Groups from assigned clients who share
// the same non-empty preferred_gym_name.
func (s *Service) deriveAutoGymGroupsLocked(trainer *Profile) []ClientGroup {
	if !isCoachProfile(trainer) {
		return []ClientGroup{}
	}
	byGym := make(map[string][]string)
	gymLabel := make(map[string]string)
	for _, p := range s.profiles {
		if p.Role != "client" || p.Unlinked {
			continue
		}
		if p.TrainerID != trainer.UserID && !slices.Contains(p.SharedWithTrainerIDs, trainer.UserID) {
			continue
		}
		gym := strings.TrimSpace(p.PreferredGymName)
		if gym == "" {
			continue
		}
		key := strings.ToLower(gym)
		byGym[key] = append(byGym[key], p.UserID)
		if _, exists := gymLabel[key]; !exists {
			gymLabel[key] = gym
		}
	}

	out := make([]ClientGroup, 0, len(byGym))
	for key, members := range byGym {
		slices.Sort(members)
		out = append(out, ClientGroup{
			ID:        "gym:" + key,
			TrainerID: trainer.UserID,
			Name:      gymLabel[key],
			Kind:      "gym",
			GymName:   gymLabel[key],
			ClientIDs: members,
		})
	}
	slices.SortFunc(out, func(a, b ClientGroup) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// resolveScopeClientIDs resolves optional ?client_id= or ?group_id= filters against the actor's
// accessible clients. Shared by all Wave 2 feature files.
func (s *Service) resolveScopeClientIDs(actor *Profile, clientID, groupID string) (map[string]bool, int, string) {
	clientID = strings.TrimSpace(clientID)
	groupID = strings.TrimSpace(groupID)
	if clientID != "" {
		if !s.canAccessClient(actor, clientID) {
			return nil, http.StatusForbidden, "forbidden: client not accessible"
		}
		return map[string]bool{clientID: true}, http.StatusOK, ""
	}
	allowed := s.accessibleClientIDs(actor)
	if groupID == "" || !isCoachProfile(actor) {
		return allowed, http.StatusOK, ""
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	scoped := make(map[string]bool)
	if strings.HasPrefix(groupID, "gym:") {
		for _, g := range s.deriveAutoGymGroupsLocked(actor) {
			if g.ID == groupID {
				for _, cid := range g.ClientIDs {
					if allowed[cid] {
						scoped[cid] = true
					}
				}
				return scoped, http.StatusOK, ""
			}
		}
		return scoped, http.StatusOK, ""
	}
	if g, ok := s.groups[groupID]; ok && g.TrainerID == actor.UserID {
		for _, cid := range g.ClientIDs {
			if allowed[cid] {
				scoped[cid] = true
			}
		}
		return scoped, http.StatusOK, ""
	}
	return nil, http.StatusNotFound, "group not found"
}

func (s *Service) wirePlatformHooks() {
	if s.deps.Comms != nil && s.deps.Chat != nil {
		s.deps.Comms.OnInbound(func(ctx context.Context, msg comms.InboundMessage) {
			client := s.findProfileByContact(msg.From)
			if client == nil {
				s.deps.Logger.Info("fitness.inbound.unmatched_sender", "channel", msg.Channel, "from", msg.From)
				return
			}
			trainerID := client.TrainerID
			if trainerID == "" {
				trainerID = "trainer-default"
			}
			pids := append([]string{trainerID, client.UserID}, client.SharedWithTrainerIDs...)
			room := s.deps.Chat.EnsureRoom(
				fmt.Sprintf("Coaching: %s", client.DisplayName),
				"coaching",
				client.UserID,
				pids,
				map[string]any{"client_id": client.UserID},
			)
			_, _ = s.deps.Chat.PostMessage(ctx, chat.Message{
				RoomID:       room.ID,
				SenderUserID: client.UserID,
				SenderName:   client.DisplayName,
				SenderRole:   "client",
				Channel:      string(msg.Channel),
				Body:         msg.Body,
				Status:       "sent",
				Metadata:     map[string]any{"inbound_from": msg.From, "subject": msg.Subject},
			})
		})
	}

	if s.deps.Chat != nil {
		s.deps.Chat.OnMessage(func(ctx context.Context, room *chat.Room, msg *chat.Message) {
			if msg.SenderRole != "client" || msg.AIGenerated {
				return
			}
			client := s.getProfile(msg.SenderUserID)
			if client == nil {
				return
			}
			trainerID := client.TrainerID
			if trainerID == "" {
				trainerID = "trainer-default"
			}

			history := s.deps.Chat.ListMessages(room.ID, false)
			var trainerSamples []string
			var recentLines []string
			for _, m := range history {
				if m.SenderRole == "trainer" && !m.AIGenerated && m.Body != "" {
					trainerSamples = append(trainerSamples, m.Body)
				}
				recentLines = append(recentLines, fmt.Sprintf("%s (%s): %s", m.SenderName, m.SenderRole, m.Body))
			}
			if len(trainerSamples) > 8 {
				trainerSamples = trainerSamples[len(trainerSamples)-8:]
			}
			if len(recentLines) > 10 {
				recentLines = recentLines[len(recentLines)-10:]
			}

			clientCtx := s.buildClientContextString(client.UserID)
			replyText, err := s.gemini.DraftTrainerReply(
				ctx,
				trainerSamples,
				clientCtx,
				strings.Join(recentLines, "\n"),
				msg.Body,
			)
			if err != nil || strings.TrimSpace(replyText) == "" {
				return
			}

			status := "draft"
			senderName := "Trainer AI Draft"
			if client.AIAutoReply {
				status = "sent"
				senderName = "Coach AI Assistant"
			}

			posted, err := s.deps.Chat.PostMessage(ctx, chat.Message{
				RoomID:       room.ID,
				SenderUserID: trainerID,
				SenderName:   senderName,
				SenderRole:   "trainer",
				Channel:      msg.Channel,
				Body:         replyText,
				Status:       status,
				AIGenerated:  true,
			})
			if err == nil && status == "sent" && s.deps.Comms != nil {
				s.forwardReplyToChannel(ctx, client, msg.Channel, posted.Body)
			}
		})
	}

	if s.deps.RTC != nil && s.deps.Notify != nil {
		s.deps.RTC.OnRing(func(ctx context.Context, call *rtc.Call) {
			s.deps.Notify.Send(ctx, notify.Notification{
				UserID:  call.CalleeID,
				Title:   fmt.Sprintf("Live Video Call from %s", call.CallerName),
				Body:    call.Context,
				LinkURL: "/messages",
				Level:   "info",
			})
		})
	}

	if s.deps.Scheduler != nil {
		s.deps.Scheduler.Register(jobs.Job{
			Name:     "fitness-reminders",
			Interval: time.Minute,
			Run: func(ctx context.Context) error {
				s.dispatchDueReminders(ctx, time.Now())
				return nil
			},
		})
		if s.deps.Comms != nil {
			s.deps.Scheduler.Register(jobs.Job{
				Name:     "fitness-gmail-replies",
				Interval: time.Minute,
				Run: func(ctx context.Context) error {
					return s.deps.Comms.PollLinkedGmailReplies(ctx)
				},
			})
		}
	}
}

func (s *Service) forwardReplyToChannel(ctx context.Context, client *Profile, channel, body string) {
	if s.deps.Comms == nil || client == nil {
		return
	}
	trainerID := client.TrainerID
	switch comms.Channel(channel) {
	case comms.ChannelSMS:
		if client.PhoneNumber != "" && !client.OptOutSMS {
			_, _ = s.deps.Comms.Send(ctx, comms.OutboundMessage{Channel: comms.ChannelSMS, To: client.PhoneNumber, Body: body})
		}
	case comms.ChannelEmail:
		if client.Email != "" && !client.OptOutEmail {
			_, _ = s.deps.Comms.SendEmailAsUser(ctx, trainerID, comms.OutboundMessage{Channel: comms.ChannelEmail, To: client.Email, Subject: "Message from your Fitness Trainer", Body: body})
		}
	}
}

func (s *Service) dispatchDueReminders(ctx context.Context, now time.Time) {
	hhmm := now.Format("15:04")
	day := now.Format("Mon")

	s.mu.Lock()
	var due []*Reminder
	for _, r := range s.reminders {
		if !r.Active || r.ScheduleTime != hhmm {
			continue
		}
		if len(r.DaysOfWeek) > 0 && !slices.Contains(r.DaysOfWeek, day) {
			continue
		}
		if r.LastSentAt != nil && now.Sub(*r.LastSentAt) < 2*time.Minute {
			continue
		}
		ts := now.UTC()
		r.LastSentAt = &ts
		cp := *r
		due = append(due, &cp)
	}
	s.mu.Unlock()

	if len(due) > 0 && s.deps.DB != nil {
		if err := s.flushAllToDB(ctx); err != nil {
			s.deps.Logger.Error("fitness.persistence.reminder_flush_failed", "err", err)
		}
	}

	for _, rem := range due {
		s.sendReminder(ctx, rem)
	}
}

func (s *Service) sendReminder(ctx context.Context, rem *Reminder) {
	client := s.getProfile(rem.ClientID)
	if client == nil {
		return
	}
	for _, ch := range rem.Channels {
		switch strings.ToLower(ch) {
		case "sms":
			if s.deps.Comms != nil && client.PhoneNumber != "" && !client.OptOutSMS {
				_, _ = s.deps.Comms.Send(ctx, comms.OutboundMessage{
					Channel: comms.ChannelSMS,
					To:      client.PhoneNumber,
					Body:    fmt.Sprintf("[%s] %s — Reply directly to message your coach.", rem.Title, rem.Message),
				})
			}
		case "email":
			if s.deps.Comms != nil && client.Email != "" && !client.OptOutEmail {
				_, _ = s.deps.Comms.SendEmailAsUser(ctx, rem.TrainerID, comms.OutboundMessage{
					Channel: comms.ChannelEmail,
					To:      client.Email,
					Subject: "Fitness Reminder: " + rem.Title,
					Body:    rem.Message + "\n\nReply directly to this email to message your trainer.",
				})
			}
		case "push", "app":
			if s.deps.Notify != nil && !client.OptOutChat {
				s.deps.Notify.Send(ctx, notify.Notification{
					UserID:  client.UserID,
					Title:   rem.Title,
					Body:    rem.Message,
					LinkURL: "/",
					Level:   "info",
				})
			}
		}
	}
}

// workoutMatchesClientEquipment returns true if the workout requires no equipment OR every
// required equipment tag fuzzy-matches at least one item in the client's available equipment.
func workoutMatchesClientEquipment(w *Workout, clientEquip []*EquipmentItem) bool {
	if len(w.RequiredEquipment) == 0 {
		return true
	}
	if len(clientEquip) == 0 {
		return false
	}
	for _, req := range w.RequiredEquipment {
		reqNorm := normalizeEquipToken(req)
		matched := false
		for _, eq := range clientEquip {
			eqNorm := normalizeEquipToken(eq.Name + " " + eq.Category + " " + eq.Details)
			if strings.Contains(eqNorm, reqNorm) || strings.Contains(reqNorm, normalizeEquipToken(eq.Name)) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func normalizeEquipToken(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, "s")
	return s
}

func (s *Service) registerMCPTools() {
	if s.deps.MCP == nil {
		return
	}
	s.deps.MCP.RegisterTool(mcp.ToolDefinition{
		Name:          "fitness_summary",
		Description:   "Return high-level counts of workouts, programs, scheduled sessions, equipment, and pending form checks.",
		RequiredScope: mcp.ScopeRead,
		Handler: func(_ context.Context, p *mcp.Principal, _ json.RawMessage) (any, error) {
			s.mu.RLock()
			defer s.mu.RUnlock()
			return map[string]any{
				"app":         "Fitness",
				"user_id":     p.UserID,
				"workouts":    len(s.workouts),
				"programs":    len(s.programs),
				"sessions":    len(s.sessions),
				"equipment":   len(s.equipment),
				"form_checks": len(s.formCheck),
				"reminders":   len(s.reminders),
			}, nil
		},
	})
	s.deps.MCP.RegisterTool(mcp.ToolDefinition{
		Name:          "fitness_list_workouts",
		Description:   "List all workouts in the trainer's workout library with coaching cues and required equipment.",
		RequiredScope: mcp.ScopeRead,
		Handler: func(_ context.Context, _ *mcp.Principal, _ json.RawMessage) (any, error) {
			s.mu.RLock()
			defer s.mu.RUnlock()
			out := make([]*Workout, 0, len(s.workouts))
			for _, w := range s.workouts {
				cp := *w
				out = append(out, &cp)
			}
			return out, nil
		},
	})
	s.deps.MCP.RegisterTool(mcp.ToolDefinition{
		Name:          "fitness_get_equipment",
		Description:   "List a client's available gym/home equipment parsed from facility photos/videos.",
		RequiredScope: mcp.ScopeRead,
		Handler: func(_ context.Context, _ *mcp.Principal, _ json.RawMessage) (any, error) {
			s.mu.RLock()
			defer s.mu.RUnlock()
			out := make([]*EquipmentItem, 0, len(s.equipment))
			for _, eq := range s.equipment {
				cp := *eq
				out = append(out, &cp)
			}
			return out, nil
		},
	})
}

func (s *Service) getProfile(userID string) *Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if p, ok := s.profiles[userID]; ok {
		return cloneProfile(p)
	}
	return nil
}

func (s *Service) findProfileByContact(from string) *Profile {
	norm := strings.ToLower(strings.TrimSpace(from))
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.Email != "" && strings.ToLower(p.Email) == norm {
			return cloneProfile(p)
		}
		if p.PhoneNumber != "" && normalizePhone(p.PhoneNumber) == normalizePhone(norm) {
			return cloneProfile(p)
		}
	}
	return nil
}

func (s *Service) buildClientContextString(clientID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var sb strings.Builder
	if p, ok := s.profiles[clientID]; ok {
		sb.WriteString("Client: " + p.DisplayName)
		if p.Goals != "" {
			sb.WriteString(" | Goals: " + p.Goals)
		}
		sb.WriteString("\n")
	}
	var eqNames []string
	for _, eq := range s.equipment {
		if eq.ClientID == clientID {
			eqNames = append(eqNames, eq.Name)
		}
	}
	if len(eqNames) > 0 {
		sb.WriteString("Available Equipment: " + strings.Join(eqNames, ", ") + "\n")
	}
	for _, prg := range s.programs {
		if prg.ClientID == clientID && prg.Active {
			sb.WriteString(fmt.Sprintf("Active Program: %s (%d weeks, goal: %s)\n", prg.Name, prg.Weeks, prg.Goal))
		}
	}
	return sb.String()
}

func cloneProfile(p *Profile) *Profile {
	cp := *p
	cp.PreferredChannels = append([]string(nil), p.PreferredChannels...)
	cp.SharedWithTrainerIDs = append([]string(nil), p.SharedWithTrainerIDs...)
	cp.LoginHistory = append([]LoginHistoryEntry(nil), p.LoginHistory...)
	cp.GymMedia = append([]GymMediaItem(nil), p.GymMedia...)
	if p.PreferredGymLat != nil {
		v := *p.PreferredGymLat
		cp.PreferredGymLat = &v
	}
	if p.PreferredGymLng != nil {
		v := *p.PreferredGymLng
		cp.PreferredGymLng = &v
	}
	if p.HealthDisclaimerAcceptedAt != nil {
		v := *p.HealthDisclaimerAcceptedAt
		cp.HealthDisclaimerAcceptedAt = &v
	}
	if p.OnboardingCompletedAt != nil {
		v := *p.OnboardingCompletedAt
		cp.OnboardingCompletedAt = &v
	}
	return &cp
}

// HealthDisclaimerText is the mandatory non-HIPAA privacy notice presented to clients
// before saving health concerns and medical considerations.
const HealthDisclaimerText = "Privacy Notice: This app is not HIPAA-certified. Every effort is taken to keep your health information completely private and safe, and it is shared only with your assigned trainer and authorized administrators."

// canViewHealthConcerns enforces strict RBAC for health_concerns & medical considerations:
// visible ONLY to the client themselves, their assigned/shared trainer, and authorized admins.
// Strictly DENIED to the support role, other clients, and unassigned trainers.
func canViewHealthConcerns(actor, target *Profile) bool {
	if actor == nil || target == nil {
		return false
	}
	if isSupportProfile(actor) {
		return false
	}
	if actor.UserID == target.UserID {
		return true
	}
	if isAdminProfile(actor) {
		return true
	}
	if !isCoachProfile(actor) {
		return false
	}
	if target.Role != RoleClient || target.Unlinked || target.TrainerID == "" {
		return false
	}
	return target.TrainerID == actor.UserID || slices.Contains(target.SharedWithTrainerIDs, actor.UserID)
}

func sanitizeProfileForViewer(actor, target *Profile) *Profile {
	cp := cloneProfile(target)
	if !canViewHealthConcerns(actor, target) {
		cp.HealthConcerns = ""
		cp.HealthDisclaimerAcceptedAt = nil
	}
	return cp
}

func normalizeGymType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "commercial":
		return "commercial"
	case "home":
		return "home"
	default:
		return ""
	}
}

func sanitizeGymMediaItems(items []GymMediaItem) []GymMediaItem {
	out := make([]GymMediaItem, 0, len(items))
	now := time.Now().UTC()
	seen := make(map[string]bool)
	for _, it := range items {
		assetID := strings.TrimSpace(it.AssetID)
		if assetID == "" || seen[assetID] {
			continue
		}
		seen[assetID] = true
		kind := strings.ToLower(strings.TrimSpace(it.Kind))
		if kind != "video" {
			kind = "image"
		}
		id := strings.TrimSpace(it.ID)
		if id == "" {
			id = "gmed-" + newID()[:10]
		}
		created := it.CreatedAt
		if created.IsZero() {
			created = now
		}
		out = append(out, GymMediaItem{
			ID:        id,
			AssetID:   assetID,
			Kind:      kind,
			Caption:   strings.TrimSpace(it.Caption),
			CreatedAt: created.UTC(),
		})
	}
	return out
}

func (s *Service) assignedTrainerSummaryLocked(client *Profile) *AssignedTrainerSummary {
	if client == nil || client.Role != RoleClient || client.Unlinked || client.TrainerID == "" {
		return nil
	}
	tr, ok := s.profiles[client.TrainerID]
	if !ok {
		return nil
	}
	return &AssignedTrainerSummary{
		UserID:        tr.UserID,
		DisplayName:   tr.DisplayName,
		Email:         tr.Email,
		AvatarAssetID: tr.AvatarAssetID,
		StatusBadge:   tr.StatusBadge,
	}
}

func (s *Service) clientHasEquipmentLocked(clientID string) bool {
	for _, eq := range s.equipment {
		if eq.ClientID == clientID {
			return true
		}
	}
	return false
}

func (s *Service) computeOnboardingStatusLocked(p *Profile) OnboardingStatus {
	if p == nil {
		return OnboardingStatus{TotalCount: 4, HealthDisclaimerText: HealthDisclaimerText}
	}
	profileComplete := strings.TrimSpace(p.DisplayName) != "" &&
		(strings.TrimSpace(p.PhoneNumber) != "" || strings.TrimSpace(p.Address) != "")
	goalsComplete := strings.TrimSpace(p.Goals) != ""
	healthComplete := p.HealthDisclaimerAcceptedAt != nil
	gymComplete := normalizeGymType(p.GymType) != "" ||
		strings.TrimSpace(p.PreferredGymName) != "" ||
		strings.TrimSpace(p.PreferredGymAddress) != "" ||
		len(p.GymMedia) > 0 ||
		s.clientHasEquipmentLocked(p.UserID)

	count := 0
	for _, ok := range []bool{profileComplete, goalsComplete, healthComplete, gymComplete} {
		if ok {
			count++
		}
	}
	var completedAt *time.Time
	if p.OnboardingCompletedAt != nil {
		v := *p.OnboardingCompletedAt
		completedAt = &v
	}
	return OnboardingStatus{
		CompletedCount:       count,
		TotalCount:           4,
		ProfileComplete:      profileComplete,
		GoalsComplete:        goalsComplete,
		HealthComplete:       healthComplete,
		GymComplete:          gymComplete,
		CompletedAt:          completedAt,
		HealthDisclaimerText: HealthDisclaimerText,
	}
}

func (s *Service) refreshOnboardingCompletedLocked(p *Profile) OnboardingStatus {
	st := s.computeOnboardingStatusLocked(p)
	if st.CompletedCount == st.TotalCount {
		if p.OnboardingCompletedAt == nil {
			now := time.Now().UTC()
			p.OnboardingCompletedAt = &now
			st.CompletedAt = &now
		}
	}
	return st
}

// transferIntakeThreadsLocked re-assigns pre-match intake message threads & messages
// for clientID to newTrainerID so the entire pre-match conversation stays visible once matched.
func (s *Service) transferIntakeThreadsLocked(clientID, newTrainerID string) {
	if clientID == "" || newTrainerID == "" {
		return
	}
	for _, th := range s.messageThreads {
		if th.ClientID != clientID {
			continue
		}
		if th.TrainerID == "" || th.TrainerID == "intake-queue" || th.TrainerID == "trainer-default" {
			th.TrainerID = newTrainerID
		}
		for _, m := range s.messages[th.ID] {
			if m.TrainerID == "" || m.TrainerID == "intake-queue" || m.TrainerID == "trainer-default" {
				m.TrainerID = newTrainerID
			}
		}
	}
}

func normalizePhone(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	digits := b.String()
	if len(digits) == 11 && digits[0] == '1' {
		digits = digits[1:]
	}
	return digits
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
