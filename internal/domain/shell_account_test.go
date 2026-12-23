package domain

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
)

func devLoginCookie(t *testing.T, authSvc *auth.Service, email, displayName, role string) (*http.Cookie, *auth.User) {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{
		"email":        email,
		"display_name": displayName,
		"role":         role,
	})
	req := httptest.NewRequest(http.MethodPost, "/auth/dev-login", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	rec := httptest.NewRecorder()
	authSvc.HandleDevLogin(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dev login failed (%d): %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		User auth.User `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode dev login: %v", err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie from dev login")
	}
	return cookies[0], &resp.User
}

func doAuthRequest(t *testing.T, mux *http.ServeMux, method, path string, cookie *http.Cookie, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.AddCookie(cookie)
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestInviteAndAutoAssignOnEmailLogin(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerCookie, trainerUser := devLoginCookie(t, authSvc, "coach@example.com", "Coach Sam", "admin")

	// 1. Trainer pre-adds/invites a client by email.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name":       "Taylor Brooks",
		"email":              "taylor@example.com",
		"phone_number":       "+15550001111",
		"preferred_gym_name": "Iron Works Gym",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 invite, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Taylor signs in later without clicking any invite link.
	clientCookie, clientUser := devLoginCookie(t, authSvc, "taylor@example.com", "Taylor B.", "member")
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/account", clientCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 account, got %d: %s", rec.Code, rec.Body.String())
	}
	var acctResp struct {
		Account Profile `json:"account"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &acctResp); err != nil {
		t.Fatalf("decode account: %v", err)
	}
	if acctResp.Account.UserID != clientUser.ID {
		t.Fatalf("expected rekeyed user id %q, got %q", clientUser.ID, acctResp.Account.UserID)
	}
	if acctResp.Account.TrainerID != trainerUser.ID {
		t.Fatalf("expected auto-assigned trainer_id %q, got %q", trainerUser.ID, acctResp.Account.TrainerID)
	}
	if acctResp.Account.Unlinked {
		t.Fatal("expected auto-assigned client to NOT be unlinked")
	}
}

func TestUnlinkedClientAndTrainerClaim(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerCookie, trainerUser := devLoginCookie(t, authSvc, "coach2@example.com", "Coach Riley", "admin")
	clientCookie, clientUser := devLoginCookie(t, authSvc, "newbie@example.com", "Alex New", "member")

	// Client logs in without any matching trainer invite -> unlinked.
	rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/account", clientCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 account, got %d", rec.Code)
	}
	var acctResp struct {
		Account Profile `json:"account"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &acctResp)
	if !acctResp.Account.Unlinked || acctResp.Account.TrainerID != "" {
		t.Fatalf("expected newly registered client to be unlinked, got unlinked=%v trainer_id=%q", acctResp.Account.Unlinked, acctResp.Account.TrainerID)
	}

	// Trainer sees Alex in unlinked_clients and notifications.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 clients, got %d", rec.Code)
	}
	var clientsResp struct {
		MyClients       []ClientRosterEntry `json:"my_clients"`
		UnlinkedClients []ClientRosterEntry `json:"unlinked_clients"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &clientsResp)
	if len(clientsResp.UnlinkedClients) != 1 || clientsResp.UnlinkedClients[0].UserID != clientUser.ID {
		t.Fatalf("expected 1 unlinked client %q, got %+v", clientUser.ID, clientsResp.UnlinkedClients)
	}

	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/notifications", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 notifications, got %d", rec.Code)
	}
	var notifResp struct {
		Notifications []NotificationItem `json:"notifications"`
		UnreadCount   int                `json:"unread_count"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &notifResp)
	if notifResp.UnreadCount == 0 {
		t.Fatal("expected unlinked client notification for trainer")
	}

	// Trainer claims the unlinked client.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/"+clientUser.ID+"/claim", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 claim, got %d: %s", rec.Code, rec.Body.String())
	}

	// Now Alex is in my_clients and no longer in unlinked_clients.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients", trainerCookie, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &clientsResp)
	if len(clientsResp.UnlinkedClients) != 0 {
		t.Fatalf("expected 0 unlinked clients after claim, got %d", len(clientsResp.UnlinkedClients))
	}
	if len(clientsResp.MyClients) != 1 || clientsResp.MyClients[0].TrainerID != trainerUser.ID {
		t.Fatalf("expected claimed client in my_clients, got %+v", clientsResp.MyClients)
	}
}

func TestManualGroupsAndAutoGymGroups(t *testing.T) {
	mux, svc, _, _, authSvc := newTestStack(t)
	trainerCookie, trainerUser := devLoginCookie(t, authSvc, "coach3@example.com", "Coach Morgan", "admin")

	// Pre-add two clients at the same preferred gym.
	c1Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name":       "Client One",
		"email":              "c1@example.com",
		"preferred_gym_name": "Metro Athletics",
	})
	var c1Resp struct {
		Client Profile `json:"client"`
	}
	_ = json.Unmarshal(c1Rec.Body.Bytes(), &c1Resp)

	c2Rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name":       "Client Two",
		"email":              "c2@example.com",
		"preferred_gym_name": "Metro Athletics",
	})
	var c2Resp struct {
		Client Profile `json:"client"`
	}
	_ = json.Unmarshal(c2Rec.Body.Bytes(), &c2Resp)

	// Create a manual group containing both clients.
	grpRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/groups", trainerCookie, map[string]any{
		"name":        "5K Prep Crew",
		"description": "Spring race cohort",
		"client_ids":  []string{c1Resp.Client.UserID, c2Resp.Client.UserID},
	})
	if grpRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 group create, got %d: %s", grpRec.Code, grpRec.Body.String())
	}
	var createdGroup ClientGroup
	_ = json.Unmarshal(grpRec.Body.Bytes(), &createdGroup)
	if len(createdGroup.ClientIDs) != 2 {
		t.Fatalf("expected 2 members in manual group, got %+v", createdGroup.ClientIDs)
	}

	// GET /api/fitness/groups should return both manual_groups and auto_gym_groups.
	listRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/groups", trainerCookie, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 groups, got %d", listRec.Code)
	}
	var listResp struct {
		ManualGroups  []ClientGroup `json:"manual_groups"`
		AutoGymGroups []ClientGroup `json:"auto_gym_groups"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.ManualGroups) != 1 || listResp.ManualGroups[0].Name != "5K Prep Crew" {
		t.Fatalf("unexpected manual_groups: %+v", listResp.ManualGroups)
	}
	if len(listResp.AutoGymGroups) != 1 || listResp.AutoGymGroups[0].Name != "Metro Athletics" || len(listResp.AutoGymGroups[0].ClientIDs) != 2 {
		t.Fatalf("unexpected auto_gym_groups: %+v", listResp.AutoGymGroups)
	}

	// Verify resolveScopeClientIDs works for both manual and auto gym groups.
	trainerProf := svc.getProfile(trainerUser.ID)
	scoped, code, _ := svc.resolveScopeClientIDs(trainerProf, "", listResp.AutoGymGroups[0].ID)
	if code != http.StatusOK || len(scoped) != 2 {
		t.Fatalf("expected auto gym group scope to match 2 clients, got code=%d scoped=%+v", code, scoped)
	}

	// Delete the manual group.
	delRec := doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/groups/"+createdGroup.ID, trainerCookie, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 delete group, got %d", delRec.Code)
	}
}

