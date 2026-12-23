package domain

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
)

const defaultProgramReviewIntervalDays = 90

// WorkListSessionReview represents an upcoming client workout awaiting pre-workout trainer review.
type WorkListSessionReview struct {
	SessionID       string               `json:"session_id"`
	ProgramID       string               `json:"program_id,omitempty"`
	ClientID        string               `json:"client_id"`
	ClientName      string               `json:"client_name"`
	WorkoutTitle    string               `json:"workout_title"`
	ScheduledDate   string               `json:"scheduled_date"`
	StartTime       string               `json:"start_time,omitempty"`
	DurationMinutes int                  `json:"duration_minutes,omitempty"`
	Status          string               `json:"status,omitempty"`
	PrimaryWorkouts []SessionWorkoutItem `json:"primary_workouts,omitempty"`
	TrainerReviewed bool                 `json:"trainer_reviewed"`
}

// WorkListMessageItem represents an unanswered client message (Email, SMS, or Chat) needing trainer response.
type WorkListMessageItem struct {
	ThreadID   string    `json:"thread_id"`
	ClientID   string    `json:"client_id"`
	ClientName string    `json:"client_name"`
	Channel    string    `json:"channel"` // "email" | "sms" | "chat"
	Subject    string    `json:"subject,omitempty"`
	Snippet    string    `json:"snippet"`
	Priority   string    `json:"priority,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	LinkURL    string    `json:"link_url"`
}

// WorkListProgramReview represents an active client program due for periodic review (default every 90 days)
// or flagged because the client updated their fitness goals.
type WorkListProgramReview struct {
	ProgramID          string     `json:"program_id"`
	ClientID           string     `json:"client_id"`
	ClientName         string     `json:"client_name"`
	ProgramName        string     `json:"program_name"`
	Reason             string     `json:"reason"`
	NeedsPlanUpdate    bool       `json:"needs_plan_update"`
	DaysSinceReview    int        `json:"days_since_review"`
	ReviewIntervalDays int        `json:"review_interval_days"`
	LastReviewedAt     *time.Time `json:"last_reviewed_at,omitempty"`
}

// WorkListAuxItem represents pending form checks or equipment intake scans requiring trainer action.
type WorkListAuxItem struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // "form_check" | "equipment_intake"
	ClientID   string    `json:"client_id"`
	ClientName string    `json:"client_name"`
	Title      string    `json:"title"`
	Snippet    string    `json:"snippet,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	LinkURL    string    `json:"link_url"`
}

func (s *Service) registerWorkListRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth
	mux.Handle("GET /api/fitness/worklist", reqAuth(http.HandlerFunc(s.handleGetWorkList)))
}

