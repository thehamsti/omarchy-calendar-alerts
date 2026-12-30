package ics

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/syncutil"
)

type property struct {
	name   string
	params map[string][]string
	value  string
}

func (p property) param(key string) string {
	vals := p.params[strings.ToUpper(key)]
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}

type parsedTime struct {
	t      time.Time
	allDay bool
	loc    *time.Location
}

type rawAttendee struct {
	email    string
	partstat string
}

type rawAlarm struct {
	action  string
	trigger string
	value   string
}

type rawEvent struct {
	uid           string
	summary       string
	description   string
	location      string
	dtstart       *parsedTime
	dtend         *parsedTime
	hasDuration   bool
	duration      time.Duration
	rrules        []string
	rdates        []parsedTime
	exdates       []parsedTime
	recurrenceID  *parsedTime
	status        string
	transp        string
	organizer     string
	attendees     []rawAttendee
	url           string
	xGoogleConf   string
	valarmMinutes []int
}

func unfoldLines(data string) []string {
	out := make([]string, 0, strings.Count(data, "\n")+1)
	var folded strings.Builder
	folding := false
	flushFold := func() {
		if folding {
			out[len(out)-1] = folded.String()
			folded.Reset()
			folding = false
		}
	}
	for i := 0; i < len(data); {
		start := i
		for i < len(data) && data[i] != '\n' && data[i] != '\r' {
			i++
		}
		line := data[start:i]
		if i < len(data) {
			if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
		}
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			if len(out) > 0 {
				if !folding {
					folded.WriteString(out[len(out)-1])
					folding = true
				}
				folded.WriteString(line[1:])
				continue
			}
		}
		if line == "" {
			continue
		}
		flushFold()
		out = append(out, line)
	}
	flushFold()
	return out
}

func parseProperty(line string) (property, bool) {
	var p property
	inQuote := false
	colonIdx := -1
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQuote = !inQuote
		case ':':
			if !inQuote {
				colonIdx = i
			}
		}
		if colonIdx >= 0 {
			break
		}
	}
	if colonIdx < 0 {
		return p, false
	}

	header := line[:colonIdx]
	p.value = line[colonIdx+1:]

	parts := splitOutsideQuotes(header, ';')
	if len(parts) == 0 || parts[0] == "" {
		return p, false
	}
	p.name = strings.ToUpper(strings.TrimSpace(parts[0]))
	if len(parts) > 1 {
		p.params = make(map[string][]string, len(parts)-1)
		for _, part := range parts[1:] {
			if part == "" {
				continue
			}
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			key := strings.ToUpper(strings.TrimSpace(k))
			vals := splitOutsideQuotes(v, ',')
			for i := range vals {
				vals[i] = strings.Trim(strings.TrimSpace(vals[i]), "\"")
			}
			p.params[key] = append(p.params[key], vals...)
		}
	}
	return p, true
}

