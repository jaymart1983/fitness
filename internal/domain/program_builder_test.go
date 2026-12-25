package domain

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProgramWorkoutGroupingsSameExerciseIndependentProgression(t *testing.T) {
	mux, _, trainerCookie, _, _, clientID, programID := setupTrainerClientAndProgram(t)

	// Create one library exercise (pure definition, no sets/reps/weight).
	wRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/workouts", trainerCookie, map[string]any{
		"title":              "Barbell Back Squat",
		"category":           "Lower Body",
		"difficulty":         "intermediate",
		"assign_all_clients": true,
	})
	if wRec.Code != http.StatusCreated {
		t.Fatalf("create workout failed: %d %s", wRec.Code, wRec.Body.String())
	}
	var squat WorkoutView
	_ = json.Unmarshal(wRec.Body.Bytes(), &squat)

	// Group 1: "Higher Rep, Lower Weight" — Barbell Back Squat 3x12 @ 135 lb, +2 reps & +5 lb every 2 sessions.
	g1Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/"+programID+"/groups", trainerCookie, map[string]any{
		"name":        "Higher Rep, Lower Weight",
		"description": "Hypertrophy endurance block",
		"workouts": []map[string]any{
			{
				"workout_id":        squat.ID,
				"initial_sets":      3,
				"initial_reps":      12,
				"initial_weight":    135,
				"unit":              "lb",
				"increment_every_n": 2,
				"delta_sets":        0,
				"delta_reps":        2,
				"delta_weight":      5,
			},
		},
	})
	if g1Rec.Code != http.StatusCreated {
		t.Fatalf("create group 1 failed: %d %s", g1Rec.Code, g1Rec.Body.String())
	}
	var g1Resp struct {
		Group ProgramWorkoutGroup `json:"group"`
	}
	_ = json.Unmarshal(g1Rec.Body.Bytes(), &g1Resp)

	// Group 2: "Lower Rep, Higher Weight" — SAME Barbell Back Squat 4x5 @ 225 lb, +1 set & +10 lb every 3 sessions.
	g2Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/"+programID+"/groups", trainerCookie, map[string]any{
		"name":        "Lower Rep, Higher Weight",
		"description": "Heavy strength block",
		"workouts": []map[string]any{
			{
				"workout_id":        squat.ID,
				"initial_sets":      4,
				"initial_reps":      5,
				"initial_weight":    225,
				"unit":              "lb",
				"increment_every_n": 3,
				"delta_sets":        1,
				"delta_reps":        0,
				"delta_weight":      10,
			},
		},
	})
	if g2Rec.Code != http.StatusCreated {
		t.Fatalf("create group 2 failed: %d %s", g2Rec.Code, g2Rec.Body.String())
	}
	var g2Resp struct {
		Group ProgramWorkoutGroup `json:"group"`
	}
	_ = json.Unmarshal(g2Rec.Body.Bytes(), &g2Resp)

	// Verify progression math independently for both groups.
	s1, r1, wt1 := ComputeGroupWorkoutProgression(g1Resp.Group.Workouts[0], 3) // 1 step-up after 2 sessions
	if s1 != 3 || r1 != 14 || wt1 != 140 {
		t.Fatalf("group 1 occurrence 3: want 3x14 @ 140, got %dx%d @ %.1f", s1, r1, wt1)
	}
	s2, r2, wt2 := ComputeGroupWorkoutProgression(g2Resp.Group.Workouts[0], 4) // 1 step-up after 3 sessions
	if s2 != 5 || r2 != 5 || wt2 != 235 {
		t.Fatalf("group 2 occurrence 4: want 5x5 @ 235, got %dx%d @ %.1f", s2, r2, wt2)
	}

	// Materialize a recurring schedule for Group 1 (every 2 weeks on Monday, 8 weeks -> 4 sessions).
	startDate := nextWeekdayDate(time.Now().UTC().AddDate(0, 0, 1), time.Monday)
	rs1Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/"+programID+"/recurring-schedules", trainerCookie, map[string]any{
		"name":             "Biweekly Hypertrophy Squat",
		"group_id":         g1Resp.Group.ID,
		"days_of_week":     []string{"Mon"},
		"start_time":       "08:00",
		"duration_minutes": 60,
		"interval_weeks":   2,
		"start_week":       1,
		"start_date":       startDate,
		"weeks":            8,
	})
	if rs1Rec.Code != http.StatusCreated {
		t.Fatalf("create recurring schedule failed: %d %s", rs1Rec.Code, rs1Rec.Body.String())
	}
	var rs1Resp struct {
		Schedule        ProgramRecurringSchedule `json:"schedule"`
		SessionsCreated int                      `json:"sessions_created"`
		Sessions        []ScheduledSession       `json:"sessions"`
		History         []ProgramHistoryEvent    `json:"history"`
	}
	_ = json.Unmarshal(rs1Rec.Body.Bytes(), &rs1Resp)
	if rs1Resp.SessionsCreated != 4 {
		t.Fatalf("expected 4 biweekly sessions over 8 weeks, got %d", rs1Resp.SessionsCreated)
	}
	// Occurrence 1 -> 3x12 @ 135; Occurrence 2 -> 3x12 @ 135; Occurrence 3 -> 3x14 @ 140; Occurrence 4 -> 3x14 @ 140.
	if got := rs1Resp.Sessions[0].PrimaryWorkouts[0]; got.TargetReps != 12 || got.TargetWeight != 135 {
		t.Fatalf("occ 1 want 12 @ 135, got %+v", got)
	}
	if got := rs1Resp.Sessions[2].PrimaryWorkouts[0]; got.TargetReps != 14 || got.TargetWeight != 140 {
		t.Fatalf("occ 3 want 14 @ 140, got %+v", got)
	}

	// Verify workspace endpoint returns both groups, schedule, sessions, and chronological history.
	wsRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/programs/"+programID+"/workspace?client_id="+clientID, trainerCookie, nil)
	if wsRec.Code != http.StatusOK {
		t.Fatalf("workspace failed: %d %s", wsRec.Code, wsRec.Body.String())
	}
	var ws struct {
		WorkoutGroups      []ProgramWorkoutGroup      `json:"workout_groups"`
		RecurringSchedules []ProgramRecurringSchedule `json:"recurring_schedules"`
		History            []ProgramHistoryEvent      `json:"history"`
	}
	_ = json.Unmarshal(wsRec.Body.Bytes(), &ws)
	if len(ws.WorkoutGroups) != 2 {
		t.Fatalf("expected 2 workout groups, got %d", len(ws.WorkoutGroups))
	}
	if len(ws.RecurringSchedules) != 1 {
		t.Fatalf("expected 1 recurring schedule, got %d", len(ws.RecurringSchedules))
	}
	if len(ws.History) < 4 {
		t.Fatalf("expected >=4 history events (program + 2 groups + 1 schedule), got %d", len(ws.History))
	}
}

