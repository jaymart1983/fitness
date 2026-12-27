package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
)

const (
	defaultNominatimBaseURL = "https://nominatim.openstreetmap.org"
	gymSearchUserAgent      = "FitnessCoachingApp/0.10.2 (+https://github.com/jaymart1983/fitness)"
	gymSearchRateWindow     = time.Minute
	gymSearchRateLimit      = 20
	gymSearchCacheTTL       = 5 * time.Minute
	gymSearchTimeout        = 4 * time.Second
)

// GymSearchResult is a normalized local gym suggestion returned to the My Gym autocomplete UI.
type GymSearchResult struct {
	Name    string  `json:"name"`
	Address string  `json:"address"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
}

type gymSearchCacheEntry struct {
	results   []GymSearchResult
	expiresAt time.Time
}

type gymSearchService struct {
	mu         sync.Mutex
	httpClient *http.Client
	baseURL    string
	rateLimit  int
	rateWindow time.Duration
	hits       map[string][]time.Time
	cache      map[string]gymSearchCacheEntry
}

func newGymSearchService() *gymSearchService {
	return &gymSearchService{
		httpClient: &http.Client{Timeout: gymSearchTimeout},
		baseURL:    defaultNominatimBaseURL,
		rateLimit:  gymSearchRateLimit,
		rateWindow: gymSearchRateWindow,
		hits:       make(map[string][]time.Time),
		cache:      make(map[string]gymSearchCacheEntry),
	}
}

// SetGymSearchClient overrides the HTTP client and base URL used for Nominatim gym search (primarily for tests).
func (s *Service) SetGymSearchClient(client *http.Client, baseURL string) {
	if s.gymSearch == nil {
		s.gymSearch = newGymSearchService()
	}
	s.gymSearch.mu.Lock()
	defer s.gymSearch.mu.Unlock()
	if client != nil {
		s.gymSearch.httpClient = client
	}
	if strings.TrimSpace(baseURL) != "" {
		s.gymSearch.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	}
	s.gymSearch.cache = make(map[string]gymSearchCacheEntry)
}

// SetGymSearchRateLimit configures the per-user/IP rate limit window (primarily for tests).
func (s *Service) SetGymSearchRateLimit(limit int, window time.Duration) {
	if s.gymSearch == nil {
		s.gymSearch = newGymSearchService()
	}
	s.gymSearch.mu.Lock()
	defer s.gymSearch.mu.Unlock()
	if limit > 0 {
		s.gymSearch.rateLimit = limit
	}
	if window > 0 {
		s.gymSearch.rateWindow = window
	}
	s.gymSearch.hits = make(map[string][]time.Time)
}

func (g *gymSearchService) allow(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	cutoff := now.Add(-g.rateWindow)
	prev := g.hits[key]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= g.rateLimit {
		g.hits[key] = kept
		return false
	}
	kept = append(kept, now)
	g.hits[key] = kept
	return true
}

func (g *gymSearchService) getCached(cacheKey string, now time.Time) ([]GymSearchResult, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.cache[cacheKey]
	if !ok || now.After(entry.expiresAt) {
		if ok {
			delete(g.cache, cacheKey)
		}
		return nil, false
	}
	out := make([]GymSearchResult, len(entry.results))
	copy(out, entry.results)
	return out, true
}

func (g *gymSearchService) setCached(cacheKey string, results []GymSearchResult, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.cache) > 256 {
		for k, v := range g.cache {
			if now.After(v.expiresAt) {
				delete(g.cache, k)
			}
		}
	}
	cp := make([]GymSearchResult, len(results))
	copy(cp, results)
	g.cache[cacheKey] = gymSearchCacheEntry{
		results:   cp,
		expiresAt: now.Add(gymSearchCacheTTL),
	}
}

func (s *Service) registerGymSearchRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth
	mux.Handle("GET /api/fitness/gyms/search", reqAuth(http.HandlerFunc(s.handleGymSearch)))
}

func (s *Service) handleGymSearch(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	prof := s.ensureProfileWithRequest(u, r)

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 {
		writeJSON(w, http.StatusOK, map[string]any{
			"query":   q,
			"results": []GymSearchResult{},
		})
		return
	}
	if len(q) > 120 {
		q = q[:120]
	}

	rateKey := prof.UserID
	if rateKey == "" {
		rateKey = clientIPForRateLimit(r)
	}
	now := time.Now().UTC()
	if !s.gymSearch.allow(rateKey, now) {
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":   "rate_limited",
			"message": "Too many gym searches right now. Please wait a moment or enter your gym manually.",
			"results": []GymSearchResult{},
		})
		return
	}

	near := strings.TrimSpace(r.URL.Query().Get("near"))
	if near == "" {
		savedAddr := strings.TrimSpace(prof.Address)
		if savedAddr == "" && u != nil {
			savedAddr = strings.TrimSpace(u.Profile.Address)
		}
		near = extractLocalityHint(savedAddr)
	} else {
		near = extractLocalityHint(near)
	}

	var (
		hasCoords bool
		lat, lng  float64
	)
	if rawLat, rawLng := strings.TrimSpace(r.URL.Query().Get("lat")), strings.TrimSpace(r.URL.Query().Get("lng")); rawLat != "" && rawLng != "" {
		if parsedLat, err1 := strconv.ParseFloat(rawLat, 64); err1 == nil {
			if parsedLng, err2 := strconv.ParseFloat(rawLng, 64); err2 == nil {
				if parsedLat >= -90 && parsedLat <= 90 && parsedLng >= -180 && parsedLng <= 180 {
					lat, lng, hasCoords = parsedLat, parsedLng, true
				}
			}
		}
	}

	cacheKey := strings.ToLower(q) + "|" + strings.ToLower(near)
	if hasCoords {
		cacheKey += fmt.Sprintf("|%.2f,%.2f", lat, lng)
	}
	if cached, ok := s.gymSearch.getCached(cacheKey, now); ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"query":   q,
			"near":    near,
			"results": cached,
			"cached":  true,
		})
		return
	}

	queryText := q
	appendedNear := false
	if near != "" && !queryContainsLocality(q, near) {
		queryText = q + " " + near
		appendedNear = true
	}

	results, err := s.queryNominatim(r.Context(), queryText, hasCoords, lat, lng)
	if err == nil && len(results) == 0 && appendedNear {
		// Fall back once to the plain query if appending the user's city/state returned zero matches.
		results, err = s.queryNominatim(r.Context(), q, hasCoords, lat, lng)
	}
	if err != nil {
		if s.deps.Logger != nil {
			s.deps.Logger.Warn("fitness.gym_search.upstream_unavailable", "err", err)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"query":    q,
			"near":     near,
			"results":  []GymSearchResult{},
			"degraded": true,
			"message":  "Gym search is temporarily unavailable; you can still enter your gym manually.",
		})
		return
	}

	s.gymSearch.setCached(cacheKey, results, now)
	writeJSON(w, http.StatusOK, map[string]any{
		"query":   q,
		"near":    near,
		"results": results,
	})
}

type nominatimPlace struct {
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name"`
	Lat         string            `json:"lat"`
	Lon         string            `json:"lon"`
	Address     map[string]string `json:"address"`
}

