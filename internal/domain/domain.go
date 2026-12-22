// Package domain implements the Fitness coaching application domain:
// multi-trainer & multi-client ownership + sharing, workout library & multi-clip video studio,
// training programs & schedule, zero-typing AI equipment scanning, form check evaluation,
// trainer AI copilot (draft-and-approve + per-client auto-reply), two-way SMS/Email reminders,
// live WebRTC call hooks, and MCP tools.
package domain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/chat"
	"github.com/jaymart1983/modular-web-app-platform/pkg/comms"
	"github.com/jaymart1983/modular-web-app-platform/pkg/config"
	"github.com/jaymart1983/modular-web-app-platform/pkg/jobs"
	"github.com/jaymart1983/modular-web-app-platform/pkg/mcp"
	"github.com/jaymart1983/modular-web-app-platform/pkg/media"
	"github.com/jaymart1983/modular-web-app-platform/pkg/notify"
	"github.com/jaymart1983/modular-web-app-platform/pkg/rtc"
)

// Dependencies bundles the platform services wired into the Fitness domain.
type Dependencies struct {
	Config    *config.Config
	Auth      *auth.Service
	MCP       *mcp.Server
	Media     *media.Store
	Chat      *chat.Service
	Comms     *comms.Service
	RTC       *rtc.Service
	Notify    *notify.Service
	Scheduler *jobs.Scheduler
	Logger    *slog.Logger
}

// Profile holds trainer/client role, contact info, ownership, sharing, status, and AI settings.
type Profile struct {
	UserID               string    `json:"user_id"`
	Email                string    `json:"email"`
	DisplayName          string    `json:"display_name"`
	Role                 string    `json:"role"` // "trainer" | "client"
	PhoneNumber          string    `json:"phone_number"`
	TrainerID            string    `json:"trainer_id,omitempty"`
	SharedWithTrainerIDs []string  `json:"shared_with_trainer_ids,omitempty"`
	StatusBadge          string    `json:"status_badge"` // "On Track", "Needs Check-In", "Form Review", "Paused"
	StatusNote           string    `json:"status_note,omitempty"`
	AvailableForCalls    bool      `json:"available_for_calls"`
	AIAutoReply          bool      `json:"ai_auto_reply"`
	PreferredChannels    []string  `json:"preferred_channels"`
	Goals                string    `json:"goals,omitempty"`
	Notes                string    `json:"notes,omitempty"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// ClientRosterEntry is the trainer-facing summary card for a client in the right-hand roster.
type ClientRosterEntry struct {
	UserID               string   `json:"user_id"`
	DisplayName          string   `json:"display_name"`
	Email                string   `json:"email,omitempty"`
	PhoneNumber          string   `json:"phone_number,omitempty"`
	TrainerID            string   `json:"trainer_id"`
	TrainerName          string   `json:"trainer_name"`
	SharedWithTrainerIDs []string `json:"shared_with_trainer_ids,omitempty"`
	StatusBadge          string   `json:"status_badge"`
	StatusNote           string   `json:"status_note"`
	Goals                string   `json:"goals,omitempty"`
	AIAutoReply          bool     `json:"ai_auto_reply"`
	CanAccess            bool     `json:"can_access"`
	IsOwner              bool     `json:"is_owner"`
	RoomID               string   `json:"room_id,omitempty"`
	EquipmentCount       int      `json:"equipment_count"`
	PendingChecks        int      `json:"pending_checks"`
	UpcomingSessions     int      `json:"upcoming_sessions"`
}

// NotificationItem represents an actionable client alert in the trainer's top-bar bell dropdown.
type NotificationItem struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // "message" | "form_check"
	ClientID   string    `json:"client_id"`
	ClientName string    `json:"client_name"`
	RoomID     string    `json:"room_id,omitempty"`
	Title      string    `json:"title"`
	Snippet    string    `json:"snippet"`
	Channel    string    `json:"channel,omitempty"`
	LinkURL    string    `json:"link_url"`
	CreatedAt  time.Time `json:"created_at"`
}

// Workout represents an item in the trainer's reusable workout library.
type Workout struct {
	ID                string         `json:"id"`
	TrainerID         string         `json:"trainer_id"`
	Title             string         `json:"title"`
	Description       string         `json:"description"`
	Category          string         `json:"category"`
	Difficulty        string         `json:"difficulty"`
	CoachingCues      []string       `json:"coaching_cues"`
	RequiredEquipment []string       `json:"required_equipment"`
	VideoAssetID      string         `json:"video_asset_id,omitempty"`
	ThumbnailAssetID  string         `json:"thumbnail_asset_id,omitempty"`
	EditProjectJSON   map[string]any `json:"edit_project_json,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
}

