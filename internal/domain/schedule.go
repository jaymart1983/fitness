package domain

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/chat"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
)

const (
	// preferredGymRadiusMeters is the maximum GPS distance from the client's preferred gym
	// to automatically flag at_preferred_gym / CheckInVerified.
	preferredGymRadiusMeters = 250.0

	// activeWorkoutWindowBefore / After define the ±45-minute auto-launch window.
	activeWorkoutWindowBefore = 45 * time.Minute
	activeWorkoutWindowAfter  = 45 * time.Minute
)

func (s *Service) registerScheduleRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	// GET /api/fitness/schedule — Scope-aware list (scope=all|client:<id>|group:<id>, or client_id/group_id).
	mux.Handle("GET /api/fitness/schedule", reqAuth(http.HandlerFunc(s.handleListSchedule)))

	// POST /api/fitness/schedule — Trainer (Program-linked + required Focus Brief) or Client self-scheduled session.
	mux.Handle("POST /api/fitness/schedule", reqAuth(http.HandlerFunc(s.handleCreateSchedule)))

	// GET /api/fitness/schedule/prior-history?client_id=...&workout_id=...
	mux.Handle("GET /api/fitness/schedule/prior-history", reqAuth(http.HandlerFunc(s.handleSchedulePriorHistory)))

	// GET /api/fitness/schedule/available-slots?date=YYYY-MM-DD&duration_minutes=60&client_id=...
	mux.Handle("GET /api/fitness/schedule/available-slots", reqAuth(http.HandlerFunc(s.handleAvailableSlots)))

	// GET /api/fitness/schedule/active — Detects if client has an active scheduled workout window (±45 min).
	mux.Handle("GET /api/fitness/schedule/active", reqAuth(http.HandlerFunc(s.handleActiveWorkout)))

	// POST /api/fitness/schedule/ai-generate — Client self-scheduled workout & AI plan generator.
	mux.Handle("POST /api/fitness/schedule/ai-generate", reqAuth(http.HandlerFunc(s.handleAIGenerateSchedule)))

	// GET /api/fitness/schedule/{id} — Single session detail + logs.
	mux.Handle("GET /api/fitness/schedule/{id}", reqAuth(http.HandlerFunc(s.handleGetSchedule)))

	// PUT & PATCH /api/fitness/schedule/{id} — Update session.
	mux.Handle("PUT /api/fitness/schedule/{id}", reqAuth(http.HandlerFunc(s.handleUpdateSchedule)))
	mux.Handle("PATCH /api/fitness/schedule/{id}", reqAuth(http.HandlerFunc(s.handleUpdateSchedule)))

	// DELETE /api/fitness/schedule/{id} — Trainer deletes any accessible session; Client blocked (403) on Program-linked sessions.
	mux.Handle("DELETE /api/fitness/schedule/{id}", reqAuth(http.HandlerFunc(s.handleDeleteSchedule)))

	// POST /api/fitness/schedule/{id}/reschedule — Client or Trainer reschedules session.
	mux.Handle("POST /api/fitness/schedule/{id}/reschedule", reqAuth(http.HandlerFunc(s.handleRescheduleSession)))

	// POST /api/fitness/schedule/{id}/cancel — Marks canceled without deleting & notifies Trainer.
	mux.Handle("POST /api/fitness/schedule/{id}/cancel", reqAuth(http.HandlerFunc(s.handleCancelSession)))

	// POST /api/fitness/schedule/{id}/checkin — Gym check-in with GPS geolocation & preferred gym distance check.
	mux.Handle("POST /api/fitness/schedule/{id}/checkin", reqAuth(http.HandlerFunc(s.handleCheckInSession)))

	// GET & POST /api/fitness/schedule/{id}/logs — View or record actual reps/weight per workout in a session.
	mux.Handle("GET /api/fitness/schedule/{id}/logs", reqAuth(http.HandlerFunc(s.handleListSessionLogs)))
	mux.Handle("POST /api/fitness/schedule/{id}/logs", reqAuth(http.HandlerFunc(s.handleRecordSessionLog)))

	// POST /api/fitness/schedule/{id}/in-person/start — Trainer launches In-Person Training mode on a client's session.
	mux.Handle("POST /api/fitness/schedule/{id}/in-person/start", reqAuth(http.HandlerFunc(s.handleStartInPersonTraining)))

	// POST & DELETE /api/fitness/schedule/{id}/exercises — Trainer adds/removes any exercise on the fly;
	// Client can add exercises and remove only client-added exercises (403 on trainer-added).
	mux.Handle("POST /api/fitness/schedule/{id}/exercises", reqAuth(http.HandlerFunc(s.handleAddSessionExercise)))
	mux.Handle("DELETE /api/fitness/schedule/{id}/exercises/{workoutId}", reqAuth(http.HandlerFunc(s.handleRemoveSessionExercise)))

	// POST /api/fitness/schedule/{id}/exercises/{workoutId}/skip — Skip/unskip an exercise with a persisted reason.
	mux.Handle("POST /api/fitness/schedule/{id}/exercises/{workoutId}/skip", reqAuth(http.HandlerFunc(s.handleSkipSessionExercise)))

	// POST /api/fitness/schedule/{id}/review — Trainer marks an upcoming scheduled workout reviewed (visible to client).
	mux.Handle("POST /api/fitness/schedule/{id}/review", reqAuth(http.HandlerFunc(s.handleReviewSession)))
}

// parseScheduleScope extracts client_id and group_id from either explicit query params
// (?client_id=..., ?group_id=...) or unified ?scope=all|client:<id>|group:<id>.
func parseScheduleScope(r *http.Request) (clientID, groupID string) {
	q := r.URL.Query()
	clientID = strings.TrimSpace(q.Get("client_id"))
	groupID = strings.TrimSpace(q.Get("group_id"))
	if clientID != "" || groupID != "" {
		return clientID, groupID
	}
	scope := strings.TrimSpace(q.Get("scope"))
	switch {
	case scope == "" || scope == "all":
		return "", ""
	case strings.HasPrefix(scope, "client:"):
		return strings.TrimSpace(strings.TrimPrefix(scope, "client:")), ""
	case strings.HasPrefix(scope, "group:"):
		return "", strings.TrimSpace(strings.TrimPrefix(scope, "group:"))
	default:
		return "", ""
	}
}

func (s *Service) handleListSchedule(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	clientID, groupID := parseScheduleScope(r)
	allowed, code, msg := s.resolveScopeClientIDs(me, clientID, groupID)
	if code != http.StatusOK {
		http.Error(w, msg, code)
		return
	}

	fromDate := strings.TrimSpace(r.URL.Query().Get("from"))
	toDate := strings.TrimSpace(r.URL.Query().Get("to"))
	exactDate := strings.TrimSpace(r.URL.Query().Get("date"))

	s.mu.RLock()
	out := make([]*ScheduledSession, 0)
	logsBySession := make(map[string][]*SessionWorkoutLog)
	clientNames := make(map[string]string)

	for _, ses := range s.sessions {
		if !allowed[ses.ClientID] {
			continue
		}
		if exactDate != "" && ses.ScheduledDate != exactDate {
			continue
		}
		if fromDate != "" && ses.ScheduledDate < fromDate {
			continue
		}
		if toDate != "" && ses.ScheduledDate > toDate {
			continue
		}
		out = append(out, cloneSession(ses))
		if logs := s.sessionLogs[ses.ID]; len(logs) > 0 {
			copied := make([]*SessionWorkoutLog, 0, len(logs))
			for _, lg := range logs {
				c := *lg
				copied = append(copied, &c)
			}
			logsBySession[ses.ID] = copied
		}
		if _, exists := clientNames[ses.ClientID]; !exists {
			if prof, ok := s.profiles[ses.ClientID]; ok {
				clientNames[ses.ClientID] = prof.DisplayName
			}
		}
	}
	s.mu.RUnlock()

	slices.SortFunc(out, compareSessions)
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions":        out,
		"logs_by_session": logsBySession,
		"client_names":    clientNames,
	})
}

func (s *Service) handleGetSchedule(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	cp := cloneSession(ses)
	rawLogs := s.sessionLogs[id]
	logs := make([]*SessionWorkoutLog, 0, len(rawLogs))
	for _, lg := range rawLogs {
		c := *lg
		logs = append(logs, &c)
	}
	s.mu.RUnlock()

	if !s.canAccessClient(me, cp.ClientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session": cp,
		"logs":    logs,
	})
}

