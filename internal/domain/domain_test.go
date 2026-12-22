package domain

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/config"
	"github.com/jaymart1983/modular-web-app-platform/pkg/mcp"
)

func TestSummaryRequiresAuth(t *testing.T) {
	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":          "fitness",
			"APP_NAME":          "Fitness",
			"APP_PUBLIC_ORIGIN": "http://127.0.0.1:8080",
			"APP_SESSION_KEY":   strings.Repeat("k", 32),
			"AUTH_DEV_LOGIN":    "1",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	authStore := auth.NewMemoryStore()
	authSvc := auth.NewService(cfg, authStore, nil)
	mcpSrv := mcp.NewServer(cfg, mcp.NewMemoryStore(), authSvc, authStore)
	mux := http.NewServeMux()
	Register(mux, authSvc, mcpSrv)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/fitness/summary", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", rec.Code)
	}
}