// Program represents a multi-week training plan assigned to a client.
type Program struct {
	ID        string    `json:"id"`
	TrainerID string    `json:"trainer_id"`
	ClientID  string    `json:"client_id"`
	Name      string    `json:"name"`
	Goal      string    `json:"goal"`
	Weeks     int       `json:"weeks"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
}

// ScheduledSession represents a workout scheduled on a client's calendar.
type ScheduledSession struct {
	ID                string     `json:"id"`
	ProgramID         string     `json:"program_id,omitempty"`
	ClientID          string     `json:"client_id"`
	TrainerID         string     `json:"trainer_id"`
	WorkoutID         string     `json:"workout_id,omitempty"`
	WorkoutTitle      string     `json:"workout_title"`
	ScheduledDate     string     `json:"scheduled_date"` // YYYY-MM-DD
	SetsReps          string     `json:"sets_reps"`
	Notes             string     `json:"notes"`
	Completed         bool       `json:"completed"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
	FormCheckMediaIDs []string   `json:"form_check_media_ids,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
}

// EquipmentItem represents a piece of gym/home equipment available to a client.
type EquipmentItem struct {
	ID           string    `json:"id"`
	ClientID     string    `json:"client_id"`
	Name         string    `json:"name"`
	Category     string    `json:"category"`
	Details      string    `json:"details"`
	PhotoAssetID string    `json:"photo_asset_id,omitempty"`
	DetectedByAI bool      `json:"detected_by_ai"`
	Confirmed    bool      `json:"confirmed"`
	CreatedAt    time.Time `json:"created_at"`
}

// FormCheck represents a client-uploaded photo/video evaluated by AI and the trainer.
type FormCheck struct {
	ID              string     `json:"id"`
	ClientID        string     `json:"client_id"`
	TrainerID       string     `json:"trainer_id"`
	WorkoutID       string     `json:"workout_id,omitempty"`
	WorkoutTitle    string     `json:"workout_title"`
	SessionID       string     `json:"session_id,omitempty"`
	MediaAssetID    string     `json:"media_asset_id"`
	ClientNotes     string     `json:"client_notes"`
	AIEvaluation    string     `json:"ai_evaluation"`
	TrainerFeedback string     `json:"trainer_feedback"`
	Status          string     `json:"status"` // "pending" | "reviewed"
	CreatedAt       time.Time  `json:"created_at"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
}

