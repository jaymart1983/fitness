package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
)

type stubPasswordTurnstile struct {
	allowToken string
}

func (s *stubPasswordTurnstile) Verify(_ context.Context, token, _ string) error {
	if token != "" && token == s.allowToken {
		return nil
	}
	return auth.ErrTurnstileFailed
}

type capturedAuthEmail struct {
	To      string
	Subject string
	Body    string
}

func extractVerificationTokenAndCode(t *testing.T, body string) (string, string) {
	t.Helper()
	linkRe := regexp.MustCompile(`https://[^\s]+`)
	link := linkRe.FindString(body)
	if link == "" {
		t.Fatalf("no verification link found in email body: %s", body)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatalf("parse link %q: %v", link, err)
	}
	token := u.Query().Get("token")
	if token == "" {
		t.Fatalf("missing token query param in link %q", link)
	}
	codeRe := regexp.MustCompile(`(?m)^([0-9]{6})$`)
	m := codeRe.FindStringSubmatch(body)
	if len(m) != 2 {
		t.Fatalf("no 6-digit verification code found in email body: %s", body)
	}
	return token, m[1]
}

func loadPasswordAuthTestConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":                 "fitness",
			"APP_NAME":                 "Fitness",
			"APP_PUBLIC_ORIGIN":        "https://fitness.example.com",
			"APP_SESSION_KEY":          strings.Repeat("p", 32),
			"GOOGLE_CLIENT_ID":         "google-cid-test",
			"GOOGLE_CLIENT_SECRET":     "google-secret-test",
			"AUTH_ADMIN_EMAILS":        "owner@fitness-test.example",
			"AUTH_ALLOW_PUBLIC_SIGNUP": "true",
			"AUTH_PASSWORD_ENABLED":    "true",
			"AUTH_DEFAULT_ROLE":        "member",
			"TURNSTILE_SITE_KEY":       "1x00000000000000000000AA",
			"TURNSTILE_SECRET_KEY":     "1x0000000000000000000000000000000AA",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatalf("config.Load password auth config: %v", err)
	}
	// Mirror cmd/fitness/main.go contract: keep auth.users default role strictly 'member'.
	if cfg.DefaultUserRole != RoleAdmin {
		cfg.DefaultUserRole = "member"
	}
	return cfg
}

func postAuthJSON(mux http.Handler, path string, payload map[string]any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://fitness.example.com")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func extractSessionCookie(cfg *config.Config, rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == cfg.SessionCookieName() && c.Value != "" {
			return c
		}
	}
	return nil
}

func TestMigration0015PasswordAuthHygiene(t *testing.T) {
	path := filepath.Join("..", "..", "db", "migrations", "0015_password_auth.sql")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read 0015 migration: %v", err)
	}
	sql := string(raw)
	for _, want := range []string{
		"ADD COLUMN IF NOT EXISTS password_hash TEXT NOT NULL DEFAULT ''",
		"ADD COLUMN IF NOT EXISTS email_verified_at TIMESTAMPTZ",
		"CREATE TABLE IF NOT EXISTS auth.email_verification_tokens",
		"ALTER TABLE auth.email_verification_tokens OWNER TO fitness_owner;",
		"REVOKE ALL ON auth.email_verification_tokens FROM PUBLIC;",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON auth.email_verification_tokens TO fitness_app;",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("0015 migration missing expected clause %q", want)
		}
	}
	if strings.Contains(sql, "{{SLUG}}") {
		t.Fatal("0015 migration must not contain unexpanded {{SLUG}} placeholder")
	}
	for _, line := range strings.Split(sql, "\n") {
		trimmed := strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		for _, forbidden := range []string{"fitness_readonly", "fitness_explorer", "fitness_worker"} {
			if strings.Contains(trimmed, forbidden) {
				t.Fatalf("0015 migration SQL must never grant auth privileges to %q (line: %s)", forbidden, line)
			}
		}
	}
}

