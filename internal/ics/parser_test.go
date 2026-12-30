package ics

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/syncutil"
)

func testCalendar() model.CalendarSource {
	return model.CalendarSource{
		ID:           "work",
		Name:         "Work Calendar",
		Kind:         "ics",
		AccountEmail: "alice@example.com",
		Color:        "#4285f4",
		Enabled:      true,
	}
}

func TestParseBasicFeatures(t *testing.T) {
	raw := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:meet-123",
		"SUMMARY:Architecture\\, Review\\; Q1",
		"DESCRIPTION:Line one\\nLine two\\\\end",
		"LOCATION:Conf Room A",
		"DTSTART;TZID=\"Mountain Standard Time\":20260115T090000",
		"DTEND;TZID=\"Mountain Standard Time\":20260115T100000",
		"ORGANIZER;CN=\"Jane, Doe\":mailto:boss@example.com",
		"ATTENDEE;CN=\"Alice, Smith\";PARTSTAT=DECLINED:mailto:ALICE@EXAMPLE.COM",
		"ATTENDEE;PARTSTAT=ACCEPTED:mailto:bob@example.com",
		"URL:https://calendar.example.com/event/123",
		"X-GOOGLE-CONFERENCE:https://meet.google.com/abc-",
		" defg-hij",
		"BEGIN:VALARM",
		"ACTION:DISPLAY",
		"TRIGGER:-PT10M",
		"END:VALARM",
		"BEGIN:VALARM",
		"ACTION:DISPLAY",
		"TRIGGER:-PT1H",
		"END:VALARM",
		"BEGIN:VALARM",
		"TRIGGER:-P1D",
		"END:VALARM",
		"BEGIN:VALARM",
		"ACTION:DISPLAY",
		"TRIGGER:PT0S",
		"END:VALARM",
		"BEGIN:VALARM",
		"ACTION:DISPLAY",
		"TRIGGER:-PT10M",
		"END:VALARM",
		"BEGIN:VALARM",
		"ACTION:EMAIL",
		"TRIGGER:-PT30M",
		"END:VALARM",
		"BEGIN:VALARM",
		"ACTION:DISPLAY",
		"TRIGGER:PT5M",
		"END:VALARM",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatalf("load America/Denver: %v", err)
	}
	wStart := time.Date(2026, 1, 15, 0, 0, 0, 0, denver)
	wEnd := time.Date(2026, 1, 16, 0, 0, 0, 0, denver)

	events, err := Parse([]byte(raw), testCalendar(), []string{"alice@example.com"}, wStart, wEnd)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	ev := events[0]
	if ev.Title != "Architecture, Review; Q1" {
		t.Fatalf("unexpected title: %q", ev.Title)
	}
	if ev.Description != "Line one\nLine two\\end" {
		t.Fatalf("unexpected description: %q", ev.Description)
	}
	if ev.AccountEmail != "alice@example.com" {
		t.Fatalf("unexpected account email: %q", ev.AccountEmail)
	}
	if ev.OrganizerEmail != "boss@example.com" {
		t.Fatalf("unexpected organizer: %q", ev.OrganizerEmail)
	}
	if ev.ResponseStatus != "declined" {
		t.Fatalf("expected declined response status, got %q", ev.ResponseStatus)
	}
	if ev.Meeting == nil || ev.Meeting.URL != "https://meet.google.com/abc-defg-hij" || ev.Meeting.Provider != "google-meet" || ev.Meeting.Source != "x-google-conference" {
		t.Fatalf("unexpected meeting link: %+v", ev.Meeting)
	}
	wantAlarms := []int{0, 10, 60, 1440}
	if !reflect.DeepEqual(ev.ValarmMinutes, wantAlarms) {
		t.Fatalf("expected valarms %v, got %v", wantAlarms, ev.ValarmMinutes)
	}
	if ev.Start.In(denver).Hour() != 9 || ev.End.In(denver).Hour() != 10 {
		t.Fatalf("expected 9-10 America/Denver, got %v - %v", ev.Start, ev.End)
	}
	wantID := "work:meet-123:" + strconv.FormatInt(ev.Start.Unix(), 10)
	if ev.ID != wantID {
		t.Fatalf("expected ID %q, got %q", wantID, ev.ID)
	}
}