func (s *Service) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)

	var req ScheduledSession
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	if !isCoachProfile(me) {
		req.ClientID = me.UserID
		req.IsSelfScheduled = true
	} else {
		if strings.TrimSpace(req.ClientID) == "" {
			req.ClientID = u.ID
		}
		if !s.canAccessClient(me, req.ClientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}

	req.ProgramID = strings.TrimSpace(req.ProgramID)
	req.FocusText = strings.TrimSpace(req.FocusText)
	req.FocusVideoAssetID = strings.TrimSpace(req.FocusVideoAssetID)
	req.FocusAudioAssetID = strings.TrimSpace(req.FocusAudioAssetID)
	req.Notes = strings.TrimSpace(req.Notes)

	// Trainer-created sessions MUST link to a Program and include a required Focus Brief.
	if isCoachProfile(me) && !req.IsSelfScheduled {
		if req.ProgramID == "" {
			http.Error(w, "trainer-created sessions must link to a program_id", http.StatusBadRequest)
			return
		}
		if !hasFocusBrief(req.FocusText, req.FocusVideoAssetID, req.FocusAudioAssetID) {
			http.Error(w, "focus brief is required (focus_text, focus_video_asset_id, or focus_audio_asset_id)", http.StatusBadRequest)
			return
		}
	}

	now := time.Now()
	if strings.TrimSpace(req.ScheduledDate) == "" {
		req.ScheduledDate = now.Format("2006-01-02")
	}
	if strings.TrimSpace(req.StartTime) == "" {
		if req.IsSelfScheduled {
			req.StartTime = nextQuarterHour(now)
		} else {
			req.StartTime = "09:00"
		}
	}
	if req.DurationMinutes <= 0 {
		req.DurationMinutes = 60
	}
	if req.Status == "" {
		req.Status = "scheduled"
	}
	nowUTC := now.UTC()
	if isCoachProfile(me) && (req.InPerson || req.TrainingMode == "in_person") {
		req.InPerson = true
		req.TrainingMode = "in_person"
		req.ConductedByTrainerID = me.UserID
		req.ConductedByTrainerName = me.DisplayName
		req.InPersonStartedAt = &nowUTC
	} else {
		req.InPerson = false
		req.TrainingMode = "independent"
		req.ConductedByTrainerID = ""
		req.ConductedByTrainerName = ""
		req.InPersonStartedAt = nil
	}

	s.mu.Lock()
	if isCoachProfile(me) && !req.IsSelfScheduled {
		prg, ok := s.programs[req.ProgramID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "program_id not found", http.StatusBadRequest)
			return
		}
		if prg.ClientID != "" && prg.ClientID != req.ClientID {
			s.mu.Unlock()
			http.Error(w, "program does not belong to target client", http.StatusBadRequest)
			return
		}
		req.TrainerID = me.UserID
	} else {
		if me.TrainerID != "" {
			req.TrainerID = me.TrainerID
		} else {
			req.TrainerID = "trainer-default"
		}
	}

	// Smart prior-performance pre-fill for primary & optional workouts.
	addedRole := "client"
	if isCoachProfile(me) {
		addedRole = "trainer"
	}
	req.PrimaryWorkouts = stampWorkoutOrigin(s.hydrateSessionWorkoutsLocked(req.ClientID, req.PrimaryWorkouts), addedRole, me.UserID, nowUTC)
	req.OptionalWorkouts = stampWorkoutOrigin(s.hydrateSessionWorkoutsLocked(req.ClientID, req.OptionalWorkouts), addedRole, me.UserID, nowUTC)

	if req.WorkoutTitle == "" {
		if len(req.PrimaryWorkouts) > 0 && req.PrimaryWorkouts[0].WorkoutTitle != "" {
			req.WorkoutTitle = req.PrimaryWorkouts[0].WorkoutTitle
			if req.WorkoutID == "" {
				req.WorkoutID = req.PrimaryWorkouts[0].WorkoutID
			}
		} else if req.WorkoutID != "" {
			if wkt, ok := s.workouts[req.WorkoutID]; ok {
				req.WorkoutTitle = wkt.Title
			}
		}
		if req.WorkoutTitle == "" {
			req.WorkoutTitle = "Workout Session"
		}
	}
	if req.SetsReps == "" && len(req.PrimaryWorkouts) > 0 {
		p0 := req.PrimaryWorkouts[0]
		if p0.TargetSets > 0 && p0.TargetReps > 0 {
			req.SetsReps = fmt.Sprintf("%dx%d", p0.TargetSets, p0.TargetReps)
		}
	}

	req.ID = s.newEntityUUID("ses-")
	req.CreatedAt = now.UTC()
	req.UpdatedAt = req.CreatedAt
	stored := cloneSession(&req)
	s.sessions[req.ID] = stored
	s.mu.Unlock()

	writeJSON(w, http.StatusCreated, stored)
}