// TestV0100PasswordAuthE2E runs in unit/CI mode (in-memory store) verifying the full
// email verification + PBKDF2 password registration, login, and Fitness RBAC client isolation.
func TestV0100PasswordAuthE2E(t *testing.T) {
	cfg := loadPasswordAuthTestConfig(t)
	store := auth.NewMemoryStore()

	// Seed admin so new self-registered password users get base role 'member' -> Fitness 'client'.
	if _, err := store.UpsertUser(context.Background(), &auth.User{
		GoogleSub:   "sub-owner-admin",
		Email:       "owner@fitness-test.example",
		DisplayName: "Coach Owner",
		Role:        "admin",
		Active:      true,
	}); err != nil {
		t.Fatalf("seed admin: %v", err)
	}

	var sent []capturedAuthEmail
	authSvc := auth.NewService(cfg, store, &stubOIDCVerifier{})
	authSvc.SetTurnstileVerifier(&stubPasswordTurnstile{allowToken: "valid-ts"})
	authSvc.SetPasswordRateLimiters(nil, nil)
	authSvc.SetEmailSender(func(_ context.Context, to, subject, body string) error {
		sent = append(sent, capturedAuthEmail{To: to, Subject: subject, Body: body})
		return nil
	})

	mux := http.NewServeMux()
	authMux := http.NewServeMux()
	authSvc.RegisterRoutes(authMux)
	svc := Register(mux, Dependencies{
		Config: cfg,
		Auth:   authSvc,
	})
	svc.MountProtectedAuthRoutes(mux, authMux)

	// 1. /auth/config advertises password_auth_enabled=true & public_signup_enabled=true.
	cfgRec := httptest.NewRecorder()
	mux.ServeHTTP(cfgRec, httptest.NewRequest(http.MethodGet, "/auth/config", nil))
	var authCfg struct {
		PasswordAuthEnabled bool `json:"password_auth_enabled"`
		PublicSignupEnabled bool `json:"public_signup_enabled"`
		TurnstileEnabled    bool `json:"turnstile_enabled"`
	}
	if err := json.Unmarshal(cfgRec.Body.Bytes(), &authCfg); err != nil {
		t.Fatalf("decode /auth/config: %v", err)
	}
	if !authCfg.PasswordAuthEnabled || !authCfg.PublicSignupEnabled || !authCfg.TurnstileEnabled {
		t.Fatalf("unexpected /auth/config flags: %+v", authCfg)
	}

	// 2. Register non-Google user -> verification email captured.
	regRec := postAuthJSON(mux, "/auth/password/register", map[string]any{
		"email":           "gymmember@non-google.example",
		"display_name":    "Morgan Lifter",
		"turnstile_token": "valid-ts",
	})
	if regRec.Code != http.StatusOK || len(sent) != 1 {
		t.Fatalf("POST /auth/password/register failed: status=%d emails=%d body=%s", regRec.Code, len(sent), regRec.Body.String())
	}
	_, code := extractVerificationTokenAndCode(t, sent[0].Body)

	// 3. Verify using 6-digit code & set password -> session cookie issued & auth role='member'.
	verRec := postAuthJSON(mux, "/auth/password/verify", map[string]any{
		"email":    "gymmember@non-google.example",
		"code":     code,
		"password": "BarbellStrength!2026",
	})
	if verRec.Code != http.StatusOK {
		t.Fatalf("POST /auth/password/verify failed: status=%d body=%s", verRec.Code, verRec.Body.String())
	}
	sessCookie := extractSessionCookie(cfg, verRec)
	if sessCookie == nil {
		t.Fatal("expected session cookie after password verify")
	}

	// 4. GET /api/fitness/summary -> Fitness profile auto-created as client (unlinked=true).
	sumRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", sessCookie, nil)
	if sumRec.Code != http.StatusOK {
		t.Fatalf("GET /api/fitness/summary: got %d (%s)", sumRec.Code, sumRec.Body.String())
	}
	var sumPayload struct {
		Profile Profile `json:"profile"`
	}
	_ = json.Unmarshal(sumRec.Body.Bytes(), &sumPayload)
	if sumPayload.Profile.Role != RoleClient || !sumPayload.Profile.Unlinked {
		t.Fatalf("expected unlinked client profile, got %+v", sumPayload.Profile)
	}

	// 5. Self-registered password user receives 403 on /api/fitness/admin/overview.
	if rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/admin/overview", sessCookie, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on /api/fitness/admin/overview, got %d", rec.Code)
	}

	// 6. Password login succeeds and issues a fresh session cookie.
	loginRec := postAuthJSON(mux, "/auth/password/login", map[string]any{
		"email":           "gymmember@non-google.example",
		"password":        "BarbellStrength!2026",
		"turnstile_token": "valid-ts",
	})
	if loginRec.Code != http.StatusOK || extractSessionCookie(cfg, loginRec) == nil {
		t.Fatalf("POST /auth/password/login failed: status=%d body=%s", loginRec.Code, loginRec.Body.String())
	}
}

