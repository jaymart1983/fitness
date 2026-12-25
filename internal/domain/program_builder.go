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
)

func (s *Service) registerProgramBuilderRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	// GET /api/fitness/programs/{id}/workspace — full spacious Program Builder payload:
	// program metadata, workout groups, recurring schedules, chronological history, and sessions.
	mux.Handle("GET /api/fitness/programs/{id}/workspace", reqAuth(http.HandlerFunc(s.handleGetProgramWorkspace)))

	// Workout Groupings CRUD inside a Program
	mux.Handle("POST /api/fitness/programs/{id}/groups", reqAuth(http.HandlerFunc(s.handleCreateProgramGroup)))
	mux.Handle("PUT /api/fitness/programs/{id}/groups/{groupId}", reqAuth(http.HandlerFunc(s.handleUpdateProgramGroup)))
	mux.Handle("DELETE /api/fitness/programs/{id}/groups/{groupId}", reqAuth(http.HandlerFunc(s.handleDeleteProgramGroup)))

	// Named Recurring Schedules linked to Workout Groupings (non-destructive edits/deletes)
	mux.Handle("POST /api/fitness/programs/{id}/recurring-schedules", reqAuth(http.HandlerFunc(s.handleCreateProgramRecurringSchedule)))
	mux.Handle("PUT /api/fitness/programs/{id}/recurring-schedules/{scheduleId}", reqAuth(http.HandlerFunc(s.handleUpdateProgramRecurringSchedule)))
	mux.Handle("DELETE /api/fitness/programs/{id}/recurring-schedules/{scheduleId}", reqAuth(http.HandlerFunc(s.handleDeleteProgramRecurringSchedule)))
}

func (s *Service) handleGetProgramWorkspace(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	progID := strings.TrimSpace(r.PathValue("id"))

	s.mu.RLock()
	prog, ok := s.programs[progID]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	clientID := prog.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.RLock()
	prog, ok = s.programs[progID]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	snap := s.enrichProgramLocked(prog)
	groups := s.cloneProgramGroupsLocked(progID)
	schedules := s.cloneProgramRecurringSchedulesLocked(progID)
	history := s.cloneProgramHistoryLocked(progID)
	sessions := s.listProgramSessionsLocked(progID)
	s.mu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"program":             snap,
		"workout_groups":      groups,
		"recurring_schedules": schedules,
		"history":             history,
		"sessions":            sessions,
	})
}

type programGroupPayload struct {
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Workouts    []ProgramGroupWorkout `json:"workouts"`
}

func (s *Service) handleCreateProgramGroup(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	if !isCoachProfile(me) {
		http.Error(w, "only trainers can manage program workout groups", http.StatusForbidden)
		return
	}
	progID := strings.TrimSpace(r.PathValue("id"))
	var req programGroupPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		http.Error(w, "group name is required", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	prog, ok := s.programs[progID]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	clientID := prog.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	prog, ok = s.programs[progID]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	now := s.nextProgramHistoryTimeLocked(progID)
	normWorkouts := s.normalizeGroupWorkoutsLocked(req.Workouts)
	grp := &ProgramWorkoutGroup{
		ID:          "pgrp-" + newID()[:12],
		ProgramID:   progID,
		Name:        name,
		Description: strings.TrimSpace(req.Description),
		SortOrder:   len(s.programWorkoutGroups[progID]),
		Workouts:    normWorkouts,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	s.programWorkoutGroups[progID] = append(s.programWorkoutGroups[progID], grp)
	prog.UpdatedAt = now
	s.recordProgramHistoryLocked(prog, me, "group_created",
		fmt.Sprintf("Created workout group %q (%d workout%s)", grp.Name, len(grp.Workouts), pluralS(len(grp.Workouts))),
		map[string]any{
			"group_id":      grp.ID,
			"group_name":    grp.Name,
			"description":   grp.Description,
			"workout_count": len(grp.Workouts),
			"workouts":      cloneGroupWorkouts(grp.Workouts),
		},
		now,
	)
	outGrp := cloneProgramWorkoutGroup(grp)
	history := s.cloneProgramHistoryLocked(progID)
	s.mu.Unlock()

	writeJSON(w, http.StatusCreated, map[string]any{
		"group":   outGrp,
		"history": history,
	})
}

func (s *Service) handleUpdateProgramGroup(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	if !isCoachProfile(me) {
		http.Error(w, "only trainers can manage program workout groups", http.StatusForbidden)
		return
	}
	progID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("groupId"))
	var req programGroupPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	prog, ok := s.programs[progID]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	clientID := prog.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	prog, ok = s.programs[progID]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	var grp *ProgramWorkoutGroup
	for _, g := range s.programWorkoutGroups[progID] {
		if g.ID == groupID {
			grp = g
			break
		}
	}
	if grp == nil {
		s.mu.Unlock()
		http.Error(w, "workout group not found", http.StatusNotFound)
		return
	}

	now := s.nextProgramHistoryTimeLocked(progID)
	if name := strings.TrimSpace(req.Name); name != "" {
		grp.Name = name
	}
	grp.Description = strings.TrimSpace(req.Description)
	if req.Workouts != nil {
		grp.Workouts = s.normalizeGroupWorkoutsLocked(req.Workouts)
	}
	grp.UpdatedAt = now
	prog.UpdatedAt = now

	// Sync group name snapshot on linked recurring schedules and refresh future uncompleted sessions if requested.
	for _, rs := range s.programRecurringSchedules[progID] {
		if rs.GroupID == grp.ID {
			rs.GroupName = grp.Name
			rs.UpdatedAt = now
		}
	}

	s.recordProgramHistoryLocked(prog, me, "group_updated",
		fmt.Sprintf("Updated workout group %q (%d workout%s)", grp.Name, len(grp.Workouts), pluralS(len(grp.Workouts))),
		map[string]any{
			"group_id":      grp.ID,
			"group_name":    grp.Name,
			"description":   grp.Description,
			"workout_count": len(grp.Workouts),
			"workouts":      cloneGroupWorkouts(grp.Workouts),
		},
		now,
	)
	outGrp := cloneProgramWorkoutGroup(grp)
	history := s.cloneProgramHistoryLocked(progID)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"group":   outGrp,
		"history": history,
	})
}