func (s *Service) queryNominatim(ctx context.Context, query string, hasCoords bool, lat, lng float64) ([]GymSearchResult, error) {
	s.gymSearch.mu.Lock()
	client := s.gymSearch.httpClient
	baseURL := s.gymSearch.baseURL
	s.gymSearch.mu.Unlock()

	params := url.Values{}
	params.Set("q", query)
	params.Set("format", "jsonv2")
	params.Set("addressdetails", "1")
	params.Set("limit", "6")
	params.Set("dedupe", "1")
	if hasCoords {
		// ~50 km local bias box (left=minLon, top=maxLat, right=maxLon, bottom=minLat), unbounded so global fallback works.
		minLon := math.Max(-180, lng-0.55)
		maxLon := math.Min(180, lng+0.55)
		minLat := math.Max(-90, lat-0.45)
		maxLat := math.Min(90, lat+0.45)
		params.Set("viewbox", fmt.Sprintf("%.5f,%.5f,%.5f,%.5f", minLon, maxLat, maxLon, minLat))
		params.Set("bounded", "0")
	}

	reqCtx, cancel := context.WithTimeout(ctx, gymSearchTimeout)
	defer cancel()

	endpoint := baseURL + "/search?" + params.Encode()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", gymSearchUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nominatim returned status %d", resp.StatusCode)
	}

	var places []nominatimPlace
	if err := json.NewDecoder(resp.Body).Decode(&places); err != nil {
		return nil, err
	}

	out := make([]GymSearchResult, 0, len(places))
	seen := make(map[string]bool)
	for _, p := range places {
		pLat, err1 := strconv.ParseFloat(strings.TrimSpace(p.Lat), 64)
		pLng, err2 := strconv.ParseFloat(strings.TrimSpace(p.Lon), 64)
		if err1 != nil || err2 != nil {
			continue
		}
		name := strings.TrimSpace(p.Name)
		if name == "" && p.DisplayName != "" {
			name = strings.TrimSpace(strings.Split(p.DisplayName, ",")[0])
		}
		if name == "" {
			continue
		}
		addr := formatNominatimAddress(name, p)
		dedupeKey := strings.ToLower(name + "|" + addr)
		if seen[dedupeKey] {
			continue
		}
		seen[dedupeKey] = true
		out = append(out, GymSearchResult{
			Name:    name,
			Address: addr,
			Lat:     math.Round(pLat*1e6) / 1e6,
			Lng:     math.Round(pLng*1e6) / 1e6,
		})
	}
	return out, nil
}

