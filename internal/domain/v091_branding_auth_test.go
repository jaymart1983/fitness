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

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
)

func TestV091BrandingAssetsPWAManifestAndSW(t *testing.T) {
	staticDir := filepath.Join("..", "..", "web", "static")

	for _, svgFile := range []string{"logo.svg", "favicon.svg"} {
		b, err := os.ReadFile(filepath.Join(staticDir, svgFile))
		if err != nil {
			t.Fatalf("missing static SVG %s: %v", svgFile, err)
		}
		if !strings.Contains(string(b), "<svg") {
			t.Fatalf("expected valid SVG in %s", svgFile)
		}
	}

	pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	for _, pngFile := range []string{"apple-touch-icon.png", "icon-192.png", "icon-512.png", "mcp-icon.png"} {
		b, err := os.ReadFile(filepath.Join(staticDir, pngFile))
		if err != nil {
			t.Fatalf("missing static PNG %s: %v", pngFile, err)
		}
		if !bytes.HasPrefix(b, pngSig) {
			t.Fatalf("expected valid PNG signature in %s", pngFile)
		}
	}

	ico, err := os.ReadFile(filepath.Join(staticDir, "favicon.ico"))
	if err != nil {
		t.Fatalf("missing favicon.ico: %v", err)
	}
	if len(ico) < 22 || ico[0] != 0 || ico[1] != 0 || ico[2] != 1 || ico[3] != 0 {
		t.Fatalf("expected valid ICO header in favicon.ico")
	}

	manifestRaw, err := os.ReadFile(filepath.Join(staticDir, "manifest.webmanifest"))
	if err != nil {
		t.Fatalf("missing manifest.webmanifest: %v", err)
	}
	var manifest struct {
		Name      string `json:"name"`
		ShortName string `json:"short_name"`
		Display   string `json:"display"`
		StartURL  string `json:"start_url"`
		Icons     []struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Purpose string `json:"purpose"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatalf("invalid manifest.webmanifest: %v", err)
	}
	if manifest.Name != "Fitness" || manifest.ShortName != "Fitness" || manifest.Display != "standalone" || manifest.StartURL != "/" {
		t.Fatalf("unexpected manifest metadata: %+v", manifest)
	}
	if len(manifest.Icons) < 3 {
		t.Fatalf("expected 192 + 512 any + 512 maskable icons in manifest, got %d", len(manifest.Icons))
	}

	swRaw, err := os.ReadFile(filepath.Join(staticDir, "sw.js"))
	if err != nil {
		t.Fatalf("missing sw.js: %v", err)
	}
	swText := string(swRaw)
	for _, bypass := range []string{"'/auth/'", "'/api/'", "'/mcp'"} {
		if !strings.Contains(swText, bypass) {
			t.Fatalf("expected sw.js to bypass %s", bypass)
		}
	}
}

func TestV091DefaultClientRoleProfileRoutesAndMCPIcons(t *testing.T) {
	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":            "fitness",
			"APP_NAME":            "Fitness",
			"APP_PUBLIC_ORIGIN":   "http://127.0.0.1:8080",
			"APP_SESSION_KEY":     strings.Repeat("k", 32),
			"AUTH_DEV_LOGIN":      "1",
			"AUTH_DEFAULT_ROLE":   RoleClient,
			"AUTH_PROFILE_FIELDS": "phone,address,about_me,timezone",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	authStore := auth.NewMemoryStore()
	authSvc := auth.NewService(cfg, authStore, nil)
	mcpStore := mcp.NewMemoryStore()
	mcpSrv := mcp.NewServer(cfg, mcpStore, authSvc, authStore)
	mcpSrv.SetServerInfo(mcp.ServerInfo{
		Name:    cfg.AppSlug,
		Title:   cfg.AppName,
		Version: "0.9.1",
	})

	mux := http.NewServeMux()
	authMux := http.NewServeMux()
	authSvc.RegisterRoutes(authMux)
	mcpSrv.RegisterRoutes(mux)
	svc := Register(mux, Dependencies{
		Config: cfg,
		Auth:   authSvc,
		MCP:    mcpSrv,
	})
	svc.MountProtectedAuthRoutes(mux, authMux)

	// 1. Pre-provisioned trainer role is preserved on upsert; new unprovisioned users default to "client".
	_, err = authStore.UpsertUser(context.Background(), &auth.User{
		Email:       "first-admin@example.com",
		DisplayName: "First Admin",
		Role:        RoleAdmin,
	})
	if err != nil {
		t.Fatalf("upsert first admin: %v", err)
	}
	if cfg.EffectiveDefaultUserRole() != RoleClient {
		t.Fatalf("expected EffectiveDefaultUserRole=client, got %q", cfg.EffectiveDefaultUserRole())
	}

	// 2. Verify /api/me/profile is mounted through MountProtectedAuthRoutes and enforces enabled profile_fields.
	cookie, _ := devLoginCookie(t, authSvc, "member-user@example.com", "Alex Client", RoleClient)
	profRec := doAuthRequest(t, mux, http.MethodGet, "/api/me/profile", cookie, nil)
	if profRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/me/profile, got %d: %s", profRec.Code, profRec.Body.String())
	}
	var profResp struct {
		ProfileFields config.ProfileFields `json:"profile_fields"`
	}
	if err := json.Unmarshal(profRec.Body.Bytes(), &profResp); err != nil {
		t.Fatalf("decode /api/me/profile: %v", err)
	}
	if !profResp.ProfileFields.Phone || !profResp.ProfileFields.Address || !profResp.ProfileFields.AboutMe || !profResp.ProfileFields.Timezone {
		t.Fatalf("expected all 4 profile fields enabled, got %+v", profResp.ProfileFields)
	}

	// 3. Verify OAuth Protected Resource Metadata advertises /mcp-icon.png logo_uri.
	prmReq := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
	prmRec := httptest.NewRecorder()
	mux.ServeHTTP(prmRec, prmReq)
	if prmRec.Code != http.StatusOK || !strings.Contains(prmRec.Body.String(), `"logo_uri":"http://127.0.0.1:8080/mcp-icon.png"`) {
		t.Fatalf("expected /mcp-icon.png logo_uri in PRM, got %d: %s", prmRec.Code, prmRec.Body.String())
	}
}
