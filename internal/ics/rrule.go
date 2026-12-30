package ics

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxRRuleIterations  = 50000
	maxRRuleOccurrences = 10000
)

type byDayRule struct {
	ord     int
	weekday time.Weekday
}

type rrule struct {
	freq       string
	interval   int
	count      int
	hasUntil   bool
	until      time.Time
	byDay      []byDayRule
	byMonthDay []int
	byMonth    []time.Month
	bySetPos   []int
	wkst       time.Weekday
}

var weekdayMap = map[string]time.Weekday{
	"SU": time.Sunday,
	"MO": time.Monday,
	"TU": time.Tuesday,
	"WE": time.Wednesday,
	"TH": time.Thursday,
	"FR": time.Friday,
	"SA": time.Saturday,
}

func parseRRule(raw string, startLoc *time.Location) (rrule, error) {
	r := rrule{
		interval: 1,
		wkst:     time.Monday,
	}
	for _, part := range strings.Split(strings.TrimSpace(raw), ";") {
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		switch key {
		case "FREQ":
			freq := strings.ToUpper(val)
			switch freq {
			case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
				r.freq = freq
			default:
				return r, fmt.Errorf("unsupported RRULE FREQ %q", freq)
			}
		case "INTERVAL":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 {
				return r, fmt.Errorf("invalid RRULE INTERVAL %q", val)
			}
			r.interval = n
		case "COUNT":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return r, fmt.Errorf("invalid RRULE COUNT %q", val)
			}
			r.count = n
		case "UNTIL":
			u, err := parseUntil(val, startLoc)
			if err != nil {
				return r, err
			}
			r.until = u
			r.hasUntil = true
		case "BYDAY":
			for _, tok := range strings.Split(val, ",") {
				tok = strings.ToUpper(strings.TrimSpace(tok))
				if len(tok) < 2 {
					return r, fmt.Errorf("invalid RRULE BYDAY %q", tok)
				}
				wdStr := tok[len(tok)-2:]
				wd, ok := weekdayMap[wdStr]
				if !ok {
					return r, fmt.Errorf("invalid RRULE BYDAY weekday %q", tok)
				}
				ord := 0
				if len(tok) > 2 {
					n, err := strconv.Atoi(tok[:len(tok)-2])
					if err != nil || n == 0 || n < -53 || n > 53 {
						return r, fmt.Errorf("invalid RRULE BYDAY ordinal %q", tok)
					}
					ord = n
				}
				r.byDay = append(r.byDay, byDayRule{ord: ord, weekday: wd})
			}
		case "BYMONTHDAY":
			for _, tok := range strings.Split(val, ",") {
				n, err := strconv.Atoi(strings.TrimSpace(tok))
				if err != nil || n == 0 || n < -31 || n > 31 {
					return r, fmt.Errorf("invalid RRULE BYMONTHDAY %q", tok)
				}
				r.byMonthDay = append(r.byMonthDay, n)
			}
		case "BYMONTH":
			for _, tok := range strings.Split(val, ",") {
				n, err := strconv.Atoi(strings.TrimSpace(tok))
				if err != nil || n < 1 || n > 12 {
					return r, fmt.Errorf("invalid RRULE BYMONTH %q", tok)
				}
				r.byMonth = append(r.byMonth, time.Month(n))
			}
			sort.Slice(r.byMonth, func(i, j int) bool { return r.byMonth[i] < r.byMonth[j] })
		case "BYSETPOS":
			for _, tok := range strings.Split(val, ",") {
				n, err := strconv.Atoi(strings.TrimSpace(tok))
				if err != nil || n == 0 || n < -366 || n > 366 {
					return r, fmt.Errorf("invalid RRULE BYSETPOS %q", tok)
				}
				r.bySetPos = append(r.bySetPos, n)
			}
		case "WKST":
			wd, ok := weekdayMap[strings.ToUpper(val)]
			if !ok {
				return r, fmt.Errorf("invalid RRULE WKST %q", val)
			}
			r.wkst = wd
		}
	}
	if r.freq == "" {
		return r, fmt.Errorf("RRULE missing FREQ")
	}
	return r, nil
}

