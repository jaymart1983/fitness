package domain

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func setupTrainerClientAndProgram(t *testing.T) (*http.ServeMux, *Service, *http.Cookie, string, *http.Cookie, string, string) {
	t.Helper()
	mux, svc, _, _, authSvc := newTestStack(t)

	trainerCookie, trainerUser := devLoginCookie(t, authSvc, "sched-coach@example.com", "Coach Avery", "admin")
	// Pre-add client so they auto-link to trainer on login.
	invRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name":       "Jordan Lee",
		"email":              "jordan@example.com",
		"preferred_gym_name": "Summit Barbell",
	})
	if invRec.Code != http.StatusCreated {
		t.Fatalf("invite failed (%d): %s", invRec.Code, invRec.Body.String())
	}

	clientCookie, clientUser := devLoginCookie(t, authSvc, "jordan@example.com", "Jordan Lee", "member")
	// Trigger ensureProfile so rekeying completes.
	acctRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/account", clientCookie, nil)
	if acctRec.Code != http.StatusOK {
		t.Fatalf("account failed (%d): %s", acctRec.Code, acctRec.Body.String())
	}

	// Create a Program for Jordan.
	prgRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs", trainerCookie, map[string]any{
		"client_id": clientUser.ID,
		"name":      "12-Week Strength Foundation",
		"goal":      "Build lower-body strength and mobility",
		"weeks":     12,
	})
	if prgRec.Code != http.StatusCreated {
		t.Fatalf("program create failed (%d): %s", prgRec.Code, prgRec.Body.String())
	}
	var prg Program
	if err := json.Unmarshal(prgRec.Body.Bytes(), &prg); err != nil {
		t.Fatalf("decode program: %v", err)
	}
	return mux, svc, trainerCookie, trainerUser.ID, clientCookie, clientUser.ID, prg.ID
}

func TestScheduleTrainerRequiresProgramAndFocusBrief(t *testing.T) {
	mux, _, trainerCookie, _, _, clientID, programID := setupTrainerClientAndProgram(t)

	// 1. Missing program_id -> 400.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientID,
		"scheduled_date": "2026-12-28",
		"start_time":     "09:00",
		"focus_text":     "Control the eccentric on every rep.",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when program_id missing, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Missing focus brief -> 400.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientID,
		"program_id":     programID,
		"scheduled_date": "2026-12-28",
		"start_time":     "09:00",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when focus brief missing, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Valid trainer session with primary & optional workouts and focus brief -> 201.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientID,
		"program_id":     programID,
		"workout_title":  "Lower Body Strength",
		"scheduled_date": "2026-12-28",
		"start_time":     "09:00",
		"focus_text":     "Focus on 3-second eccentric and full depth on Goblet Squats.",
		"primary_workouts": []map[string]any{
			{"workout_id": "wkt-goblet-squat"},
		},
		"optional_workouts": []map[string]any{
			{"workout_id": "wkt-bodyweight-pushup"},
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create session, got %d: %s", rec.Code, rec.Body.String())
	}
	var created ScheduledSession
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if created.ProgramID != programID {
		t.Fatalf("expected program_id %q, got %q", programID, created.ProgramID)
	}
	if len(created.PrimaryWorkouts) != 1 || len(created.OptionalWorkouts) != 1 {
		t.Fatalf("expected 1 primary & 1 optional workout, got %d / %d", len(created.PrimaryWorkouts), len(created.OptionalWorkouts))
	}

	// 4. Scope-aware list: scope=all and scope=client:<id>.
	listRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule?scope=client:"+clientID, trainerCookie, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 scoped list, got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Sessions []ScheduledSession `json:"sessions"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Sessions) != 1 || listResp.Sessions[0].ID != created.ID {
		t.Fatalf("expected 1 session in client scope, got %+v", listResp.Sessions)
	}

	// 5. Trainer can edit and delete the session.
	updRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/schedule/"+created.ID, trainerCookie, map[string]any{
		"focus_audio_asset_id": "asset-audio-1",
		"focus_text":           "",
		"notes":                "Bring lifting shoes",
	})
	if updRec.Code != http.StatusOK {
		t.Fatalf("expected 200 update with audio focus brief, got %d: %s", updRec.Code, updRec.Body.String())
	}

	delRec := doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/schedule/"+created.ID, trainerCookie, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 trainer delete, got %d: %s", delRec.Code, delRec.Body.String())
	}
}