// TestV0100PasswordAuthPostgresRestartPersistence runs against real Postgres 16 (migrations 0001..0015,
// least-privilege fitness_app role):
//   POST /auth/password/register -> EmailSender captures verification token & 6-digit code ->
//   POST /auth/password/verify creates auth.users (role='member', password_hash, email_verified_at) ->
//   GET /api/fitness/summary persists fitness.profiles (role='client', unlinked=true) ->
//   POST /auth/password/login succeeds -> simulated container restart (new auth.Service + domain.Service) ->
//   POST /auth/password/login & Fitness profile & Unlinked Clients visibility survive intact!
func TestV0100PasswordAuthPostgresRestartPersistence(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("FITNESS_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("FITNESS_TEST_DATABASE_URL not set; skipping real Postgres password-auth restart test")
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
		"DELETE FROM auth.email_verification_tokens",
		"DELETE FROM auth.oidc_transactions",
		"DELETE FROM auth.sessions",
		"DELETE FROM auth.users",
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("cleanup %q: %v", stmt, err)
		}
	}

	buildInstance := func() (*config.Config, *auth.PostgresStore, *http.ServeMux, *[]capturedAuthEmail) {
		cfg := loadPasswordAuthTestConfig(t)
		store := auth.NewPostgresStore(pool)
		var sent []capturedAuthEmail
		authSvc := auth.NewService(cfg, store, &stubOIDCVerifier{})
		authSvc.SetTurnstileVerifier(&stubPasswordTurnstile{allowToken: "valid-ts"})
		authSvc.SetPasswordRateLimiters(nil, nil)
		authSvc.SetEmailSender(func(_ context.Context, to, subject, body string) error {
			sent = append(sent, capturedAuthEmail{To: to, Subject: subject, Body: body})
			return nil
		})
		mux := http.NewServeMux()
		authMux := http.NewServeMux()
		authSvc.RegisterRoutes(authMux)
		svc := Register(mux, Dependencies{
			Config: cfg,
			DB:     pool,
			Auth:   authSvc,
		})
		svc.MountProtectedAuthRoutes(mux, authMux)
		return cfg, store, mux, &sent
	}

	// Seed existing admin in auth.users so brand-new password user gets canonical 'member' role.
	adminID := newUUIDv4()
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.users (id, google_sub, email, display_name, role, active)
		VALUES ($1::uuid, $2, 'owner@fitness-test.example', 'Owner Admin', 'admin', TRUE)
	`, adminID, "sub-"+adminID); err != nil {
		t.Fatalf("seed admin in auth.users: %v", err)
	}

	// ==================== INSTANCE #1 ====================
	cfg1, store1, mux1, sent1 := buildInstance()

	// 1. Brand-new non-Google user registers via POST /auth/password/register.
	regRec := postAuthJSON(mux1, "/auth/password/register", map[string]any{
		"email":           "kettlebell@icloud.example",
		"display_name":    "Sam Kettlebell",
		"turnstile_token": "valid-ts",
	})
	if regRec.Code != http.StatusOK || len(*sent1) != 1 {
		t.Fatalf("register failed: status=%d emails=%d body=%s", regRec.Code, len(*sent1), regRec.Body.String())
	}
	token, _ := extractVerificationTokenAndCode(t, (*sent1)[0].Body)

	// 2. Verify with URL token + set PBKDF2 password -> creates auth.users ('member') & session cookie.
	verRec := postAuthJSON(mux1, "/auth/password/verify", map[string]any{
		"token":    token,
		"password": "KettlebellPower!2026",
	})
	if verRec.Code != http.StatusOK {
		t.Fatalf("verify failed: status=%d body=%s", verRec.Code, verRec.Body.String())
	}
	verCookie := extractSessionCookie(cfg1, verRec)
	if verCookie == nil {
		t.Fatal("expected session cookie on verify")
	}

	// Verify Postgres auth.users row has role='member', non-empty password_hash, and email_verified_at set.
	var userID, dbAuthRole, dbPwHash string
	var dbVerifiedAt *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT id::text, role, password_hash, email_verified_at
		FROM auth.users WHERE email = 'kettlebell@icloud.example'
	`).Scan(&userID, &dbAuthRole, &dbPwHash, &dbVerifiedAt); err != nil {
		t.Fatalf("query auth.users password user: %v", err)
	}
	if dbAuthRole != "member" || !strings.HasPrefix(dbPwHash, "pbkdf2_sha256$600000$") || dbVerifiedAt == nil {
		t.Fatalf("unexpected auth.users state: role=%q hashPrefix=%q verifiedAt=%v", dbAuthRole, dbPwHash, dbVerifiedAt)
	}

	// 3. Hit GET /api/fitness/summary -> persists fitness.profiles ('client', unlinked=true).
	sumRec1 := doAuthRequest(t, mux1, http.MethodGet, "/api/fitness/summary", verCookie, nil)
	if sumRec1.Code != http.StatusOK {
		t.Fatalf("GET /api/fitness/summary: status=%d body=%s", sumRec1.Code, sumRec1.Body.String())
	}
	var dbFitnessRole string
	var dbUnlinked bool
	if err := pool.QueryRow(ctx, `SELECT role, unlinked FROM fitness.profiles WHERE user_id = $1`, userID).Scan(&dbFitnessRole, &dbUnlinked); err != nil {
		t.Fatalf("query fitness.profiles password user: %v", err)
	}
	if dbFitnessRole != RoleClient || !dbUnlinked {
		t.Fatalf("expected fitness.profiles role='client' unlinked=true, got role=%q unlinked=%v", dbFitnessRole, dbUnlinked)
	}

	// 4. POST /auth/password/login succeeds on Instance #1.
	loginRec1 := postAuthJSON(mux1, "/auth/password/login", map[string]any{
		"email":           "kettlebell@icloud.example",
		"password":        "KettlebellPower!2026",
		"turnstile_token": "valid-ts",
	})
	if loginRec1.Code != http.StatusOK || extractSessionCookie(cfg1, loginRec1) == nil {
		t.Fatalf("login on instance #1 failed: status=%d body=%s", loginRec1.Code, loginRec1.Body.String())
	}

	// Confirm admin session cookie works to view Unlinked Clients after restart.
	_ = store1

	// ==================== INSTANCE #2 (SIMULATED RESTART) ====================
	cfg2, store2, mux2, _ := buildInstance()

	// 5. Fresh password login AFTER restart succeeds against Postgres!
	loginRec2 := postAuthJSON(mux2, "/auth/password/login", map[string]any{
		"email":           "kettlebell@icloud.example",
		"password":        "KettlebellPower!2026",
		"turnstile_token": "valid-ts",
	})
	if loginRec2.Code != http.StatusOK {
		t.Fatalf("after restart: POST /auth/password/login failed: status=%d body=%s", loginRec2.Code, loginRec2.Body.String())
	}
	loginCookie2 := extractSessionCookie(cfg2, loginRec2)
	if loginCookie2 == nil {
		t.Fatal("after restart: expected session cookie on password login")
	}

	// 6. Fitness summary & RBAC isolation survive restart intact.
	sumRec2 := doAuthRequest(t, mux2, http.MethodGet, "/api/fitness/summary", loginCookie2, nil)
	if sumRec2.Code != http.StatusOK {
		t.Fatalf("after restart: GET /api/fitness/summary failed: %d", sumRec2.Code)
	}
	var sum2 struct {
		Profile Profile `json:"profile"`
	}
	_ = json.Unmarshal(sumRec2.Body.Bytes(), &sum2)
	if sum2.Profile.UserID != userID || sum2.Profile.Role != RoleClient || !sum2.Profile.Unlinked {
		t.Fatalf("after restart: unexpected profile %+v", sum2.Profile)
	}
	if rec := doAuthRequest(t, mux2, http.MethodGet, "/api/fitness/admin/overview", loginCookie2, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("after restart: expected 403 on /api/fitness/admin/overview, got %d", rec.Code)
	}

	// 7. Admin still sees Sam Kettlebell under Unlinked Clients after restart!
	adminVerifier := &stubOIDCVerifier{}
	authSvcAdmin := auth.NewService(cfg2, store2, adminVerifier)
	adminMux := http.NewServeMux()
	authSvcAdmin.RegisterRoutes(adminMux)
	_, adminCookie2 := runOIDCCallback(t, cfg2, store2, adminMux, &auth.OIDCClaims{
		Sub:           "sub-" + adminID,
		Email:         "owner@fitness-test.example",
		EmailVerified: true,
		Name:          "Owner Admin",
	}, adminVerifier)
	if adminCookie2 == nil {
		t.Fatal("failed to mint admin session cookie on instance #2")
	}
	cliRec2 := doAuthRequest(t, mux2, http.MethodGet, "/api/fitness/clients", adminCookie2, nil)
	if cliRec2.Code != http.StatusOK {
		t.Fatalf("after restart: GET /api/fitness/clients failed: %d", cliRec2.Code)
	}
	var dir2 struct {
		UnlinkedClients []ClientRosterEntry `json:"unlinked_clients"`
	}
	_ = json.Unmarshal(cliRec2.Body.Bytes(), &dir2)
	found := false
	for _, c := range dir2.UnlinkedClients {
		if c.UserID == userID && c.Email == "kettlebell@icloud.example" && c.Unlinked {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("after restart: expected password user %s in unlinked_clients, got %+v", userID, dir2.UnlinkedClients)
	}
}
