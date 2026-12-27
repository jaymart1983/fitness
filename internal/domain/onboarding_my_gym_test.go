package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/security"
)

func TestMigration0016OnboardingAndGymMediaHygiene(t *testing.T) {
	path := filepath.Join("..", "..", "db", "migrations", "0016_client_onboarding_and_gym_media.sql")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read 0016 migration: %v", err)
	}
	sql := string(raw)
	for _, want := range []string{
		"ADD COLUMN IF NOT EXISTS health_concerns TEXT NOT NULL DEFAULT ''",
		"ADD COLUMN IF NOT EXISTS health_disclaimer_accepted_at TIMESTAMPTZ",
		"ADD COLUMN IF NOT EXISTS gym_type TEXT NOT NULL DEFAULT ''",
		"ADD COLUMN IF NOT EXISTS gym_notes TEXT NOT NULL DEFAULT ''",
		"ADD COLUMN IF NOT EXISTS gym_media_json JSONB NOT NULL DEFAULT '[]'::jsonb",
		"ADD COLUMN IF NOT EXISTS onboarding_completed_at TIMESTAMPTZ",
		"COMMENT ON COLUMN fitness.profiles.health_concerns",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;",
		"GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("0016 migration missing expected clause %q", want)
		}
	}
	for _, line := range strings.Split(sql, "\n") {
		trimmed := strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.Contains(trimmed, "schema auth") || strings.Contains(trimmed, "auth.") {
			t.Fatalf("0016 migration must never touch or grant on auth schema (line: %s)", line)
		}
	}
}