func TestScheduleClientCannotDeleteProgramLinkedSession(t *testing.T) {
	mux, _, trainerCookie, _, clientCookie, clientID, programID := setupTrainerClientAndProgram(t)

	// Trainer creates Program-linked session.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientID,
		"program_id":     programID,
		"workout_title":  "Program Strength Day",
		"scheduled_date": "2026-12-29",
		"start_time":     "10:00",
		"focus_text":     "Steady breathing through braced core.",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", rec.Code, rec.Body.String())
	}
	var prgSession ScheduledSession
	_ = json.Unmarshal(rec.Body.Bytes(), &prgSession)

	// Client tries to delete Program-linked session -> 403 Forbidden.
	delRec := doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/schedule/"+prgSession.ID, clientCookie, nil)
	if delRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden when client deletes program-linked session, got %d: %s", delRec.Code, delRec.Body.String())
	}

	// Client creates a self-scheduled session (no program_id) and CAN delete it.
	selfRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", clientCookie, map[string]any{
		"workout_title": "Extra Mobility Flow",
	})
	if selfRec.Code != http.StatusCreated {
		t.Fatalf("self-schedule failed: %d %s", selfRec.Code, selfRec.Body.String())
	}
	var selfSession ScheduledSession
	_ = json.Unmarshal(selfRec.Body.Bytes(), &selfSession)
	if !selfSession.IsSelfScheduled || selfSession.StartTime == "" {
		t.Fatalf("expected self-scheduled session with default 15-min slot, got %+v", selfSession)
	}

	delSelfRec := doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/schedule/"+selfSession.ID, clientCookie, nil)
	if delSelfRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting own self-scheduled session, got %d: %s", delSelfRec.Code, delSelfRec.Body.String())
	}
}

