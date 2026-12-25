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

func TestPersistenceUUIDHelpers(t *testing.T) {
	u1 := newUUIDv4()
	u2 := newUUIDv4()
	if !isValidUUID(u1) || !isValidUUID(u2) {
		t.Fatalf("expected valid RFC-4122 UUIDs, got %q and %q", u1, u2)
	}
	if u1 == u2 {
		t.Fatalf("expected distinct v4 UUIDs, got %q", u1)
	}

	// Deterministic mapping for legacy non-UUID starter IDs
	s1 := toStableUUID("wkt-goblet-squat")
	s2 := toStableUUID("wkt-goblet-squat")
	if !isValidUUID(s1) || s1 != s2 {
		t.Fatalf("expected deterministic valid UUID for starter ID, got %q vs %q", s1, s2)
	}
	// Already-valid UUIDs remain identical (lowercased)
	upper := strings.ToUpper(u1)
	if got := toStableUUID(upper); got != u1 {
		t.Fatalf("expected valid UUID to normalize to lowercase %q, got %q", u1, got)
	}

	// Auth role mapping
	t.Setenv("FITNESS_ADMIN_EMAILS", "boss@example.org")
	if got := fitnessRoleFromAuthRole("member", "boss@example.org"); got != RoleAdmin {
		t.Fatalf("expected bootstrap admin email to map to admin, got %q", got)
	}
	if got := fitnessRoleFromAuthRole("member", "user@example.org"); got != RoleClient {
		t.Fatalf("expected legacy member role to map to client, got %q", got)
	}
	if got := fitnessRoleFromAuthRole("trainer", "coach@example.org"); got != RoleTrainer {
		t.Fatalf("expected trainer role to be preserved, got %q", got)
	}
	if got := fitnessRoleFromAuthRole("support", "help@example.org"); got != RoleSupport {
		t.Fatalf("expected support role to be preserved, got %q", got)
	}

	// Canonical auth.users role mapping: admin -> admin; trainer/client/support -> member.
	if got := authRoleFromFitnessRole(RoleAdmin); got != "admin" {
		t.Fatalf("expected admin -> admin, got %q", got)
	}
	for _, nonAdmin := range []string{RoleTrainer, RoleClient, RoleSupport, ""} {
		if got := authRoleFromFitnessRole(nonAdmin); got != "member" {
			t.Fatalf("expected %q -> member for auth.users, got %q", nonAdmin, got)
		}
	}
}

func TestMigration0014AuthUsersRoleContract(t *testing.T) {
	path := filepath.Join("..", "..", "db", "migrations", "0014_auth_users_role_admin_member_contract.sql")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read 0014 migration: %v", err)
	}
	sql := string(raw)
	for _, want := range []string{
		"UPDATE auth.users",
		"WHERE role NOT IN ('admin', 'member')",
		"DROP CONSTRAINT IF EXISTS users_role_check",
		"CHECK (role IN ('admin', 'member'))",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("0014 migration missing expected clause %q", want)
		}
	}
	lower := strings.ToLower(sql)
	if strings.Contains(lower, "grant ") {
		t.Fatalf("0014 migration must never grant auth schema privileges")
	}
}

func TestMigration0013SchemaAndPrivilegeHygiene(t *testing.T) {
	path := filepath.Join("..", "..", "db", "migrations", "0013_fitness_persistence_and_auth_role_sync.sql")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read 0013 migration: %v", err)
	}
	sql := string(raw)

	for _, want := range []string{
		"ALTER TABLE auth.users",
		"DROP CONSTRAINT IF EXISTS users_role_check",
		"CHECK (role IN ('admin', 'trainer', 'client', 'support', 'member'))",
		"ALTER TABLE fitness.client_equipment",
		"ADD COLUMN IF NOT EXISTS catalog_id TEXT NOT NULL DEFAULT ''",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;",
		"GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("0013 migration missing expected clause %q", want)
		}
	}

	// Zero readonly/explorer grants on auth schema
	lower := strings.ToLower(sql)
	if strings.Contains(lower, "schema auth to fitness_readonly") ||
		strings.Contains(lower, "schema auth to fitness_explorer") ||
		strings.Contains(lower, "auth.users to fitness_readonly") ||
		strings.Contains(lower, "auth.users to fitness_explorer") {
		t.Fatalf("0013 migration must never grant auth schema privileges to readonly/explorer roles")
	}
}

