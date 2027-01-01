package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/chat"
	"github.com/jaymart1983/homelab-ops/platform/pkg/comms"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
	"github.com/jaymart1983/homelab-ops/platform/pkg/media"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
	"github.com/jaymart1983/homelab-ops/platform/pkg/rtc"
	"github.com/jaymart1983/homelab-ops/platform/pkg/server"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

type stubTurnstileVerifier struct {
	expectedToken string
}

func (s *stubTurnstileVerifier) Verify(_ context.Context, token, _ string) error {
	if strings.TrimSpace(token) != s.expectedToken {
		return errors.New("turnstile verification failed")
	}
	return nil
}

func newSSOTestHandler(t *testing.T, trustedIssuers []string, turnstileToken string) (http.Handler, *auth.Service) {
	t.Helper()
	t.Setenv("FITNESS_ADMIN_EMAILS", "owner.sso@example.com")

	origin, err := url.Parse("http://127.0.0.1:8080")
	if err != nil {
		t.Fatalf("parse origin: %v", err)
	}
	cfg := &config.Config{
		AppSlug:            "fitness",
		AppName:            "Fitness",
		PublicOrigin:       "http://127.0.0.1:8080",
		PublicOriginURL:    origin,
		SessionKey:         []byte("0123456789abcdef0123456789abcdef0123456789abcdef"),
		GoogleClientID:     "test-client-id",
		GoogleClientSecret: "test-client-secret",
		GoogleAuthEnabled:  true,
		AllowedEmails: map[string]struct{}{
			"owner.sso@example.com":   {},
			"coach.sso@example.com":   {},
			"client.sso@example.com":  {},
			"support.sso@example.com": {},
		},
		AdminEmails: map[string]struct{}{
			"owner.sso@example.com": {},
		},
		SessionDays:       60,
		DevLogin:          true,
		SSOTrustedIssuers: trustedIssuers,
		SSOIssuerEnabled:  true,
		SSOAllowedTargets: []string{"https://portal.example.com", "https://budget.example.com"},
		SSOApps: []config.SSOAppConfig{
			{Slug: "portal", Name: "Portal", Origin: "https://portal.example.com"},
			{Slug: "budget", Name: "Budget", Origin: "https://budget.example.com"},
			{Slug: "fitness", Name: "Fitness", Origin: "http://127.0.0.1:8080"},
		},
	}
	if turnstileToken != "" {
		cfg.TurnstileSiteKey = "site-key-test"
		cfg.TurnstileSecretKey = "secret-key-test"
	}

	authStore := auth.NewMemoryStore()
	authSvc := auth.NewService(cfg, authStore, nil)
	if turnstileToken != "" {
		authSvc.SetTurnstileVerifier(&stubTurnstileVerifier{expectedToken: turnstileToken})
	}

	mcpSrv := mcp.NewServer(cfg, mcp.NewMemoryStore(), authSvc, authStore)
	broker := sse.NewBroker()
	mediaStore, err := media.NewStore(cfg, t.TempDir(), 5<<20)
	if err != nil {
		t.Fatalf("media store: %v", err)
	}

	authMux := http.NewServeMux()
	authSvc.RegisterRoutes(authMux)

	mux := http.NewServeMux()
	mcpSrv.RegisterRoutes(mux)

	svc := Register(mux, Dependencies{
		Config: cfg,
		Auth:   authSvc,
		MCP:    mcpSrv,
		Media:  mediaStore,
		Chat:   chat.NewService(broker),
		Comms:  comms.NewService(cfg, nil),
		RTC:    rtc.NewService(cfg, broker),
		Notify: notify.NewService(broker, ""),
	})

	svc.MountProtectedAuthRoutes(mux, authMux)

	handler := server.NewHandler(server.Options{
		Config: cfg,
		Mux:    mux,
	})
	return handler, authSvc
}