func parseUntil(val string, startLoc *time.Location) (time.Time, error) {
	if startLoc == nil {
		startLoc = time.UTC
	}
	if strings.HasSuffix(val, "Z") {
		if t, err := time.Parse("20060102T150405Z", val); err == nil {
			return t, nil
		}
	}
	if strings.Contains(val, "T") {
		if t, err := time.ParseInLocation("20060102T150405", val, startLoc); err == nil {
			return t, nil
		}
	}
	if len(val) == 8 {
		if t, err := time.ParseInLocation("20060102", val, startLoc); err == nil {
			return time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999999, startLoc), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid RRULE UNTIL %q", val)
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func addDaysCal(y int, m time.Month, d int, delta int) (int, time.Month, int) {
	t := time.Date(y, m, d+delta, 0, 0, 0, 0, time.UTC)
	return t.Year(), t.Month(), t.Day()
}

func monthMatches(m time.Month, allowed []time.Month) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if a == m {
			return true
		}
	}
	return false
}

func monthDayMatches(y int, m time.Month, d int, allowed []int) bool {
	if len(allowed) == 0 {
		return true
	}
	dim := daysInMonth(y, m)
	for _, a := range allowed {
		if a > 0 && d == a {
			return true
		}
		if a < 0 && d == dim+1+a {
			return true
		}
	}
	return false
}

func weekdayMatches(wd time.Weekday, allowed []byDayRule) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if a.weekday == wd {
			return true
		}
	}
	return false
}

func resolveMonthDays(y int, m time.Month, r rrule, fallbackDay int) []int {
	dim := daysInMonth(y, m)
	hasByDay := len(r.byDay) > 0
	hasByMD := len(r.byMonthDay) > 0

	var byDaySet map[int]bool
	if hasByDay {
		byDaySet = make(map[int]bool)
		weekdayDays := make(map[time.Weekday][]int)
		for d := 1; d <= dim; d++ {
			wd := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Weekday()
			weekdayDays[wd] = append(weekdayDays[wd], d)
		}
		for _, rule := range r.byDay {
			list := weekdayDays[rule.weekday]
			if rule.ord == 0 {
				for _, d := range list {
					byDaySet[d] = true
				}
			} else if rule.ord > 0 {
				idx := rule.ord - 1
				if idx < len(list) {
					byDaySet[list[idx]] = true
				}
			} else {
				idx := len(list) + rule.ord
				if idx >= 0 && idx < len(list) {
					byDaySet[list[idx]] = true
				}
			}
		}
	}

	var byMDSet map[int]bool
	if hasByMD {
		byMDSet = make(map[int]bool)
		for _, md := range r.byMonthDay {
			if md > 0 && md <= dim {
				byMDSet[md] = true
			} else if md < 0 {
				d := dim + 1 + md
				if d >= 1 && d <= dim {
					byMDSet[d] = true
				}
			}
		}
	}

	var days []int
	switch {
	case hasByDay && hasByMD:
		for d := range byDaySet {
			if byMDSet[d] {
				days = append(days, d)
			}
		}
	case hasByDay:
		for d := range byDaySet {
			days = append(days, d)
		}
	case hasByMD:
		for d := range byMDSet {
			days = append(days, d)
		}
	default:
		if fallbackDay >= 1 && fallbackDay <= dim {
			days = append(days, fallbackDay)
		}
	}
	sort.Ints(days)
	return days
}

func resolveYearDates(y int, r rrule, startMonth time.Month, startDay int) [][2]int {
	var out [][2]int
	seen := make(map[[2]int]bool)
	add := func(m time.Month, d int) {
		key := [2]int{int(m), d}
		if !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}

	if len(r.byMonth) > 0 {
		for _, m := range r.byMonth {
			for _, d := range resolveMonthDays(y, m, r, startDay) {
				add(m, d)
			}
		}
		return out
	}

	if len(r.byDay) > 0 {
		weekdayDates := make(map[time.Weekday][][2]int)
		cur := time.Date(y, time.January, 1, 0, 0, 0, 0, time.UTC)
		for cur.Year() == y {
			weekdayDates[cur.Weekday()] = append(weekdayDates[cur.Weekday()], [2]int{int(cur.Month()), cur.Day()})
			cur = cur.AddDate(0, 0, 1)
		}
		for _, rule := range r.byDay {
			list := weekdayDates[rule.weekday]
			if rule.ord == 0 {
				for _, md := range list {
					if monthDayMatches(y, time.Month(md[0]), md[1], r.byMonthDay) {
						add(time.Month(md[0]), md[1])
					}
				}
			} else if rule.ord > 0 {
				idx := rule.ord - 1
				if idx < len(list) {
					md := list[idx]
					if monthDayMatches(y, time.Month(md[0]), md[1], r.byMonthDay) {
						add(time.Month(md[0]), md[1])
					}
				}
			} else {
				idx := len(list) + rule.ord
				if idx >= 0 && idx < len(list) {
					md := list[idx]
					if monthDayMatches(y, time.Month(md[0]), md[1], r.byMonthDay) {
						add(time.Month(md[0]), md[1])
					}
				}
			}
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i][0] != out[j][0] {
				return out[i][0] < out[j][0]
			}
			return out[i][1] < out[j][1]
		})
		return out
	}

	if len(r.byMonthDay) > 0 {
		for m := time.January; m <= time.December; m++ {
			for _, d := range resolveMonthDays(y, m, r, startDay) {
				add(m, d)
			}
		}
		return out
	}

	if startDay <= daysInMonth(y, startMonth) {
		add(startMonth, startDay)
	}
	return out
}

