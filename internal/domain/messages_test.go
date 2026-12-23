package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/comms"
)

type spyCommsProvider struct {
	mu   sync.Mutex
	name string
	sent []comms.OutboundMessage
}

func (p *spyCommsProvider) Name() string { return p.name }

func (p *spyCommsProvider) Send(_ context.Context, msg comms.OutboundMessage) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, msg)
	return "ext-" + newID()[:8], nil
}

func (p *spyCommsProvider) Sent() []comms.OutboundMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]comms.OutboundMessage(nil), p.sent...)
}

func (p *spyCommsProvider) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = nil
}

func devLoginUser(t *testing.T, authSvc *auth.Service, email, displayName, role string) (*auth.User, *http.Cookie) {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{
		"email":        email,
		"display_name": displayName,
		"role":         role,
	})
	req := httptest.NewRequest(http.MethodPost, "/auth/dev/login", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	authSvc.HandleDevLogin(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dev login failed (%d): %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		User auth.User `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode dev login response: %v", err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie")
	}
	return &resp.User, cookies[0]
}

func doJSONReq(t *testing.T, mux *http.ServeMux, method, path string, cookie *http.Cookie, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var body *bytes.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		body = bytes.NewReader(raw)
	} else {
		body = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestMessageOutboundEmailFormatAndAntiSpamRejection(t *testing.T) {
	mux, svc, _, _, authSvc := newTestStack(t)

	// Configure a public origin host to verify coach+<slug>@<host> formatting.
	svc.deps.Config.PublicOrigin = "https://fitness.example.org"

	trainerUser, trainerCookie := devLoginUser(t, authSvc, "coach@example.org", "Coach Alex Rivera", "admin")
	trainer := svc.ensureProfile(trainerUser)
	gotAddr := svc.trainerOutboundEmail(trainer)
	wantAddr := "coach+coach-alex-rivera@fitness.example.org"
	if gotAddr != wantAddr {
		t.Fatalf("expected trainer outbound email %q, got %q", wantAddr, gotAddr)
	}

	// Register one real client.
	clientUser := &auth.User{ID: "cli-registered", Email: "jordan@example.org", DisplayName: "Jordan", Role: "member"}
	svc.ensureProfile(clientUser)
	svc.mu.Lock()
	svc.profiles[clientUser.ID].TrainerID = trainer.UserID
	svc.profiles[clientUser.ID].Unlinked = false
	svc.mu.Unlock()

	// 1) Unknown / spam sender MUST be rejected and dropped (HTTP 403, zero threads created).
	spamRec := doJSONReq(t, mux, http.MethodPost, "/api/fitness/messages/inbound", trainerCookie, map[string]any{
		"channel": "email",
		"from":    "Spam Bot <spammer@untrusted.invalid>",
		"to":      wantAddr,
		"subject": "Buy supplements now",
		"body":    "Discount offer",
	})
	if spamRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unregistered inbound email sender, got %d: %s", spamRec.Code, spamRec.Body.String())
	}
	svc.mu.RLock()
	if len(svc.messageThreads) != 0 {
		svc.mu.RUnlock()
		t.Fatalf("expected 0 threads after spam rejection, got %d", len(svc.messageThreads))
	}
	svc.mu.RUnlock()

	// 2) Registered client email MUST be accepted into Email thread.
	okRec := doJSONReq(t, mux, http.MethodPost, "/api/fitness/messages/inbound", trainerCookie, map[string]any{
		"channel": "email",
		"from":    "Jordan <JORDAN@example.org>",
		"to":      wantAddr,
		"subject": "Check-in",
		"body":    "Knee feels much better today!",
	})
	if okRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for registered client email, got %d: %s", okRec.Code, okRec.Body.String())
	}
	var res InboundResult
	if err := json.Unmarshal(okRec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode inbound result: %v", err)
	}
	if !res.Accepted || res.RoutedChannel != "email" || res.Message == nil {
		t.Fatalf("unexpected inbound result: %+v", res)
	}
}

func TestMessageOptOutEnforcementAndMultiRecipientDispatch(t *testing.T) {
	mux, svc, _, commsSvc, authSvc := newTestStack(t)

	emailSpy := &spyCommsProvider{name: "spy-email"}
	smsSpy := &spyCommsProvider{name: "spy-sms"}
	commsSvc.SetProvider(comms.ChannelEmail, emailSpy)
	commsSvc.SetProvider(comms.ChannelSMS, smsSpy)

	trainerUser, trainerCookie := devLoginUser(t, authSvc, "trainer@example.com", "Coach Sam", "admin")
	svc.ensureProfile(trainerUser)

	// Client A: opted IN to everything.
	// Client B: opted OUT of Email and SMS.
	svc.mu.Lock()
	svc.profiles["cli-a"] = &Profile{
		UserID:      "cli-a",
		Email:       "clia@example.com",
		PhoneNumber: "+15550001111",
		DisplayName: "Client A",
		Role:        "client",
		TrainerID:   trainerUser.ID,
	}
	svc.profiles["cli-b"] = &Profile{
		UserID:      "cli-b",
		Email:       "clib@example.com",
		PhoneNumber: "+15550002222",
		DisplayName: "Client B",
		Role:        "client",
		TrainerID:   trainerUser.ID,
		OptOutEmail: true,
		OptOutSMS:   true,
	}
	svc.mu.Unlock()

	// Single-recipient send to opted-out client MUST fail with 409 Conflict and send 0 emails.
	recOptOut := doJSONReq(t, mux, http.MethodPost, "/api/fitness/messages/send", trainerCookie, map[string]any{
		"channel":   "email",
		"client_id": "cli-b",
		"subject":   "Weekly check-in",
		"body":      "How did squats feel?",
	})
	if recOptOut.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when sending to opted-out client, got %d: %s", recOptOut.Code, recOptOut.Body.String())
	}
	if len(emailSpy.Sent()) != 0 {
		t.Fatalf("expected 0 outbound emails to opted-out client, got %d", len(emailSpy.Sent()))
	}

	// Multi-recipient (n+1) send to [cli-a, cli-b] MUST dispatch individually to cli-a and skip cli-b.
	recMulti := doJSONReq(t, mux, http.MethodPost, "/api/fitness/messages/send", trainerCookie, map[string]any{
		"channel":    "email",
		"client_ids": []string{"cli-a", "cli-b"},
		"subject":    "Hydration reminder",
		"body":       "Drink 80oz today!",
	})
	if recMulti.Code != http.StatusCreated {
		t.Fatalf("expected 201 for partial multi-recipient send, got %d: %s", recMulti.Code, recMulti.Body.String())
	}
	var resp struct {
		Sent    []*Message         `json:"sent"`
		Skipped []SkippedRecipient `json:"skipped"`
	}
	if err := json.Unmarshal(recMulti.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode send response: %v", err)
	}
	if len(resp.Sent) != 1 || resp.Sent[0].ClientID != "cli-a" {
		t.Fatalf("expected 1 sent message to cli-a, got %+v", resp.Sent)
	}
	if len(resp.Skipped) != 1 || resp.Skipped[0].ClientID != "cli-b" || resp.Skipped[0].Reason != "opted_out_email" {
		t.Fatalf("expected cli-b skipped for opted_out_email, got %+v", resp.Skipped)
	}
	if len(emailSpy.Sent()) != 1 || emailSpy.Sent()[0].To != "clia@example.com" {
		t.Fatalf("expected exactly 1 outbound email to clia@example.com, got %+v", emailSpy.Sent())
	}
}

func TestMessageScheduledDeduplicationAndDynamicAllTarget(t *testing.T) {
	mux, svc, _, commsSvc, authSvc := newTestStack(t)

	emailSpy := &spyCommsProvider{name: "spy-email"}
	smsSpy := &spyCommsProvider{name: "spy-sms"}
	commsSvc.SetProvider(comms.ChannelEmail, emailSpy)
	commsSvc.SetProvider(comms.ChannelSMS, smsSpy)

	trainerUser, trainerCookie := devLoginUser(t, authSvc, "coach@example.com", "Coach Pat", "admin")
	svc.ensureProfile(trainerUser)

	// Existing client with Chat -> Email & SMS mirroring enabled!
	svc.mu.Lock()
	svc.profiles["cli-mirror"] = &Profile{
		UserID:          "cli-mirror",
		Email:           "mirror@example.com",
		PhoneNumber:     "+15551112222",
		DisplayName:     "Mirror Client",
		Role:            "client",
		TrainerID:       trainerUser.ID,
		ChatMirrorEmail: true,
		ChatMirrorSMS:   true,
	}
	svc.mu.Unlock()

	// Create Scheduled Message targeting ALL with Email + SMS + Chat (relative: 2 hours before workout).
	createRec := doJSONReq(t, mux, http.MethodPost, "/api/fitness/scheduled-messages", trainerCookie, map[string]any{
		"target_scope":   "all",
		"channels":       []string{"email", "sms", "chat"},
		"subject":        "Workout starts soon",
		"body":           "Hydrate and warm up 10 minutes early!",
		"trigger_kind":   "before_workout",
		"relative_value": 2,
		"relative_unit":  "hours",
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating scheduled message, got %d: %s", createRec.Code, createRec.Body.String())
	}
	var created ScheduledMessage
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode scheduled message: %v", err)
	}
	if created.RelativeOffsetMinutes != 120 {
		t.Fatalf("expected 120 minutes offset, got %d", created.RelativeOffsetMinutes)
	}

	// Add a NEW client AFTER creating the ALL scheduled message -> ALL must auto-include them!
	svc.mu.Lock()
	svc.profiles["cli-future"] = &Profile{
		UserID:      "cli-future",
		Email:       "future@example.com",
		PhoneNumber: "+15553334444",
		DisplayName: "Future Client",
		Role:        "client",
		TrainerID:   trainerUser.ID,
	}
	svc.mu.Unlock()

	// Dispatch scheduled message now.
	dispRec := doJSONReq(t, mux, http.MethodPost, "/api/fitness/scheduled-messages/"+created.ID+"/dispatch", trainerCookie, nil)
	if dispRec.Code != http.StatusOK {
		t.Fatalf("expected 200 dispatching scheduled message, got %d: %s", dispRec.Code, dispRec.Body.String())
	}
	var dispResp struct {
		Dispatched   []*Message            `json:"dispatched"`
		Deduplicated []DeduplicationRecord `json:"deduplicated"`
		Skipped      []SkippedRecipient    `json:"skipped"`
	}
	if err := json.Unmarshal(dispRec.Body.Bytes(), &dispResp); err != nil {
		t.Fatalf("decode dispatch response: %v", err)
	}

	// 2 clients * 3 channels = 6 dispatched messages (email, sms, chat for each).
	if len(dispResp.Dispatched) != 6 {
		t.Fatalf("expected 6 dispatched messages across 2 clients (including future client), got %d", len(dispResp.Dispatched))
	}
	// cli-mirror MUST have both email and sms chat-mirrors deduplicated so they get AT MOST 1 Email and 1 SMS!
	if len(dispResp.Deduplicated) != 2 {
		t.Fatalf("expected 2 deduplication records for cli-mirror, got %+v", dispResp.Deduplicated)
	}

	mirrorEmails := 0
	for _, m := range emailSpy.Sent() {
		if m.To == "mirror@example.com" {
			mirrorEmails++
		}
	}
	mirrorSMS := 0
	for _, m := range smsSpy.Sent() {
		if m.To == "+15551112222" {
			mirrorSMS++
		}
	}
	if mirrorEmails != 1 {
		t.Fatalf("deduplication violated: expected exactly 1 email to mirror@example.com, got %d", mirrorEmails)
	}
	if mirrorSMS != 1 {
		t.Fatalf("deduplication violated: expected exactly 1 SMS to +15551112222, got %d", mirrorSMS)
	}

	// Now verify normal Chat->Email mirroring + inbound reply routing back to Chat.
	emailSpy.Reset()
	chatRec := doJSONReq(t, mux, http.MethodPost, "/api/fitness/messages/send", trainerCookie, map[string]any{
		"channel":   "chat",
		"client_id": "cli-mirror",
		"body":      "Great form on your RDLs!",
	})
	if chatRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for mirrored chat send, got %d: %s", chatRec.Code, chatRec.Body.String())
	}
	if len(emailSpy.Sent()) != 1 || !strings.HasPrefix(emailSpy.Sent()[0].Subject, "[Chat]") {
		t.Fatalf("expected 1 mirrored [Chat] email, got %+v", emailSpy.Sent())
	}

	// Client replies to that mirrored email -> MUST land in Chat pane!
	inboundRes := svc.HandleInboundMessage(context.Background(), comms.InboundMessage{
		Channel: comms.ChannelEmail,
		From:    "mirror@example.com",
		Subject: "Re: [Chat] Message from Coach Pat",
		Body:    "Thanks Coach!",
	})
	if !inboundRes.Accepted || inboundRes.RoutedChannel != "chat" {
		t.Fatalf("expected reply to mirrored email to route to chat, got %+v", inboundRes)
	}
}

func TestMessageCrossChannelReplyLinkingAndInWorkoutPriority(t *testing.T) {
	mux, svc, _, _, authSvc := newTestStack(t)

	trainerUser, trainerCookie := devLoginUser(t, authSvc, "coach-cc@example.com", "Coach Lee", "admin")
	clientUser, clientCookie := devLoginUser(t, authSvc, "taylor@example.com", "Taylor", "member")
	svc.ensureProfile(trainerUser)
	svc.ensureProfile(clientUser)
	svc.mu.Lock()
	svc.profiles[clientUser.ID].TrainerID = trainerUser.ID
	svc.profiles[clientUser.ID].Unlinked = false
	svc.mu.Unlock()

	// 1) Trainer sends an Email to Taylor.
	sendRec := doJSONReq(t, mux, http.MethodPost, "/api/fitness/messages/send", trainerCookie, map[string]any{
		"channel":   "email",
		"client_id": clientUser.ID,
		"subject":   "Monday Session Plan",
		"body":      "Are you ready for 4x8 Goblet Squats?",
	})
	if sendRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 sending email, got %d: %s", sendRec.Code, sendRec.Body.String())
	}
	var sendResp struct {
		Sent []*Message `json:"sent"`
	}
	if err := json.Unmarshal(sendRec.Body.Bytes(), &sendResp); err != nil || len(sendResp.Sent) != 1 {
		t.Fatalf("unexpected send response: %s", sendRec.Body.String())
	}
	emailThreadID := sendResp.Sent[0].ThreadID

	// 2) Client replies in-app to the unanswered Email thread -> routes to Trainer Chat with cross-channel annotations.
	replyRec := doJSONReq(t, mux, http.MethodPost, "/api/fitness/messages/threads/"+emailThreadID+"/reply-chat", clientCookie, map[string]any{
		"body": "Yes! Ready to go.",
	})
	if replyRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on cross-channel reply-chat, got %d: %s", replyRec.Code, replyRec.Body.String())
	}
	var replyResp struct {
		ChatMessage     Message       `json:"chat_message"`
		OriginalThread  MessageThread `json:"original_thread"`
		OriginalMessage Message       `json:"original_message"`
	}
	if err := json.Unmarshal(replyRec.Body.Bytes(), &replyResp); err != nil {
		t.Fatalf("decode reply-chat response: %v", err)
	}
	if replyResp.ChatMessage.Channel != "chat" || replyResp.ChatMessage.ReplyContext != "Replying to email/SMS message" {
		t.Fatalf("expected chat message annotated 'Replying to email/SMS message', got %+v", replyResp.ChatMessage)
	}
	if !replyResp.OriginalThread.RepliedViaChat || replyResp.OriginalMessage.ReplyContext != "Replied via chat message" {
		t.Fatalf("expected original email marked 'Replied via chat message', got thread=%+v msg=%+v", replyResp.OriginalThread, replyResp.OriginalMessage)
	}

	// 3) Client sends an in-workout high-priority chat message.
	inWktRec := doJSONReq(t, mux, http.MethodPost, "/api/fitness/messages/send", clientCookie, map[string]any{
		"channel":    "chat",
		"body":       "Quick form question mid-set!",
		"in_workout": true,
		"session_id": "sess-active-1",
	})
	if inWktRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for in-workout chat, got %d: %s", inWktRec.Code, inWktRec.Body.String())
	}
	var inWktResp struct {
		Sent   []*Message    `json:"sent"`
		Thread MessageThread `json:"thread"`
	}
	if err := json.Unmarshal(inWktRec.Body.Bytes(), &inWktResp); err != nil {
		t.Fatalf("decode in-workout response: %v", err)
	}
	if len(inWktResp.Sent) != 1 || inWktResp.Sent[0].Priority != "high" || inWktResp.Sent[0].InWorkoutSessionID != "sess-active-1" {
		t.Fatalf("expected high-priority in-workout chat message, got %+v", inWktResp.Sent)
	}
	if inWktResp.Thread.Priority != "high" {
		t.Fatalf("expected thread elevated to high priority, got %+v", inWktResp.Thread)
	}

	// 4) Client unified feed returns Email + Chat messages chronologically, and Trainer scope query works.
	clientGet := doJSONReq(t, mux, http.MethodGet, "/api/fitness/messages", clientCookie, nil)
	if clientGet.Code != http.StatusOK {
		t.Fatalf("expected 200 getting client messages, got %d", clientGet.Code)
	}
	var feed struct {
		UnifiedMessages []UnifiedMessageView           `json:"unified_messages"`
		Panes           map[string][]MessageThreadView `json:"panes"`
	}
	if err := json.Unmarshal(clientGet.Body.Bytes(), &feed); err != nil {
		t.Fatalf("decode unified feed: %v", err)
	}
	if len(feed.UnifiedMessages) != 3 {
		t.Fatalf("expected 3 unified messages (1 email + 2 chat), got %d", len(feed.UnifiedMessages))
	}

	// Trainer scope=client:<id> query check.
	trainerGet := doJSONReq(t, mux, http.MethodGet, "/api/fitness/messages?scope=client:"+clientUser.ID, trainerCookie, nil)
	if trainerGet.Code != http.StatusOK {
		t.Fatalf("expected 200 for trainer scope=client query, got %d: %s", trainerGet.Code, trainerGet.Body.String())
	}
}