func TestParseAllDayDefaultEnd(t *testing.T) {
	raw := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:holiday-1",
		"SUMMARY:Company Holiday",
		"DTSTART;VALUE=DATE:20260704",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\n")

	wStart := time.Date(2026, 7, 1, 0, 0, 0, 0, time.Local)
	wEnd := time.Date(2026, 7, 10, 0, 0, 0, 0, time.Local)

	events, err := Parse([]byte(raw), testCalendar(), nil, wStart, wEnd)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if !events[0].AllDay {
		t.Fatalf("expected AllDay=true")
	}
	if events[0].End.Sub(events[0].Start) != 24*time.Hour {
		t.Fatalf("expected 1-day duration, got %v", events[0].End.Sub(events[0].Start))
	}
}

func TestParseRecurringWeeklyExdateAndOverrides(t *testing.T) {
	raw := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:standup",
		"SUMMARY:Team Standup",
		"DTSTART;TZID=UTC:20260105T100000",
		"DTEND;TZID=UTC:20260105T103000",
		"RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR",
		"EXDATE;TZID=UTC:20260107T100000",
		"EXDATE;VALUE=DATE:20260109",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:standup",
		"RECURRENCE-ID;TZID=UTC:20260112T100000",
		"SUMMARY:Team Standup (Moved)",
		"DTSTART;TZID=UTC:20260112T140000",
		"DTEND;TZID=UTC:20260112T143000",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:standup",
		"RECURRENCE-ID;TZID=UTC:20260114T100000",
		"STATUS:CANCELLED",
		"DTSTART;TZID=UTC:20260114T100000",
		"DTEND;TZID=UTC:20260114T103000",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\n")

	wStart := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 1, 17, 0, 0, 0, 0, time.UTC)

	events, err := Parse([]byte(raw), testCalendar(), nil, wStart, wEnd)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	got := make([]string, 0, len(events))
	for _, ev := range events {
		got = append(got, ev.Start.UTC().Format("2006-01-02T15:04")+"|"+ev.Title)
	}
	want := []string{
		"2026-01-05T10:00|Team Standup",
		"2026-01-12T14:00|Team Standup (Moved)",
		"2026-01-16T10:00|Team Standup",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("occurrences mismatch:\ngot:  %v\nwant: %v", got, want)
	}
}

func TestParseRecurringMonthlyOrdinal(t *testing.T) {
	raw := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:monthly-ord",
		"SUMMARY:Ops Review",
		"DTSTART;TZID=UTC:20260113T150000",
		"DURATION:PT45M",
		"RRULE:FREQ=MONTHLY;BYDAY=2TU,-1FR;COUNT=6",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\n")

	wStart := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

	events, err := Parse([]byte(raw), testCalendar(), nil, wStart, wEnd)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	got := make([]string, 0, len(events))
	for _, ev := range events {
		got = append(got, ev.Start.UTC().Format("2006-01-02"))
	}
	want := []string{
		"2026-01-13",
		"2026-01-30",
		"2026-02-10",
		"2026-02-27",
		"2026-03-10",
		"2026-03-27",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("monthly ordinal mismatch:\ngot:  %v\nwant: %v", got, want)
	}
}

func TestParseDSTSpringForwardPreservesWallClock(t *testing.T) {
	raw := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:dst-test",
		"SUMMARY:Daily Sync",
		"DTSTART;TZID=\"Mountain Standard Time\":20260307T090000",
		"DTEND;TZID=\"Mountain Standard Time\":20260307T093000",
		"RRULE:FREQ=DAILY;COUNT=4",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\n")

	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatalf("load America/Denver: %v", err)
	}
	wStart := time.Date(2026, 3, 6, 0, 0, 0, 0, denver)
	wEnd := time.Date(2026, 3, 12, 0, 0, 0, 0, denver)

	events, err := Parse([]byte(raw), testCalendar(), nil, wStart, wEnd)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("expected 4 events, got %d", len(events))
	}

	expectedOffsets := []int{-7 * 3600, -6 * 3600, -6 * 3600, -6 * 3600}
	for i, ev := range events {
		local := ev.Start.In(denver)
		if local.Hour() != 9 || local.Minute() != 0 {
			t.Fatalf("event %d did not preserve 09:00 wall clock: %v", i, local)
		}
		_, off := local.Zone()
		if off != expectedOffsets[i] {
			t.Fatalf("event %d unexpected offset: got %d want %d (%v)", i, off, expectedOffsets[i], local)
		}
	}
}