func (s *Service) handleDeleteProgramGroup(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	if !isCoachProfile(me) {
		http.Error(w, "only trainers can manage program workout groups", http.StatusForbidden)
		return
	}
	progID := strings.TrimSpace(r.PathValue("id"))
	groupID := strings.TrimSpace(r.PathValue("groupId"))

	s.mu.RLock()
	prog, ok := s.programs[progID]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	clientID := prog.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	s.mu.Lock()
	prog, ok = s.programs[progID]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	list := s.programWorkoutGroups[progID]
	idx := -1
	for i, g := range list {
		if g.ID == groupID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		http.Error(w, "workout group not found", http.StatusNotFound)
		return
	}
	removed := cloneProgramWorkoutGroup(list[idx])
	s.programWorkoutGroups[progID] = append(list[:idx], list[idx+1:]...)
	now := s.nextProgramHistoryTimeLocked(progID)
	prog.UpdatedAt = now
	s.recordProgramHistoryLocked(prog, me, "group_deleted",
		fmt.Sprintf("Deleted workout group %q (%d workout%s preserved in history)", removed.Name, len(removed.Workouts), pluralS(len(removed.Workouts))),
		map[string]any{
			"group_id":    removed.ID,
			"group_name":  removed.Name,
			"description": removed.Description,
			"workouts":    removed.Workouts,
		},
		now,
	)
	history := s.cloneProgramHistoryLocked(progID)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      groupID,
		"history": history,
	})
}

type recurringSchedulePayload struct {
	Name            string   `json:"name"`
	GroupID         string   `json:"group_id"`
	WorkoutItemIDs  []string `json:"workout_item_ids"`
	DaysOfWeek      []string `json:"days_of_week"`
	StartTime       string   `json:"start_time"`
	DurationMinutes int      `json:"duration_minutes"`
	IntervalWeeks   int      `json:"interval_weeks"`
	StartWeek       int      `json:"start_week"`
	StartDate       string   `json:"start_date"`
	EndDate         string   `json:"end_date"`
	Weeks           int      `json:"weeks"`
}

