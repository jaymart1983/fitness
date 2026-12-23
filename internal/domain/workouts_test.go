package domain

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWorkoutCreateWithEquipmentMediaAndDefaults(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerCookie, _ := devLoginCookie(t, authSvc, "coach-wkt1@example.com", "Coach Maya", "admin")

	createBody := map[string]any{
		"title":              "Bulgarian Split Squat",
		"description":        "Single-leg strength movement with rear foot elevated.",
		"category":           "Lower Body",
		"difficulty":         "intermediate",
		"is_global":          false,
		"default_sets":       4,
		"default_reps":       12,
		"default_weight":     35.5,
		"weight_unit":        "lb",
		"coaching_cues":      []string{"Keep torso slightly leaned", "Drive through front heel"},
		"equipment_ids":      []string{"eqcat-dumbbells", "eqcat-bench"},
		"required_equipment": []string{"Plyo Box"},
		"photo_asset_ids":    []string{"media-photo-1", "media-photo-2"},
		"video_asset_id":     "media-vid-1",
		"thumbnail_asset_id": "media-thumb-1",
		"audio_asset_id":     "media-audio-1",
		"edit_project_json":  map[string]any{"clips": 2, "overlay": "Keep chest tall"},
		"assign_all_clients": false,
	}

	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/workouts", trainerCookie, createBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create workout, got %d: %s", rec.Code, rec.Body.String())
	}

	var created WorkoutView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created workout: %v", err)
	}
	if created.ID == "" || created.Title != "Bulgarian Split Squat" {
		t.Fatalf("unexpected workout identity: %+v", created)
	}
	if created.DefaultSets != 4 || created.DefaultReps != 12 || created.DefaultWeight != 35.5 || created.WeightUnit != "lb" {
		t.Fatalf("unexpected defaults: sets=%d reps=%d weight=%v unit=%s", created.DefaultSets, created.DefaultReps, created.DefaultWeight, created.WeightUnit)
	}
	if created.IsGlobal || created.Visibility != "private" {
		t.Fatalf("expected private workout, got is_global=%v visibility=%q", created.IsGlobal, created.Visibility)
	}
	if len(created.PhotoAssetIDs) != 2 || created.VideoAssetID != "media-vid-1" || created.AudioAssetID != "media-audio-1" {
		t.Fatalf("expected photo/video/audio media preserved, got photos=%v video=%q audio=%q", created.PhotoAssetIDs, created.VideoAssetID, created.AudioAssetID)
	}
	for _, want := range []string{"Dumbbells", "Adjustable Bench", "Plyo Box"} {
		if !slices.Contains(created.RequiredEquipment, want) {
			t.Fatalf("expected resolved equipment %q in %v", want, created.RequiredEquipment)
		}
	}
	if !created.AuthorActive || created.AuthorName != "Coach Maya" {
		t.Fatalf("expected active author Coach Maya, got active=%v name=%q", created.AuthorActive, created.AuthorName)
	}

	// Update default reps/weight and verify PUT works.
	updateBody := map[string]any{
		"title":              "Bulgarian Split Squat (Tempo)",
		"description":        "3-second eccentric single-leg squat.",
		"default_sets":       4,
		"default_reps":       10,
		"default_weight":     40,
		"weight_unit":        "lb",
		"required_equipment": []string{"Dumbbells", "Adjustable Bench"},
		"coaching_cues":      []string{"3-second eccentric"},
	}
	rec = doAuthRequest(t, mux, http.MethodPut, "/api/fitness/workouts/"+created.ID, trainerCookie, updateBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 update workout, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated WorkoutView
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated workout: %v", err)
	}
	if updated.DefaultReps != 10 || updated.DefaultWeight != 40 || updated.Title != "Bulgarian Split Squat (Tempo)" {
		t.Fatalf("expected updated values, got %+v", updated)
	}
}

