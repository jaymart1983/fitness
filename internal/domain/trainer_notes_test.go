package domain

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestTrainerClientNotesCRUDAndStrictAuthorization(t *testing.T) {
	mux, svc, _, _, authSvc := newTestStack(t)

	trainerCookie, _ := devLoginCookie(t, authSvc, "coach.notes@example.com", "Coach Maya", "admin")
	otherTrainerCookie, otherTrainerUser := devLoginCookie(t, authSvc, "coach.other@example.com", "Coach Leo", "admin")

	// Pre-add/invite a client by email.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name": "Jordan Patel",
		"email":        "jordan.notes@example.com",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite failed (%d): %s", rec.Code, rec.Body.String())
	}
	var inviteResp struct {
		Client Profile `json:"client"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &inviteResp); err != nil {
		t.Fatalf("decode invite: %v", err)
	}
	inviteID := inviteResp.Client.UserID

	// Trainer adds a private note BEFORE the client ever logs in (must survive rekey!).
	secretInviteNote := "Golden retriever named Biscuit; planning autumn half-marathon."
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/"+inviteID+"/notes", trainerCookie, map[string]any{
		"body":   secretInviteNote,
		"pinned": true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invite note failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Client signs in for the first time -> invite is rekeyed to clientUser.ID.
	clientCookie, clientUser := devLoginCookie(t, authSvc, "jordan.notes@example.com", "Jordan Patel", "member")
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/account", clientCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("client account failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Trainer lists notes under real clientUser.ID and sees the rekeyed note.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+clientUser.ID+"/notes", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list notes failed (%d): %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Notes []TrainerClientNote `json:"notes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode notes: %v", err)
	}
	if len(listResp.Notes) != 1 || listResp.Notes[0].Body != secretInviteNote || !listResp.Notes[0].Pinned {
		t.Fatalf("expected rekeyed pinned note, got %+v", listResp.Notes)
	}
	firstNoteID := listResp.Notes[0].ID

	// Trainer adds a second unpinned note.
	secondBody := "Sister visiting next Thursday; prefers 7am sessions that week."
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/"+clientUser.ID+"/notes", trainerCookie, map[string]any{
		"body":   secondBody,
		"pinned": false,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create second note failed (%d): %s", rec.Code, rec.Body.String())
	}
	var secondNote TrainerClientNote
	if err := json.Unmarshal(rec.Body.Bytes(), &secondNote); err != nil {
		t.Fatalf("decode second note: %v", err)
	}

	// Verify pinned note stays first when listing.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+clientUser.ID+"/notes", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list notes 2 failed (%d): %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode notes 2: %v", err)
	}
	if len(listResp.Notes) != 2 || listResp.Notes[0].ID != firstNoteID || !listResp.Notes[0].Pinned {
		t.Fatalf("expected pinned note sorted first, got %+v", listResp.Notes)
	}

	// Trainer edits the second note and pins it.
	updatedSecond := "Sister visiting next Friday; prefers 7:30am sessions."
	rec = doAuthRequest(t, mux, http.MethodPatch, "/api/fitness/clients/"+clientUser.ID+"/notes/"+secondNote.ID, trainerCookie, map[string]any{
		"body":   updatedSecond,
		"pinned": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch note failed (%d): %s", rec.Code, rec.Body.String())
	}

	// NEGATIVE AUTHZ: Client must be strictly blocked (403) from reading, creating, editing, or deleting their own trainer notes.
	clientBlocked := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/fitness/clients/" + clientUser.ID + "/notes", nil},
		{http.MethodPost, "/api/fitness/clients/" + clientUser.ID + "/notes", map[string]any{"body": "sneaky"}},
		{http.MethodPut, "/api/fitness/clients/" + clientUser.ID + "/notes/" + firstNoteID, map[string]any{"body": "hacked"}},
		{http.MethodPatch, "/api/fitness/clients/" + clientUser.ID + "/notes/" + firstNoteID, map[string]any{"pinned": false}},
		{http.MethodDelete, "/api/fitness/clients/" + clientUser.ID + "/notes/" + firstNoteID, nil},
	}
	for _, tc := range clientBlocked {
		rec = doAuthRequest(t, mux, tc.method, tc.path, clientCookie, tc.body)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("client %s %s expected 403, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// NEGATIVE AUTHZ: Unshared trainer must be blocked (403) until explicitly shared.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+clientUser.ID+"/notes", otherTrainerCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unshared trainer GET expected 403, got %d", rec.Code)
	}
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/"+clientUser.ID+"/notes", otherTrainerCookie, map[string]any{"body": "unshared"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unshared trainer POST expected 403, got %d", rec.Code)
	}

	// Share client with otherTrainer -> now otherTrainer can read and add notes.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/"+clientUser.ID+"/share", trainerCookie, map[string]any{
		"trainer_id": otherTrainerUser.ID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("share client failed (%d): %s", rec.Code, rec.Body.String())
	}
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+clientUser.ID+"/notes", otherTrainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("shared trainer GET expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// ZERO-LEAKAGE CHECK: Client-accessible endpoints and AI context string must never contain private trainer note text.
	leakPaths := []string{
		"/api/fitness/summary",
		"/api/fitness/account",
		"/api/fitness/profiles",
	}
	for _, p := range leakPaths {
		rec = doAuthRequest(t, mux, http.MethodGet, p, clientCookie, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("client GET %s failed (%d)", p, rec.Code)
		}
		rawBody := rec.Body.String()
		if strings.Contains(rawBody, "Biscuit") || strings.Contains(rawBody, "Sister visiting") {
			t.Fatalf("SECURITY LEAK: private trainer note appeared in client response %s: %s", p, rawBody)
		}
	}
	aiCtx := svc.buildClientContextString(clientUser.ID)
	if strings.Contains(aiCtx, "Biscuit") || strings.Contains(aiCtx, "Sister visiting") {
		t.Fatalf("SECURITY LEAK: private trainer note appeared in AI client context: %s", aiCtx)
	}

	// Trainer deletes the second note.
	rec = doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/clients/"+clientUser.ID+"/notes/"+secondNote.ID, trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete note failed (%d): %s", rec.Code, rec.Body.String())
	}
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+clientUser.ID+"/notes", trainerCookie, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode notes after delete: %v", err)
	}
	if len(listResp.Notes) != 1 || listResp.Notes[0].ID != firstNoteID {
		t.Fatalf("expected 1 remaining note after delete, got %+v", listResp.Notes)
	}
}
