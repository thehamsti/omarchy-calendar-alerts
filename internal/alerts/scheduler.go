package alerts

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

const (
	glyphMeeting     = "\U000F0567"
	glyphCalendar    = "\U000F00ED"
	leadGraceMinutes = 2.5
	zeroLeadEarly    = 0.5
	zeroLeadLate     = 5.0
	zeroLeadLateMax  = 10.0
	snoozeGrace      = 5 * time.Minute
)

var markupReplacer = strings.NewReplacer(
	"<", "‹",
	">", "›",
)

type PendingAlert struct {
	Event          model.Event
	StageKey       string
	LeadMinutes    int
	Urgency        string
	Summary        string
	Body           string
	Glyph          string
	supersededKeys []string
}

func EvaluateAlerts(events []model.Event, st *State, defaultLeadMinutes []int, respectValarm bool, now time.Time) []PendingAlert {
	var pending []PendingAlert

	for _, ev := range events {
		if shouldSkipEvent(ev, st, now) {
			continue
		}

		minutesUntil := ev.Start.Sub(now).Minutes()

		if snoozeUntil, ok := activeSnooze(ev, st); ok {
			if snoozeUntil.After(now) {
				continue
			}
			if now.Sub(snoozeUntil) <= snoozeGrace {
				stageKey := fmt.Sprintf("snooze:%d", snoozeUntil.Unix())
				if isFired(st, ev.ID, stageKey) {
					continue
				}
				lead := max(0, int(math.Round(minutesUntil)))
				leads := collectLeads(ev, defaultLeadMinutes, respectValarm)
				var superseded []string
				for _, m := range leads {
					if isLeadDue(m, minutesUntil, ev) || float64(m) >= minutesUntil {
						superseded = append(superseded, fmt.Sprintf("lead:%d", m))
					}
				}
				pending = append(pending, buildPendingAlert(ev, stageKey, lead, minutesUntil, superseded))
				continue
			}
		}

		leads := collectLeads(ev, defaultLeadMinutes, respectValarm)
		var dueStages []dueLead
		for _, lead := range leads {
			if !isLeadDue(lead, minutesUntil, ev) {
				continue
			}
			stageKey := fmt.Sprintf("lead:%d", lead)
			if isFired(st, ev.ID, stageKey) {
				continue
			}
			dueStages = append(dueStages, dueLead{lead: lead, stageKey: stageKey})
		}
		if len(dueStages) == 0 {
			continue
		}

		chosen := dueStages[0]
		var superseded []string
		for _, skipped := range dueStages[1:] {
			superseded = append(superseded, skipped.stageKey)
		}
		pending = append(pending, buildPendingAlert(ev, chosen.stageKey, chosen.lead, minutesUntil, superseded))
	}

	sort.Slice(pending, func(i, j int) bool {
		if !pending[i].Event.Start.Equal(pending[j].Event.Start) {
			return pending[i].Event.Start.Before(pending[j].Event.Start)
		}
		if pending[i].LeadMinutes != pending[j].LeadMinutes {
			return pending[i].LeadMinutes < pending[j].LeadMinutes
		}
		return pending[i].Event.ID < pending[j].Event.ID
	})

	return pending
}

func MarkFired(st *State, alert PendingAlert, now time.Time) {
	ensureMaps(st)
	st.Fired[firedKey(alert.Event.ID, alert.StageKey)] = now
	for _, key := range alert.supersededKeys {
		st.Fired[firedKey(alert.Event.ID, key)] = now
	}
	if strings.HasPrefix(alert.StageKey, "snooze:") {
		delete(st.Snoozed, alert.Event.ID)
	}
}

type dueLead struct {
	lead     int
	stageKey string
}

func shouldSkipEvent(ev model.Event, st *State, now time.Time) bool {
	if strings.HasPrefix(ev.ID, "test-alert:") {
		return true
	}
	if ev.Dismissed || ev.AllDay || strings.EqualFold(ev.Status, "cancelled") || strings.EqualFold(ev.ResponseStatus, "declined") {
		return true
	}
	if !ev.End.After(now) {
		return true
	}
	if st != nil {
		if _, ok := st.Dismissed[ev.ID]; ok {
			return true
		}
	}
	return false
}

func activeSnooze(ev model.Event, st *State) (time.Time, bool) {
	if st != nil {
		if until, ok := st.Snoozed[ev.ID]; ok {
			return until, true
		}
	}
	if ev.SnoozedUntil != nil {
		return *ev.SnoozedUntil, true
	}
	return time.Time{}, false
}

func isFired(st *State, eventID, stageKey string) bool {
	if st == nil {
		return false
	}
	_, ok := st.Fired[firedKey(eventID, stageKey)]
	return ok
}

