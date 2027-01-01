package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/security"
)

func TestMigration0017PasskeysAndPasswordlessAuthHygiene(t *testing.T) {
	path := filepath.Join("..", "..", "db", "migrations", "0017_passkeys_and_passwordless_auth.sql")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read 0017 migration: %v", err)
	}
	sql := string(raw)
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS auth.webauthn_credentials",
		"ALTER TABLE auth.webauthn_credentials OWNER TO fitness_owner;",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON auth.webauthn_credentials TO fitness_app;",
		"CREATE TABLE IF NOT EXISTS auth.webauthn_challenges",
		"ALTER TABLE auth.webauthn_challenges OWNER TO fitness_owner;",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON auth.webauthn_challenges TO fitness_app;",
		"CREATE TABLE IF NOT EXISTS auth.otp_challenges",
		"ALTER TABLE auth.otp_challenges OWNER TO fitness_owner;",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON auth.otp_challenges TO fitness_app;",
		"CREATE TABLE IF NOT EXISTS auth.totp_factors",
		"ALTER TABLE auth.totp_factors OWNER TO fitness_owner;",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON auth.totp_factors TO fitness_app;",
		"CREATE TABLE IF NOT EXISTS auth.totp_recovery_codes",
		"ALTER TABLE auth.totp_recovery_codes OWNER TO fitness_owner;",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON auth.totp_recovery_codes TO fitness_app;",
		"COMMENT ON TABLE auth.webauthn_credentials IS",
		"COMMENT ON TABLE auth.otp_challenges IS",
		"COMMENT ON TABLE auth.totp_factors IS",
		"COMMENT ON TABLE auth.totp_recovery_codes IS",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("0017 migration missing expected clause %q", want)
		}
	}
	if strings.Contains(sql, "{{SLUG}}") {
		t.Fatal("0017 migration must not contain unexpanded {{SLUG}} placeholder")
	}
	for _, line := range strings.Split(sql, "\n") {
		trimmed := strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		for _, forbidden := range []string{"fitness_readonly", "fitness_explorer", "fitness_worker"} {
			if strings.Contains(trimmed, forbidden) {
				t.Fatalf("0017 migration SQL must never grant auth privileges to %q (line: %s)", forbidden, line)
			}
		}
	}
}