func applyBySetPos(cands []time.Time, setPos []int) []time.Time {
	if len(setPos) == 0 || len(cands) == 0 {
		return cands
	}
	n := len(cands)
	selected := make(map[int]bool, len(setPos))
	for _, pos := range setPos {
		var idx int
		if pos > 0 {
			idx = pos - 1
		} else {
			idx = n + pos
		}
		if idx >= 0 && idx < n {
			selected[idx] = true
		}
	}
	out := make([]time.Time, 0, len(selected))
	for i, cand := range cands {
		if selected[i] {
			out = append(out, cand)
		}
	}
	return out
}

func overlapsWindow(start time.Time, dur time.Duration, windowStart, windowEnd time.Time) bool {
	end := start.Add(dur)
	if dur == 0 {
		return !start.Before(windowStart) && !start.After(windowEnd)
	}
	return start.Before(windowEnd) && end.After(windowStart)
}

func expandRRule(r rrule, dtstart time.Time, loc *time.Location, windowStart, windowEnd time.Time, eventDur time.Duration) []time.Time {
	if loc == nil {
		loc = time.UTC
	}
	startLocal := dtstart.In(loc)
	hour, min, sec := startLocal.Clock()
	y, m, d := startLocal.Date()

	searchStart := windowStart.Add(-eventDur).In(loc)
	canFastForward := r.count == 0 && searchStart.After(startLocal)

	var results []time.Time
	emitted := 0

	emit := func(cand time.Time) bool {
		if cand.Before(startLocal) {
			return true
		}
		if r.hasUntil && cand.After(r.until) {
			return false
		}
		emitted++
		if overlapsWindow(cand, eventDur, windowStart, windowEnd) {
			results = append(results, cand)
			if len(results) >= maxRRuleOccurrences {
				return false
			}
		}
		if r.count > 0 && emitted >= r.count {
			return false
		}
		if cand.After(windowEnd) {
			return false
		}
		return true
	}

	switch r.freq {
	case "DAILY":
		if canFastForward {
			startDay := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
			targetDay := time.Date(searchStart.Year(), searchStart.Month(), searchStart.Day(), 0, 0, 0, 0, time.UTC)
			diffDays := int(targetDay.Sub(startDay).Hours() / 24)
			if steps := diffDays/r.interval - 1; steps > 0 {
				y, m, d = addDaysCal(y, m, d, steps*r.interval)
			}
		}
		for iter := 0; iter < maxRRuleIterations; iter++ {
			calDate := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
			if monthMatches(m, r.byMonth) && monthDayMatches(y, m, d, r.byMonthDay) && weekdayMatches(calDate.Weekday(), r.byDay) {
				cands := applyBySetPos([]time.Time{time.Date(y, m, d, hour, min, sec, 0, loc)}, r.bySetPos)
				stop := false
				for _, cand := range cands {
					if !emit(cand) {
						stop = true
						break
					}
				}
				if stop {
					break
				}
			}
			y, m, d = addDaysCal(y, m, d, r.interval)
			check := time.Date(y, m, d, hour, min, sec, 0, loc)
			if check.After(windowEnd.AddDate(0, 0, 1)) || (r.hasUntil && check.After(r.until.AddDate(0, 0, 1))) {
				break
			}
		}

	case "WEEKLY":
		startCal := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		offset := (int(startCal.Weekday()) - int(r.wkst) + 7) % 7
		wy, wm, wd := addDaysCal(y, m, d, -offset)
		if canFastForward {
			weekStartUTC := time.Date(wy, wm, wd, 0, 0, 0, 0, time.UTC)
			targetUTC := time.Date(searchStart.Year(), searchStart.Month(), searchStart.Day(), 0, 0, 0, 0, time.UTC)
			diffDays := int(targetUTC.Sub(weekStartUTC).Hours() / 24)
			if steps := diffDays/(7*r.interval) - 1; steps > 0 {
				wy, wm, wd = addDaysCal(wy, wm, wd, steps*7*r.interval)
			}
		}
		defaultWD := startCal.Weekday()
		for iter := 0; iter < maxRRuleIterations; iter++ {
			var cands []time.Time
			for dayOffset := 0; dayOffset < 7; dayOffset++ {
				cy, cm, cd := addDaysCal(wy, wm, wd, dayOffset)
				cw := time.Date(cy, cm, cd, 0, 0, 0, 0, time.UTC).Weekday()
				if len(r.byDay) > 0 {
					if !weekdayMatches(cw, r.byDay) {
						continue
					}
				} else if cw != defaultWD {
					continue
				}
				if !monthMatches(cm, r.byMonth) || !monthDayMatches(cy, cm, cd, r.byMonthDay) {
					continue
				}
				cands = append(cands, time.Date(cy, cm, cd, hour, min, sec, 0, loc))
			}
			stop := false
			for _, cand := range applyBySetPos(cands, r.bySetPos) {
				if !emit(cand) {
					stop = true
					break
				}
			}
			if stop {
				break
			}
			wy, wm, wd = addDaysCal(wy, wm, wd, 7*r.interval)
			check := time.Date(wy, wm, wd, hour, min, sec, 0, loc)
			if check.After(windowEnd.AddDate(0, 0, 7)) || (r.hasUntil && check.After(r.until.AddDate(0, 0, 7))) {
				break
			}
		}

	case "MONTHLY":
		totalMonths := y*12 + int(m-1)
		if canFastForward {
			targetMonths := searchStart.Year()*12 + int(searchStart.Month()-1)
			diffMonths := targetMonths - totalMonths
			if steps := diffMonths/r.interval - 1; steps > 0 {
				totalMonths += steps * r.interval
			}
		}
		for iter := 0; iter < maxRRuleIterations; iter++ {
			cy := totalMonths / 12
			cm := time.Month(totalMonths%12 + 1)
			if monthMatches(cm, r.byMonth) {
				days := resolveMonthDays(cy, cm, r, d)
				cands := make([]time.Time, 0, len(days))
				for _, cd := range days {
					cands = append(cands, time.Date(cy, cm, cd, hour, min, sec, 0, loc))
				}
				stop := false
				for _, cand := range applyBySetPos(cands, r.bySetPos) {
					if !emit(cand) {
						stop = true
						break
					}
				}
				if stop {
					break
				}
			}
			totalMonths += r.interval
			ny := totalMonths / 12
			nm := time.Month(totalMonths%12 + 1)
			check := time.Date(ny, nm, 1, hour, min, sec, 0, loc)
			if check.After(windowEnd.AddDate(0, 1, 0)) || (r.hasUntil && check.After(r.until.AddDate(0, 1, 0))) {
				break
			}
		}

	case "YEARLY":
		cy := y
		if canFastForward {
			diffYears := searchStart.Year() - cy
			if steps := diffYears/r.interval - 1; steps > 0 {
				cy += steps * r.interval
			}
		}
		for iter := 0; iter < maxRRuleIterations; iter++ {
			dates := resolveYearDates(cy, r, m, d)
			cands := make([]time.Time, 0, len(dates))
			for _, md := range dates {
				cands = append(cands, time.Date(cy, time.Month(md[0]), md[1], hour, min, sec, 0, loc))
			}
			stop := false
			for _, cand := range applyBySetPos(cands, r.bySetPos) {
				if !emit(cand) {
					stop = true
					break
				}
			}
			if stop {
				break
			}
			cy += r.interval
			check := time.Date(cy, time.January, 1, hour, min, sec, 0, loc)
			if check.After(windowEnd.AddDate(1, 0, 0)) || (r.hasUntil && check.After(r.until.AddDate(1, 0, 0))) {
				break
			}
		}
	}

	return results
}