func (s *Service) handleCreateProgramRecurringSchedule(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	if !isCoachProfile(me) {
		http.Error(w, "only trainers can create recurring schedules", http.StatusForbidden)
		return
	}
	progID := strings.TrimSpace(r.PathValue("id"))
	var req recurringSchedulePayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	prog, ok := s.programs[progID]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	clientID := prog.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	nowWall := time.Now().UTC()
	s.mu.Lock()
	prog, ok = s.programs[progID]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	grp := s.findProgramGroupLocked(progID, strings.TrimSpace(req.GroupID))
	if grp == nil {
		s.mu.Unlock()
		http.Error(w, "group_id not found in this program", http.StatusBadRequest)
		return
	}

	sched, err := buildRecurringScheduleFromPayload(progID, grp, req, nowWall)
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	now := s.nextProgramHistoryTimeLocked(progID)
	sched.ID = "psch-" + newID()[:12]
	sched.Active = true
	sched.CreatedAt = now
	sched.UpdatedAt = now
	s.programRecurringSchedules[progID] = append(s.programRecurringSchedules[progID], sched)

	created, updated, removed := s.materializeRecurringScheduleLocked(prog, grp, sched, nowWall)
	prog.UpdatedAt = now

	selectedWorkouts := selectGroupWorkoutsForSchedule(grp, sched.WorkoutItemIDs)
	s.recordProgramHistoryLocked(prog, me, "schedule_created",
		fmt.Sprintf("Created recurring schedule %q (%s · %s · every %d wk%s · %d sessions scheduled)",
			sched.Name, strings.Join(sched.DaysOfWeek, "/"), sched.StartTime, sched.IntervalWeeks, pluralS(sched.IntervalWeeks), created),
		map[string]any{
			"schedule_id":      sched.ID,
			"schedule_name":    sched.Name,
			"group_id":         grp.ID,
			"group_name":       grp.Name,
			"days_of_week":     append([]string(nil), sched.DaysOfWeek...),
			"start_time":       sched.StartTime,
			"duration_minutes": sched.DurationMinutes,
			"interval_weeks":   sched.IntervalWeeks,
			"start_week":       sched.StartWeek,
			"start_date":       sched.StartDate,
			"end_date":         sched.EndDate,
			"weeks":            sched.Weeks,
			"workouts":         selectedWorkouts,
			"sessions_created": created,
		},
		now,
	)

	outSched := cloneProgramRecurringSchedule(sched)
	sessions := s.listProgramSessionsLocked(progID)
	history := s.cloneProgramHistoryLocked(progID)
	s.mu.Unlock()

	writeJSON(w, http.StatusCreated, map[string]any{
		"schedule":         outSched,
		"sessions_created": created,
		"sessions_updated": updated,
		"sessions_removed": removed,
		"sessions":         sessions,
		"history":          history,
	})
}