func (s *Service) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	var req struct {
		ProgramID         *string               `json:"program_id"`
		WorkoutID         *string               `json:"workout_id"`
		WorkoutTitle      *string               `json:"workout_title"`
		ScheduledDate     *string               `json:"scheduled_date"`
		StartTime         *string               `json:"start_time"`
		DurationMinutes   *int                  `json:"duration_minutes"`
		Status            *string               `json:"status"`
		TrainingMode      *string               `json:"training_mode"`
		InPerson          *bool                 `json:"in_person"`
		FocusText         *string               `json:"focus_text"`
		FocusVideoAssetID *string               `json:"focus_video_asset_id"`
		FocusAudioAssetID *string               `json:"focus_audio_asset_id"`
		PrimaryWorkouts   *[]SessionWorkoutItem `json:"primary_workouts"`
		OptionalWorkouts  *[]SessionWorkoutItem `json:"optional_workouts"`
		SetsReps          *string               `json:"sets_reps"`
		Notes             *string               `json:"notes"`
		Completed         *bool                 `json:"completed"`
		FormCheckMediaIDs *[]string             `json:"form_check_media_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.Unlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	ses, ok = s.sessions[id]
	if !ok {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}

	isTrainer := isCoachProfile(me)
	if isTrainer {
		if req.ProgramID != nil {
			pid := strings.TrimSpace(*req.ProgramID)
			if !ses.IsSelfScheduled && pid == "" {
				http.Error(w, "trainer-created sessions must link to a program_id", http.StatusBadRequest)
				return
			}
			if pid != "" {
				if _, exists := s.programs[pid]; !exists {
					http.Error(w, "program_id not found", http.StatusBadRequest)
					return
				}
			}
			ses.ProgramID = pid
		}
		if req.FocusText != nil {
			ses.FocusText = strings.TrimSpace(*req.FocusText)
		}
		if req.FocusVideoAssetID != nil {
			ses.FocusVideoAssetID = strings.TrimSpace(*req.FocusVideoAssetID)
		}
		if req.FocusAudioAssetID != nil {
			ses.FocusAudioAssetID = strings.TrimSpace(*req.FocusAudioAssetID)
		}
		if !ses.IsSelfScheduled && !hasFocusBrief(ses.FocusText, ses.FocusVideoAssetID, ses.FocusAudioAssetID) {
			http.Error(w, "focus brief is required (focus_text, focus_video_asset_id, or focus_audio_asset_id)", http.StatusBadRequest)
			return
		}
		if req.InPerson != nil {
			ses.InPerson = *req.InPerson
			if ses.InPerson {
				ses.TrainingMode = "in_person"
				if ses.ConductedByTrainerID == "" {
					ses.ConductedByTrainerID = me.UserID
					ses.ConductedByTrainerName = me.DisplayName
				}
				if ses.InPersonStartedAt == nil {
					t := time.Now().UTC()
					ses.InPersonStartedAt = &t
				}
			} else {
				ses.TrainingMode = "independent"
			}
		} else if req.TrainingMode != nil {
			tm := strings.TrimSpace(*req.TrainingMode)
			if tm == "in_person" {
				ses.TrainingMode = "in_person"
				ses.InPerson = true
				if ses.ConductedByTrainerID == "" {
					ses.ConductedByTrainerID = me.UserID
					ses.ConductedByTrainerName = me.DisplayName
				}
				if ses.InPersonStartedAt == nil {
					t := time.Now().UTC()
					ses.InPersonStartedAt = &t
				}
			} else if tm == "independent" {
				ses.TrainingMode = "independent"
				ses.InPerson = false
			}
		}
	}

	if isTrainer || ses.IsSelfScheduled {
		if req.WorkoutID != nil {
			ses.WorkoutID = strings.TrimSpace(*req.WorkoutID)
		}
		if req.WorkoutTitle != nil && strings.TrimSpace(*req.WorkoutTitle) != "" {
			ses.WorkoutTitle = strings.TrimSpace(*req.WorkoutTitle)
		}
		if req.ScheduledDate != nil && strings.TrimSpace(*req.ScheduledDate) != "" {
			ses.ScheduledDate = strings.TrimSpace(*req.ScheduledDate)
		}
		if req.StartTime != nil {
			ses.StartTime = strings.TrimSpace(*req.StartTime)
		}
		if req.DurationMinutes != nil && *req.DurationMinutes > 0 {
			ses.DurationMinutes = *req.DurationMinutes
		}
		nowUTC := time.Now().UTC()
		addedRole := "client"
		if isTrainer {
			addedRole = "trainer"
		}
		if req.PrimaryWorkouts != nil {
			if !isTrainer && dropsTrainerExercise(ses, ses.PrimaryWorkouts, *req.PrimaryWorkouts) {
				http.Error(w, "clients cannot remove trainer-added exercises; use skip with a reason instead", http.StatusForbidden)
				return
			}
			hydrated := s.hydrateSessionWorkoutsLocked(ses.ClientID, *req.PrimaryWorkouts)
			ses.PrimaryWorkouts = mergeWorkoutMetadata(ses, ses.PrimaryWorkouts, hydrated, addedRole, me.UserID, nowUTC)
		}
		if req.OptionalWorkouts != nil {
			if !isTrainer && dropsTrainerExercise(ses, ses.OptionalWorkouts, *req.OptionalWorkouts) {
				http.Error(w, "clients cannot remove trainer-added exercises; use skip with a reason instead", http.StatusForbidden)
				return
			}
			hydrated := s.hydrateSessionWorkoutsLocked(ses.ClientID, *req.OptionalWorkouts)
			ses.OptionalWorkouts = mergeWorkoutMetadata(ses, ses.OptionalWorkouts, hydrated, addedRole, me.UserID, nowUTC)
		}
		if req.SetsReps != nil {
			ses.SetsReps = strings.TrimSpace(*req.SetsReps)
		}
	}

	if req.Status != nil && strings.TrimSpace(*req.Status) != "" {
		st := strings.TrimSpace(*req.Status)
		switch st {
		case "scheduled", "in_progress", "completed", "canceled", "rescheduled":
			ses.Status = st
		}
	}
	if req.Completed != nil {
		ses.Completed = *req.Completed
		if ses.Completed {
			now := time.Now().UTC()
			ses.CompletedAt = &now
			ses.Status = "completed"
			// 1-click complete: auto-record targets for any unlogged, unskipped exercises
			// and carry completed reps/weights forward to future scheduled sessions.
			s.autoCompleteAndCarryForwardLocked(ses, me, now)
		} else {
			ses.CompletedAt = nil
			if ses.Status == "completed" {
				ses.Status = "scheduled"
			}
		}
	}
	if req.Notes != nil {
		ses.Notes = strings.TrimSpace(*req.Notes)
	}
	if req.FormCheckMediaIDs != nil {
		ses.FormCheckMediaIDs = append([]string(nil), (*req.FormCheckMediaIDs)...)
	}

	ses.UpdatedAt = time.Now().UTC()
	writeJSON(w, http.StatusOK, cloneSession(ses))
}

func (s *Service) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	programID := ses.ProgramID
	isSelfScheduled := ses.IsSelfScheduled
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	// Clients cannot delete Program-linked sessions (must reschedule or cancel instead).
	if !isCoachProfile(me) && (programID != "" || !isSelfScheduled) {
		http.Error(w, "clients cannot delete program-linked sessions; reschedule or cancel instead", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	delete(s.sessions, id)
	delete(s.sessionLogs, id)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (s *Service) handleSchedulePriorHistory(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)

	clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
	if clientID == "" {
		clientID = me.UserID
	}
	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	workoutID := strings.TrimSpace(r.URL.Query().Get("workout_id"))
	if workoutID == "" {
		http.Error(w, "workout_id is required", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	wkt := s.workouts[workoutID]
	history := s.collectWorkoutHistoryLocked(clientID, workoutID)
	suggested, defaults := s.computeWorkoutTargetsForClientLocked(clientID, wkt, history)
	workoutTitle := ""
	if wkt != nil {
		workoutTitle = wkt.Title
	} else if len(history) > 0 {
		workoutTitle = history[0].WorkoutTitle
	}
	s.mu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"client_id":          clientID,
		"workout_id":         workoutID,
		"workout_title":      workoutTitle,
		"used_prior_numbers": suggested.UsedPriorNumbers,
		"suggested":          suggested,
		"default_targets":    defaults,
		"history":            history,
	})
}

func (s *Service) handleRescheduleSession(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	var req struct {
		ScheduledDate   string `json:"scheduled_date"`
		StartTime       string `json:"start_time"`
		DurationMinutes int    `json:"duration_minutes"`
		Reason          string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	req.ScheduledDate = strings.TrimSpace(req.ScheduledDate)
	req.StartTime = strings.TrimSpace(req.StartTime)
	req.Reason = strings.TrimSpace(req.Reason)
	if req.ScheduledDate == "" && req.StartTime == "" {
		http.Error(w, "scheduled_date or start_time is required", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	ses, ok = s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	prevDate := ses.ScheduledDate
	prevTime := ses.StartTime
	if req.ScheduledDate != "" {
		ses.ScheduledDate = req.ScheduledDate
	}
	if req.StartTime != "" {
		ses.StartTime = req.StartTime
	}
	if req.DurationMinutes > 0 {
		ses.DurationMinutes = req.DurationMinutes
	}
	ses.Status = "rescheduled"
	ses.Completed = false
	ses.CompletedAt = nil
	if req.Reason != "" {
		if ses.Notes != "" {
			ses.Notes += "\n"
		}
		ses.Notes += "Rescheduled: " + req.Reason
	}
	ses.UpdatedAt = time.Now().UTC()
	cp := cloneSession(ses)

	trainerID := ses.TrainerID
	clientName := me.DisplayName
	if prof, ok := s.profiles[ses.ClientID]; ok {
		clientName = prof.DisplayName
		if trainerID == "" {
			trainerID = prof.TrainerID
		}
	}
	if trainerID == "" {
		trainerID = "trainer-default"
	}
	s.mu.Unlock()

	notified := false
	if !isCoachProfile(me) {
		body := fmt.Sprintf("%s rescheduled %q from %s %s to %s %s",
			clientName, cp.WorkoutTitle, prevDate, prevTime, cp.ScheduledDate, cp.StartTime)
		if req.Reason != "" {
			body += " (" + req.Reason + ")"
		}
		if s.deps.Notify != nil {
			s.deps.Notify.Send(r.Context(), notify.Notification{
				UserID:  trainerID,
				Title:   fmt.Sprintf("Session Rescheduled: %s", clientName),
				Body:    body,
				LinkURL: "/schedule",
				Level:   "info",
			})
			notified = true
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session":          cp,
		"trainer_notified": notified,
	})
}

func (s *Service) handleCancelSession(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	var req struct {
		Reason string `json:"reason"`
	}
	// Reason body is optional.
	_ = json.NewDecoder(r.Body).Decode(&req)
	req.Reason = strings.TrimSpace(req.Reason)

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	ses, ok = s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	ses.Status = "canceled"
	ses.Completed = false
	ses.CompletedAt = nil
	ses.CanceledReason = req.Reason
	ses.UpdatedAt = time.Now().UTC()
	cp := cloneSession(ses)

	trainerID := ses.TrainerID
	clientName := me.DisplayName
	var sharedTrainers []string
	if prof, ok := s.profiles[ses.ClientID]; ok {
		clientName = prof.DisplayName
		if trainerID == "" {
			trainerID = prof.TrainerID
		}
		sharedTrainers = append([]string(nil), prof.SharedWithTrainerIDs...)
	}
	if trainerID == "" {
		trainerID = "trainer-default"
	}
	s.mu.Unlock()

	// Notify the trainer without removing the session from the schedule.
	body := fmt.Sprintf("%s canceled scheduled workout %q (%s %s)",
		clientName, cp.WorkoutTitle, cp.ScheduledDate, cp.StartTime)
	if req.Reason != "" {
		body += " — Reason: " + req.Reason
	}
	trainerNotified := false
	if s.deps.Notify != nil {
		s.deps.Notify.Send(r.Context(), notify.Notification{
			UserID:  trainerID,
			Title:   fmt.Sprintf("Workout Canceled: %s", clientName),
			Body:    body,
			LinkURL: "/schedule",
			Level:   "warning",
		})
		trainerNotified = true
	}
	if s.deps.Chat != nil {
		pids := append([]string{trainerID, cp.ClientID}, sharedTrainers...)
		room := s.deps.Chat.EnsureRoom(
			fmt.Sprintf("Coaching: %s", clientName),
			"coaching",
			cp.ClientID,
			pids,
			map[string]any{"client_id": cp.ClientID},
		)
		_, _ = s.deps.Chat.PostMessage(r.Context(), chat.Message{
			RoomID:       room.ID,
			SenderUserID: cp.ClientID,
			SenderName:   clientName,
			SenderRole:   "client",
			Channel:      "chat",
			Body:         body,
			Status:       "sent",
			Metadata:     map[string]any{"kind": "session_canceled", "session_id": cp.ID},
		})
		trainerNotified = true
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session":          cp,
		"trainer_notified": trainerNotified,
	})
}

func (s *Service) handleCheckInSession(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	var req struct {
		Lat *float64 `json:"lat"`
		Lng *float64 `json:"lng"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	ses, ok = s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientProf := s.profiles[ses.ClientID]

	now := time.Now().UTC()
	ses.CheckedInAt = &now
	if req.Lat != nil {
		v := *req.Lat
		ses.CheckInLat = &v
	}
	if req.Lng != nil {
		v := *req.Lng
		ses.CheckInLng = &v
	}

	var distM *float64
	atPreferredGym := false
	preferredGymName := ""
	if clientProf != nil {
		preferredGymName = clientProf.PreferredGymName
		if req.Lat != nil && req.Lng != nil && clientProf.PreferredGymLat != nil && clientProf.PreferredGymLng != nil {
			d := haversineMeters(*req.Lat, *req.Lng, *clientProf.PreferredGymLat, *clientProf.PreferredGymLng)
			d = math.Round(d*10) / 10
			distM = &d
			ses.CheckInDistanceM = &d
			atPreferredGym = d <= preferredGymRadiusMeters
		}
	}
	ses.CheckInVerified = atPreferredGym
	if ses.Status == "" || ses.Status == "scheduled" || ses.Status == "rescheduled" {
		ses.Status = "in_progress"
	}
	ses.UpdatedAt = now
	cp := cloneSession(ses)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"session":            cp,
		"at_preferred_gym":   atPreferredGym,
		"distance_meters":    distM,
		"preferred_gym_name": preferredGymName,
	})
}

