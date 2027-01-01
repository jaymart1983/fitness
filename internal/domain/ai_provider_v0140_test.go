package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jaymart1983/homelab-ops/platform/pkg/ai"
	"github.com/jaymart1983/homelab-ops/platform/pkg/aithread"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
)

func TestGeminiClientRoutesThroughAgyBridgeWithScopeHeaders(t *testing.T) {
	var (
		gotAuth   string
		gotApp    string
		gotUser   string
		gotThread string
		gotPath   string
	)
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotApp = r.Header.Get(ai.HeaderApp)
		gotUser = r.Header.Get(ai.HeaderUserID)
		gotThread = r.Header.Get(ai.HeaderThreadID)
		gotPath = r.URL.Path

		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(gotThread, "room-") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{
					{"content": map[string]any{"parts": []map[string]any{{"text": "Great set! Keep elbows tucked and add 5 lb next week."}}}},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{"content": map[string]any{"parts": []map[string]any{{"text": `[{"name":"Kettlebell","category":"Free Weights","details":"35 lb cast iron"}]`}}}},
			},
		})
	}))
	defer bridge.Close()

	// Ensure GEMINI_API_KEY is unset and AI_PROVIDER=agy + bridge credentials drive everything.
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("AI_PROVIDER", "agy")
	t.Setenv("AI_BRIDGE_URL", bridge.URL)
	t.Setenv("AI_BRIDGE_TOKEN", "bridge-secret-token")

	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":          "fitness",
			"APP_NAME":          "Fitness",
			"APP_PUBLIC_ORIGIN": "http://127.0.0.1:8080",
			"APP_SESSION_KEY":   strings.Repeat("a", 32),
			"AUTH_DEV_LOGIN":    "1",
			"AI_PROVIDER":       "agy",
			"AI_BRIDGE_URL":     bridge.URL,
			"AI_BRIDGE_TOKEN":   "bridge-secret-token",
		}
		v, ok := m[k]
		return v, ok
	})
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	g := NewGeminiClientFromConfig(cfg)
	if !g.IsConfigured() {
		t.Fatal("expected GeminiClient.IsConfigured()=true when AI_PROVIDER=agy bridge is configured without GEMINI_API_KEY")
	}

	// 1. One-shot equipment scan passes auth user ID and empty thread ID.
	reqCtx := auth.WithUser(context.Background(), &auth.User{ID: "client-42", Email: "c42@example.com"})
	items, err := g.AnalyzeEquipmentMedia(reqCtx, nil, "Garage gym")
	if err != nil {
		t.Fatalf("AnalyzeEquipmentMedia: %v", err)
	}
	if len(items) != 1 || items[0].Name != "Kettlebell" {
		t.Fatalf("unexpected equipment items: %+v", items)
	}
	if gotAuth != "Bearer bridge-secret-token" {
		t.Fatalf("expected bridge Bearer auth, got %q", gotAuth)
	}
	if gotApp != "fitness" || gotUser != "client-42" || gotThread != "" {
		t.Fatalf("unexpected one-shot scope headers: app=%q user=%q thread=%q", gotApp, gotUser, gotThread)
	}
	if !strings.HasPrefix(gotPath, "/v1beta/models/") || !strings.HasSuffix(gotPath, ":generateContent") {
		t.Fatalf("unexpected bridge path: %q", gotPath)
	}

	// 2. Chat reply draft passes explicit trainer user ID and coaching room thread ID.
	reply, err := g.DraftTrainerReply(
		withAIScope(context.Background(), "trainer-7", "room-coaching-42"),
		[]string{"Nice work!"},
		"Client: Alex",
		"Alex: Ready for Monday",
		"Should I bump weight?",
	)
	if err != nil {
		t.Fatalf("DraftTrainerReply: %v", err)
	}
	if !strings.Contains(reply, "add 5 lb") {
		t.Fatalf("unexpected reply: %q", reply)
	}
	if gotApp != "fitness" || gotUser != "trainer-7" || gotThread != "room-coaching-42" {
		t.Fatalf("unexpected threaded scope headers: app=%q user=%q thread=%q", gotApp, gotUser, gotThread)
	}

	// 3. aithread.NewDefaultProvider(cfg) returns a non-Echo provider when agy bridge is active.
	prov := aithread.NewDefaultProvider(cfg)
	if _, isEcho := prov.(*aithread.EchoProvider); isEcho {
		t.Fatal("expected aithread.NewDefaultProvider to return pkg/ai-backed provider (not EchoProvider) when AI_PROVIDER=agy is configured")
	}
}

func TestGeminiClientFallsBackToGeminiOnBridge503(t *testing.T) {
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bridge temporarily down", http.StatusServiceUnavailable)
	}))
	defer bridge.Close()

	var geminiCalled bool
	geminiMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		geminiCalled = true
		if r.Header.Get("x-goog-api-key") != "fallback-gemini-key" {
			http.Error(w, "missing api key", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{"content": map[string]any{"parts": []map[string]any{{"text": "**What Looks Good**\nSolid hinge!"}}}},
			},
		})
	}))
	defer geminiMock.Close()

	g := &GeminiClient{
		APIKey:  "fallback-gemini-key",
		Model:   "gemini-2.5-flash",
		AppSlug: "fitness",
		AIConfig: ai.Config{
			Provider:      ai.ProviderAgy,
			BridgeURL:     bridge.URL,
			BridgeToken:   "bridge-secret",
			GeminiAPIKey:  "fallback-gemini-key",
			GeminiBaseURL: geminiMock.URL,
			AppSlug:       "fitness",
		},
		HTTPClient: bridge.Client(),
	}

	eval, err := g.EvaluateFormMedia(context.Background(), "RDL", []string{"Flat back"}, "Felt good", nil)
	if err != nil {
		t.Fatalf("expected Gemini fallback to succeed, got err: %v", err)
	}
	if !geminiCalled || !strings.Contains(eval, "Solid hinge!") {
		t.Fatalf("expected Gemini fallback response, called=%v eval=%q", geminiCalled, eval)
	}
}