func (s *Service) handleGetWorkList(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfileWithRequest(u, r)
	if !isCoachProfile(me) {
		http.Error(w, "forbidden: trainer access required", http.StatusForbidden)
		return
	}

	clientID, groupID := parseScheduleScope(r)
	allowed, code, msg := s.resolveScopeClientIDs(me, clientID, groupID)
	if code != http.StatusOK {
		http.Error(w, msg, code)
		return
	}

	horizonDays := 14
	if rawDays := strings.TrimSpace(r.URL.Query().Get("days")); rawDays != "" {
		if parsed, err := strconv.Atoi(rawDays); err == nil && parsed >= 1 && parsed <= 60 {
			horizonDays = parsed
		}
	}

	now := time.Now().UTC()
	todayStr := now.Format("2006-01-02")
	endStr := now.AddDate(0, 0, horizonDays).Format("2006-01-02")

	s.mu.RLock()
	clientNameFor := func(cid string) string {
		if p, ok := s.profiles[cid]; ok && p.DisplayName != "" {
			return p.DisplayName
		}
		return cid
	}

	// 1. Upcoming scheduled workouts in the next 1-2 weeks awaiting pre-workout trainer review.
	upcomingReviews := make([]WorkListSessionReview, 0)
	reviewedUpcomingCount := 0
	for _, ses := range s.sessions {
		if !allowed[ses.ClientID] {
			continue
		}
		if ses.Completed || ses.Status == "completed" || ses.Status == "canceled" {
			continue
		}
		if ses.ScheduledDate < todayStr || ses.ScheduledDate > endStr {
			continue
		}
		if ses.TrainerReviewed {
			reviewedUpcomingCount++
			continue
		}
		upcomingReviews = append(upcomingReviews, WorkListSessionReview{
			SessionID:       ses.ID,
			ProgramID:       ses.ProgramID,
			ClientID:        ses.ClientID,
			ClientName:      clientNameFor(ses.ClientID),
			WorkoutTitle:    ses.WorkoutTitle,
			ScheduledDate:   ses.ScheduledDate,
			StartTime:       ses.StartTime,
			DurationMinutes: ses.DurationMinutes,
			Status:          ses.Status,
			PrimaryWorkouts: append([]SessionWorkoutItem(nil), ses.PrimaryWorkouts...),
			TrainerReviewed: false,
		})
	}
	slices.SortFunc(upcomingReviews, func(a, b WorkListSessionReview) int {
		if c := strings.Compare(a.ScheduledDate, b.ScheduledDate); c != 0 {
			return c
		}
		if c := strings.Compare(a.StartTime, b.StartTime); c != 0 {
			return c
		}
		return strings.Compare(a.ClientName, b.ClientName)
	})

	// 2. Unanswered client messages across Email, SMS, and Chat.
	unansweredMessages := make([]WorkListMessageItem, 0)
	for _, th := range s.messageThreads {
		if !allowed[th.ClientID] {
			continue
		}
		msgs := s.messages[th.ID]
		if len(msgs) == 0 {
			continue
		}
		last := msgs[len(msgs)-1]
		if last.SenderRole != "client" {
			continue
		}
		unansweredMessages = append(unansweredMessages, WorkListMessageItem{
			ThreadID:   th.ID,
			ClientID:   th.ClientID,
			ClientName: clientNameFor(th.ClientID),
			Channel:    th.Channel,
			Subject:    th.Subject,
			Snippet:    truncate(last.Body, 110),
			Priority:   th.Priority,
			CreatedAt:  last.CreatedAt,
			LinkURL:    "/messages",
		})
	}
	slices.SortFunc(unansweredMessages, func(a, b WorkListMessageItem) int {
		return b.CreatedAt.Compare(a.CreatedAt)
	})

	// 3. Active programs due for periodic review (default 90 days / 3 months) OR goal update.
	programReviewsDue := make([]WorkListProgramReview, 0)
	for _, prg := range s.programs {
		if !allowed[prg.ClientID] || !prg.Active {
			continue
		}
		interval := prg.ReviewIntervalDays
		if interval <= 0 {
			interval = defaultProgramReviewIntervalDays
		}
		refTime := prg.CreatedAt
		if !prg.UpdatedAt.IsZero() && prg.UpdatedAt.After(refTime) {
			refTime = prg.UpdatedAt
		}
		if prg.LastReviewedAt != nil && !prg.LastReviewedAt.IsZero() {
			refTime = *prg.LastReviewedAt
		}
		daysSince := int(now.Sub(refTime).Hours() / 24)
		if daysSince < 0 {
			daysSince = 0
		}
		if !prg.NeedsPlanUpdate && daysSince < interval {
			continue
		}
		reason := "Periodic review due (" + strconv.Itoa(daysSince) + "d)"
		if prg.NeedsPlanUpdate {
			reason = "Client updated goals"
		}
		var lastRev *time.Time
		if prg.LastReviewedAt != nil {
			t := *prg.LastReviewedAt
			lastRev = &t
		}
		programReviewsDue = append(programReviewsDue, WorkListProgramReview{
			ProgramID:          prg.ID,
			ClientID:           prg.ClientID,
			ClientName:         clientNameFor(prg.ClientID),
			ProgramName:        prg.Name,
			Reason:             reason,
			NeedsPlanUpdate:    prg.NeedsPlanUpdate,
			DaysSinceReview:    daysSince,
			ReviewIntervalDays: interval,
			LastReviewedAt:     lastRev,
		})
	}
	slices.SortFunc(programReviewsDue, func(a, b WorkListProgramReview) int {
		if a.NeedsPlanUpdate != b.NeedsPlanUpdate {
			if a.NeedsPlanUpdate {
				return -1
			}
			return 1
		}
		return b.DaysSinceReview - a.DaysSinceReview
	})

	// 4. Pending form checks & equipment reviews.
	auxItems := make([]WorkListAuxItem, 0)
	for _, fc := range s.formCheck {
		if fc.Status != "pending" || !allowed[fc.ClientID] {
			continue
		}
		auxItems = append(auxItems, WorkListAuxItem{
			ID:         fc.ID,
			Kind:       "form_check",
			ClientID:   fc.ClientID,
			ClientName: clientNameFor(fc.ClientID),
			Title:      "Form Check: " + fc.WorkoutTitle,
			Snippet:    truncate(fc.ClientNotes, 100),
			CreatedAt:  fc.CreatedAt,
			LinkURL:    "/messages",
		})
	}
	for _, eq := range s.equipmentIntake {
		if eq.Status != "pending" || !allowed[eq.ClientID] {
			continue
		}
		auxItems = append(auxItems, WorkListAuxItem{
			ID:         eq.ID,
			Kind:       "equipment_intake",
			ClientID:   eq.ClientID,
			ClientName: clientNameFor(eq.ClientID),
			Title:      "Equipment Review: " + eq.AISuggestedName,
			Snippet:    truncate(eq.ClientNotes, 100),
			CreatedAt:  eq.CreatedAt,
			LinkURL:    "/equipment",
		})
	}
	s.mu.RUnlock()

	slices.SortFunc(auxItems, func(a, b WorkListAuxItem) int {
		return b.CreatedAt.Compare(a.CreatedAt)
	})

	total := len(upcomingReviews) + len(unansweredMessages) + len(programReviewsDue) + len(auxItems)
	writeJSON(w, http.StatusOK, map[string]any{
		"horizon_days":            horizonDays,
		"from_date":               todayStr,
		"to_date":                 endStr,
		"upcoming_reviews":        upcomingReviews,
		"reviewed_upcoming_count": reviewedUpcomingCount,
		"unanswered_messages":     unansweredMessages,
		"program_reviews_due":     programReviewsDue,
		"other_tasks":             auxItems,
		"counts": map[string]int{
			"total":               total,
			"upcoming_reviews":    len(upcomingReviews),
			"unanswered_messages": len(unansweredMessages),
			"program_reviews_due": len(programReviewsDue),
			"other_tasks":         len(auxItems),
		},
	})
}
