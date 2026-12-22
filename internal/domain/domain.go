// Package domain implements the Fitness coaching application domain:
// workout library & multi-clip video studio metadata, training programs & schedule,
// zero-typing AI equipment scanning, form check evaluation, trainer AI copilot
// (draft-and-approve + per-client auto-reply), two-way SMS/Email reminders,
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
	Config     *config.Config
	Auth       *auth.Service
	MCP        *mcp.Server
	Media      *media.Store
	Chat       *chat.Service
	Comms      *comms.Service
	RTC        *rtc.Service
	Notify     *notify.Service
	Scheduler  *jobs.Scheduler
	Logger     *slog.Logger
}

// Profile holds trainer/client role, contact info, call availability, and per-client AI settings.
type Profile struct {
	UserID            string    `json:"user_id"`
	Email             string    `json:"email"`
	DisplayName       string    `json:"display_name"`
	Role              string    `json:"role"` // "trainer" | "client"
	PhoneNumber       string    `json:"phone_number"`
	TrainerID         string    `json:"trainer_id,omitempty"`
	AvailableForCalls bool      `json:"available_for_calls"`
	AIAutoReply       bool      `json:"ai_auto_reply"`
	PreferredChannels []string  `json:"preferred_channels"`
	Goals             string    `json:"goals,omitempty"`
	Notes             string    `json:"notes,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`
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

// Register creates the Fitness domain Service, seeds starter demo data if empty,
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
	// Seed a starter trainer profile so clients can call/message immediately in dev/first-run.
	s.profiles["trainer-default"] = &Profile{
		UserID:            "trainer-default",
		Email:             "trainer@example.com",
		DisplayName:       "Coach Alex",
		Role:              "trainer",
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
		Email:             strings.ToLower(u.Email),
		DisplayName:       name,
		Role:              role,
		TrainerID:         "trainer-default",
		AvailableForCalls: true,
		AIAutoReply:       false, // Draft-and-approve by default!
		PreferredChannels: []string{"app", "email", "sms"},
		UpdatedAt:         time.Now().UTC(),
	}
	s.profiles[u.ID] = p

	// Ensure a dedicated Trainer<->Client coaching room exists in pkg/chat.
	if s.deps.Chat != nil {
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

func (s *Service) wirePlatformHooks() {
	// 1. Inbound SMS/Email/WhatsApp/Signal replies route directly into the client's chat room.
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
			room := s.deps.Chat.EnsureRoom(
				fmt.Sprintf("Coaching: %s", client.DisplayName),
				"coaching",
				client.UserID,
				[]string{trainerID, client.UserID},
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

	// 2. Trainer AI Assistant hook: whenever a client posts a message, draft a reply modeled on
	// the trainer's prior chat replies (or auto-send if per-client ai_auto_reply is enabled).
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

			// Collect trainer's prior replies across the room for voice/style matching.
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
				// If auto-reply is on and the client replied via SMS/Email, send the reply back over that channel.
				s.forwardReplyToChannel(ctx, client, msg.Channel, posted.Body)
			}
		})
	}

	// 3. Live Video Call ringing hook: notify trainer via in-app notification / push when a client calls.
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

	// 4. Background reminder dispatcher + linked Gmail reply poller (checks every minute).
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

func (s *Service) registerHTTPRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	// Summary & Profile
	mux.Handle("GET /api/fitness/summary", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		prof := s.ensureProfile(u)
		s.mu.RLock()
		workoutCount := len(s.workouts)
		programCount := len(s.programs)
		sessionCount := len(s.sessions)
		equipCount := 0
		for _, eq := range s.equipment {
			if prof.Role == "trainer" || eq.ClientID == prof.UserID {
				equipCount++
			}
		}
		pendingChecks := 0
		for _, fc := range s.formCheck {
			if fc.Status == "pending" {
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
		s.ensureProfile(u)
		targetID := r.PathValue("id")
		var req struct {
			Role              *string  `json:"role"`
			PhoneNumber       *string  `json:"phone_number"`
			AvailableForCalls *bool    `json:"available_for_calls"`
			AIAutoReply       *bool    `json:"ai_auto_reply"`
			PreferredChannels []string `json:"preferred_channels"`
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

	// Workout Library
	mux.Handle("GET /api/fitness/workouts", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.RLock()
		out := make([]*Workout, 0, len(s.workouts))
		for _, wkt := range s.workouts {
			cp := *wkt
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		slices.SortFunc(out, func(a, b *Workout) int { return b.CreatedAt.Compare(a.CreatedAt) })
		writeJSON(w, http.StatusOK, map[string]any{"workouts": out})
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

	// Programs & Schedule
	mux.Handle("GET /api/fitness/programs", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.RLock()
		out := make([]*Program, 0, len(s.programs))
		for _, p := range s.programs {
			cp := *p
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"programs": out})
	})))

	mux.Handle("POST /api/fitness/programs", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		var req Program
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Name) == "" {
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}
		req.ID = "prg-" + newID()[:12]
		req.TrainerID = u.ID
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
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

	mux.Handle("GET /api/fitness/schedule", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.RLock()
		out := make([]*ScheduledSession, 0, len(s.sessions))
		for _, ses := range s.sessions {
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
		var req ScheduledSession
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		req.ID = "ses-" + newID()[:12]
		req.TrainerID = u.ID
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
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
		clientID := r.URL.Query().Get("client_id")
		s.mu.RLock()
		out := make([]*EquipmentItem, 0, len(s.equipment))
		for _, eq := range s.equipment {
			if clientID != "" && eq.ClientID != clientID {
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
		var req EquipmentItem
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Name) == "" {
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}
		req.ID = "eq-" + newID()[:12]
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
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

	// Form Checks (Client Upload -> AI Form Evaluation -> Trainer Review)
	mux.Handle("GET /api/fitness/form-checks", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.RLock()
		out := make([]*FormCheck, 0, len(s.formCheck))
		for _, fc := range s.formCheck {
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
			ClientID:     u.ID,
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

	// Scheduled Reminders (SMS / Email / Push)
	mux.Handle("GET /api/fitness/reminders", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.RLock()
		out := make([]*Reminder, 0, len(s.reminders))
		for _, rem := range s.reminders {
			cp := *rem
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"reminders": out})
	})))

	mux.Handle("POST /api/fitness/reminders", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		var req Reminder
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Message) == "" {
			http.Error(w, "title and message are required", http.StatusBadRequest)
			return
		}
		req.ID = "rem-" + newID()[:12]
		req.TrainerID = u.ID
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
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
				"app":          "Fitness",
				"user_id":      p.UserID,
				"workouts":     len(s.workouts),
				"programs":     len(s.programs),
				"sessions":     len(s.sessions),
				"equipment":    len(s.equipment),
				"form_checks":  len(s.formCheck),
				"reminders":    len(s.reminders),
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
