package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/chat"
	"github.com/jaymart1983/homelab-ops/platform/pkg/comms"
	"github.com/jaymart1983/homelab-ops/platform/pkg/jobs"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
)

const (
	replyContextFromEmailSMS = "Replying to email/SMS message"
	replyContextViaChat      = "Replied via chat message"
)

// MessageThreadView enriches a MessageThread with client metadata and messages for the UI.
type MessageThreadView struct {
	MessageThread
	ClientName         string     `json:"client_name"`
	ClientEmail        string     `json:"client_email,omitempty"`
	ClientPhone        string     `json:"client_phone,omitempty"`
	ClientOptOutEmail  bool       `json:"client_opt_out_email"`
	ClientOptOutSMS    bool       `json:"client_opt_out_sms"`
	ClientOptOutChat   bool       `json:"client_opt_out_chat"`
	ClientMirrorEmail  bool       `json:"client_mirror_email"`
	ClientMirrorSMS    bool       `json:"client_mirror_sms"`
	IsIntake           bool       `json:"is_intake,omitempty"`
	Unanswered         bool       `json:"unanswered"`
	Messages           []*Message `json:"messages"`
}

// UnifiedMessageView represents a single chronological message in the client's unified pane.
type UnifiedMessageView struct {
	Message
	ThreadSubject  string `json:"thread_subject,omitempty"`
	RepliedViaChat bool   `json:"replied_via_chat"`
	Unanswered     bool   `json:"unanswered"`
}

// SkippedRecipient records why an individual recipient did not receive a message.
type SkippedRecipient struct {
	ClientID   string `json:"client_id"`
	ClientName string `json:"client_name,omitempty"`
	Channel    string `json:"channel"`
	Reason     string `json:"reason"`
}

// DeduplicationRecord documents a suppressed duplicate mirrored Email/SMS during scheduled dispatch.
type DeduplicationRecord struct {
	ClientID          string `json:"client_id"`
	SuppressedChannel string `json:"suppressed_channel"`
	Reason            string `json:"reason"`
}

// InboundResult captures the outcome of the anti-spam inbound filter and routing.
type InboundResult struct {
	Accepted      bool           `json:"accepted"`
	Reason        string         `json:"reason,omitempty"`
	RoutedChannel string         `json:"routed_channel,omitempty"`
	Thread        *MessageThread `json:"thread,omitempty"`
	Message       *Message       `json:"message,omitempty"`
}

type sendMessageOptions struct {
	Channel             string
	Subject             string
	Body                string
	InWorkout           bool
	SessionID           string
	Priority            string
	ReplyContext        string
	SuppressMirrorEmail bool
	SuppressMirrorSMS   bool
}