func TestV0110PasskeysOTPTOTPAndInviteRoutesMounted(t *testing.T) {
	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":                 "fitness",
			"APP_NAME":                 "Fitness",
			"APP_PUBLIC_ORIGIN":        "https://fitness.example.com",
			"APP_SESSION_KEY":          strings.Repeat("v", 32),
			"GOOGLE_CLIENT_ID":         "google-cid-test",
			"GOOGLE_CLIENT_SECRET":     "google-secret-test",
			"AUTH_ADMIN_EMAILS":        "owner@fitness-test.example",
			"AUTH_ALLOW_PUBLIC_SIGNUP": "true",
			"AUTH_PASSWORD_ENABLED":    "true",
			"AUTH_PASSKEY_ENABLED":     "true",
			"AUTH_EMAIL_OTP_ENABLED":   "true",
			"AUTH_SMS_OTP_ENABLED":     "true",
			"AUTH_TOTP_ENABLED":        "true",
			"AUTH_DEFAULT_ROLE":        "member",
			"AUTH_PROFILE_FIELDS":      "phone,address,about_me,timezone",
			"TURNSTILE_SITE_KEY":       "1x00000000000000000000AA",
			"TURNSTILE_SECRET_KEY":     "1x0000000000000000000000000000000AA",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.DefaultUserRole != RoleAdmin {
		cfg.DefaultUserRole = "member"
	}

	store := auth.NewMemoryStore()
	authSvc := auth.NewService(cfg, store, &stubOIDCVerifier{})
	authSvc.SetTurnstileVerifier(&stubPasswordTurnstile{allowToken: "valid-ts"})

	var emails []capturedAuthEmail
	var smsSent []struct{ To, Body string }
	authSvc.SetEmailSender(func(_ context.Context, to, subject, body string) error {
		emails = append(emails, capturedAuthEmail{To: to, Subject: subject, Body: body})
		return nil
	})
	authSvc.SetSMSSender(func(_ context.Context, to, body string) error {
		smsSent = append(smsSent, struct{ To, Body string }{To: to, Body: body})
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

	// 1. /auth/config advertises all v0.11.0 capabilities.
	cfgRec := httptest.NewRecorder()
	mux.ServeHTTP(cfgRec, httptest.NewRequest(http.MethodGet, "/auth/config", nil))
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("GET /auth/config failed: %d %s", cfgRec.Code, cfgRec.Body.String())
	}
	var authCfg struct {
		GoogleEnabled   bool `json:"google_enabled"`
		PasskeyEnabled  bool `json:"passkey_enabled"`
		EmailOTPEnabled bool `json:"email_otp_enabled"`
		SMSOTPEnabled   bool `json:"sms_otp_enabled"`
		TOTPEnabled     bool `json:"totp_enabled"`
	}
	if err := json.Unmarshal(cfgRec.Body.Bytes(), &authCfg); err != nil {
		t.Fatalf("decode /auth/config: %v", err)
	}
	if !authCfg.GoogleEnabled || !authCfg.PasskeyEnabled || !authCfg.EmailOTPEnabled || !authCfg.SMSOTPEnabled || !authCfg.TOTPEnabled {
		t.Fatalf("expected all v0.11.0/v0.13.0 flags enabled on /auth/config, got %+v", authCfg)
	}

	// Verify /internal/auth/policy-refresh is mounted through MountProtectedAuthRoutes (not 404).
	polRec := httptest.NewRecorder()
	mux.ServeHTTP(polRec, httptest.NewRequest(http.MethodPost, "/internal/auth/policy-refresh", nil))
	if polRec.Code == http.StatusNotFound {
		t.Fatalf("expected /internal/auth/policy-refresh to be mounted, got 404")
	}

	// 2. Seed admin + member sessions and verify /api/me/passkeys, /api/me/totp/begin,
	// /api/me/security, and /api/auth/invite are mounted through MountProtectedAuthRoutes.
	mkSessionCookie := func(email, name, role, rawToken string) *http.Cookie {
		t.Helper()
		u, err := store.UpsertUser(context.Background(), &auth.User{
			GoogleSub:   "sub-" + rawToken,
			Email:       email,
			DisplayName: name,
			Role:        role,
			Active:      true,
		})
		if err != nil {
			t.Fatalf("upsert %s: %v", email, err)
		}
		if err := store.CreateSession(context.Background(), &auth.Session{
			UserID:    u.ID,
			TokenHash: security.HashToken(cfg.SessionKey, rawToken),
			ExpiresAt: time.Now().UTC().Add(24 * time.Hour),
		}); err != nil {
			t.Fatalf("create session %s: %v", email, err)
		}
		return &http.Cookie{Name: cfg.SessionCookieName(), Value: rawToken}
	}
	adminCookie := mkSessionCookie("owner@fitness-test.example", "Coach Owner", RoleAdmin, "tok-v0110-admin")
	memberCookie := mkSessionCookie("client-v0110@example.com", "Alex Member", "member", "tok-v0110-member")

	// Member security overview & passkey list
	secReq := httptest.NewRequest(http.MethodGet, "/api/me/security", nil)
	secReq.AddCookie(memberCookie)
	secRec := httptest.NewRecorder()
	mux.ServeHTTP(secRec, secReq)
	if secRec.Code != http.StatusOK {
		t.Fatalf("GET /api/me/security failed: %d %s", secRec.Code, secRec.Body.String())
	}

	pkReq := httptest.NewRequest(http.MethodGet, "/api/me/passkeys", nil)
	pkReq.AddCookie(memberCookie)
	pkRec := httptest.NewRecorder()
	mux.ServeHTTP(pkRec, pkReq)
	if pkRec.Code != http.StatusOK {
		t.Fatalf("GET /api/me/passkeys failed: %d %s", pkRec.Code, pkRec.Body.String())
	}

	totpReq := httptest.NewRequest(http.MethodPost, "/api/me/totp/begin", strings.NewReader(`{}`))
	totpReq.Header.Set("Origin", "https://fitness.example.com")
	totpReq.Header.Set("Content-Type", "application/json")
	totpReq.AddCookie(memberCookie)
	totpRec := httptest.NewRecorder()
	mux.ServeHTTP(totpRec, totpReq)
	if totpRec.Code != http.StatusOK || !strings.Contains(totpRec.Body.String(), "qr_svg") {
		t.Fatalf("POST /api/me/totp/begin failed: %d %s", totpRec.Code, totpRec.Body.String())
	}

	// Non-admin must get 403 on POST /api/auth/invite; admin succeeds & sends invite email.
	invBadReq := httptest.NewRequest(http.MethodPost, "/api/auth/invite", strings.NewReader(`{"email":"new-client@example.com"}`))
	invBadReq.Header.Set("Origin", "https://fitness.example.com")
	invBadReq.Header.Set("Content-Type", "application/json")
	invBadReq.AddCookie(memberCookie)
	invBadRec := httptest.NewRecorder()
	mux.ServeHTTP(invBadRec, invBadReq)
	if invBadRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin POST /api/auth/invite, got %d: %s", invBadRec.Code, invBadRec.Body.String())
	}

	invReq := httptest.NewRequest(http.MethodPost, "/api/auth/invite", strings.NewReader(`{"email":"new-client@example.com","display_name":"New Client"}`))
	invReq.Header.Set("Origin", "https://fitness.example.com")
	invReq.Header.Set("Content-Type", "application/json")
	invReq.AddCookie(adminCookie)
	invRec := httptest.NewRecorder()
	mux.ServeHTTP(invRec, invReq)
	if invRec.Code != http.StatusOK || len(emails) == 0 {
		t.Fatalf("admin POST /api/auth/invite failed: %d emails=%d body=%s", invRec.Code, len(emails), invRec.Body.String())
	}

	// Verify SMS OTP sender is wired end-to-end when user has a phone number on profile.
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/me/profile", strings.NewReader(`{"phone":"+15553334444"}`))
	patchReq.Header.Set("Origin", "https://fitness.example.com")
	patchReq.Header.Set("Content-Type", "application/json")
	patchReq.AddCookie(memberCookie)
	patchRec := httptest.NewRecorder()
	mux.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/me/profile failed: %d %s", patchRec.Code, patchRec.Body.String())
	}

	smsRec := postAuthJSON(mux, "/auth/otp/sms/start", map[string]any{
		"phone":           "+15553334444",
		"turnstile_token": "valid-ts",
	})
	if smsRec.Code != http.StatusOK || len(smsSent) != 1 {
		t.Fatalf("POST /auth/otp/sms/start failed: status=%d smsSent=%d body=%s", smsRec.Code, len(smsSent), smsRec.Body.String())
	}
}