func formatNominatimAddress(name string, p nominatimPlace) string {
	if len(p.Address) > 0 {
		street := strings.TrimSpace(strings.TrimSpace(p.Address["house_number"]) + " " + strings.TrimSpace(p.Address["road"]))
		city := firstNonEmptyPart(
			p.Address["city"],
			p.Address["town"],
			p.Address["village"],
			p.Address["hamlet"],
			p.Address["suburb"],
		)
		state := strings.TrimSpace(p.Address["state"])
		postcode := strings.TrimSpace(p.Address["postcode"])

		var parts []string
		if street != "" {
			parts = append(parts, street)
		}
		if city != "" {
			parts = append(parts, city)
		}
		stateZip := strings.TrimSpace(strings.TrimSpace(state + " " + postcode))
		if stateZip != "" {
			parts = append(parts, stateZip)
		}
		if len(parts) > 0 {
			return strings.Join(parts, ", ")
		}
	}
	disp := strings.TrimSpace(p.DisplayName)
	prefix := name + ","
	if strings.HasPrefix(strings.ToLower(disp), strings.ToLower(prefix)) {
		disp = strings.TrimSpace(disp[len(prefix):])
	}
	return disp
}

func firstNonEmptyPart(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

var streetLeadingDigitsRe = regexp.MustCompile(`^\d+[A-Za-z]?\s+`)

// extractLocalityHint extracts a privacy-safe city/state/ZIP locality bias from a full address
// (dropping street-number line when comma- or newline-separated).
func extractLocalityHint(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if strings.Contains(s, "\n") {
		lines := strings.Split(s, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			line := strings.TrimSpace(lines[i])
			if line != "" {
				return line
			}
		}
	}
	parts := strings.Split(s, ",")
	if len(parts) >= 2 && streetLeadingDigitsRe.MatchString(strings.TrimSpace(parts[0])) {
		rest := make([]string, 0, len(parts)-1)
		for _, part := range parts[1:] {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				rest = append(rest, trimmed)
			}
		}
		if len(rest) > 0 {
			return strings.Join(rest, ", ")
		}
	}
	return s
}

func queryContainsLocality(q, near string) bool {
	lq := strings.ToLower(q)
	for _, part := range strings.Split(near, ",") {
		tok := strings.ToLower(strings.TrimSpace(part))
		if len(tok) >= 4 && strings.Contains(lq, tok) {
			return true
		}
	}
	return false
}

func clientIPForRateLimit(r *http.Request) string {
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); fwd != "" {
		return strings.TrimSpace(strings.Split(fwd, ",")[0])
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}
