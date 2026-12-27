package domain

import (
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/chat"
	"github.com/jaymart1983/homelab-ops/platform/pkg/comms"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/jobs"
	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
	"github.com/jaymart1983/homelab-ops/platform/pkg/media"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
	"github.com/jaymart1983/homelab-ops/platform/pkg/rtc"
)

// Dependencies bundles the platform services wired into the Fitness domain.
type Dependencies struct {
	Config    *config.Config
	DB        *pgxpool.Pool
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

// ---------- Issue #1: Shell, Profiles, Groups, Login History & Notifications ----------

// GymMediaItem represents a client-uploaded or recorded photo/walkthrough video of their gym.
type GymMediaItem struct {
	ID        string    `json:"id"`
	AssetID   string    `json:"asset_id"`
	Kind      string    `json:"kind"` // "image" | "video"
	Caption   string    `json:"caption,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// AssignedTrainerSummary exposes safe public details of a client's matched trainer.
type AssignedTrainerSummary struct {
	UserID        string `json:"user_id"`
	DisplayName   string `json:"display_name"`
	Email         string `json:"email,omitempty"`
	AvatarAssetID string `json:"avatar_asset_id,omitempty"`
	StatusBadge   string `json:"status_badge,omitempty"`
}

// OnboardingStatus summarizes a client's 4-step guided Account Setup progress.
type OnboardingStatus struct {
	CompletedCount       int        `json:"completed_count"`
	TotalCount           int        `json:"total_count"`
	ProfileComplete      bool       `json:"profile_complete"`
	GoalsComplete        bool       `json:"goals_complete"`
	HealthComplete       bool       `json:"health_complete"`
	GymComplete          bool       `json:"gym_complete"`
	CompletedAt          *time.Time `json:"completed_at,omitempty"`
	HealthDisclaimerText string     `json:"health_disclaimer_text"`
}

// Profile holds trainer/client role, personal details, preferred gym, opt-outs,
// chat mirroring, ownership, sharing, status, onboarding, My Gym media, and AI settings.
type Profile struct {
	UserID                     string              `json:"user_id"`
	Email                      string              `json:"email"`
	DisplayName                string              `json:"display_name"`
	Role                       string              `json:"role"` // "admin" | "trainer" | "client" | "support"
	Address                    string              `json:"address,omitempty"`
	PhoneNumber                string              `json:"phone_number"`
	AvatarAssetID              string              `json:"avatar_asset_id,omitempty"`
	PreferredGymName           string              `json:"preferred_gym_name,omitempty"`
	PreferredGymAddress        string              `json:"preferred_gym_address,omitempty"`
	PreferredGymLat            *float64            `json:"preferred_gym_lat,omitempty"`
	PreferredGymLng            *float64            `json:"preferred_gym_lng,omitempty"`
	GymType                    string              `json:"gym_type,omitempty"` // "" | "commercial" | "home"
	GymNotes                   string              `json:"gym_notes,omitempty"`
	GymMedia                   []GymMediaItem      `json:"gym_media,omitempty"`
	OptOutEmail                bool                `json:"opt_out_email"`
	OptOutSMS                  bool                `json:"opt_out_sms"`
	OptOutChat                 bool                `json:"opt_out_chat"`
	ChatMirrorEmail            bool                `json:"chat_mirror_email"`
	ChatMirrorSMS              bool                `json:"chat_mirror_sms"`
	Unlinked                   bool                `json:"unlinked"`
	InvitedByTrainerID         string              `json:"invited_by_trainer_id,omitempty"`
	TrainerID                  string              `json:"trainer_id,omitempty"`
	SharedWithTrainerIDs       []string            `json:"shared_with_trainer_ids,omitempty"`
	StatusBadge                string              `json:"status_badge"` // "On Track", "Needs Check-In", "Form Review", "Paused"
	StatusNote                 string              `json:"status_note,omitempty"`
	AvailableForCalls          bool                `json:"available_for_calls"`
	AIAutoReply                bool                `json:"ai_auto_reply"`
	PreferredChannels          []string            `json:"preferred_channels"`
	Goals                      string              `json:"goals,omitempty"`
	HealthConcerns             string              `json:"health_concerns,omitempty"`
	HealthDisclaimerAcceptedAt *time.Time          `json:"health_disclaimer_accepted_at,omitempty"`
	OnboardingCompletedAt      *time.Time          `json:"onboarding_completed_at,omitempty"`
	Notes                      string              `json:"notes,omitempty"`
	PaymentSummary             string              `json:"payment_summary,omitempty"`
	LoginHistory               []LoginHistoryEntry `json:"login_history,omitempty"`
	UpdatedAt                  time.Time           `json:"updated_at"`
}

// ClientRosterEntry is the trainer-facing summary card for a client in the Profile Column.
type ClientRosterEntry struct {
	UserID                     string         `json:"user_id"`
	DisplayName                string         `json:"display_name"`
	Email                      string         `json:"email,omitempty"`
	PhoneNumber                string         `json:"phone_number,omitempty"`
	AvatarAssetID              string         `json:"avatar_asset_id,omitempty"`
	PreferredGymName           string         `json:"preferred_gym_name,omitempty"`
	PreferredGymAddress        string         `json:"preferred_gym_address,omitempty"`
	GymType                    string         `json:"gym_type,omitempty"`
	GymNotes                   string         `json:"gym_notes,omitempty"`
	GymMedia                   []GymMediaItem `json:"gym_media,omitempty"`
	OptOutEmail                bool           `json:"opt_out_email"`
	OptOutSMS                  bool           `json:"opt_out_sms"`
	OptOutChat                 bool           `json:"opt_out_chat"`
	ChatMirrorEmail            bool           `json:"chat_mirror_email"`
	ChatMirrorSMS              bool           `json:"chat_mirror_sms"`
	Unlinked                   bool           `json:"unlinked"`
	TrainerID                  string         `json:"trainer_id"`
	TrainerName                string         `json:"trainer_name"`
	SharedWithTrainerIDs       []string       `json:"shared_with_trainer_ids,omitempty"`
	StatusBadge                string         `json:"status_badge"`
	StatusNote                 string         `json:"status_note"`
	Goals                      string         `json:"goals,omitempty"`
	HealthConcerns             string         `json:"health_concerns,omitempty"`
	HealthDisclaimerAcceptedAt *time.Time     `json:"health_disclaimer_accepted_at,omitempty"`
	OnboardingCompletedAt      *time.Time     `json:"onboarding_completed_at,omitempty"`
	AIAutoReply                bool           `json:"ai_auto_reply"`
	CanAccess                  bool           `json:"can_access"`
	IsOwner                    bool           `json:"is_owner"`
	RoomID                     string         `json:"room_id,omitempty"`
	EquipmentCount             int            `json:"equipment_count"`
	PendingChecks              int            `json:"pending_checks"`
	UpcomingSessions           int            `json:"upcoming_sessions"`
}

// ClientGroup represents either a trainer-created manual group or an automatic gym-based group.
type ClientGroup struct {
	ID          string    `json:"id"`
	TrainerID   string    `json:"trainer_id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Kind        string    `json:"kind"` // "manual" | "gym"
	GymName     string    `json:"gym_name,omitempty"`
	ClientIDs   []string  `json:"client_ids"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// LoginHistoryEntry records a past sign-in event for the Account security view.
type LoginHistoryEntry struct {
	ID         string    `json:"id"`
	UserID     string    `json:"user_id"`
	Provider   string    `json:"provider"`
	IPAddress  string    `json:"ip_address,omitempty"`
	UserAgent  string    `json:"user_agent,omitempty"`
	Location   string    `json:"location,omitempty"`
	LoggedInAt time.Time `json:"logged_in_at"`
}

// TrainerClientNote holds strictly trainer-only personal/contextual notes about a client
// (e.g., personal plans, family details, pet names, reminders). Stored separately from
// Profile and never exposed to clients, AI auto-replies, or client-accessible MCP tools.
type TrainerClientNote struct {
	ID         string    `json:"id"`
	ClientID   string    `json:"client_id"`
	TrainerID  string    `json:"trainer_id"`
	AuthorName string    `json:"author_name"`
	Body       string    `json:"body"`
	Pinned     bool      `json:"pinned"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// NotificationItem represents an actionable alert surfaced in the Profile Avatar badge & Account view.
type NotificationItem struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // "message" | "form_check" | "unlinked_client" | "goal_updated" | "session_canceled" | "equipment_intake"
	ClientID   string    `json:"client_id"`
	ClientName string    `json:"client_name"`
	RoomID     string    `json:"room_id,omitempty"`
	Title      string    `json:"title"`
	Snippet    string    `json:"snippet"`
	Channel    string    `json:"channel,omitempty"`
	Priority   string    `json:"priority,omitempty"` // "normal" | "high" | "in_workout"
	LinkURL    string    `json:"link_url"`
	CreatedAt  time.Time `json:"created_at"`
}

// ---------- Issue #3: Omnichannel Messages & Scheduled Messages ----------

// MessageThread represents a channel-scoped thread between a trainer and client.
type MessageThread struct {
	ID             string    `json:"id"`
	TrainerID      string    `json:"trainer_id"`
	ClientID       string    `json:"client_id"`
	Channel        string    `json:"channel"` // "email" | "sms" | "chat"
	Subject        string    `json:"subject,omitempty"`
	Priority       string    `json:"priority"` // "normal" | "high" | "in_workout"
	SessionID      string    `json:"session_id,omitempty"`
	RepliedViaChat bool      `json:"replied_via_chat"`
	LastMessageAt  time.Time `json:"last_message_at"`
	CreatedAt      time.Time `json:"created_at"`
}

// Message represents a single omnichannel message within a MessageThread.
type Message struct {
	ID                 string    `json:"id"`
	ThreadID           string    `json:"thread_id"`
	ClientID           string    `json:"client_id"`
	TrainerID          string    `json:"trainer_id"`
	SenderID           string    `json:"sender_id"`
	SenderName         string    `json:"sender_name"`
	SenderRole         string    `json:"sender_role"` // "trainer" | "client" | "system"
	Channel            string    `json:"channel"`     // "email" | "sms" | "chat"
	Body               string    `json:"body"`
	ReplyContext       string    `json:"reply_context,omitempty"`
	InWorkoutSessionID string    `json:"in_workout_session_id,omitempty"`
	Priority           string    `json:"priority"` // "normal" | "high" | "in_workout"
	MirroredChannels   []string  `json:"mirrored_channels,omitempty"`
	ExternalMessageID  string    `json:"external_message_id,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

// ScheduledMessage represents a fixed-time or relative-to-workout scheduled broadcast/message.
type ScheduledMessage struct {
	ID                    string     `json:"id"`
	TrainerID             string     `json:"trainer_id"`
	TargetScope           string     `json:"target_scope"` // "all" | "group" | "clients"
	TargetGroupID         string     `json:"target_group_id,omitempty"`
	TargetClientIDs       []string   `json:"target_client_ids,omitempty"`
	Channels              []string   `json:"channels"` // "email", "sms", "chat"
	Subject               string     `json:"subject,omitempty"`
	Body                  string     `json:"body"`
	TriggerKind           string     `json:"trigger_kind"` // "fixed" | "before_workout"
	SendAt                *time.Time `json:"send_at,omitempty"`
	RelativeOffsetMinutes int        `json:"relative_offset_minutes,omitempty"`
	Active                bool       `json:"active"`
	LastDispatchedAt      *time.Time `json:"last_dispatched_at,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
}

// ---------- Issue #4: Reverse-Chronological Program & Recurrence Rules ----------

// ProgramScheduledWorkout defines a prepopulated workout inside a Program's recurring schedule,
// supporting multi-week rotation (e.g. 4 workouts/week repeating every 4 weeks) and automatic
// weight progression (e.g. +5 lb every 4 repeated occurrences).
type ProgramScheduledWorkout struct {
	WorkoutID        string  `json:"workout_id"`
	WorkoutTitle     string  `json:"workout_title"`
	SlotDay          string  `json:"slot_day,omitempty"`           // Optional weekday e.g. "Mon"; empty = all scheduled days
	StartWeek        int     `json:"start_week,omitempty"`         // 1-indexed starting week in rotation (default 1)
	RepeatEveryWeeks int     `json:"repeat_every_weeks,omitempty"` // 1 = weekly, 4 = every 4 weeks
	DefaultSets      int     `json:"default_sets"`
	DefaultReps      int     `json:"default_reps"`
	DefaultWeight    float64 `json:"default_weight"`
	Unit             string  `json:"unit,omitempty"`             // "lb" | "kg"
	IncreaseEveryN   int     `json:"increase_every_n,omitempty"` // Increase weight after every N repeated occurrences (0 = none)
	IncreaseAmount   float64 `json:"increase_amount,omitempty"`  // Weight increment per step-up (e.g. 5 lb)
}

// RecurrenceRule defines recurring workout session generation rules on a Program.
type RecurrenceRule struct {
	DaysOfWeek      []string                  `json:"days_of_week,omitempty"` // ["Mon","Thu"]
	StartTime       string                    `json:"start_time,omitempty"`   // "09:00"
	DurationMinutes int                       `json:"duration_minutes,omitempty"`
	StartDate       string                    `json:"start_date,omitempty"` // YYYY-MM-DD
	EndDate         string                    `json:"end_date,omitempty"`   // YYYY-MM-DD
	Months          int                       `json:"months,omitempty"`
	Workouts        []ProgramScheduledWorkout `json:"workouts,omitempty"`
}

// ProgramGroupWorkout represents a library workout placed inside a named ProgramWorkoutGroup
// with independent initial sets/reps/weight and optional auto-progression deltas every N sessions.
// The same library WorkoutID may appear in multiple groups with completely independent progression.
type ProgramGroupWorkout struct {
	ID              string  `json:"id"`
	WorkoutID       string  `json:"workout_id"`
	WorkoutTitle    string  `json:"workout_title"`
	InitialSets     int     `json:"initial_sets"`
	InitialReps     int     `json:"initial_reps"`
	InitialWeight   float64 `json:"initial_weight"`
	Unit            string  `json:"unit,omitempty"` // "lb" | "kg"
	IncrementEveryN int     `json:"increment_every_n,omitempty"`
	DeltaSets       int     `json:"delta_sets,omitempty"`
	DeltaReps       int     `json:"delta_reps,omitempty"`
	DeltaWeight     float64 `json:"delta_weight,omitempty"`
	Notes           string  `json:"notes,omitempty"`
}

// ProgramWorkoutGroup is a named grouping of workouts inside a Program
// (e.g., "Higher Rep, Lower Weight" vs. "Lower Rep, Higher Weight").
type ProgramWorkoutGroup struct {
	ID          string                `json:"id"`
	ProgramID   string                `json:"program_id"`
	Name        string                `json:"name"`
	Description string                `json:"description,omitempty"`
	SortOrder   int                   `json:"sort_order"`
	Workouts    []ProgramGroupWorkout `json:"workouts"`
	CreatedAt   time.Time             `json:"created_at"`
	UpdatedAt   time.Time             `json:"updated_at"`
}

// ProgramRecurringSchedule defines a named recurring schedule linked to a ProgramWorkoutGroup
// (and optional subset of workouts within that group) with weekday + multi-week cadence.
type ProgramRecurringSchedule struct {
	ID              string    `json:"id"`
	ProgramID       string    `json:"program_id"`
	GroupID         string    `json:"group_id"`
	GroupName       string    `json:"group_name,omitempty"`
	Name            string    `json:"name"`
	WorkoutItemIDs  []string  `json:"workout_item_ids,omitempty"`
	DaysOfWeek      []string  `json:"days_of_week"`
	StartTime       string    `json:"start_time"`
	DurationMinutes int       `json:"duration_minutes"`
	IntervalWeeks   int       `json:"interval_weeks"`
	StartWeek       int       `json:"start_week"`
	StartDate       string    `json:"start_date"`
	EndDate         string    `json:"end_date,omitempty"`
	Weeks           int       `json:"weeks"`
	Active          bool      `json:"active"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// ProgramHistoryEvent records a persistent chronological audit event on a Program
// (plan updates, grouping changes, progression updates, and recurring schedule creates/edits/deletes).
type ProgramHistoryEvent struct {
	ID        string         `json:"id"`
	ProgramID string         `json:"program_id"`
	ClientID  string         `json:"client_id"`
	ActorID   string         `json:"actor_id"`
	ActorName string         `json:"actor_name"`
	EventType string         `json:"event_type"`
	Summary   string         `json:"summary"`
	Details   map[string]any `json:"details,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// Program represents a multi-week training plan assigned to a client.
type Program struct {
	ID                 string                     `json:"id"`
	TrainerID          string                     `json:"trainer_id"`
	ClientID           string                     `json:"client_id"`
	Name               string                     `json:"name"`
	Goal               string                     `json:"goal"`
	Statement          string                     `json:"statement,omitempty"`
	Weeks              int                        `json:"weeks"`
	RecurrenceRule     *RecurrenceRule            `json:"recurrence_rule,omitempty"`
	ScheduleWorkouts   []ProgramScheduledWorkout  `json:"schedule_workouts,omitempty"`
	WorkoutGroups      []ProgramWorkoutGroup      `json:"workout_groups,omitempty"`
	RecurringSchedules []ProgramRecurringSchedule `json:"recurring_schedules,omitempty"`
	NeedsPlanUpdate    bool                       `json:"needs_plan_update"`
	ReviewIntervalDays int                        `json:"review_interval_days,omitempty"`
	LastReviewedAt     *time.Time                 `json:"last_reviewed_at,omitempty"`
	Active             bool                       `json:"active"`
	CreatedAt          time.Time                  `json:"created_at"`
	UpdatedAt          time.Time                  `json:"updated_at,omitempty"`
}

// ProgramEntry is an immutable reverse-chronological entry (client_goal or trainer_plan).
type ProgramEntry struct {
	ID             string          `json:"id"`
	ProgramID      string          `json:"program_id,omitempty"`
	ClientID       string          `json:"client_id"`
	TrainerID      string          `json:"trainer_id"`
	EntryType      string          `json:"entry_type"` // "trainer_plan" | "client_goal"
	AuthorID       string          `json:"author_id"`
	AuthorName     string          `json:"author_name"`
	Title          string          `json:"title,omitempty"`
	Body           string          `json:"body"`
	RecurrenceRule *RecurrenceRule `json:"recurrence_rule,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
}

// ---------- Issue #5: Schedule, Primary/Optional Workouts, Focus Brief & GPS Check-In ----------

// SessionWorkoutItem represents a primary or optional workout attached to a ScheduledSession.
type SessionWorkoutItem struct {
	WorkoutID         string     `json:"workout_id"`
	WorkoutTitle      string     `json:"workout_title"`
	TargetSets        int        `json:"target_sets"`
	TargetReps        int        `json:"target_reps"`
	TargetWeight      float64    `json:"target_weight"`
	Unit              string     `json:"unit,omitempty"` // "lb" | "kg"
	UsedPriorNumbers  bool       `json:"used_prior_numbers"`
	Notes             string     `json:"notes,omitempty"`
	AddedByRole       string     `json:"added_by_role,omitempty"` // "trainer" | "client"
	AddedByUserID     string     `json:"added_by_user_id,omitempty"`
	AddedAt           *time.Time `json:"added_at,omitempty"`
	Skipped           bool       `json:"skipped,omitempty"`
	SkipReason        string     `json:"skip_reason,omitempty"`
	SkippedAt         *time.Time `json:"skipped_at,omitempty"`
	SkippedByUserID   string     `json:"skipped_by_user_id,omitempty"`
	ProgressionEveryN int        `json:"progression_every_n,omitempty"`
	ProgressionAmount float64    `json:"progression_amount,omitempty"`
	OccurrenceIndex   int        `json:"occurrence_index,omitempty"`
}

// ScheduledSession represents a workout session on a client's calendar.
type ScheduledSession struct {
	ID                     string               `json:"id"`
	ProgramID              string               `json:"program_id,omitempty"`
	RecurringScheduleID    string               `json:"recurring_schedule_id,omitempty"`
	WorkoutGroupID         string               `json:"workout_group_id,omitempty"`
	ClientID               string               `json:"client_id"`
	TrainerID              string               `json:"trainer_id"`
	WorkoutID              string               `json:"workout_id,omitempty"`
	WorkoutTitle           string               `json:"workout_title"`
	ScheduledDate          string               `json:"scheduled_date"` // YYYY-MM-DD
	StartTime              string               `json:"start_time,omitempty"`
	DurationMinutes        int                  `json:"duration_minutes,omitempty"`
	Status                 string               `json:"status,omitempty"`        // "scheduled" | "in_progress" | "completed" | "canceled" | "rescheduled"
	TrainingMode           string               `json:"training_mode,omitempty"` // "independent" | "in_person"
	InPerson               bool                 `json:"in_person"`
	ConductedByTrainerID   string               `json:"conducted_by_trainer_id,omitempty"`
	ConductedByTrainerName string               `json:"conducted_by_trainer_name,omitempty"`
	InPersonStartedAt      *time.Time           `json:"in_person_started_at,omitempty"`
	TrainerReviewed        bool                 `json:"trainer_reviewed"`
	TrainerReviewedAt      *time.Time           `json:"trainer_reviewed_at,omitempty"`
	TrainerReviewedByID    string               `json:"trainer_reviewed_by_id,omitempty"`
	TrainerReviewedByName  string               `json:"trainer_reviewed_by_name,omitempty"`
	IsSelfScheduled        bool                 `json:"is_self_scheduled"`
	AIGenerated            bool                 `json:"ai_generated"`
	FocusText              string               `json:"focus_text,omitempty"`
	FocusVideoAssetID      string               `json:"focus_video_asset_id,omitempty"`
	FocusAudioAssetID      string               `json:"focus_audio_asset_id,omitempty"`
	PrimaryWorkouts        []SessionWorkoutItem `json:"primary_workouts,omitempty"`
	OptionalWorkouts       []SessionWorkoutItem `json:"optional_workouts,omitempty"`
	SetsReps               string               `json:"sets_reps"`
	Notes                  string               `json:"notes"`
	Completed              bool                 `json:"completed"`
	CompletedAt            *time.Time           `json:"completed_at,omitempty"`
	CheckedInAt            *time.Time           `json:"checked_in_at,omitempty"`
	CheckInLat             *float64             `json:"checkin_lat,omitempty"`
	CheckInLng             *float64             `json:"checkin_lng,omitempty"`
	CheckInDistanceM       *float64             `json:"checkin_distance_m,omitempty"`
	CheckInVerified        bool                 `json:"checkin_verified"`
	CanceledReason         string               `json:"canceled_reason,omitempty"`
	FormCheckMediaIDs      []string             `json:"form_check_media_ids,omitempty"`
	CreatedAt              time.Time            `json:"created_at"`
	UpdatedAt              time.Time            `json:"updated_at,omitempty"`
}

// SessionWorkoutLog records actual reps/weight completed or skipped for a workout in a session.
type SessionWorkoutLog struct {
	ID               string    `json:"id"`
	SessionID        string    `json:"session_id"`
	ClientID         string    `json:"client_id"`
	WorkoutID        string    `json:"workout_id"`
	WorkoutTitle     string    `json:"workout_title"`
	IsOptional       bool      `json:"is_optional"`
	TargetSets       int       `json:"target_sets"`
	TargetReps       int       `json:"target_reps"`
	TargetWeight     float64   `json:"target_weight"`
	RecordedSets     int       `json:"recorded_sets"`
	RecordedReps     int       `json:"recorded_reps"`
	RecordedWeight   float64   `json:"recorded_weight"`
	Unit             string    `json:"unit"`
	UsedPriorNumbers bool      `json:"used_prior_numbers"`
	Completed        bool      `json:"completed"`
	Skipped          bool      `json:"skipped"`
	SkipReason       string    `json:"skip_reason,omitempty"`
	LoggedByUserID   string    `json:"logged_by_user_id,omitempty"`
	LoggedByRole     string    `json:"logged_by_role,omitempty"`
	AddedByRole      string    `json:"added_by_role,omitempty"`
	AddedByUserID    string    `json:"added_by_user_id,omitempty"`
	Notes            string    `json:"notes,omitempty"`
	RecordedAt       time.Time `json:"recorded_at"`
}

// ---------- Issue #6: Reusable Workouts Library & Global Catalog ----------

// Workout represents an item in the reusable workout library (global or trainer-private).
type Workout struct {
	ID                string         `json:"id"`
	TrainerID         string         `json:"trainer_id"`
	Title             string         `json:"title"`
	Description       string         `json:"description"`
	Category          string         `json:"category"`
	Difficulty        string         `json:"difficulty"`
	Visibility        string         `json:"visibility,omitempty"` // "global" | "private"
	DefaultSets       int            `json:"default_sets,omitempty"`
	DefaultReps       int            `json:"default_reps,omitempty"`
	DefaultWeight     float64        `json:"default_weight,omitempty"`
	WeightUnit        string         `json:"weight_unit,omitempty"`
	CoachingCues      []string       `json:"coaching_cues"`
	RequiredEquipment []string       `json:"required_equipment"`
	VideoAssetID      string         `json:"video_asset_id,omitempty"`
	ThumbnailAssetID  string         `json:"thumbnail_asset_id,omitempty"`
	PhotoAssetIDs     []string       `json:"photo_asset_ids,omitempty"`
	AudioAssetID      string         `json:"audio_asset_id,omitempty"`
	AssignAllClients  bool           `json:"assign_all_clients"`
	AssignedClientIDs []string       `json:"assigned_client_ids,omitempty"`
	AssignedGroupIDs  []string       `json:"assigned_group_ids,omitempty"`
	Archived          bool           `json:"archived"`
	EditProjectJSON   map[string]any `json:"edit_project_json,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
}

// WorkoutAssignment links a workout to ALL clients, a specific client, or a group.
type WorkoutAssignment struct {
	WorkoutID  string    `json:"workout_id"`
	TargetKind string    `json:"target_kind"` // "all" | "client" | "group"
	TargetID   string    `json:"target_id,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// ---------- Issue #7: Equipment Catalog, Overrides & Client AI Intake Queue ----------

// EquipmentItem represents a piece of gym/home equipment available to a client.
type EquipmentItem struct {
	ID           string    `json:"id"`
	ClientID     string    `json:"client_id"`
	CatalogID    string    `json:"catalog_id,omitempty"`
	Name         string    `json:"name"`
	Category     string    `json:"category"`
	Details      string    `json:"details"`
	PhotoAssetID string    `json:"photo_asset_id,omitempty"`
	DetectedByAI bool      `json:"detected_by_ai"`
	Confirmed    bool      `json:"confirmed"`
	CreatedAt    time.Time `json:"created_at"`
}

// EquipmentBrandVariation captures a brand/model photo variation on a catalog equipment item.
type EquipmentBrandVariation struct {
	Brand        string `json:"brand"`
	Model        string `json:"model,omitempty"`
	PhotoAssetID string `json:"photo_asset_id,omitempty"`
	AddedBy      string `json:"added_by,omitempty"`
}

// EquipmentComment captures an additive trainer comment on a global or private equipment item.
type EquipmentComment struct {
	ID         string    `json:"id"`
	TrainerID  string    `json:"trainer_id"`
	AuthorName string    `json:"author_name"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

// EquipmentCatalogItem represents a global generic, trainer-private, or trainer-override equipment entry.
type EquipmentCatalogItem struct {
	ID              string                    `json:"id"`
	Scope           string                    `json:"scope"` // "global" | "private" | "override"
	ParentGlobalID  string                    `json:"parent_global_id,omitempty"`
	TrainerID       string                    `json:"trainer_id,omitempty"`
	Name            string                    `json:"name"`
	Category        string                    `json:"category"`
	Description     string                    `json:"description,omitempty"`
	BrandVariations []EquipmentBrandVariation `json:"brand_variations,omitempty"`
	PhotoAssetIDs   []string                  `json:"photo_asset_ids,omitempty"`
	TrainerComments []EquipmentComment        `json:"trainer_comments,omitempty"`
	CreatedAt       time.Time                 `json:"created_at"`
	UpdatedAt       time.Time                 `json:"updated_at"`
}

// EquipmentIntakeItem represents a client photo/video submission awaiting trainer review.
type EquipmentIntakeItem struct {
	ID                  string     `json:"id"`
	ClientID            string     `json:"client_id"`
	TrainerID           string     `json:"trainer_id"`
	MediaAssetIDs       []string   `json:"media_asset_ids"`
	ClientNotes         string     `json:"client_notes,omitempty"`
	AISuggestedName     string     `json:"ai_suggested_name"`
	AISuggestedCategory string     `json:"ai_suggested_category"`
	AISuggestedDetails  string     `json:"ai_suggested_details"`
	MatchedEquipmentID  string     `json:"matched_equipment_id,omitempty"`
	Confidence          float64    `json:"confidence"`
	Status              string     `json:"status"` // "pending" | "approved" | "merged" | "rejected"
	ReviewerNotes       string     `json:"reviewer_notes,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	ReviewedAt          *time.Time `json:"reviewed_at,omitempty"`
}

// ---------- Form Checks & Reminders ----------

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
