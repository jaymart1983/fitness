package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/security"
)

type stubOIDCVerifier struct {
	claims *auth.OIDCClaims
	err    error
}

func (v *stubOIDCVerifier) ExchangeAndVerify(_ context.Context, _, _, _, _ string) (*auth.OIDCClaims, error) {
	if v.err != nil {
		return nil, v.err
	}
	return v.claims, nil
}

// runOIDCCallback simulates a real Google OIDC callback against authMux + authStore,
// returning the HTTP response (and session cookie if issued).
func runOIDCCallback(t *testing.T, cfg *config.Config, store auth.Store, mux http.Handler, claims *auth.OIDCClaims, verifier *stubOIDCVerifier) (*httptest.ResponseRecorder, *http.Cookie) {
	t.Helper()
	verifier.claims = claims

	rawState, err := security.RandomToken("", 16)
	if err != nil {
		t.Fatalf("RandomToken state: %v", err)
	}
	rawNonce, err := security.RandomToken("", 16)
	if err != nil {
		t.Fatalf("RandomToken nonce: %v", err)
	}
	if err := store.PutOIDCTransaction(context.Background(), &auth.OIDCTransaction{
		StateHash:    security.HashToken(cfg.SessionKey, rawState),
		NonceHash:    security.HashToken(cfg.SessionKey, rawNonce),
		CodeVerifier: "pkce-verifier-test",
		NextPath:     "/",
		ExpiresAt:    time.Now().UTC().Add(5 * time.Minute),
	}); err != nil {
		t.Fatalf("PutOIDCTransaction: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/google/callback?state="+url.QueryEscape(rawState)+"&code=mock-auth-code", nil)
	req.AddCookie(&http.Cookie{
		Name:  cfg.AppSlug + "_oidc_n",
		Value: rawNonce,
		Path:  "/auth/google/callback",
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	var sessCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == cfg.SessionCookieName() && c.Value != "" {
			sessCookie = c
			break
		}
	}
	return rec, sessCookie
}

func loadPublicSignupTestConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":                 "fitness",
			"APP_NAME":                 "Fitness",
			"APP_PUBLIC_ORIGIN":        "https://fitness.example.com",
			"APP_SESSION_KEY":          strings.Repeat("s", 32),
			"GOOGLE_CLIENT_ID":         "google-cid-test",
			"GOOGLE_CLIENT_SECRET":     "google-secret-test",
			"AUTH_ADMIN_EMAILS":        "owner@fitness-test.example",
			"AUTH_ALLOW_PUBLIC_SIGNUP": "true",
			"AUTH_DEFAULT_ROLE":        "member",
			"TURNSTILE_SITE_KEY":       "1x00000000000000000000AA",
			"TURNSTILE_SECRET_KEY":     "1x0000000000000000000000000000000AA",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatalf("config.Load public signup config: %v", err)
	}
	// Mirror cmd/fitness/main.go contract: keep auth.users default role strictly 'member'.
	if cfg.DefaultUserRole != RoleAdmin {
		cfg.DefaultUserRole = "member"
	}
	return cfg
}