func (s *Service) registerMessageRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth

	// Wire omnichannel inbound storage + anti-spam filter onto platform comms service.
	if s.deps.Comms != nil {
		s.deps.Comms.OnInbound(func(ctx context.Context, msg comms.InboundMessage) {
			s.HandleInboundMessage(ctx, msg)
		})
	}

	// Register scheduled message dispatch job if scheduler is present.
	if s.deps.Scheduler != nil {
		s.deps.Scheduler.Register(jobs.Job{
			Name:     "fitness-scheduled-messages",
			Interval: time.Minute,
			Run: func(ctx context.Context) error {
				s.dispatchDueScheduledMessages(ctx, time.Now().UTC())
				return nil
			},
		})
	}

	// ---------- Issue #2 / #3: Omnichannel Messages (Trainer 3-Pane + Client Unified) ----------

	mux.Handle("GET /api/fitness/messages", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)

		clientID, groupID := parseScopeQuery(r)
		var allowed map[string]bool
		if clientID != "" && isCoachProfile(me) && s.isUnlinkedClient(clientID) {
			allowed = map[string]bool{clientID: true}
		} else {
			var code int
			var msg string
			allowed, code, msg = s.resolveScopeClientIDs(me, clientID, groupID)
			if code != http.StatusOK {
				http.Error(w, msg, code)
				return
			}
		}
		// Coaches/Admins viewing aggregate inbox (All Clients) also see Pre-Match Intake threads
		// from unlinked clients awaiting trainer assignment.
		if isCoachProfile(me) && clientID == "" && groupID == "" {
			s.mu.RLock()
			for _, p := range s.profiles {
				if p.Role == RoleClient && p.Unlinked {
					allowed[p.UserID] = true
				}
			}
			s.mu.RUnlock()
		}
		channelFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("channel")))

		s.mu.RLock()
		threads := make([]MessageThreadView, 0)
		panes := map[string][]MessageThreadView{
			"email": {},
			"sms":   {},
			"chat":  {},
		}
		unified := make([]UnifiedMessageView, 0)

		for _, th := range s.messageThreads {
			if !allowed[th.ClientID] {
				continue
			}
			if channelFilter != "" && th.Channel != channelFilter {
				continue
			}
			cli := s.profiles[th.ClientID]
			msgs := s.messages[th.ID]
			copiedMsgs := make([]*Message, 0, len(msgs))
			for _, m := range msgs {
				cp := *m
				cp.MirroredChannels = append([]string(nil), m.MirroredChannels...)
				copiedMsgs = append(copiedMsgs, &cp)
			}
			slices.SortFunc(copiedMsgs, func(a, b *Message) int { return a.CreatedAt.Compare(b.CreatedAt) })

			unanswered := isThreadUnanswered(th, copiedMsgs)
			isIntake := th.TrainerID == "intake-queue" || (cli != nil && cli.Unlinked)
			view := MessageThreadView{
				MessageThread: *th,
				IsIntake:      isIntake,
				Unanswered:    unanswered,
				Messages:      copiedMsgs,
			}
			if cli != nil {
				view.ClientName = cli.DisplayName
				view.ClientEmail = cli.Email
				view.ClientPhone = cli.PhoneNumber
				view.ClientOptOutEmail = cli.OptOutEmail
				view.ClientOptOutSMS = cli.OptOutSMS
				view.ClientOptOutChat = cli.OptOutChat
				view.ClientMirrorEmail = cli.ChatMirrorEmail
				view.ClientMirrorSMS = cli.ChatMirrorSMS
			}
			threads = append(threads, view)
			if _, ok := panes[th.Channel]; ok {
				panes[th.Channel] = append(panes[th.Channel], view)
			}

			lastTrainerMsgID := ""
			if unanswered && len(copiedMsgs) > 0 {
				lastTrainerMsgID = copiedMsgs[len(copiedMsgs)-1].ID
			}
			for _, m := range copiedMsgs {
				unified = append(unified, UnifiedMessageView{
					Message:        *m,
					ThreadSubject:  th.Subject,
					RepliedViaChat: th.RepliedViaChat,
					Unanswered:     unanswered && m.ID == lastTrainerMsgID,
				})
			}
		}

		var schedList []*ScheduledMessage
		if isCoachProfile(me) {
			for _, sm := range s.scheduledMessages {
				if sm.TrainerID == me.UserID {
					schedList = append(schedList, cloneScheduledMessage(sm))
				}
			}
		}

		var channelStatus map[string]bool
		if clientID != "" {
			if cli, ok := s.profiles[clientID]; ok {
				channelStatus = map[string]bool{
					"email_opted_out":   cli.OptOutEmail,
					"sms_opted_out":     cli.OptOutSMS,
					"chat_opted_out":    cli.OptOutChat,
					"chat_mirror_email": cli.ChatMirrorEmail,
					"chat_mirror_sms":   cli.ChatMirrorSMS,
				}
			}
		}
		s.mu.RUnlock()

		sortThreadViews(threads)
		for ch := range panes {
			sortThreadViews(panes[ch])
		}
		slices.SortFunc(unified, func(a, b UnifiedMessageView) int {
			return a.CreatedAt.Compare(b.CreatedAt)
		})
		slices.SortFunc(schedList, func(a, b *ScheduledMessage) int {
			return b.CreatedAt.Compare(a.CreatedAt)
		})
		if schedList == nil {
			schedList = []*ScheduledMessage{}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"role":               me.Role,
			"trainer_email":      s.trainerOutboundEmail(me),
			"threads":            threads,
			"panes":              panes,
			"unified_messages":   unified,
			"scheduled_messages": schedList,
			"channel_status":     channelStatus,
		})
	})))

	mux.Handle("POST /api/fitness/messages/send", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)

		var req struct {
			Channel   string   `json:"channel"`
			ClientID  string   `json:"client_id"`
			ClientIDs []string `json:"client_ids"`
			GroupID   string   `json:"group_id"`
			Subject   string   `json:"subject"`
			Body      string   `json:"body"`
			InWorkout bool     `json:"in_workout"`
			SessionID string   `json:"session_id"`
			Priority  string   `json:"priority"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		body := strings.TrimSpace(req.Body)
		if body == "" {
			http.Error(w, "body is required", http.StatusBadRequest)
			return
		}
		channel := normalizeMessageChannel(req.Channel)
		if channel == "" {
			channel = "chat"
		}

		// Client sending a message to their trainer (Chat, optionally high-priority in-workout).
		if !isCoachProfile(me) {
			if !hasCapability(me, CapClientData) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if channel != "chat" {
				http.Error(w, "clients send in-app messages via chat", http.StatusBadRequest)
				return
			}
			trainerID := me.TrainerID
			subject := strings.TrimSpace(req.Subject)
			isPreMatchIntake := me.Unlinked || trainerID == ""
			if isPreMatchIntake {
				trainerID = "intake-queue"
				if subject == "" {
					subject = "Pre-Match Intake"
				}
			}
			msg, th := s.appendClientMessage(r.Context(), me, trainerID, sendMessageOptions{
				Channel:   "chat",
				Subject:   subject,
				Body:      body,
				InWorkout: req.InWorkout,
				SessionID: strings.TrimSpace(req.SessionID),
				Priority:  strings.TrimSpace(req.Priority),
			})
			if isPreMatchIntake && s.deps.Notify != nil {
				s.mu.RLock()
				var adminIDs []string
				for _, p := range s.profiles {
					if isAdminProfile(p) {
						adminIDs = append(adminIDs, p.UserID)
					}
				}
				s.mu.RUnlock()
				for _, aid := range adminIDs {
					s.deps.Notify.Send(r.Context(), notify.Notification{
						UserID:  aid,
						Title:   fmt.Sprintf("Pre-Match Intake Message from %s", me.DisplayName),
						Body:    body,
						LinkURL: "/messages",
						Level:   "info",
					})
				}
			}
			writeJSON(w, http.StatusCreated, map[string]any{
				"sent":      []*Message{msg},
				"thread":    th,
				"is_intake": isPreMatchIntake,
				"skipped":   []SkippedRecipient{},
			})
			return
		}

		// Trainer sending individually to 1 or n+1 clients.
		targetIDs := make([]string, 0)
		seen := make(map[string]bool)
		addTarget := func(id string) {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				targetIDs = append(targetIDs, id)
			}
		}
		for _, cid := range req.ClientIDs {
			addTarget(cid)
		}
		if req.ClientID != "" {
			addTarget(req.ClientID)
		}
		if len(targetIDs) == 0 && strings.TrimSpace(req.GroupID) != "" {
			allowed, code, errMsg := s.resolveScopeClientIDs(me, "", req.GroupID)
			if code != http.StatusOK {
				http.Error(w, errMsg, code)
				return
			}
			for cid := range allowed {
				addTarget(cid)
			}
			slices.Sort(targetIDs)
		}
		if len(targetIDs) == 0 {
			http.Error(w, "at least one recipient client_id is required", http.StatusBadRequest)
			return
		}

		sent := make([]*Message, 0, len(targetIDs))
		skipped := make([]SkippedRecipient, 0)
		for _, cid := range targetIDs {
			if !s.canAccessClient(me, cid) && !(isCoachProfile(me) && s.isUnlinkedClient(cid)) {
				http.Error(w, "forbidden: client not accessible", http.StatusForbidden)
				return
			}
			cli := s.getProfile(cid)
			if cli == nil {
				skipped = append(skipped, SkippedRecipient{ClientID: cid, Channel: channel, Reason: "client_not_found"})
				continue
			}
			msg, skipReason := s.sendTrainerMessageToClient(r.Context(), me, cli, sendMessageOptions{
				Channel:   channel,
				Subject:   strings.TrimSpace(req.Subject),
				Body:      body,
				InWorkout: req.InWorkout,
				SessionID: strings.TrimSpace(req.SessionID),
				Priority:  strings.TrimSpace(req.Priority),
			})
			if skipReason != "" {
				skipped = append(skipped, SkippedRecipient{
					ClientID:   cli.UserID,
					ClientName: cli.DisplayName,
					Channel:    channel,
					Reason:     skipReason,
				})
				continue
			}
			sent = append(sent, msg)
		}

		if len(sent) == 0 && len(skipped) > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":      "all selected recipients are opted out or unavailable on " + channel,
				"from_email": s.trainerOutboundEmail(me),
				"sent":       sent,
				"skipped":    skipped,
			})
			return
		}

		writeJSON(w, http.StatusCreated, map[string]any{
			"from_email": s.trainerOutboundEmail(me),
			"sent":       sent,
			"skipped":    skipped,
		})
	})))

	// Cross-channel reply linking: client replies in-app to an unanswered Email or SMS thread.
	mux.Handle("POST /api/fitness/messages/threads/{id}/reply-chat", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		threadID := strings.TrimSpace(r.PathValue("id"))

		var req struct {
			Body      string `json:"body"`
			InWorkout bool   `json:"in_workout"`
			SessionID string `json:"session_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		body := strings.TrimSpace(req.Body)
		if body == "" {
			http.Error(w, "body is required", http.StatusBadRequest)
			return
		}

		s.mu.Lock()
		origThread, ok := s.messageThreads[threadID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "thread not found", http.StatusNotFound)
			return
		}
		if origThread.Channel != "email" && origThread.Channel != "sms" {
			s.mu.Unlock()
			http.Error(w, "cross-channel chat reply only applies to email or sms threads", http.StatusBadRequest)
			return
		}
		clientID := origThread.ClientID
		trainerID := origThread.TrainerID
		s.mu.Unlock()

		if !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		// Mark original Email/SMS thread and its latest message as "Replied via chat message".
		var origThreadCopy MessageThread
		var origMsgCopy *Message
		s.mu.Lock()
		origThread = s.messageThreads[threadID]
		origThread.RepliedViaChat = true
		origMsgs := s.messages[threadID]
		if len(origMsgs) > 0 {
			last := origMsgs[len(origMsgs)-1]
			last.ReplyContext = replyContextViaChat
			cp := *last
			origMsgCopy = &cp
		}
		origThreadCopy = *origThread
		s.mu.Unlock()

		// Create Chat message for the Trainer annotated "Replying to email/SMS message".
		chatMsg, chatThread := s.appendClientMessage(r.Context(), me, trainerID, sendMessageOptions{
			Channel:      "chat",
			Subject:      origThreadCopy.Subject,
			Body:         body,
			InWorkout:    req.InWorkout,
			SessionID:    strings.TrimSpace(req.SessionID),
			ReplyContext: replyContextFromEmailSMS,
		})

		writeJSON(w, http.StatusCreated, map[string]any{
			"chat_message":     chatMsg,
			"chat_thread":      chatThread,
			"original_thread":  origThreadCopy,
			"original_message": origMsgCopy,
		})
	})))

	// Inbound email/SMS webhook endpoint (enforces strict registered-client anti-spam filter).
	mux.Handle("POST /api/fitness/messages/inbound", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Channel  string `json:"channel"`
			Provider string `json:"provider"`
			From     string `json:"from"`
			To       string `json:"to"`
			Subject  string `json:"subject"`
			Body     string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		res := s.HandleInboundMessage(r.Context(), comms.InboundMessage{
			Channel:    comms.Channel(strings.ToLower(strings.TrimSpace(req.Channel))),
			Provider:   strings.TrimSpace(req.Provider),
			From:       strings.TrimSpace(req.From),
			To:         strings.TrimSpace(req.To),
			Subject:    strings.TrimSpace(req.Subject),
			Body:       strings.TrimSpace(req.Body),
			ReceivedAt: time.Now().UTC(),
		})
		if !res.Accepted {
			writeJSON(w, http.StatusForbidden, res)
			return
		}
		writeJSON(w, http.StatusCreated, res)
	})))

	// ---------- Scheduled Messages CRUD + Dispatch (with Chat->Email/SMS Deduplication) ----------

	mux.Handle("GET /api/fitness/scheduled-messages", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			writeJSON(w, http.StatusOK, map[string]any{"scheduled_messages": []*ScheduledMessage{}})
			return
		}
		s.mu.RLock()
		out := make([]*ScheduledMessage, 0)
		for _, sm := range s.scheduledMessages {
			if sm.TrainerID == me.UserID {
				out = append(out, cloneScheduledMessage(sm))
			}
		}
		s.mu.RUnlock()
		slices.SortFunc(out, func(a, b *ScheduledMessage) int { return b.CreatedAt.Compare(a.CreatedAt) })
		writeJSON(w, http.StatusOK, map[string]any{"scheduled_messages": out})
	})))

	mux.Handle("POST /api/fitness/scheduled-messages", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			http.Error(w, "trainer role required", http.StatusForbidden)
			return
		}
		var req struct {
			TargetScope           string     `json:"target_scope"`
			TargetGroupID         string     `json:"target_group_id"`
			TargetClientIDs       []string   `json:"target_client_ids"`
			Channels              []string   `json:"channels"`
			Subject               string     `json:"subject"`
			Body                  string     `json:"body"`
			TriggerKind           string     `json:"trigger_kind"`
			SendAt                *time.Time `json:"send_at"`
			RelativeOffsetMinutes int        `json:"relative_offset_minutes"`
			RelativeValue         int        `json:"relative_value"`
			RelativeUnit          string     `json:"relative_unit"` // "minutes" | "hours" | "days"
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		body := strings.TrimSpace(req.Body)
		if body == "" {
			http.Error(w, "body is required", http.StatusBadRequest)
			return
		}
		channels := normalizeChannelList(req.Channels)
		if len(channels) == 0 {
			http.Error(w, "at least one valid channel (email, sms, chat) is required", http.StatusBadRequest)
			return
		}
		targetScope := strings.ToLower(strings.TrimSpace(req.TargetScope))
		if targetScope == "" {
			targetScope = "all"
		}
		switch targetScope {
		case "all", "group", "clients":
		default:
			http.Error(w, "target_scope must be all, group, or clients", http.StatusBadRequest)
			return
		}
		if targetScope == "group" && strings.TrimSpace(req.TargetGroupID) == "" {
			http.Error(w, "target_group_id is required for group scope", http.StatusBadRequest)
			return
		}
		if targetScope == "clients" && len(req.TargetClientIDs) == 0 {
			http.Error(w, "target_client_ids is required for clients scope", http.StatusBadRequest)
			return
		}

		triggerKind := strings.ToLower(strings.TrimSpace(req.TriggerKind))
		if triggerKind == "" {
			triggerKind = "fixed"
		}
		offsetMin := req.RelativeOffsetMinutes
		if offsetMin <= 0 && req.RelativeValue > 0 {
			switch strings.ToLower(strings.TrimSpace(req.RelativeUnit)) {
			case "days", "day":
				offsetMin = req.RelativeValue * 24 * 60
			case "hours", "hour":
				offsetMin = req.RelativeValue * 60
			default:
				offsetMin = req.RelativeValue
			}
		}
		switch triggerKind {
		case "fixed":
			if req.SendAt == nil {
				http.Error(w, "send_at is required for fixed scheduled messages", http.StatusBadRequest)
				return
			}
		case "before_workout":
			if offsetMin <= 0 {
				http.Error(w, "relative_offset_minutes (or relative_value) must be > 0 for before_workout trigger", http.StatusBadRequest)
				return
			}
		default:
			http.Error(w, "trigger_kind must be fixed or before_workout", http.StatusBadRequest)
			return
		}

		sm := &ScheduledMessage{
			ID:                    s.newEntityUUID("smsg-"),
			TrainerID:             me.UserID,
			TargetScope:           targetScope,
			TargetGroupID:         strings.TrimSpace(req.TargetGroupID),
			TargetClientIDs:       append([]string(nil), req.TargetClientIDs...),
			Channels:              channels,
			Subject:               strings.TrimSpace(req.Subject),
			Body:                  body,
			TriggerKind:           triggerKind,
			SendAt:                req.SendAt,
			RelativeOffsetMinutes: offsetMin,
			Active:                true,
			CreatedAt:             time.Now().UTC(),
		}
		s.mu.Lock()
		s.scheduledMessages[sm.ID] = sm
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, cloneScheduledMessage(sm))
	})))

	mux.Handle("PUT /api/fitness/scheduled-messages/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			http.Error(w, "trainer role required", http.StatusForbidden)
			return
		}
		var req struct {
			Active                *bool      `json:"active"`
			Subject               *string    `json:"subject"`
			Body                  *string    `json:"body"`
			Channels              []string   `json:"channels"`
			TargetScope           *string    `json:"target_scope"`
			TargetGroupID         *string    `json:"target_group_id"`
			TargetClientIDs       []string   `json:"target_client_ids"`
			TriggerKind           *string    `json:"trigger_kind"`
			SendAt                *time.Time `json:"send_at"`
			RelativeOffsetMinutes *int       `json:"relative_offset_minutes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		sm, ok := s.scheduledMessages[r.PathValue("id")]
		if !ok || sm.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "scheduled message not found", http.StatusNotFound)
			return
		}
		if req.Active != nil {
			sm.Active = *req.Active
		}
		if req.Subject != nil {
			sm.Subject = strings.TrimSpace(*req.Subject)
		}
		if req.Body != nil && strings.TrimSpace(*req.Body) != "" {
			sm.Body = strings.TrimSpace(*req.Body)
		}
		if len(req.Channels) > 0 {
			if ch := normalizeChannelList(req.Channels); len(ch) > 0 {
				sm.Channels = ch
			}
		}
		if req.TargetScope != nil {
			ts := strings.ToLower(strings.TrimSpace(*req.TargetScope))
			if ts == "all" || ts == "group" || ts == "clients" {
				sm.TargetScope = ts
			}
		}
		if req.TargetGroupID != nil {
			sm.TargetGroupID = strings.TrimSpace(*req.TargetGroupID)
		}
		if req.TargetClientIDs != nil {
			sm.TargetClientIDs = append([]string(nil), req.TargetClientIDs...)
		}
		if req.TriggerKind != nil {
			tk := strings.ToLower(strings.TrimSpace(*req.TriggerKind))
			if tk == "fixed" || tk == "before_workout" {
				sm.TriggerKind = tk
			}
		}
		if req.SendAt != nil {
			sm.SendAt = req.SendAt
		}
		if req.RelativeOffsetMinutes != nil && *req.RelativeOffsetMinutes > 0 {
			sm.RelativeOffsetMinutes = *req.RelativeOffsetMinutes
		}
		cp := cloneScheduledMessage(sm)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, cp)
	})))

	mux.Handle("DELETE /api/fitness/scheduled-messages/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			http.Error(w, "trainer role required", http.StatusForbidden)
			return
		}
		s.mu.Lock()
		sm, ok := s.scheduledMessages[r.PathValue("id")]
		if !ok || sm.TrainerID != me.UserID {
			s.mu.Unlock()
			http.Error(w, "scheduled message not found", http.StatusNotFound)
			return
		}
		delete(s.scheduledMessages, sm.ID)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))

	mux.Handle("POST /api/fitness/scheduled-messages/{id}/dispatch", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			http.Error(w, "trainer role required", http.StatusForbidden)
			return
		}
		s.mu.RLock()
		sm, ok := s.scheduledMessages[r.PathValue("id")]
		if !ok || sm.TrainerID != me.UserID {
			s.mu.RUnlock()
			http.Error(w, "scheduled message not found", http.StatusNotFound)
			return
		}
		cp := cloneScheduledMessage(sm)
		s.mu.RUnlock()

		sent, deduped, skipped := s.dispatchScheduledMessage(r.Context(), cp)
		writeJSON(w, http.StatusOK, map[string]any{
			"scheduled_message": cp,
			"dispatched":        sent,
			"deduplicated":      deduped,
			"skipped":           skipped,
		})
	})))

	// ---------- Form Checks (client_id / group_id scoped + access-checked) ----------

	mux.Handle("GET /api/fitness/form-checks", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID, groupID := parseScopeQuery(r)
		allowed, code, msg := s.resolveScopeClientIDs(me, clientID, groupID)
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}
		s.mu.RLock()
		out := make([]*FormCheck, 0)
		for _, fc := range s.formCheck {
			if !allowed[fc.ClientID] {
				continue
			}
			cp := *fc
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		slices.SortFunc(out, func(a, b *FormCheck) int { return b.CreatedAt.Compare(a.CreatedAt) })
		writeJSON(w, http.StatusOK, map[string]any{"form_checks": out})
	})))

	mux.Handle("POST /api/fitness/form-checks", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		prof := s.ensureProfile(u)
		var req struct {
			ClientID     string `json:"client_id"`
			WorkoutID    string `json:"workout_id"`
			WorkoutTitle string `json:"workout_title"`
			SessionID    string `json:"session_id"`
			MediaAssetID string `json:"media_asset_id"`
			ClientNotes  string `json:"client_notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.MediaAssetID == "" {
			http.Error(w, "media_asset_id is required", http.StatusBadRequest)
			return
		}
		clientID := req.ClientID
		if clientID == "" {
			clientID = u.ID
		}
		var cues []string
		title := req.WorkoutTitle
		s.mu.RLock()
		if wkt, ok := s.workouts[req.WorkoutID]; ok {
			cues = wkt.CoachingCues
			if title == "" {
				title = wkt.Title
			}
		}
		s.mu.RUnlock()
		if title == "" {
			title = "Exercise Form Check"
		}

		var blob *MediaBlob
		if s.deps.Media != nil {
			if asset, data, err := s.deps.Media.ReadAsset(req.MediaAssetID, 20<<20); err == nil {
				blob = &MediaBlob{ContentType: asset.ContentType, Data: data}
			}
		}
		aiEval, _ := s.gemini.EvaluateFormMedia(r.Context(), title, cues, req.ClientNotes, blob)

		trainerID := prof.TrainerID
		if trainerID == "" {
			trainerID = "trainer-default"
		}
		fc := &FormCheck{
			ID:           s.newEntityUUID("fc-"),
			ClientID:     clientID,
			TrainerID:    trainerID,
			WorkoutID:    req.WorkoutID,
			WorkoutTitle: title,
			SessionID:    req.SessionID,
			MediaAssetID: req.MediaAssetID,
			ClientNotes:  req.ClientNotes,
			AIEvaluation: aiEval,
			Status:       "pending",
			CreatedAt:    time.Now().UTC(),
		}
		s.mu.Lock()
		s.formCheck[fc.ID] = fc
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, fc)
	})))

	mux.Handle("POST /api/fitness/form-checks/{id}/review", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		var req struct {
			TrainerFeedback string `json:"trainer_feedback"`
			PostToChat      bool   `json:"post_to_chat"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		fc, ok := s.formCheck[r.PathValue("id")]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "form check not found", http.StatusNotFound)
			return
		}
		now := time.Now().UTC()
		fc.TrainerFeedback = strings.TrimSpace(req.TrainerFeedback)
		fc.Status = "reviewed"
		fc.ReviewedAt = &now
		cp := *fc
		s.mu.Unlock()

		if req.PostToChat && s.deps.Chat != nil && cp.TrainerFeedback != "" {
			room := s.deps.Chat.EnsureRoom("Coaching", "coaching", cp.ClientID, []string{u.ID, cp.ClientID}, nil)
			_, _ = s.deps.Chat.PostMessage(r.Context(), chat.Message{
				RoomID:       room.ID,
				SenderUserID: u.ID,
				SenderName:   u.DisplayName,
				SenderRole:   "trainer",
				Channel:      "app",
				Body:         fmt.Sprintf("**Form Check Feedback (%s):**\n%s", cp.WorkoutTitle, cp.TrainerFeedback),
				Status:       "sent",
			})
		}
		writeJSON(w, http.StatusOK, cp)
	})))

	// ---------- Legacy Scheduled Reminders (preserved for backward compatibility) ----------

	mux.Handle("GET /api/fitness/reminders", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		clientID, groupID := parseScopeQuery(r)
		allowed, code, msg := s.resolveScopeClientIDs(me, clientID, groupID)
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}
		s.mu.RLock()
		out := make([]*Reminder, 0)
		for _, rem := range s.reminders {
			if !allowed[rem.ClientID] {
				continue
			}
			cp := *rem
			out = append(out, &cp)
		}
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]any{"reminders": out})
	})))

	mux.Handle("POST /api/fitness/reminders", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		var req Reminder
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Message) == "" {
			http.Error(w, "title and message are required", http.StatusBadRequest)
			return
		}
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
		if !s.canAccessClient(me, req.ClientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		req.ID = s.newEntityUUID("rem-")
		req.TrainerID = u.ID
		if req.Kind == "" {
			req.Kind = "session"
		}
		if req.ScheduleTime == "" {
			req.ScheduleTime = "08:00"
		}
		if len(req.Channels) == 0 {
			req.Channels = []string{"sms", "email"}
		}
		req.Active = true
		req.CreatedAt = time.Now().UTC()
		s.mu.Lock()
		s.reminders[req.ID] = &req
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, req)
	})))

	mux.Handle("POST /api/fitness/reminders/{id}/send-now", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		rem, ok := s.reminders[r.PathValue("id")]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "reminder not found", http.StatusNotFound)
			return
		}
		now := time.Now().UTC()
		rem.LastSentAt = &now
		cp := *rem
		s.mu.Unlock()
		s.sendReminder(r.Context(), &cp)
		writeJSON(w, http.StatusOK, cp)
	})))

	mux.Handle("DELETE /api/fitness/reminders/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		delete(s.reminders, r.PathValue("id"))
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))
}

// ---------- Core Omnichannel Helpers ----------

// trainerOutboundEmail formats the trainer's outbound address:
// linked Gmail if connected, otherwise `coach+<trainer-slug>@<app-domain>`.
func (s *Service) trainerOutboundEmail(trainer *Profile) string {
	if trainer != nil && s.deps.Comms != nil {
		if linked, ok := s.deps.Comms.GetLinkedGmail(trainer.UserID); ok && linked != nil && linked.Email != "" {
			return linked.Email
		}
	}
	slug := "trainer"
	if trainer != nil {
		slug = slugifyTrainer(trainer.DisplayName)
		if slug == "" {
			slug = slugifyTrainer(trainer.UserID)
		}
		if slug == "" {
			slug = "trainer"
		}
	}
	return fmt.Sprintf("coach+%s@%s", slug, s.appMailDomain())
}

func (s *Service) appMailDomain() string {
	if s.deps.Config != nil {
		if origin := strings.TrimSpace(s.deps.Config.PublicOrigin); origin != "" {
			if parsed, err := url.Parse(origin); err == nil {
				host := strings.ToLower(parsed.Hostname())
				if host != "" && host != "localhost" && host != "127.0.0.1" {
					return host
				}
			}
		}
		for _, addr := range []string{s.deps.Config.TelnyxFromEmail, s.deps.Config.ResendFromEmail, s.deps.Config.SMTPFromEmail} {
			if _, dom, ok := strings.Cut(strings.TrimSpace(addr), "@"); ok && dom != "" {
				return strings.ToLower(dom)
			}
		}
	}
	return "fitness.app"
}

func slugifyTrainer(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// HandleInboundMessage enforces the strict anti-spam policy (only registered client emails/phones accepted)
// and routes replies to mirrored Chat emails/SMS back into the Chat thread.
func (s *Service) HandleInboundMessage(ctx context.Context, msg comms.InboundMessage) InboundResult {
	ch := normalizeMessageChannel(string(msg.Channel))
	if ch != "email" && ch != "sms" {
		return InboundResult{Accepted: false, Reason: "unsupported inbound channel"}
	}

	var client *Profile
	if ch == "email" {
		client = s.findRegisteredClientByEmail(msg.From)
		if client == nil {
			if s.deps.Logger != nil {
				s.deps.Logger.Info("fitness.inbound.spam_rejected", "channel", ch, "from", msg.From, "to", msg.To)
			}
			return InboundResult{Accepted: false, Reason: "anti-spam: sender email is not a registered client"}
		}
	} else {
		client = s.findRegisteredClientByPhone(msg.From)
		if client == nil {
			if s.deps.Logger != nil {
				s.deps.Logger.Info("fitness.inbound.unmatched_sms", "from", msg.From)
			}
			return InboundResult{Accepted: false, Reason: "sender phone is not a registered client"}
		}
	}

	trainerID := client.TrainerID
	if trainerID == "" {
		trainerID = "trainer-default"
	}

	// Replies to mirrored Chat emails/SMS land directly in the Chat pane.
	routedChannel := ch
	replyCtx := ""
	if s.isMirroredChatReply(client, ch, msg.Subject) {
		routedChannel = "chat"
		replyCtx = fmt.Sprintf("Mirrored reply via %s", ch)
	}

	stored, thread := s.appendClientMessage(ctx, client, trainerID, sendMessageOptions{
		Channel:      routedChannel,
		Subject:      strings.TrimSpace(msg.Subject),
		Body:         strings.TrimSpace(msg.Body),
		ReplyContext: replyCtx,
	})
	return InboundResult{
		Accepted:      true,
		RoutedChannel: routedChannel,
		Thread:        thread,
		Message:       stored,
	}
}

func (s *Service) findRegisteredClientByEmail(from string) *Profile {
	addr := extractEmailAddress(from)
	if addr == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.Role != "client" || p.Email == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(p.Email), addr) {
			return cloneProfile(p)
		}
	}
	return nil
}

func (s *Service) findRegisteredClientByPhone(from string) *Profile {
	norm := normalizePhone(from)
	if norm == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.Role != "client" || p.PhoneNumber == "" {
			continue
		}
		if normalizePhone(p.PhoneNumber) == norm {
			return cloneProfile(p)
		}
	}
	return nil
}

func (s *Service) isMirroredChatReply(client *Profile, inboundChannel, subject string) bool {
	if client == nil {
		return false
	}
	lowerSubj := strings.ToLower(strings.TrimSpace(subject))
	if strings.Contains(lowerSubj, "[chat]") {
		return true
	}
	// If the client has chat mirroring enabled for this channel and the most recent
	// trainer message sent to this client on this channel was a mirrored chat message,
	// route the reply directly back into Chat.
	mirrorEnabled := (inboundChannel == "email" && client.ChatMirrorEmail) ||
		(inboundChannel == "sms" && client.ChatMirrorSMS)
	if !mirrorEnabled {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var latestChatMirror, latestDirect time.Time
	for _, th := range s.messageThreads {
		if th.ClientID != client.UserID {
			continue
		}
		for _, m := range s.messages[th.ID] {
			if m.SenderRole != "trainer" {
				continue
			}
			if th.Channel == "chat" && slices.Contains(m.MirroredChannels, inboundChannel) && m.CreatedAt.After(latestChatMirror) {
				latestChatMirror = m.CreatedAt
			}
			if th.Channel == inboundChannel && m.CreatedAt.After(latestDirect) {
				latestDirect = m.CreatedAt
			}
		}
	}
	return !latestChatMirror.IsZero() && !latestChatMirror.Before(latestDirect)
}

func (s *Service) sendTrainerMessageToClient(ctx context.Context, trainer, client *Profile, opts sendMessageOptions) (*Message, string) {
	ch := normalizeMessageChannel(opts.Channel)
	switch ch {
	case "email":
		if client.OptOutEmail {
			return nil, "opted_out_email"
		}
	case "sms":
		if client.OptOutSMS {
			return nil, "opted_out_sms"
		}
	case "chat":
		if client.OptOutChat {
			return nil, "opted_out_chat"
		}
	default:
		return nil, "invalid_channel"
	}

	now := time.Now().UTC()
	priority := resolveMessagePriority(opts.Priority, opts.InWorkout, opts.SessionID)
	inWorkoutSessionID := strings.TrimSpace(opts.SessionID)
	if opts.InWorkout && inWorkoutSessionID == "" {
		inWorkoutSessionID = "in-workout"
	}

	subject := strings.TrimSpace(opts.Subject)
	if ch == "email" && subject == "" {
		subject = "Message from " + trainer.DisplayName
	}

	var extID string
	var mirrored []string

	switch ch {
	case "email":
		if s.deps.Comms != nil && client.Email != "" {
			rec, _ := s.deps.Comms.SendEmailAsUser(ctx, trainer.UserID, comms.OutboundMessage{
				Channel: comms.ChannelEmail,
				To:      client.Email,
				Subject: subject,
				Body:    opts.Body,
			})
			if rec != nil {
				extID = rec.ExternalID
				if extID == "" {
					extID = rec.ID
				}
			}
		}
	case "sms":
		if s.deps.Comms != nil && client.PhoneNumber != "" {
			rec, _ := s.deps.Comms.Send(ctx, comms.OutboundMessage{
				Channel: comms.ChannelSMS,
				To:      client.PhoneNumber,
				Body:    opts.Body,
			})
			if rec != nil {
				extID = rec.ExternalID
				if extID == "" {
					extID = rec.ID
				}
			}
		}
	case "chat":
		if s.deps.Chat != nil {
			room := s.deps.Chat.EnsureRoom(
				fmt.Sprintf("Coaching: %s", client.DisplayName),
				"coaching",
				client.UserID,
				[]string{trainer.UserID, client.UserID},
				map[string]any{"client_id": client.UserID},
			)
			_, _ = s.deps.Chat.PostMessage(ctx, chat.Message{
				RoomID:       room.ID,
				SenderUserID: trainer.UserID,
				SenderName:   trainer.DisplayName,
				SenderRole:   "trainer",
				Channel:      "app",
				Body:         opts.Body,
				Status:       "sent",
			})
		}
		if s.deps.Notify != nil {
			s.deps.Notify.Send(ctx, notify.Notification{
				UserID:  client.UserID,
				Title:   "New chat from " + trainer.DisplayName,
				Body:    opts.Body,
				LinkURL: "/messages",
				Level:   "info",
			})
		}
		// Chat -> Email/SMS mirroring (respecting opt-out AND scheduled-message deduplication).
		if client.ChatMirrorEmail && !client.OptOutEmail && !opts.SuppressMirrorEmail && client.Email != "" {
			mirrored = append(mirrored, "email")
			if s.deps.Comms != nil {
				mirrorSubj := "[Chat] Message from " + trainer.DisplayName
				if subject != "" {
					mirrorSubj = "[Chat] " + subject
				}
				_, _ = s.deps.Comms.SendEmailAsUser(ctx, trainer.UserID, comms.OutboundMessage{
					Channel: comms.ChannelEmail,
					To:      client.Email,
					Subject: mirrorSubj,
					Body:    opts.Body + "\n\n(Reply to this email to respond directly in Chat.)",
				})
			}
		}
		if client.ChatMirrorSMS && !client.OptOutSMS && !opts.SuppressMirrorSMS && client.PhoneNumber != "" {
			mirrored = append(mirrored, "sms")
			if s.deps.Comms != nil {
				_, _ = s.deps.Comms.Send(ctx, comms.OutboundMessage{
					Channel: comms.ChannelSMS,
					To:      client.PhoneNumber,
					Body:    "[Chat] " + opts.Body,
				})
			}
		}
	}

	s.mu.Lock()
	th := s.ensureThreadLocked(trainer.UserID, client.UserID, ch, subject, now)
	if priority == "high" || priority == "in_workout" {
		th.Priority = priority
	}
	if inWorkoutSessionID != "" {
		th.SessionID = inWorkoutSessionID
	}
	th.RepliedViaChat = false
	th.LastMessageAt = now

	m := &Message{
		ID:                 s.newEntityUUID("msg-"),
		ThreadID:           th.ID,
		ClientID:           client.UserID,
		TrainerID:          trainer.UserID,
		SenderID:           trainer.UserID,
		SenderName:         trainer.DisplayName,
		SenderRole:         "trainer",
		Channel:            ch,
		Body:               opts.Body,
		ReplyContext:       opts.ReplyContext,
		InWorkoutSessionID: inWorkoutSessionID,
		Priority:           priority,
		MirroredChannels:   mirrored,
		ExternalMessageID:  extID,
		CreatedAt:          now,
	}
	s.messages[th.ID] = append(s.messages[th.ID], m)
	cp := *m
	cp.MirroredChannels = append([]string(nil), m.MirroredChannels...)
	s.mu.Unlock()

	return &cp, ""
}

func (s *Service) appendClientMessage(ctx context.Context, client *Profile, trainerID string, opts sendMessageOptions) (*Message, *MessageThread) {
	ch := normalizeMessageChannel(opts.Channel)
	if ch == "" {
		ch = "chat"
	}
	now := time.Now().UTC()
	priority := resolveMessagePriority(opts.Priority, opts.InWorkout, opts.SessionID)
	inWorkoutSessionID := strings.TrimSpace(opts.SessionID)
	if opts.InWorkout && inWorkoutSessionID == "" {
		inWorkoutSessionID = "in-workout"
	}

	s.mu.Lock()
	th := s.ensureThreadLocked(trainerID, client.UserID, ch, opts.Subject, now)
	if priority == "high" || priority == "in_workout" {
		th.Priority = priority
	}
	if inWorkoutSessionID != "" {
		th.SessionID = inWorkoutSessionID
	}
	th.LastMessageAt = now

	m := &Message{
		ID:                 s.newEntityUUID("msg-"),
		ThreadID:           th.ID,
		ClientID:           client.UserID,
		TrainerID:          trainerID,
		SenderID:           client.UserID,
		SenderName:         client.DisplayName,
		SenderRole:         "client",
		Channel:            ch,
		Body:               opts.Body,
		ReplyContext:       opts.ReplyContext,
		InWorkoutSessionID: inWorkoutSessionID,
		Priority:           priority,
		CreatedAt:          now,
	}
	s.messages[th.ID] = append(s.messages[th.ID], m)
	msgCopy := *m
	thCopy := *th
	s.mu.Unlock()

	if s.deps.Notify != nil && trainerID != "" {
		level := "info"
		title := fmt.Sprintf("Message from %s (%s)", client.DisplayName, strings.ToUpper(ch))
		if priority == "high" || priority == "in_workout" {
			level = "warning"
			title = fmt.Sprintf("In-Workout Priority Chat from %s", client.DisplayName)
		}
		s.deps.Notify.Send(ctx, notify.Notification{
			UserID:  trainerID,
			Title:   title,
			Body:    opts.Body,
			LinkURL: "/messages",
			Level:   level,
		})
	}
	return &msgCopy, &thCopy
}

func (s *Service) isUnlinkedClient(clientID string) bool {
	if clientID == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.profiles[clientID]
	return ok && p.Role == RoleClient && p.Unlinked
}

func (s *Service) ensureThreadLocked(trainerID, clientID, channel, subject string, now time.Time) *MessageThread {
	for _, th := range s.messageThreads {
		if th.ClientID == clientID && th.Channel == channel && (th.TrainerID == trainerID || trainerID == "" || th.TrainerID == "intake-queue") {
			if th.Subject == "" && subject != "" {
				th.Subject = subject
			}
			return th
		}
	}
	th := &MessageThread{
		ID:            s.newEntityUUID("th-"),
		TrainerID:     trainerID,
		ClientID:      clientID,
		Channel:       channel,
		Subject:       subject,
		Priority:      "normal",
		LastMessageAt: now,
		CreatedAt:     now,
	}
	s.messageThreads[th.ID] = th
	return th
}

// dispatchScheduledMessage resolves targets dynamically (so ALL auto-includes future clients)
// and enforces deduplication when both chat + email/sms are selected for a client with mirroring.
func (s *Service) dispatchScheduledMessage(ctx context.Context, sm *ScheduledMessage) ([]*Message, []DeduplicationRecord, []SkippedRecipient) {
	trainer := s.getProfile(sm.TrainerID)
	if trainer == nil {
		return nil, nil, nil
	}

	targetIDs := s.resolveScheduledTargets(trainer, sm)
	hasEmail := slices.Contains(sm.Channels, "email")
	hasSMS := slices.Contains(sm.Channels, "sms")
	hasChat := slices.Contains(sm.Channels, "chat")

	dispatched := make([]*Message, 0)
	deduped := make([]DeduplicationRecord, 0)
	skipped := make([]SkippedRecipient, 0)

	for _, cid := range targetIDs {
		cli := s.getProfile(cid)
		if cli == nil {
			continue
		}
		// Deduplication rule: if Email/SMS is explicitly selected in the scheduled message
		// AND the client will receive that direct Email/SMS (not opted out), suppress the
		// mirrored Email/SMS from Chat so the client receives at most 1 Email and 1 SMS.
		suppressMirrorEmail := hasEmail && !cli.OptOutEmail
		suppressMirrorSMS := hasSMS && !cli.OptOutSMS

		if hasChat && suppressMirrorEmail && cli.ChatMirrorEmail {
			deduped = append(deduped, DeduplicationRecord{
				ClientID:          cli.UserID,
				SuppressedChannel: "email",
				Reason:            "deduplicated: email already selected in scheduled message",
			})
		}
		if hasChat && suppressMirrorSMS && cli.ChatMirrorSMS {
			deduped = append(deduped, DeduplicationRecord{
				ClientID:          cli.UserID,
				SuppressedChannel: "sms",
				Reason:            "deduplicated: sms already selected in scheduled message",
			})
		}

		for _, ch := range sm.Channels {
			msg, skipReason := s.sendTrainerMessageToClient(ctx, trainer, cli, sendMessageOptions{
				Channel:             ch,
				Subject:             sm.Subject,
				Body:                sm.Body,
				SuppressMirrorEmail: suppressMirrorEmail,
				SuppressMirrorSMS:   suppressMirrorSMS,
			})
			if skipReason != "" {
				skipped = append(skipped, SkippedRecipient{
					ClientID:   cli.UserID,
					ClientName: cli.DisplayName,
					Channel:    ch,
					Reason:     skipReason,
				})
				continue
			}
			dispatched = append(dispatched, msg)
		}
	}

	now := time.Now().UTC()
	s.mu.Lock()
	if stored, ok := s.scheduledMessages[sm.ID]; ok {
		stored.LastDispatchedAt = &now
	}
	sm.LastDispatchedAt = &now
	s.mu.Unlock()

	return dispatched, deduped, skipped
}

func (s *Service) resolveScheduledTargets(trainer *Profile, sm *ScheduledMessage) []string {
	var ids []string
	switch sm.TargetScope {
	case "all":
		allowed := s.accessibleClientIDs(trainer)
		for cid := range allowed {
			ids = append(ids, cid)
		}
	case "group":
		allowed, code, _ := s.resolveScopeClientIDs(trainer, "", sm.TargetGroupID)
		if code == http.StatusOK {
			for cid := range allowed {
				ids = append(ids, cid)
			}
		}
	case "clients":
		for _, cid := range sm.TargetClientIDs {
			if s.canAccessClient(trainer, cid) {
				ids = append(ids, cid)
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (s *Service) dispatchDueScheduledMessages(ctx context.Context, now time.Time) {
	s.mu.RLock()
	candidates := make([]*ScheduledMessage, 0, len(s.scheduledMessages))
	for _, sm := range s.scheduledMessages {
		if sm.Active {
			candidates = append(candidates, cloneScheduledMessage(sm))
		}
	}
	s.mu.RUnlock()

	for _, sm := range candidates {
		switch sm.TriggerKind {
		case "fixed":
			if sm.SendAt != nil && sm.LastDispatchedAt == nil && !now.Before(*sm.SendAt) {
				s.dispatchScheduledMessage(ctx, sm)
			}
		case "before_workout":
			if sm.RelativeOffsetMinutes <= 0 {
				continue
			}
			if sm.LastDispatchedAt != nil && now.Sub(*sm.LastDispatchedAt) < 10*time.Minute {
				continue
			}
			if s.hasWorkoutDueForRelativeMessage(sm, now) {
				s.dispatchScheduledMessage(ctx, sm)
			}
		}
	}
}

func (s *Service) hasWorkoutDueForRelativeMessage(sm *ScheduledMessage, now time.Time) bool {
	trainer := s.getProfile(sm.TrainerID)
	if trainer == nil {
		return false
	}
	targets := make(map[string]bool)
	for _, cid := range s.resolveScheduledTargets(trainer, sm) {
		targets[cid] = true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.sessions {
		if !targets[sess.ClientID] || sess.Status == "canceled" || sess.Completed {
			continue
		}
		startTime := sess.StartTime
		if startTime == "" {
			startTime = "09:00"
		}
		scheduledAt, err := time.Parse("2006-01-02 15:04", sess.ScheduledDate+" "+startTime)
		if err != nil {
			continue
		}
		fireAt := scheduledAt.Add(-time.Duration(sm.RelativeOffsetMinutes) * time.Minute)
		diff := now.Sub(fireAt)
		if diff >= 0 && diff < 2*time.Minute {
			return true
		}
	}
	return false
}

// ---------- Utility Helpers ----------

// parseScopeQuery extracts client_id / group_id from either ?scope=all|client:<id>|group:<id>
// or direct ?client_id=<id>&group_id=<id> query parameters.
func parseScopeQuery(r *http.Request) (clientID, groupID string) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if scope != "" && scope != "all" {
		if after, ok := strings.CutPrefix(scope, "client:"); ok {
			clientID = strings.TrimSpace(after)
		} else if after, ok := strings.CutPrefix(scope, "group:"); ok {
			groupID = strings.TrimSpace(after)
		}
	}
	if clientID == "" {
		clientID = strings.TrimSpace(r.URL.Query().Get("client_id"))
	}
	if groupID == "" {
		groupID = strings.TrimSpace(r.URL.Query().Get("group_id"))
	}
	return clientID, groupID
}

func normalizeMessageChannel(ch string) string {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "email":
		return "email"
	case "sms":
		return "sms"
	case "chat", "app":
		return "chat"
	default:
		return ""
	}
}

func normalizeChannelList(in []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(in))
	for _, raw := range in {
		ch := normalizeMessageChannel(raw)
		if ch != "" && !seen[ch] {
			seen[ch] = true
			out = append(out, ch)
		}
	}
	return out
}

func resolveMessagePriority(priority string, inWorkout bool, sessionID string) string {
	p := strings.ToLower(strings.TrimSpace(priority))
	if inWorkout || strings.TrimSpace(sessionID) != "" || p == "high" || p == "in_workout" {
		return "high"
	}
	return "normal"
}

func extractEmailAddress(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if parsed, err := mail.ParseAddress(raw); err == nil && parsed.Address != "" {
		return strings.ToLower(strings.TrimSpace(parsed.Address))
	}
	return strings.ToLower(raw)
}

func isThreadUnanswered(th *MessageThread, msgs []*Message) bool {
	if th == nil || (th.Channel != "email" && th.Channel != "sms") || th.RepliedViaChat || len(msgs) == 0 {
		return false
	}
	return msgs[len(msgs)-1].SenderRole == "trainer"
}

func threadPriorityRank(priority string) int {
	if priority == "high" || priority == "in_workout" {
		return 0
	}
	return 1
}

func sortThreadViews(list []MessageThreadView) {
	slices.SortFunc(list, func(a, b MessageThreadView) int {
		if pa, pb := threadPriorityRank(a.Priority), threadPriorityRank(b.Priority); pa != pb {
			return pa - pb
		}
		return b.LastMessageAt.Compare(a.LastMessageAt)
	})
}

func cloneScheduledMessage(sm *ScheduledMessage) *ScheduledMessage {
	cp := *sm
	cp.TargetClientIDs = append([]string(nil), sm.TargetClientIDs...)
	cp.Channels = append([]string(nil), sm.Channels...)
	if sm.SendAt != nil {
		t := *sm.SendAt
		cp.SendAt = &t
	}
	if sm.LastDispatchedAt != nil {
		t := *sm.LastDispatchedAt
		cp.LastDispatchedAt = &t
	}
	return &cp
}