func (s *Service) handleListSessionLogs(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	raw := s.sessionLogs[id]
	out := make([]*SessionWorkoutLog, 0, len(raw))
	for _, lg := range raw {
		c := *lg
		out = append(out, &c)
	}
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": out})
}

func (s *Service) handleRecordSessionLog(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	var req SessionWorkoutLog
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	req.WorkoutID = strings.TrimSpace(req.WorkoutID)
	req.WorkoutTitle = strings.TrimSpace(req.WorkoutTitle)
	if req.WorkoutID == "" && req.WorkoutTitle == "" {
		http.Error(w, "workout_id or workout_title is required", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	ses, ok = s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	if req.WorkoutTitle == "" && req.WorkoutID != "" {
		if wkt, exists := s.workouts[req.WorkoutID]; exists {
			req.WorkoutTitle = wkt.Title
		}
	}
	if req.Unit == "" {
		req.Unit = "lb"
	}
	now := time.Now().UTC()
	req.SessionID = id
	req.ClientID = ses.ClientID
	req.RecordedAt = now
	req.Notes = strings.TrimSpace(req.Notes)
	req.SkipReason = strings.TrimSpace(req.SkipReason)
	req.LoggedByUserID = me.UserID
	req.LoggedByRole = me.Role

	// Sync origin and skip state with matching session exercise item.
	if item := findSessionExerciseMut(ses, req.WorkoutID, ""); item != nil {
		req.AddedByRole = effectiveAddedByRole(ses, *item)
		req.AddedByUserID = item.AddedByUserID
		if req.Skipped {
			item.Skipped = true
			item.SkipReason = req.SkipReason
			t := now
			item.SkippedAt = &t
			item.SkippedByUserID = me.UserID
			req.Completed = false
		} else if req.Completed {
			item.Skipped = false
			item.SkipReason = ""
			item.SkippedAt = nil
			item.SkippedByUserID = ""
		}
	}

	// Upsert by workout_id within the session so repeated saves update cleanly.
	var saved *SessionWorkoutLog
	existing := s.sessionLogs[id]
	for i, lg := range existing {
		if req.WorkoutID != "" && lg.WorkoutID == req.WorkoutID {
			req.ID = lg.ID
			cp := req
			existing[i] = &cp
			saved = &cp
			break
		}
	}
	if saved == nil {
		req.ID = s.newEntityUUID("slog-")
		cp := req
		s.sessionLogs[id] = append(s.sessionLogs[id], &cp)
		saved = &cp
	}

	if ses.Status == "" || ses.Status == "scheduled" || ses.Status == "rescheduled" {
		ses.Status = "in_progress"
	}
	ses.UpdatedAt = now
	if saved.Completed && !saved.Skipped {
		s.propagateWorkoutTargetsLocked(ses, saved.WorkoutID, saved.RecordedSets, saved.RecordedReps, saved.RecordedWeight, saved.Unit)
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusCreated, saved)
}

func (s *Service) handleReviewSession(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	if !isCoachProfile(me) {
		http.Error(w, "forbidden: only trainers can mark workouts reviewed", http.StatusForbidden)
		return
	}

	var req struct {
		Reviewed *bool `json:"reviewed"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	reviewed := true
	if req.Reviewed != nil {
		reviewed = *req.Reviewed
	}

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	ses, ok = s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	now := time.Now().UTC()
	ses.TrainerReviewed = reviewed
	if reviewed {
		t := now
		ses.TrainerReviewedAt = &t
		ses.TrainerReviewedByID = me.UserID
		ses.TrainerReviewedByName = me.DisplayName
	} else {
		ses.TrainerReviewedAt = nil
		ses.TrainerReviewedByID = ""
		ses.TrainerReviewedByName = ""
	}
	ses.UpdatedAt = now
	cp := cloneSession(ses)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"session": cp,
	})
}

// autoCompleteAndCarryForwardLocked records completion logs using current target sets/reps/weight
// for any unlogged, unskipped primary workouts when a client 1-click completes a session,
// and propagates all completed workout numbers forward to future scheduled sessions.
func (s *Service) autoCompleteAndCarryForwardLocked(ses *ScheduledSession, actor *Profile, now time.Time) {
	if ses == nil {
		return
	}
	existingByWorkout := make(map[string]*SessionWorkoutLog)
	for _, lg := range s.sessionLogs[ses.ID] {
		existingByWorkout[lg.WorkoutID] = lg
	}

	for _, item := range ses.PrimaryWorkouts {
		if item.Skipped || item.WorkoutID == "" {
			continue
		}
		if lg, ok := existingByWorkout[item.WorkoutID]; ok {
			if lg.Skipped {
				continue
			}
			if !lg.Completed {
				lg.Completed = true
				lg.RecordedAt = now
			}
			s.propagateWorkoutTargetsLocked(ses, lg.WorkoutID, lg.RecordedSets, lg.RecordedReps, lg.RecordedWeight, firstNonEmpty(lg.Unit, item.Unit, "lb"))
			continue
		}
		unit := firstNonEmpty(item.Unit, "lb")
		lg := &SessionWorkoutLog{
			ID:               s.newEntityUUID("slog-"),
			SessionID:        ses.ID,
			ClientID:         ses.ClientID,
			WorkoutID:        item.WorkoutID,
			WorkoutTitle:     item.WorkoutTitle,
			IsOptional:       false,
			TargetSets:       item.TargetSets,
			TargetReps:       item.TargetReps,
			TargetWeight:     item.TargetWeight,
			RecordedSets:     item.TargetSets,
			RecordedReps:     item.TargetReps,
			RecordedWeight:   item.TargetWeight,
			Unit:             unit,
			UsedPriorNumbers: item.UsedPriorNumbers,
			Completed:        true,
			LoggedByUserID:   actor.UserID,
			LoggedByRole:     actor.Role,
			AddedByRole:      effectiveAddedByRole(ses, item),
			AddedByUserID:    item.AddedByUserID,
			RecordedAt:       now,
		}
		s.sessionLogs[ses.ID] = append(s.sessionLogs[ses.ID], lg)
		s.propagateWorkoutTargetsLocked(ses, item.WorkoutID, item.TargetSets, item.TargetReps, item.TargetWeight, unit)
	}
}

// propagateWorkoutTargetsLocked updates future uncompleted, non-canceled scheduled sessions for
// the same client that contain workoutID, carrying forward completed sets/reps/weight (plus any
// configured progression step-ups between occurrences).
func (s *Service) propagateWorkoutTargetsLocked(completedSes *ScheduledSession, workoutID string, sets, reps int, weight float64, unit string) {
	if completedSes == nil || workoutID == "" {
		return
	}
	if sets <= 0 && reps <= 0 && weight <= 0 {
		return
	}
	completedItem := findSessionExerciseMut(completedSes, workoutID, "")
	completedOcc := 0
	if completedItem != nil {
		completedOcc = completedItem.OccurrenceIndex
	}

	for _, other := range s.sessions {
		if other.ID == completedSes.ID || other.ClientID != completedSes.ClientID {
			continue
		}
		if other.Completed || other.Status == "completed" || other.Status == "canceled" {
			continue
		}
		isFuture := other.ScheduledDate > completedSes.ScheduledDate ||
			(other.ScheduledDate == completedSes.ScheduledDate && other.StartTime > completedSes.StartTime)
		if !isFuture {
			continue
		}
		updateList := func(items []SessionWorkoutItem) bool {
			changed := false
			for i := range items {
				if items[i].WorkoutID != workoutID {
					continue
				}
				nextWeight := weight
				if items[i].ProgressionEveryN > 0 && items[i].ProgressionAmount != 0 && completedOcc > 0 && items[i].OccurrenceIndex > completedOcc {
					prevSteps := (completedOcc - 1) / items[i].ProgressionEveryN
					futureSteps := (items[i].OccurrenceIndex - 1) / items[i].ProgressionEveryN
					if delta := futureSteps - prevSteps; delta > 0 {
						nextWeight = weight + float64(delta)*items[i].ProgressionAmount
					}
				}
				if sets > 0 {
					items[i].TargetSets = sets
				}
				if reps > 0 {
					items[i].TargetReps = reps
				}
				items[i].TargetWeight = nextWeight
				if unit != "" {
					items[i].Unit = unit
				}
				items[i].UsedPriorNumbers = true
				changed = true
			}
			return changed
		}
		changedPrimary := updateList(other.PrimaryWorkouts)
		changedOptional := updateList(other.OptionalWorkouts)
		if changedPrimary || changedOptional {
			other.UpdatedAt = time.Now().UTC()
		}
	}
}

func (s *Service) handleStartInPersonTraining(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	if !isCoachProfile(me) {
		http.Error(w, "forbidden: only trainers can start in-person training mode", http.StatusForbidden)
		return
	}

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	ses, ok = s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	if ses.Status == "canceled" {
		s.mu.Unlock()
		http.Error(w, "cannot start in-person training on a canceled session", http.StatusBadRequest)
		return
	}

	now := time.Now().UTC()
	ses.InPerson = true
	ses.TrainingMode = "in_person"
	ses.ConductedByTrainerID = me.UserID
	ses.ConductedByTrainerName = me.DisplayName
	if ses.InPersonStartedAt == nil {
		t := now
		ses.InPersonStartedAt = &t
	}
	if ses.Status == "" || ses.Status == "scheduled" || ses.Status == "rescheduled" {
		ses.Status = "in_progress"
	}
	ses.UpdatedAt = now
	cp := cloneSession(ses)

	rawLogs := s.sessionLogs[id]
	logs := make([]*SessionWorkoutLog, 0, len(rawLogs))
	for _, lg := range rawLogs {
		c := *lg
		logs = append(logs, &c)
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"session": cp,
		"logs":    logs,
	})
}

func (s *Service) handleAddSessionExercise(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")

	var req struct {
		WorkoutID    string  `json:"workout_id"`
		WorkoutTitle string  `json:"workout_title"`
		Bucket       string  `json:"bucket"` // "primary" | "optional"
		TargetSets   int     `json:"target_sets"`
		TargetReps   int     `json:"target_reps"`
		TargetWeight float64 `json:"target_weight"`
		Unit         string  `json:"unit"`
		Notes        string  `json:"notes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	req.WorkoutID = strings.TrimSpace(req.WorkoutID)
	req.WorkoutTitle = strings.TrimSpace(req.WorkoutTitle)
	req.Notes = strings.TrimSpace(req.Notes)
	if req.WorkoutID == "" && req.WorkoutTitle == "" {
		http.Error(w, "workout_id or workout_title is required", http.StatusBadRequest)
		return
	}
	bucket := strings.ToLower(strings.TrimSpace(req.Bucket))
	if bucket != "optional" {
		bucket = "primary"
	}

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	ses, ok = s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	if ses.Status == "canceled" {
		s.mu.Unlock()
		http.Error(w, "cannot add exercises to a canceled session", http.StatusBadRequest)
		return
	}

	wid := req.WorkoutID
	if wid == "" {
		wid = "custom-" + newID()[:10]
	}
	// Ensure unique workout_id within the session if the same exercise is added twice.
	if findSessionExerciseMut(ses, wid, "") != nil {
		wid = wid + "-" + newID()[:6]
	}

	item := SessionWorkoutItem{
		WorkoutID:    wid,
		WorkoutTitle: req.WorkoutTitle,
		TargetSets:   req.TargetSets,
		TargetReps:   req.TargetReps,
		TargetWeight: req.TargetWeight,
		Unit:         strings.TrimSpace(req.Unit),
		Notes:        req.Notes,
	}
	// If the caller picked a library workout, hydrate prior history/defaults before uniquifying ID.
	if req.WorkoutID != "" && req.TargetSets == 0 && req.TargetReps == 0 && req.TargetWeight == 0 {
		wkt := s.workouts[req.WorkoutID]
		hist := s.collectWorkoutHistoryLocked(ses.ClientID, req.WorkoutID)
		suggested, _ := s.computeWorkoutTargetsLocked(wkt, hist)
		if item.WorkoutTitle == "" {
			item.WorkoutTitle = suggested.WorkoutTitle
		}
		item.TargetSets = suggested.TargetSets
		item.TargetReps = suggested.TargetReps
		item.TargetWeight = suggested.TargetWeight
		if item.Unit == "" {
			item.Unit = suggested.Unit
		}
		item.UsedPriorNumbers = suggested.UsedPriorNumbers
	} else {
		if item.WorkoutTitle == "" && req.WorkoutID != "" {
			if wkt, exists := s.workouts[req.WorkoutID]; exists {
				item.WorkoutTitle = wkt.Title
			}
		}
		if item.TargetSets <= 0 {
			item.TargetSets = 3
		}
		if item.TargetReps <= 0 {
			item.TargetReps = 10
		}
		if item.Unit == "" {
			item.Unit = "lb"
		}
	}

	now := time.Now().UTC()
	addedRole := "client"
	if isCoachProfile(me) {
		addedRole = "trainer"
	}
	item.AddedByRole = addedRole
	item.AddedByUserID = me.UserID
	t := now
	item.AddedAt = &t

	if bucket == "optional" {
		ses.OptionalWorkouts = append(ses.OptionalWorkouts, item)
	} else {
		ses.PrimaryWorkouts = append(ses.PrimaryWorkouts, item)
	}
	ses.UpdatedAt = now
	cp := cloneSession(ses)
	s.mu.Unlock()

	writeJSON(w, http.StatusCreated, map[string]any{
		"session":  cp,
		"exercise": item,
		"bucket":   bucket,
	})
}

func (s *Service) handleRemoveSessionExercise(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")
	workoutID := strings.TrimSpace(r.PathValue("workoutId"))
	bucketHint := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("bucket")))

	if workoutID == "" {
		http.Error(w, "workoutId is required", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	ses, ok = s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}

	foundBucket := ""
	foundIdx := -1
	var foundItem SessionWorkoutItem

	if bucketHint == "" || bucketHint == "primary" {
		for i, item := range ses.PrimaryWorkouts {
			if item.WorkoutID == workoutID {
				foundBucket = "primary"
				foundIdx = i
				foundItem = item
				break
			}
		}
	}
	if foundIdx == -1 && (bucketHint == "" || bucketHint == "optional") {
		for i, item := range ses.OptionalWorkouts {
			if item.WorkoutID == workoutID {
				foundBucket = "optional"
				foundIdx = i
				foundItem = item
				break
			}
		}
	}
	if foundIdx == -1 {
		s.mu.Unlock()
		http.Error(w, "exercise not found in session", http.StatusNotFound)
		return
	}

	// Clients cannot remove trainer-added exercises; they may only remove exercises they added themselves.
	if !isCoachProfile(me) && effectiveAddedByRole(ses, foundItem) != "client" {
		s.mu.Unlock()
		http.Error(w, "clients cannot remove trainer-added exercises; use skip with a reason instead", http.StatusForbidden)
		return
	}

	if foundBucket == "primary" {
		ses.PrimaryWorkouts = append(ses.PrimaryWorkouts[:foundIdx], ses.PrimaryWorkouts[foundIdx+1:]...)
	} else {
		ses.OptionalWorkouts = append(ses.OptionalWorkouts[:foundIdx], ses.OptionalWorkouts[foundIdx+1:]...)
	}
	ses.UpdatedAt = time.Now().UTC()
	cp := cloneSession(ses)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"session":            cp,
		"removed_workout_id": workoutID,
		"bucket":             foundBucket,
	})
}