func (s *Service) handleUpdateProgramRecurringSchedule(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	if !isCoachProfile(me) {
		http.Error(w, "only trainers can update recurring schedules", http.StatusForbidden)
		return
	}
	progID := strings.TrimSpace(r.PathValue("id"))
	schedID := strings.TrimSpace(r.PathValue("scheduleId"))
	var req recurringSchedulePayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	s.mu.RLock()
	prog, ok := s.programs[progID]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	clientID := prog.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	nowWall := time.Now().UTC()
	s.mu.Lock()
	prog, ok = s.programs[progID]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	var existing *ProgramRecurringSchedule
	for _, rs := range s.programRecurringSchedules[progID] {
		if rs.ID == schedID {
			existing = rs
			break
		}
	}
	if existing == nil {
		s.mu.Unlock()
		http.Error(w, "recurring schedule not found", http.StatusNotFound)
		return
	}

	groupID := strings.TrimSpace(req.GroupID)
	if groupID == "" {
		groupID = existing.GroupID
	}
	grp := s.findProgramGroupLocked(progID, groupID)
	if grp == nil {
		s.mu.Unlock()
		http.Error(w, "group_id not found in this program", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		req.Name = existing.Name
	}
	if len(req.DaysOfWeek) == 0 {
		req.DaysOfWeek = existing.DaysOfWeek
	}
	if strings.TrimSpace(req.StartTime) == "" {
		req.StartTime = existing.StartTime
	}
	if req.DurationMinutes <= 0 {
		req.DurationMinutes = existing.DurationMinutes
	}
	if req.IntervalWeeks <= 0 {
		req.IntervalWeeks = existing.IntervalWeeks
	}
	if req.StartWeek <= 0 {
		req.StartWeek = existing.StartWeek
	}
	if strings.TrimSpace(req.StartDate) == "" {
		req.StartDate = existing.StartDate
	}
	if req.Weeks <= 0 && strings.TrimSpace(req.EndDate) == "" {
		req.Weeks = existing.Weeks
	}

	updatedSpec, err := buildRecurringScheduleFromPayload(progID, grp, req, nowWall)
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	now := s.nextProgramHistoryTimeLocked(progID)
	existing.Name = updatedSpec.Name
	existing.GroupID = updatedSpec.GroupID
	existing.GroupName = updatedSpec.GroupName
	existing.WorkoutItemIDs = updatedSpec.WorkoutItemIDs
	existing.DaysOfWeek = updatedSpec.DaysOfWeek
	existing.StartTime = updatedSpec.StartTime
	existing.DurationMinutes = updatedSpec.DurationMinutes
	existing.IntervalWeeks = updatedSpec.IntervalWeeks
	existing.StartWeek = updatedSpec.StartWeek
	existing.StartDate = updatedSpec.StartDate
	existing.EndDate = updatedSpec.EndDate
	existing.Weeks = updatedSpec.Weeks
	existing.UpdatedAt = now

	// Non-destructive update: ONLY future uncompleted sessions for this schedule are updated/re-materialized.
	created, updated, removed := s.materializeRecurringScheduleLocked(prog, grp, existing, nowWall)
	prog.UpdatedAt = now

	selectedWorkouts := selectGroupWorkoutsForSchedule(grp, existing.WorkoutItemIDs)
	s.recordProgramHistoryLocked(prog, me, "schedule_updated",
		fmt.Sprintf("Updated recurring schedule %q (%s · %s · every %d wk%s · future sessions: +%d / ~%d / -%d)",
			existing.Name, strings.Join(existing.DaysOfWeek, "/"), existing.StartTime, existing.IntervalWeeks, pluralS(existing.IntervalWeeks), created, updated, removed),
		map[string]any{
			"schedule_id":      existing.ID,
			"schedule_name":    existing.Name,
			"group_id":         grp.ID,
			"group_name":       grp.Name,
			"days_of_week":     append([]string(nil), existing.DaysOfWeek...),
			"start_time":       existing.StartTime,
			"duration_minutes": existing.DurationMinutes,
			"interval_weeks":   existing.IntervalWeeks,
			"start_week":       existing.StartWeek,
			"start_date":       existing.StartDate,
			"end_date":         existing.EndDate,
			"weeks":            existing.Weeks,
			"workouts":         selectedWorkouts,
			"sessions_created": created,
			"sessions_updated": updated,
			"sessions_removed": removed,
		},
		now,
	)

	outSched := cloneProgramRecurringSchedule(existing)
	sessions := s.listProgramSessionsLocked(progID)
	history := s.cloneProgramHistoryLocked(progID)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"schedule":         outSched,
		"sessions_created": created,
		"sessions_updated": updated,
		"sessions_removed": removed,
		"sessions":         sessions,
		"history":          history,
	})
}

func (s *Service) handleDeleteProgramRecurringSchedule(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)
	if !isCoachProfile(me) {
		http.Error(w, "only trainers can delete recurring schedules", http.StatusForbidden)
		return
	}
	progID := strings.TrimSpace(r.PathValue("id"))
	schedID := strings.TrimSpace(r.PathValue("scheduleId"))

	s.mu.RLock()
	prog, ok := s.programs[progID]
	if !ok {
		s.mu.RUnlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	clientID := prog.ClientID
	s.mu.RUnlock()

	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	nowWall := time.Now().UTC()
	todayStr := nowWall.Format("2006-01-02")

	s.mu.Lock()
	prog, ok = s.programs[progID]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "program not found", http.StatusNotFound)
		return
	}
	list := s.programRecurringSchedules[progID]
	idx := -1
	for i, rs := range list {
		if rs.ID == schedID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		http.Error(w, "recurring schedule not found", http.StatusNotFound)
		return
	}

	deletedSched := cloneProgramRecurringSchedule(list[idx])
	grp := s.findProgramGroupLocked(progID, deletedSched.GroupID)
	var snapshotWorkouts []ProgramGroupWorkout
	if grp != nil {
		snapshotWorkouts = selectGroupWorkoutsForSchedule(grp, deletedSched.WorkoutItemIDs)
	}
	s.programRecurringSchedules[progID] = append(list[:idx], list[idx+1:]...)

	// Non-destructive delete: remove ONLY future uncompleted sessions for this recurring schedule.
	// ALL past scheduled sessions AND any completed/in_progress sessions stay 100% intact.
	removedFuture := 0
	preservedPast := 0
	for id, ses := range s.sessions {
		if ses.RecurringScheduleID != schedID {
			continue
		}
		if ses.ScheduledDate < todayStr || ses.Completed || ses.Status == "completed" || ses.Status == "in_progress" {
			preservedPast++
			continue
		}
		delete(s.sessions, id)
		removedFuture++
	}

	now := s.nextProgramHistoryTimeLocked(progID)
	prog.UpdatedAt = now
	s.recordProgramHistoryLocked(prog, me, "schedule_deleted",
		fmt.Sprintf("Deleted recurring schedule %q (%s · %s · every %d wk%s · %d future removed, %d past/completed preserved)",
			deletedSched.Name, strings.Join(deletedSched.DaysOfWeek, "/"), deletedSched.StartTime,
			deletedSched.IntervalWeeks, pluralS(deletedSched.IntervalWeeks), removedFuture, preservedPast),
		map[string]any{
			"deleted_schedule": deletedSched,
			"workouts":         snapshotWorkouts,
			"removed_future":   removedFuture,
			"preserved_past":   preservedPast,
		},
		now,
	)

	sessions := s.listProgramSessionsLocked(progID)
	history := s.cloneProgramHistoryLocked(progID)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":        true,
		"id":             schedID,
		"removed_future": removedFuture,
		"preserved_past": preservedPast,
		"sessions":       sessions,
		"history":        history,
	})
}

