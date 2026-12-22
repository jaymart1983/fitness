// Package rtc provides a reusable 1-on-1 WebRTC video/audio calling service with
// call lifecycle management, SSE ringing notifications, ICE/TURN configuration
// (including Cloudflare Calls TURN), and an authenticated WebSocket signaling room.
package rtc

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
	"github.com/jaymart1983/modular-web-app-platform/pkg/config"
	"github.com/jaymart1983/modular-web-app-platform/pkg/sse"
)

// Call represents a 1-on-1 live video/audio session.
type Call struct {
	ID         string     `json:"id"`
	CallerID   string     `json:"caller_id"`
	CallerName string     `json:"caller_name"`
	CalleeID   string     `json:"callee_id"`
	CalleeName string     `json:"callee_name,omitempty"`
	Context    string     `json:"context,omitempty"` // e.g. workout or session reference
	Status     string     `json:"status"`            // "ringing", "active", "ended", "declined", "missed"
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
}

// ICEServer matches the browser RTCIceServer dictionary.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// SignalMessage is relayed between call peers over WebSocket.
type SignalMessage struct {
	Type    string          `json:"type"` // "offer", "answer", "ice-candidate", "hangup", "camera-flip", "peer-joined"
	From    string          `json:"from,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// CallHook is invoked on call state transitions (e.g. to send a push or SMS ring alert).
type CallHook func(ctx context.Context, call *Call)

// Service manages WebRTC calls, ICE server discovery, and WebSocket signaling.
type Service struct {
	cfg        *config.Config
	broker     *sse.Broker
	httpClient *http.Client

	mu     sync.RWMutex
	calls  map[string]*Call
	peers  map[string]map[string]*websocket.Conn // callID -> userID -> ws
	onRing []CallHook
}

// NewService creates a WebRTC signaling and call lifecycle service.
func NewService(cfg *config.Config, broker *sse.Broker) *Service {
	return &Service{
		cfg:        cfg,
		broker:     broker,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		calls:      make(map[string]*Call),
		peers:      make(map[string]map[string]*websocket.Conn),
	}
}

// OnRing registers a callback invoked when a new call starts ringing.
func (s *Service) OnRing(h CallHook) {
	s.mu.Lock()
	s.onRing = append(s.onRing, h)
	s.mu.Unlock()
}

// StartCall creates a ringing call from caller to callee and pushes an SSE ring event.
func (s *Service) StartCall(ctx context.Context, callerID, callerName, calleeID, calleeName, callContext string) (*Call, error) {
	if callerID == "" || calleeID == "" {
		return nil, errors.New("caller_id and callee_id are required")
	}
	c := &Call{
		ID:         newID(),
		CallerID:   callerID,
		CallerName: callerName,
		CalleeID:   calleeID,
		CalleeName: calleeName,
		Context:    strings.TrimSpace(callContext),
		Status:     "ringing",
		CreatedAt:  time.Now().UTC(),
	}
	s.mu.Lock()
	s.calls[c.ID] = c
	hooks := append([]CallHook(nil), s.onRing...)
	s.mu.Unlock()

	snap := cloneCall(c)
	if s.broker != nil {
		s.broker.Publish(calleeID, sse.Event{Type: "rtc.call.ringing", Data: snap})
		s.broker.Publish(callerID, sse.Event{Type: "rtc.call.ringing", Data: snap})
	}
	for _, h := range hooks {
		go h(context.WithoutCancel(ctx), snap)
	}
	return snap, nil
}

// UpdateCallStatus transitions a call to active, declined, missed, or ended.
func (s *Service) UpdateCallStatus(callID, actorID, nextStatus string) (*Call, error) {
	s.mu.Lock()
	c, ok := s.calls[callID]
	if !ok {
		s.mu.Unlock()
		return nil, errors.New("call not found")
	}
	if actorID != "" && actorID != c.CallerID && actorID != c.CalleeID {
		s.mu.Unlock()
		return nil, errors.New("forbidden")
	}
	now := time.Now().UTC()
	c.Status = nextStatus
	if nextStatus == "active" && c.StartedAt == nil {
		c.StartedAt = &now
	}
	if nextStatus == "ended" || nextStatus == "declined" || nextStatus == "missed" {
		c.EndedAt = &now
	}
	snap := cloneCall(c)
	s.mu.Unlock()

	if s.broker != nil {
		evt := sse.Event{Type: "rtc.call." + nextStatus, Data: snap}
		s.broker.Publish(snap.CallerID, evt)
		s.broker.Publish(snap.CalleeID, evt)
	}
	return snap, nil
}

// ListCallsForUser returns recent calls involving userID.
func (s *Service) ListCallsForUser(userID string, includeAll bool) []*Call {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Call, 0, len(s.calls))
	for _, c := range s.calls {
		if includeAll || c.CallerID == userID || c.CalleeID == userID {
			out = append(out, cloneCall(c))
		}
	}
	slices.SortFunc(out, func(a, b *Call) int {
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		if b.CreatedAt.After(a.CreatedAt) {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// GetICEConfig returns STUN + TURN servers (minting short-lived Cloudflare Calls TURN credentials if configured).
func (s *Service) GetICEConfig(ctx context.Context) []ICEServer {
	servers := make([]ICEServer, 0, 4)

	// 1. Always include STUN servers.
	stunList := make([]string, 0, 2)
	for _, u := range strings.Split(s.cfg.RTCStunURLs, ",") {
		u = strings.TrimSpace(u)
		if u != "" {
			stunList = append(stunList, u)
		}
	}
	if len(stunList) == 0 {
		stunList = []string{"stun:stun.cloudflare.com:3478", "stun:stun.l.google.com:19302"}
	}
	servers = append(servers, ICEServer{URLs: stunList})

	// 2. Cloudflare Calls TURN ephemeral credentials (if configured).
	if s.cfg.RTCTurnTokenID != "" && s.cfg.RTCTurnAPIToken != "" {
		if cfServers, err := s.fetchCloudflareTURN(ctx); err == nil && len(cfServers) > 0 {
			servers = append(servers, cfServers...)
			return servers
		}
	}

	// 3. Static TURN fallback (if configured).
	if s.cfg.RTCTurnURL != "" {
		servers = append(servers, ICEServer{
			URLs:       []string{s.cfg.RTCTurnURL},
			Username:   s.cfg.RTCTurnUsername,
			Credential: s.cfg.RTCTurnCredential,
		})
	}
	return servers
}

func (s *Service) fetchCloudflareTURN(ctx context.Context) ([]ICEServer, error) {
	endpoint := fmt.Sprintf("https://rtc.live.cloudflare.com/v1/turn/keys/%s/credentials/generate-ice-servers", s.cfg.RTCTurnTokenID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(`{"ttl":3600}`))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.RTCTurnAPIToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("cloudflare turn http %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return nil, err
	}
	var parsed struct {
		ICEServers []ICEServer `json:"iceServers"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	return parsed.ICEServers, nil
}