func TestFetchCalendarETagAndStaleCache(t *testing.T) {
	icsBody := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:cached-1",
		"SUMMARY:Cached Event",
		"DTSTART:20260401T120000Z",
		"DTEND:20260401T130000Z",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	mode := "ok"
	var sawIfNoneMatch string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawIfNoneMatch = r.Header.Get("If-None-Match")
		switch mode {
		case "ok":
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Last-Modified", "Wed, 01 Apr 2026 00:00:00 GMT")
			_, _ = w.Write([]byte(icsBody))
		case "304":
			w.WriteHeader(http.StatusNotModified)
		case "fail":
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	cal := testCalendar()
	cal.URL = srv.URL + "/private-token-SUPERSECRET/basic.ics"
	wStart := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC)

	events, err := FetchCalendar(context.Background(), cal, nil, wStart, wEnd, cacheDir, srv.Client())
	if err != nil {
		t.Fatalf("initial fetch failed: %v", err)
	}
	if len(events) != 1 || events[0].Title != "Cached Event" {
		t.Fatalf("unexpected initial events: %+v", events)
	}

	info, err := os.Stat(filepath.Join(cacheDir, "work.ics"))
	if err != nil {
		t.Fatalf("expected cache file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected cache file perm 0600, got %o", info.Mode().Perm())
	}

	mode = "304"
	events, err = FetchCalendar(context.Background(), cal, nil, wStart, wEnd, cacheDir, srv.Client())
	if err != nil {
		t.Fatalf("304 fetch failed: %v", err)
	}
	if sawIfNoneMatch != `"v1"` {
		t.Fatalf("expected If-None-Match \"v1\", got %q", sawIfNoneMatch)
	}
	if len(events) != 1 || events[0].Title != "Cached Event" {
		t.Fatalf("unexpected 304 events: %+v", events)
	}

	mode = "fail"
	events, err = FetchCalendar(context.Background(), cal, nil, wStart, wEnd, cacheDir, srv.Client())
	var staleErr *StaleCacheError
	if !errors.As(err, &staleErr) {
		t.Fatalf("expected StaleCacheError on 502 with cache, got %v", err)
	}
	if strings.Contains(err.Error(), "SUPERSECRET") {
		t.Fatalf("secret ICS URL leaked in error: %v", err)
	}
	if len(events) != 1 || events[0].Title != "Cached Event" {
		t.Fatalf("unexpected stale cache events: %+v", events)
	}
}

func TestFetchCalendarRedactsSecretURLInErrors(t *testing.T) {
	secret := "PRIVATE_CALENDAR_TOKEN_999"
	cal := testCalendar()
	cal.URL = "http://example.com/" + secret + "/calendar.ics"

	_, err := FetchCalendar(context.Background(), cal, nil, time.Now(), time.Now().Add(time.Hour), "", nil)
	if err == nil {
		t.Fatal("expected error for non-https URL")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("secret leaked in scheme error: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	badURL := srv.URL + "/" + secret + "/calendar.ics?token=" + secret
	srv.Close()

	cal.URL = badURL
	_, err = FetchCalendar(context.Background(), cal, nil, time.Now(), time.Now().Add(time.Hour), t.TempDir(), nil)
	if err == nil {
		t.Fatal("expected connection error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("secret leaked in network error: %v", err)
	}
}

func TestFetchCalendarLocalFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "local.ics")
	content := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:local-1",
		"SUMMARY:Local Event",
		"DTSTART:20260501T080000Z",
		"DTEND:20260501T090000Z",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write local ics: %v", err)
	}

	cal := testCalendar()
	cal.FilePath = path
	wStart := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)

	events, err := FetchCalendar(context.Background(), cal, nil, wStart, wEnd, "", nil)
	if err != nil {
		t.Fatalf("local FetchCalendar failed: %v", err)
	}
	if len(events) != 1 || events[0].Title != "Local Event" {
		t.Fatalf("unexpected local events: %+v", events)
	}
}