func (s *Service) handleSkipSessionExercise(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	id := r.PathValue("id")
	workoutID := strings.TrimSpace(r.PathValue("workoutId"))
	if workoutID == "" {
		http.Error(w, "workoutId is required", http.StatusBadRequest)
		return
	}

	var req struct {
		Skipped *bool  `json:"skipped"`
		Reason  string `json:"reason"`
		Bucket  string `json:"bucket"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	skipped := true
	if req.Skipped != nil {
		skipped = *req.Skipped
	}
	reason := strings.TrimSpace(req.Reason)
	if skipped && reason == "" {
		http.Error(w, "skip reason is required", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	ses, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	clientID := ses.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	ses, ok = s.sessions[id]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}

	isOptional := false
	item := findSessionExerciseMut(ses, workoutID, strings.ToLower(strings.TrimSpace(req.Bucket)))
	if item == nil {
		s.mu.Unlock()
		http.Error(w, "exercise not found in session", http.StatusNotFound)
		return
	}
	for i := range ses.OptionalWorkouts {
		if &ses.OptionalWorkouts[i] == item {
			isOptional = true
			break
		}
	}

	now := time.Now().UTC()
	if skipped {
		item.Skipped = true
		item.SkipReason = reason
		t := now
		item.SkippedAt = &t
		item.SkippedByUserID = me.UserID
	} else {
		item.Skipped = false
		item.SkipReason = ""
		item.SkippedAt = nil
		item.SkippedByUserID = ""
	}

	// Upsert matching workout log so trainer history & reporting show skipped exercises + reasons.
	var savedLog *SessionWorkoutLog
	for _, lg := range s.sessionLogs[id] {
		if lg.WorkoutID == workoutID {
			lg.Skipped = skipped
			lg.SkipReason = item.SkipReason
			if skipped {
				lg.Completed = false
			}
			lg.LoggedByUserID = me.UserID
			lg.LoggedByRole = me.Role
			lg.AddedByRole = effectiveAddedByRole(ses, *item)
			lg.AddedByUserID = item.AddedByUserID
			lg.RecordedAt = now
			cpLog := *lg
			savedLog = &cpLog
			break
		}
	}
	if savedLog == nil {
		lg := &SessionWorkoutLog{
			ID:               s.newEntityUUID("slog-"),
			SessionID:        id,
			ClientID:         ses.ClientID,
			WorkoutID:        item.WorkoutID,
			WorkoutTitle:     item.WorkoutTitle,
			IsOptional:       isOptional,
			TargetSets:       item.TargetSets,
			TargetReps:       item.TargetReps,
			TargetWeight:     item.TargetWeight,
			Unit:             firstNonEmpty(item.Unit, "lb"),
			UsedPriorNumbers: item.UsedPriorNumbers,
			Completed:        false,
			Skipped:          skipped,
			SkipReason:       item.SkipReason,
			LoggedByUserID:   me.UserID,
			LoggedByRole:     me.Role,
			AddedByRole:      effectiveAddedByRole(ses, *item),
			AddedByUserID:    item.AddedByUserID,
			RecordedAt:       now,
		}
		s.sessionLogs[id] = append(s.sessionLogs[id], lg)
		cpLog := *lg
		savedLog = &cpLog
	}

	if ses.Status == "" || ses.Status == "scheduled" || ses.Status == "rescheduled" {
		ses.Status = "in_progress"
	}
	ses.UpdatedAt = now
	cp := cloneSession(ses)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"session": cp,
		"log":     savedLog,
	})
}

func (s *Service) handleActiveWorkout(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)

	clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
	if clientID == "" || !isCoachProfile(me) {
		clientID = me.UserID
	}
	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	refTime := time.Now()
	if nowParam := strings.TrimSpace(r.URL.Query().Get("now")); nowParam != "" {
		if parsed, err := time.Parse(time.RFC3339, nowParam); err == nil {
			refTime = parsed
		}
	}

	s.mu.RLock()
	var best *ScheduledSession
	var bestDiff time.Duration = math.MaxInt64
	for _, ses := range s.sessions {
		if ses.ClientID != clientID {
			continue
		}
		if ses.Completed || ses.Status == "completed" || ses.Status == "canceled" {
			continue
		}
		active, diff := isSessionInActiveWindow(ses, refTime)
		if !active {
			continue
		}
		// Prefer an already checked-in / in_progress session, otherwise closest scheduled start.
		if best == nil ||
			(ses.Status == "in_progress" && best.Status != "in_progress") ||
			(ses.Status == best.Status && diff < bestDiff) {
			best = cloneSession(ses)
			bestDiff = diff
		}
	}

	logs := make([]*SessionWorkoutLog, 0)
	if best != nil {
		for _, lg := range s.sessionLogs[best.ID] {
			c := *lg
			logs = append(logs, &c)
		}
	}
	s.mu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"active":  best != nil,
		"session": best,
		"logs":    logs,
	})
}

func (s *Service) handleAIGenerateSchedule(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)

	var req struct {
		ClientID        string   `json:"client_id"`
		Mode            string   `json:"mode"` // "ai" | "trainer_approved" | "generic"
		FocusGoal       string   `json:"focus_goal"`
		ScheduledDate   string   `json:"scheduled_date"`
		StartTime       string   `json:"start_time"`
		DurationMinutes int      `json:"duration_minutes"`
		WorkoutIDs      []string `json:"workout_ids"`
		GenericTitle    string   `json:"generic_title"`
		Save            *bool    `json:"save"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	clientID := strings.TrimSpace(req.ClientID)
	if clientID == "" || !isCoachProfile(me) {
		clientID = me.UserID
	}
	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "ai"
	}
	now := time.Now()
	if strings.TrimSpace(req.ScheduledDate) == "" {
		req.ScheduledDate = now.Format("2006-01-02")
	}
	if strings.TrimSpace(req.StartTime) == "" {
		req.StartTime = nextQuarterHour(now)
	}
	if req.DurationMinutes <= 0 {
		req.DurationMinutes = 45
	}
	shouldSave := true
	if req.Save != nil {
		shouldSave = *req.Save
	}

	s.mu.RLock()
	clientProf := s.profiles[clientID]
	var activeProgram *Program
	for _, prg := range s.programs {
		if prg.ClientID == clientID && prg.Active {
			cp := *prg
			activeProgram = &cp
			break
		}
	}

	clientEquip := make([]*EquipmentItem, 0)
	equipNames := make([]string, 0)
	for _, eq := range s.equipment {
		if eq.ClientID == clientID {
			clientEquip = append(clientEquip, eq)
			equipNames = append(equipNames, eq.Name)
		}
	}

	// Gather eligible workouts (not archived, visible to client).
	candidates := make([]*Workout, 0, len(s.workouts))
	for _, wkt := range s.workouts {
		if wkt.Archived {
			continue
		}
		if len(clientEquip) == 0 || workoutMatchesClientEquipment(wkt, clientEquip) {
			candidates = append(candidates, wkt)
		}
	}
	if len(candidates) == 0 {
		for _, wkt := range s.workouts {
			if !wkt.Archived {
				candidates = append(candidates, wkt)
			}
		}
	}
	slices.SortFunc(candidates, func(a, b *Workout) int { return strings.Compare(a.ID, b.ID) })

	primary := make([]SessionWorkoutItem, 0)
	optional := make([]SessionWorkoutItem, 0)
	sessionTitle := ""
	focusText := ""

	switch mode {
	case "generic":
		sessionTitle = strings.TrimSpace(req.GenericTitle)
		if sessionTitle == "" {
			sessionTitle = "Self-Guided Conditioning Session"
		}
		focusText = strings.TrimSpace(req.FocusGoal)
		if focusText == "" {
			focusText = "Self-scheduled generic workout: focus on steady pacing, full range of motion, and core bracing."
		}
		primary = append(primary, SessionWorkoutItem{
			WorkoutID:    "generic-" + newID()[:8],
			WorkoutTitle: sessionTitle,
			TargetSets:   3,
			TargetReps:   12,
			TargetWeight: 0,
			Unit:         "lb",
		})

	case "trainer_approved":
		selected := make([]*Workout, 0)
		for _, wid := range req.WorkoutIDs {
			if wkt, ok := s.workouts[strings.TrimSpace(wid)]; ok {
				selected = append(selected, wkt)
			}
		}
		if len(selected) == 0 && len(candidates) > 0 {
			selected = candidates[:min(3, len(candidates))]
		}
		for i, wkt := range selected {
			hist := s.collectWorkoutHistoryLocked(clientID, wkt.ID)
			item, _ := s.computeWorkoutTargetsLocked(wkt, hist)
			if i < 2 || len(selected) <= 2 {
				primary = append(primary, item)
			} else {
				optional = append(optional, item)
			}
		}
		sessionTitle = "Trainer-Approved Self Session"
		if len(primary) > 0 {
			sessionTitle = primary[0].WorkoutTitle + " & Accessories"
		}
		focusText = strings.TrimSpace(req.FocusGoal)
		if focusText == "" {
			focusText = "Trainer-approved workout selection using your prior recorded reps & weights where available."
		}

	default: // "ai"
		goalLower := strings.ToLower(req.FocusGoal)
		// Rank candidates slightly by goal keyword match, then pick up to 3 primary + 1 optional.
		ranked := append([]*Workout(nil), candidates...)
		if goalLower != "" {
			slices.SortStableFunc(ranked, func(a, b *Workout) int {
				aMatch := strings.Contains(strings.ToLower(a.Category+" "+a.Title+" "+a.Description), goalLower)
				bMatch := strings.Contains(strings.ToLower(b.Category+" "+b.Title+" "+b.Description), goalLower)
				if aMatch && !bMatch {
					return -1
				}
				if !aMatch && bMatch {
					return 1
				}
				return 0
			})
		}
		for i, wkt := range ranked {
			if i >= 4 {
				break
			}
			hist := s.collectWorkoutHistoryLocked(clientID, wkt.ID)
			item, _ := s.computeWorkoutTargetsLocked(wkt, hist)
			if i < 3 {
				primary = append(primary, item)
			} else {
				optional = append(optional, item)
			}
		}
		sessionTitle = "AI-Generated Training Session"
		if activeProgram != nil {
			sessionTitle = fmt.Sprintf("AI Session — %s", activeProgram.Name)
		}
		var focusParts []string
		if req.FocusGoal != "" {
			focusParts = append(focusParts, "Goal: "+strings.TrimSpace(req.FocusGoal)+".")
		}
		if activeProgram != nil {
			focusParts = append(focusParts, fmt.Sprintf("Aligned with active program %q (%s).", activeProgram.Name, activeProgram.Goal))
		}
		if len(equipNames) > 0 {
			focusParts = append(focusParts, "Matched to your available equipment: "+strings.Join(equipNames, ", ")+".")
		}
		focusParts = append(focusParts, "Targets are pre-filled from your prior recorded performance where available.")
		focusText = strings.Join(focusParts, " ")
	}

	trainerID := "trainer-default"
	if clientProf != nil && clientProf.TrainerID != "" {
		trainerID = clientProf.TrainerID
	}
	s.mu.RUnlock()

	programID := ""
	if activeProgram != nil {
		programID = activeProgram.ID
	}
	nowUTC := now.UTC()
	addedRole := "client"
	if isCoachProfile(me) {
		addedRole = "trainer"
	}
	primary = stampWorkoutOrigin(primary, addedRole, me.UserID, nowUTC)
	optional = stampWorkoutOrigin(optional, addedRole, me.UserID, nowUTC)

	ses := &ScheduledSession{
		ID:               s.newEntityUUID("ses-"),
		ProgramID:        programID,
		ClientID:         clientID,
		TrainerID:        trainerID,
		WorkoutTitle:     sessionTitle,
		ScheduledDate:    req.ScheduledDate,
		StartTime:        req.StartTime,
		DurationMinutes:  req.DurationMinutes,
		Status:           "scheduled",
		TrainingMode:     "independent",
		InPerson:         false,
		IsSelfScheduled:  true,
		AIGenerated:      mode == "ai",
		FocusText:        focusText,
		PrimaryWorkouts:  primary,
		OptionalWorkouts: optional,
		CreatedAt:        nowUTC,
		UpdatedAt:        nowUTC,
	}
	if len(primary) > 0 {
		ses.WorkoutID = primary[0].WorkoutID
		ses.SetsReps = fmt.Sprintf("%dx%d", primary[0].TargetSets, primary[0].TargetReps)
	}

	if shouldSave {
		s.mu.Lock()
		s.sessions[ses.ID] = cloneSession(ses)
		s.mu.Unlock()
	}

	status := http.StatusOK
	if shouldSave {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{
		"session":        ses,
		"saved":          shouldSave,
		"active_program": activeProgram,
		"used_equipment": equipNames,
	})
}

