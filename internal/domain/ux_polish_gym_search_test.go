package domain

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
)

func newUXPolishTestServer(t *testing.T) (*Service, *auth.Service, *http.ServeMux) {
	t.Helper()
	cfg, err := config.Load(func(k string) (string, bool) {
		m := map[string]string{
			"APP_SLUG":            "fitness",
			"APP_NAME":            "Fitness",
			"APP_PUBLIC_ORIGIN":   "http://127.0.0.1:8080",
			"APP_SESSION_KEY":     strings.Repeat("u", 32),
			"AUTH_DEV_LOGIN":      "1",
			"AUTH_DEFAULT_ROLE":   "member",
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
	mux := http.NewServeMux()
	authMux := http.NewServeMux()
	authSvc.RegisterRoutes(authMux)
	svc := Register(mux, Dependencies{
		Config: cfg,
		Auth:   authSvc,
	})
	svc.MountProtectedAuthRoutes(mux, authMux)
	return svc, authSvc, mux
}

func doAuthRequestWithOrigin(t *testing.T, handler http.Handler, method, path string, cookie *http.Cookie, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestPlatformProfilePatchSyncsFitnessProfile(t *testing.T) {
	_, authSvc, mux := newUXPolishTestServer(t)

	// 1. Trainer logs in and pre-invites a client by phone number.
	trainerCookie, _ := devLoginCookie(t, authSvc, "coach-sync@example.com", "Coach Sync", RoleTrainer)
	invRec := doAuthRequestWithOrigin(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name": "Invited Client",
		"phone_number": "555-234-9876",
	})
	if invRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on invite, got %d: %s", invRec.Code, invRec.Body.String())
	}

	// 2. Client logs in (starts unlinked since email didn't match invite yet).
	clientCookie, _ := devLoginCookie(t, authSvc, "client-sync@example.com", "Original Name", "member")
	sumBefore := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/summary", clientCookie, nil)
	if sumBefore.Code != http.StatusOK {
		t.Fatalf("expected 200 on summary, got %d: %s", sumBefore.Code, sumBefore.Body.String())
	}

	// 3. Client updates profile ONLY via platform PATCH /api/me/profile (single source of truth).
	patchRec := doAuthRequestWithOrigin(t, mux, http.MethodPatch, "/api/me/profile", clientCookie, map[string]any{
		"display_name": "Jordan Updated",
		"phone":        "+1 (555) 234-9876",
		"address":      "742 Evergreen Ter, Austin, TX 78701",
		"about_me":     "Training for a half marathon",
		"timezone":     "America/Chicago",
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PATCH /api/me/profile, got %d: %s", patchRec.Code, patchRec.Body.String())
	}

	// 4. Verify fitness.profiles immediately reflects display_name, phone_number, address,
	// onboarding profile completion, and auto-assignment via phone invite!
	acctRec := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/account", clientCookie, nil)
	if acctRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/fitness/account, got %d: %s", acctRec.Code, acctRec.Body.String())
	}
	var acctResp struct {
		Account Profile `json:"account"`
	}
	if err := json.Unmarshal(acctRec.Body.Bytes(), &acctResp); err != nil {
		t.Fatalf("decode account: %v", err)
	}
	if acctResp.Account.DisplayName != "Jordan Updated" {
		t.Fatalf("expected display_name synced to 'Jordan Updated', got %q", acctResp.Account.DisplayName)
	}
	if acctResp.Account.PhoneNumber != "+1 (555) 234-9876" {
		t.Fatalf("expected phone_number synced, got %q", acctResp.Account.PhoneNumber)
	}
	if acctResp.Account.Address != "742 Evergreen Ter, Austin, TX 78701" {
		t.Fatalf("expected address synced, got %q", acctResp.Account.Address)
	}
	if acctResp.Account.Unlinked || acctResp.Account.TrainerID == "" {
		t.Fatalf("expected phone invite auto-assignment after PATCH /api/me/profile, got unlinked=%v trainer_id=%q", acctResp.Account.Unlinked, acctResp.Account.TrainerID)
	}

	// 5. Verify trainer sees the updated client name/phone in their roster immediately.
	rosterRec := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/clients", trainerCookie, nil)
	if rosterRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/fitness/clients, got %d", rosterRec.Code)
	}
	var rosterResp struct {
		MyClients []ClientRosterEntry `json:"my_clients"`
	}
	if err := json.Unmarshal(rosterRec.Body.Bytes(), &rosterResp); err != nil {
		t.Fatalf("decode roster: %v", err)
	}
	found := false
	for _, c := range rosterResp.MyClients {
		if c.DisplayName == "Jordan Updated" && c.PhoneNumber == "+1 (555) 234-9876" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected trainer roster to reflect synced client name & phone, got %+v", rosterResp.MyClients)
	}

	// 6. Verify onboarding checklist profile step is now complete.
	sumAfter := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/summary", clientCookie, nil)
	var sumResp struct {
		Onboarding *OnboardingStatus `json:"onboarding"`
	}
	if err := json.Unmarshal(sumAfter.Body.Bytes(), &sumResp); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if sumResp.Onboarding == nil || !sumResp.Onboarding.ProfileComplete {
		t.Fatalf("expected onboarding profile_complete=true after PATCH /api/me/profile, got %+v", sumResp.Onboarding)
	}
}

func TestGymSearchNominatimAutocomplete(t *testing.T) {
	svc, authSvc, mux := newUXPolishTestServer(t)

	// 1. Unauthenticated requests must be rejected with 401.
	unauthRec := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/gyms/search?q=Planet+Fitness", nil, nil)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated gym search, got %d", unauthRec.Code)
	}

	// 2. Authenticated client with saved profile address gets locality-biased Nominatim search.
	clientCookie, _ := devLoginCookie(t, authSvc, "gym-seeker@example.com", "Sam Seeker", "member")
	patchRec := doAuthRequestWithOrigin(t, mux, http.MethodPatch, "/api/me/profile", clientCookie, map[string]any{
		"display_name": "Sam Seeker",
		"address":      "123 Oak St, Denver, CO 80202",
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("setup profile patch failed: %d %s", patchRec.Code, patchRec.Body.String())
	}

	var (
		capturedUA      string
		capturedQuery   string
		capturedViewbox string
		upstreamCalls   atomic.Int32
		failUpstream    atomic.Bool
	)
	mockNominatim := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		capturedUA = r.Header.Get("User-Agent")
		capturedQuery = r.URL.Query().Get("q")
		capturedViewbox = r.URL.Query().Get("viewbox")
		if failUpstream.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"name":         "Planet Fitness",
				"display_name": "Planet Fitness, 500 16th St, Denver, CO 80202, United States",
				"lat":          "39.7441234",
				"lon":          "-104.9912345",
				"address": map[string]string{
					"house_number": "500",
					"road":         "16th St",
					"city":         "Denver",
					"state":        "Colorado",
					"postcode":     "80202",
				},
			},
			// Duplicate entry should be deduplicated cleanly.
			{
				"name":         "Planet Fitness",
				"display_name": "Planet Fitness, 500 16th St, Denver, CO 80202, United States",
				"lat":          "39.7441234",
				"lon":          "-104.9912345",
				"address": map[string]string{
					"house_number": "500",
					"road":         "16th St",
					"city":         "Denver",
					"state":        "Colorado",
					"postcode":     "80202",
				},
			},
		})
	}))
	defer mockNominatim.Close()

	svc.SetGymSearchClient(mockNominatim.Client(), mockNominatim.URL)

	// Search with saved profile address locality + GPS coordinates.
	rec := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/gyms/search?q=Planet+Fitness&lat=39.7392&lng=-104.9903", clientCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on gym search, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(capturedUA, "FitnessCoachingApp/") {
		t.Fatalf("expected compliant User-Agent header, got %q", capturedUA)
	}
	if !strings.Contains(capturedQuery, "Denver, CO 80202") {
		t.Fatalf("expected saved city/state/ZIP locality appended to query (without street number), got %q", capturedQuery)
	}
	if strings.Contains(capturedQuery, "123 Oak St") {
		t.Fatalf("expected street address stripped from locality hint, got %q", capturedQuery)
	}
	if capturedViewbox == "" {
		t.Fatalf("expected viewbox param when lat/lng supplied")
	}

	var searchResp struct {
		Results []GymSearchResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &searchResp); err != nil {
		t.Fatalf("decode search response: %v", err)
	}
	if len(searchResp.Results) != 1 {
		t.Fatalf("expected 1 deduplicated result, got %d: %+v", len(searchResp.Results), searchResp.Results)
	}
	got := searchResp.Results[0]
	if got.Name != "Planet Fitness" || got.Address != "500 16th St, Denver, Colorado 80202" {
		t.Fatalf("unexpected result mapping: %+v", got)
	}
	if got.Lat < 39.74 || got.Lat > 39.75 || got.Lng > -104.99 || got.Lng < -105.0 {
		t.Fatalf("unexpected coordinates: lat=%v lng=%v", got.Lat, got.Lng)
	}

	// Repeat identical query should hit cache without calling upstream again.
	callsBeforeCache := upstreamCalls.Load()
	recCached := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/gyms/search?q=Planet+Fitness&lat=39.7392&lng=-104.9903", clientCookie, nil)
	if recCached.Code != http.StatusOK {
		t.Fatalf("expected 200 on cached search, got %d", recCached.Code)
	}
	if upstreamCalls.Load() != callsBeforeCache {
		t.Fatalf("expected cached search to skip upstream Nominatim call")
	}

	// 3. Offline / upstream 503 returns graceful 200 fallback with degraded=true and empty results.
	failUpstream.Store(true)
	recDegraded := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/gyms/search?q=YMCA+Central", clientCookie, nil)
	if recDegraded.Code != http.StatusOK {
		t.Fatalf("expected graceful 200 fallback on upstream 503, got %d: %s", recDegraded.Code, recDegraded.Body.String())
	}
	var degradedResp struct {
		Results  []GymSearchResult `json:"results"`
		Degraded bool              `json:"degraded"`
	}
	if err := json.Unmarshal(recDegraded.Body.Bytes(), &degradedResp); err != nil {
		t.Fatalf("decode degraded response: %v", err)
	}
	if !degradedResp.Degraded || len(degradedResp.Results) != 0 {
		t.Fatalf("expected degraded=true with empty results, got %+v", degradedResp)
	}

	// 4. Lightweight per-user rate limit enforces 429 Too Many Requests.
	failUpstream.Store(false)
	svc.SetGymSearchRateLimit(2, time.Minute)
	for i := 0; i < 2; i++ {
		r := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/gyms/search?q=Gold+Gym", clientCookie, nil)
		if r.Code != http.StatusOK {
			t.Fatalf("call %d expected 200, got %d", i+1, r.Code)
		}
	}
	rLimited := doAuthRequestWithOrigin(t, mux, http.MethodGet, "/api/fitness/gyms/search?q=Gold+Gym", clientCookie, nil)
	if rLimited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 3rd request over rate limit, got %d: %s", rLimited.Code, rLimited.Body.String())
	}
}