func TestParseExdateValueDateInNonUTCTimezone(t *testing.T) {
	raw := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:tz-exdate",
		"SUMMARY:Morning Standup",
		"DTSTART;TZID=\"Mountain Standard Time\":20260105T090000",
		"DTEND;TZID=\"Mountain Standard Time\":20260105T093000",
		"RRULE:FREQ=DAILY;COUNT=3",
		"EXDATE;VALUE=DATE:20260106",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\n")

	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatalf("load America/Denver: %v", err)
	}
	wStart := time.Date(2026, 1, 5, 0, 0, 0, 0, denver)
	wEnd := time.Date(2026, 1, 9, 0, 0, 0, 0, denver)

	events, err := Parse([]byte(raw), testCalendar(), nil, wStart, wEnd)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	got := make([]string, 0, len(events))
	for _, ev := range events {
		got = append(got, ev.Start.In(denver).Format("2006-01-02"))
	}
	want := []string{"2026-01-05", "2026-01-07"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestResolveLocationWindowsMappings(t *testing.T) {
	cases := map[string]string{
		"Mountain Standard Time":         "America/Denver",
		`"Eastern Standard Time"`:        "America/New_York",
		"Central Standard Time":          "America/Chicago",
		"Pacific Standard Time":          "America/Los_Angeles",
		"GMT Standard Time":              "Europe/London",
		"W. Europe Standard Time":        "Europe/Berlin",
		"Central European Standard Time": "Europe/Warsaw",
		"Romance Standard Time":          "Europe/Paris",
		"Tokyo Standard Time":            "Asia/Tokyo",
		"India Standard Time":            "Asia/Kolkata",
		"AUS Eastern Standard Time":      "Australia/Sydney",
		"E. South America Standard Time": "America/Sao_Paulo",
		"Arabian Standard Time":          "Asia/Dubai",
		"Coordinated Universal Time":     "UTC",
		"Z":                              "UTC",
	}
	for input, want := range cases {
		loc := ResolveLocation(input, nil)
		if loc.String() != want {
			t.Fatalf("ResolveLocation(%q) = %q, want %q", input, loc.String(), want)
		}
	}
}

type captureRoundTripper struct {
	fn func(req *http.Request) (*http.Response, error)
}

func (c captureRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return c.fn(req)
}

func TestWebcalURLNormalization(t *testing.T) {
	icsBody := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:apple-pub-1",
		"SUMMARY:Published Apple Event",
		"DTSTART:20260401T120000Z",
		"DTEND:20260401T130000Z",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	for _, raw := range []string{
		"webcal://p123-caldav.icloud.com/published/2/token",
		"webcals://p123-caldav.icloud.com/published/2/token",
		"WEBCAL://p123-caldav.icloud.com/published/2/token",
	} {
		var sawURL string
		client := &http.Client{
			Transport: captureRoundTripper{
				fn: func(req *http.Request) (*http.Response, error) {
					sawURL = req.URL.String()
					rec := httptest.NewRecorder()
					_, _ = rec.WriteString(icsBody)
					return rec.Result(), nil
				},
			},
		}
		cal := testCalendar()
		cal.URL = raw
		events, err := FetchCalendar(
			context.Background(),
			cal,
			nil,
			time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC),
			"",
			client,
		)
		if err != nil {
			t.Fatalf("FetchCalendar(%q) failed: %v", raw, err)
		}
		if sawURL != "https://p123-caldav.icloud.com/published/2/token" {
			t.Fatalf("FetchCalendar(%q) requested %q, want https URL", raw, sawURL)
		}
		if len(events) != 1 || events[0].Title != "Published Apple Event" {
			t.Fatalf("unexpected events for %q: %+v", raw, events)
		}
	}
}