// ---------- Internal Schedule Helpers ----------

func hasFocusBrief(text, videoID, audioID string) bool {
	return strings.TrimSpace(text) != "" ||
		strings.TrimSpace(videoID) != "" ||
		strings.TrimSpace(audioID) != ""
}

func (s *Service) hydrateSessionWorkoutsLocked(clientID string, items []SessionWorkoutItem) []SessionWorkoutItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]SessionWorkoutItem, 0, len(items))
	for _, item := range items {
		item.WorkoutID = strings.TrimSpace(item.WorkoutID)
		item.WorkoutTitle = strings.TrimSpace(item.WorkoutTitle)
		item.Notes = strings.TrimSpace(item.Notes)
		wkt := s.workouts[item.WorkoutID]
		if item.WorkoutTitle == "" && wkt != nil {
			item.WorkoutTitle = wkt.Title
		}
		if item.TargetSets == 0 && item.TargetReps == 0 && item.TargetWeight == 0 && item.WorkoutID != "" {
			hist := s.collectWorkoutHistoryLocked(clientID, item.WorkoutID)
			suggested, _ := s.computeWorkoutTargetsForClientLocked(clientID, wkt, hist)
			item.TargetSets = suggested.TargetSets
			item.TargetReps = suggested.TargetReps
			item.TargetWeight = suggested.TargetWeight
			item.Unit = suggested.Unit
			item.UsedPriorNumbers = suggested.UsedPriorNumbers
		} else if item.Unit == "" {
			if wkt != nil && wkt.WeightUnit != "" {
				item.Unit = wkt.WeightUnit
			} else {
				item.Unit = "lb"
			}
		}
		out = append(out, item)
	}
	return out
}

