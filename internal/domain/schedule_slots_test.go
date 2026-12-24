package domain

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestAvailableSlotsDynamicDurationAndConflictExclusion(t *testing.T) {
	mux, _, trainerCookie, _, clientCookie, clientID, programID := setupTrainerClientAndProgram(t)
	targetDate := "2026-12-29"

	// Book a 60-min session for the client at 09:00–10:00.
	sRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule", trainerCookie, map[string]any{
		"client_id":        clientID,
		"program_id":       programID,
		"workout_title":    "Morning Strength",
		"scheduled_date":   targetDate,
		"start_time":       "09:00",
		"duration_minutes": 60,
		"focus_text":       "Bracing and tempo.",
	})
	if sRec.Code != http.StatusCreated {
		t.Fatalf("create booked session failed: %d %s", sRec.Code, sRec.Body.String())
	}
	var bookedSes ScheduledSession
	_ = json.Unmarshal(sRec.Body.Bytes(), &bookedSes)

	// Query 60-minute slots -> 08:30, 09:00, 09:30 MUST be excluded because they overlap 09:00–10:00;
	// 08:00 (08:00–09:00) and 10:00 (10:00–11:00) MUST be available!
	rec60 := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/available-slots?date="+targetDate+"&duration_minutes=60&client_id="+clientID, trainerCookie, nil)
	if rec60.Code != http.StatusOK {
		t.Fatalf("available-slots 60m failed: %d %s", rec60.Code, rec60.Body.String())
	}
	var resp60 struct {
		DurationMinutes int                 `json:"duration_minutes"`
		Booked          []BookedWindow      `json:"booked"`
		AvailableSlots  []AvailableTimeSlot `json:"available_slots"`
	}
	_ = json.Unmarshal(rec60.Body.Bytes(), &resp60)
	if resp60.DurationMinutes != 60 || len(resp60.Booked) != 1 {
		t.Fatalf("expected duration=60 and 1 booked window, got %+v", resp60)
	}
	hasSlot := func(slots []AvailableTimeSlot, start string) bool {
		for _, sl := range slots {
			if sl.StartTime == start {
				return true
			}
		}
		return false
	}
	for _, blocked := range []string{"08:30", "09:00", "09:30"} {
		if hasSlot(resp60.AvailableSlots, blocked) {
			t.Fatalf("expected 60m slot %s to be excluded due to 09:00-10:00 booking", blocked)
		}
	}
	if !hasSlot(resp60.AvailableSlots, "08:00") || !hasSlot(resp60.AvailableSlots, "10:00") {
		t.Fatalf("expected adjacent 60m slots 08:00 and 10:00 to be available")
	}

	// Query 120-minute slots -> 07:30, 08:00, 08:30, 09:00, 09:30 MUST all be excluded; 07:00 (07:00-09:00) available!
	rec120 := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/available-slots?date="+targetDate+"&duration_minutes=120&client_id="+clientID, trainerCookie, nil)
	if rec120.Code != http.StatusOK {
		t.Fatalf("available-slots 120m failed: %d %s", rec120.Code, rec120.Body.String())
	}
	var resp120 struct {
		AvailableSlots []AvailableTimeSlot `json:"available_slots"`
	}
	_ = json.Unmarshal(rec120.Body.Bytes(), &resp120)
	if hasSlot(resp120.AvailableSlots, "08:00") || hasSlot(resp120.AvailableSlots, "07:30") {
		t.Fatalf("expected 120m slots 07:30/08:00 to be excluded due to 09:00-10:00 booking")
	}
	if !hasSlot(resp120.AvailableSlots, "07:00") || !hasSlot(resp120.AvailableSlots, "10:00") {
		t.Fatalf("expected 120m slots 07:00 and 10:00 to be available")
	}

	// Canceling the 09:00 session frees 09:00 immediately!
	_ = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/schedule/"+bookedSes.ID+"/cancel", clientCookie, map[string]any{
		"reason": "Changed plans",
	})
	recAfter := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule/available-slots?date="+targetDate+"&duration_minutes=60&client_id="+clientID, clientCookie, nil)
	if recAfter.Code != http.StatusOK {
		t.Fatalf("available-slots after cancel failed: %d %s", recAfter.Code, recAfter.Body.String())
	}
	var respAfter struct {
		Booked         []BookedWindow      `json:"booked"`
		AvailableSlots []AvailableTimeSlot `json:"available_slots"`
	}
	_ = json.Unmarshal(recAfter.Body.Bytes(), &respAfter)
	if len(respAfter.Booked) != 0 || !hasSlot(respAfter.AvailableSlots, "09:00") {
		t.Fatalf("expected 09:00 slot to become available after cancel, got booked=%d", len(respAfter.Booked))
	}
}