// TestPostgresRestartPersistence verifies full write-through Postgres persistence and
// auth.users <-> fitness.profiles role synchronization across a simulated container restart
// (two independent domain.Service instances backed by the same Postgres 16 database).
//
// Set FITNESS_TEST_DATABASE_URL (connected as the least-privilege fitness_app role against a
// Postgres 16 database with migrations 0001..0013 applied) to run this integration test.
func TestPostgresRestartPersistence(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("FITNESS_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("FITNESS_TEST_DATABASE_URL not set; skipping real Postgres restart-persistence integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open test postgres pool: %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping test postgres: %v", err)
	}

	// Reset all fitness + auth user rows for a deterministic clean-slate run.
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
		"DELETE FROM auth.sessions",
		"DELETE FROM auth.users",
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("cleanup %q failed: %v", stmt, err)
		}
	}

	// Seed 3 active users in auth.users (simulating users who signed in via Google OAuth).
	adminID := newUUIDv4()
	coachID := newUUIDv4()
	clientID := newUUIDv4()

	for _, u := range []struct {
		id, email, name, role string
	}{
		{adminID, "admin@fitness-test.example", "Admin Owner", "admin"},
		{coachID, "coach@fitness-test.example", "Coach Riley", "member"},
		{clientID, "athlete@fitness-test.example", "Athlete Casey", "member"},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO auth.users (id, google_sub, email, display_name, role, active)
			VALUES ($1::uuid, $2, $3, $4, $5, TRUE)
		`, u.id, "sub-"+u.id, u.email, u.name, u.role); err != nil {
			t.Fatalf("seed auth.users (%s): %v", u.email, err)
		}
	}

	buildApp := func() (*Service, *http.ServeMux, *config.Config, *auth.PostgresStore) {
		cfg, err := config.Load(func(k string) (string, bool) {
			m := map[string]string{
				"APP_SLUG":          "fitness",
				"APP_NAME":          "Fitness",
				"APP_PUBLIC_ORIGIN": "http://127.0.0.1:8080",
				"APP_SESSION_KEY":   strings.Repeat("k", 32),
				"AUTH_DEV_LOGIN":    "1",
				"AUTH_DEFAULT_ROLE": "member",
			}
			v, ok := m[k]
			return v, ok
		})
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		authStore := auth.NewPostgresStore(pool)
		authSvc := auth.NewService(cfg, authStore, nil)
		mux := http.NewServeMux()
		svc := Register(mux, Dependencies{
			Config: cfg,
			DB:     pool,
			Auth:   authSvc,
		})
		return svc, mux, cfg, authStore
	}

	makeCookie := func(t *testing.T, cfg *config.Config, authStore *auth.PostgresStore, userID string) *http.Cookie {
		t.Helper()
		rawToken, err := security.RandomToken("", 32)
		if err != nil {
			t.Fatalf("RandomToken: %v", err)
		}
		sess := &auth.Session{
			UserID:    userID,
			TokenHash: security.HashToken(cfg.SessionKey, rawToken),
			UserAgent: "fitness-test-agent",
			ExpiresAt: time.Now().UTC().Add(time.Hour),
		}
		if err := authStore.CreateSession(ctx, sess); err != nil {
			t.Fatalf("CreateSession(%s): %v", userID, err)
		}
		return &http.Cookie{
			Name:  cfg.SessionCookieName(),
			Value: rawToken,
			Path:  "/",
		}
	}

	doJSON := func(t *testing.T, mux *http.ServeMux, cookie *http.Cookie, method, path string, body any, wantStatus int) map[string]any {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatalf("encode %s %s: %v", method, path, err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("%s %s: got status %d, want %d; body=%s", method, path, rec.Code, wantStatus, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	// ==================== INSTANCE #1 (BEFORE RESTART) ====================
	svc1, mux1, cfg1, store1 := buildApp()

	// 1. Verify startup hydrated all 3 auth.users into fitness.profiles AND seeded starter library.
	if got := svc1.getProfile(adminID); got == nil || got.Role != RoleAdmin {
		t.Fatalf("expected admin hydrated on startup, got %+v", got)
	}
	if got := svc1.getProfile(coachID); got == nil || got.Role != RoleClient {
		t.Fatalf("expected coach initially hydrated as client, got %+v", got)
	}
	if got := svc1.getProfile(clientID); got == nil || got.Role != RoleClient {
		t.Fatalf("expected member hydrated as client, got %+v", got)
	}

	adminCookie1 := makeCookie(t, cfg1, store1, adminID)
	coachCookie1 := makeCookie(t, cfg1, store1, coachID)
	clientCookie1 := makeCookie(t, cfg1, store1, clientID)

	// 2. Admin promotes coach -> trainer (fitness.profiles='trainer', auth.users='member'),
	// promotes coach -> admin (both='admin'), then demotes back to trainer (fitness.profiles='trainer', auth.users='member'),
	// and assigns athlete -> coach.
	doJSON(t, mux1, adminCookie1, http.MethodPatch, "/api/fitness/admin/accounts/"+coachID, map[string]any{
		"role":         RoleAdmin,
		"display_name": "Coach Riley Pro",
	}, http.StatusOK)

	var dbCoachRole, dbCoachName string
	if err := pool.QueryRow(ctx, `SELECT role, display_name FROM auth.users WHERE id = $1::uuid`, coachID).Scan(&dbCoachRole, &dbCoachName); err != nil {
		t.Fatalf("query auth.users coach admin role: %v", err)
	}
	if dbCoachRole != RoleAdmin || dbCoachName != "Coach Riley Pro" {
		t.Fatalf("expected auth.users synced to admin / Coach Riley Pro, got role=%q name=%q", dbCoachRole, dbCoachName)
	}

	doJSON(t, mux1, adminCookie1, http.MethodPatch, "/api/fitness/admin/accounts/"+coachID, map[string]any{
		"role": RoleTrainer,
	}, http.StatusOK)

	if err := pool.QueryRow(ctx, `SELECT role FROM auth.users WHERE id = $1::uuid`, coachID).Scan(&dbCoachRole); err != nil {
		t.Fatalf("query auth.users coach trainer->member role: %v", err)
	}
	if dbCoachRole != "member" {
		t.Fatalf("expected non-admin trainer to keep auth.users.role='member', got %q", dbCoachRole)
	}
	var dbFitnessCoachRole string
	if err := pool.QueryRow(ctx, `SELECT role FROM fitness.profiles WHERE user_id = $1`, coachID).Scan(&dbFitnessCoachRole); err != nil {
		t.Fatalf("query fitness.profiles coach role: %v", err)
	}
	if dbFitnessCoachRole != RoleTrainer {
		t.Fatalf("expected fitness.profiles.role='trainer', got %q", dbFitnessCoachRole)
	}

	doJSON(t, mux1, adminCookie1, http.MethodPatch, "/api/fitness/admin/accounts/"+clientID, map[string]any{
		"trainer_id": coachID,
	}, http.StatusOK)

	// 2b. Brand-new user signs in via real auth.PostgresStore.UpsertUser (role='member' per users_role_check)
	// and hits GET /api/fitness/summary -> verifies auth.users INSERT (role='member') + fitness.profiles INSERT (role='client') both succeed!
	brandNewAuthUser, err := store1.UpsertUser(ctx, &auth.User{
		GoogleSub:   "sub-brand-new-" + newUUIDv4(),
		Email:       "brandnew@fitness-test.example",
		DisplayName: "Brand New Client",
		Role:        cfg1.EffectiveDefaultUserRole(), // "member"
		Active:      true,
	})
	if err != nil {
		t.Fatalf("brand-new user auth.PostgresStore.UpsertUser failed: %v", err)
	}
	if brandNewAuthUser.Role != "member" {
		t.Fatalf("expected brand-new auth.users role='member', got %q", brandNewAuthUser.Role)
	}
	brandNewCookie := makeCookie(t, cfg1, store1, brandNewAuthUser.ID)
	brandNewSummary := doJSON(t, mux1, brandNewCookie, http.MethodGet, "/api/fitness/summary", nil, http.StatusOK)
	if brandNewSummary["profile"].(map[string]any)["role"] != RoleClient {
		t.Fatalf("expected brand-new user fitness.profiles role='client', got %+v", brandNewSummary["profile"])
	}
	var brandNewFitnessRole, brandNewAuthRole string
	if err := pool.QueryRow(ctx, `SELECT role FROM fitness.profiles WHERE user_id = $1`, brandNewAuthUser.ID).Scan(&brandNewFitnessRole); err != nil {
		t.Fatalf("query brand-new user in fitness.profiles: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT role FROM auth.users WHERE id = $1::uuid`, brandNewAuthUser.ID).Scan(&brandNewAuthRole); err != nil {
		t.Fatalf("query brand-new user in auth.users: %v", err)
	}
	if brandNewAuthRole != "member" || brandNewFitnessRole != RoleClient {
		t.Fatalf("expected brand-new user auth.users='member' & fitness.profiles='client', got auth=%q fitness=%q", brandNewAuthRole, brandNewFitnessRole)
	}

	// 3. Admin pre-provisions a future trainer, then that user signs in via auth.users (role='member') -> auto-rekey!
	doJSON(t, mux1, adminCookie1, http.MethodPost, "/api/fitness/admin/accounts", map[string]any{
		"display_name": "Pending Coach",
		"email":        "pending-coach@fitness-test.example",
		"role":         RoleTrainer,
	}, http.StatusCreated)
	newCoachID := newUUIDv4()
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.users (id, google_sub, email, display_name, role, active)
		VALUES ($1::uuid, $2, $3, $4, 'member', TRUE)
	`, newCoachID, "sub-"+newCoachID, "pending-coach@fitness-test.example", "Pending Coach"); err != nil {
		t.Fatalf("insert newly signed-in user: %v", err)
	}
	// Hit /api/fitness/admin/overview -> triggers syncAuthUsersFromDB and rekeys pre-provisioned trainer!
	doJSON(t, mux1, adminCookie1, http.MethodGet, "/api/fitness/admin/overview", nil, http.StatusOK)
	var dbNewCoachAuthRole, dbNewCoachFitnessRole string
	if err := pool.QueryRow(ctx, `SELECT role FROM auth.users WHERE id = $1::uuid`, newCoachID).Scan(&dbNewCoachAuthRole); err != nil {
		t.Fatalf("query rekeyed user role in auth.users: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT role FROM fitness.profiles WHERE user_id = $1`, newCoachID).Scan(&dbNewCoachFitnessRole); err != nil {
		t.Fatalf("query rekeyed user role in fitness.profiles: %v", err)
	}
	if dbNewCoachAuthRole != "member" || dbNewCoachFitnessRole != RoleTrainer {
		t.Fatalf("expected rekeyed trainer auth.users='member' & fitness.profiles='trainer', got auth=%q fitness=%q", dbNewCoachAuthRole, dbNewCoachFitnessRole)
	}

	// 4. Trainer creates 2 private client notes and deletes 1 (tests create + delete reconciliation).
	noteKeepResp := doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/clients/"+clientID+"/notes", map[string]any{
		"body":   "Loves trail running; has a golden retriever named Max.",
		"pinned": true,
	}, http.StatusCreated)
	noteKeepID := noteKeepResp["id"].(string)

	noteDelResp := doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/clients/"+clientID+"/notes", map[string]any{
		"body": "Temporary note to delete",
	}, http.StatusCreated)
	noteDelID := noteDelResp["id"].(string)
	doJSON(t, mux1, coachCookie1, http.MethodDelete, "/api/fitness/clients/"+clientID+"/notes/"+noteDelID, nil, http.StatusOK)

	// 5. Trainer creates a manual client group with athlete member.
	grpResp := doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/groups", map[string]any{
		"name":        "Morning Strength Crew",
		"description": "6am barbell cohort",
		"client_ids":  []string{clientID},
	}, http.StatusCreated)
	groupID := grpResp["id"].(string)

	// 6. Trainer creates a custom workout assigned to the client & group.
	wktResp := doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/workouts", map[string]any{
		"title":               "Bulgarian Split Squat",
		"description":         "Single-leg strength builder",
		"category":            "Lower Body",
		"difficulty":          "intermediate",
		"visibility":          "private",
		"assign_all_clients":  false,
		"assigned_client_ids": []string{clientID},
		"assigned_group_ids":  []string{groupID},
		"coaching_cues":       []string{"Keep front shin vertical", "Control descent"},
		"required_equipment":  []string{"Dumbbells", "Bench"},
	}, http.StatusCreated)
	workoutID := wktResp["id"].(string)

	// 7. Trainer creates equipment catalog item + links client equipment, and client submits an intake scan.
	eqResp := doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/equipment", map[string]any{
		"client_id":   clientID,
		"name":        "Safety Squat Bar",
		"category":    "Free Weights",
		"description": "Cambered specialty bar for shoulder-friendly squats",
		"scope":       "private",
		"comment":     "Use padded collars",
	}, http.StatusCreated)
	catalogEqID := eqResp["catalog_item"].(map[string]any)["id"].(string)

	doJSON(t, mux1, clientCookie1, http.MethodPost, "/api/fitness/equipment/scan", map[string]any{
		"notes": "Home garage rower and landmine attachment",
	}, http.StatusCreated)

	// 8. Trainer creates a program, program entry, workout grouping with auto-progression, and recurring schedule.
	progResp := doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/programs", map[string]any{
		"client_id": clientID,
		"name":      "12-Week Hypertrophy Block",
		"goal":      "Build lower-body strength and stability",
		"statement": "Progressive overload every 2 sessions",
		"weeks":     12,
		"active":    true,
	}, http.StatusCreated)
	programID := progResp["id"].(string)

	doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/programs/plans", map[string]any{
		"client_id":  clientID,
		"program_id": programID,
		"title":      "Phase 1 Focus",
		"body":       "Prioritize depth and tempo control.",
	}, http.StatusCreated)

	pwgResp := doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/programs/"+programID+"/groups", map[string]any{
		"name":        "Lower Body Power",
		"description": "Heavy compound progression",
		"workouts": []map[string]any{
			{
				"workout_id":        workoutID,
				"workout_title":     "Bulgarian Split Squat",
				"initial_sets":      3,
				"initial_reps":      8,
				"initial_weight":    45,
				"unit":              "lb",
				"increment_every_n": 2,
				"delta_weight":      5,
			},
		},
	}, http.StatusCreated)
	pwgID := pwgResp["group"].(map[string]any)["id"].(string)

	startDate := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	rsResp := doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/programs/"+programID+"/recurring-schedules", map[string]any{
		"group_id":         pwgID,
		"name":             "Mon/Thu Split Squat Cadence",
		"days_of_week":     []string{"Mon", "Thu"},
		"start_time":       "08:00",
		"duration_minutes": 60,
		"interval_weeks":   1,
		"start_week":       1,
		"start_date":       startDate,
		"weeks":            4,
	}, http.StatusCreated)
	recSchedID := rsResp["schedule"].(map[string]any)["id"].(string)

	// 9. Create a standalone scheduled session + mark reviewed + log a workout entry.
	sesResp := doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/schedule", map[string]any{
		"program_id":       programID,
		"client_id":        clientID,
		"workout_id":       workoutID,
		"workout_title":    "Bulgarian Split Squat Day",
		"scheduled_date":   startDate,
		"start_time":       "09:30",
		"duration_minutes": 45,
		"focus_text":       "Keep torso upright",
		"primary_workouts": []map[string]any{
			{
				"workout_id":    workoutID,
				"workout_title": "Bulgarian Split Squat",
				"target_sets":   3,
				"target_reps":   8,
				"target_weight": 45,
				"unit":          "lb",
			},
		},
	}, http.StatusCreated)
	sessionID := sesResp["id"].(string)

	doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/schedule/"+sessionID+"/review", map[string]any{
		"reviewed": true,
	}, http.StatusOK)

	doJSON(t, mux1, clientCookie1, http.MethodPost, "/api/fitness/schedule/"+sessionID+"/logs", map[string]any{
		"workout_id":      workoutID,
		"workout_title":   "Bulgarian Split Squat",
		"recorded_sets":   3,
		"recorded_reps":   8,
		"recorded_weight": 50,
		"unit":            "lb",
		"completed":       true,
		"notes":           "Felt super stable!",
	}, http.StatusCreated)

	// 10. Omnichannel message, scheduled message, form check, and reminder.
	doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/messages/send", map[string]any{
		"client_id": clientID,
		"channel":   "chat",
		"subject":   "Week 1 Check-In",
		"body":      "Great job bumping to 50 lb on split squats!",
	}, http.StatusCreated)

	sendAt := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/scheduled-messages", map[string]any{
		"target_scope":      "clients",
		"target_client_ids": []string{clientID},
		"channels":          []string{"chat"},
		"subject":           "Hydration Reminder",
		"body":              "Drink 20oz water before tomorrow's lift.",
		"trigger_kind":      "fixed",
		"send_at":           sendAt,
	}, http.StatusCreated)

	doJSON(t, mux1, clientCookie1, http.MethodPost, "/api/fitness/form-checks", map[string]any{
		"workout_id":     workoutID,
		"workout_title":  "Bulgarian Split Squat",
		"session_id":     sessionID,
		"media_asset_id": "asset-video-001",
		"client_notes":   "Checking knee alignment on set 3",
	}, http.StatusCreated)

	doJSON(t, mux1, coachCookie1, http.MethodPost, "/api/fitness/reminders", map[string]any{
		"client_id":     clientID,
		"kind":          "hydration",
		"title":         "Morning Water",
		"message":       "Start the day with electrolytes.",
		"schedule_time": "07:30",
		"days_of_week":  []string{"Mon", "Wed", "Fri"},
		"channels":      []string{"push"},
		"active":        true,
	}, http.StatusCreated)

	// Verify ALL 22 fitness.* tables now contain persisted rows in Postgres!
	all22Tables := []string{
		"fitness.profiles",
		"fitness.login_history",
		"fitness.trainer_client_notes",
		"fitness.client_groups",
		"fitness.client_group_members",
		"fitness.workouts",
		"fitness.workout_assignments",
		"fitness.equipment_catalog",
		"fitness.client_equipment",
		"fitness.equipment_intake_queue",
		"fitness.programs",
		"fitness.program_entries",
		"fitness.program_workout_groups",
		"fitness.program_recurring_schedules",
		"fitness.program_history_events",
		"fitness.scheduled_sessions",
		"fitness.session_workout_logs",
		"fitness.message_threads",
		"fitness.messages",
		"fitness.scheduled_messages",
		"fitness.form_checks",
		"fitness.reminders",
	}
	for _, tbl := range all22Tables {
		var cnt int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+tbl).Scan(&cnt); err != nil {
			t.Fatalf("count rows in %s: %v", tbl, err)
		}
		if cnt < 1 {
			t.Fatalf("expected >= 1 persisted row in %s, got %d", tbl, cnt)
		}
	}

	// ==================== INSTANCE #2 (SIMULATED RESTART) ====================
	svc2, mux2, cfg2, store2 := buildApp()
	_ = svc2
	adminCookie2 := makeCookie(t, cfg2, store2, adminID)
	coachCookie2 := makeCookie(t, cfg2, store2, coachID)

	// 1. Admin overview & roles survived restart intact.
	ov2 := doJSON(t, mux2, adminCookie2, http.MethodGet, "/api/fitness/admin/overview", nil, http.StatusOK)
	trainers2 := ov2["trainers"].([]any)
	if len(trainers2) != 2 {
		t.Fatalf("after restart: expected 2 trainers (promoted coach + rekeyed pending coach), got %d (%+v)", len(trainers2), trainers2)
	}
	clients2 := ov2["clients"].([]any)
	if len(clients2) != 2 {
		t.Fatalf("after restart: expected 2 clients (assigned athlete + brand-new signed-in client), got %d", len(clients2))
	}
	var foundAthlete, foundBrandNew bool
	for _, rawC := range clients2 {
		cm := rawC.(map[string]any)
		switch cm["user_id"] {
		case clientID:
			foundAthlete = true
			if cm["trainer_id"] != coachID {
				t.Fatalf("after restart: expected athlete assigned to coach %q, got %+v", coachID, cm["trainer_id"])
			}
		case brandNewAuthUser.ID:
			foundBrandNew = true
			if cm["unlinked"] != true {
				t.Fatalf("after restart: expected brand-new client to remain unlinked, got %+v", cm)
			}
		}
	}
	if !foundAthlete || !foundBrandNew {
		t.Fatalf("after restart: missing expected clients (athlete=%v, brandNew=%v) in %+v", foundAthlete, foundBrandNew, clients2)
	}

	// 2. Trainer-only note survived restart & deleted note did NOT resurrect.
	notes2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/clients/"+clientID+"/notes", nil, http.StatusOK)
	noteList2 := notes2["notes"].([]any)
	if len(noteList2) != 1 || noteList2[0].(map[string]any)["id"] != noteKeepID {
		t.Fatalf("after restart: expected exactly 1 kept trainer note (%s), got %+v", noteKeepID, noteList2)
	}

	// 3. Manual group + member survived restart.
	dir2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/clients", nil, http.StatusOK)
	mGroups2 := dir2["manual_groups"].([]any)
	if len(mGroups2) != 1 || mGroups2[0].(map[string]any)["id"] != groupID {
		t.Fatalf("after restart: expected manual group %s, got %+v", groupID, mGroups2)
	}
	if members := mGroups2[0].(map[string]any)["client_ids"].([]any); len(members) != 1 || members[0] != clientID {
		t.Fatalf("after restart: expected group member %s, got %+v", clientID, members)
	}

	// 4. Custom workout + assignments survived restart.
	wkt2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/workouts/"+workoutID, nil, http.StatusOK)
	if wkt2["title"] != "Bulgarian Split Squat" {
		t.Fatalf("after restart: expected custom workout Bulgarian Split Squat, got %+v", wkt2)
	}

	// 5. Equipment catalog, client equipment (with catalog_id!), and intake queue survived restart.
	eq2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/equipment?client_id="+clientID, nil, http.StatusOK)
	clientEq2 := eq2["equipment"].([]any)
	if len(clientEq2) != 1 || clientEq2[0].(map[string]any)["catalog_id"] != catalogEqID {
		t.Fatalf("after restart: expected client equipment linked to catalog %s, got %+v", catalogEqID, clientEq2)
	}
	if subs2 := eq2["submissions"].([]any); len(subs2) < 1 {
		t.Fatalf("after restart: expected equipment intake submission to survive, got %+v", subs2)
	}

	// 6. Program, entries, workout grouping, recurring schedule, and history survived restart.
	ws2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/programs/"+programID+"/workspace", nil, http.StatusOK)
	if ws2["program"].(map[string]any)["name"] != "12-Week Hypertrophy Block" {
		t.Fatalf("after restart: unexpected program payload %+v", ws2["program"])
	}
	if pGroups2 := ws2["workout_groups"].([]any); len(pGroups2) != 1 || pGroups2[0].(map[string]any)["id"] != pwgID {
		t.Fatalf("after restart: expected workout group %s, got %+v", pwgID, pGroups2)
	}
	if rScheds2 := ws2["recurring_schedules"].([]any); len(rScheds2) != 1 || rScheds2[0].(map[string]any)["id"] != recSchedID {
		t.Fatalf("after restart: expected recurring schedule %s, got %+v", recSchedID, rScheds2)
	}
	if hist2 := ws2["history"].([]any); len(hist2) < 2 {
		t.Fatalf("after restart: expected program history events, got %+v", hist2)
	}

	// 7. Scheduled session (with trainer_reviewed=true) + workout log survived restart.
	sesDetail2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/schedule/"+sessionID, nil, http.StatusOK)
	sesObj2 := sesDetail2["session"].(map[string]any)
	if sesObj2["trainer_reviewed"] != true {
		t.Fatalf("after restart: expected session trainer_reviewed=true, got %+v", sesObj2["trainer_reviewed"])
	}
	logs2 := sesDetail2["logs"].([]any)
	if len(logs2) != 1 || logs2[0].(map[string]any)["recorded_weight"].(float64) != 50 {
		t.Fatalf("after restart: expected logged weight 50 lb, got %+v", logs2)
	}

	// 8. Messages, scheduled messages, form checks, and reminders survived restart.
	msgs2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/messages?client_id="+clientID, nil, http.StatusOK)
	if threads2 := msgs2["threads"].([]any); len(threads2) != 1 {
		t.Fatalf("after restart: expected 1 message thread, got %+v", threads2)
	}
	smsgs2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/scheduled-messages", nil, http.StatusOK)
	if list := smsgs2["scheduled_messages"].([]any); len(list) != 1 {
		t.Fatalf("after restart: expected 1 scheduled message, got %+v", list)
	}
	fcs2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/form-checks?client_id="+clientID, nil, http.StatusOK)
	if list := fcs2["form_checks"].([]any); len(list) != 1 {
		t.Fatalf("after restart: expected 1 form check, got %+v", list)
	}
	rems2 := doJSON(t, mux2, coachCookie2, http.MethodGet, "/api/fitness/reminders?client_id="+clientID, nil, http.StatusOK)
	if list := rems2["reminders"].([]any); len(list) != 1 {
		t.Fatalf("after restart: expected 1 reminder, got %+v", list)
	}
}