func TestWorkoutGlobalCatalogPersistenceOnTrainerDeactivation(t *testing.T) {
	mux, svc, _, _, authSvc := newTestStack(t)
	trainerACookie, trainerA := devLoginCookie(t, authSvc, "coach-a@example.com", "Coach A", "admin")
	trainerBCookie, _ := devLoginCookie(t, authSvc, "coach-b@example.com", "Coach B", "admin")

	// Trainer A creates 1 Global workout and 1 Private workout.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/workouts", trainerACookie, map[string]any{
		"title":              "Kettlebell Turkish Get-Up",
		"is_global":          true,
		"default_reps":       5,
		"default_weight":     25,
		"required_equipment": []string{"Kettlebell"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create global failed (%d): %s", rec.Code, rec.Body.String())
	}
	var globalWkt WorkoutView
	_ = json.Unmarshal(rec.Body.Bytes(), &globalWkt)

	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/workouts", trainerACookie, map[string]any{
		"title":     "Coach A Secret Finisher",
		"is_global": false,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create private failed (%d): %s", rec.Code, rec.Body.String())
	}
	var privateWkt WorkoutView
	_ = json.Unmarshal(rec.Body.Bytes(), &privateWkt)

	// Trainer B sees Trainer A's Global workout, but NOT Trainer A's Private workout.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/workouts", trainerBCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list for trainer B failed: %d", rec.Code)
	}
	var listResp struct {
		Workouts []WorkoutView `json:"workouts"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)

	foundGlobal := false
	foundPrivate := false
	for _, w := range listResp.Workouts {
		if w.ID == globalWkt.ID {
			foundGlobal = true
		}
		if w.ID == privateWkt.ID {
			foundPrivate = true
		}
	}
	if !foundGlobal {
		t.Fatal("expected Trainer B to see Trainer A's Global Catalog workout")
	}
	if foundPrivate {
		t.Fatal("expected Trainer B NOT to see Trainer A's Private workout")
	}

	// Global workout cannot be deleted even by its author, and cannot be unpublished.
	rec = doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/workouts/"+globalWkt.ID, trainerACookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 deleting global workout, got %d", rec.Code)
	}
	rec = doAuthRequest(t, mux, http.MethodPut, "/api/fitness/workouts/"+globalWkt.ID, trainerACookie, map[string]any{
		"title":     "Kettlebell Turkish Get-Up",
		"is_global": false,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 unpublishing global workout, got %d", rec.Code)
	}

	// Deactivate Trainer A: private workout is archived, Global workout persists with inactive author info.
	svc.DeactivateTrainer(trainerA.ID)

	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/workouts?scope=global", trainerBCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list global after deactivation failed: %d", rec.Code)
	}
	listResp.Workouts = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)

	var persisted *WorkoutView
	for i := range listResp.Workouts {
		if listResp.Workouts[i].ID == globalWkt.ID {
			persisted = &listResp.Workouts[i]
			break
		}
	}
	if persisted == nil {
		t.Fatal("expected global workout to persist after authoring trainer deactivation")
	}
	if persisted.AuthorActive {
		t.Fatal("expected author_active=false after trainer deactivation")
	}
	if !strings.Contains(persisted.AuthorName, "Inactive") {
		t.Fatalf("expected author_name to indicate inactive trainer, got %q", persisted.AuthorName)
	}

	// Simulate trainer profile completely removed (author left platform): global workout still persists.
	svc.mu.Lock()
	delete(svc.profiles, trainerA.ID)
	svc.mu.Unlock()

	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/workouts/"+globalWkt.ID, trainerBCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for global workout after author profile removal, got %d", rec.Code)
	}
	var afterRemoval WorkoutView
	_ = json.Unmarshal(rec.Body.Bytes(), &afterRemoval)
	if afterRemoval.AuthorActive || afterRemoval.AuthorName != "Former Trainer" {
		t.Fatalf("expected Former Trainer / inactive after profile removal, got name=%q active=%v", afterRemoval.AuthorName, afterRemoval.AuthorActive)
	}
}

func TestWorkoutClientVisibilityAllIndividualAndGroups(t *testing.T) {
	mux, svc, _, _, authSvc := newTestStack(t)
	trainerCookie, trainer := devLoginCookie(t, authSvc, "coach-vis@example.com", "Coach Vis", "admin")
	client1Cookie, client1 := devLoginCookie(t, authSvc, "c1@example.com", "Client One", "member")
	client2Cookie, client2 := devLoginCookie(t, authSvc, "c2@example.com", "Client Two", "member")

	// Link Client 1 and Client 2 to Trainer and create a manual group containing Client 1.
	svc.ensureProfile(trainer)
	svc.ensureProfile(client1)
	svc.ensureProfile(client2)
	svc.mu.Lock()
	svc.profiles[client1.ID].TrainerID = trainer.ID
	svc.profiles[client1.ID].Unlinked = false
	svc.profiles[client2.ID].TrainerID = trainer.ID
	svc.profiles[client2.ID].Unlinked = false
	svc.groups["grp-strength"] = &ClientGroup{
		ID:        "grp-strength",
		TrainerID: trainer.ID,
		Name:      "Strength Crew",
		Kind:      "manual",
		ClientIDs: []string{client1.ID},
	}
	svc.mu.Unlock()

	createWkt := func(body map[string]any) WorkoutView {
		rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/workouts", trainerCookie, body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create workout failed (%d): %s", rec.Code, rec.Body.String())
		}
		var v WorkoutView
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		return v
	}

	wAll := createWkt(map[string]any{
		"title":              "All-Clients Warmup",
		"is_global":          false,
		"assign_all_clients": true,
	})
	wClient1 := createWkt(map[string]any{
		"title":               "Client 1 Custom Mobility",
		"is_global":           false,
		"assign_all_clients":  false,
		"assigned_client_ids": []string{client1.ID},
	})
	wGroup := createWkt(map[string]any{
		"title":              "Strength Crew Finisher",
		"is_global":          false,
		"assign_all_clients": false,
		"assigned_group_ids": []string{"grp-strength"},
	})
	wHidden := createWkt(map[string]any{
		"title":              "Draft Unassigned Drill",
		"is_global":          false,
		"assign_all_clients": false,
	})

	getIDs := func(cookie *http.Cookie) map[string]bool {
		rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/workouts", cookie, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list workouts failed (%d): %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Workouts []WorkoutView `json:"workouts"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		ids := make(map[string]bool, len(resp.Workouts))
		for _, w := range resp.Workouts {
			ids[w.ID] = true
		}
		return ids
	}

	c1IDs := getIDs(client1Cookie)
	if !c1IDs[wAll.ID] || !c1IDs[wClient1.ID] || !c1IDs[wGroup.ID] {
		t.Fatalf("expected client1 to see ALL, individual, and group workouts; got %v", c1IDs)
	}
	if c1IDs[wHidden.ID] {
		t.Fatal("expected client1 NOT to see unassigned workout")
	}

	c2IDs := getIDs(client2Cookie)
	if !c2IDs[wAll.ID] {
		t.Fatal("expected client2 to see ALL-assigned workout")
	}
	if c2IDs[wClient1.ID] || c2IDs[wGroup.ID] || c2IDs[wHidden.ID] {
		t.Fatalf("expected client2 NOT to see client1/group/unassigned workouts; got %v", c2IDs)
	}

	// Future client joins AFTER wAll was created -> automatically gets access to wAll!
	futureCookie, futureClient := devLoginCookie(t, authSvc, "c3-future@example.com", "Future Client", "member")
	svc.ensureProfile(futureClient)
	svc.mu.Lock()
	svc.profiles[futureClient.ID].TrainerID = trainer.ID
	svc.profiles[futureClient.ID].Unlinked = false
	svc.mu.Unlock()

	c3IDs := getIDs(futureCookie)
	if !c3IDs[wAll.ID] {
		t.Fatal("expected future newly-added client to automatically receive assign_all_clients workout")
	}
	if c3IDs[wClient1.ID] || c3IDs[wHidden.ID] {
		t.Fatal("expected future client NOT to see workouts assigned only to other clients or unassigned")
	}
}