func TestRecurringScheduleNonDestructiveEditDeleteAndHistoryPreservation(t *testing.T) {
	mux, svc, trainerCookie, _, _, clientID, programID := setupTrainerClientAndProgram(t)

	// Create workout group.
	gRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/"+programID+"/groups", trainerCookie, map[string]any{
		"name": "Strength Base",
		"workouts": []map[string]any{
			{
				"workout_id":        "wkt-goblet-squat",
				"initial_sets":      3,
				"initial_reps":      10,
				"initial_weight":    40,
				"unit":              "lb",
				"increment_every_n": 1,
				"delta_weight":      5,
			},
		},
	})
	if gRec.Code != http.StatusCreated {
		t.Fatalf("create group failed: %d %s", gRec.Code, gRec.Body.String())
	}
	var gResp struct {
		Group ProgramWorkoutGroup `json:"group"`
	}
	_ = json.Unmarshal(gRec.Body.Bytes(), &gResp)

	// Create recurring schedule starting next Tuesday for 4 weeks.
	startDate := nextWeekdayDate(time.Now().UTC().AddDate(0, 0, 1), time.Tuesday)
	rsRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/"+programID+"/recurring-schedules", trainerCookie, map[string]any{
		"name":             "Tuesday Strength",
		"group_id":         gResp.Group.ID,
		"days_of_week":     []string{"Tue"},
		"start_time":       "09:00",
		"duration_minutes": 60,
		"interval_weeks":   1,
		"start_date":       startDate,
		"weeks":            4,
	})
	if rsRec.Code != http.StatusCreated {
		t.Fatalf("create schedule failed: %d %s", rsRec.Code, rsRec.Body.String())
	}
	var rsResp struct {
		Schedule ProgramRecurringSchedule `json:"schedule"`
		Sessions []ScheduledSession       `json:"sessions"`
	}
	_ = json.Unmarshal(rsRec.Body.Bytes(), &rsResp)
	if len(rsResp.Sessions) != 4 {
		t.Fatalf("expected 4 sessions, got %d", len(rsResp.Sessions))
	}

	// Simulate one past session AND one completed session belonging to this recurring schedule.
	pastID := "ses-past-preserved"
	svc.mu.Lock()
	svc.sessions[pastID] = &ScheduledSession{
		ID:                  pastID,
		ProgramID:           programID,
		RecurringScheduleID: rsResp.Schedule.ID,
		WorkoutGroupID:      gResp.Group.ID,
		ClientID:            clientID,
		TrainerID:           rsResp.Sessions[0].TrainerID,
		WorkoutTitle:        "Tuesday Strength",
		ScheduledDate:       time.Now().UTC().AddDate(0, 0, -7).Format("2006-01-02"),
		StartTime:           "09:00",
		DurationMinutes:     60,
		Status:              "completed",
		Completed:           true,
	}
	svc.mu.Unlock()

	// Per-session edit on future session #0 must NOT alter parent program or sibling sessions.
	editedFutureID := rsResp.Sessions[0].ID
	editSesRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/schedule/"+editedFutureID, trainerCookie, map[string]any{
		"workout_title": "Custom Tuesday Override",
		"focus_text":    "Modified just this one session",
	})
	if editSesRec.Code != http.StatusOK {
		t.Fatalf("single session edit failed: %d %s", editSesRec.Code, editSesRec.Body.String())
	}
	svc.mu.RLock()
	if svc.sessions[rsResp.Sessions[1].ID].WorkoutTitle != "Tuesday Strength" {
		svc.mu.RUnlock()
		t.Fatal("single session edit leaked into sibling session")
	}
	svc.mu.RUnlock()

	// Edit recurring schedule time to 10:30 -> updates ONLY future uncompleted sessions, past session remains 09:00!
	updRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/programs/"+programID+"/recurring-schedules/"+rsResp.Schedule.ID, trainerCookie, map[string]any{
		"start_time": "10:30",
	})
	if updRec.Code != http.StatusOK {
		t.Fatalf("update recurring schedule failed: %d %s", updRec.Code, updRec.Body.String())
	}
	svc.mu.RLock()
	if svc.sessions[pastID].StartTime != "09:00" {
		svc.mu.RUnlock()
		t.Fatalf("expected past session time 09:00 unchanged, got %s", svc.sessions[pastID].StartTime)
	}
	if svc.sessions[editedFutureID].StartTime != "10:30" {
		svc.mu.RUnlock()
		t.Fatalf("expected future session updated to 10:30, got %s", svc.sessions[editedFutureID].StartTime)
	}
	svc.mu.RUnlock()

	// Delete recurring schedule -> removes ONLY future uncompleted sessions; past session stays intact;
	// Program History records schedule_deleted with preserved deleted schedule details!
	delRec := doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/programs/"+programID+"/recurring-schedules/"+rsResp.Schedule.ID, trainerCookie, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete recurring schedule failed: %d %s", delRec.Code, delRec.Body.String())
	}
	var delResp struct {
		RemovedFuture int                   `json:"removed_future"`
		PreservedPast int                   `json:"preserved_past"`
		History       []ProgramHistoryEvent `json:"history"`
	}
	_ = json.Unmarshal(delRec.Body.Bytes(), &delResp)
	if delResp.RemovedFuture != 4 || delResp.PreservedPast != 1 {
		t.Fatalf("expected removed_future=4 preserved_past=1, got %+v", delResp)
	}
	svc.mu.RLock()
	if _, exists := svc.sessions[pastID]; !exists {
		svc.mu.RUnlock()
		t.Fatal("expected past session to remain intact after recurring schedule deletion")
	}
	svc.mu.RUnlock()

	foundDeletedHistory := false
	for _, ev := range delResp.History {
		if ev.EventType == "schedule_deleted" {
			if ds, ok := ev.Details["deleted_schedule"].(map[string]any); ok && ds["name"] == "Tuesday Strength" {
				foundDeletedHistory = true
			}
		}
	}
	if !foundDeletedHistory {
		t.Fatalf("expected schedule_deleted history event preserving deleted schedule name, got %+v", delResp.History)
	}
}

func nextWeekdayDate(from time.Time, wd time.Weekday) string {
	d := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	for d.Weekday() != wd {
		d = d.AddDate(0, 0, 1)
	}
	return d.Format("2006-01-02")
}

func TestMigration0011ProgramIDMatchesProgramsUUID(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "db", "migrations", "0011_program_groupings_schedules_history.sql"))
	if err != nil {
		t.Fatalf("read migration 0011: %v", err)
	}
	sqlText := string(raw)
	if strings.Contains(sqlText, "program_id TEXT") {
		t.Fatal("migration 0011 must use program_id UUID (not TEXT) to match fitness.programs(id) UUID")
	}
	wantFK := "program_id UUID NOT NULL REFERENCES fitness.programs(id) ON DELETE CASCADE"
	if got := strings.Count(sqlText, wantFK); got != 3 {
		t.Fatalf("expected 3 UUID foreign keys to fitness.programs(id) in migration 0011, got %d", got)
	}
}