func doHandlerReq(t *testing.T, h http.Handler, method, path string, cookie *http.Cookie, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSSOHandoffTurnstileAndAdminOnlyAppSwitcherIsolation(t *testing.T) {
	// 1. Spin up a mock trusted portal issuer serving /.well-known/jwks.json.
	issuerKey := []byte("portal-issuer-secret-key-at-least-32-bytes-long")
	var signer *auth.SSOSigner
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/jwks.json" {
			signer.HandleJWKS(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	defer jwksSrv.Close()

	var err error
	signer, err = auth.NewSSOSigner(jwksSrv.URL, issuerKey)
	if err != nil {
		t.Fatalf("new sso signer: %v", err)
	}

	handler, authSvc := newSSOTestHandler(t, []string{jwksSrv.URL}, "valid-turnstile-token")

	// 2. Ed25519 SSO Handoff from trusted issuer works once for allowlisted admin and blocks replay + non-allowlisted.
	tok, err := signer.MintHandoffToken("http://127.0.0.1:8080", "google-sub-owner", "owner.sso@example.com", "Household Owner", 45*time.Second)
	if err != nil {
		t.Fatalf("mint handoff token: %v", err)
	}
	rec := doHandlerReq(t, handler, http.MethodGet, "/auth/sso/handoff?token="+url.QueryEscape(tok)+"&next=/admin", nil, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 on valid SSO handoff, got %d: %s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/admin" {
		t.Fatalf("expected redirect to /admin, got %q", loc)
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Fatal("expected session cookie after SSO handoff")
	}
	adminCookie := rec.Result().Cookies()[0]

	// Replay of the exact same single-use JTI MUST fail with 401.
	rec = doHandlerReq(t, handler, http.MethodGet, "/auth/sso/handoff?token="+url.QueryEscape(tok), nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed SSO handoff token, got %d", rec.Code)
	}

	// Non-allowlisted email from trusted issuer MUST fail with 403.
	deniedTok, err := signer.MintHandoffToken("http://127.0.0.1:8080", "google-sub-stranger", "stranger@example.com", "Stranger", 45*time.Second)
	if err != nil {
		t.Fatalf("mint denied token: %v", err)
	}
	rec = doHandlerReq(t, handler, http.MethodGet, "/auth/sso/handoff?token="+url.QueryEscape(deniedTok), nil, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-allowlisted SSO handoff user, got %d", rec.Code)
	}

	// 3. Turnstile enforced on human /auth/google/start (v0.8.1+ redirects interactive GET without token to SignInCard;
	// POST without token or forged token fails closed with 403); /healthz, /.well-known/*, and /mcp remain exempt.
	rec = doHandlerReq(t, handler, http.MethodGet, "/auth/google/start?next=/schedule", nil, nil)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?next=%2Fschedule" {
		t.Fatalf("expected 302 SignInCard redirect on GET /auth/google/start without Turnstile token, got %d loc=%q",
			rec.Code, rec.Header().Get("Location"))
	}
	rec = doHandlerReq(t, handler, http.MethodPost, "/auth/google/start", nil, map[string]any{"next": "/"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on POST /auth/google/start without Turnstile token, got %d", rec.Code)
	}
	rec = doHandlerReq(t, handler, http.MethodGet, "/auth/google/start?next=/&cf_turnstile_response=valid-turnstile-token", nil, nil)
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "accounts.google.com") {
		t.Fatalf("expected 302 to Google OIDC with valid Turnstile token on /auth/google/start, got %d loc=%q",
			rec.Code, rec.Header().Get("Location"))
	}
	// Exempt endpoints:
	rec = doHandlerReq(t, handler, http.MethodGet, "/healthz", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", rec.Code)
	}
	rec = doHandlerReq(t, handler, http.MethodGet, "/.well-known/oauth-protected-resource", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /.well-known/oauth-protected-resource, got %d", rec.Code)
	}
	rec = doHandlerReq(t, handler, http.MethodGet, "/.well-known/jwks.json", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /.well-known/jwks.json, got %d", rec.Code)
	}
	rec = doHandlerReq(t, handler, http.MethodPost, "/mcp", nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 OAuth challenge (not Turnstile block) on /mcp, got %d", rec.Code)
	}

	// 4. Provision external Trainer, Client, and Support accounts via Admin API.
	for _, acct := range []map[string]any{
		{"display_name": "External Coach", "email": "coach.sso@example.com", "role": "trainer"},
		{"display_name": "External Client", "email": "client.sso@example.com", "role": "client"},
		{"display_name": "Support Staff", "email": "support.sso@example.com", "role": "support"},
	} {
		rec = doHandlerReq(t, handler, http.MethodPost, "/api/fitness/admin/accounts", adminCookie, acct)
		if rec.Code != http.StatusCreated {
			t.Fatalf("provision %v failed (%d): %s", acct["role"], rec.Code, rec.Body.String())
		}
	}

	trainerCookie, _ := devLoginCookie(t, authSvc, "coach.sso@example.com", "External Coach", "member")
	clientCookie, _ := devLoginCookie(t, authSvc, "client.sso@example.com", "External Client", "member")
	supportCookie, _ := devLoginCookie(t, authSvc, "support.sso@example.com", "Support Staff", "member")

	// 5. Admin sees household sso_apps in BOTH /api/me and /api/fitness/summary and CAN launch SSO.
	rec = doHandlerReq(t, handler, http.MethodGet, "/api/me", adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin /api/me failed (%d)", rec.Code)
	}
	var adminMe struct {
		SSOEnabled bool                  `json:"sso_enabled"`
		SSOApps    []config.SSOAppConfig `json:"sso_apps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &adminMe); err != nil {
		t.Fatalf("decode admin /api/me: %v", err)
	}
	if !adminMe.SSOEnabled || len(adminMe.SSOApps) != 3 {
		t.Fatalf("expected admin to receive 3 sso_apps, got enabled=%v apps=%d", adminMe.SSOEnabled, len(adminMe.SSOApps))
	}

	rec = doHandlerReq(t, handler, http.MethodGet, "/api/fitness/summary", adminCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin /api/fitness/summary failed (%d)", rec.Code)
	}
	var adminSum struct {
		SSOEnabled bool                  `json:"sso_enabled"`
		SSOApps    []config.SSOAppConfig `json:"sso_apps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &adminSum); err != nil {
		t.Fatalf("decode admin summary: %v", err)
	}
	if !adminSum.SSOEnabled || len(adminSum.SSOApps) != 3 {
		t.Fatalf("expected admin summary to include sso_apps, got enabled=%v apps=%d", adminSum.SSOEnabled, len(adminSum.SSOApps))
	}

	rec = doHandlerReq(t, handler, http.MethodPost, "/auth/sso/launch", adminCookie, map[string]any{"app": "budget", "next": "/"})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin POST /auth/sso/launch expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. STRICT ISOLATION: External Trainer, Client, and Support MUST NOT see household apps or launch SSO!
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"trainer", trainerCookie},
		{"client", clientCookie},
		{"support", supportCookie},
	} {
		// /api/me must strip sso_apps & sso_targets & force sso_enabled=false
		rec = doHandlerReq(t, handler, http.MethodGet, "/api/me", tc.cookie, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /api/me failed (%d)", tc.name, rec.Code)
		}
		rawMe := rec.Body.String()
		if strings.Contains(rawMe, "portal.example.com") || strings.Contains(rawMe, "budget.example.com") {
			t.Fatalf("ISOLATION LEAK: %s /api/me exposed household apps: %s", tc.name, rawMe)
		}

		// /api/fitness/summary must return empty sso_apps & sso_enabled=false
		rec = doHandlerReq(t, handler, http.MethodGet, "/api/fitness/summary", tc.cookie, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /api/fitness/summary failed (%d)", tc.name, rec.Code)
		}
		rawSum := rec.Body.String()
		if strings.Contains(rawSum, "portal.example.com") || strings.Contains(rawSum, "budget.example.com") {
			t.Fatalf("ISOLATION LEAK: %s /api/fitness/summary exposed household apps: %s", tc.name, rawSum)
		}

		// GET and POST /auth/sso/launch MUST return 403 Forbidden
		rec = doHandlerReq(t, handler, http.MethodGet, "/auth/sso/launch?app=budget", tc.cookie, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s GET /auth/sso/launch expected 403, got %d", tc.name, rec.Code)
		}
		rec = doHandlerReq(t, handler, http.MethodPost, "/auth/sso/launch", tc.cookie, map[string]any{"app": "budget"})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s POST /auth/sso/launch expected 403, got %d", tc.name, rec.Code)
		}
	}
}
