// Package chat provides a reusable multi-participant internal chat module with
// real-time SSE delivery, media attachments, omnichannel provenance (app/sms/email/etc.),
// and an optional AI assistant draft-and-approve / auto-reply workflow.
package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/sse"
)

// Room represents a 1:1 or group conversation.
type Room struct {
	ID             string         `json:"id"`
	Title          string         `json:"title"`
	EntityType     string         `json:"entity_type,omitempty"`
	EntityID       string         `json:"entity_id,omitempty"`
	ParticipantIDs []string       `json:"participant_ids"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// Message represents a chat message or an AI-generated draft awaiting approval.
type Message struct {
	ID            string         `json:"id"`
	RoomID        string         `json:"room_id"`
	SenderUserID  string         `json:"sender_user_id"`
	SenderName    string         `json:"sender_name"`
	SenderRole    string         `json:"sender_role,omitempty"` // e.g. "trainer", "client", "assistant"
	Channel       string         `json:"channel"`               // "app", "sms", "email", "whatsapp", "signal"
	Body          string         `json:"body"`
	MediaAssetIDs []string       `json:"media_asset_ids,omitempty"`
	Status        string         `json:"status"` // "sent", "draft", "discarded"
	AIGenerated   bool           `json:"ai_generated,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
}

// MessageHook is invoked asynchronously after a message is sent (for example, to trigger
// an AI assistant draft/auto-reply or forward to external SMS/Email channels).
type MessageHook func(ctx context.Context, room *Room, msg *Message)

// Service manages chat rooms, messages, drafts, and SSE broadcasts.
type Service struct {
	broker *sse.Broker

	mu       sync.RWMutex
	rooms    map[string]*Room
	messages map[string][]*Message
	hooks    []MessageHook
}

// NewService constructs a chat service wired to an optional SSE broker.
func NewService(broker *sse.Broker) *Service {
	return &Service{
		broker:   broker,
		rooms:    make(map[string]*Room),
		messages: make(map[string][]*Message),
	}
}

// OnMessage registers a callback triggered whenever a non-draft message is posted.
func (s *Service) OnMessage(hook MessageHook) {
	s.mu.Lock()
	s.hooks = append(s.hooks, hook)
	s.mu.Unlock()
}