func (s *Service) collectWorkoutHistoryLocked(clientID, workoutID string) []SessionWorkoutLog {
	history := make([]SessionWorkoutLog, 0)
	for _, logs := range s.sessionLogs {
		for _, lg := range logs {
			if lg.ClientID == clientID && lg.WorkoutID == workoutID {
				history = append(history, *lg)
			}
		}
	}
	slices.SortFunc(history, func(a, b SessionWorkoutLog) int {
		return b.RecordedAt.Compare(a.RecordedAt)
	})
	return history
}

func (s *Service) computeWorkoutTargetsForClientLocked(clientID string, wkt *Workout, history []SessionWorkoutLog) (suggested SessionWorkoutItem, defaults SessionWorkoutItem) {
	suggested, defaults = s.computeWorkoutTargetsLocked(wkt, history)
	if suggested.UsedPriorNumbers || clientID == "" {
		return suggested, defaults
	}
	workoutID := defaults.WorkoutID
	if workoutID == "" {
		return suggested, defaults
	}
	if prior, ok := s.latestPriorSessionWorkoutLocked(clientID, workoutID); ok {
		unit := prior.Unit
		if unit == "" {
			unit = defaults.Unit
		}
		sets := prior.TargetSets
		if sets <= 0 {
			sets = defaults.TargetSets
		}
		reps := prior.TargetReps
		if reps <= 0 {
			reps = defaults.TargetReps
		}
		return SessionWorkoutItem{
			WorkoutID:        workoutID,
			WorkoutTitle:     firstNonEmpty(prior.WorkoutTitle, defaults.WorkoutTitle),
			TargetSets:       sets,
			TargetReps:       reps,
			TargetWeight:     prior.TargetWeight,
			Unit:             unit,
			UsedPriorNumbers: true,
		}, defaults
	}
	return suggested, defaults
}

func (s *Service) latestPriorSessionWorkoutLocked(clientID, workoutID string) (SessionWorkoutItem, bool) {
	candidates := make([]*ScheduledSession, 0)
	for _, ses := range s.sessions {
		if ses.ClientID != clientID || ses.Status == "canceled" {
			continue
		}
		candidates = append(candidates, ses)
	}
	slices.SortFunc(candidates, func(a, b *ScheduledSession) int {
		if c := strings.Compare(b.ScheduledDate, a.ScheduledDate); c != 0 {
			return c
		}
		if c := strings.Compare(b.StartTime, a.StartTime); c != 0 {
			return c
		}
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})
	for _, ses := range candidates {
		for _, item := range append(append([]SessionWorkoutItem(nil), ses.PrimaryWorkouts...), ses.OptionalWorkouts...) {
			if item.WorkoutID == workoutID && !item.Skipped && (item.TargetSets > 0 || item.TargetReps > 0 || item.TargetWeight > 0) {
				return item, true
			}
		}
	}
	return SessionWorkoutItem{}, false
}