// Reminder represents a recurring or scheduled SMS/Email/Push reminder built by the trainer.
type Reminder struct {
	ID           string     `json:"id"`
	TrainerID    string     `json:"trainer_id"`
	ClientID     string     `json:"client_id"`
	Kind         string     `json:"kind"` // "session" | "hydration" | "nutrition" | "checkin"
	Title        string     `json:"title"`
	Message      string     `json:"message"`
	ScheduleTime string     `json:"schedule_time"` // HH:MM
	DaysOfWeek   []string   `json:"days_of_week"`
	Channels     []string   `json:"channels"` // "sms", "email", "push"
	Active       bool       `json:"active"`
	LastSentAt   *time.Time `json:"last_sent_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// Service owns the Fitness domain state and integrates with platform modules.
type Service struct {
	deps   Dependencies
	gemini *GeminiClient

	mu        sync.RWMutex
	profiles  map[string]*Profile
	workouts  map[string]*Workout
	programs  map[string]*Program
	sessions  map[string]*ScheduledSession
	equipment map[string]*EquipmentItem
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
		deps:      deps,
		gemini:    NewGeminiClient(apiKey, model),
		profiles:  make(map[string]*Profile),
		workouts:  make(map[string]*Workout),
		programs:  make(map[string]*Program),
		sessions:  make(map[string]*ScheduledSession),
		equipment: make(map[string]*EquipmentItem),
		formCheck: make(map[string]*FormCheck),
		reminders: make(map[string]*Reminder),
	}
	svc.seedStarterLibrary()
	svc.wirePlatformHooks()
	svc.registerHTTPRoutes(mux)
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

func (s *Service) ensureProfile(u *auth.User) *Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.profiles[u.ID]; ok {
		return cloneProfile(p)
	}
	// If a trainer pre-created a client record by email before the client's first Google sign-in,
	// link that record to the authenticated user ID seamlessly.
	lowerEmail := strings.ToLower(strings.TrimSpace(u.Email))
	for oldID, existing := range s.profiles {
		if existing.Role == "client" && existing.Email != "" && strings.ToLower(existing.Email) == lowerEmail && oldID != u.ID {
			existing.UserID = u.ID
			if u.DisplayName != "" {
				existing.DisplayName = u.DisplayName
			}
			delete(s.profiles, oldID)
			s.profiles[u.ID] = existing
			return cloneProfile(existing)
		}
	}

	role := "client"
	if u.Role == "admin" {
		role = "trainer"
	}
	name := u.DisplayName
	if name == "" {
		name = u.Email
	}
	p := &Profile{
		UserID:            u.ID,
		Email:             lowerEmail,
		DisplayName:       name,
		Role:              role,
		TrainerID:         "trainer-default",
		StatusBadge:       "On Track",
		AvailableForCalls: true,
		AIAutoReply:       false,
		PreferredChannels: []string{"app", "email", "sms"},
		UpdatedAt:         time.Now().UTC(),
	}
	s.profiles[u.ID] = p

	if role == "client" && s.deps.Chat != nil {
		s.deps.Chat.EnsureRoom(
			fmt.Sprintf("Coaching: %s", name),
			"coaching",
			u.ID,
			[]string{"trainer-default", u.ID},
			map[string]any{"client_id": u.ID},
		)
	}
	return cloneProfile(p)
}

// canAccessClient checks multi-trainer ownership and explicit sharing rules:
//   - A client can access their own record.
//   - A managing trainer (client.TrainerID == actor.UserID) has full access.
//   - Another trainer has access ONLY if actor.UserID is in client.SharedWithTrainerIDs.
func (s *Service) canAccessClient(actor *Profile, clientID string) bool {
	if actor == nil || clientID == "" {
		return false
	}
	if actor.UserID == clientID {
		return true
	}
	if actor.Role != "trainer" {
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

func (s *Service) accessibleClientIDs(actor *Profile) map[string]bool {
	out := make(map[string]bool)
	if actor == nil {
		return out
	}
	if actor.Role != "trainer" {
		out[actor.UserID] = true
		return out
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.Role != "client" {
			continue
		}
		if p.TrainerID == actor.UserID || slices.Contains(p.SharedWithTrainerIDs, actor.UserID) {
			out[p.UserID] = true
		}
	}
	return out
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
				LinkURL: "/chat",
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
		if client.PhoneNumber != "" {
			_, _ = s.deps.Comms.Send(ctx, comms.OutboundMessage{Channel: comms.ChannelSMS, To: client.PhoneNumber, Body: body})
		}
	case comms.ChannelEmail:
		if client.Email != "" {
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
			if s.deps.Comms != nil && client.PhoneNumber != "" {
				_, _ = s.deps.Comms.Send(ctx, comms.OutboundMessage{
					Channel: comms.ChannelSMS,
					To:      client.PhoneNumber,
					Body:    fmt.Sprintf("[%s] %s — Reply directly to message your coach.", rem.Title, rem.Message),
				})
			}
		case "email":
			if s.deps.Comms != nil && client.Email != "" {
				_, _ = s.deps.Comms.SendEmailAsUser(ctx, rem.TrainerID, comms.OutboundMessage{
					Channel: comms.ChannelEmail,
					To:      client.Email,
					Subject: "Fitness Reminder: " + rem.Title,
					Body:    rem.Message + "\n\nReply directly to this email to message your trainer.",
				})
			}
		case "push", "app":
			if s.deps.Notify != nil {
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

func (s *Service) registerHTTPRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	// Summary (optionally scoped to ?client_id=...)
	mux.Handle("GET /api/fitness/summary", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		prof := s.ensureProfile(u)
		clientFilter := strings.TrimSpace(r.URL.Query().Get("client_id"))
		if clientFilter != "" && !s.canAccessClient(prof, clientFilter) {
			http.Error(w, "forbidden: client not shared with you", http.StatusForbidden)
			return
		}
		allowed := s.accessibleClientIDs(prof)
		if clientFilter != "" {
			allowed = map[string]bool{clientFilter: true}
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
		s.mu.RUnlock()

		var commsProviders map[comms.Channel]string
		if s.deps.Comms != nil {
			commsProviders = s.deps.Comms.ProviderStatus()
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"app":             "Fitness",
			"slug":            "fitness",
			"profile":         prof,
			"workout_count":   workoutCount,
			"program_count":   programCount,
			"session_count":   sessionCount,
			"equipment_count": equipCount,
			"pending_checks":  pendingChecks,
			"comms_providers": commsProviders,
		})
	})))

	// Multi-Trainer Client Roster & Directory (my_clients + other_clients + trainers)
	mux.Handle("GET /api/fitness/clients", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if me.Role != "trainer" {
			writeJSON(w, http.StatusOK, map[string]any{
				"my_clients":    []ClientRosterEntry{},
				"other_clients": []ClientRosterEntry{},
				"trainers":      []*Profile{},
			})
			return
		}

		s.mu.RLock()
		myClients := make([]ClientRosterEntry, 0)
		otherClients := make([]ClientRosterEntry, 0)
		trainers := make([]*Profile, 0)

		for _, p := range s.profiles {
			if p.Role == "trainer" {
				trainers = append(trainers, cloneProfile(p))
				continue
			}
			trainerName := "Trainer"
			if tProf, ok := s.profiles[p.TrainerID]; ok {
				trainerName = tProf.DisplayName
			}
			isOwner := p.TrainerID == me.UserID
			canAccess := isOwner || slices.Contains(p.SharedWithTrainerIDs, me.UserID)

			entry := ClientRosterEntry{
				UserID:      p.UserID,
				DisplayName: p.DisplayName,
				TrainerID:   p.TrainerID,
				TrainerName: trainerName,
				StatusBadge: p.StatusBadge,
				CanAccess:   canAccess,
				IsOwner:     isOwner,
			}
			if canAccess {
				entry.Email = p.Email
				entry.PhoneNumber = p.PhoneNumber
				entry.SharedWithTrainerIDs = append([]string(nil), p.SharedWithTrainerIDs...)
				entry.StatusNote = p.StatusNote
				entry.Goals = p.Goals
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
					if ses.ClientID == p.UserID && !ses.Completed {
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
		s.mu.RUnlock()

		slices.SortFunc(myClients, func(a, b ClientRosterEntry) int { return strings.Compare(a.DisplayName, b.DisplayName) })
		slices.SortFunc(otherClients, func(a, b ClientRosterEntry) int { return strings.Compare(a.DisplayName, b.DisplayName) })
		writeJSON(w, http.StatusOK, map[string]any{
			"my_clients":    myClients,
			"other_clients": otherClients,
			"trainers":      trainers,
		})
	})))

	// Trainer adds a new client -> auto-assigned to that trainer!
	mux.Handle("POST /api/fitness/clients", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if me.Role != "trainer" {
			http.Error(w, "only trainers can add clients", http.StatusForbidden)
			return
		}
		var req struct {
			DisplayName string `json:"display_name"`
			Email       string `json:"email"`
			PhoneNumber string `json:"phone_number"`
			Goals       string `json:"goals"`
			StatusBadge string `json:"status_badge"`
			StatusNote  string `json:"status_note"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.DisplayName) == "" {
			http.Error(w, "display_name is required", http.StatusBadRequest)
			return
		}
		badge := strings.TrimSpace(req.StatusBadge)
		if badge == "" {
			badge = "On Track"
		}
		clientID := "cli-" + newID()[:12]
		now := time.Now().UTC()
		prof := &Profile{
			UserID:            clientID,
			Email:             strings.ToLower(strings.TrimSpace(req.Email)),
			DisplayName:       strings.TrimSpace(req.DisplayName),
			Role:              "client",
			PhoneNumber:       strings.TrimSpace(req.PhoneNumber),
			TrainerID:         me.UserID, // Auto-assigned to the creating trainer!
			StatusBadge:       badge,
			StatusNote:        strings.TrimSpace(req.StatusNote),
			Goals:             strings.TrimSpace(req.Goals),
			AvailableForCalls: true,
			AIAutoReply:       false,
			PreferredChannels: []string{"app", "email", "sms"},
			UpdatedAt:         now,
		}
		s.mu.Lock()
		s.profiles[clientID] = prof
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
			"client":  cloneProfile(prof),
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

	// Global Trainer Notifications Dropdown (messages & form checks across all accessible clients)
	mux.Handle("GET /api/fitness/notifications", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed := s.accessibleClientIDs(me)

		items := make([]NotificationItem, 0)
		// 1. Recent client messages across accessible coaching rooms.
		if s.deps.Chat != nil {
			rooms := s.deps.Chat.ListRoomsForUser(me.UserID, me.Role == "trainer")
			for _, rm := range rooms {
				if rm.EntityType != "coaching" || !allowed[rm.EntityID] {
					continue
				}
				msgs := s.deps.Chat.ListMessages(rm.ID, false)
				for i := len(msgs) - 1; i >= 0; i-- {
					m := msgs[i]
					if m.SenderRole == "client" {
						items = append(items, NotificationItem{
							ID:         "msg-" + m.ID,
							Kind:       "message",
							ClientID:   rm.EntityID,
							ClientName: m.SenderName,
							RoomID:     rm.ID,
							Title:      fmt.Sprintf("Message from %s", m.SenderName),
							Snippet:    truncate(m.Body, 90),
							Channel:    m.Channel,
							LinkURL:    "/chat",
							CreatedAt:  m.CreatedAt,
						})
						break
					}
				}
			}
		}
		// 2. Pending form checks from accessible clients.
		s.mu.RLock()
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
				LinkURL:    "/chat",
				CreatedAt:  fc.CreatedAt,
			})
		}
		s.mu.RUnlock()

		slices.SortFunc(items, func(a, b NotificationItem) int { return b.CreatedAt.Compare(a.CreatedAt) })
		writeJSON(w, http.StatusOK, map[string]any{"notifications": items})
	})))

	mux.Handle("GET /api/fitness/profiles", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		s.ensureProfile(u)
		s.mu.RLock()
		out := make([]*Profile, 0, len(s.profiles))
		for _, p := range s.profiles {
			out = append(out, cloneProfile(p))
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
			Role              *string  `json:"role"`
			PhoneNumber       *string  `json:"phone_number"`
			AvailableForCalls *bool    `json:"available_for_calls"`
			AIAutoReply       *bool    `json:"ai_auto_reply"`
			PreferredChannels []string `json:"preferred_channels"`
			StatusBadge       *string  `json:"status_badge"`
			StatusNote        *string  `json:"status_note"`
			Goals             *string  `json:"goals"`
			Notes             *string  `json:"notes"`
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
		if req.Role != nil && (*req.Role == "trainer" || *req.Role == "client") {
			p.Role = *req.Role
		}
		if req.PhoneNumber != nil {
			p.PhoneNumber = strings.TrimSpace(*req.PhoneNumber)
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

	// Programs & Schedule (client_id scoped + access-checked)
	mux.Handle("GET /api/fitness/programs", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
		if clientID != "" && !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		allowed := s.accessibleClientIDs(me)
		if clientID != "" {
			allowed = map[string]bool{clientID: true}
		}
		s.mu.RLock()
		out := make([]*Program, 0)
		for _, p := range s.programs {
			if !allowed[p.ClientID] {
				continue
			}
			cp := *p
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"programs": out})
	})))

	mux.Handle("POST /api/fitness/programs", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		var req Program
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
		req.ID = "prg-" + newID()[:12]
		req.TrainerID = u.ID
		if req.Weeks <= 0 {
			req.Weeks = 4
		}
		req.Active = true
		req.CreatedAt = time.Now().UTC()
		s.mu.Lock()
		s.programs[req.ID] = &req
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, req)
	})))

	mux.Handle("GET /api/fitness/schedule", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
		if clientID != "" && !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		allowed := s.accessibleClientIDs(me)
		if clientID != "" {
			allowed = map[string]bool{clientID: true}
		}
		s.mu.RLock()
		out := make([]*ScheduledSession, 0)
		for _, ses := range s.sessions {
			if !allowed[ses.ClientID] {
				continue
			}
			cp := *ses
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		slices.SortFunc(out, func(a, b *ScheduledSession) int {
			return strings.Compare(a.ScheduledDate, b.ScheduledDate)
		})
		writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
	})))

	mux.Handle("POST /api/fitness/schedule", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		var req ScheduledSession
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
		if !s.canAccessClient(me, req.ClientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		req.ID = "ses-" + newID()[:12]
		req.TrainerID = u.ID
		if req.ScheduledDate == "" {
			req.ScheduledDate = time.Now().Format("2006-01-02")
		}
		if req.WorkoutTitle == "" && req.WorkoutID != "" {
			s.mu.RLock()
			if wkt, ok := s.workouts[req.WorkoutID]; ok {
				req.WorkoutTitle = wkt.Title
			}
			s.mu.RUnlock()
		}
		req.CreatedAt = time.Now().UTC()
		s.mu.Lock()
		s.sessions[req.ID] = &req
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, req)
	})))

	mux.Handle("PATCH /api/fitness/schedule/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Completed *bool   `json:"completed"`
			Notes     *string `json:"notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		ses, ok := s.sessions[r.PathValue("id")]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		if req.Completed != nil {
			ses.Completed = *req.Completed
			if ses.Completed {
				now := time.Now().UTC()
				ses.CompletedAt = &now
			} else {
				ses.CompletedAt = nil
			}
		}
		if req.Notes != nil {
			ses.Notes = strings.TrimSpace(*req.Notes)
		}
		cp := *ses
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, cp)
	})))

	// Client Equipment Inventory + Zero-Typing AI Media Scan
	mux.Handle("GET /api/fitness/equipment", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
		if clientID != "" && !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		allowed := s.accessibleClientIDs(me)
		if clientID != "" {
			allowed = map[string]bool{clientID: true}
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

	// Form Checks (client_id scoped + access-checked)
	mux.Handle("GET /api/fitness/form-checks", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
		if clientID != "" && !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		allowed := s.accessibleClientIDs(me)
		if clientID != "" {
			allowed = map[string]bool{clientID: true}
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

	// Scheduled Reminders (client_id scoped + access-checked)
	mux.Handle("GET /api/fitness/reminders", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
		if clientID != "" && !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		allowed := s.accessibleClientIDs(me)
		if clientID != "" {
			allowed = map[string]bool{clientID: true}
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
	return &cp
}

func normalizePhone(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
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