func TestWorkoutClientReadOnlyEnforcement(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerCookie, _ := devLoginCookie(t, authSvc, "coach-ro@example.com", "Coach RO", "admin")
	clientCookie, _ := devLoginCookie(t, authSvc, "client-ro@example.com", "Client RO", "member")

	// Trainer creates an unassigned private workout.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/workouts", trainerCookie, map[string]any{
		"title":     "Trainer Only Drill",
		"is_global": false,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("trainer create failed: %d", rec.Code)
	}
	var wkt WorkoutView
	_ = json.Unmarshal(rec.Body.Bytes(), &wkt)

	// Client POST -> 403
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/workouts", clientCookie, map[string]any{
		"title": "Client Attempt",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client POST workout, got %d", rec.Code)
	}

	// Client PUT -> 403
	rec = doAuthRequest(t, mux, http.MethodPut, "/api/fitness/workouts/"+wkt.ID, clientCookie, map[string]any{
		"title": "Client Edit Attempt",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client PUT workout, got %d", rec.Code)
	}

	// Client DELETE -> 403
	rec = doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/workouts/"+wkt.ID, clientCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client DELETE workout, got %d", rec.Code)
	}

	// Client GET unassigned workout -> 403
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/workouts/"+wkt.ID, clientCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client GET unassigned workout, got %d", rec.Code)
	}
}