func (s *Service) computeWorkoutTargetsLocked(wkt *Workout, history []SessionWorkoutLog) (suggested SessionWorkoutItem, defaults SessionWorkoutItem) {
	defaults = SessionWorkoutItem{
		TargetSets:   3,
		TargetReps:   10,
		TargetWeight: 0,
		Unit:         "lb",
	}
	if wkt != nil {
		defaults.WorkoutID = wkt.ID
		defaults.WorkoutTitle = wkt.Title
		if wkt.DefaultSets > 0 {
			defaults.TargetSets = wkt.DefaultSets
		}
		if wkt.DefaultReps > 0 {
			defaults.TargetReps = wkt.DefaultReps
		}
		defaults.TargetWeight = wkt.DefaultWeight
		if wkt.WeightUnit != "" {
			defaults.Unit = wkt.WeightUnit
		}
	}

	// Prefer the most recent completed/recorded log for this client + workout.
	for _, lg := range history {
		if lg.Completed || lg.RecordedReps > 0 || lg.RecordedSets > 0 || lg.RecordedWeight > 0 {
			unit := lg.Unit
			if unit == "" {
				unit = defaults.Unit
			}
			sets := lg.RecordedSets
			if sets <= 0 {
				sets = defaults.TargetSets
			}
			reps := lg.RecordedReps
			if reps <= 0 {
				reps = defaults.TargetReps
			}
			suggested = SessionWorkoutItem{
				WorkoutID:        lg.WorkoutID,
				WorkoutTitle:     firstNonEmpty(lg.WorkoutTitle, defaults.WorkoutTitle),
				TargetSets:       sets,
				TargetReps:       reps,
				TargetWeight:     lg.RecordedWeight,
				Unit:             unit,
				UsedPriorNumbers: true,
			}
			return suggested, defaults
		}
	}

	suggested = defaults
	suggested.UsedPriorNumbers = false
	return suggested, defaults
}

// nextQuarterHour rounds t up to the next closest 15-minute slot (HH:MM).
func nextQuarterHour(t time.Time) string {
	rem := t.Minute() % 15
	if rem != 0 || t.Second() > 0 {
		t = t.Add(time.Duration(15-rem) * time.Minute)
	}
	t = t.Truncate(time.Minute)
	return t.Format("15:04")
}

// isSessionInActiveWindow checks whether a session is currently active (±45 min around its window).
func isSessionInActiveWindow(ses *ScheduledSession, ref time.Time) (bool, time.Duration) {
	if ses.ScheduledDate == "" {
		return false, 0
	}
	startStr := strings.TrimSpace(ses.StartTime)
	if startStr == "" {
		if ses.Status == "in_progress" && ses.ScheduledDate == ref.Format("2006-01-02") {
			return true, 0
		}
		return false, 0
	}
	startAt, err := time.ParseInLocation("2006-01-02 15:04", ses.ScheduledDate+" "+startStr, ref.Location())
	if err != nil {
		return false, 0
	}
	dur := time.Duration(ses.DurationMinutes) * time.Minute
	if dur <= 0 {
		dur = 60 * time.Minute
	}
	winStart := startAt.Add(-activeWorkoutWindowBefore)
	winEnd := startAt.Add(dur).Add(activeWorkoutWindowAfter)
	if !ref.Before(winStart) && !ref.After(winEnd) {
		diff := ref.Sub(startAt)
		if diff < 0 {
			diff = -diff
		}
		return true, diff
	}
	return false, 0
}

// haversineMeters returns the great-circle distance in meters between two WGS84 coordinates.
func haversineMeters(lat1, lng1, lat2, lng2 float64) float64 {
	const earthRadiusM = 6371000.0
	rad := math.Pi / 180.0
	dLat := (lat2 - lat1) * rad
	dLng := (lng2 - lng1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusM * c
}

func effectiveAddedByRole(ses *ScheduledSession, item SessionWorkoutItem) string {
	if item.AddedByRole != "" {
		return item.AddedByRole
	}
	if ses != nil && ses.IsSelfScheduled {
		return "client"
	}
	return "trainer"
}

func stampWorkoutOrigin(items []SessionWorkoutItem, role, userID string, now time.Time) []SessionWorkoutItem {
	if len(items) == 0 {
		return items
	}
	out := make([]SessionWorkoutItem, len(items))
	for i, item := range items {
		if item.AddedByRole == "" {
			item.AddedByRole = role
		}
		if item.AddedByUserID == "" {
			item.AddedByUserID = userID
		}
		if item.AddedAt == nil {
			t := now
			item.AddedAt = &t
		}
		out[i] = item
	}
	return out
}

func dropsTrainerExercise(ses *ScheduledSession, existing, updated []SessionWorkoutItem) bool {
	present := make(map[string]bool, len(updated))
	for _, it := range updated {
		present[it.WorkoutID] = true
	}
	for _, old := range existing {
		if effectiveAddedByRole(ses, old) == "trainer" && !present[old.WorkoutID] {
			return true
		}
	}
	return false
}

func mergeWorkoutMetadata(ses *ScheduledSession, existing, updated []SessionWorkoutItem, addedRole, userID string, now time.Time) []SessionWorkoutItem {
	byID := make(map[string]SessionWorkoutItem, len(existing))
	for _, old := range existing {
		byID[old.WorkoutID] = old
	}
	out := make([]SessionWorkoutItem, len(updated))
	for i, item := range updated {
		if old, ok := byID[item.WorkoutID]; ok {
			item.AddedByRole = effectiveAddedByRole(ses, old)
			item.AddedByUserID = old.AddedByUserID
			item.AddedAt = old.AddedAt
			if !item.Skipped && old.Skipped {
				item.Skipped = old.Skipped
				item.SkipReason = old.SkipReason
				item.SkippedAt = old.SkippedAt
				item.SkippedByUserID = old.SkippedByUserID
			}
		} else {
			item.AddedByRole = addedRole
			item.AddedByUserID = userID
			t := now
			item.AddedAt = &t
		}
		out[i] = item
	}
	return out
}

func findSessionExerciseMut(ses *ScheduledSession, workoutID, bucketHint string) *SessionWorkoutItem {
	if bucketHint == "" || bucketHint == "primary" {
		for i := range ses.PrimaryWorkouts {
			if ses.PrimaryWorkouts[i].WorkoutID == workoutID {
				return &ses.PrimaryWorkouts[i]
			}
		}
	}
	if bucketHint == "" || bucketHint == "optional" {
		for i := range ses.OptionalWorkouts {
			if ses.OptionalWorkouts[i].WorkoutID == workoutID {
				return &ses.OptionalWorkouts[i]
			}
		}
	}
	return nil
}

func cloneSession(ses *ScheduledSession) *ScheduledSession {
	cp := *ses
	if len(ses.PrimaryWorkouts) > 0 {
		cp.PrimaryWorkouts = make([]SessionWorkoutItem, len(ses.PrimaryWorkouts))
		for i, item := range ses.PrimaryWorkouts {
			if item.AddedAt != nil {
				t := *item.AddedAt
				item.AddedAt = &t
			}
			if item.SkippedAt != nil {
				t := *item.SkippedAt
				item.SkippedAt = &t
			}
			cp.PrimaryWorkouts[i] = item
		}
	}
	if len(ses.OptionalWorkouts) > 0 {
		cp.OptionalWorkouts = make([]SessionWorkoutItem, len(ses.OptionalWorkouts))
		for i, item := range ses.OptionalWorkouts {
			if item.AddedAt != nil {
				t := *item.AddedAt
				item.AddedAt = &t
			}
			if item.SkippedAt != nil {
				t := *item.SkippedAt
				item.SkippedAt = &t
			}
			cp.OptionalWorkouts[i] = item
		}
	}
	cp.FormCheckMediaIDs = append([]string(nil), ses.FormCheckMediaIDs...)
	if ses.InPersonStartedAt != nil {
		t := *ses.InPersonStartedAt
		cp.InPersonStartedAt = &t
	}
	if ses.TrainerReviewedAt != nil {
		t := *ses.TrainerReviewedAt
		cp.TrainerReviewedAt = &t
	}
	if ses.CompletedAt != nil {
		t := *ses.CompletedAt
		cp.CompletedAt = &t
	}
	if ses.CheckedInAt != nil {
		t := *ses.CheckedInAt
		cp.CheckedInAt = &t
	}
	if ses.CheckInLat != nil {
		v := *ses.CheckInLat
		cp.CheckInLat = &v
	}
	if ses.CheckInLng != nil {
		v := *ses.CheckInLng
		cp.CheckInLng = &v
	}
	if ses.CheckInDistanceM != nil {
		v := *ses.CheckInDistanceM
		cp.CheckInDistanceM = &v
	}
	return &cp
}

func compareSessions(a, b *ScheduledSession) int {
	if c := strings.Compare(a.ScheduledDate, b.ScheduledDate); c != 0 {
		return c
	}
	if c := strings.Compare(a.StartTime, b.StartTime); c != 0 {
		return c
	}
	return a.CreatedAt.Compare(b.CreatedAt)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
