package domain

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestInPersonTrainingAndClientFlexibleLogging(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)

	trainerCookie, trainerUser := devLoginCookie(t, authSvc, "coach.live@example.com", "Coach Devon", "admin")
	otherTrainerCookie, _ := devLoginCookie(t, authSvc, "coach.unshared@example.com", "Coach Quinn", "admin")

	// Invite and log in client.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name": "Alex Rivera",
		"email":        "alex.live@example.com",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite failed (%d): %s", rec.Code, rec.Body.String())
	}
	clientCookie, clientUser := devLoginCookie(t, authSvc, "alex.live@example.com", "Alex Rivera", "member")
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/account", clientCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("client account failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Trainer creates a program and schedules a session with a trainer-assigned exercise.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs", trainerCookie, map[string]any{
		"client_id": clientUser.ID,
		"name":      "Strength Block",
		"goal":      "Build squat & press strength",
		"weeks":     4,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create program failed (%d): %s", rec.Code, rec.Body.String())
	}
	var prg Program
	if err := json.Unmarshal(rec.Body.Bytes(), &prg); err != nil {
		t.Fatalf("decode program: %v", err)
	}

	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":      clientUser.ID,
		"program_id":     prg.ID,
		"workout_title":  "Lower Body Focus",
		"scheduled_date": "2026-12-24",
		"start_time":     "10:00",
		"focus_text":     "Brace core and keep knees tracking over toes.",
		"primary_workouts": []map[string]any{
			{"workout_id": "wkt-goblet-squat", "target_sets": 3, "target_reps": 10, "target_weight": 35, "unit": "lb"},
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session failed (%d): %s", rec.Code, rec.Body.String())
	}
	var ses ScheduledSession
	if err := json.Unmarshal(rec.Body.Bytes(), &ses); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if len(ses.PrimaryWorkouts) != 1 || ses.PrimaryWorkouts[0].AddedByRole != "trainer" {
		t.Fatalf("expected trainer-stamped primary workout, got %+v", ses.PrimaryWorkouts)
	}

	// 1. NEGATIVE AUTHZ: Client and unshared trainer cannot start In-Person Training mode.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/in-person/start", clientCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("client in-person start expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/in-person/start", otherTrainerCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unshared trainer in-person start expected 403, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Client self-adds an exercise to their scheduled session -> tracked as client-added.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/exercises", clientCookie, map[string]any{
		"workout_id": "wkt-bodyweight-pushup",
		"bucket":     "optional",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("client add exercise failed (%d): %s", rec.Code, rec.Body.String())
	}
	var addResp struct {
		Session  ScheduledSession   `json:"session"`
		Exercise SessionWorkoutItem `json:"exercise"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &addResp); err != nil {
		t.Fatalf("decode add exercise: %v", err)
	}
	if addResp.Exercise.AddedByRole != "client" || addResp.Exercise.AddedByUserID != clientUser.ID {
		t.Fatalf("expected client-added origin metadata, got %+v", addResp.Exercise)
	}

	// 3. NEGATIVE AUTHZ: Client is BLOCKED (403) from removing a trainer-added exercise.
	rec = doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/schedule/"+ses.ID+"/exercises/wkt-goblet-squat", clientCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("client removing trainer exercise expected 403, got %d: %s", rec.Code, rec.Body.String())
	}

	// Client CAN remove an exercise they added themselves.
	rec = doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/schedule/"+ses.ID+"/exercises/"+addResp.Exercise.WorkoutID, clientCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("client removing own exercise expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Client skips trainer-added exercise: blank reason rejected (400), non-empty reason persisted & visible to trainer.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/exercises/wkt-goblet-squat/skip", clientCookie, map[string]any{
		"skipped": true,
		"reason":  "   ",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("blank skip reason expected 400, got %d", rec.Code)
	}
	skipReason := "All dumbbell stations were occupied during rush hour"
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/exercises/wkt-goblet-squat/skip", clientCookie, map[string]any{
		"skipped": true,
		"reason":  skipReason,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("skip exercise failed (%d): %s", rec.Code, rec.Body.String())
	}
	var skipResp struct {
		Session ScheduledSession  `json:"session"`
		Log     SessionWorkoutLog `json:"log"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &skipResp); err != nil {
		t.Fatalf("decode skip resp: %v", err)
	}
	if !skipResp.Session.PrimaryWorkouts[0].Skipped || skipResp.Session.PrimaryWorkouts[0].SkipReason != skipReason {
		t.Fatalf("expected skipped state persisted on session item, got %+v", skipResp.Session.PrimaryWorkouts[0])
	}
	if !skipResp.Log.Skipped || skipResp.Log.SkipReason != skipReason {
		t.Fatalf("expected skipped state persisted on workout log, got %+v", skipResp.Log)
	}

	// Trainer fetches session and clearly sees skipped exercise & reason.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/"+ses.ID, trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("trainer get session failed (%d): %s", rec.Code, rec.Body.String())
	}
	var getResp struct {
		Session ScheduledSession    `json:"session"`
		Logs    []SessionWorkoutLog `json:"logs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("decode get session: %v", err)
	}
	if !getResp.Session.PrimaryWorkouts[0].Skipped || getResp.Session.PrimaryWorkouts[0].SkipReason != skipReason {
		t.Fatalf("trainer did not see client skip reason: %+v", getResp.Session.PrimaryWorkouts[0])
	}

	// 5. Trainer launches In-Person Training Mode, adds & removes exercises on the fly, logs sets on client's behalf, and completes session.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/in-person/start", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("trainer in-person start failed (%d): %s", rec.Code, rec.Body.String())
	}
	var ipResp struct {
		Session ScheduledSession `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ipResp); err != nil {
		t.Fatalf("decode in-person start: %v", err)
	}
	if !ipResp.Session.InPerson || ipResp.Session.TrainingMode != "in_person" || ipResp.Session.ConductedByTrainerID != trainerUser.ID {
		t.Fatalf("expected in-person tracking metadata, got %+v", ipResp.Session)
	}

	// Trainer adds an exercise on the fly during in-person session.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/exercises", trainerCookie, map[string]any{
		"workout_id": "wkt-db-rdl",
		"bucket":     "primary",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("trainer add exercise failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Trainer removes the skipped goblet squat on the fly.
	rec = doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/schedule/"+ses.ID+"/exercises/wkt-goblet-squat", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("trainer remove exercise failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Trainer logs sets/reps/weight on client's behalf and completes session.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+ses.ID+"/logs", trainerCookie, map[string]any{
		"workout_id":      "wkt-db-rdl",
		"workout_title":   "Dumbbell Romanian Deadlift",
		"recorded_sets":   3,
		"recorded_reps":   10,
		"recorded_weight": 45,
		"unit":            "lb",
		"completed":       true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("trainer log sets failed (%d): %s", rec.Code, rec.Body.String())
	}
	var logged SessionWorkoutLog
	if err := json.Unmarshal(rec.Body.Bytes(), &logged); err != nil {
		t.Fatalf("decode log: %v", err)
	}
	if (logged.LoggedByRole != RoleTrainer && logged.LoggedByRole != RoleAdmin) || logged.LoggedByUserID != trainerUser.ID {
		t.Fatalf("expected trainer/admin logged_by attribution, got %+v", logged)
	}

	rec = doAuthRequest(t, mux, http.MethodPatch, "/api/fitness/schedule/"+ses.ID, trainerCookie, map[string]any{
		"completed": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("trainer complete session failed (%d): %s", rec.Code, rec.Body.String())
	}
	var completedSes ScheduledSession
	if err := json.Unmarshal(rec.Body.Bytes(), &completedSes); err != nil {
		t.Fatalf("decode completed session: %v", err)
	}
	if !completedSes.Completed || !completedSes.InPerson || completedSes.ConductedByTrainerID != trainerUser.ID {
		t.Fatalf("expected completed in-person session metadata preserved, got %+v", completedSes)
	}
}