func TestFetchCalendarCachedRateLimitAuthAndSSRF(t *testing.T) {
	icsBody := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:ics-hard-1",
		"SUMMARY:Hardened Event",
		"DTSTART:20260401T120000Z",
		"DTEND:20260401T130000Z",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	mode := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "ok":
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte(icsBody))
		case "429":
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
		case "401":
			w.WriteHeader(http.StatusUnauthorized)
		case "403":
			w.WriteHeader(http.StatusForbidden)
		case "ssrf":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	cal := testCalendar()
	cal.URL = srv.URL + "/feed.ics"
	wStart := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC)

	events, cacheHit, err := FetchCalendarCached(context.Background(), cal, nil, wStart, wEnd, cacheDir, srv.Client())
	if err != nil || cacheHit || len(events) != 1 {
		t.Fatalf("initial fetch unexpected: cacheHit=%v len=%d err=%v", cacheHit, len(events), err)
	}

	mode = "429"
	events, cacheHit, err = FetchCalendarCached(context.Background(), cal, nil, wStart, wEnd, cacheDir, srv.Client())
	var staleErr *StaleCacheError
	var rlErr *syncutil.RateLimitError
	if !errors.As(err, &staleErr) || !errors.As(err, &rlErr) {
		t.Fatalf("expected StaleCacheError wrapping RateLimitError on 429, got %v", err)
	}
	if rlErr.RetryAfter != 60*time.Second || !cacheHit || len(events) != 1 {
		t.Fatalf("unexpected 429 result: retryAfter=%v cacheHit=%v len=%d", rlErr.RetryAfter, cacheHit, len(events))
	}

	mode = "401"
	_, _, err = FetchCalendarCached(context.Background(), cal, nil, wStart, wEnd, cacheDir, srv.Client())
	var authErr *syncutil.AuthRequiredError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected AuthRequiredError on 401, got %v", err)
	}

	mode = "403"
	_, _, err = FetchCalendarCached(context.Background(), cal, nil, wStart, wEnd, cacheDir, srv.Client())
	if !errors.As(err, &authErr) {
		t.Fatalf("expected AuthRequiredError on 403, got %v", err)
	}

	mode = "ssrf"
	_, _, err = FetchCalendarCached(context.Background(), cal, nil, wStart, wEnd, "", srv.Client())
	if err == nil {
		t.Fatal("expected SSRF redirect to be rejected")
	}
	if !strings.Contains(err.Error(), "disallowed") {
		t.Fatalf("expected disallowed host error, got %v", err)
	}
}