// TestClientOnboardingHealthRBACAndPreMatchIntake verifies in unit/CI mode:
//   - Mandatory health privacy disclaimer enforcement before saving health_concerns.
//   - 4-step onboarding checklist progress (profile, goals, health disclaimer, My Gym / equipment / media).
//   - Strict RBAC for health_concerns: visible ONLY to the client, their assigned trainer, and admin;
//     strictly DENIED to support role, other clients, and unassigned trainers!
//   - Pre-match intake chat works when trainer_id == '' (unlinked), visible to Admins & Coaches,
//     and seamlessly transfers to the claiming trainer on match!
func TestClientOnboardingHealthRBACAndPreMatchIntake(t *testing.T) {
	mux, svc, _, _, authSvc := newTestStack(t)

	adminCookie, adminUser := devLoginCookie(t, authSvc, "admin@example.com", "Admin Boss", "admin")
	trainerACookie, trainerAUser := devLoginCookie(t, authSvc, "trainera@example.com", "Coach Alpha", "member")
	trainerBCookie, trainerBUser := devLoginCookie(t, authSvc, "trainerb@example.com", "Coach Beta", "member")
	supportCookie, supportUser := devLoginCookie(t, authSvc, "support@example.com", "Library Support", "member")
	client1Cookie, client1User := devLoginCookie(t, authSvc, "client1@example.com", "Casey Client", "member")
	client2Cookie, _ := devLoginCookie(t, authSvc, "client2@example.com", "Other Client", "member")

	// Hydrate & assign roles via admin.
	doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", adminCookie, nil)
	doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", trainerACookie, nil)
	doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", trainerBCookie, nil)
	doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", supportCookie, nil)
	doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", client1Cookie, nil)
	doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", client2Cookie, nil)

	doAuthRequest(t, mux, http.MethodPatch, "/api/fitness/admin/accounts/"+trainerAUser.ID, adminCookie, map[string]any{"role": RoleTrainer})
	doAuthRequest(t, mux, http.MethodPatch, "/api/fitness/admin/accounts/"+trainerBUser.ID, adminCookie, map[string]any{"role": RoleTrainer})
	doAuthRequest(t, mux, http.MethodPatch, "/api/fitness/admin/accounts/"+supportUser.ID, adminCookie, map[string]any{"role": RoleSupport})
	_ = adminUser

	// 1. Unlinked client summary has assigned_trainer == nil and 0/4 onboarding progress.
	sumRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", client1Cookie, nil)
	if sumRec.Code != http.StatusOK {
		t.Fatalf("summary failed: %d", sumRec.Code)
	}
	var sumBody struct {
		AssignedTrainer *AssignedTrainerSummary `json:"assigned_trainer"`
		Onboarding      *OnboardingStatus       `json:"onboarding"`
	}
	_ = json.Unmarshal(sumRec.Body.Bytes(), &sumBody)
	if sumBody.AssignedTrainer != nil {
		t.Fatalf("expected nil assigned_trainer for unlinked client, got %+v", sumBody.AssignedTrainer)
	}
	if sumBody.Onboarding == nil || sumBody.Onboarding.TotalCount != 4 || sumBody.Onboarding.CompletedCount != 0 {
		t.Fatalf("expected 0/4 onboarding initially, got %+v", sumBody.Onboarding)
	}
	if !strings.Contains(sumBody.Onboarding.HealthDisclaimerText, "not HIPAA-certified") {
		t.Fatalf("expected non-HIPAA disclaimer text, got %q", sumBody.Onboarding.HealthDisclaimerText)
	}

	// 2. Saving health_concerns WITHOUT accepting disclaimer MUST be rejected (400).
	noAckRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/onboarding", client1Cookie, map[string]any{
		"health_concerns": "Prior ACL reconstruction in 2022",
	})
	if noAckRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when saving health_concerns without disclaimer acceptance, got %d", noAckRec.Code)
	}

	// 3. Complete all 4 onboarding steps (Profile, Goals, Health+Disclaimer, My Gym + media + equipment).
	lat, lng := 40.7128, -74.0060
	onbRec := doAuthRequest(t, mux, http.MethodPut, "/api/fitness/onboarding", client1Cookie, map[string]any{
		"display_name":             "Casey Client",
		"phone_number":             "+15553334444",
		"address":                  "123 Main St",
		"goals":                    "Build strength for a fall half-marathon and improve core stability.",
		"health_concerns":          "Prior left knee ACL recovery; avoid deep loaded plyometrics.",
		"accept_health_disclaimer": true,
		"gym_type":                 "home",
		"preferred_gym_name":       "Garage Strength Studio",
		"preferred_gym_address":    "123 Main St Garage",
		"preferred_gym_lat":        lat,
		"preferred_gym_lng":        lng,
		"gym_notes":                "Power rack, adjustable dumbbells, rubber stall mats.",
		"gym_media": []map[string]any{
			{"asset_id": "asset-gym-photo-1", "kind": "image", "caption": "Main rack wall"},
			{"asset_id": "asset-gym-video-1", "kind": "video", "caption": "360 garage walkthrough"},
		},
	})
	if onbRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/fitness/onboarding failed: %d (%s)", onbRec.Code, onbRec.Body.String())
	}
	var onbResp struct {
		Profile    Profile          `json:"profile"`
		Onboarding OnboardingStatus `json:"onboarding"`
	}
	_ = json.Unmarshal(onbRec.Body.Bytes(), &onbResp)
	if onbResp.Onboarding.CompletedCount != 4 || onbResp.Onboarding.CompletedAt == nil {
		t.Fatalf("expected 4/4 onboarding complete with timestamp, got %+v", onbResp.Onboarding)
	}
	if len(onbResp.Profile.GymMedia) != 2 || onbResp.Profile.GymType != "home" {
		t.Fatalf("expected 2 gym_media items and gym_type=home, got %+v", onbResp.Profile)
	}

	// Client picks a global catalog item AND adds a custom equipment item to My Gym!
	addCatEq := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/my-gym/equipment", client1Cookie, map[string]any{
		"catalog_id": "eqcat-dumbbells",
	})
	if addCatEq.Code != http.StatusCreated {
		t.Fatalf("POST /api/fitness/my-gym/equipment (catalog) failed: %d (%s)", addCatEq.Code, addCatEq.Body.String())
	}
	addCustomEq := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/my-gym/equipment", client1Cookie, map[string]any{
		"name":     "Landmine Attachment",
		"category": "Accessories",
		"details":  "Post-style landmine in rack corner",
	})
	if addCustomEq.Code != http.StatusCreated {
		t.Fatalf("POST /api/fitness/my-gym/equipment (custom) failed: %d (%s)", addCustomEq.Code, addCustomEq.Body.String())
	}

	// 4. Pre-Match Intake Chat (client1 is still unlinked, trainer_id == '')!
	intakeSend := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/messages/send", client1Cookie, map[string]any{
		"channel": "chat",
		"body":    "Hi! I just finished my gym setup and am ready to be matched with a trainer.",
	})
	if intakeSend.Code != http.StatusCreated {
		t.Fatalf("unlinked client pre-match intake chat failed: %d (%s)", intakeSend.Code, intakeSend.Body.String())
	}
	// Admin sees the pre-match intake thread in aggregate inbox AND can reply!
	adminMsgsRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/messages?scope=all", adminCookie, nil)
	if adminMsgsRec.Code != http.StatusOK || !strings.Contains(adminMsgsRec.Body.String(), "ready to be matched") {
		t.Fatalf("expected admin to see pre-match intake chat, got %d %s", adminMsgsRec.Code, adminMsgsRec.Body.String())
	}
	adminReply := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/messages/send", adminCookie, map[string]any{
		"channel":   "chat",
		"client_id": client1User.ID,
		"body":      "Welcome Casey! Matching you with Coach Alpha today.",
	})
	if adminReply.Code != http.StatusCreated {
		t.Fatalf("admin pre-match intake reply failed: %d (%s)", adminReply.Code, adminReply.Body.String())
	}

	// 5. STRICT HEALTH CONCERNS RBAC BEFORE MATCH:
	//   - Support role -> 403 on /api/fitness/clients/{id}/onboarding AND /api/fitness/profiles!
	if rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+client1User.ID+"/onboarding", supportCookie, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("support role MUST get 403 on client onboarding, got %d", rec.Code)
	}
	if rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/profiles", supportCookie, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("support role MUST get 403 on /api/fitness/profiles, got %d", rec.Code)
	}
	//   - Another client -> 403 on client1 onboarding, and NEVER sees client1 in /api/fitness/profiles!
	if rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+client1User.ID+"/onboarding", client2Cookie, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("other client MUST get 403 on client1 onboarding, got %d", rec.Code)
	}
	otherProfs := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/profiles", client2Cookie, nil)
	if strings.Contains(otherProfs.Body.String(), "ACL recovery") {
		t.Fatalf("other client MUST NEVER see client1 health_concerns in /api/fitness/profiles")
	}
	//   - Unassigned trainer (Coach Beta) reviewing unlinked client sees Goals & Gym, NEVER health_concerns!
	trBUnlinked := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+client1User.ID+"/onboarding", trainerBCookie, nil)
	if trBUnlinked.Code != http.StatusOK {
		t.Fatalf("unassigned trainer reviewing unlinked client onboarding got %d", trBUnlinked.Code)
	}
	if strings.Contains(trBUnlinked.Body.String(), "ACL recovery") {
		t.Fatalf("unassigned trainer MUST NEVER see health_concerns of unlinked client!")
	}
	trBList := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients", trainerBCookie, nil)
	if strings.Contains(trBList.Body.String(), "ACL recovery") {
		t.Fatalf("unassigned trainer MUST NEVER see health_concerns in /api/fitness/clients!")
	}
	//   - Admin CAN view unlinked client's health_concerns!
	adminView := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+client1User.ID+"/onboarding", adminCookie, nil)
	if adminView.Code != http.StatusOK || !strings.Contains(adminView.Body.String(), "ACL recovery") {
		t.Fatalf("admin MUST see health_concerns, got %d %s", adminView.Code, adminView.Body.String())
	}

	// 6. Coach Alpha claims client1 -> pre-match intake chat transfers seamlessly,
	//    assigned_trainer populates for client1, Coach Alpha NOW sees health_concerns,
	//    and unassigned Coach Beta is STILL strictly denied (403)!
	claimRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/"+client1User.ID+"/claim", trainerACookie, nil)
	if claimRec.Code != http.StatusOK {
		t.Fatalf("claim client failed: %d (%s)", claimRec.Code, claimRec.Body.String())
	}

	// Client1 summary now shows assigned_trainer = Coach Alpha!
	matchedSum := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", client1Cookie, nil)
	var matchedBody struct {
		AssignedTrainer *AssignedTrainerSummary `json:"assigned_trainer"`
	}
	_ = json.Unmarshal(matchedSum.Body.Bytes(), &matchedBody)
	if matchedBody.AssignedTrainer == nil || matchedBody.AssignedTrainer.UserID != trainerAUser.ID || matchedBody.AssignedTrainer.DisplayName != "Coach Alpha" {
		t.Fatalf("expected assigned_trainer=Coach Alpha, got %+v", matchedBody.AssignedTrainer)
	}

	// Coach Alpha now sees health_concerns AND the full pre-match intake conversation!
	trAView := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+client1User.ID+"/onboarding", trainerACookie, nil)
	if trAView.Code != http.StatusOK || !strings.Contains(trAView.Body.String(), "ACL recovery") {
		t.Fatalf("assigned trainer MUST see health_concerns, got %d %s", trAView.Code, trAView.Body.String())
	}
	trAMsgs := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/messages?scope=client:"+client1User.ID, trainerACookie, nil)
	if trAMsgs.Code != http.StatusOK || !strings.Contains(trAMsgs.Body.String(), "ready to be matched") || !strings.Contains(trAMsgs.Body.String(), "Matching you with Coach Alpha") {
		t.Fatalf("assigned trainer MUST see transferred pre-match intake chat, got %d %s", trAMsgs.Code, trAMsgs.Body.String())
	}

	// Unassigned Coach Beta is NOW strictly denied (403) on client1 onboarding and stripped in /api/fitness/profiles!
	if rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients/"+client1User.ID+"/onboarding", trainerBCookie, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("unassigned trainer MUST get 403 on matched client onboarding, got %d", rec.Code)
	}
	trBProfs := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/profiles", trainerBCookie, nil)
	if strings.Contains(trBProfs.Body.String(), "ACL recovery") {
		t.Fatalf("unassigned trainer MUST NEVER see matched client health_concerns in /api/fitness/profiles")
	}
	_ = svc
}