// EnsureRoom returns an existing room matching entityType+entityID (if non-empty) or creates a new one.
func (s *Service) EnsureRoom(title, entityType, entityID string, participantIDs []string, metadata map[string]any) *Room {
	s.mu.Lock()
	defer s.mu.Unlock()

	if entityType != "" && entityID != "" {
		for _, r := range s.rooms {
			if r.EntityType == entityType && r.EntityID == entityID {
				// Merge any new participants.
				for _, pid := range participantIDs {
					if pid != "" && !slices.Contains(r.ParticipantIDs, pid) {
						r.ParticipantIDs = append(r.ParticipantIDs, pid)
					}
				}
				return cloneRoom(r)
			}
		}
	}

	now := time.Now().UTC()
	dedup := make([]string, 0, len(participantIDs))
	for _, pid := range participantIDs {
		pid = strings.TrimSpace(pid)
		if pid != "" && !slices.Contains(dedup, pid) {
			dedup = append(dedup, pid)
		}
	}
	r := &Room{
		ID:             newID(),
		Title:          strings.TrimSpace(title),
		EntityType:     entityType,
		EntityID:       entityID,
		ParticipantIDs: dedup,
		Metadata:       metadata,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if r.Title == "" {
		r.Title = "Conversation"
	}
	s.rooms[r.ID] = r
	return cloneRoom(r)
}

// ListRoomsForUser returns all rooms where userID is a participant (or all rooms if includeAll is true).
func (s *Service) ListRoomsForUser(userID string, includeAll bool) []*Room {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Room, 0, len(s.rooms))
	for _, r := range s.rooms {
		if includeAll || slices.Contains(r.ParticipantIDs, userID) {
			out = append(out, cloneRoom(r))
		}
	}
	slices.SortFunc(out, func(a, b *Room) int {
		if a.UpdatedAt.After(b.UpdatedAt) {
			return -1
		}
		if b.UpdatedAt.After(a.UpdatedAt) {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// GetRoom returns a single room by ID.
func (s *Service) GetRoom(roomID string) (*Room, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.rooms[roomID]
	if !ok {
		return nil, false
	}
	return cloneRoom(r), true
}

// ListMessages returns chronological messages in roomID. If includeDrafts is false, draft/discarded messages are omitted.
func (s *Service) ListMessages(roomID string, includeDrafts bool) []*Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.messages[roomID]
	out := make([]*Message, 0, len(src))
	for _, m := range src {
		if !includeDrafts && m.Status != "sent" {
			continue
		}
		if m.Status == "discarded" {
			continue
		}
		out = append(out, cloneMessage(m))
	}
	return out
}

// PostMessage appends a sent message (or draft if status=="draft") and fans out SSE notifications.
func (s *Service) PostMessage(ctx context.Context, msg Message) (*Message, error) {
	if strings.TrimSpace(msg.Body) == "" && len(msg.MediaAssetIDs) == 0 {
		return nil, errors.New("message body or media attachment required")
	}
	if msg.Channel == "" {
		msg.Channel = "app"
	}
	if msg.Status == "" {
		msg.Status = "sent"
	}

	s.mu.Lock()
	room, ok := s.rooms[msg.RoomID]
	if !ok {
		s.mu.Unlock()
		return nil, errors.New("room not found")
	}
	now := time.Now().UTC()
	stored := &Message{
		ID:            newID(),
		RoomID:        msg.RoomID,
		SenderUserID:  msg.SenderUserID,
		SenderName:    msg.SenderName,
		SenderRole:    msg.SenderRole,
		Channel:       msg.Channel,
		Body:          strings.TrimSpace(msg.Body),
		MediaAssetIDs: append([]string(nil), msg.MediaAssetIDs...),
		Status:        msg.Status,
		AIGenerated:   msg.AIGenerated,
		Metadata:      msg.Metadata,
		CreatedAt:     now,
	}
	s.messages[msg.RoomID] = append(s.messages[msg.RoomID], stored)
	if stored.Status == "sent" {
		room.UpdatedAt = now
	}
	roomSnap := cloneRoom(room)
	msgSnap := cloneMessage(stored)
	hooks := append([]MessageHook(nil), s.hooks...)
	s.mu.Unlock()

	if s.broker != nil {
		evtType := "chat.message"
		if msgSnap.Status == "draft" {
			evtType = "chat.draft"
		}
		for _, pid := range roomSnap.ParticipantIDs {
			s.broker.Publish(pid, sse.Event{Type: evtType, Data: msgSnap})
		}
	}

	if msgSnap.Status == "sent" {
		for _, h := range hooks {
			go h(context.WithoutCancel(ctx), roomSnap, msgSnap)
		}
	}
	return msgSnap, nil
}

// ApproveDraft promotes a draft message to "sent", optionally updating its body first.
func (s *Service) ApproveDraft(ctx context.Context, roomID, messageID, editedBody string) (*Message, error) {
	s.mu.Lock()
	room, ok := s.rooms[roomID]
	if !ok {
		s.mu.Unlock()
		return nil, errors.New("room not found")
	}
	var target *Message
	for _, m := range s.messages[roomID] {
		if m.ID == messageID && m.Status == "draft" {
			target = m
			break
		}
	}
	if target == nil {
		s.mu.Unlock()
		return nil, errors.New("draft not found")
	}
	if strings.TrimSpace(editedBody) != "" {
		target.Body = strings.TrimSpace(editedBody)
	}
	target.Status = "sent"
	target.CreatedAt = time.Now().UTC()
	room.UpdatedAt = target.CreatedAt
	roomSnap := cloneRoom(room)
	msgSnap := cloneMessage(target)
	hooks := append([]MessageHook(nil), s.hooks...)
	s.mu.Unlock()

	if s.broker != nil {
		for _, pid := range roomSnap.ParticipantIDs {
			s.broker.Publish(pid, sse.Event{Type: "chat.message", Data: msgSnap})
		}
	}
	for _, h := range hooks {
		go h(context.WithoutCancel(ctx), roomSnap, msgSnap)
	}
	return msgSnap, nil
}

// DiscardDraft marks a pending AI draft as discarded.
func (s *Service) DiscardDraft(roomID, messageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.messages[roomID] {
		if m.ID == messageID && m.Status == "draft" {
			m.Status = "discarded"
			return nil
		}
	}
	return errors.New("draft not found")
}

// RegisterRoutes mounts standard authenticated chat REST routes on mux.
func (s *Service) RegisterRoutes(mux *http.ServeMux, authSvc *auth.Service) {
	mux.Handle("GET /api/chat/rooms", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		rooms := s.ListRoomsForUser(u.ID, (u.Role == "admin"))
		writeJSON(w, http.StatusOK, map[string]any{"rooms": rooms})
	})))

	mux.Handle("POST /api/chat/rooms", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		var req struct {
			Title          string         `json:"title"`
			EntityType     string         `json:"entity_type"`
			EntityID       string         `json:"entity_id"`
			ParticipantIDs []string       `json:"participant_ids"`
			Metadata       map[string]any `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		pids := append(req.ParticipantIDs, u.ID)
		room := s.EnsureRoom(req.Title, req.EntityType, req.EntityID, pids, req.Metadata)
		writeJSON(w, http.StatusCreated, room)
	})))

	mux.Handle("GET /api/chat/rooms/{id}/messages", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		roomID := r.PathValue("id")
		room, ok := s.GetRoom(roomID)
		if !ok || (!(u.Role == "admin") && !slices.Contains(room.ParticipantIDs, u.ID)) {
			http.Error(w, "room not found", http.StatusNotFound)
			return
		}
		includeDrafts := r.URL.Query().Get("include_drafts") == "1" || (u.Role == "admin")
		msgs := s.ListMessages(roomID, includeDrafts)
		writeJSON(w, http.StatusOK, map[string]any{"room": room, "messages": msgs})
	})))

	mux.Handle("POST /api/chat/rooms/{id}/messages", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		roomID := r.PathValue("id")
		room, ok := s.GetRoom(roomID)
		if !ok || (!(u.Role == "admin") && !slices.Contains(room.ParticipantIDs, u.ID)) {
			http.Error(w, "room not found", http.StatusNotFound)
			return
		}
		var req struct {
			Body          string         `json:"body"`
			Channel       string         `json:"channel"`
			SenderRole    string         `json:"sender_role"`
			MediaAssetIDs []string       `json:"media_asset_ids"`
			Metadata      map[string]any `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		name := u.DisplayName
		if name == "" {
			name = u.Email
		}
		msg, err := s.PostMessage(r.Context(), Message{
			RoomID:        roomID,
			SenderUserID:  u.ID,
			SenderName:    name,
			SenderRole:    req.SenderRole,
			Channel:       req.Channel,
			Body:          req.Body,
			MediaAssetIDs: req.MediaAssetIDs,
			Status:        "sent",
			Metadata:      req.Metadata,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusCreated, msg)
	})))

	mux.Handle("POST /api/chat/rooms/{id}/drafts/{msgID}/approve", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		roomID := r.PathValue("id")
		room, ok := s.GetRoom(roomID)
		if !ok || (!(u.Role == "admin") && !slices.Contains(room.ParticipantIDs, u.ID)) {
			http.Error(w, "room not found", http.StatusNotFound)
			return
		}
		var req struct {
			Body string `json:"body"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		msg, err := s.ApproveDraft(r.Context(), roomID, r.PathValue("msgID"), req.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, msg)
	})))

	mux.Handle("POST /api/chat/rooms/{id}/drafts/{msgID}/discard", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		roomID := r.PathValue("id")
		room, ok := s.GetRoom(roomID)
		if !ok || (!(u.Role == "admin") && !slices.Contains(room.ParticipantIDs, u.ID)) {
			http.Error(w, "room not found", http.StatusNotFound)
			return
		}
		if err := s.DiscardDraft(roomID, r.PathValue("msgID")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))
}

func cloneRoom(r *Room) *Room {
	cp := *r
	cp.ParticipantIDs = append([]string(nil), r.ParticipantIDs...)
	return &cp
}

func cloneMessage(m *Message) *Message {
	cp := *m
	cp.MediaAssetIDs = append([]string(nil), m.MediaAssetIDs...)
	return &cp
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
