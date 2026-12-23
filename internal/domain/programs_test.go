package domain

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func setupTrainerAndClient(t *testing.T) (*http.ServeMux, *Service, *http.Cookie, string, *http.Cookie, string) {
	t.Helper()
	mux, svc, _, _, authSvc := newTestStack(t)
	trainerCookie, trainerUser := devLoginCookie(t, authSvc, "coach-prog@example.com", "Coach Pat", "admin")

	invRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name": "Jordan Lee",
		"email":        "jordan@example.com",
	})
	if invRec.Code != http.StatusCreated {
		t.Fatalf("invite failed (%d): %s", invRec.Code, invRec.Body.String())
	}

	clientCookie, clientUser := devLoginCookie(t, authSvc, "jordan@example.com", "Jordan Lee", "member")
	// Trigger auto-assign on login.
	acctRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/account", clientCookie, nil)
	if acctRec.Code != http.StatusOK {
		t.Fatalf("account fetch failed (%d): %s", acctRec.Code, acctRec.Body.String())
	}
	return mux, svc, trainerCookie, trainerUser.ID, clientCookie, clientUser.ID
}

func TestProgramReverseChronoThreadAndGoalNotification(t *testing.T) {
	mux, svc, trainerCookie, trainerID, clientCookie, clientID := setupTrainerAndClient(t)

	// 1. Client submits initial goals.
	g1Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/goals", clientCookie, map[string]any{
		"title": "Spring Strength Goal",
		"body":  "Build lower-body strength and run a 5K under 28 minutes.",
	})
	if g1Rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 goal create, got %d: %s", g1Rec.Code, g1Rec.Body.String())
	}
	var g1Resp struct {
		Entry           ProgramEntry `json:"entry"`
		Program         Program      `json:"program"`
		NeedsPlanReview bool         `json:"needs_plan_review"`
	}
	if err := json.Unmarshal(g1Rec.Body.Bytes(), &g1Resp); err != nil {
		t.Fatalf("decode goal response: %v", err)
	}
	if !g1Resp.NeedsPlanReview || !g1Resp.Program.NeedsPlanUpdate {
		t.Fatalf("expected needs_plan_review=true and needs_plan_update=true, got %+v", g1Resp)
	}

	// Verify trainer received an in-app notification via s.deps.Notify.
	notifs := svc.deps.Notify.List(trainerID)
	if len(notifs) != 1 {
		t.Fatalf("expected 1 trainer notification after goal update, got %d", len(notifs))
	}
	if notifs[0].LinkURL != "/program" {
		t.Fatalf("expected notification link /program, got %q", notifs[0].LinkURL)
	}

	// 2. Trainer publishes Plan v1 above Goal v1.
	p1Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/plans", trainerCookie, map[string]any{
		"client_id": clientID,
		"name":      "12-Week Strength & 5K Base",
		"title":     "Plan v1 — Base Building",
		"statement": "Two strength sessions per week focusing on goblet squats and RDLs plus easy aerobic runs.",
		"weeks":     4,
		"recurrence_rule": map[string]any{
			"days_of_week":     []string{"Mon", "Thu"},
			"start_time":       "09:00",
			"duration_minutes": 60,
		},
	})
	if p1Rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 plan create, got %d: %s", p1Rec.Code, p1Rec.Body.String())
	}
	var p1Resp struct {
		Program         Program            `json:"program"`
		Entry           ProgramEntry       `json:"entry"`
		SessionsCreated int                `json:"sessions_created"`
		Sessions        []ScheduledSession `json:"sessions"`
		NeedsPlanReview bool               `json:"needs_plan_review"`
	}
	if err := json.Unmarshal(p1Rec.Body.Bytes(), &p1Resp); err != nil {
		t.Fatalf("decode plan response: %v", err)
	}
	if p1Resp.NeedsPlanReview || p1Resp.Program.NeedsPlanUpdate {
		t.Fatalf("expected needs_plan_review cleared after trainer plan, got %+v", p1Resp)
	}
	if p1Resp.SessionsCreated == 0 || len(p1Resp.Sessions) == 0 {
		t.Fatalf("expected recurring sessions to be auto-generated, got created=%d len=%d", p1Resp.SessionsCreated, len(p1Resp.Sessions))
	}

	// 3. Client edits goals again -> inserted at top, triggers second notification & review flag.
	g2Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/goals", clientCookie, map[string]any{
		"title": "Updated Goal: Add Pull-Up Progression",
		"body":  "Keep the 5K goal and add upper-body pulling strength for my first unassisted pull-up.",
	})
	if g2Rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 second goal, got %d: %s", g2Rec.Code, g2Rec.Body.String())
	}
	if got := len(svc.deps.Notify.List(trainerID)); got != 2 {
		t.Fatalf("expected 2 trainer notifications after second goal update, got %d", got)
	}

	// 4. Trainer checks thread before responding -> needs_plan_review should be true,
	//    newest entry should be Goal v2 followed by Plan v1 and Goal v1.
	threadRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/programs/thread?client_id="+clientID, trainerCookie, nil)
	if threadRec.Code != http.StatusOK {
		t.Fatalf("expected 200 thread, got %d: %s", threadRec.Code, threadRec.Body.String())
	}
	var threadResp struct {
		Entries                []ProgramEntry `json:"entries"`
		NeedsPlanReview        bool           `json:"needs_plan_review"`
		NeedsPlanReviewClients []string       `json:"needs_plan_review_clients"`
	}
	if err := json.Unmarshal(threadRec.Body.Bytes(), &threadResp); err != nil {
		t.Fatalf("decode thread: %v", err)
	}
	if !threadResp.NeedsPlanReview {
		t.Fatal("expected needs_plan_review=true after client edited goals")
	}
	if len(threadResp.Entries) != 3 {
		t.Fatalf("expected 3 entries in thread, got %d", len(threadResp.Entries))
	}
	if threadResp.Entries[0].EntryType != "client_goal" || threadResp.Entries[0].Title != "Updated Goal: Add Pull-Up Progression" {
		t.Fatalf("expected newest entry to be Goal v2, got %+v", threadResp.Entries[0])
	}
	if threadResp.Entries[1].EntryType != "trainer_plan" || threadResp.Entries[1].Title != "Plan v1 — Base Building" {
		t.Fatalf("expected second entry to be Plan v1, got %+v", threadResp.Entries[1])
	}
	if threadResp.Entries[2].EntryType != "client_goal" || threadResp.Entries[2].Title != "Spring Strength Goal" {
		t.Fatalf("expected oldest entry to be Goal v1, got %+v", threadResp.Entries[2])
	}

	// 5. Trainer saves Plan v2 -> inserted at top above Goal v2, prior entries remain intact.
	p2Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/plans", trainerCookie, map[string]any{
		"program_id": p1Resp.Program.ID,
		"client_id":  clientID,
		"title":      "Plan v2 — Strength + Pull-Up Block",
		"statement":  "Added eccentric pull-ups and inverted rows to Mon/Thu sessions while maintaining 5K volume.",
	})
	if p2Rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 plan v2, got %d: %s", p2Rec.Code, p2Rec.Body.String())
	}

	threadRec2 := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/programs/thread", clientCookie, nil)
	if threadRec2.Code != http.StatusOK {
		t.Fatalf("expected 200 client thread, got %d", threadRec2.Code)
	}
	var threadResp2 struct {
		Entries         []ProgramEntry `json:"entries"`
		NeedsPlanReview bool           `json:"needs_plan_review"`
	}
	_ = json.Unmarshal(threadRec2.Body.Bytes(), &threadResp2)
	if threadResp2.NeedsPlanReview {
		t.Fatal("expected needs_plan_review=false after Plan v2")
	}
	if len(threadResp2.Entries) != 4 {
		t.Fatalf("expected 4 preserved entries in thread, got %d", len(threadResp2.Entries))
	}
	if threadResp2.Entries[0].EntryType != "trainer_plan" || threadResp2.Entries[0].Title != "Plan v2 — Strength + Pull-Up Block" {
		t.Fatalf("expected Plan v2 at index 0, got %+v", threadResp2.Entries[0])
	}
	if threadResp2.Entries[1].EntryType != "client_goal" || threadResp2.Entries[1].Title != "Updated Goal: Add Pull-Up Progression" {
		t.Fatalf("expected Goal v2 at index 1, got %+v", threadResp2.Entries[1])
	}
	if threadResp2.Entries[2].EntryType != "trainer_plan" || threadResp2.Entries[2].Title != "Plan v1 — Base Building" {
		t.Fatalf("expected Plan v1 preserved at index 2, got %+v", threadResp2.Entries[2])
	}
	if threadResp2.Entries[3].EntryType != "client_goal" || threadResp2.Entries[3].Title != "Spring Strength Goal" {
		t.Fatalf("expected Goal v1 preserved at index 3, got %+v", threadResp2.Entries[3])
	}
}

