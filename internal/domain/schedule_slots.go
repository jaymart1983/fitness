package domain

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
)

const (
	defaultSlotDayStartMin = 6 * 60  // 06:00
	defaultSlotDayEndMin   = 21 * 60 // 21:00
	defaultSlotStepMin     = 30
)

// AvailableTimeSlot represents a single non-conflicting session slot on a given date.
type AvailableTimeSlot struct {
	StartTime string `json:"start_time"` // "HH:MM"
	EndTime   string `json:"end_time"`   // "HH:MM"
	Label     string `json:"label"`      // "9:00 AM – 10:00 AM"
}

// BookedWindow represents an existing booked/unavailable window on a given date.
type BookedWindow struct {
	SessionID string `json:"session_id,omitempty"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`
	Title     string `json:"title,omitempty"`
	Reason    string `json:"reason"` // "client_booked" | "trainer_in_person"
}

func (s *Service) handleAvailableSlots(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFromContext(r.Context())
	me := s.ensureProfile(u)

	q := r.URL.Query()
	dateStr := strings.TrimSpace(q.Get("date"))
	if dateStr == "" {
		dateStr = time.Now().UTC().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", dateStr); err != nil {
		http.Error(w, "invalid date (expected YYYY-MM-DD)", http.StatusBadRequest)
		return
	}

	durationMin := 60
	if rawDur := strings.TrimSpace(q.Get("duration_minutes")); rawDur != "" {
		parsed, err := strconv.Atoi(rawDur)
		if err != nil || parsed < 15 || parsed > 240 {
			http.Error(w, "invalid duration_minutes (must be between 15 and 240)", http.StatusBadRequest)
			return
		}
		durationMin = parsed
	}

	clientID := strings.TrimSpace(q.Get("client_id"))
	if !isCoachProfile(me) {
		clientID = me.UserID
	} else if clientID == "" {
		clientID = me.UserID
	}
	if !s.canAccessClient(me, clientID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	type interval struct {
		start int
		end   int
	}

	s.mu.RLock()
	clientName := clientID
	if p, ok := s.profiles[clientID]; ok && p.DisplayName != "" {
		clientName = p.DisplayName
	}

	busyIntervals := make([]interval, 0)
	booked := make([]BookedWindow, 0)
	for _, ses := range s.sessions {
		if ses.ScheduledDate != dateStr || ses.Status == "canceled" {
			continue
		}
		startMin, ok := parseHHMMToMinutes(ses.StartTime)
		if !ok {
			continue
		}
		sesDur := ses.DurationMinutes
		if sesDur <= 0 {
			sesDur = 60
		}
		endMin := startMin + sesDur

		reason := ""
		if ses.ClientID == clientID {
			reason = "client_booked"
		} else if isCoachProfile(me) && ses.InPerson && (ses.TrainerID == me.UserID || ses.ConductedByTrainerID == me.UserID) {
			reason = "trainer_in_person"
		}
		if reason == "" {
			continue
		}
		busyIntervals = append(busyIntervals, interval{start: startMin, end: endMin})
		booked = append(booked, BookedWindow{
			SessionID: ses.ID,
			StartTime: formatMinutesHHMM(startMin),
			EndTime:   formatMinutesHHMM(endMin),
			Title:     ses.WorkoutTitle,
			Reason:    reason,
		})
	}
	s.mu.RUnlock()

	slices.SortFunc(booked, func(a, b BookedWindow) int {
		return strings.Compare(a.StartTime, b.StartTime)
	})

	slots := make([]AvailableTimeSlot, 0)
	for candStart := defaultSlotDayStartMin; candStart+durationMin <= defaultSlotDayEndMin; candStart += defaultSlotStepMin {
		candEnd := candStart + durationMin
		conflict := false
		for _, b := range busyIntervals {
			if candStart < b.end && candEnd > b.start {
				conflict = true
				break
			}
		}
		if conflict {
			continue
		}
		st := formatMinutesHHMM(candStart)
		et := formatMinutesHHMM(candEnd)
		slots = append(slots, AvailableTimeSlot{
			StartTime: st,
			EndTime:   et,
			Label:     fmt.Sprintf("%s – %s", formatMinutes12h(candStart), formatMinutes12h(candEnd)),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"date":             dateStr,
		"client_id":        clientID,
		"client_name":      clientName,
		"duration_minutes": durationMin,
		"day_start":        formatMinutesHHMM(defaultSlotDayStartMin),
		"day_end":          formatMinutesHHMM(defaultSlotDayEndMin),
		"booked":           booked,
		"available_slots":  slots,
	})
}

func parseHHMMToMinutes(raw string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func formatMinutesHHMM(totalMin int) string {
	h := (totalMin / 60) % 24
	m := totalMin % 60
	return fmt.Sprintf("%02d:%02d", h, m)
}

func formatMinutes12h(totalMin int) string {
	h24 := (totalMin / 60) % 24
	m := totalMin % 60
	ampm := "AM"
	h12 := h24
	if h24 >= 12 {
		ampm = "PM"
		if h24 > 12 {
			h12 = h24 - 12
		}
	}
	if h12 == 0 {
		h12 = 12
	}
	return fmt.Sprintf("%d:%02d %s", h12, m, ampm)
}