func TestICSAuditRegressions(t *testing.T) {
	t.Run("missing BEGIN:VCALENDAR returns ParseError and keeps cache", func(t *testing.T) {
		validICS := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:ok-1\r\nSUMMARY:Good\r\nDTSTART:20260401T120000Z\r\nDTEND:20260401T130000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
		html := "<html><body>Captive portal login</body></html>"
		body := validICS
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		defer srv.Close()

		cacheDir := t.TempDir()
		cal := testCalendar()
		cal.URL = srv.URL + "/cal.ics"
		ws := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
		we := time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC)
		if _, err := FetchCalendar(context.Background(), cal, nil, ws, we, cacheDir, srv.Client()); err != nil {
			t.Fatalf("initial fetch failed: %v", err)
		}
		body = html
		_, err := FetchCalendar(context.Background(), cal, nil, ws, we, cacheDir, srv.Client())
		var parseErr *syncutil.ParseError
		if !errors.As(err, &parseErr) {
			t.Fatalf("expected ParseError for HTML response, got %v", err)
		}
		cached, readErr := os.ReadFile(filepath.Join(cacheDir, "work.ics"))
		if readErr != nil || string(cached) != validICS {
			t.Fatalf("expected valid cache preserved, got err=%v body=%q", readErr, string(cached))
		}
	})

	t.Run("unclosed VALARM resets on END:VEVENT", func(t *testing.T) {
		raw := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"BEGIN:VEVENT",
			"UID:e1",
			"SUMMARY:First",
			"DTSTART:20260401T120000Z",
			"DTEND:20260401T130000Z",
			"BEGIN:VALARM",
			"ACTION:DISPLAY",
			"TRIGGER:-PT15M",
			"END:VEVENT",
			"BEGIN:VEVENT",
			"UID:e2",
			"SUMMARY:Second",
			"DTSTART:20260401T140000Z",
			"DTEND:20260401T150000Z",
			"END:VEVENT",
			"END:VCALENDAR",
		}, "\n")
		events, err := Parse([]byte(raw), testCalendar(), nil,
			time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC),
		)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if len(events) != 2 || events[1].Title != "Second" {
			t.Fatalf("expected second event parsed cleanly without leaked alarm state, got %+v", events)
		}
	})

	t.Run("all-day event across DST preserves calendar midnight", func(t *testing.T) {
		denver, err := time.LoadLocation("America/Denver")
		if err != nil {
			t.Fatalf("load America/Denver: %v", err)
		}
		raw := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"X-WR-TIMEZONE:America/Denver",
			"BEGIN:VEVENT",
			"UID:spring-allday",
			"SUMMARY:Spring Day",
			"DTSTART;VALUE=DATE:20260308",
			"DTEND;VALUE=DATE:20260309",
			"END:VEVENT",
			"BEGIN:VEVENT",
			"UID:fall-allday",
			"SUMMARY:Fall Day",
			"DTSTART;VALUE=DATE:20261101",
			"DTEND;VALUE=DATE:20261102",
			"END:VEVENT",
			"END:VCALENDAR",
		}, "\n")
		events, err := Parse([]byte(raw), testCalendar(), nil,
			time.Date(2026, 3, 1, 0, 0, 0, 0, denver),
			time.Date(2026, 11, 5, 0, 0, 0, 0, denver),
		)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if len(events) != 2 {
			t.Fatalf("expected 2 events, got %d", len(events))
		}
		if got := events[0].End.In(denver).Format("2006-01-02T15:04"); got != "2026-03-09T00:00" {
			t.Fatalf("spring forward all-day end shifted: %q", got)
		}
		if got := events[1].End.In(denver).Format("2006-01-02T15:04"); got != "2026-11-02T00:00" {
			t.Fatalf("fall back all-day end shifted: %q", got)
		}
	})

	t.Run("BYSETPOS positive and negative positions", func(t *testing.T) {
		raw := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"BEGIN:VEVENT",
			"UID:bysetpos-last-weekday",
			"SUMMARY:Month End",
			"DTSTART;TZID=UTC:20260130T150000",
			"DURATION:PT30M",
			"RRULE:FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1;COUNT=4",
			"END:VEVENT",
			"END:VCALENDAR",
		}, "\n")
		events, err := Parse([]byte(raw), testCalendar(), nil,
			time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
		)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		var got []string
		for _, ev := range events {
			got = append(got, ev.Start.UTC().Format("2006-01-02"))
		}
		want := []string{"2026-01-30", "2026-02-27", "2026-03-31", "2026-04-30"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("BYSETPOS=-1 mismatch: got %v want %v", got, want)
		}

		raw2 := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"BEGIN:VEVENT",
			"UID:bysetpos-first-last",
			"SUMMARY:Bookends",
			"DTSTART;TZID=UTC:20260101T090000",
			"DURATION:PT30M",
			"RRULE:FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=1,-1;COUNT=4",
			"END:VEVENT",
			"END:VCALENDAR",
		}, "\n")
		events2, err := Parse([]byte(raw2), testCalendar(), nil,
			time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
		)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		var got2 []string
		for _, ev := range events2 {
			got2 = append(got2, ev.Start.UTC().Format("2006-01-02"))
		}
		want2 := []string{"2026-01-01", "2026-01-30", "2026-02-02", "2026-02-27"}
		if !reflect.DeepEqual(got2, want2) {
			t.Fatalf("BYSETPOS=1,-1 mismatch: got %v want %v", got2, want2)
		}

		if _, err := parseRRule("FREQ=MONTHLY;BYSETPOS=0", time.UTC); err == nil {
			t.Fatal("expected BYSETPOS=0 rejected")
		}
	})

	t.Run("sanitizeFetchError preserves network class and redacts path and password", func(t *testing.T) {
		rawURL := "https://user:SECRET_PW@calendar.example.com/private/feed%20token.ics?key=QUERY_SECRET"
		parsed, err := url.Parse(rawURL)
		if err != nil {
			t.Fatal(err)
		}
		netErr := &url.Error{
			Op:  "Get",
			URL: rawURL,
			Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED},
		}
		sanitized := sanitizeFetchError("cal", netErr, rawURL, parsed)
		if kind, _ := syncutil.ClassifyError(sanitized); kind != "network" {
			t.Fatalf("expected network classification preserved, got %q", kind)
		}
		msg := redactMessage("failed on SECRET_PW path /private/feed token.ics query key=QUERY_SECRET", rawURL, parsed)
		for _, leak := range []string{"SECRET_PW", "feed token.ics", "QUERY_SECRET"} {
			if strings.Contains(msg, leak) {
				t.Fatalf("secret %q leaked in %q", leak, msg)
			}
		}
	})
}