// RegisterRoutes mounts call management, ICE config, and WebSocket signaling routes.
func (s *Service) RegisterRoutes(mux *http.ServeMux, authSvc *auth.Service) {
	mux.Handle("GET /api/rtc/ice-config", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"iceServers": s.GetICEConfig(r.Context())})
	})))

	mux.Handle("GET /api/rtc/calls", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"calls": s.ListCallsForUser(u.ID, (u.Role == "admin"))})
	})))

	mux.Handle("POST /api/rtc/calls", authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		var req struct {
			CalleeID   string `json:"callee_id"`
			CalleeName string `json:"callee_name"`
			Context    string `json:"context"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		callerName := u.DisplayName
		if callerName == "" {
			callerName = u.Email
		}
		c, err := s.StartCall(r.Context(), u.ID, callerName, req.CalleeID, req.CalleeName, req.Context)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusCreated, c)
	})))

	for _, action := range []struct {
		path   string
		status string
	}{
		{"accept", "active"},
		{"decline", "declined"},
		{"end", "ended"},
	} {
		act := action
		mux.Handle("POST /api/rtc/calls/{id}/"+act.path, authSvc.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, _ := auth.UserFromContext(r.Context())
			actorID := u.ID
			if (u.Role == "admin") {
				actorID = ""
			}
			c, err := s.UpdateCallStatus(r.PathValue("id"), actorID, act.status)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, http.StatusOK, c)
		})))
	}

	mux.Handle("GET /ws/rtc/{callID}", authSvc.RequireAuth(http.HandlerFunc(s.handleSignalingWS)))
}

func (s *Service) handleSignalingWS(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	callID := r.PathValue("callID")
	s.mu.RLock()
	call, exists := s.calls[callID]
	s.mu.RUnlock()
	if !exists || (!(u.Role == "admin") && u.ID != call.CallerID && u.ID != call.CalleeID) {
		http.Error(w, "call not found", http.StatusNotFound)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{s.cfg.PublicOriginURL.Host},
	})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()

	s.mu.Lock()
	if s.peers[callID] == nil {
		s.peers[callID] = make(map[string]*websocket.Conn)
	}
	s.peers[callID][u.ID] = conn
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if room := s.peers[callID]; room != nil {
			delete(room, u.ID)
			if len(room) == 0 {
				delete(s.peers, callID)
			}
		}
		s.mu.Unlock()
	}()

	// Notify the other participant that this peer joined signaling.
	s.relay(r.Context(), callID, u.ID, SignalMessage{Type: "peer-joined", From: u.ID})

	for {
		_, raw, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var msg SignalMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		msg.From = u.ID
		s.relay(r.Context(), callID, u.ID, msg)
	}
}

func (s *Service) relay(ctx context.Context, callID, senderID string, msg SignalMessage) {
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	s.mu.RLock()
	peers := make([]*websocket.Conn, 0, 2)
	for uid, c := range s.peers[callID] {
		if uid != senderID {
			peers = append(peers, c)
		}
	}
	s.mu.RUnlock()

	for _, c := range peers {
		wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = c.Write(wCtx, websocket.MessageText, payload)
		cancel()
	}
}

func cloneCall(c *Call) *Call {
	cp := *c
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
