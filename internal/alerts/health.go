package alerts

import (
	"strings"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

const (
	FailureNotifyThreshold = 3
	FailureNotifyCooldown  = 6 * time.Hour

	authExpiredBackoff = 30 * time.Minute
	maxBackoff         = 60 * time.Minute
	glyphAlert         = "\U000F002A"
	maxHealthErrorLen  = 240
)

type CalendarHealthState struct {
	ConsecutiveFailures int       `json:"consecutiveFailures,omitempty"`
	LastErrorKind       string    `json:"lastErrorKind,omitempty"`
	LastError           string    `json:"lastError,omitempty"`
	BackoffUntil        time.Time `json:"backoffUntil,omitempty"`
	LastSyncedAt        time.Time `json:"lastSyncedAt,omitempty"`
	LastNotifiedAt      time.Time `json:"lastNotifiedAt,omitempty"`
	LastNotifiedKind    string    `json:"lastNotifiedKind,omitempty"`
	NotifiedOutage      bool      `json:"notifiedOutage,omitempty"`
}

type FailureAlert struct {
	CalendarID   string
	CalendarName string
	CalendarKind string
	AccountEmail string
	ErrorKind    string
	Summary      string
	Body         string
	Glyph        string
	Urgency      string
}

func ComputeBackoff(consecutiveFailures int, errorKind string, retryAfter time.Duration, now time.Time) time.Time {
	var base time.Duration
	if errorKind == "auth_expired" {
		base = authExpiredBackoff
	} else {
		switch {
		case consecutiveFailures <= 1:
			base = 2 * time.Minute
		case consecutiveFailures == 2:
			base = 5 * time.Minute
		case consecutiveFailures == 3:
			base = 15 * time.Minute
		case consecutiveFailures == 4:
			base = 30 * time.Minute
		default:
			base = maxBackoff
		}
	}
	if retryAfter > base {
		base = min(retryAfter, maxBackoff)
	}
	return now.Add(base)
}

func IsBackedOff(st *State, calID string, now time.Time) (bool, time.Time) {
	if st == nil || st.CalendarHealth == nil {
		return false, time.Time{}
	}
	h := st.CalendarHealth[calID]
	if h != nil && h.BackoffUntil.After(now) {
		return true, h.BackoffUntil
	}
	return false, time.Time{}
}

func RecordCalendarSuccess(st *State, calID string, now time.Time) bool {
	ensureMaps(st)
	h := getOrCreateHealth(st, calID)
	wasOutage := h.NotifiedOutage
	h.ConsecutiveFailures = 0
	h.LastErrorKind = ""
	h.LastError = ""
	h.BackoffUntil = time.Time{}
	h.LastSyncedAt = now
	h.LastNotifiedAt = time.Time{}
	h.LastNotifiedKind = ""
	h.NotifiedOutage = false
	return wasOutage
}

func RecordCalendarFailure(st *State, calID, errorKind, errMsg string, retryAfter time.Duration, now time.Time) *CalendarHealthState {
	ensureMaps(st)
	h := getOrCreateHealth(st, calID)
	h.ConsecutiveFailures++
	h.LastErrorKind = normalizeErrorKind(errorKind)
	h.LastError = truncateText(sanitizeSingleLine(errMsg), maxHealthErrorLen)
	h.BackoffUntil = ComputeBackoff(h.ConsecutiveFailures, h.LastErrorKind, retryAfter, now)
	return h
}

func ClearCalendarHealth(st *State, calID string) {
	if st == nil || st.CalendarHealth == nil {
		return
	}
	delete(st.CalendarHealth, calID)
}

func EvaluateFailureAlerts(statuses []model.CalendarStatus, st *State, now time.Time) []FailureAlert {
	type authKey struct {
		kind    string
		account string
	}
	seenAuth := make(map[authKey]struct{})
	var alerts []FailureAlert

	for _, cs := range statuses {
		if !cs.Enabled || strings.TrimSpace(cs.Error) == "" {
			continue
		}

		errorKind := normalizeErrorKind(cs.ErrorKind)
		var h *CalendarHealthState
		if st != nil && st.CalendarHealth != nil {
			h = st.CalendarHealth[cs.ID]
		}

		if errorKind != "auth_expired" {
			failures := cs.ConsecutiveFailures
			if h != nil && h.ConsecutiveFailures > failures {
				failures = h.ConsecutiveFailures
			}
			if failures < FailureNotifyThreshold {
				continue
			}
		}

		if h != nil && h.LastNotifiedKind == errorKind && !h.LastNotifiedAt.IsZero() && now.Sub(h.LastNotifiedAt) < FailureNotifyCooldown {
			continue
		}

		if errorKind == "auth_expired" {
			ak := authKey{
				kind:    strings.ToLower(strings.TrimSpace(cs.Kind)),
				account: strings.ToLower(strings.TrimSpace(cs.AccountEmail)),
			}
			if ak.account != "" {
				if _, exists := seenAuth[ak]; exists {
					continue
				}
				seenAuth[ak] = struct{}{}
			}
		}

		calName := sanitizeSingleLine(cs.Name)
		if calName == "" {
			calName = "Calendar"
		}
		account := sanitizeSingleLine(cs.AccountEmail)
		cacheNote := ""
		if cs.UsingCache {
			cacheNote = " (showing cached schedule)"
		}

		fa := FailureAlert{
			CalendarID:   cs.ID,
			CalendarName: calName,
			CalendarKind: strings.ToLower(strings.TrimSpace(cs.Kind)),
			AccountEmail: account,
			ErrorKind:    errorKind,
			Glyph:        glyphAlert,
			Urgency:      "normal",
		}

		switch errorKind {
		case "auth_expired":
			target := account
			if target == "" {
				target = calName
			}
			fa.Summary = "Sign-in required: " + target
			fa.Body = "Calendar sync paused for " + calName + ". Reconnect to keep meeting alerts working." + cacheNote
			fa.Urgency = "sticky"
		case "rate_limited":
			fa.Summary = "Calendar rate limited: " + calName
			fa.Body = "Upstream rate limit hit; backing off automatically." + cacheNote
		default:
			fa.Summary = "Calendar sync failing: " + calName
			fa.Body = truncateText(sanitizeSingleLine(cs.Error), maxHealthErrorLen) + cacheNote
		}

		alerts = append(alerts, fa)
	}

	return alerts
}

func MarkFailureNotified(st *State, fa FailureAlert, statuses []model.CalendarStatus, now time.Time) {
	ensureMaps(st)
	mark := func(calID string) {
		if calID == "" {
			return
		}
		h := getOrCreateHealth(st, calID)
		h.LastNotifiedAt = now
		h.LastNotifiedKind = fa.ErrorKind
		h.NotifiedOutage = true
	}

	mark(fa.CalendarID)
	if fa.ErrorKind != "auth_expired" || strings.TrimSpace(fa.AccountEmail) == "" {
		return
	}

	targetKind := strings.ToLower(strings.TrimSpace(fa.CalendarKind))
	targetAccount := strings.ToLower(strings.TrimSpace(fa.AccountEmail))
	for _, cs := range statuses {
		if strings.ToLower(strings.TrimSpace(cs.Kind)) == targetKind &&
			strings.ToLower(strings.TrimSpace(cs.AccountEmail)) == targetAccount &&
			normalizeErrorKind(cs.ErrorKind) == "auth_expired" {
			mark(cs.ID)
		}
	}
}

func ComputeHealthState(statuses []model.CalendarStatus) string {
	degraded := false
	for _, cs := range statuses {
		if !cs.Enabled {
			continue
		}
		if cs.ErrorKind == "auth_expired" {
			return "auth_required"
		}
		if strings.TrimSpace(cs.Error) != "" || cs.ConsecutiveFailures >= 2 {
			degraded = true
		}
	}
	if degraded {
		return "degraded"
	}
	return "ok"
}

func getOrCreateHealth(st *State, calID string) *CalendarHealthState {
	h := st.CalendarHealth[calID]
	if h == nil {
		h = &CalendarHealthState{}
		st.CalendarHealth[calID] = h
	}
	return h
}

func normalizeErrorKind(kind string) string {
	k := strings.TrimSpace(kind)
	if k == "" {
		return "unknown"
	}
	return k
}

func truncateText(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-1]) + "…"
}
