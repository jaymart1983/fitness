package domain

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestProgramRotationAutoProgressionCarryForwardAndWorkList(t *testing.T) {
	mux, svc, _, _, authSvc := newTestStack(t)

	trainerCookie, _ := devLoginCookie(t, authSvc, "coach.prog@example.com", "Coach Morgan", "admin")
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name": "Casey Client",
		"email":        "casey.prog@example.com",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite client failed (%d): %s", rec.Code, rec.Body.String())
	}
	clientCookie, clientUser := devLoginCookie(t, authSvc, "casey.prog@example.com", "Casey Client", "member")
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/account", clientCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("client account failed (%d)", rec.Code)
	}

	// 1. Trainer creates a program with prepopulated recurring workouts + auto-progression:
	//    Incline Press every week (+5 lb after every 4 repeated workouts),
	//    Goblet Squat starting Week 1 repeating every 4 weeks,
	//    RDL starting Week 2 repeating every 4 weeks.
	today := time.Now().UTC().Format("2006-01-02")
	weekday := weekdayShort(time.Now().UTC().Weekday())
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/plans", trainerCookie, map[string]any{
		"client_id":  clientUser.ID,
		"name":       "16-Week Progressive Strength",
		"statement":  "4-week rotating strength blocks with automatic +5 lb progression every 4 sessions.",
		"weeks":      8,
		"create_new": true,
		"recurrence_rule": map[string]any{
			"days_of_week":     []string{weekday},
			"start_time":       "09:00",
			"duration_minutes": 60,
			"start_date":       today,
		},
		"schedule_workouts": []map[string]any{
			{
				"workout_id":         "wkt-incline-press",
				"start_week":         1,
				"repeat_every_weeks": 1,
				"default_sets":       3,
				"default_reps":       8,
				"default_weight":     30,
				"unit":               "lb",
				"increase_every_n":   4,
				"increase_amount":    5,
			},
			{
				"workout_id":         "wkt-goblet-squat",
				"start_week":         1,
				"repeat_every_weeks": 4,
				"default_sets":       3,
				"default_reps":       10,
				"default_weight":     40,
				"unit":               "lb",
			},
			{
				"workout_id":         "wkt-db-rdl",
				"start_week":         2,
				"repeat_every_weeks": 4,
				"default_sets":       3,
				"default_reps":       10,
				"default_weight":     45,
				"unit":               "lb",
			},
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create program with schedule workouts failed (%d): %s", rec.Code, rec.Body.String())
	}
	var planResp struct {
		Program         Program            `json:"program"`
		SessionsCreated int                `json:"sessions_created"`
		Sessions        []ScheduledSession `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &planResp); err != nil {
		t.Fatalf("decode plan resp: %v", err)
	}
	if planResp.SessionsCreated < 6 {
		t.Fatalf("expected >= 6 scheduled sessions, got %d", planResp.SessionsCreated)
	}

	// Verify 4-week rotation & +5 lb progression on occurrence #5 (after 4 repeated workouts).
	s0 := planResp.Sessions[0] // Week 1
	s1 := planResp.Sessions[1] // Week 2
	s4 := planResp.Sessions[4] // Week 5 (occurrence #5 of incline press, #2 of goblet squat)
	if len(s0.PrimaryWorkouts) != 2 {
		t.Fatalf("week 1 expected 2 workouts (press + goblet squat), got %+v", s0.PrimaryWorkouts)
	}
	if len(s1.PrimaryWorkouts) != 2 || s1.PrimaryWorkouts[1].WorkoutID != "wkt-db-rdl" {
		t.Fatalf("week 2 expected press + RDL, got %+v", s1.PrimaryWorkouts)
	}
	if s0.PrimaryWorkouts[0].TargetWeight != 30 {
		t.Fatalf("week 1 press expected 30 lb, got %.1f", s0.PrimaryWorkouts[0].TargetWeight)
	}
	if s4.PrimaryWorkouts[0].TargetWeight != 35 {
		t.Fatalf("week 5 (5th occurrence) press expected auto-progressed 35 lb, got %.1f", s4.PrimaryWorkouts[0].TargetWeight)
	}

	// 2. Trainer Work List shows upcoming unreviewed sessions within next 14 days.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/worklist?days=14", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("worklist failed (%d): %s", rec.Code, rec.Body.String())
	}
	var wlResp struct {
		UpcomingReviews   []WorkListSessionReview `json:"upcoming_reviews"`
		ProgramReviewsDue []WorkListProgramReview `json:"program_reviews_due"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wlResp); err != nil {
		t.Fatalf("decode worklist: %v", err)
	}
	if len(wlResp.UpcomingReviews) < 2 {
		t.Fatalf("expected >= 2 upcoming unreviewed workouts in next 14 days, got %d", len(wlResp.UpcomingReviews))
	}

	// Client cannot access Work List or mark sessions reviewed (403).
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/worklist", clientCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("client GET /api/fitness/worklist expected 403, got %d", rec.Code)
	}
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+s0.ID+"/review", clientCookie, map[string]any{"reviewed": true})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("client POST review expected 403, got %d", rec.Code)
	}

	// Trainer marks Week 1 workout reviewed -> client sees trainer_reviewed=true!
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+s0.ID+"/review", trainerCookie, map[string]any{"reviewed": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("trainer mark reviewed failed (%d): %s", rec.Code, rec.Body.String())
	}
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/"+s0.ID, clientCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("client get reviewed session failed (%d)", rec.Code)
	}
	var getSes struct {
		Session ScheduledSession `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &getSes); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if !getSes.Session.TrainerReviewed || getSes.Session.TrainerReviewedByName == "" {
		t.Fatalf("client did not see trainer_reviewed metadata: %+v", getSes.Session)
	}

	// 3. Client logs Week 1 Incline Press at 32.5 lb x 10 reps -> Week 2 carries forward 32.5 lb x 10,
	//    and Week 5 (occurrence #5 with +5 lb step-up) auto-adjusts to 37.5 lb x 10!
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+s0.ID+"/logs", clientCookie, map[string]any{
		"workout_id":      "wkt-incline-press",
		"recorded_sets":   3,
		"recorded_reps":   10,
		"recorded_weight": 32.5,
		"unit":            "lb",
		"completed":       true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("client log failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Also test 1-click session Complete without modifying Goblet Squat numbers.
	rec = doAuthRequest(t, mux, http.MethodPatch, "/api/fitness/schedule/"+s0.ID, clientCookie, map[string]any{
		"completed": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("client 1-click complete failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Inspect Week 2 and Week 5 future sessions to confirm carry-forward + step-up!
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/"+s1.ID, clientCookie, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &getSes); err != nil {
		t.Fatalf("decode week 2: %v", err)
	}
	if getSes.Session.PrimaryWorkouts[0].TargetWeight != 32.5 || getSes.Session.PrimaryWorkouts[0].TargetReps != 10 {
		t.Fatalf("week 2 press should carry forward 32.5 lb x 10, got %.1f x %d",
			getSes.Session.PrimaryWorkouts[0].TargetWeight, getSes.Session.PrimaryWorkouts[0].TargetReps)
	}

	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/"+s4.ID, clientCookie, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &getSes); err != nil {
		t.Fatalf("decode week 5: %v", err)
	}
	if getSes.Session.PrimaryWorkouts[0].TargetWeight != 37.5 || getSes.Session.PrimaryWorkouts[0].TargetReps != 10 {
		t.Fatalf("week 5 press should carry forward +5 lb step-up to 37.5 lb x 10, got %.1f x %d",
			getSes.Session.PrimaryWorkouts[0].TargetWeight, getSes.Session.PrimaryWorkouts[0].TargetReps)
	}

	// 4. 90-day (3-month) Program Review Rule surfaces program in Work List, and Mark Program Reviewed clears it.
	svc.mu.Lock()
	oldReview := time.Now().UTC().AddDate(0, 0, -95)
	svc.programs[planResp.Program.ID].LastReviewedAt = &oldReview
	svc.mu.Unlock()

	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/worklist", trainerCookie, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &wlResp); err != nil {
		t.Fatalf("decode worklist 2: %v", err)
	}
	if len(wlResp.ProgramReviewsDue) != 1 || wlResp.ProgramReviewsDue[0].ProgramID != planResp.Program.ID {
		t.Fatalf("expected 95-day-old program in worklist program_reviews_due, got %+v", wlResp.ProgramReviewsDue)
	}

	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/"+planResp.Program.ID+"/review", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("mark program reviewed failed (%d): %s", rec.Code, rec.Body.String())
	}
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/worklist", trainerCookie, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &wlResp); err != nil {
		t.Fatalf("decode worklist 3: %v", err)
	}
	if len(wlResp.ProgramReviewsDue) != 0 {
		t.Fatalf("expected program cleared from due reviews after marking reviewed, got %+v", wlResp.ProgramReviewsDue)
	}
}