func TestFetchCalendarCachedSkipsRewriteOnIdenticalPayload(t *testing.T) {
	icsBody := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:same-1",
		"SUMMARY:Unchanged Event",
		"DTSTART:20260401T120000Z",
		"DTEND:20260401T130000Z",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"same-v1"`)
		w.Header().Set("Last-Modified", "Wed, 01 Apr 2026 00:00:00 GMT")
		_, _ = w.Write([]byte(icsBody))
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	cal := testCalendar()
	cal.URL = srv.URL + "/same.ics"
	ws := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	we := time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC)

	if _, _, err := FetchCalendarCached(context.Background(), cal, nil, ws, we, cacheDir, srv.Client()); err != nil {
		t.Fatalf("initial fetch failed: %v", err)
	}

	past := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	paths := []string{
		filepath.Join(cacheDir, "work.ics"),
		filepath.Join(cacheDir, "work.meta.json"),
	}
	type stamp struct {
		path    string
		modTime time.Time
		ino     uint64
	}
	var before []stamp
	for _, p := range paths {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		before = append(before, stamp{path: p, modTime: info.ModTime(), ino: info.Sys().(*syscall.Stat_t).Ino})
	}

	if _, _, err := FetchCalendarCached(context.Background(), cal, nil, ws, we, cacheDir, srv.Client()); err != nil {
		t.Fatalf("second fetch failed: %v", err)
	}

	for _, b := range before {
		info, err := os.Stat(b.path)
		if err != nil {
			t.Fatal(err)
		}
		ino := info.Sys().(*syscall.Stat_t).Ino
		if !info.ModTime().Equal(b.modTime) || ino != b.ino {
			t.Fatalf("file %s rewritten on identical payload: before=(%v,%d) after=(%v,%d)",
				b.path, b.modTime, b.ino, info.ModTime(), ino)
		}
	}
}

func TestUnfoldLinesAndUnescapeFastPath(t *testing.T) {
	input := "BEGIN:VCALENDAR\r\nSUMMARY:Part 1\r\n Part 2\r\tPart 3\r\n\r\nDESCRIPTION:Line\n \n  cont\rEND:VCALENDAR\r"
	got := unfoldLines(input)
	want := []string{
		"BEGIN:VCALENDAR",
		"SUMMARY:Part 1Part 2Part 3",
		"DESCRIPTION:Line cont",
		"END:VCALENDAR",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unfoldLines:\ngot:  %#v\nwant: %#v", got, want)
	}

	plain := "Plain summary without escapes"
	if out := unescapeText(plain); out != plain {
		t.Fatalf("unescapeText plain = %q, want %q", out, plain)
	}
	if out := unescapeText(`A\, B\; C\nD\\E`); out != "A, B; C\nD\\E" {
		t.Fatalf("unescapeText escaped = %q", out)
	}
}