func buildRecurringScheduleFromPayload(progID string, grp *ProgramWorkoutGroup, req recurringSchedulePayload, now time.Time) (*ProgramRecurringSchedule, error) {
	days := normalizeWeekdays(req.DaysOfWeek)
	if len(days) == 0 {
		return nil, fmt.Errorf("at least one valid weekday is required")
	}
	startTime := strings.TrimSpace(req.StartTime)
	if startTime == "" {
		startTime = "09:00"
	} else if _, err := time.Parse("15:04", startTime); err != nil {
		return nil, fmt.Errorf("invalid start_time %q (expected HH:MM)", startTime)
	}
	dur := req.DurationMinutes
	if dur <= 0 {
		dur = 60
	}
	intervalWeeks := req.IntervalWeeks
	if intervalWeeks <= 0 {
		intervalWeeks = 1
	}
	if intervalWeeks > 16 {
		intervalWeeks = 16
	}
	startWeek := req.StartWeek
	if startWeek <= 0 {
		startWeek = 1
	}

	todayUTC := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	startDate := todayUTC
	if strings.TrimSpace(req.StartDate) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.StartDate))
		if err != nil {
			return nil, fmt.Errorf("invalid start_date %q (expected YYYY-MM-DD)", req.StartDate)
		}
		startDate = parsed.UTC()
	}

	weeks := req.Weeks
	var endDate time.Time
	if strings.TrimSpace(req.EndDate) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.EndDate))
		if err != nil {
			return nil, fmt.Errorf("invalid end_date %q (expected YYYY-MM-DD)", req.EndDate)
		}
		endDate = parsed.UTC()
		if endDate.Before(startDate) {
			return nil, fmt.Errorf("end_date must be on or after start_date")
		}
		if weeks <= 0 {
			totalDays := int(endDate.Sub(startDate).Hours()/24) + 1
			weeks = max(1, (totalDays+6)/7)
		}
	} else {
		if weeks <= 0 {
			weeks = 12
		}
		if weeks > 52 {
			weeks = 52
		}
		endDate = startDate.AddDate(0, 0, weeks*7-1)
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = fmt.Sprintf("%s (%s)", grp.Name, strings.Join(days, "/"))
	}

	itemIDs := make([]string, 0, len(req.WorkoutItemIDs))
	seen := make(map[string]bool)
	for _, raw := range req.WorkoutItemIDs {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			itemIDs = append(itemIDs, trimmed)
		}
	}

	return &ProgramRecurringSchedule{
		ProgramID:       progID,
		GroupID:         grp.ID,
		GroupName:       grp.Name,
		Name:            name,
		WorkoutItemIDs:  itemIDs,
		DaysOfWeek:      days,
		StartTime:       startTime,
		DurationMinutes: dur,
		IntervalWeeks:   intervalWeeks,
		StartWeek:       startWeek,
		StartDate:       startDate.Format("2006-01-02"),
		EndDate:         endDate.Format("2006-01-02"),
		Weeks:           weeks,
		Active:          true,
	}, nil
}

