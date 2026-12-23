package domain

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestAdminRoleProvisioningAndRBACCapabilities(t *testing.T) {
	t.Setenv("FITNESS_ADMIN_EMAILS", "owner.admin@example.com")
	mux, _, _, _, authSvc := newTestStack(t)

	// 1. Bootstrap admin via FITNESS_ADMIN_EMAILS (even if auth user role is member).
	adminCookie, adminUser := devLoginCookie(t, authSvc, "owner.admin@example.com", "Platform Admin", "member")
	rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin summary failed (%d): %s", rec.Code, rec.Body.String())
	}
	var sumResp struct {
		Profile         Profile  `json:"profile"`
		Capabilities    []string `json:"capabilities"`
		CanPreviewRoles bool     `json:"can_preview_roles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sumResp); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if sumResp.Profile.Role != RoleAdmin || !sumResp.CanPreviewRoles {
		t.Fatalf("expected env-bootstrapped role=admin with can_preview_roles=true, got role=%q preview=%v",
			sumResp.Profile.Role, sumResp.CanPreviewRoles)
	}

	// 2. Admin provisions a Trainer account and a Client account assigned to that Trainer, plus a Support account.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/admin/accounts", adminCookie, map[string]any{
		"display_name": "Coach Taylor",
		"email":        "coach.taylor@example.com",
		"role":         "trainer",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("admin create trainer failed (%d): %s", rec.Code, rec.Body.String())
	}
	var createTr struct {
		Account Profile `json:"account"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createTr); err != nil {
		t.Fatalf("decode trainer account: %v", err)
	}
	trainerPreID := createTr.Account.UserID

	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/admin/accounts", adminCookie, map[string]any{
		"display_name": "Client Morgan",
		"email":        "client.morgan@example.com",
		"role":         "client",
		"trainer_id":   trainerPreID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("admin create client failed (%d): %s", rec.Code, rec.Body.String())
	}

	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/admin/accounts", adminCookie, map[string]any{
		"display_name": "Library Support",
		"email":        "support.lib@example.com",
		"role":         "support",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("admin create support failed (%d): %s", rec.Code, rec.Body.String())
	}

	// 3. Provisioned Trainer, Client, and Support sign in -> each automatically rekeys & preserves assigned role!
	trainerCookie, trainerUser := devLoginCookie(t, authSvc, "coach.taylor@example.com", "Coach Taylor", "member")
	clientCookie, clientUser := devLoginCookie(t, authSvc, "client.morgan@example.com", "Client Morgan", "member")
	supportCookie, _ := devLoginCookie(t, authSvc, "support.lib@example.com", "Library Support", "member")

	// Trigger profile hydration for each user.
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
		want   string
	}{
		{"trainer", trainerCookie, RoleTrainer},
		{"client", clientCookie, RoleClient},
		{"support", supportCookie, RoleSupport},
	} {
		rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/account", tc.cookie, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s account failed (%d): %s", tc.name, rec.Code, rec.Body.String())
		}
		var acct struct {
			Account Profile `json:"account"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &acct); err != nil {
			t.Fatalf("decode %s account: %v", tc.name, err)
		}
		if acct.Account.Role != tc.want {
			t.Fatalf("%s expected role=%q, got %q", tc.name, tc.want, acct.Account.Role)
		}
	}

	// 4. Admin can access Admin overview and sees both Trainer and Client directories.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/admin/overview", adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin overview failed (%d): %s", rec.Code, rec.Body.String())
	}
	var overview struct {
		Admins       []AdminTrainerSummary `json:"admins"`
		Trainers     []AdminTrainerSummary `json:"trainers"`
		Clients      []AdminClientSummary  `json:"clients"`
		SupportUsers []AdminTrainerSummary `json:"support_users"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &overview); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if len(overview.Trainers) < 1 || len(overview.Clients) < 1 || len(overview.SupportUsers) < 1 {
		t.Fatalf("expected populated admin overview, got trainers=%d clients=%d support=%d",
			len(overview.Trainers), len(overview.Clients), len(overview.SupportUsers))
	}

	// 5. NEGATIVE AUTHZ: Trainer, Client, and Support receive 403 on ALL Admin endpoints.
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"trainer", trainerCookie},
		{"client", clientCookie},
		{"support", supportCookie},
	} {
		rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/admin/overview", tc.cookie, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s GET /api/fitness/admin/overview expected 403, got %d", tc.name, rec.Code)
		}
		rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/admin/accounts", tc.cookie, map[string]any{
			"display_name": "Unauthorized",
			"email":        "unauth@example.com",
			"role":         "client",
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s POST /api/fitness/admin/accounts expected 403, got %d", tc.name, rec.Code)
		}
	}

	// 6. Admin reassigns Client Morgan to Admin -> Admin now exercises full Trainer capabilities (notes + in-person mode).
	rec = doAuthRequest(t, mux, http.MethodPatch, "/api/fitness/admin/accounts/"+clientUser.ID, adminCookie, map[string]any{
		"trainer_id": adminUser.ID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin reassign client failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Admin creates a trainer-only note for Client Morgan.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/"+clientUser.ID+"/notes", adminCookie, map[string]any{
		"body":   "Admin coaching note: prefers morning workouts.",
		"pinned": true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("admin create trainer-only note expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// Client remains blocked (403) from trainer-only notes.
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+clientUser.ID+"/notes", clientCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("client GET trainer notes expected 403, got %d", rec.Code)
	}

	// 7. FUTURE-READY SUPPORT ROLE CHECK:
	// Support has YES access to built workout library & equipment catalog, and NO access to client data!
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/workouts", supportCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("support GET /api/fitness/workouts expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", supportCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("support GET /api/fitness/equipment expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var equipResp struct {
		Equipment   []EquipmentItem        `json:"equipment"`
		Catalog     []EquipmentCatalogView `json:"catalog"`
		Submissions []any                  `json:"submissions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &equipResp); err != nil {
		t.Fatalf("decode support equipment: %v", err)
	}
	if len(equipResp.Catalog) == 0 || len(equipResp.Equipment) != 0 || len(equipResp.Submissions) != 0 {
		t.Fatalf("support should see global equipment catalog only with zero client items, got catalog=%d equip=%d subs=%d",
			len(equipResp.Catalog), len(equipResp.Equipment), len(equipResp.Submissions))
	}
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+clientUser.ID+"/notes", supportCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("support GET client notes expected 403, got %d", rec.Code)
	}
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/schedule?client_id="+clientUser.ID, supportCookie, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("support GET client schedule expected 403, got %d", rec.Code)
	}
	// Verify trainer still has normal coaching access after reassigning back to trainer.
	rec = doAuthRequest(t, mux, http.MethodPatch, "/api/fitness/admin/accounts/"+clientUser.ID, adminCookie, map[string]any{
		"trainer_id": trainerUser.ID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin reassign back to trainer failed (%d): %s", rec.Code, rec.Body.String())
	}
	rec = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+clientUser.ID+"/notes", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("assigned trainer GET notes expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}