func TestScheduleClientCancelAndRescheduleNotifiesTrainer(t *testing.T) {
	mux, svc, trainerCookie, _, clientCookie, clientID, programID := setupTrainerClientAndProgram(t)

	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientID,
		"program_id":     programID,
		"workout_title":  "Upper Push Session",
		"scheduled_date": "2026-12-30",
		"start_time":     "08:00",
		"focus_text":     "Tuck elbows 45 degrees on incline press.",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", rec.Code, rec.Body.String())
	}
	var ses ScheduledSession
	_ = json.Unmarshal(rec.Body.Bytes(), &ses)

	// 1. Client reschedules the session.
	reschedRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/reschedule", clientCookie, map[string]any{
		"scheduled_date": "2026-12-31",
		"start_time":     "11:30",
		"reason":         "Dentist appointment at 8am",
	})
	if reschedRec.Code != http.StatusOK {
		t.Fatalf("reschedule failed: %d %s", reschedRec.Code, reschedRec.Body.String())
	}
	var reschedResp struct {
		Session         ScheduledSession `json:"session"`
		TrainerNotified bool             `json:"trainer_notified"`
	}
	_ = json.Unmarshal(reschedRec.Body.Bytes(), &reschedResp)
	if reschedResp.Session.Status != "rescheduled" || reschedResp.Session.ScheduledDate != "2026-12-31" || reschedResp.Session.StartTime != "11:30" {
		t.Fatalf("unexpected rescheduled session: %+v", reschedResp.Session)
	}
	if !reschedResp.TrainerNotified {
		t.Fatal("expected trainer_notified=true on reschedule")
	}

	// 2. Client cancels the session -> marked canceled without removing, and notifies trainer.
	cancelRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/cancel", clientCookie, map[string]any{
		"reason": "Feeling under the weather",
	})
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("cancel failed: %d %s", cancelRec.Code, cancelRec.Body.String())
	}
	var cancelResp struct {
		Session         ScheduledSession `json:"session"`
		TrainerNotified bool             `json:"trainer_notified"`
	}
	_ = json.Unmarshal(cancelRec.Body.Bytes(), &cancelResp)
	if cancelResp.Session.Status != "canceled" || cancelResp.Session.CanceledReason != "Feeling under the weather" {
		t.Fatalf("unexpected canceled session: %+v", cancelResp.Session)
	}
	if !cancelResp.TrainerNotified {
		t.Fatal("expected trainer_notified=true on cancel")
	}

	// Session MUST still exist on the schedule (not removed).
	listRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule?client_id="+clientID, trainerCookie, nil)
	var listResp struct {
		Sessions []ScheduledSession `json:"sessions"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Sessions) != 1 || listResp.Sessions[0].Status != "canceled" {
		t.Fatalf("expected canceled session to remain on schedule, got %+v", listResp.Sessions)
	}

	// Verify trainer's coaching chat room received the cancellation notice.
	rooms := svc.deps.Chat.ListRoomsForUser(clientID, true)
	foundCancelNotice := false
	for _, rm := range rooms {
		for _, m := range svc.deps.Chat.ListMessages(rm.ID, false) {
			if m.Metadata != nil && m.Metadata["kind"] == "session_canceled" {
				foundCancelNotice = true
			}
		}
	}
	if !foundCancelNotice {
		t.Fatal("expected session_canceled message in trainer coaching room")
	}
}

func TestSchedulePriorPerformancePreFillAndHistory(t *testing.T) {
	mux, _, trainerCookie, _, clientCookie, clientID, programID := setupTrainerClientAndProgram(t)

	// 1. Before any prior logs, prior-history returns workout defaults with used_prior_numbers=false.
	histRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/prior-history?client_id="+clientID+"&workout_id=wkt-goblet-squat", trainerCookie, nil)
	if histRec.Code != http.StatusOK {
		t.Fatalf("prior-history failed: %d %s", histRec.Code, histRec.Body.String())
	}
	var histResp struct {
		UsedPriorNumbers bool                `json:"used_prior_numbers"`
		Suggested        SessionWorkoutItem  `json:"suggested"`
		History          []SessionWorkoutLog `json:"history"`
	}
	_ = json.Unmarshal(histRec.Body.Bytes(), &histResp)
	if histResp.UsedPriorNumbers {
		t.Fatal("expected used_prior_numbers=false before any recorded logs")
	}
	if histResp.Suggested.TargetReps != 10 || histResp.Suggested.TargetWeight != 35 {
		t.Fatalf("expected default 10 reps @ 35 lb, got %+v", histResp.Suggested)
	}

	// 2. Create first session and record actuals (4 sets x 12 reps @ 50 lb).
	s1Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientID,
		"program_id":     programID,
		"scheduled_date": "2026-12-20",
		"start_time":     "09:00",
		"focus_text":     "Baseline goblet squat.",
		"primary_workouts": []map[string]any{
			{"workout_id": "wkt-goblet-squat"},
		},
	})
	var s1 ScheduledSession
	_ = json.Unmarshal(s1Rec.Body.Bytes(), &s1)

	logRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+s1.ID+"/logs", clientCookie, map[string]any{
		"workout_id":      "wkt-goblet-squat",
		"recorded_sets":   4,
		"recorded_reps":   12,
		"recorded_weight": 50,
		"unit":            "lb",
		"completed":       true,
		"notes":           "Felt strong on final set",
	})
	if logRec.Code != http.StatusCreated {
		t.Fatalf("record log failed: %d %s", logRec.Code, logRec.Body.String())
	}

	// 3. Prior-history now returns used_prior_numbers=true with 4x12 @ 50 lb and history entry.
	histRec2 := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/prior-history?client_id="+clientID+"&workout_id=wkt-goblet-squat", trainerCookie, nil)
	var histResp2 struct {
		UsedPriorNumbers bool                `json:"used_prior_numbers"`
		Suggested        SessionWorkoutItem  `json:"suggested"`
		History          []SessionWorkoutLog `json:"history"`
	}
	_ = json.Unmarshal(histRec2.Body.Bytes(), &histResp2)
	if !histResp2.UsedPriorNumbers {
		t.Fatal("expected used_prior_numbers=true after prior log")
	}
	if histResp2.Suggested.TargetSets != 4 || histResp2.Suggested.TargetReps != 12 || histResp2.Suggested.TargetWeight != 50 {
		t.Fatalf("expected pre-filled 4x12 @ 50 lb, got %+v", histResp2.Suggested)
	}
	if len(histResp2.History) != 1 {
		t.Fatalf("expected 1 history item, got %d", len(histResp2.History))
	}

	// 4. Creating a second session without explicit targets auto-fills prior numbers and sets UsedPriorNumbers=true.
	s2Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientID,
		"program_id":     programID,
		"scheduled_date": "2026-12-27",
		"start_time":     "09:00",
		"focus_text":     "Progressive overload week 2.",
		"primary_workouts": []map[string]any{
			{"workout_id": "wkt-goblet-squat"},
		},
	})
	if s2Rec.Code != http.StatusCreated {
		t.Fatalf("create second session failed: %d %s", s2Rec.Code, s2Rec.Body.String())
	}
	var s2 ScheduledSession
	_ = json.Unmarshal(s2Rec.Body.Bytes(), &s2)
	if len(s2.PrimaryWorkouts) != 1 || !s2.PrimaryWorkouts[0].UsedPriorNumbers || s2.PrimaryWorkouts[0].TargetWeight != 50 {
		t.Fatalf("expected auto-hydrated prior numbers on new session, got %+v", s2.PrimaryWorkouts)
	}
}

func TestScheduleGymCheckInGPS(t *testing.T) {
	mux, _, trainerCookie, _, clientCookie, clientID, programID := setupTrainerClientAndProgram(t)

	// Set client's preferred gym coordinates (San Francisco gym).
	gymLat := 37.7749
	gymLng := -122.4194
	updRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/account", clientCookie, map[string]any{
		"preferred_gym_name": "Summit Barbell",
		"preferred_gym_lat":  gymLat,
		"preferred_gym_lng":  gymLng,
	})
	if updRec.Code != http.StatusOK {
		t.Fatalf("account update failed: %d %s", updRec.Code, updRec.Body.String())
	}

	// Create session.
	sRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientID,
		"program_id":     programID,
		"scheduled_date": "2026-12-23",
		"start_time":     "09:00",
		"focus_text":     "Warm up hips before squats.",
	})
	var ses ScheduledSession
	_ = json.Unmarshal(sRec.Body.Bytes(), &ses)

	// 1. Check in ~35 meters from preferred gym -> at_preferred_gym = true.
	nearRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/checkin", clientCookie, map[string]any{
		"lat": 37.7752,
		"lng": -122.4194,
	})
	if nearRec.Code != http.StatusOK {
		t.Fatalf("checkin failed: %d %s", nearRec.Code, nearRec.Body.String())
	}
	var nearResp struct {
		Session        ScheduledSession `json:"session"`
		AtPreferredGym bool             `json:"at_preferred_gym"`
		DistanceMeters *float64         `json:"distance_meters"`
	}
	_ = json.Unmarshal(nearRec.Body.Bytes(), &nearResp)
	if !nearResp.AtPreferredGym || !nearResp.Session.CheckInVerified {
		t.Fatalf("expected at_preferred_gym=true for nearby check-in, got %+v", nearResp)
	}
	if nearResp.DistanceMeters == nil || *nearResp.DistanceMeters > 100 {
		t.Fatalf("expected distance < 100m, got %v", nearResp.DistanceMeters)
	}
	if nearResp.Session.CheckedInAt == nil || nearResp.Session.Status != "in_progress" {
		t.Fatalf("expected checked_in_at set and status=in_progress, got %+v", nearResp.Session)
	}

	// 2. Check in ~5 km away -> at_preferred_gym = false.
	farRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/checkin", clientCookie, map[string]any{
		"lat": 37.8200,
		"lng": -122.4194,
	})
	var farResp struct {
		Session        ScheduledSession `json:"session"`
		AtPreferredGym bool             `json:"at_preferred_gym"`
		DistanceMeters *float64         `json:"distance_meters"`
	}
	_ = json.Unmarshal(farRec.Body.Bytes(), &farResp)
	if farResp.AtPreferredGym || farResp.Session.CheckInVerified {
		t.Fatalf("expected at_preferred_gym=false for distant check-in, got %+v", farResp)
	}
	if farResp.DistanceMeters == nil || *farResp.DistanceMeters < 1000 {
		t.Fatalf("expected distance > 1000m, got %v", farResp.DistanceMeters)
	}
}

func TestScheduleAIGenerateAndActiveWorkoutWindow(t *testing.T) {
	mux, _, trainerCookie, _, clientCookie, clientID, programID := setupTrainerClientAndProgram(t)

	// 1. Client uses AI Workout Generator (defaults to today + next 15-min slot).
	aiRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/ai-generate", clientCookie, map[string]any{
		"mode":       "ai",
		"focus_goal": "Lower Body strength",
	})
	if aiRec.Code != http.StatusCreated {
		t.Fatalf("ai-generate failed: %d %s", aiRec.Code, aiRec.Body.String())
	}
	var aiResp struct {
		Session       ScheduledSession `json:"session"`
		Saved         bool             `json:"saved"`
		ActiveProgram *Program         `json:"active_program"`
	}
	_ = json.Unmarshal(aiRec.Body.Bytes(), &aiResp)
	if !aiResp.Saved || !aiResp.Session.AIGenerated || !aiResp.Session.IsSelfScheduled {
		t.Fatalf("expected saved AI self-scheduled session, got %+v", aiResp)
	}
	if len(aiResp.Session.PrimaryWorkouts) == 0 {
		t.Fatal("expected AI generator to populate primary workouts")
	}
	if aiResp.ActiveProgram == nil || aiResp.ActiveProgram.ID != programID {
		t.Fatalf("expected active program %q in AI context, got %+v", programID, aiResp.ActiveProgram)
	}

	// 2. Active workout window detection (±45 min).
	sRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":        clientID,
		"program_id":       programID,
		"workout_title":    "Noon Active Session",
		"scheduled_date":   "2026-12-25",
		"start_time":       "12:00",
		"duration_minutes": 60,
		"focus_text":       "Maintain tempo.",
	})
	if sRec.Code != http.StatusCreated {
		t.Fatalf("create active-test session failed: %d %s", sRec.Code, sRec.Body.String())
	}
	var targetSes ScheduledSession
	_ = json.Unmarshal(sRec.Body.Bytes(), &targetSes)

	// 20 minutes before 12:00 -> active!
	nowBefore := time.Date(2026, 12, 25, 11, 40, 0, 0, time.UTC).Format(time.RFC3339)
	actRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/active?now="+nowBefore, clientCookie, nil)
	if actRec.Code != http.StatusOK {
		t.Fatalf("active endpoint failed: %d %s", actRec.Code, actRec.Body.String())
	}
	var actResp struct {
		Active  bool              `json:"active"`
		Session *ScheduledSession `json:"session"`
	}
	_ = json.Unmarshal(actRec.Body.Bytes(), &actResp)
	if !actResp.Active || actResp.Session == nil || actResp.Session.ID != targetSes.ID {
		t.Fatalf("expected active session %q at 11:40, got %+v", targetSes.ID, actResp)
	}

	// 3 hours before 12:00 -> NOT active.
	nowEarly := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC).Format(time.RFC3339)
	earlyRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/active?now="+nowEarly, clientCookie, nil)
	var earlyResp struct {
		Active bool `json:"active"`
	}
	_ = json.Unmarshal(earlyRec.Body.Bytes(), &earlyResp)
	if earlyResp.Active {
		t.Fatal("expected active=false 3 hours before scheduled session")
	}

	// Once canceled, even inside the window -> NOT active.
	_ = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+targetSes.ID+"/cancel", clientCookie, map[string]any{
		"reason": "Rescheduling later",
	})
	canceledRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/active?now="+nowBefore, clientCookie, nil)
	var canceledResp struct {
		Active bool `json:"active"`
	}
	_ = json.Unmarshal(canceledRec.Body.Bytes(), &canceledResp)
	if canceledResp.Active {
		t.Fatal("expected active=false for canceled session")
	}
}

func TestSmartPriorSessionDefaultsFallback(t *testing.T) {
	mux, _, trainerCookie, _, clientCookie, clientID, programID := setupTrainerClientAndProgram(t)

	// 1. Create a pure Workout Library exercise definition (no sets/reps/weight on the library card).
	wRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/workouts", trainerCookie, map[string]any{
		"title":              "Incline Dumbbell Press",
		"category":           "Upper Push",
		"difficulty":         "intermediate",
		"assign_all_clients": true,
	})
	if wRec.Code != http.StatusCreated {
		t.Fatalf("create library workout failed: %d %s", wRec.Code, wRec.Body.String())
	}
	var wkt WorkoutView
	_ = json.Unmarshal(wRec.Body.Bytes(), &wkt)

	// 2. Schedule an earlier session with trainer-set targets (4x8 @ 45 lb) — no logs yet.
	s1Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientID,
		"program_id":     programID,
		"workout_title":  "Upper Push A",
		"scheduled_date": "2026-12-20",
		"start_time":     "09:00",
		"focus_text":     "Control eccentric phase.",
		"primary_workouts": []map[string]any{
			{
				"workout_id":    wkt.ID,
				"workout_title": wkt.Title,
				"target_sets":   4,
				"target_reps":   8,
				"target_weight": 45,
				"unit":          "lb",
			},
		},
	})
	if s1Rec.Code != http.StatusCreated {
		t.Fatalf("create prior session failed: %d %s", s1Rec.Code, s1Rec.Body.String())
	}
	var ses1 ScheduledSession
	_ = json.Unmarshal(s1Rec.Body.Bytes(), &ses1)

	// 3. Query prior-history before logging -> auto-defaults from most recent prior session targets (4x8 @ 45 lb).
	hRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/prior-history?client_id="+clientID+"&workout_id="+wkt.ID, trainerCookie, nil)
	if hRec.Code != http.StatusOK {
		t.Fatalf("prior-history failed: %d %s", hRec.Code, hRec.Body.String())
	}
	var hResp struct {
		UsedPriorNumbers bool               `json:"used_prior_numbers"`
		Suggested        SessionWorkoutItem `json:"suggested"`
	}
	_ = json.Unmarshal(hRec.Body.Bytes(), &hResp)
	if !hResp.UsedPriorNumbers || hResp.Suggested.TargetSets != 4 || hResp.Suggested.TargetReps != 8 || hResp.Suggested.TargetWeight != 45 {
		t.Fatalf("expected prior session targets 4x8 @ 45 lb, got %+v", hResp)
	}

	// 4. Client logs actual performance (4x10 @ 50 lb) -> subsequent prior-history prefers logged values!
	logRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses1.ID+"/logs", clientCookie, map[string]any{
		"workout_id":      wkt.ID,
		"recorded_sets":   4,
		"recorded_reps":   10,
		"recorded_weight": 50,
		"unit":            "lb",
		"completed":       true,
	})
	if logRec.Code != http.StatusCreated {
		t.Fatalf("record log failed: %d %s", logRec.Code, logRec.Body.String())
	}
	hRec2 := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/prior-history?client_id="+clientID+"&workout_id="+wkt.ID, trainerCookie, nil)
	var hResp2 struct {
		UsedPriorNumbers bool               `json:"used_prior_numbers"`
		Suggested        SessionWorkoutItem `json:"suggested"`
	}
	_ = json.Unmarshal(hRec2.Body.Bytes(), &hResp2)
	if !hResp2.UsedPriorNumbers || hResp2.Suggested.TargetSets != 4 || hResp2.Suggested.TargetReps != 10 || hResp2.Suggested.TargetWeight != 50 {
		t.Fatalf("expected logged values 4x10 @ 50 lb, got %+v", hResp2)
	}
}