// ComputeGroupWorkoutProgression computes the target sets, reps, and weight for the
// 1-indexed occurrence of a ProgramGroupWorkout using its auto-increment rule:
// every IncrementEveryN sessions, apply DeltaSets, DeltaReps, and DeltaWeight.
func ComputeGroupWorkoutProgression(w ProgramGroupWorkout, occurrence int) (sets int, reps int, weight float64) {
	sets = max(1, w.InitialSets)
	reps = max(1, w.InitialReps)
	weight = math.Max(0, w.InitialWeight)
	if occurrence <= 1 || w.IncrementEveryN <= 0 {
		return sets, reps, weight
	}
	steps := (occurrence - 1) / w.IncrementEveryN
	if steps <= 0 {
		return sets, reps, weight
	}
	sets = max(1, sets+steps*w.DeltaSets)
	reps = max(1, reps+steps*w.DeltaReps)
	weight = math.Max(0, weight+float64(steps)*w.DeltaWeight)
	return sets, reps, weight
}

func generateRecurringScheduleDates(sched *ProgramRecurringSchedule, todayStr string) []string {
	if sched == nil || len(sched.DaysOfWeek) == 0 {
		return nil
	}
	daySet := make(map[time.Weekday]bool, len(sched.DaysOfWeek))
	for _, d := range sched.DaysOfWeek {
		if wd, ok := parseWeekday(d); ok {
			daySet[wd] = true
		}
	}
	if len(daySet) == 0 {
		return nil
	}

	anchor, err := time.Parse("2006-01-02", sched.StartDate)
	if err != nil {
		return nil
	}
	end, err := time.Parse("2006-01-02", sched.EndDate)
	if err != nil {
		end = anchor.AddDate(0, 0, max(1, sched.Weeks)*7-1)
	}
	if end.Before(anchor) {
		return nil
	}
	intervalWeeks := max(1, sched.IntervalWeeks)
	startWeek := max(1, sched.StartWeek)

	var dates []string
	for cur := anchor; !cur.After(end); cur = cur.AddDate(0, 0, 1) {
		if !daySet[cur.Weekday()] {
			continue
		}
		daysDelta := int(cur.Sub(anchor).Hours() / 24)
		weekNum := (daysDelta / 7) + 1
		if weekNum < startWeek || (weekNum-startWeek)%intervalWeeks != 0 {
			continue
		}
		dStr := cur.Format("2006-01-02")
		if dStr < todayStr {
			continue
		}
		dates = append(dates, dStr)
	}
	return dates
}