func splitOutsideQuotes(s string, sep byte) []string {
	var parts []string
	inQuote := false
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQuote = !inQuote
		case sep:
			if !inQuote {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func unescapeText(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n', 'N':
				b.WriteByte('\n')
				i++
				continue
			case ',', ';', '\\':
				b.WriteByte(s[i+1])
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func stripMailto(v string) string {
	s := strings.TrimSpace(v)
	if len(s) >= 7 && strings.EqualFold(s[:7], "mailto:") {
		return strings.TrimSpace(s[7:])
	}
	return s
}

func parseICSTime(val string, p property, calLoc *time.Location) (parsedTime, error) {
	v := strings.TrimSpace(val)
	if v == "" {
		return parsedTime{}, fmt.Errorf("empty datetime value")
	}
	valueType := strings.ToUpper(p.param("VALUE"))
	tzid := p.param("TZID")
	loc := ResolveLocation(tzid, calLoc)

	if valueType == "DATE" || (len(v) == 8 && !strings.Contains(v, "T")) {
		t, err := time.ParseInLocation("20060102", v, loc)
		if err != nil {
			return parsedTime{}, err
		}
		return parsedTime{t: time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc), allDay: true, loc: loc}, nil
	}

	if strings.HasSuffix(v, "Z") {
		t, err := time.Parse("20060102T150405Z", v)
		if err != nil {
			return parsedTime{}, err
		}
		return parsedTime{t: t, allDay: false, loc: time.UTC}, nil
	}

	t, err := time.ParseInLocation("20060102T150405", v, loc)
	if err != nil {
		return parsedTime{}, err
	}
	return parsedTime{t: t, allDay: false, loc: loc}, nil
}

func parseICSDuration(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if !strings.HasPrefix(s, "P") {
		return 0, false
	}
	s = s[1:]
	if s == "" {
		return 0, false
	}

	var total time.Duration
	inTime := false
	numStart := -1
	parsedAny := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			if numStart < 0 {
				numStart = i
			}
			continue
		}
		if c == 'T' {
			if numStart >= 0 {
				return 0, false
			}
			inTime = true
			continue
		}
		if numStart < 0 {
			return 0, false
		}
		n, err := strconv.Atoi(s[numStart:i])
		if err != nil {
			return 0, false
		}
		numStart = -1
		parsedAny = true
		switch c {
		case 'W':
			if inTime {
				return 0, false
			}
			total += time.Duration(n) * 7 * 24 * time.Hour
		case 'D':
			if inTime {
				return 0, false
			}
			total += time.Duration(n) * 24 * time.Hour
		case 'H':
			if !inTime {
				return 0, false
			}
			total += time.Duration(n) * time.Hour
		case 'M':
			if !inTime {
				return 0, false
			}
			total += time.Duration(n) * time.Minute
		case 'S':
			if !inTime {
				return 0, false
			}
			total += time.Duration(n) * time.Second
		default:
			return 0, false
		}
	}
	if numStart >= 0 || !parsedAny {
		return 0, false
	}
	if neg {
		total = -total
	}
	return total, true
}

func normalizePartStat(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "ACCEPTED":
		return "accepted"
	case "TENTATIVE":
		return "tentative"
	case "DECLINED":
		return "declined"
	case "NEEDS-ACTION":
		return "needsAction"
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}

func uniqueSortedMinutes(vals []int) []int {
	if len(vals) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(vals))
	var out []int
	for _, v := range vals {
		if v < 0 || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Ints(out)
	return out
}