func TestAccountUpdateOptOutsChatMirrorAndLoginHistory(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerCookie, trainerUser := devLoginCookie(t, authSvc, "coach4@example.com", "Coach Jordan", "admin")

	// Trainer invites by phone number only (no email).
	invRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name": "Phone Invite Client",
		"phone_number": "(555) 867-5309",
	})
	if invRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 phone invite, got %d", invRec.Code)
	}

	// Client signs up with an email that doesn't match -> initially unlinked.
	clientCookie, _ := devLoginCookie(t, authSvc, "phoneclient@example.com", "Casey", "member")
	lat := 37.7749
	lng := -122.4194
	updRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/account", clientCookie, map[string]any{
		"address":               "123 Main St",
		"phone_number":          "+1-555-867-5309",
		"preferred_gym_name":    "Downtown YMCA",
		"preferred_gym_address": "500 Market St",
		"preferred_gym_lat":     lat,
		"preferred_gym_lng":     lng,
		"opt_out_email":         true,
		"opt_out_sms":           false,
		"chat_mirror_email":     true,
		"chat_mirror_sms":       true,
	})
	if updRec.Code != http.StatusOK {
		t.Fatalf("expected 200 account update, got %d: %s", updRec.Code, updRec.Body.String())
	}
	var updResp struct {
		Account      Profile `json:"account"`
		AutoAssigned bool    `json:"auto_assigned"`
	}
	_ = json.Unmarshal(updRec.Body.Bytes(), &updResp)
	if !updResp.AutoAssigned || updResp.Account.Unlinked || updResp.Account.TrainerID != trainerUser.ID {
		t.Fatalf("expected phone-number auto-assignment to trainer %q, got auto_assigned=%v unlinked=%v trainer_id=%q",
			trainerUser.ID, updResp.AutoAssigned, updResp.Account.Unlinked, updResp.Account.TrainerID)
	}
	if updResp.Account.Address != "123 Main St" || !updResp.Account.OptOutEmail || !updResp.Account.ChatMirrorSMS {
		t.Fatalf("account fields not persisted: %+v", updResp.Account)
	}
	if updResp.Account.PreferredGymLat == nil || *updResp.Account.PreferredGymLat != lat {
		t.Fatalf("preferred_gym_lat not persisted: %+v", updResp.Account.PreferredGymLat)
	}

	// Verify login history endpoint returns at least 1 login entry.
	logRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/account/logins", clientCookie, nil)
	if logRec.Code != http.StatusOK {
		t.Fatalf("expected 200 logins, got %d", logRec.Code)
	}
	var logResp struct {
		Logins []LoginHistoryEntry `json:"logins"`
	}
	_ = json.Unmarshal(logRec.Body.Bytes(), &logResp)
	if len(logResp.Logins) == 0 {
		t.Fatal("expected at least 1 login history entry")
	}
}
