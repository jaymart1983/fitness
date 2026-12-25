package domain

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
)

func (s *Service) registerProgramRoutes(mux *http.ServeMux) {
	reqAuth := s.deps.Auth.RequireAuth
	s.registerProgramBuilderRoutes(mux)

	// GET /api/fitness/programs — list programs scoped by client_id or group_id.
	mux.Handle("GET /api/fitness/programs", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed, code, msg := s.resolveScopeClientIDs(me, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}
		s.mu.RLock()
		out := make([]*Program, 0)
		for _, p := range s.programs {
			if !allowed[p.ClientID] {
				continue
			}
			out = append(out, s.enrichProgramLocked(p))
		}
		s.mu.RUnlock()
		slices.SortFunc(out, func(a, b *Program) int {
			if cmp := b.UpdatedAt.Compare(a.UpdatedAt); cmp != 0 {
				return cmp
			}
			return b.CreatedAt.Compare(a.CreatedAt)
		})
		writeJSON(w, http.StatusOK, map[string]any{"programs": out})
	})))

	// POST /api/fitness/programs — create a program (legacy-compatible, also supports RecurrenceRule).
	mux.Handle("POST /api/fitness/programs", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		var req Program
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Name) == "" {
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}
		if req.ClientID == "" {
			req.ClientID = u.ID
		}
		if !s.canAccessClient(me, req.ClientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		now := time.Now().UTC()
		req.ID = s.newEntityUUID("prg-")
		req.TrainerID = u.ID
		if req.Weeks <= 0 {
			req.Weeks = 4
		}
		if req.ReviewIntervalDays <= 0 {
			req.ReviewIntervalDays = defaultProgramReviewIntervalDays
		}
		req.Active = true
		req.CreatedAt = now
		req.UpdatedAt = now
		revAt := now
		req.LastReviewedAt = &revAt
		if len(req.ScheduleWorkouts) == 0 && req.RecurrenceRule != nil && len(req.RecurrenceRule.Workouts) > 0 {
			req.ScheduleWorkouts = append([]ProgramScheduledWorkout(nil), req.RecurrenceRule.Workouts...)
		}
		if req.RecurrenceRule != nil && len(req.RecurrenceRule.DaysOfWeek) > 0 {
			normRule, resolvedWeeks, err := normalizeRecurrenceRule(req.RecurrenceRule, req.Weeks, req.RecurrenceRule.Months, now)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			req.RecurrenceRule = normRule
			req.Weeks = resolvedWeeks
		}

		s.mu.Lock()
		req.ScheduleWorkouts = s.normalizeProgramWorkoutsLocked(req.ScheduleWorkouts)
		if req.RecurrenceRule != nil {
			req.RecurrenceRule.Workouts = append([]ProgramScheduledWorkout(nil), req.ScheduleWorkouts...)
		}
		s.programs[req.ID] = cloneProgram(&req)
		if req.RecurrenceRule != nil && len(req.RecurrenceRule.DaysOfWeek) > 0 {
			s.applyRecurrenceScheduleLocked(s.programs[req.ID], req.RecurrenceRule, "", now)
		}
		s.recordProgramHistoryLocked(s.programs[req.ID], me, "program_created",
			fmt.Sprintf("Created program %q", req.Name),
			map[string]any{"name": req.Name, "statement": req.Statement, "weeks": req.Weeks},
			now,
		)
		saved := s.enrichProgramLocked(s.programs[req.ID])
		s.mu.Unlock()
		writeJSON(w, http.StatusCreated, saved)
	})))

	// PATCH /api/fitness/programs/{id} — Trainer edits program title/statement/active status/review interval.
	mux.Handle("PATCH /api/fitness/programs/{id}", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			http.Error(w, "only trainers can update programs", http.StatusForbidden)
			return
		}
		progID := strings.TrimSpace(r.PathValue("id"))
		var req struct {
			Name               *string                    `json:"name"`
			Statement          *string                    `json:"statement"`
			Active             *bool                      `json:"active"`
			ReviewIntervalDays *int                       `json:"review_interval_days"`
			ScheduleWorkouts   *[]ProgramScheduledWorkout `json:"schedule_workouts"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		s.mu.RLock()
		existing, ok := s.programs[progID]
		if !ok {
			s.mu.RUnlock()
			http.Error(w, "program not found", http.StatusNotFound)
			return
		}
		clientID := existing.ClientID
		s.mu.RUnlock()

		if !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		s.mu.Lock()
		prog, ok := s.programs[progID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "program not found", http.StatusNotFound)
			return
		}
		if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
			prog.Name = strings.TrimSpace(*req.Name)
		}
		if req.Statement != nil {
			prog.Statement = strings.TrimSpace(*req.Statement)
		}
		if req.Active != nil {
			prog.Active = *req.Active
		}
		if req.ReviewIntervalDays != nil && *req.ReviewIntervalDays > 0 {
			prog.ReviewIntervalDays = *req.ReviewIntervalDays
		}
		if req.ScheduleWorkouts != nil {
			prog.ScheduleWorkouts = s.normalizeProgramWorkoutsLocked(*req.ScheduleWorkouts)
			if prog.RecurrenceRule != nil {
				prog.RecurrenceRule.Workouts = append([]ProgramScheduledWorkout(nil), prog.ScheduleWorkouts...)
			}
		}
		now := s.nextProgramHistoryTimeLocked(progID)
		prog.UpdatedAt = now
		s.recordProgramHistoryLocked(prog, me, "program_updated",
			fmt.Sprintf("Updated program %q", prog.Name),
			map[string]any{
				"name":                 prog.Name,
				"statement":            prog.Statement,
				"active":               prog.Active,
				"review_interval_days": prog.ReviewIntervalDays,
			},
			now,
		)
		snap := s.enrichProgramLocked(prog)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, snap)
	})))

	// POST /api/fitness/programs/{id}/review — Trainer marks a program reviewed (resets 3-month review timer).
	mux.Handle("POST /api/fitness/programs/{id}/review", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			http.Error(w, "only trainers can review programs", http.StatusForbidden)
			return
		}
		progID := strings.TrimSpace(r.PathValue("id"))
		var req struct {
			ReviewIntervalDays *int `json:"review_interval_days"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		s.mu.RLock()
		existing, ok := s.programs[progID]
		if !ok {
			s.mu.RUnlock()
			http.Error(w, "program not found", http.StatusNotFound)
			return
		}
		clientID := existing.ClientID
		s.mu.RUnlock()

		if !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		s.mu.Lock()
		prog, ok := s.programs[progID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "program not found", http.StatusNotFound)
			return
		}
		now := time.Now().UTC()
		t := now
		prog.LastReviewedAt = &t
		prog.NeedsPlanUpdate = false
		if req.ReviewIntervalDays != nil && *req.ReviewIntervalDays > 0 {
			prog.ReviewIntervalDays = *req.ReviewIntervalDays
		} else if prog.ReviewIntervalDays <= 0 {
			prog.ReviewIntervalDays = defaultProgramReviewIntervalDays
		}
		prog.UpdatedAt = now
		snap := cloneProgram(prog)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"program": snap})
	})))

	// GET /api/fitness/programs/thread — reverse-chronological thread of client_goal and trainer_plan
	// entries scoped by client_id or group_id (or all accessible clients for Trainer aggregate view).
	mux.Handle("GET /api/fitness/programs/thread", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		allowed, code, msg := s.resolveScopeClientIDs(me, r.URL.Query().Get("client_id"), r.URL.Query().Get("group_id"))
		if code != http.StatusOK {
			http.Error(w, msg, code)
			return
		}

		s.mu.RLock()
		entries := make([]*ProgramEntry, 0)
		for cid, list := range s.programEntries {
			if !allowed[cid] {
				continue
			}
			for _, e := range list {
				entries = append(entries, cloneProgramEntry(e))
			}
		}

		progs := make([]*Program, 0)
		progIDs := make(map[string]bool)
		needsReviewClientsSet := make(map[string]bool)
		for _, p := range s.programs {
			if !allowed[p.ClientID] {
				continue
			}
			progs = append(progs, s.enrichProgramLocked(p))
			progIDs[p.ID] = true
			if p.Active && p.NeedsPlanUpdate {
				needsReviewClientsSet[p.ClientID] = true
			}
		}

		sessions := make([]*ScheduledSession, 0)
		for _, ses := range s.sessions {
			if !allowed[ses.ClientID] {
				continue
			}
			if ses.ProgramID == "" || !progIDs[ses.ProgramID] {
				continue
			}
			sessions = append(sessions, cloneScheduledSession(ses))
		}
		s.mu.RUnlock()

		// Reverse-chronological order: newest entries at the top.
		slices.SortFunc(entries, func(a, b *ProgramEntry) int {
			if cmp := b.CreatedAt.Compare(a.CreatedAt); cmp != 0 {
				return cmp
			}
			return strings.Compare(b.ID, a.ID)
		})

		slices.SortFunc(progs, func(a, b *Program) int {
			if cmp := b.UpdatedAt.Compare(a.UpdatedAt); cmp != 0 {
				return cmp
			}
			return b.CreatedAt.Compare(a.CreatedAt)
		})

		slices.SortFunc(sessions, func(a, b *ScheduledSession) int {
			if cmp := strings.Compare(a.ScheduledDate, b.ScheduledDate); cmp != 0 {
				return cmp
			}
			if cmp := strings.Compare(a.StartTime, b.StartTime); cmp != 0 {
				return cmp
			}
			return strings.Compare(a.ID, b.ID)
		})

		needsReviewClients := make([]string, 0, len(needsReviewClientsSet))
		for cid := range needsReviewClientsSet {
			needsReviewClients = append(needsReviewClients, cid)
		}
		slices.Sort(needsReviewClients)

		writeJSON(w, http.StatusOK, map[string]any{
			"entries":                   entries,
			"programs":                  progs,
			"sessions":                  sessions,
			"needs_plan_review":         len(needsReviewClients) > 0,
			"needs_plan_review_clients": needsReviewClients,
		})
	})))

	// POST /api/fitness/programs/goals — client (or trainer on client's behalf) adds/updates goals.
	// Inserts a new client_goal entry at the top of the thread, preserves all prior entries,
	// flags needs_plan_update / needs_plan_review on the client's program, and notifies the trainer.
	mux.Handle("POST /api/fitness/programs/goals", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)

		var req struct {
			ClientID  string `json:"client_id"`
			ProgramID string `json:"program_id"`
			Title     string `json:"title"`
			Body      string `json:"body"`
			Goal      string `json:"goal"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		body := strings.TrimSpace(req.Body)
		if body == "" {
			body = strings.TrimSpace(req.Goal)
		}
		if body == "" {
			http.Error(w, "goal body is required", http.StatusBadRequest)
			return
		}
		clientID := strings.TrimSpace(req.ClientID)
		if clientID == "" {
			clientID = me.UserID
		}
		if !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = "Updated Fitness Goals"
		}

		var (
			entrySnap  *ProgramEntry
			progSnap   *Program
			trainerID  string
			sharedIDs  []string
			clientName string
		)

		s.mu.Lock()
		now := s.nextProgramEntryTimeLocked(clientID)

		clientName = me.DisplayName
		if cp, ok := s.profiles[clientID]; ok {
			clientName = cp.DisplayName
			cp.Goals = body
			cp.UpdatedAt = now
			trainerID = cp.TrainerID
			sharedIDs = append([]string(nil), cp.SharedWithTrainerIDs...)
		}

		prog := s.findClientActiveProgramLocked(clientID, strings.TrimSpace(req.ProgramID))
		if prog == nil {
			if trainerID == "" && isCoachProfile(me) {
				trainerID = me.UserID
			}
			prog = &Program{
				ID:              s.newEntityUUID("prg-"),
				TrainerID:       trainerID,
				ClientID:        clientID,
				Name:            "Personal Training Program",
				Goal:            body,
				Weeks:           12,
				NeedsPlanUpdate: true,
				Active:          true,
				CreatedAt:       now,
				UpdatedAt:       now,
			}
			s.programs[prog.ID] = prog
		} else {
			if trainerID == "" {
				trainerID = prog.TrainerID
			}
			prog.Goal = body
			prog.NeedsPlanUpdate = true
			prog.UpdatedAt = now
		}

		if trainerID == "" {
			trainerID = "trainer-default"
		}

		entry := &ProgramEntry{
			ID:         s.newEntityUUID("pent-"),
			ProgramID:  prog.ID,
			ClientID:   clientID,
			TrainerID:  trainerID,
			EntryType:  "client_goal",
			AuthorID:   me.UserID,
			AuthorName: me.DisplayName,
			Title:      title,
			Body:       body,
			CreatedAt:  now,
		}
		s.programEntries[clientID] = append([]*ProgramEntry{entry}, s.programEntries[clientID]...)
		entrySnap = cloneProgramEntry(entry)
		progSnap = cloneProgram(prog)
		s.mu.Unlock()

		// Notify the assigned trainer (and any shared trainers) to review & update the plan.
		if s.deps.Notify != nil {
			notified := make(map[string]bool)
			recipients := append([]string{trainerID}, sharedIDs...)
			for _, tid := range recipients {
				if tid == "" || tid == me.UserID || notified[tid] {
					continue
				}
				notified[tid] = true
				s.deps.Notify.Send(r.Context(), notify.Notification{
					UserID:  tid,
					Title:   fmt.Sprintf("%s updated their fitness goals", clientName),
					Body:    programSnippet(body, 160),
					LinkURL: "/program",
					Level:   "warn",
				})
			}
		}

		writeJSON(w, http.StatusCreated, map[string]any{
			"entry":             entrySnap,
			"program":           progSnap,
			"needs_plan_review": true,
		})
	})))

	// POST /api/fitness/programs/plans — trainer publishes a tailored plan statement + optional
	// recurring schedule rule. Inserts a new trainer_plan entry at the top above prior entries,
	// clears needs_plan_update, and auto-generates (or non-destructively updates) future sessions.
	mux.Handle("POST /api/fitness/programs/plans", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			http.Error(w, "only trainers can publish training plans", http.StatusForbidden)
			return
		}

		var req struct {
			ProgramID          string                    `json:"program_id"`
			ClientID           string                    `json:"client_id"`
			Name               string                    `json:"name"`
			Title              string                    `json:"title"`
			Goal               string                    `json:"goal"`
			Statement          string                    `json:"statement"`
			Body               string                    `json:"body"`
			Weeks              int                       `json:"weeks"`
			Months             int                       `json:"months"`
			RecurrenceRule     *RecurrenceRule           `json:"recurrence_rule"`
			ScheduleWorkouts   []ProgramScheduledWorkout `json:"schedule_workouts"`
			ReviewIntervalDays int                       `json:"review_interval_days"`
			CreateNew          bool                      `json:"create_new"`
			WorkoutTitle       string                    `json:"workout_title"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		statement := strings.TrimSpace(req.Statement)
		if statement == "" {
			statement = strings.TrimSpace(req.Body)
		}
		if statement == "" {
			http.Error(w, "plan statement is required", http.StatusBadRequest)
			return
		}

		clientID := strings.TrimSpace(req.ClientID)
		progID := strings.TrimSpace(req.ProgramID)
		if clientID == "" && progID != "" {
			s.mu.RLock()
			if existing, ok := s.programs[progID]; ok {
				clientID = existing.ClientID
			}
			s.mu.RUnlock()
		}
		if clientID == "" {
			http.Error(w, "client_id is required", http.StatusBadRequest)
			return
		}
		if !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		nowWall := time.Now().UTC()
		var normRule *RecurrenceRule
		resolvedWeeks := req.Weeks
		if req.RecurrenceRule != nil && len(req.RecurrenceRule.DaysOfWeek) > 0 {
			months := req.Months
			if months <= 0 {
				months = req.RecurrenceRule.Months
			}
			var err error
			normRule, resolvedWeeks, err = normalizeRecurrenceRule(req.RecurrenceRule, req.Weeks, months, nowWall)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		} else if resolvedWeeks <= 0 {
			if req.Months > 0 {
				resolvedWeeks = req.Months * 4
			} else {
				resolvedWeeks = 12
			}
		}

		var (
			progSnap        *Program
			entrySnap       *ProgramEntry
			sessionsSnap    []*ScheduledSession
			sessionsCreated int
			sessionsUpdated int
		)

		s.mu.Lock()
		now := s.nextProgramEntryTimeLocked(clientID)

		rawWorkouts := req.ScheduleWorkouts
		if len(rawWorkouts) == 0 && req.RecurrenceRule != nil && len(req.RecurrenceRule.Workouts) > 0 {
			rawWorkouts = req.RecurrenceRule.Workouts
		}
		normWorkouts := s.normalizeProgramWorkoutsLocked(rawWorkouts)
		if normRule != nil && len(normWorkouts) > 0 {
			normRule.Workouts = append([]ProgramScheduledWorkout(nil), normWorkouts...)
		}

		var prog *Program
		if !req.CreateNew {
			prog = s.findClientActiveProgramLocked(clientID, progID)
		}
		revAt := now
		revInterval := req.ReviewIntervalDays
		if revInterval <= 0 {
			revInterval = defaultProgramReviewIntervalDays
		}
		if prog == nil {
			progName := strings.TrimSpace(req.Name)
			if progName == "" {
				progName = strings.TrimSpace(req.Title)
			}
			if progName == "" {
				progName = "Personal Training Program"
			}
			goalText := strings.TrimSpace(req.Goal)
			if goalText == "" {
				if cp, ok := s.profiles[clientID]; ok {
					goalText = cp.Goals
				}
			}
			prog = &Program{
				ID:                 s.newEntityUUID("prg-"),
				TrainerID:          me.UserID,
				ClientID:           clientID,
				Name:               progName,
				Goal:               goalText,
				Statement:          statement,
				Weeks:              resolvedWeeks,
				RecurrenceRule:     cloneRecurrenceRule(normRule),
				ScheduleWorkouts:   normWorkouts,
				NeedsPlanUpdate:    false,
				ReviewIntervalDays: revInterval,
				LastReviewedAt:     &revAt,
				Active:             true,
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			s.programs[prog.ID] = prog
		} else {
			prog.TrainerID = me.UserID
			if strings.TrimSpace(req.Name) != "" {
				prog.Name = strings.TrimSpace(req.Name)
			}
			if strings.TrimSpace(req.Goal) != "" {
				prog.Goal = strings.TrimSpace(req.Goal)
			}
			prog.Statement = statement
			if resolvedWeeks > 0 {
				prog.Weeks = resolvedWeeks
			}
			if normRule != nil {
				prog.RecurrenceRule = cloneRecurrenceRule(normRule)
			}
			if len(normWorkouts) > 0 {
				prog.ScheduleWorkouts = normWorkouts
			}
			if req.ReviewIntervalDays > 0 {
				prog.ReviewIntervalDays = req.ReviewIntervalDays
			} else if prog.ReviewIntervalDays <= 0 {
				prog.ReviewIntervalDays = defaultProgramReviewIntervalDays
			}
			prog.LastReviewedAt = &revAt
			prog.NeedsPlanUpdate = false
			prog.Active = true
			prog.UpdatedAt = now
		}

		// Clear any pending review flag on other active programs for this client.
		for _, p := range s.programs {
			if p.ClientID == clientID && p.Active {
				p.NeedsPlanUpdate = false
			}
		}

		entryTitle := strings.TrimSpace(req.Title)
		if entryTitle == "" {
			entryTitle = prog.Name
		}
		entry := &ProgramEntry{
			ID:             s.newEntityUUID("pent-"),
			ProgramID:      prog.ID,
			ClientID:       clientID,
			TrainerID:      me.UserID,
			EntryType:      "trainer_plan",
			AuthorID:       me.UserID,
			AuthorName:     me.DisplayName,
			Title:          entryTitle,
			Body:           statement,
			RecurrenceRule: cloneRecurrenceRule(normRule),
			CreatedAt:      now,
		}
		s.programEntries[clientID] = append([]*ProgramEntry{entry}, s.programEntries[clientID]...)

		if normRule != nil {
			sessionsCreated, sessionsUpdated, _ = s.applyRecurrenceScheduleLocked(prog, normRule, strings.TrimSpace(req.WorkoutTitle), nowWall)
		}

		histNow := s.nextProgramHistoryTimeLocked(prog.ID)
		evType := "program_updated"
		evSummary := fmt.Sprintf("Updated program %q", prog.Name)
		if req.CreateNew || progID == "" {
			evType = "program_created"
			evSummary = fmt.Sprintf("Created program %q", prog.Name)
		}
		s.recordProgramHistoryLocked(prog, me, evType, evSummary, map[string]any{
			"name":      prog.Name,
			"statement": prog.Statement,
		}, histNow)

		progSnap = s.enrichProgramLocked(prog)
		entrySnap = cloneProgramEntry(entry)
		sessionsSnap = s.listProgramSessionsLocked(prog.ID)
		s.mu.Unlock()

		if s.deps.Notify != nil && clientID != me.UserID {
			s.deps.Notify.Send(r.Context(), notify.Notification{
				UserID:  clientID,
				Title:   fmt.Sprintf("%s updated your training plan", me.DisplayName),
				Body:    programSnippet(statement, 160),
				LinkURL: "/program",
				Level:   "ok",
			})
		}

		writeJSON(w, http.StatusCreated, map[string]any{
			"program":           progSnap,
			"entry":             entrySnap,
			"sessions_created":  sessionsCreated,
			"sessions_updated":  sessionsUpdated,
			"sessions":          sessionsSnap,
			"needs_plan_review": false,
		})
	})))

	// PUT /api/fitness/programs/{id}/schedule — non-destructive recurring schedule update.
	// Updates ONLY future session dates/times while preserving workouts already assigned
	// to those future sessions, and leaves all past/completed sessions untouched.
	mux.Handle("PUT /api/fitness/programs/{id}/schedule", reqAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFromContext(r.Context())
		me := s.ensureProfile(u)
		if !isCoachProfile(me) {
			http.Error(w, "only trainers can update program schedules", http.StatusForbidden)
			return
		}

		progID := strings.TrimSpace(r.PathValue("id"))
		var req struct {
			DaysOfWeek      []string        `json:"days_of_week"`
			StartTime       string          `json:"start_time"`
			DurationMinutes int             `json:"duration_minutes"`
			StartDate       string          `json:"start_date"`
			EndDate         string          `json:"end_date"`
			Weeks           int             `json:"weeks"`
			Months          int             `json:"months"`
			RecurrenceRule  *RecurrenceRule `json:"recurrence_rule"`
			WorkoutTitle    string          `json:"workout_title"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}

		ruleIn := req.RecurrenceRule
		if ruleIn == nil {
			ruleIn = &RecurrenceRule{
				DaysOfWeek:      req.DaysOfWeek,
				StartTime:       req.StartTime,
				DurationMinutes: req.DurationMinutes,
				StartDate:       req.StartDate,
				EndDate:         req.EndDate,
				Months:          req.Months,
			}
		} else {
			cp := cloneRecurrenceRule(ruleIn)
			if len(cp.DaysOfWeek) == 0 && len(req.DaysOfWeek) > 0 {
				cp.DaysOfWeek = req.DaysOfWeek
			}
			if cp.StartTime == "" && req.StartTime != "" {
				cp.StartTime = req.StartTime
			}
			if cp.DurationMinutes <= 0 && req.DurationMinutes > 0 {
				cp.DurationMinutes = req.DurationMinutes
			}
			if cp.StartDate == "" && req.StartDate != "" {
				cp.StartDate = req.StartDate
			}
			if cp.EndDate == "" && req.EndDate != "" {
				cp.EndDate = req.EndDate
			}
			if cp.Months <= 0 && req.Months > 0 {
				cp.Months = req.Months
			}
			ruleIn = cp
		}

		s.mu.RLock()
		existing, ok := s.programs[progID]
		var clientID string
		var existingWeeks int
		if ok {
			clientID = existing.ClientID
			existingWeeks = existing.Weeks
		}
		s.mu.RUnlock()

		if !ok {
			http.Error(w, "program not found", http.StatusNotFound)
			return
		}
		if !s.canAccessClient(me, clientID) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		now := time.Now().UTC()
		weeks := req.Weeks
		if weeks <= 0 && ruleIn.Months <= 0 && ruleIn.EndDate == "" {
			weeks = existingWeeks
		}
		normRule, resolvedWeeks, err := normalizeRecurrenceRule(ruleIn, weeks, ruleIn.Months, now)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		s.mu.Lock()
		prog, ok := s.programs[progID]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "program not found", http.StatusNotFound)
			return
		}
		prog.RecurrenceRule = cloneRecurrenceRule(normRule)
		prog.Weeks = resolvedWeeks
		prog.UpdatedAt = now
		created, updated, removed := s.applyRecurrenceScheduleLocked(prog, normRule, strings.TrimSpace(req.WorkoutTitle), now)
		progSnap := cloneProgram(prog)
		sessionsSnap := s.listProgramSessionsLocked(prog.ID)
		s.mu.Unlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"program":          progSnap,
			"sessions_created": created,
			"sessions_updated": updated,
			"sessions_removed": removed,
			"sessions":         sessionsSnap,
		})
	})))
}

// nextProgramEntryTimeLocked returns a UTC timestamp strictly greater than any existing
// entry for clientID so reverse-chronological ordering is deterministic even under rapid writes.
func (s *Service) nextProgramEntryTimeLocked(clientID string) time.Time {
	now := time.Now().UTC()
	for _, e := range s.programEntries[clientID] {
		if !now.After(e.CreatedAt) {
			now = e.CreatedAt.Add(time.Millisecond)
		}
	}
	return now
}

func (s *Service) findClientActiveProgramLocked(clientID, programID string) *Program {
	if programID != "" {
		if p, ok := s.programs[programID]; ok && p.ClientID == clientID {
			return p
		}
	}
	var latest *Program
	for _, p := range s.programs {
		if p.ClientID != clientID || !p.Active {
			continue
		}
		if latest == nil || p.UpdatedAt.After(latest.UpdatedAt) || (p.UpdatedAt.Equal(latest.UpdatedAt) && p.CreatedAt.After(latest.CreatedAt)) {
			latest = p
		}
	}
	return latest
}

func (s *Service) listProgramSessionsLocked(programID string) []*ScheduledSession {
	out := make([]*ScheduledSession, 0)
	for _, ses := range s.sessions {
		if ses.ProgramID != programID {
			continue
		}
		out = append(out, cloneScheduledSession(ses))
	}
	slices.SortFunc(out, func(a, b *ScheduledSession) int {
		if cmp := strings.Compare(a.ScheduledDate, b.ScheduledDate); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a.StartTime, b.StartTime); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// applyRecurrenceScheduleLocked generates future ScheduledSessions for prog according to rule,
// or non-destructively updates existing future sessions' dates/times without altering or deleting
// any workouts already assigned to those future sessions, while leaving past/completed sessions untouched.
func (s *Service) applyRecurrenceScheduleLocked(prog *Program, rule *RecurrenceRule, defaultTitle string, now time.Time) (created, updated, removed int) {
	if prog == nil || rule == nil || len(rule.DaysOfWeek) == 0 {
		return 0, 0, 0
	}

	todayStr := now.UTC().Format("2006-01-02")
	targetDates := generateFutureDates(rule, todayStr)

	// Collect mutable future sessions linked to this program.
	// Past sessions (ScheduledDate < todayStr), completed sessions, in_progress sessions,
	// and canceled sessions are never altered or deleted.
	var futureMutable []*ScheduledSession
	for _, ses := range s.sessions {
		if ses.ProgramID != prog.ID {
			continue
		}
		if ses.ScheduledDate < todayStr {
			continue
		}
		if ses.Completed || ses.Status == "completed" || ses.Status == "in_progress" || ses.Status == "canceled" {
			continue
		}
		futureMutable = append(futureMutable, ses)
	}
	slices.SortFunc(futureMutable, func(a, b *ScheduledSession) int {
		if cmp := strings.Compare(a.ScheduledDate, b.ScheduledDate); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a.StartTime, b.StartTime); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.ID, b.ID)
	})

	if defaultTitle == "" {
		defaultTitle = prog.Name + " Session"
	}

	templates := prog.ScheduleWorkouts
	if len(templates) == 0 && len(rule.Workouts) > 0 {
		templates = rule.Workouts
	}
	baseStartDate, _ := time.Parse("2006-01-02", rule.StartDate)
	if baseStartDate.IsZero() && len(targetDates) > 0 {
		baseStartDate, _ = time.Parse("2006-01-02", targetDates[0])
	}
	occCounts := make(map[string]int)

	buildWorkoutsForDate := func(dateStr string) []SessionWorkoutItem {
		if len(templates) == 0 {
			return nil
		}
		dt, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			return nil
		}
		daysDelta := int(dt.Sub(baseStartDate).Hours() / 24)
		if daysDelta < 0 {
			daysDelta = 0
		}
		weekNum := (daysDelta / 7) + 1
		dayName := weekdayShort(dt.Weekday())
		items := make([]SessionWorkoutItem, 0)
		for _, tw := range templates {
			startWk := max(1, tw.StartWeek)
			repeatEvery := max(1, tw.RepeatEveryWeeks)
			if weekNum < startWk || (weekNum-startWk)%repeatEvery != 0 {
				continue
			}
			if tw.SlotDay != "" && !strings.EqualFold(tw.SlotDay, dayName) {
				continue
			}
			occCounts[tw.WorkoutID]++
			occ := occCounts[tw.WorkoutID]
			weight := tw.DefaultWeight
			if tw.IncreaseEveryN > 0 && tw.IncreaseAmount != 0 {
				stepUps := (occ - 1) / tw.IncreaseEveryN
				weight += float64(stepUps) * tw.IncreaseAmount
			}
			t := now
			items = append(items, SessionWorkoutItem{
				WorkoutID:         tw.WorkoutID,
				WorkoutTitle:      tw.WorkoutTitle,
				TargetSets:        max(1, tw.DefaultSets),
				TargetReps:        max(1, tw.DefaultReps),
				TargetWeight:      weight,
				Unit:              firstNonEmpty(tw.Unit, "lb"),
				AddedByRole:       "trainer",
				AddedByUserID:     prog.TrainerID,
				AddedAt:           &t,
				ProgressionEveryN: tw.IncreaseEveryN,
				ProgressionAmount: tw.IncreaseAmount,
				OccurrenceIndex:   occ,
			})
		}
		return items
	}

	// 1. Non-destructively map existing future sessions onto the new target dates/times.
	overlap := min(len(futureMutable), len(targetDates))
	for i := 0; i < overlap; i++ {
		ses := futureMutable[i]
		ses.ScheduledDate = targetDates[i]
		ses.StartTime = rule.StartTime
		if rule.DurationMinutes > 0 {
			ses.DurationMinutes = rule.DurationMinutes
		}
		// Only prepopulate workouts on empty slots so existing trainer customizations stay untouched.
		if len(ses.PrimaryWorkouts) == 0 && len(templates) > 0 {
			ses.PrimaryWorkouts = buildWorkoutsForDate(targetDates[i])
			if len(ses.PrimaryWorkouts) > 0 {
				ses.WorkoutID = ses.PrimaryWorkouts[0].WorkoutID
			}
		}
		ses.UpdatedAt = now
		updated++
	}

	// 2. Create additional future sessions if the new schedule has more occurrences.
	for i := overlap; i < len(targetDates); i++ {
		prim := buildWorkoutsForDate(targetDates[i])
		sesTitle := defaultTitle
		firstWktID := ""
		setsReps := ""
		if len(prim) > 0 {
			firstWktID = prim[0].WorkoutID
			setsReps = fmt.Sprintf("%dx%d", prim[0].TargetSets, prim[0].TargetReps)
		}
		ses := &ScheduledSession{
			ID:              s.newEntityUUID("ses-"),
			ProgramID:       prog.ID,
			ClientID:        prog.ClientID,
			TrainerID:       prog.TrainerID,
			WorkoutID:       firstWktID,
			WorkoutTitle:    sesTitle,
			ScheduledDate:   targetDates[i],
			StartTime:       rule.StartTime,
			DurationMinutes: rule.DurationMinutes,
			Status:          "scheduled",
			TrainingMode:    "independent",
			PrimaryWorkouts: prim,
			SetsReps:        setsReps,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		s.sessions[ses.ID] = ses
		created++
	}

	// 3. If the new schedule has fewer occurrences, ONLY remove empty unassigned placeholders.
	// Any future session that already has assigned workouts or focus content is preserved intact.
	for i := overlap; i < len(futureMutable); i++ {
		ses := futureMutable[i]
		if sessionHasAssignedWorkouts(ses) {
			if rule.StartTime != "" {
				ses.StartTime = rule.StartTime
			}
			if rule.DurationMinutes > 0 {
				ses.DurationMinutes = rule.DurationMinutes
			}
			ses.UpdatedAt = now
			updated++
			continue
		}
		delete(s.sessions, ses.ID)
		removed++
	}

	return created, updated, removed
}

func sessionHasAssignedWorkouts(ses *ScheduledSession) bool {
	if ses == nil {
		return false
	}
	return ses.WorkoutID != "" ||
		len(ses.PrimaryWorkouts) > 0 ||
		len(ses.OptionalWorkouts) > 0 ||
		strings.TrimSpace(ses.FocusText) != "" ||
		ses.FocusVideoAssetID != "" ||
		ses.FocusAudioAssetID != ""
}

func normalizeRecurrenceRule(in *RecurrenceRule, weeks, months int, now time.Time) (*RecurrenceRule, int, error) {
	if in == nil {
		return nil, 0, fmt.Errorf("recurrence_rule is required")
	}
	days := normalizeWeekdays(in.DaysOfWeek)
	if len(days) == 0 {
		return nil, 0, fmt.Errorf("at least one valid day of week is required")
	}

	startTime := strings.TrimSpace(in.StartTime)
	if startTime == "" {
		startTime = "09:00"
	} else {
		if _, err := time.Parse("15:04", startTime); err != nil {
			return nil, 0, fmt.Errorf("invalid start_time %q (expected HH:MM)", startTime)
		}
	}

	dur := in.DurationMinutes
	if dur <= 0 {
		dur = 60
	}

	todayUTC := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	startDate := todayUTC
	if strings.TrimSpace(in.StartDate) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(in.StartDate))
		if err != nil {
			return nil, 0, fmt.Errorf("invalid start_date %q (expected YYYY-MM-DD)", in.StartDate)
		}
		startDate = parsed.UTC()
	}

	if months <= 0 && in.Months > 0 {
		months = in.Months
	}

	var endDate time.Time
	resolvedWeeks := weeks
	if strings.TrimSpace(in.EndDate) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(in.EndDate))
		if err != nil {
			return nil, 0, fmt.Errorf("invalid end_date %q (expected YYYY-MM-DD)", in.EndDate)
		}
		endDate = parsed.UTC()
		if endDate.Before(startDate) {
			return nil, 0, fmt.Errorf("end_date must be on or after start_date")
		}
		if resolvedWeeks <= 0 {
			totalDays := int(endDate.Sub(startDate).Hours()/24) + 1
			resolvedWeeks = max(1, (totalDays+6)/7)
		}
	} else if months > 0 {
		endDate = startDate.AddDate(0, months, -1)
		if endDate.Before(startDate) {
			endDate = startDate
		}
		if resolvedWeeks <= 0 {
			totalDays := int(endDate.Sub(startDate).Hours()/24) + 1
			resolvedWeeks = max(1, (totalDays+6)/7)
		}
	} else {
		if resolvedWeeks <= 0 {
			resolvedWeeks = 4
		}
		endDate = startDate.AddDate(0, 0, resolvedWeeks*7-1)
	}

	// Cap generation window at 52 weeks to prevent runaway allocations.
	maxEnd := startDate.AddDate(0, 0, 52*7-1)
	if endDate.After(maxEnd) {
		endDate = maxEnd
		resolvedWeeks = 52
	}

	return &RecurrenceRule{
		DaysOfWeek:      days,
		StartTime:       startTime,
		DurationMinutes: dur,
		StartDate:       startDate.Format("2006-01-02"),
		EndDate:         endDate.Format("2006-01-02"),
		Months:          months,
		Workouts:        append([]ProgramScheduledWorkout(nil), in.Workouts...),
	}, resolvedWeeks, nil
}

func (s *Service) normalizeProgramWorkoutsLocked(raw []ProgramScheduledWorkout) []ProgramScheduledWorkout {
	if len(raw) == 0 {
		return nil
	}
	out := make([]ProgramScheduledWorkout, 0, len(raw))
	for _, w := range raw {
		w.WorkoutID = strings.TrimSpace(w.WorkoutID)
		w.WorkoutTitle = strings.TrimSpace(w.WorkoutTitle)
		if w.WorkoutID == "" && w.WorkoutTitle == "" {
			continue
		}
		if w.WorkoutID == "" {
			w.WorkoutID = "custom-" + newID()[:10]
		}
		if wkt, ok := s.workouts[w.WorkoutID]; ok {
			if w.WorkoutTitle == "" {
				w.WorkoutTitle = wkt.Title
			}
			if w.DefaultSets <= 0 {
				w.DefaultSets = wkt.DefaultSets
			}
			if w.DefaultReps <= 0 {
				w.DefaultReps = wkt.DefaultReps
			}
			if w.DefaultWeight == 0 && wkt.DefaultWeight > 0 {
				w.DefaultWeight = wkt.DefaultWeight
			}
			if w.Unit == "" {
				w.Unit = wkt.WeightUnit
			}
		}
		if w.WorkoutTitle == "" {
			w.WorkoutTitle = w.WorkoutID
		}
		if w.StartWeek <= 0 {
			w.StartWeek = 1
		}
		if w.RepeatEveryWeeks <= 0 {
			w.RepeatEveryWeeks = 1
		}
		if w.DefaultSets <= 0 {
			w.DefaultSets = 3
		}
		if w.DefaultReps <= 0 {
			w.DefaultReps = 10
		}
		if w.Unit == "" {
			w.Unit = "lb"
		}
		if w.SlotDay != "" {
			if wd, ok := parseWeekday(w.SlotDay); ok {
				w.SlotDay = weekdayShort(wd)
			} else {
				w.SlotDay = ""
			}
		}
		out = append(out, w)
	}
	return out
}

func generateFutureDates(rule *RecurrenceRule, todayStr string) []string {
	if rule == nil || len(rule.DaysOfWeek) == 0 {
		return nil
	}
	daySet := make(map[time.Weekday]bool, len(rule.DaysOfWeek))
	for _, d := range rule.DaysOfWeek {
		if wd, ok := parseWeekday(d); ok {
			daySet[wd] = true
		}
	}
	if len(daySet) == 0 {
		return nil
	}

	today, err := time.Parse("2006-01-02", todayStr)
	if err != nil {
		now := time.Now().UTC()
		today = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	}
	start, err := time.Parse("2006-01-02", rule.StartDate)
	if err != nil {
		start = today
	}
	if start.Before(today) {
		start = today
	}
	end, err := time.Parse("2006-01-02", rule.EndDate)
	if err != nil {
		end = start.AddDate(0, 0, 27)
	}
	if end.Before(start) {
		return nil
	}

	var dates []string
	for cur := start; !cur.After(end); cur = cur.AddDate(0, 0, 1) {
		if daySet[cur.Weekday()] {
			dates = append(dates, cur.Format("2006-01-02"))
		}
	}
	return dates
}

func normalizeWeekdays(raw []string) []string {
	canonicalOrder := []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	seen := make(map[string]bool)
	for _, item := range raw {
		for _, tok := range strings.Split(item, ",") {
			wd, ok := parseWeekday(tok)
			if !ok {
				continue
			}
			seen[weekdayShort(wd)] = true
		}
	}
	out := make([]string, 0, len(seen))
	for _, d := range canonicalOrder {
		if seen[d] {
			out = append(out, d)
		}
	}
	return out
}

func parseWeekday(tok string) (time.Weekday, bool) {
	switch strings.ToLower(strings.TrimSpace(tok)) {
	case "mon", "monday":
		return time.Monday, true
	case "tue", "tues", "tuesday":
		return time.Tuesday, true
	case "wed", "weds", "wednesday":
		return time.Wednesday, true
	case "thu", "thur", "thurs", "thursday":
		return time.Thursday, true
	case "fri", "friday":
		return time.Friday, true
	case "sat", "saturday":
		return time.Saturday, true
	case "sun", "sunday":
		return time.Sunday, true
	default:
		return time.Sunday, false
	}
}

func weekdayShort(wd time.Weekday) string {
	switch wd {
	case time.Monday:
		return "Mon"
	case time.Tuesday:
		return "Tue"
	case time.Wednesday:
		return "Wed"
	case time.Thursday:
		return "Thu"
	case time.Friday:
		return "Fri"
	case time.Saturday:
		return "Sat"
	case time.Sunday:
		return "Sun"
	default:
		return ""
	}
}

func cloneRecurrenceRule(r *RecurrenceRule) *RecurrenceRule {
	if r == nil {
		return nil
	}
	cp := *r
	cp.DaysOfWeek = append([]string(nil), r.DaysOfWeek...)
	cp.Workouts = append([]ProgramScheduledWorkout(nil), r.Workouts...)
	return &cp
}

func cloneProgram(p *Program) *Program {
	if p == nil {
		return nil
	}
	cp := *p
	cp.RecurrenceRule = cloneRecurrenceRule(p.RecurrenceRule)
	cp.ScheduleWorkouts = append([]ProgramScheduledWorkout(nil), p.ScheduleWorkouts...)
	if p.LastReviewedAt != nil {
		t := *p.LastReviewedAt
		cp.LastReviewedAt = &t
	}
	return &cp
}

func cloneProgramEntry(e *ProgramEntry) *ProgramEntry {
	if e == nil {
		return nil
	}
	cp := *e
	cp.RecurrenceRule = cloneRecurrenceRule(e.RecurrenceRule)
	return &cp
}

func cloneScheduledSession(ses *ScheduledSession) *ScheduledSession {
	if ses == nil {
		return nil
	}
	return cloneSession(ses)
}

func programSnippet(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return s[:maxLen]
	}
	return strings.TrimSpace(s[:maxLen-1]) + "…"
}