func Parse(data []byte, cal model.CalendarSource, selfEmails []string, windowStart, windowEnd time.Time) ([]model.Event, error) {
	lines := unfoldLines(string(data))
	calLoc := time.Local

	var stack []string
	var rawEvents []*rawEvent
	var curEvent *rawEvent
	var curAlarm *rawAlarm
	sawVCalendar := false

	for _, line := range lines {
		p, ok := parseProperty(line)
		if !ok {
			continue
		}

		if p.name == "BEGIN" {
			comp := strings.ToUpper(strings.TrimSpace(p.value))
			stack = append(stack, comp)
			switch comp {
			case "VCALENDAR":
				sawVCalendar = true
			case "VEVENT":
				curEvent = &rawEvent{}
			case "VALARM":
				if curEvent != nil {
					curAlarm = &rawAlarm{}
				}
			}
			continue
		}

		if p.name == "END" {
			comp := strings.ToUpper(strings.TrimSpace(p.value))
			switch comp {
			case "VALARM":
				if curEvent != nil && curAlarm != nil {
					action := strings.ToUpper(strings.TrimSpace(curAlarm.action))
					if (action == "" || action == "DISPLAY") && strings.ToUpper(curAlarm.value) != "DATE-TIME" {
						if dur, ok := parseICSDuration(curAlarm.trigger); ok && dur <= 0 {
							mins := int((-dur) / time.Minute)
							curEvent.valarmMinutes = append(curEvent.valarmMinutes, mins)
						}
					}
					curAlarm = nil
				}
			case "VEVENT":
				curAlarm = nil
				if curEvent != nil {
					curEvent.valarmMinutes = uniqueSortedMinutes(curEvent.valarmMinutes)
					rawEvents = append(rawEvents, curEvent)
					curEvent = nil
				}
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}

		if curAlarm != nil {
			switch p.name {
			case "ACTION":
				curAlarm.action = p.value
			case "TRIGGER":
				curAlarm.trigger = p.value
				curAlarm.value = p.param("VALUE")
			}
			continue
		}

		if curEvent != nil {
			switch p.name {
			case "UID":
				curEvent.uid = strings.TrimSpace(p.value)
			case "SUMMARY":
				curEvent.summary = unescapeText(p.value)
			case "DESCRIPTION":
				curEvent.description = unescapeText(p.value)
			case "LOCATION":
				curEvent.location = unescapeText(p.value)
			case "DTSTART":
				if pt, err := parseICSTime(p.value, p, calLoc); err == nil {
					curEvent.dtstart = &pt
				}
			case "DTEND":
				if pt, err := parseICSTime(p.value, p, calLoc); err == nil {
					curEvent.dtend = &pt
				}
			case "DURATION":
				if dur, ok := parseICSDuration(p.value); ok && dur >= 0 {
					curEvent.duration = dur
					curEvent.hasDuration = true
				}
			case "RRULE":
				if strings.TrimSpace(p.value) != "" {
					curEvent.rrules = append(curEvent.rrules, strings.TrimSpace(p.value))
				}
			case "RDATE":
				for _, tok := range strings.Split(p.value, ",") {
					if pt, err := parseICSTime(tok, p, calLoc); err == nil {
						curEvent.rdates = append(curEvent.rdates, pt)
					}
				}
			case "EXDATE":
				for _, tok := range strings.Split(p.value, ",") {
					if pt, err := parseICSTime(tok, p, calLoc); err == nil {
						curEvent.exdates = append(curEvent.exdates, pt)
					}
				}
			case "RECURRENCE-ID":
				if pt, err := parseICSTime(p.value, p, calLoc); err == nil {
					curEvent.recurrenceID = &pt
				}
			case "STATUS":
				curEvent.status = strings.ToLower(strings.TrimSpace(p.value))
			case "TRANSP":
				curEvent.transp = strings.ToUpper(strings.TrimSpace(p.value))
			case "ORGANIZER":
				curEvent.organizer = stripMailto(p.value)
			case "ATTENDEE":
				curEvent.attendees = append(curEvent.attendees, rawAttendee{
					email:    stripMailto(p.value),
					partstat: normalizePartStat(p.param("PARTSTAT")),
				})
			case "URL":
				curEvent.url = strings.TrimSpace(p.value)
			case "X-GOOGLE-CONFERENCE":
				curEvent.xGoogleConf = strings.TrimSpace(p.value)
			}
			continue
		}

		if len(stack) == 1 && stack[0] == "VCALENDAR" && p.name == "X-WR-TIMEZONE" {
			calLoc = ResolveLocation(p.value, time.Local)
		}
	}

	if !sawVCalendar {
		return nil, &syncutil.ParseError{Message: "missing BEGIN:VCALENDAR"}
	}

	selfSet := buildSelfEmailSet(cal, selfEmails)

	overridesByUID := make(map[string][]*rawEvent)
	var masters []*rawEvent
	for _, ev := range rawEvents {
		if ev.recurrenceID != nil && ev.uid != "" {
			overridesByUID[ev.uid] = append(overridesByUID[ev.uid], ev)
		} else {
			masters = append(masters, ev)
		}
	}

	var events []model.Event
	handledOverrides := make(map[*rawEvent]bool)

	for _, master := range masters {
		if master.dtstart == nil {
			continue
		}
		if master.status == "cancelled" {
			continue
		}

		overrides := overridesByUID[master.uid]
		eventDur := computeDuration(master)

		if len(master.rrules) == 0 && len(master.rdates) == 0 {
			occStart := master.dtstart.t
			if !isExcluded(occStart, master.dtstart.loc, master.exdates) &&
				!isOverridden(occStart, master.dtstart.loc, overrides) {
				occEnd := computeOccurrenceEnd(occStart, master.dtstart.allDay, eventDur)
				if eventOverlaps(occStart, occEnd, windowStart, windowEnd) {
					events = append(events, buildModelEvent(master, cal, selfSet, occStart, occEnd))
				}
			}
		} else {
			seenUnix := make(map[int64]bool)
			var occurrences []time.Time
			addOcc := func(t time.Time) {
				u := t.Unix()
				if seenUnix[u] {
					return
				}
				seenUnix[u] = true
				occurrences = append(occurrences, t)
			}

			baseEnd := computeOccurrenceEnd(master.dtstart.t, master.dtstart.allDay, eventDur)
			if eventOverlaps(master.dtstart.t, baseEnd, windowStart, windowEnd) {
				addOcc(master.dtstart.t)
			}

			for _, rruleStr := range master.rrules {
				r, err := parseRRule(rruleStr, master.dtstart.loc)
				if err != nil {
					continue
				}
				for _, t := range expandRRule(r, master.dtstart.t, master.dtstart.loc, windowStart, windowEnd, eventDur) {
					addOcc(t)
				}
			}

			for _, rd := range master.rdates {
				rdEnd := computeOccurrenceEnd(rd.t, master.dtstart.allDay || rd.allDay, eventDur)
				if eventOverlaps(rd.t, rdEnd, windowStart, windowEnd) {
					addOcc(rd.t)
				}
			}

			for _, occStart := range occurrences {
				if isExcluded(occStart, master.dtstart.loc, master.exdates) {
					continue
				}
				if isOverridden(occStart, master.dtstart.loc, overrides) {
					continue
				}
				occEnd := computeOccurrenceEnd(occStart, master.dtstart.allDay, eventDur)
				if eventOverlaps(occStart, occEnd, windowStart, windowEnd) {
					events = append(events, buildModelEvent(master, cal, selfSet, occStart, occEnd))
				}
			}
		}

		for _, ov := range overrides {
			handledOverrides[ov] = true
			if ov.status == "cancelled" || ov.dtstart == nil {
				continue
			}
			ovDur := computeDuration(ov)
			occEnd := computeOccurrenceEnd(ov.dtstart.t, ov.dtstart.allDay, ovDur)
			if eventOverlaps(ov.dtstart.t, occEnd, windowStart, windowEnd) {
				events = append(events, buildModelEvent(ov, cal, selfSet, ov.dtstart.t, occEnd))
			}
		}
	}

	for _, list := range overridesByUID {
		for _, ov := range list {
			if handledOverrides[ov] || ov.status == "cancelled" || ov.dtstart == nil {
				continue
			}
			ovDur := computeDuration(ov)
			occEnd := computeOccurrenceEnd(ov.dtstart.t, ov.dtstart.allDay, ovDur)
			if eventOverlaps(ov.dtstart.t, occEnd, windowStart, windowEnd) {
				events = append(events, buildModelEvent(ov, cal, selfSet, ov.dtstart.t, occEnd))
			}
		}
	}

	sort.Slice(events, func(i, j int) bool {
		if !events[i].Start.Equal(events[j].Start) {
			return events[i].Start.Before(events[j].Start)
		}
		return events[i].ID < events[j].ID
	})

	return events, nil
}

func buildSelfEmailSet(cal model.CalendarSource, selfEmails []string) map[string]bool {
	set := make(map[string]bool)
	add := func(e string) {
		e = strings.ToLower(strings.TrimSpace(e))
		if e != "" {
			set[e] = true
		}
	}
	for _, e := range selfEmails {
		add(e)
	}
	for _, e := range cal.SelfEmails {
		add(e)
	}
	add(cal.AccountEmail)
	return set
}

func allDaySpanDays(start, end parsedTime) int {
	sLoc := start.loc
	if sLoc == nil {
		sLoc = time.UTC
	}
	eLoc := end.loc
	if eLoc == nil {
		eLoc = sLoc
	}
	sy, sm, sd := start.t.In(sLoc).Date()
	ey, em, ed := end.t.In(eLoc).Date()
	sUTC := time.Date(sy, sm, sd, 0, 0, 0, 0, time.UTC)
	eUTC := time.Date(ey, em, ed, 0, 0, 0, 0, time.UTC)
	return int(eUTC.Sub(sUTC) / (24 * time.Hour))
}

func computeDuration(ev *rawEvent) time.Duration {
	if ev.dtend != nil {
		if ev.dtstart.allDay {
			days := allDaySpanDays(*ev.dtstart, *ev.dtend)
			if days < 0 {
				return 0
			}
			if days == 0 {
				return 24 * time.Hour
			}
			return time.Duration(days) * 24 * time.Hour
		}
		d := ev.dtend.t.Sub(ev.dtstart.t)
		if d < 0 {
			return 0
		}
		return d
	}
	if ev.hasDuration {
		return ev.duration
	}
	if ev.dtstart.allDay {
		return 24 * time.Hour
	}
	return 0
}

func computeOccurrenceEnd(start time.Time, allDay bool, dur time.Duration) time.Time {
	if allDay && dur > 0 && dur%(24*time.Hour) == 0 {
		days := int(dur / (24 * time.Hour))
		return start.AddDate(0, 0, days)
	}
	return start.Add(dur)
}

func eventOverlaps(start, end, windowStart, windowEnd time.Time) bool {
	if end.Equal(start) {
		return !start.Before(windowStart) && !start.After(windowEnd)
	}
	return start.Before(windowEnd) && end.After(windowStart)
}

func matchesAllDayDate(occ time.Time, occLoc *time.Location, target parsedTime) bool {
	if occLoc == nil {
		occLoc = time.UTC
	}
	targetLoc := target.loc
	if targetLoc == nil {
		targetLoc = time.UTC
	}
	oy, om, od := occ.In(occLoc).Date()
	ty, tm, td := target.t.In(targetLoc).Date()
	return oy == ty && om == tm && od == td
}

func isExcluded(occ time.Time, loc *time.Location, exdates []parsedTime) bool {
	for _, ex := range exdates {
		if ex.allDay {
			if matchesAllDayDate(occ, loc, ex) {
				return true
			}
			continue
		}
		if occ.Equal(ex.t) {
			return true
		}
	}
	return false
}

func isOverridden(occ time.Time, loc *time.Location, overrides []*rawEvent) bool {
	for _, ov := range overrides {
		if ov.recurrenceID == nil {
			continue
		}
		if ov.recurrenceID.allDay {
			if matchesAllDayDate(occ, loc, *ov.recurrenceID) {
				return true
			}
			continue
		}
		if occ.Equal(ov.recurrenceID.t) {
			return true
		}
	}
	return false
}

func buildModelEvent(raw *rawEvent, cal model.CalendarSource, selfSet map[string]bool, start, end time.Time) model.Event {
	status := raw.status
	if status == "" {
		status = "confirmed"
	}

	var responseStatus string
	for _, att := range raw.attendees {
		if selfSet[strings.ToLower(strings.TrimSpace(att.email))] {
			responseStatus = att.partstat
			break
		}
	}

	var meeting *model.MeetingLink
	if raw.xGoogleConf != "" {
		meeting = &model.MeetingLink{
			URL:      raw.xGoogleConf,
			Provider: "google-meet",
			Label:    "Google Meet",
			Source:   "x-google-conference",
		}
	}

	var valarms []int
	if len(raw.valarmMinutes) > 0 {
		valarms = append([]int(nil), raw.valarmMinutes...)
	}

	return model.Event{
		ID:             fmt.Sprintf("%s:%s:%d", cal.ID, raw.uid, start.Unix()),
		UID:            raw.uid,
		CalendarID:     cal.ID,
		CalendarName:   cal.Name,
		CalendarColor:  cal.Color,
		AccountEmail:   cal.AccountEmail,
		Title:          raw.summary,
		Description:    raw.description,
		Location:       raw.location,
		Start:          start,
		End:            end,
		AllDay:         raw.dtstart.allDay,
		Status:         status,
		ResponseStatus: responseStatus,
		OrganizerEmail: raw.organizer,
		HTMLURL:        raw.url,
		Meeting:        meeting,
		ValarmMinutes:  valarms,
	}
}
