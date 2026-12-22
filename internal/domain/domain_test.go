package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/chat"
	"github.com/jaymart1983/modular-web-app-platform/pkg/comms"
	"github.com/jaymart1983/modular-web-app-platform/pkg/config"
	"github.com/jaymart1983/modular-web-app-platform/pkg/mcp"
	"github.com/jaymart1983/modular-web-app-platform/pkg/media"
	"github.com/jaymart1983/modular-web-app-platform/pkg/notify"
	"github.com/jaymart1983/modular-web-app-platform/pkg/rtc"
	"github.com/jaymart1983/modular-web-app-platform/pkg/sse"
)

func newTestStack(t *testing.T) (*http.ServeMux, *Service, *chat.Service, *comms.Service, *auth.Service) {
	t.Helper()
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
	broker := sse.NewBroker()
	mediaStore, err := media.NewStore(cfg, t.TempDir(), 25<<20)
	if err != nil {
		t.Fatal(err)
	}
	chatSvc := chat.NewService(broker)
	commsSvc := comms.NewService(cfg, nil)
	rtcSvc := rtc.NewService(cfg, broker)
	notifySvc := notify.NewService(broker, "")

	mux := http.NewServeMux()
	svc := Register(mux, Dependencies{
		Config: cfg,
		Auth:   authSvc,
		MCP:    mcpSrv,
		Media:  mediaStore,
		Chat:   chatSvc,
		Comms:  commsSvc,
		RTC:    rtcSvc,
		Notify: notifySvc,
	})
	return mux, svc, chatSvc, commsSvc, authSvc
}

func TestSummaryRequiresAuth(t *testing.T) {
	mux, _, _, _, _ := newTestStack(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/fitness/summary", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", rec.Code)
	}
}

func TestInboundSMSRoutesToChatAndTriggersAIDraft(t *testing.T) {
	_, svc, chatSvc, commsSvc, _ := newTestStack(t)

	// Register a client profile with a phone number (ai_auto_reply defaults to false -> draft).
	client := svc.ensureProfile(&auth.User{
		ID:          "client-1",
		Email:       "client@example.com",
		DisplayName: "Jamie",
		Role:        "user",
	})
	svc.mu.Lock()
	svc.profiles[client.UserID].PhoneNumber = "+15551234567"
	svc.mu.Unlock()

	commsSvc.SimulateInbound(context.Background(), comms.InboundMessage{
		Channel:  comms.ChannelSMS,
		Provider: "telnyx",
		From:     "+15551234567",
		Body:     "Finished my water goal, can we adjust squats today?",
	})

	// Wait briefly for async hooks to post message + AI draft.
	deadline := time.Now().Add(2 * time.Second)
	rooms := chatSvc.ListRoomsForUser("client-1", true)
	if len(rooms) == 0 {
		t.Fatal("expected coaching room to exist")
	}
	roomID := rooms[0].ID

	var msgs []*chat.Message
	for time.Now().Before(deadline) {
		msgs = chatSvc.ListMessages(roomID, true)
		if len(msgs) >= 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(msgs) < 2 {
		t.Fatalf("expected client SMS message + AI draft reply, got %d message(s)", len(msgs))
	}
	if msgs[0].Channel != "sms" || msgs[0].SenderRole != "client" {
		t.Fatalf("unexpected first message: %+v", msgs[0])
	}
	if msgs[1].Status != "draft" || !msgs[1].AIGenerated {
		t.Fatalf("expected second message to be an AI draft, got: %+v", msgs[1])
	}
}

func TestEquipmentScanAndFormCheckFallback(t *testing.T) {
	_, svc, _, _, _ := newTestStack(t)
	detected, err := svc.gemini.AnalyzeEquipmentMedia(context.Background(), nil, "home garage gym")
	if err != nil || len(detected) == 0 {
		t.Fatalf("expected detected equipment items, got %v, err=%v", detected, err)
	}
	eval, err := svc.gemini.EvaluateFormMedia(context.Background(), "Goblet Squat", []string{"chest up"}, "felt good", nil)
	if err != nil || !strings.Contains(eval, "Goblet Squat") {
		t.Fatalf("unexpected form evaluation: %q, err=%v", eval, err)
	}

	// Verify JSON serialization of workout starter library.
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(svc.workouts); err != nil {
		t.Fatalf("encode workouts: %v", err)
	}
}

func TestMultiTrainerSharingAndEquipmentFilter(t *testing.T) {
	_, svc, _, _, _ := newTestStack(t)

	trainerA := svc.ensureProfile(&auth.User{ID: "trainer-a", Email: "a@example.com", DisplayName: "Coach A", Role: "admin"})
	trainerB := svc.ensureProfile(&auth.User{ID: "trainer-b", Email: "b@example.com", DisplayName: "Coach B", Role: "admin"})

	// Trainer A creates Client 1 (auto-assigned to Trainer A).
	svc.mu.Lock()
	svc.profiles["cli-1"] = &Profile{
		UserID:      "cli-1",
		DisplayName: "Jordan",
		Role:        "client",
		TrainerID:   trainerA.UserID,
		StatusBadge: "On Track",
	}
	svc.equipment["eq-1"] = &EquipmentItem{
		ID:       "eq-1",
		ClientID: "cli-1",
		Name:     "Adjustable Dumbbells",
		Category: "Free Weights",
	}
	svc.mu.Unlock()

	if !svc.canAccessClient(trainerA, "cli-1") {
		t.Fatal("managing trainer A must have access to cli-1")
	}
	if svc.canAccessClient(trainerB, "cli-1") {
		t.Fatal("unshared trainer B must NOT have access to cli-1")
	}

	// Share cli-1 with Trainer B.
	svc.mu.Lock()
	svc.profiles["cli-1"].SharedWithTrainerIDs = []string{trainerB.UserID}
	svc.mu.Unlock()
	if !svc.canAccessClient(trainerB, "cli-1") {
		t.Fatal("shared trainer B should now have access to cli-1")
	}

	// Verify equipment matching: client has Dumbbells (no Bench), so RDL + Push-Up match, Incline Press (needs Bench) does not!
	clientEquip := []*EquipmentItem{{Name: "Adjustable Dumbbells", Category: "Free Weights"}}
	if !workoutMatchesClientEquipment(svc.workouts["wkt-db-rdl"], clientEquip) {
		t.Fatal("expected Dumbbell RDL to match Adjustable Dumbbells")
	}
	if !workoutMatchesClientEquipment(svc.workouts["wkt-bodyweight-pushup"], clientEquip) {
		t.Fatal("expected bodyweight Push-Up to always match")
	}
	if workoutMatchesClientEquipment(svc.workouts["wkt-incline-press"], clientEquip) {
		t.Fatal("expected Incline Dumbbell Press (requires Bench) to NOT match without a bench")
	}
}