func TestWorkoutClientPriorSessionLogsEnrichment(t *testing.T) {
	mux, svc, _, _, authSvc := newTestStack(t)
	client1Cookie, client1 := devLoginCookie(t, authSvc, "logs-c1@example.com", "Client Logs 1", "member")
	_, client2 := devLoginCookie(t, authSvc, "logs-c2@example.com", "Client Logs 2", "member")
	svc.ensureProfile(client1)
	svc.ensureProfile(client2)

	older := time.Now().UTC().Add(-7 * 24 * time.Hour)
	newer := time.Now().UTC().Add(-2 * 24 * time.Hour)

	svc.mu.Lock()
	svc.sessionLogs["ses-1"] = []*SessionWorkoutLog{
		{
			ID:             "log-old",
			SessionID:      "ses-1",
			ClientID:       client1.ID,
			WorkoutID:      "wkt-goblet-squat",
			WorkoutTitle:   "Goblet Squat",
			RecordedSets:   3,
			RecordedReps:   10,
			RecordedWeight: 35,
			Unit:           "lb",
			Completed:      true,
			RecordedAt:     older,
		},
		{
			ID:             "log-other-client",
			SessionID:      "ses-1",
			ClientID:       client2.ID,
			WorkoutID:      "wkt-goblet-squat",
			WorkoutTitle:   "Goblet Squat",
			RecordedSets:   4,
			RecordedReps:   12,
			RecordedWeight: 70,
			Unit:           "lb",
			Completed:      true,
			RecordedAt:     newer,
		},
	}
	svc.sessionLogs["ses-2"] = []*SessionWorkoutLog{
		{
			ID:             "log-new",
			SessionID:      "ses-2",
			ClientID:       client1.ID,
			WorkoutID:      "wkt-goblet-squat",
			WorkoutTitle:   "Goblet Squat",
			RecordedSets:   3,
			RecordedReps:   12,
			RecordedWeight: 45,
			Unit:           "lb",
			Completed:      true,
			Notes:          "Felt strong",
			RecordedAt:     newer,
		},
	}
	svc.mu.Unlock()

	rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/workouts", client1Cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 client workouts, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Workouts []WorkoutView `json:"workouts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode workouts: %v", err)
	}

	var goblet *WorkoutView
	for i := range resp.Workouts {
		if resp.Workouts[i].ID == "wkt-goblet-squat" {
			goblet = &resp.Workouts[i]
			break
		}
	}
	if goblet == nil {
		t.Fatal("expected wkt-goblet-squat in client's assigned workouts")
	}
	if len(goblet.PriorLogs) != 2 {
		t.Fatalf("expected 2 prior logs for client1 (none from client2), got %d", len(goblet.PriorLogs))
	}
	if goblet.LatestLog == nil || goblet.LatestLog.ID != "log-new" {
		t.Fatalf("expected latest_log to be log-new, got %+v", goblet.LatestLog)
	}
	if goblet.LatestLog.RecordedReps != 12 || goblet.LatestLog.RecordedWeight != 45 {
		t.Fatalf("expected latest recorded 12 reps @ 45 lb, got %d @ %v", goblet.LatestLog.RecordedReps, goblet.LatestLog.RecordedWeight)
	}
	if goblet.PriorLogs[1].ID != "log-old" || goblet.PriorLogs[1].RecordedWeight != 35 {
		t.Fatalf("expected second log to be log-old @ 35 lb, got %+v", goblet.PriorLogs[1])
	}
}