func collectLeads(ev model.Event, defaultLeadMinutes []int, respectValarm bool) []int {
	base := defaultLeadMinutes
	if len(ev.AlertMinutes) > 0 {
		base = ev.AlertMinutes
	}

	seen := make(map[int]struct{}, len(base)+len(ev.ValarmMinutes))
	var out []int
	add := func(m int) {
		if m < 0 {
			return
		}
		if _, exists := seen[m]; exists {
			return
		}
		seen[m] = struct{}{}
		out = append(out, m)
	}

	for _, m := range base {
		add(m)
	}
	if respectValarm {
		for _, m := range ev.ValarmMinutes {
			add(m)
		}
	}
	slices.Sort(out)
	return out
}

func zeroLeadLateWindow(ev model.Event) float64 {
	durationMin := ev.End.Sub(ev.Start).Minutes()
	return min(zeroLeadLateMax, max(zeroLeadLate, durationMin/2.0))
}

func isLeadDue(lead int, minutesUntil float64, ev model.Event) bool {
	if lead == 0 {
		return minutesUntil <= zeroLeadEarly && minutesUntil > -zeroLeadLateWindow(ev)
	}
	return minutesUntil <= float64(lead) && minutesUntil > float64(lead)-leadGraceMinutes
}

func buildPendingAlert(ev model.Event, stageKey string, lead int, minutesUntil float64, superseded []string) PendingAlert {
	glyph := glyphCalendar
	if ev.Meeting != nil {
		glyph = glyphMeeting
	}
	isSnooze := strings.HasPrefix(stageKey, "snooze:")
	return PendingAlert{
		Event:          ev,
		StageKey:       stageKey,
		LeadMinutes:    lead,
		Urgency:        computeUrgency(lead, minutesUntil, isSnooze),
		Summary:        formatSummary(ev.Title, lead, minutesUntil, isSnooze),
		Body:           formatBody(ev),
		Glyph:          glyph,
		supersededKeys: superseded,
	}
}

func computeUrgency(lead int, minutesUntil float64, isSnooze bool) string {
	if minutesUntil <= zeroLeadEarly || (!isSnooze && lead <= 0) {
		return "critical"
	}
	if minutesUntil <= leadGraceMinutes || (!isSnooze && lead <= 2) {
		return "sticky"
	}
	return "normal"
}

func formatSummary(rawTitle string, lead int, minutesUntil float64, isSnooze bool) string {
	title := sanitizeSingleLine(rawTitle)
	if title == "" {
		title = "Untitled event"
	}
	if minutesUntil < -1.0 {
		return fmt.Sprintf("Started %dm ago: %s", int(math.Round(-minutesUntil)), title)
	}
	if minutesUntil <= zeroLeadEarly || (!isSnooze && lead <= 0) {
		return "Starting now: " + title
	}
	displayMinutes := max(1, int(math.Ceil(minutesUntil)))
	return fmt.Sprintf("In %dm: %s", displayMinutes, title)
}

func formatBody(ev model.Event) string {
	line1 := fmt.Sprintf("%s–%s", ev.Start.Local().Format("15:04"), ev.End.Local().Format("15:04"))
	calendarLabel := sanitizeSingleLine(ev.AccountEmail)
	if calendarLabel == "" {
		calendarLabel = sanitizeSingleLine(ev.CalendarName)
	}
	if calendarLabel != "" {
		line1 += " · " + calendarLabel
	}

	line2 := formatMeetingLine(ev)
	if line2 == "" {
		line2 = sanitizeSingleLine(ev.Location)
	}
	if line2 == "" {
		return line1
	}
	return line1 + "\n" + line2
}

func formatMeetingLine(ev model.Event) string {
	if ev.Meeting == nil {
		return ""
	}
	label := sanitizeSingleLine(ev.Meeting.Label)
	if label == "" {
		label = sanitizeSingleLine(ev.Meeting.Provider)
	}
	if label == "" {
		return ""
	}

	note := ""
	if ev.Route != nil && strings.TrimSpace(ev.Route.BadgeText) != "" {
		note = sanitizeSingleLine(ev.Route.BadgeText)
	} else if domain := emailDomain(ev.AccountEmail); domain != "" {
		note = sanitizeSingleLine(domain)
	}
	if note == "" {
		return label
	}
	return fmt.Sprintf("%s (%s)", label, note)
}

func emailDomain(email string) string {
	_, domain, ok := strings.Cut(strings.TrimSpace(email), "@")
	if !ok {
		return ""
	}
	return strings.TrimSpace(domain)
}

func sanitizeSingleLine(s string) string {
	s = markupReplacer.Replace(s)
	return strings.Join(strings.Fields(s), " ")
}