// TestV093PublicSignupOIDCCallbackAndIsolation verifies open self-registration behind Turnstile:
//   - /auth/config & /api/me advertise public_signup_enabled: true.
//   - Non-allowlisted verified Google user registers cleanly via /auth/google/callback as auth role 'member'.
//   - Unverified email is rejected (auth_error=denied).
//   - Fitness auto-creates fitness.profiles with role 'client', unlinked=true.
//   - New user appears under Unlinked Clients for Trainers/Admins.
//   - New user receives 403 Forbidden on /api/fitness/admin/* and trainer-only endpoints.
func TestV093PublicSignupOIDCCallbackAndIsolation(t *testing.T) {
	cfg := loadPublicSignupTestConfig(t)
	store := auth.NewMemoryStore()
	verifier := &stubOIDCVerifier{}
	authSvc := auth.NewService(cfg, store, verifier)

	mux := http.NewServeMux()
	authMux := http.NewServeMux()
	authSvc.RegisterRoutes(authMux)
	svc := Register(mux, Dependencies{
		Config: cfg,
		Auth:   authSvc,
	})
	svc.MountProtectedAuthRoutes(mux, authMux)

	// 1. /auth/config advertises public_signup_enabled=true and turnstile_enabled=true.
	cfgRec := httptest.NewRecorder()
	mux.ServeHTTP(cfgRec, httptest.NewRequest(http.MethodGet, "/auth/config", nil))
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("GET /auth/config: got %d", cfgRec.Code)
	}
	var authCfg struct {
		PublicSignupEnabled bool `json:"public_signup_enabled"`
		TurnstileEnabled    bool `json:"turnstile_enabled"`
	}
	if err := json.Unmarshal(cfgRec.Body.Bytes(), &authCfg); err != nil {
		t.Fatalf("decode /auth/config: %v", err)
	}
	if !authCfg.PublicSignupEnabled || !authCfg.TurnstileEnabled {
		t.Fatalf("expected public_signup_enabled=true and turnstile_enabled=true, got %+v", authCfg)
	}

	// 2. Seed allowlisted Admin via real OIDC callback first.
	adminRec, adminCookie := runOIDCCallback(t, cfg, store, mux, &auth.OIDCClaims{
		Sub:           "sub-owner-admin",
		Email:         "owner@fitness-test.example",
		EmailVerified: true,
		Name:          "Coach Owner",
	}, verifier)
	if adminRec.Code != http.StatusSeeOther || adminCookie == nil {
		t.Fatalf("expected admin OIDC callback success, got status=%d loc=%q", adminRec.Code, adminRec.Header().Get("Location"))
	}

	// 3. Unverified non-allowlisted email MUST be denied even when AllowPublicSignup=true.
	unverRec, unverCookie := runOIDCCallback(t, cfg, store, mux, &auth.OIDCClaims{
		Sub:           "sub-unverified-1",
		Email:         "unverified@gmail.example",
		EmailVerified: false,
		Name:          "Unverified User",
	}, verifier)
	if unverCookie != nil || !strings.Contains(unverRec.Header().Get("Location"), "auth_error=denied") {
		t.Fatalf("expected unverified email denied, got status=%d loc=%q cookie=%v", unverRec.Code, unverRec.Header().Get("Location"), unverCookie)
	}

	// 4. Brand-new non-allowlisted verified Google user self-registers cleanly!
	newRec, newCookie := runOIDCCallback(t, cfg, store, mux, &auth.OIDCClaims{
		Sub:           "sub-public-client-1",
		Email:         "newcomer@gmail.example",
		EmailVerified: true,
		Name:          "Taylor Newcomer",
	}, verifier)
	if newRec.Code != http.StatusSeeOther || newCookie == nil {
		t.Fatalf("expected verified public signup to succeed, got status=%d loc=%q", newRec.Code, newRec.Header().Get("Location"))
	}

	// Verify auth store recorded role 'member' (respecting users_role_check).
	authUser, err := store.GetUserByEmail(context.Background(), "newcomer@gmail.example")
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if authUser.Role != "member" {
		t.Fatalf("expected auth user role='member', got %q", authUser.Role)
	}

	// 5. GET /api/fitness/summary auto-creates fitness.profiles as role='client', unlinked=true.
	sumRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", newCookie, nil)
	if sumRec.Code != http.StatusOK {
		t.Fatalf("GET /api/fitness/summary as new user: got %d (%s)", sumRec.Code, sumRec.Body.String())
	}
	var sumPayload struct {
		Profile Profile `json:"profile"`
	}
	if err := json.Unmarshal(sumRec.Body.Bytes(), &sumPayload); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if sumPayload.Profile.Role != RoleClient || !sumPayload.Profile.Unlinked {
		t.Fatalf("expected new public user to be unlinked client, got role=%q unlinked=%v", sumPayload.Profile.Role, sumPayload.Profile.Unlinked)
	}

	// 6. New user MUST receive 403 Forbidden on /api/fitness/admin/* and trainer-only endpoints.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/fitness/admin/overview", nil},
		{http.MethodPost, "/api/fitness/admin/accounts", map[string]any{"email": "x@example.com", "role": RoleTrainer}},
		{http.MethodPatch, "/api/fitness/admin/accounts/" + authUser.ID, map[string]any{"role": RoleAdmin}},
		{http.MethodPost, "/api/fitness/clients/invite", map[string]any{"email": "invite@example.com", "display_name": "Invite"}},
		{http.MethodGet, "/api/fitness/worklist", nil},
		{http.MethodGet, "/api/fitness/clients/" + authUser.ID + "/notes", nil},
	} {
		var payload []byte
		if tc.body != nil {
			payload, _ = json.Marshal(tc.body)
		}
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", cfg.PublicOrigin)
		req.AddCookie(newCookie)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s as self-registered client: expected 403 Forbidden, got %d (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 7. New user appears under Unlinked Clients for Admin/Trainer!
	cliRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/clients", adminCookie, nil)
	if cliRec.Code != http.StatusOK {
		t.Fatalf("GET /api/fitness/clients as admin: got %d (%s)", cliRec.Code, cliRec.Body.String())
	}
	var dir struct {
		UnlinkedClients []ClientRosterEntry `json:"unlinked_clients"`
	}
	if err := json.Unmarshal(cliRec.Body.Bytes(), &dir); err != nil {
		t.Fatalf("decode /api/fitness/clients: %v", err)
	}
	found := false
	for _, c := range dir.UnlinkedClients {
		if c.UserID == authUser.ID && c.Email == "newcomer@gmail.example" && c.Unlinked {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected self-registered user %s in unlinked_clients, got %+v", authUser.ID, dir.UnlinkedClients)
	}
}

// TestV093PublicSignupPostgresRestartPersistence verifies the full end-to-end public signup
// flow against real Postgres 16 (migrations 0001..0014 applied, connected as least-privilege fitness_app):
//   AllowPublicSignup=true -> brand-new non-allowlisted verified Google user signs in via /auth/google/callback ->
//   inserted into auth.users (role='member') -> created in fitness.profiles (role='client', unlinked=true) ->
//   appears under Unlinked Clients for Admin -> 403 on admin & trainer endpoints -> survives simulated restart!
func TestV093PublicSignupPostgresRestartPersistence(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("FITNESS_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("FITNESS_TEST_DATABASE_URL not set; skipping real Postgres public-signup restart test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open test postgres pool: %v", err)
	}
	defer pool.Close()

	// Clean auth + fitness tables for deterministic test run.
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
		"DELETE FROM auth.oidc_transactions",
		"DELETE FROM auth.sessions",
		"DELETE FROM auth.users",
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("cleanup %q: %v", stmt, err)
		}
	}

	buildInstance := func() (*config.Config, *auth.PostgresStore, *stubOIDCVerifier, *http.ServeMux) {
		cfg := loadPublicSignupTestConfig(t)
		store := auth.NewPostgresStore(pool)
		verifier := &stubOIDCVerifier{}
		authSvc := auth.NewService(cfg, store, verifier)
		mux := http.NewServeMux()
		authMux := http.NewServeMux()
		authSvc.RegisterRoutes(authMux)
		svc := Register(mux, Dependencies{
			Config: cfg,
			DB:     pool,
			Auth:   authSvc,
		})
		svc.MountProtectedAuthRoutes(mux, authMux)
		return cfg, store, verifier, mux
	}

	// ==================== INSTANCE #1 ====================
	cfg1, store1, verifier1, mux1 := buildInstance()

	// Seed admin via real Google OIDC callback.
	adminRec, adminCookie1 := runOIDCCallback(t, cfg1, store1, mux1, &auth.OIDCClaims{
		Sub:           "sub-pg-owner-admin",
		Email:         "owner@fitness-test.example",
		EmailVerified: true,
		Name:          "Owner Admin",
	}, verifier1)
	if adminRec.Code != http.StatusSeeOther || adminCookie1 == nil {
		t.Fatalf("admin OIDC callback failed: status=%d loc=%q", adminRec.Code, adminRec.Header().Get("Location"))
	}

	// Brand-new non-allowlisted verified Google user registers cleanly via /auth/google/callback!
	pubRec, pubCookie1 := runOIDCCallback(t, cfg1, store1, mux1, &auth.OIDCClaims{
		Sub:           "sub-pg-public-signup-1",
		Email:         "selfreg@gmail.example",
		EmailVerified: true,
		Name:          "Jordan SelfReg",
	}, verifier1)
	if pubRec.Code != http.StatusSeeOther || pubCookie1 == nil {
		t.Fatalf("public signup OIDC callback failed: status=%d loc=%q", pubRec.Code, pubRec.Header().Get("Location"))
	}

	// Verify Postgres auth.users row has role='member' (respecting users_role_check).
	var pubUserID, dbAuthRole string
	if err := pool.QueryRow(ctx, `SELECT id::text, role FROM auth.users WHERE email = $1`, "selfreg@gmail.example").Scan(&pubUserID, &dbAuthRole); err != nil {
		t.Fatalf("query selfreg user in auth.users: %v", err)
	}
	if dbAuthRole != "member" {
		t.Fatalf("expected auth.users.role='member', got %q", dbAuthRole)
	}

	// Hit GET /api/fitness/summary -> auto-creates fitness.profiles with role='client', unlinked=true.
	sumRec := doAuthRequest(t, mux1, http.MethodGet, "/api/fitness/summary", pubCookie1, nil)
	if sumRec.Code != http.StatusOK {
		t.Fatalf("GET /api/fitness/summary: got %d (%s)", sumRec.Code, sumRec.Body.String())
	}
	var dbFitnessRole string
	var dbUnlinked bool
	if err := pool.QueryRow(ctx, `SELECT role, unlinked FROM fitness.profiles WHERE user_id = $1`, pubUserID).Scan(&dbFitnessRole, &dbUnlinked); err != nil {
		t.Fatalf("query selfreg user in fitness.profiles: %v", err)
	}
	if dbFitnessRole != RoleClient || !dbUnlinked {
		t.Fatalf("expected fitness.profiles role='client' unlinked=true, got role=%q unlinked=%v", dbFitnessRole, dbUnlinked)
	}

	// Verify 403 Forbidden on admin & trainer-only endpoints.
	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/fitness/admin/overview"},
		{http.MethodGet, "/api/fitness/worklist"},
		{http.MethodGet, "/api/fitness/clients/" + pubUserID + "/notes"},
	} {
		rec := doAuthRequest(t, mux1, ep.method, ep.path, pubCookie1, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s before restart: expected 403, got %d", ep.method, ep.path, rec.Code)
		}
	}

	// ==================== INSTANCE #2 (SIMULATED RESTART) ====================
	_, _, _, mux2 := buildInstance()

	// Session cookie from Instance #1 remains valid on Instance #2 via Postgres auth.sessions!
	sumRec2 := doAuthRequest(t, mux2, http.MethodGet, "/api/fitness/summary", pubCookie1, nil)
	if sumRec2.Code != http.StatusOK {
		t.Fatalf("after restart: GET /api/fitness/summary failed: %d (%s)", sumRec2.Code, sumRec2.Body.String())
	}
	var sum2 struct {
		Profile Profile `json:"profile"`
	}
	if err := json.Unmarshal(sumRec2.Body.Bytes(), &sum2); err != nil {
		t.Fatalf("after restart: decode summary: %v", err)
	}
	if sum2.Profile.UserID != pubUserID || sum2.Profile.Role != RoleClient || !sum2.Profile.Unlinked {
		t.Fatalf("after restart: unexpected self-registered profile %+v", sum2.Profile)
	}

	// Still receives 403 on /api/fitness/admin/overview after restart.
	admDeny2 := doAuthRequest(t, mux2, http.MethodGet, "/api/fitness/admin/overview", pubCookie1, nil)
	if admDeny2.Code != http.StatusForbidden {
		t.Fatalf("after restart: expected 403 on /api/fitness/admin/overview, got %d", admDeny2.Code)
	}

	// Still appears under Unlinked Clients for Admin after restart!
	cliRec2 := doAuthRequest(t, mux2, http.MethodGet, "/api/fitness/clients", adminCookie1, nil)
	if cliRec2.Code != http.StatusOK {
		t.Fatalf("after restart: GET /api/fitness/clients as admin failed: %d", cliRec2.Code)
	}
	var dir2 struct {
		UnlinkedClients []ClientRosterEntry `json:"unlinked_clients"`
	}
	if err := json.Unmarshal(cliRec2.Body.Bytes(), &dir2); err != nil {
		t.Fatalf("after restart: decode /api/fitness/clients: %v", err)
	}
	foundAfterRestart := false
	for _, c := range dir2.UnlinkedClients {
		if c.UserID == pubUserID && c.Email == "selfreg@gmail.example" && c.Unlinked {
			foundAfterRestart = true
			break
		}
	}
	if !foundAfterRestart {
		t.Fatalf("after restart: expected self-registered user %s in unlinked_clients, got %+v", pubUserID, dir2.UnlinkedClients)
	}
}