func TestProgramRecurringScheduleGeneration(t *testing.T) {
	mux, _, trainerCookie, _, _, clientID := setupTrainerAndClient(t)

	// Start from today (UTC) for 4 full weeks on Mon & Thu -> exactly 8 sessions.
	today := time.Now().UTC().Format("2006-01-02")
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/plans", trainerCookie, map[string]any{
		"client_id": clientID,
		"name":      "4-Week Hypertrophy",
		"statement": "Mon/Thu upper-lower split for 4 weeks.",
		"weeks":     4,
		"recurrence_rule": map[string]any{
			"days_of_week":     []string{"Mon", "Thu"},
			"start_time":       "09:00",
			"duration_minutes": 60,
			"start_date":       today,
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 plan create, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Program         Program            `json:"program"`
		SessionsCreated int                `json:"sessions_created"`
		Sessions        []ScheduledSession `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.SessionsCreated != 8 || len(resp.Sessions) != 8 {
		t.Fatalf("expected 8 generated sessions for 4 weeks of Mon/Thu, got created=%d len=%d", resp.SessionsCreated, len(resp.Sessions))
	}
	for _, ses := range resp.Sessions {
		if ses.ProgramID != resp.Program.ID {
			t.Fatalf("expected session linked to program %q, got %q", resp.Program.ID, ses.ProgramID)
		}
		if ses.StartTime != "09:00" || ses.DurationMinutes != 60 {
			t.Fatalf("unexpected time/duration: %s / %d", ses.StartTime, ses.DurationMinutes)
		}
		if ses.ScheduledDate < today {
			t.Fatalf("generated session date %s is in the past (today=%s)", ses.ScheduledDate, today)
		}
		parsed, err := time.Parse("2006-01-02", ses.ScheduledDate)
		if err != nil {
			t.Fatalf("invalid date %q: %v", ses.ScheduledDate, err)
		}
		if parsed.Weekday() != time.Monday && parsed.Weekday() != time.Thursday {
			t.Fatalf("expected Monday or Thursday, got %s (%s)", parsed.Weekday(), ses.ScheduledDate)
		}
	}
}

func TestProgramNonDestructiveFutureScheduleUpdate(t *testing.T) {
	mux, svc, trainerCookie, trainerID, _, clientID := setupTrainerAndClient(t)

	today := time.Now().UTC()
	todayStr := today.Format("2006-01-02")
	pastDate := today.AddDate(0, 0, -5).Format("2006-01-02")

	// 1. Create program with 3 weeks of Mon/Thu at 09:00 (6 future sessions).
	createRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/plans", trainerCookie, map[string]any{
		"client_id": clientID,
		"name":      "Strength Cycle",
		"statement": "Progressive overload strength block.",
		"weeks":     3,
		"recurrence_rule": map[string]any{
			"days_of_week":     []string{"Mon", "Thu"},
			"start_time":       "09:00",
			"duration_minutes": 60,
			"start_date":       todayStr,
		},
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create, got %d: %s", createRec.Code, createRec.Body.String())
	}
	var createResp struct {
		Program  Program            `json:"program"`
		Sessions []ScheduledSession `json:"sessions"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &createResp)
	if len(createResp.Sessions) != 6 {
		t.Fatalf("expected 6 future sessions, got %d", len(createResp.Sessions))
	}

	// 2. Seed a past completed session linked to this program, AND assign specific workouts
	//    to the first two future sessions.
	pastID := "ses-past-keep"
	future1ID := createResp.Sessions[0].ID
	future2ID := createResp.Sessions[1].ID

	svc.mu.Lock()
	svc.sessions[pastID] = &ScheduledSession{
		ID:              pastID,
		ProgramID:       createResp.Program.ID,
		ClientID:        clientID,
		TrainerID:       trainerID,
		WorkoutID:       "wkt-goblet-squat",
		WorkoutTitle:    "Completed Past Squat",
		ScheduledDate:   pastDate,
		StartTime:       "08:00",
		DurationMinutes: 60,
		Status:          "completed",
		Completed:       true,
		CreatedAt:       today.AddDate(0, 0, -6),
		UpdatedAt:       today.AddDate(0, 0, -5),
	}
	svc.sessions[future1ID].WorkoutID = "wkt-goblet-squat"
	svc.sessions[future1ID].WorkoutTitle = "Assigned Squat Day"
	svc.sessions[future1ID].FocusText = "Keep torso upright and pause at bottom"
	svc.sessions[future1ID].PrimaryWorkouts = []SessionWorkoutItem{
		{WorkoutID: "wkt-goblet-squat", WorkoutTitle: "Goblet Squat", TargetSets: 4, TargetReps: 8, TargetWeight: 45, Unit: "lb"},
	}
	svc.sessions[future2ID].WorkoutID = "wkt-db-rdl"
	svc.sessions[future2ID].WorkoutTitle = "Assigned Hinge Day"
	svc.sessions[future2ID].PrimaryWorkouts = []SessionWorkoutItem{
		{WorkoutID: "wkt-db-rdl", WorkoutTitle: "Dumbbell Romanian Deadlift", TargetSets: 3, TargetReps: 10, TargetWeight: 50, Unit: "lb"},
	}
	svc.mu.Unlock()

	// 3. Edit the recurring schedule: switch to Tue/Fri at 18:30 (45 min) for 3 weeks.
	updRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/programs/"+createResp.Program.ID+"/schedule", trainerCookie, map[string]any{
		"days_of_week":     []string{"Tue", "Fri"},
		"start_time":       "18:30",
		"duration_minutes": 45,
		"start_date":       todayStr,
		"weeks":            3,
	})
	if updRec.Code != http.StatusOK {
		t.Fatalf("expected 200 schedule update, got %d: %s", updRec.Code, updRec.Body.String())
	}
	var updResp struct {
		SessionsUpdated int                `json:"sessions_updated"`
		SessionsCreated int                `json:"sessions_created"`
		SessionsRemoved int                `json:"sessions_removed"`
		Sessions        []ScheduledSession `json:"sessions"`
	}
	_ = json.Unmarshal(updRec.Body.Bytes(), &updResp)
	if updResp.SessionsUpdated != 6 {
		t.Fatalf("expected 6 updated future sessions, got %d", updResp.SessionsUpdated)
	}

	byID := make(map[string]ScheduledSession)
	for _, ses := range updResp.Sessions {
		byID[ses.ID] = ses
	}

	// Past session must be completely untouched.
	pastSes, ok := byID[pastID]
	if !ok {
		t.Fatal("past session was unexpectedly deleted")
	}
	if pastSes.ScheduledDate != pastDate || pastSes.StartTime != "08:00" || !pastSes.Completed || pastSes.WorkoutTitle != "Completed Past Squat" {
		t.Fatalf("past session was modified: %+v", pastSes)
	}

	// Future sessions 1 and 2 must have Tue/Fri dates + 18:30 + 45min AND preserve all assigned workouts!
	for _, check := range []struct {
		id        string
		workoutID string
		title     string
		wantFocus string
	}{
		{future1ID, "wkt-goblet-squat", "Assigned Squat Day", "Keep torso upright and pause at bottom"},
		{future2ID, "wkt-db-rdl", "Assigned Hinge Day", ""},
	} {
		ses, exists := byID[check.id]
		if !exists {
			t.Fatalf("future session %q was deleted", check.id)
		}
		if ses.StartTime != "18:30" || ses.DurationMinutes != 45 {
			t.Fatalf("session %q time/duration not updated: %s / %d", check.id, ses.StartTime, ses.DurationMinutes)
		}
		parsed, _ := time.Parse("2006-01-02", ses.ScheduledDate)
		if parsed.Weekday() != time.Tuesday && parsed.Weekday() != time.Friday {
			t.Fatalf("session %q expected Tue/Fri, got %s (%s)", check.id, parsed.Weekday(), ses.ScheduledDate)
		}
		if ses.WorkoutID != check.workoutID || ses.WorkoutTitle != check.title || len(ses.PrimaryWorkouts) != 1 || ses.FocusText != check.wantFocus {
			t.Fatalf("assigned workout was altered on session %q: %+v", check.id, ses)
		}
	}

	// 4. Shorten the recurring schedule to 1 week, Tue only (1 target date).
	//    Empty unassigned placeholders should be removed, but future1 & future2 (which have
	//    assigned workouts!) MUST BOTH be preserved!
	shortRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/programs/"+createResp.Program.ID+"/schedule", trainerCookie, map[string]any{
		"days_of_week":     []string{"Tue"},
		"start_time":       "19:00",
		"duration_minutes": 50,
		"start_date":       todayStr,
		"weeks":            1,
	})
	if shortRec.Code != http.StatusOK {
		t.Fatalf("expected 200 shorten schedule, got %d: %s", shortRec.Code, shortRec.Body.String())
	}
	var shortResp struct {
		SessionsRemoved int                `json:"sessions_removed"`
		Sessions        []ScheduledSession `json:"sessions"`
	}
	_ = json.Unmarshal(shortRec.Body.Bytes(), &shortResp)
	if shortResp.SessionsRemoved != 4 {
		t.Fatalf("expected 4 empty unassigned placeholder sessions removed, got %d", shortResp.SessionsRemoved)
	}
	shortByID := make(map[string]ScheduledSession)
	for _, ses := range shortResp.Sessions {
		shortByID[ses.ID] = ses
	}
	if _, ok := shortByID[pastID]; !ok {
		t.Fatal("past session missing after shortening schedule")
	}
	if _, ok := shortByID[future1ID]; !ok {
		t.Fatal("assigned future session 1 was deleted when shortening schedule")
	}
	if _, ok := shortByID[future2ID]; !ok {
		t.Fatal("assigned future session 2 was deleted when shortening schedule")
	}
}

func TestProgramPermissionsAndScoping(t *testing.T) {
	mux, _, trainerCookie, _, clientCookie, clientID := setupTrainerAndClient(t)

	// Client cannot publish a trainer plan.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/plans", clientCookie, map[string]any{
		"client_id": clientID,
		"statement": "Unauthorized plan",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when client posts trainer plan, got %d", rec.Code)
	}

	// Trainer creates plan so we have a program ID.
	pRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/programs/plans", trainerCookie, map[string]any{
		"client_id": clientID,
		"statement": "Official trainer plan",
	})
	if pRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 trainer plan, got %d", pRec.Code)
	}
	var pResp struct {
		Program Program `json:"program"`
	}
	_ = json.Unmarshal(pRec.Body.Bytes(), &pResp)

	// Client cannot update recurring schedule directly.
	sRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/programs/"+pResp.Program.ID+"/schedule", clientCookie, map[string]any{
		"days_of_week": []string{"Mon"},
		"start_time":   "08:00",
	})
	if sRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when client updates recurring schedule, got %d", sRec.Code)
	}
}