// TestClientOnboardingPostgresRestartPersistence runs against real Postgres 16 (migrations 0001..0016,
// least-privilege fitness_app role, -race):
//   - Persists onboarding checklist (profile, goals, health_concerns + disclaimer acceptance, My Gym details + media + client equipment).
//   - Persists pre-match intake chat and seamless transfer on trainer claim.
//   - Verifies strict RBAC denying support & other clients from reading health_concerns.
//   - Verifies 100% survival across a simulated container restart (brand-new domain.Service on same pool).
func TestClientOnboardingPostgresRestartPersistence(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("FITNESS_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("FITNESS_TEST_DATABASE_URL not set; skipping real Postgres onboarding restart test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open test postgres pool: %v", err)
	}
	defer pool.Close()

	for _, stmt := range []string{
		"DELETE FROM fitness.session_workout_logs",
		"DELETE FROM fitness.scheduled_sessions",
		"DELETE FROM fitness.program_history_events",
		"DELETE FROM fitness.program_recurring_schedules",
		"DELETE FROM fitness.program_workout_groups",
		"DELETE FROM fitness.program_entries",
		"DELETE FROM fitness.programs",
		"DELETE FROM fitness.messages",
		"DELETE FROM fitness.message_threads",
		"DELETE FROM fitness.scheduled_messages",
		"DELETE FROM fitness.equipment_intake_queue",
		"DELETE FROM fitness.client_equipment",
		"DELETE FROM fitness.equipment_catalog",
		"DELETE FROM fitness.workout_assignments",
		"DELETE FROM fitness.workouts",
		"DELETE FROM fitness.client_group_members",
		"DELETE FROM fitness.client_groups",
		"DELETE FROM fitness.trainer_client_notes",
		"DELETE FROM fitness.login_history",
		"DELETE FROM fitness.form_checks",
		"DELETE FROM fitness.reminders",
		"DELETE FROM fitness.profiles",
		"DELETE FROM auth.email_verification_tokens",
		"DELETE FROM auth.oidc_transactions",
		"DELETE FROM auth.sessions",
		"DELETE FROM auth.users",
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("cleanup %q: %v", stmt, err)
		}
	}

	adminID := newUUIDv4()
	trainerID := newUUIDv4()
	supportID := newUUIDv4()
	clientID := newUUIDv4()
	otherClientID := newUUIDv4()

	for _, u := range []struct{ id, email, name, role string }{
		{adminID, "admin-onb@test.example", "Admin Matcher", "admin"},
		{trainerID, "trainer-onb@test.example", "Coach Jordan", "member"},
		{supportID, "support-onb@test.example", "Support Tech", "member"},
		{clientID, "client-onb@test.example", "Alex Newbie", "member"},
		{otherClientID, "other-onb@test.example", "Pat Other", "member"},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO auth.users (id, google_sub, email, display_name, role, active)
			VALUES ($1::uuid, $2, $3, $4, $5, TRUE)
		`, u.id, "sub-"+u.id, u.email, u.name, u.role); err != nil {
			t.Fatalf("seed auth.users (%s): %v", u.email, err)
		}
	}

	buildApp := func() (*http.ServeMux, *config.Config, *auth.PostgresStore) {
		cfg, err := config.Load(func(k string) (string, bool) {
			m := map[string]string{
				"APP_SLUG":          "fitness",
				"APP_NAME":          "Fitness",
				"APP_PUBLIC_ORIGIN": "http://127.0.0.1:8080",
				"APP_SESSION_KEY":   strings.Repeat("o", 32),
				"AUTH_DEV_LOGIN":    "1",
				"AUTH_DEFAULT_ROLE": "member",
			}
			v, ok := m[k]
			return v, ok
		})
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		store := auth.NewPostgresStore(pool)
		authSvc := auth.NewService(cfg, store, nil)
		mux := http.NewServeMux()
		Register(mux, Dependencies{
			Config: cfg,
			DB:     pool,
			Auth:   authSvc,
		})
		return mux, cfg, store
	}

	makeSession := func(cfg *config.Config, store *auth.PostgresStore, userID string) *http.Cookie {
		rawToken, err := security.RandomToken("", 32)
		if err != nil {
			t.Fatalf("RandomToken: %v", err)
		}
		if err := store.CreateSession(ctx, &auth.Session{
			UserID:    userID,
			TokenHash: security.HashToken(cfg.SessionKey, rawToken),
			UserAgent: "onboarding-pg-test",
			ExpiresAt: time.Now().UTC().Add(time.Hour),
		}); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		return &http.Cookie{Name: cfg.SessionCookieName(), Value: rawToken, Path: "/"}
	}

	doReq := func(mux http.Handler, cookie *http.Cookie, method, path string, body any, wantStatus int) []byte {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("%s %s: got %d, want %d; body=%s", method, path, rec.Code, wantStatus, rec.Body.String())
		}
		return rec.Body.Bytes()
	}

	// ==================== INSTANCE #1 ====================
	mux1, cfg1, store1 := buildApp()
	adminCookie := makeSession(cfg1, store1, adminID)
	trainerCookie := makeSession(cfg1, store1, trainerID)
	supportCookie := makeSession(cfg1, store1, supportID)
	clientCookie := makeSession(cfg1, store1, clientID)
	otherCookie := makeSession(cfg1, store1, otherClientID)

	// Set trainer & support roles via Admin.
	doReq(mux1, adminCookie, http.MethodPatch, "/api/fitness/admin/accounts/"+trainerID, map[string]any{"role": RoleTrainer}, http.StatusOK)
	doReq(mux1, adminCookie, http.MethodPatch, "/api/fitness/admin/accounts/"+supportID, map[string]any{"role": RoleSupport}, http.StatusOK)

	// Client completes onboarding checklist + My Gym + gym photos/videos + custom equipment + pre-match intake chat.
	doReq(mux1, clientCookie, http.MethodPut, "/api/fitness/onboarding", map[string]any{
		"display_name":             "Alex Newbie",
		"phone_number":             "+15557778888",
		"address":                  "500 Oak Ave",
		"goals":                    "Lose 15 lb and build upper body strength.",
		"health_concerns":          "Mild rotator cuff impingement on right shoulder.",
		"accept_health_disclaimer": true,
		"gym_type":                 "commercial",
		"preferred_gym_name":       "Downtown Athletic Club",
		"preferred_gym_address":    "900 Center Blvd",
		"gym_notes":                "Has full cable stack and turf sled.",
		"gym_media": []map[string]any{
			{"asset_id": "gym-img-01", "kind": "image", "caption": "Free weights area"},
			{"asset_id": "gym-vid-01", "kind": "video", "caption": "Cable machine walkthrough"},
		},
	}, http.StatusOK)

	doReq(mux1, clientCookie, http.MethodPost, "/api/fitness/my-gym/equipment", map[string]any{
		"name":     "Assault Bike",
		"category": "Cardio",
		"details":  "Main conditioning floor",
	}, http.StatusCreated)

	doReq(mux1, clientCookie, http.MethodPost, "/api/fitness/messages/send", map[string]any{
		"channel": "chat",
		"body":    "Excited to start! Looking for morning sessions.",
	}, http.StatusCreated)

	// Admin replies in pre-match intake chat.
	doReq(mux1, adminCookie, http.MethodPost, "/api/fitness/messages/send", map[string]any{
		"channel":   "chat",
		"client_id": clientID,
		"body":      "Got it Alex — Coach Jordan has 7am slots open!",
	}, http.StatusCreated)

	// Verify strict RBAC before restart: support & other client denied (403).
	doReq(mux1, supportCookie, http.MethodGet, "/api/fitness/clients/"+clientID+"/onboarding", nil, http.StatusForbidden)
	doReq(mux1, otherCookie, http.MethodGet, "/api/fitness/clients/"+clientID+"/onboarding", nil, http.StatusForbidden)

	// Coach Jordan claims Alex -> intake chat transfers cleanly.
	doReq(mux1, trainerCookie, http.MethodPost, "/api/fitness/clients/"+clientID+"/claim", nil, http.StatusOK)

	// ==================== INSTANCE #2 (SIMULATED RESTART) ====================
	mux2, _, _ := buildApp()

	// 1. Client onboarding, health_concerns, gym_type, gym_notes, gym_media, assigned_trainer ALL survived restart!
	onbBytes := doReq(mux2, clientCookie, http.MethodGet, "/api/fitness/onboarding", nil, http.StatusOK)
	var onb2 struct {
		Profile         Profile                 `json:"profile"`
		AssignedTrainer *AssignedTrainerSummary `json:"assigned_trainer"`
		Onboarding      OnboardingStatus        `json:"onboarding"`
		Equipment       []EquipmentItem         `json:"equipment"`
	}
	if err := json.Unmarshal(onbBytes, &onb2); err != nil {
		t.Fatalf("decode onboarding after restart: %v", err)
	}
	if onb2.Onboarding.CompletedCount != 4 || onb2.Onboarding.CompletedAt == nil {
		t.Fatalf("after restart: expected 4/4 onboarding complete, got %+v", onb2.Onboarding)
	}
	if onb2.Profile.HealthConcerns != "Mild rotator cuff impingement on right shoulder." || onb2.Profile.HealthDisclaimerAcceptedAt == nil {
		t.Fatalf("after restart: health_concerns / disclaimer not persisted: %+v", onb2.Profile)
	}
	if onb2.Profile.GymType != "commercial" || onb2.Profile.GymNotes != "Has full cable stack and turf sled." || len(onb2.Profile.GymMedia) != 2 {
		t.Fatalf("after restart: My Gym details/media not persisted: %+v", onb2.Profile)
	}
	if len(onb2.Equipment) != 1 || onb2.Equipment[0].Name != "Assault Bike" {
		t.Fatalf("after restart: My Gym equipment not persisted: %+v", onb2.Equipment)
	}
	if onb2.AssignedTrainer == nil || onb2.AssignedTrainer.UserID != trainerID {
		t.Fatalf("after restart: expected assigned_trainer=%s, got %+v", trainerID, onb2.AssignedTrainer)
	}

	// 2. Transferred pre-match intake chat survived restart and is visible to Coach Jordan!
	trMsgs := doReq(mux2, trainerCookie, http.MethodGet, "/api/fitness/messages?scope=client:"+clientID, nil, http.StatusOK)
	if !strings.Contains(string(trMsgs), "Looking for morning sessions") || !strings.Contains(string(trMsgs), "7am slots open") {
		t.Fatalf("after restart: transferred pre-match intake chat missing: %s", string(trMsgs))
	}

	// 3. Assigned trainer & Admin can view health_concerns after restart; support & other client strictly denied (403)!
	trOnb := doReq(mux2, trainerCookie, http.MethodGet, "/api/fitness/clients/"+clientID+"/onboarding", nil, http.StatusOK)
	if !strings.Contains(string(trOnb), "rotator cuff") {
		t.Fatalf("after restart: assigned trainer should see health_concerns, got %s", string(trOnb))
	}
	doReq(mux2, supportCookie, http.MethodGet, "/api/fitness/clients/"+clientID+"/onboarding", nil, http.StatusForbidden)
	doReq(mux2, otherCookie, http.MethodGet, "/api/fitness/clients/"+clientID+"/onboarding", nil, http.StatusForbidden)
}