func selectGroupWorkoutsForSchedule(grp *ProgramWorkoutGroup, itemIDs []string) []ProgramGroupWorkout {
	if grp == nil || len(grp.Workouts) == 0 {
		return nil
	}
	if len(itemIDs) == 0 {
		return cloneGroupWorkouts(grp.Workouts)
	}
	wanted := make(map[string]bool, len(itemIDs))
	for _, id := range itemIDs {
		wanted[id] = true
	}
	out := make([]ProgramGroupWorkout, 0, len(itemIDs))
	for _, w := range grp.Workouts {
		if wanted[w.ID] || wanted[w.WorkoutID] {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return cloneGroupWorkouts(grp.Workouts)
	}
	return out
}

// materializeRecurringScheduleLocked creates/updates ONLY future uncompleted sessions for sched,
// computing each session's sets/reps/weight from initial values + auto-increment deltas every N sessions.
// Past sessions and completed/in_progress/canceled sessions are NEVER modified or deleted.
func (s *Service) materializeRecurringScheduleLocked(prog *Program, grp *ProgramWorkoutGroup, sched *ProgramRecurringSchedule, now time.Time) (created, updated, removed int) {
	todayStr := now.UTC().Format("2006-01-02")
	targetDates := generateRecurringScheduleDates(sched, todayStr)
	selected := selectGroupWorkoutsForSchedule(grp, sched.WorkoutItemIDs)

	// Count existing past/completed sessions belonging to this recurring schedule so occurrence indices
	// continue seamlessly across edits without resetting progression back to session #1.
	preservedCount := 0
	var futureMutable []*ScheduledSession
	for _, ses := range s.sessions {
		if ses.RecurringScheduleID != sched.ID {
			continue
		}
		if ses.ScheduledDate < todayStr || ses.Completed || ses.Status == "completed" || ses.Status == "in_progress" || ses.Status == "canceled" {
			preservedCount++
			continue
		}
		futureMutable = append(futureMutable, ses)
	}
	slices.SortFunc(futureMutable, func(a, b *ScheduledSession) int {
		if c := strings.Compare(a.ScheduledDate, b.ScheduledDate); c != 0 {
			return c
		}
		if c := strings.Compare(a.StartTime, b.StartTime); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})

	buildItems := func(occ int) []SessionWorkoutItem {
		items := make([]SessionWorkoutItem, 0, len(selected))
		t := now.UTC()
		for _, gw := range selected {
			sets, reps, weight := ComputeGroupWorkoutProgression(gw, occ)
			items = append(items, SessionWorkoutItem{
				WorkoutID:         gw.WorkoutID,
				WorkoutTitle:      gw.WorkoutTitle,
				TargetSets:        sets,
				TargetReps:        reps,
				TargetWeight:      weight,
				Unit:              firstNonEmpty(gw.Unit, "lb"),
				Notes:             gw.Notes,
				AddedByRole:       "trainer",
				AddedByUserID:     prog.TrainerID,
				AddedAt:           &t,
				ProgressionEveryN: gw.IncrementEveryN,
				ProgressionAmount: gw.DeltaWeight,
				OccurrenceIndex:   occ,
			})
		}
		return items
	}

	overlap := min(len(futureMutable), len(targetDates))
	for i := 0; i < overlap; i++ {
		ses := futureMutable[i]
		occ := preservedCount + i + 1
		items := buildItems(occ)
		ses.ScheduledDate = targetDates[i]
		ses.StartTime = sched.StartTime
		ses.DurationMinutes = sched.DurationMinutes
		ses.WorkoutGroupID = grp.ID
		ses.WorkoutTitle = sched.Name
		ses.PrimaryWorkouts = items
		if len(items) > 0 {
			ses.WorkoutID = items[0].WorkoutID
			ses.SetsReps = fmt.Sprintf("%dx%d", items[0].TargetSets, items[0].TargetReps)
		}
		ses.UpdatedAt = now.UTC()
		updated++
	}

	for i := overlap; i < len(targetDates); i++ {
		occ := preservedCount + i + 1
		items := buildItems(occ)
		firstWktID := ""
		setsReps := ""
		if len(items) > 0 {
			firstWktID = items[0].WorkoutID
			setsReps = fmt.Sprintf("%dx%d", items[0].TargetSets, items[0].TargetReps)
		}
		ses := &ScheduledSession{
			ID:                  s.newEntityUUID("ses-"),
			ProgramID:           prog.ID,
			RecurringScheduleID: sched.ID,
			WorkoutGroupID:      grp.ID,
			ClientID:            prog.ClientID,
			TrainerID:           prog.TrainerID,
			WorkoutID:           firstWktID,
			WorkoutTitle:        sched.Name,
			ScheduledDate:       targetDates[i],
			StartTime:           sched.StartTime,
			DurationMinutes:     sched.DurationMinutes,
			Status:              "scheduled",
			TrainingMode:        "independent",
			FocusText:           firstNonEmpty(grp.Description, fmt.Sprintf("%s — %s", prog.Name, grp.Name)),
			PrimaryWorkouts:     items,
			SetsReps:            setsReps,
			CreatedAt:           now.UTC(),
			UpdatedAt:           now.UTC(),
		}
		s.sessions[ses.ID] = ses
		created++
	}

	for i := overlap; i < len(futureMutable); i++ {
		delete(s.sessions, futureMutable[i].ID)
		removed++
	}

	return created, updated, removed
}

func (s *Service) normalizeGroupWorkoutsLocked(raw []ProgramGroupWorkout) []ProgramGroupWorkout {
	out := make([]ProgramGroupWorkout, 0, len(raw))
	for _, w := range raw {
		w.WorkoutID = strings.TrimSpace(w.WorkoutID)
		w.WorkoutTitle = strings.TrimSpace(w.WorkoutTitle)
		if w.WorkoutID == "" && w.WorkoutTitle == "" {
			continue
		}
		if w.ID == "" {
			w.ID = "pgw-" + newID()[:10]
		}
		if w.WorkoutID == "" {
			w.WorkoutID = "custom-" + newID()[:10]
		}
		if wkt, ok := s.workouts[w.WorkoutID]; ok && w.WorkoutTitle == "" {
			w.WorkoutTitle = wkt.Title
		}
		if w.WorkoutTitle == "" {
			w.WorkoutTitle = w.WorkoutID
		}
		if w.InitialSets <= 0 {
			w.InitialSets = 3
		}
		if w.InitialReps <= 0 {
			w.InitialReps = 10
		}
		if w.InitialWeight < 0 {
			w.InitialWeight = 0
		}
		w.Unit = strings.ToLower(strings.TrimSpace(w.Unit))
		if w.Unit != "kg" {
			w.Unit = "lb"
		}
		if w.IncrementEveryN < 0 {
			w.IncrementEveryN = 0
		}
		w.Notes = strings.TrimSpace(w.Notes)
		out = append(out, w)
	}
	return out
}

func (s *Service) findProgramGroupLocked(progID, groupID string) *ProgramWorkoutGroup {
	for _, g := range s.programWorkoutGroups[progID] {
		if g.ID == groupID {
			return g
		}
	}
	return nil
}

func (s *Service) nextProgramHistoryTimeLocked(progID string) time.Time {
	now := time.Now().UTC()
	for _, ev := range s.programHistory[progID] {
		if !now.After(ev.CreatedAt) {
			now = ev.CreatedAt.Add(time.Millisecond)
		}
	}
	return now
}

func (s *Service) recordProgramHistoryLocked(prog *Program, actor *Profile, eventType, summary string, details map[string]any, ts time.Time) {
	if prog == nil {
		return
	}
	actorID := prog.TrainerID
	actorName := "Trainer"
	if actor != nil {
		actorID = actor.UserID
		actorName = firstNonEmpty(actor.DisplayName, actor.UserID)
	}
	ev := &ProgramHistoryEvent{
		ID:        "phist-" + newID()[:12],
		ProgramID: prog.ID,
		ClientID:  prog.ClientID,
		ActorID:   actorID,
		ActorName: actorName,
		EventType: eventType,
		Summary:   summary,
		Details:   details,
		CreatedAt: ts,
	}
	s.programHistory[prog.ID] = append([]*ProgramHistoryEvent{ev}, s.programHistory[prog.ID]...)
}

func (s *Service) enrichProgramLocked(p *Program) *Program {
	cp := cloneProgram(p)
	if cp == nil {
		return nil
	}
	cp.WorkoutGroups = s.cloneProgramGroupsLocked(p.ID)
	cp.RecurringSchedules = s.cloneProgramRecurringSchedulesLocked(p.ID)
	return cp
}

func (s *Service) cloneProgramGroupsLocked(progID string) []ProgramWorkoutGroup {
	raw := s.programWorkoutGroups[progID]
	out := make([]ProgramWorkoutGroup, 0, len(raw))
	for _, g := range raw {
		out = append(out, *cloneProgramWorkoutGroup(g))
	}
	return out
}

func (s *Service) cloneProgramRecurringSchedulesLocked(progID string) []ProgramRecurringSchedule {
	raw := s.programRecurringSchedules[progID]
	out := make([]ProgramRecurringSchedule, 0, len(raw))
	for _, rs := range raw {
		out = append(out, *cloneProgramRecurringSchedule(rs))
	}
	return out
}

func (s *Service) cloneProgramHistoryLocked(progID string) []ProgramHistoryEvent {
	raw := s.programHistory[progID]
	out := make([]ProgramHistoryEvent, 0, len(raw))
	for _, ev := range raw {
		cp := *ev
		if ev.Details != nil {
			cp.Details = workoutCloneAnyMap(ev.Details)
		}
		out = append(out, cp)
	}
	slices.SortFunc(out, func(a, b ProgramHistoryEvent) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out
}

func cloneGroupWorkouts(in []ProgramGroupWorkout) []ProgramGroupWorkout {
	if len(in) == 0 {
		return []ProgramGroupWorkout{}
	}
	out := make([]ProgramGroupWorkout, len(in))
	copy(out, in)
	return out
}

func cloneProgramWorkoutGroup(g *ProgramWorkoutGroup) *ProgramWorkoutGroup {
	if g == nil {
		return nil
	}
	cp := *g
	cp.Workouts = cloneGroupWorkouts(g.Workouts)
	return &cp
}

func cloneProgramRecurringSchedule(rs *ProgramRecurringSchedule) *ProgramRecurringSchedule {
	if rs == nil {
		return nil
	}
	cp := *rs
	cp.WorkoutItemIDs = append([]string(nil), rs.WorkoutItemIDs...)
	cp.DaysOfWeek = append([]string(nil), rs.DaysOfWeek...)
	return &cp
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
