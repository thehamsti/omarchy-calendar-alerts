package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/alerts"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/apple"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/config"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/google"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

func TestEndToEndCLIWithLocalICSAndSmartRouting(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	stateDir := filepath.Join(tmp, "state")
	icsPath := filepath.Join(tmp, "work.ics")

	t.Setenv("OMARCHY_CALENDAR_CONFIG", cfgPath)
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", stateDir)

	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(8 * time.Minute)
	end := start.Add(30 * time.Minute)

	icsContent := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:work-standup-1\r\n" +
		"DTSTART:" + start.Format("20060102T150405Z") + "\r\n" +
		"DTEND:" + end.Format("20060102T150405Z") + "\r\n" +
		"SUMMARY:Engineering Standup\r\n" +
		"X-GOOGLE-CONFERENCE:https://meet.google.com/abc-defg-hij?authuser=0\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"

	if err := os.WriteFile(icsPath, []byte(icsContent), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run([]string{
		"add-ics",
		"--name", "Acme Work",
		"--account", "alex.rivera@company.com",
		"--file", icsPath,
		"--color", "#34A853",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("add-ics failed (%d): %s", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"sync", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("sync failed (%d): %s", code, errOut.String())
	}

	var snap model.Snapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v\n%s", err, out.String())
	}
	if !snap.HasCalendars || len(snap.Events) != 1 {
		t.Fatalf("expected 1 event, got hasCalendars=%v len=%d", snap.HasCalendars, len(snap.Events))
	}

	ev := snap.Events[0]
	if ev.AccountEmail != "alex.rivera@company.com" {
		t.Fatalf("accountEmail = %q", ev.AccountEmail)
	}
	if ev.Meeting == nil || ev.Meeting.Provider != "google-meet" {
		t.Fatalf("expected google-meet link, got %+v", ev.Meeting)
	}
	if ev.Route == nil {
		t.Fatalf("expected resolved route")
	}
	wantURL := "https://meet.google.com/abc-defg-hij?authuser=alex.rivera%40company.com"
	if ev.Route.FinalURL != wantURL {
		t.Fatalf("finalUrl = %q, want %q", ev.Route.FinalURL, wantURL)
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"join", ev.ID, "--dry-run", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("join --dry-run failed (%d): %s", code, errOut.String())
	}
	var plan model.RoutePlan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("unmarshal route plan: %v", err)
	}
	if plan.FinalURL != wantURL {
		t.Fatalf("join finalUrl = %q, want %q", plan.FinalURL, wantURL)
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"snooze", ev.ID, "--minutes", "5"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("snooze (positional first) failed (%d): %s", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"snooze", "--minutes", "10", ev.ID}, &out, &errOut)
	if code != 0 {
		t.Fatalf("snooze (flag first) failed (%d): %s", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"open", "https://meet.google.com/xyz-abcd-efg", "--account", "alex.rivera@company.com", "--dry-run", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("open --dry-run failed (%d): %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "authuser=alex.rivera%40company.com") {
		t.Fatalf("expected authuser rewrite in open output: %s", out.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"test-alert", "--account", "alex.rivera@company.com", "--dry-run"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("test-alert --dry-run failed (%d): %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Join Meet") || !strings.Contains(out.String(), "omarchy-notification-send") {
		t.Fatalf("unexpected test-alert dry-run output: %s", out.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"set-enabled", "acme-work", "false"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("set-enabled false failed (%d): %s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"sync", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("sync after disable failed (%d): %s", code, errOut.String())
	}
	var disabledSnap model.Snapshot
	if err := json.Unmarshal(out.Bytes(), &disabledSnap); err != nil {
		t.Fatalf("unmarshal disabled snapshot: %v", err)
	}
	if len(disabledSnap.Events) != 0 {
		t.Fatalf("expected 0 events when calendar disabled, got %d", len(disabledSnap.Events))
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"set-enabled", "acme-work", "true"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("set-enabled true failed (%d): %s", code, errOut.String())
	}
}

func TestEndToEndMultiCalendarGoogleAppleAndICS(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	stateDir := filepath.Join(tmp, "state")
	icsPath := filepath.Join(tmp, "personal.ics")
	credsPath := filepath.Join(tmp, "google-oauth.json")

	t.Setenv("OMARCHY_CALENDAR_CONFIG", cfgPath)
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", stateDir)
	t.Setenv(apple.EnvPassword, "xxxx-yyyy-zzzz-1234")

	now := time.Now().UTC().Truncate(time.Minute)
	gPrimaryStart := now.Add(10 * time.Minute)
	gPrimaryEnd := gPrimaryStart.Add(30 * time.Minute)
	gTeamStart := now.Add(20 * time.Minute)
	gTeamEnd := gTeamStart.Add(30 * time.Minute)
	appleStart := now.Add(30 * time.Minute)
	appleEnd := appleStart.Add(45 * time.Minute)
	icsStart := now.Add(40 * time.Minute)
	icsEnd := icsStart.Add(30 * time.Minute)

	const workEmail = "alex.rivera@company.com"
	const appleID = "me@icloud.com"
	const icsEmail = "personal@gmail.com"
	const secondaryCalID = "team@group.calendar.google.com"

	gServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-access-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/users/me/calendarList":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":              workEmail,
						"summary":         "Work Primary",
						"backgroundColor": "#4285F4",
						"primary":         true,
						"selected":        true,
						"accessRole":      "owner",
					},
					{
						"id":              secondaryCalID,
						"summary":         "Engineering",
						"backgroundColor": "#34A853",
						"primary":         false,
						"selected":        true,
						"accessRole":      "reader",
					},
					{
						"id":              "hidden@group.calendar.google.com",
						"summary":         "Hidden",
						"backgroundColor": "#999999",
						"primary":         false,
						"selected":        false,
						"accessRole":      "reader",
					},
					{
						"id":              "en.usa#holiday@group.v.calendar.google.com",
						"summary":         "Holidays in United States",
						"backgroundColor": "#0B8043",
						"primary":         false,
						"selected":        true,
						"accessRole":      "reader",
					},
				},
			})
		case "/calendars/" + workEmail + "/events":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":          "g-primary-1",
						"iCalUID":     "g-primary-1@google.com",
						"status":      "confirmed",
						"summary":     "Work 1:1",
						"hangoutLink": "https://meet.google.com/wrk-oneo-one",
						"start":       map[string]string{"dateTime": gPrimaryStart.Format(time.RFC3339)},
						"end":         map[string]string{"dateTime": gPrimaryEnd.Format(time.RFC3339)},
					},
				},
			})
		case "/calendars/" + secondaryCalID + "/events":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":          "g-team-1",
						"iCalUID":     "g-team-1@google.com",
						"status":      "confirmed",
						"summary":     "Team Architecture Review",
						"hangoutLink": "https://meet.google.com/eng-arch-rev",
						"start":       map[string]string{"dateTime": gTeamStart.Format(time.RFC3339)},
						"end":         map[string]string{"dateTime": gTeamEnd.Format(time.RFC3339)},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer gServer.Close()

	origBaseURL := google.BaseURL
	google.BaseURL = gServer.URL
	t.Cleanup(func() { google.BaseURL = origBaseURL })

	appleICS := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:apple-evt-1\r\n" +
		"DTSTART:" + appleStart.Format("20060102T150405Z") + "\r\n" +
		"DTEND:" + appleEnd.Format("20060102T150405Z") + "\r\n" +
		"SUMMARY:Cross-Calendar Design Sync\r\n" +
		"LOCATION:https://meet.google.com/app-meet-xyz?authuser=0\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"

	aServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != appleID || pass != "xxxx-yyyy-zzzz-1234" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		switch r.URL.Path {
		case "/":
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
				`<d:multistatus xmlns:d="DAV:"><d:response><d:href>/</d:href><d:propstat><d:prop>`+
				`<d:current-user-principal><d:href>/principals/123/</d:href></d:current-user-principal>`+
				`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		case "/principals/123/":
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
				`<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/principals/123/</d:href><d:propstat><d:prop>`+
				`<c:calendar-home-set><d:href>/calendars/123/</d:href></c:calendar-home-set>`+
				`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		case "/calendars/123/":
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
				`<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/">`+
				`<d:response><d:href>/calendars/123/icloud-work/</d:href><d:propstat><d:prop>`+
				`<d:resourcetype><d:collection/><c:calendar/></d:resourcetype>`+
				`<d:displayname>iCloud Work</d:displayname>`+
				`<c:supported-calendar-component-set><c:comp name="VEVENT"/></c:supported-calendar-component-set>`+
				`<a:calendar-color>#FF9500FF</a:calendar-color>`+
				`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		case "/calendars/123/icloud-work/":
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
				`<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">`+
				`<d:response><d:href>/calendars/123/icloud-work/evt1.ics</d:href><d:propstat><d:prop>`+
				`<c:calendar-data>`+appleICS+`</c:calendar-data>`+
				`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer aServer.Close()

	credsJSON := `{"installed":{"client_id":"test-client","client_secret":"test-secret"}}`
	if err := os.WriteFile(credsPath, []byte(credsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := google.SaveToken(stateDir, &google.Token{
		AccessToken:  "test-access-token",
		RefreshToken: "test-refresh-token",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(1 * time.Hour),
		AccountEmail: workEmail,
	}); err != nil {
		t.Fatal(err)
	}

	icsContent := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:ics-personal-1\r\n" +
		"DTSTART:" + icsStart.Format("20060102T150405Z") + "\r\n" +
		"DTEND:" + icsEnd.Format("20060102T150405Z") + "\r\n" +
		"SUMMARY:Personal Catch-Up\r\n" +
		"DESCRIPTION:https://meet.google.com/prs-cath-upp\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	if err := os.WriteFile(icsPath, []byte(icsContent), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer

	code := run([]string{"apple-auth", "--account", appleID, "--password", "leak"}, &out, &errOut)
	if code == 0 {
		t.Fatalf("expected --password flag to be rejected")
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{
		"apple-auth",
		"--account", appleID,
		"--caldav-url", aServer.URL,
		"--meeting-account", workEmail,
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("apple-auth failed (%d): %s", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"apple-calendars", "--account", appleID, "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("apple-calendars failed (%d): %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "iCloud Work") {
		t.Fatalf("expected iCloud Work in apple-calendars output: %s", out.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{
		"google-calendars",
		"--account", workEmail,
		"--credentials", credsPath,
		"--json",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("google-calendars failed (%d): %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Engineering") {
		t.Fatalf("expected Engineering in google-calendars output: %s", out.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{
		"add-google",
		"--account", workEmail,
		"--credentials", credsPath,
		"--all-selected",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("add-google --all-selected failed (%d): %s", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{
		"add-ics",
		"--name", "Personal ICS",
		"--account", icsEmail,
		"--file", icsPath,
		"--color", "#9C27B0",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("add-ics failed (%d): %s", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"list"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("list failed (%d): %s", code, errOut.String())
	}
	listOut := out.String()
	if !strings.Contains(listOut, "apple") || !strings.Contains(listOut, "google") || !strings.Contains(listOut, "ics") {
		t.Fatalf("expected apple, google, and ics in list output: %s", listOut)
	}
	if !strings.Contains(listOut, appleID+" -> "+workEmail) {
		t.Fatalf("expected meeting account arrow in list output: %s", listOut)
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"sync", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("sync failed (%d): %s", code, errOut.String())
	}

	var snap model.Snapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v\n%s", err, out.String())
	}
	if len(snap.Calendars) != 4 {
		t.Fatalf("expected 4 calendars (1 apple, 2 google, 1 ics), got %d: %+v", len(snap.Calendars), snap.Calendars)
	}
	if len(snap.Events) != 4 {
		t.Fatalf("expected 4 events, got %d (warnings=%v): %+v", len(snap.Events), snap.Warnings, snap.Events)
	}

	byTitle := make(map[string]model.Event, len(snap.Events))
	for _, ev := range snap.Events {
		byTitle[ev.Title] = ev
	}

	wantWorkAuth := "authuser=" + url.QueryEscape(workEmail)
	wantICSAuth := "authuser=" + url.QueryEscape(icsEmail)

	checks := []struct {
		title       string
		wantKind    string
		wantAccount string
		wantAuth    string
	}{
		{"Work 1:1", "google", workEmail, wantWorkAuth},
		{"Team Architecture Review", "google", workEmail, wantWorkAuth},
		{"Cross-Calendar Design Sync", "apple", workEmail, wantWorkAuth},
		{"Personal Catch-Up", "ics", icsEmail, wantICSAuth},
	}

	for _, tc := range checks {
		ev, ok := byTitle[tc.title]
		if !ok {
			t.Fatalf("missing event %q in snapshot", tc.title)
		}
		if ev.CalendarKind != tc.wantKind {
			t.Fatalf("%q calendarKind = %q, want %q", tc.title, ev.CalendarKind, tc.wantKind)
		}
		if ev.AccountEmail != tc.wantAccount {
			t.Fatalf("%q accountEmail = %q, want %q", tc.title, ev.AccountEmail, tc.wantAccount)
		}
		if ev.Route == nil || !strings.Contains(ev.Route.FinalURL, tc.wantAuth) {
			t.Fatalf("%q expected %q in finalUrl, got %+v", tc.title, tc.wantAuth, ev.Route)
		}
	}

	appleEv := byTitle["Cross-Calendar Design Sync"]
	out.Reset()
	errOut.Reset()
	code = run([]string{"join", appleEv.ID, "--dry-run", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("join apple event failed (%d): %s", code, errOut.String())
	}
	var joinPlan model.RoutePlan
	if err := json.Unmarshal(out.Bytes(), &joinPlan); err != nil {
		t.Fatalf("unmarshal join plan: %v", err)
	}
	if !strings.Contains(joinPlan.FinalURL, wantWorkAuth) {
		t.Fatalf("apple join finalUrl = %q, want %q", joinPlan.FinalURL, wantWorkAuth)
	}
}

func TestSyncETagCacheBackoffForceAndHealth(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	stateDir := filepath.Join(tmp, "state")
	credsPath := filepath.Join(tmp, "google-oauth.json")

	t.Setenv("OMARCHY_CALENDAR_CONFIG", cfgPath)
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", stateDir)

	const workEmail = "alice@example.com"
	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(15 * time.Minute)
	end := start.Add(30 * time.Minute)

	var (
		mode       string
		requests   int
		lastIfNone string
	)

	gServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		lastIfNone = r.Header.Get("If-None-Match")
		switch mode {
		case "etag":
			if lastIfNone == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"v1"`)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":          "g-etag-1",
						"iCalUID":     "g-etag-1@google.com",
						"status":      "confirmed",
						"summary":     "ETag Sync Meeting",
						"hangoutLink": "https://meet.google.com/eta-gsyn-cmt",
						"start":       map[string]string{"dateTime": start.Format(time.RFC3339)},
						"end":         map[string]string{"dateTime": end.Format(time.RFC3339)},
					},
				},
			})
		case "429":
			w.Header().Set("Retry-After", "300")
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
		case "401":
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
		default:
			http.Error(w, "unexpected mode", http.StatusInternalServerError)
		}
	}))
	defer gServer.Close()

	origBaseURL := google.BaseURL
	google.BaseURL = gServer.URL
	t.Cleanup(func() { google.BaseURL = origBaseURL })

	credsJSON := `{"installed":{"client_id":"test-client","client_secret":"test-secret"}}`
	if err := os.WriteFile(credsPath, []byte(credsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := google.SaveToken(stateDir, &google.Token{
		AccessToken:  "test-access-token",
		RefreshToken: "test-refresh-token",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(1 * time.Hour),
		AccountEmail: workEmail,
	}); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run([]string{
		"add-google",
		"--id", "work-primary",
		"--name", "Work Primary",
		"--account", workEmail,
		"--calendar-id", "primary",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("add-google failed (%d): %s", code, errOut.String())
	}

	runSync := func(extra ...string) model.Snapshot {
		t.Helper()
		out.Reset()
		errOut.Reset()
		args := append([]string{"sync", "--json"}, extra...)
		if rc := run(args, &out, &errOut); rc != 0 {
			t.Fatalf("sync %v failed (%d): %s", extra, rc, errOut.String())
		}
		var snap model.Snapshot
		if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
			t.Fatalf("unmarshal snapshot: %v\n%s", err, out.String())
		}
		return snap
	}

	mode = "etag"
	snap1 := runSync()
	if requests != 1 {
		t.Fatalf("expected 1 HTTP request on initial sync, got %d", requests)
	}
	if len(snap1.Events) != 1 || snap1.Calendars[0].CacheHit {
		t.Fatalf("unexpected initial snapshot: events=%d cal=%+v", len(snap1.Events), snap1.Calendars[0])
	}
	if snap1.HealthState != "ok" {
		t.Fatalf("healthState = %q, want ok", snap1.HealthState)
	}

	snap2 := runSync("--force")
	if requests != 2 {
		t.Fatalf("expected 2 HTTP requests after --force sync, got %d", requests)
	}
	if lastIfNone != `"v1"` {
		t.Fatalf("If-None-Match = %q, want %q", lastIfNone, `"v1"`)
	}
	if !snap2.Calendars[0].CacheHit {
		t.Fatalf("expected cacheHit=true on 304 Not Modified, got %+v", snap2.Calendars[0])
	}
	if len(snap2.Events) != 1 || snap2.Events[0].Title != "ETag Sync Meeting" {
		t.Fatalf("expected cached event preserved on 304, got %+v", snap2.Events)
	}

	mode = "429"
	snap3 := runSync("--force")
	if requests != 3 {
		t.Fatalf("expected 3 HTTP requests after 429 --force sync, got %d", requests)
	}
	cal3 := snap3.Calendars[0]
	if cal3.ErrorKind != "rate_limited" {
		t.Fatalf("errorKind = %q, want rate_limited", cal3.ErrorKind)
	}
	if !cal3.UsingCache {
		t.Fatalf("expected usingCache=true on 429 with cached events, got %+v", cal3)
	}
	if cal3.BackoffUntil == "" {
		t.Fatalf("expected non-empty backoffUntil on 429, got %+v", cal3)
	}
	if len(snap3.Events) != 1 {
		t.Fatalf("expected 1 cached event on 429, got %d", len(snap3.Events))
	}

	snap4 := runSync()
	if requests != 3 {
		t.Fatalf("expected 0 new HTTP requests during backoff (total 3), got %d", requests)
	}
	cal4 := snap4.Calendars[0]
	if !cal4.UsingCache || !cal4.CacheHit || cal4.BackoffUntil == "" || cal4.ErrorKind != "rate_limited" {
		t.Fatalf("unexpected backoff snapshot calendar status: %+v", cal4)
	}
	if len(snap4.Events) != 1 {
		t.Fatalf("expected 1 cached event during backoff, got %d", len(snap4.Events))
	}

	mode = "401"
	snap5 := runSync("--force")
	if requests != 4 {
		t.Fatalf("expected --force to bypass backoff (total 4 requests), got %d", requests)
	}
	if snap5.HealthState != "auth_required" {
		t.Fatalf("healthState = %q, want auth_required", snap5.HealthState)
	}
	if snap5.Calendars[0].ErrorKind != "auth_expired" {
		t.Fatalf("errorKind = %q, want auth_expired", snap5.Calendars[0].ErrorKind)
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"health", "--json"}, &out, &errOut); rc != 0 {
		t.Fatalf("health --json failed (%d): %s", rc, errOut.String())
	}
	var report struct {
		HealthState string                 `json:"healthState"`
		Calendars   []model.CalendarStatus `json:"calendars"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal health report: %v\n%s", err, out.String())
	}
	if report.HealthState != "auth_required" {
		t.Fatalf("health report healthState = %q, want auth_required", report.HealthState)
	}
	if len(report.Calendars) != 1 || report.Calendars[0].ErrorKind != "auth_expired" {
		t.Fatalf("unexpected health report calendars: %+v", report.Calendars)
	}
}

func TestSnoozeSucceedsWhileSlowSyncInFlightAndHealthClearNotOverwritten(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	stateDir := filepath.Join(tmp, "state")

	t.Setenv("OMARCHY_CALENDAR_CONFIG", cfgPath)
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", stateDir)

	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(10 * time.Minute)
	end := start.Add(30 * time.Minute)

	fetchStarted := make(chan struct{})
	releaseFetch := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(fetchStarted)
		<-releaseFetch
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Calendars = []model.CalendarSource{
		{
			ID:           "slow-ics",
			Name:         "Slow ICS",
			Kind:         "ics",
			AccountEmail: "alice@example.com",
			URL:          srv.URL + "/feed.ics",
			Enabled:      true,
		},
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	st := &alerts.State{
		Fired:     make(map[string]time.Time),
		Snoozed:   make(map[string]time.Time),
		Dismissed: make(map[string]time.Time),
		CalendarHealth: map[string]*alerts.CalendarHealthState{
			"slow-ics": {
				ConsecutiveFailures: 1,
				LastErrorKind:       "auth_expired",
				LastError:           "old failure",
			},
		},
		LastSnapshot: &model.Snapshot{
			GeneratedAt: now,
			Events: []model.Event{
				{
					ID:           "evt-slow",
					CalendarID:   "slow-ics",
					CalendarName: "Slow ICS",
					Title:        "Cached Meeting",
					Start:        start,
					End:          end,
				},
			},
		},
	}
	if err := alerts.SaveState(stateDir, st); err != nil {
		t.Fatal(err)
	}

	syncDone := make(chan int, 1)
	go func() {
		var out, errOut bytes.Buffer
		syncDone <- run([]string{"sync", "--force", "--json"}, &out, &errOut)
	}()

	<-fetchStarted

	snoozeStart := time.Now()
	var out, errOut bytes.Buffer
	if rc := run([]string{"snooze", "--minutes", "5", "evt-slow"}, &out, &errOut); rc != 0 {
		close(releaseFetch)
		t.Fatalf("snooze during slow sync failed (%d): %s", rc, errOut.String())
	}
	if elapsed := time.Since(snoozeStart); elapsed > time.Second {
		close(releaseFetch)
		t.Fatalf("snooze blocked on slow sync for %s", elapsed)
	}

	if err := clearCalendarHealthIDs(stateDir, "slow-ics"); err != nil {
		close(releaseFetch)
		t.Fatalf("clearCalendarHealthIDs during slow sync failed: %v", err)
	}

	close(releaseFetch)
	if rc := <-syncDone; rc != 0 {
		t.Fatalf("slow sync failed with exit code %d", rc)
	}

	after, err := alerts.LoadState(stateDir)
	if err != nil {
		t.Fatalf("LoadState after sync: %v", err)
	}
	if _, ok := after.Snoozed["evt-slow"]; !ok {
		t.Fatalf("expected snooze for evt-slow preserved after sync, got %+v", after.Snoozed)
	}
	if h := after.CalendarHealth["slow-ics"]; h != nil && h.LastErrorKind != "" {
		t.Fatalf("expected concurrent health clear not overwritten by stale sync error, got %+v", h)
	}
}

func TestReauthPreservesDisabledAndCustomOverrides(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	stateDir := filepath.Join(tmp, "state")

	t.Setenv("OMARCHY_CALENDAR_CONFIG", cfgPath)
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", stateDir)
	t.Setenv(apple.EnvPassword, "xxxx-yyyy-zzzz-1234")

	const appleID = "me@icloud.com"
	aServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		switch r.URL.Path {
		case "/":
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
				`<d:multistatus xmlns:d="DAV:"><d:response><d:href>/</d:href><d:propstat><d:prop>`+
				`<d:current-user-principal><d:href>/principals/123/</d:href></d:current-user-principal>`+
				`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		case "/principals/123/":
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
				`<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/principals/123/</d:href><d:propstat><d:prop>`+
				`<c:calendar-home-set><d:href>/calendars/123/</d:href></c:calendar-home-set>`+
				`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		case "/calendars/123/":
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
				`<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/">`+
				`<d:response><d:href>/calendars/123/icloud-home/</d:href><d:propstat><d:prop>`+
				`<d:resourcetype><d:collection/><c:calendar/></d:resourcetype>`+
				`<d:displayname>Home</d:displayname>`+
				`<c:supported-calendar-component-set><c:comp name="VEVENT"/></c:supported-calendar-component-set>`+
				`<a:calendar-color>#FF9500FF</a:calendar-color>`+
				`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer aServer.Close()

	var out, errOut bytes.Buffer
	if rc := run([]string{"apple-auth", "--account", appleID, "--caldav-url", aServer.URL, "--calendar", "DoesNotExist"}, &out, &errOut); rc == 0 {
		t.Fatalf("expected apple-auth with unknown --calendar to fail")
	}
	if _, err := os.Stat(apple.CredentialsPath(stateDir, appleID)); err == nil {
		t.Fatalf("expected apple credentials file NOT saved when --calendar validation fails")
	}

	includeAllDay := true
	ignoreDeclined := false
	cfg := config.DefaultConfig()
	cfg.Calendars = []model.CalendarSource{
		{
			ID:                  "apple-home",
			Name:                "My Custom Home",
			Kind:                "apple",
			AccountEmail:        appleID,
			MeetingAccountEmail: "work@example.com",
			CalDAVURL:           aServer.URL,
			CalendarHref:        aServer.URL + "/calendars/123/icloud-home/",
			Color:               "#112233",
			Enabled:             false,
			Browser:             "chromium",
			BrowserProfile:      "Profile 3",
			AlertMinutes:        []int{15, 3},
			IncludeAllDay:       &includeAllDay,
			IgnoreDeclined:      &ignoreDeclined,
			SelfEmails:          []string{"alias@icloud.com"},
		},
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"apple-auth", "--account", appleID, "--caldav-url", aServer.URL}, &out, &errOut); rc != 0 {
		t.Fatalf("apple-auth re-auth failed (%d): %s", rc, errOut.String())
	}

	updated, _, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Calendars) != 1 {
		t.Fatalf("expected 1 calendar, got %d", len(updated.Calendars))
	}
	got := updated.Calendars[0]
	if got.Enabled {
		t.Fatal("expected disabled calendar to remain disabled on re-auth")
	}
	if got.Name != "My Custom Home" || got.Color != "#112233" {
		t.Fatalf("expected custom name/color preserved, got name=%q color=%q", got.Name, got.Color)
	}
	if got.Browser != "chromium" || got.BrowserProfile != "Profile 3" {
		t.Fatalf("expected browser/profile preserved, got %q / %q", got.Browser, got.BrowserProfile)
	}
	if !slices.Equal(got.AlertMinutes, []int{15, 3}) {
		t.Fatalf("expected alertMinutes preserved, got %v", got.AlertMinutes)
	}
	if got.IncludeAllDay == nil || !*got.IncludeAllDay {
		t.Fatalf("expected includeAllDay=true preserved, got %v", got.IncludeAllDay)
	}
	if got.IgnoreDeclined == nil || *got.IgnoreDeclined {
		t.Fatalf("expected ignoreDeclined=false preserved, got %v", got.IgnoreDeclined)
	}
	if !slices.Equal(got.SelfEmails, []string{"alias@icloud.com"}) {
		t.Fatalf("expected selfEmails preserved, got %v", got.SelfEmails)
	}
	if got.MeetingAccountEmail != "work@example.com" {
		t.Fatalf("expected meetingAccountEmail preserved, got %q", got.MeetingAccountEmail)
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"add-apple", "--account", appleID, "--calendar", "Home", "--name", "Renamed Home", "--color", "#445566"}, &out, &errOut); rc != 0 {
		t.Fatalf("add-apple explicit name/color failed (%d): %s", rc, errOut.String())
	}
	updated, _, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	got = updated.Calendars[0]
	if got.Enabled {
		t.Fatal("expected disabled calendar to remain disabled on add-apple")
	}
	if got.Name != "Renamed Home" || got.Color != "#445566" {
		t.Fatalf("expected explicit name/color applied, got name=%q color=%q", got.Name, got.Color)
	}
}

func TestReorderFlagsWithDashPositionalAndInvalidIDs(t *testing.T) {
	got := reorderFlags([]string{"--minutes", "5", "--", "-event-123"}, map[string]bool{"minutes": true})
	want := []string{"--minutes", "5", "--", "-event-123"}
	if !slices.Equal(got, want) {
		t.Fatalf("reorderFlags got %#v, want %#v", got, want)
	}

	gotDash := reorderFlags([]string{"--minutes", "5", "-"}, map[string]bool{"minutes": true})
	wantDash := []string{"--minutes", "5", "--", "-"}
	if !slices.Equal(gotDash, wantDash) {
		t.Fatalf("reorderFlags single dash got %#v, want %#v", gotDash, wantDash)
	}

	tmp := t.TempDir()
	t.Setenv("OMARCHY_CALENDAR_CONFIG", filepath.Join(tmp, "config.json"))
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", filepath.Join(tmp, "state"))

	var out, errOut bytes.Buffer
	if rc := run([]string{"add-ics", "--id=-bad", "--name", "Bad", "--url", "https://example.com/a.ics"}, &out, &errOut); rc == 0 {
		t.Fatalf("expected add-ics to reject leading '-' in --id")
	}
	out.Reset()
	errOut.Reset()
	if rc := run([]string{"add-google", "--id=-bad", "--account", "a@example.com"}, &out, &errOut); rc == 0 {
		t.Fatalf("expected add-google to reject leading '-' in --id")
	}
}

func TestRemoveAndICSUpdateClearHealthAndExpiredBackoffHidden(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	stateDir := filepath.Join(tmp, "state")

	t.Setenv("OMARCHY_CALENDAR_CONFIG", cfgPath)
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", stateDir)

	icsA := filepath.Join(tmp, "a.ics")
	icsB := filepath.Join(tmp, "b.ics")
	emptyICS := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nEND:VCALENDAR\r\n"
	if err := os.WriteFile(icsA, []byte(emptyICS), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(icsB, []byte(emptyICS), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if rc := run([]string{"add-ics", "--id", "cal-a", "--name", "Calendar A", "--file", icsA}, &out, &errOut); rc != 0 {
		t.Fatalf("add-ics failed: %s", errOut.String())
	}

	past := time.Now().Add(-10 * time.Minute)
	st := &alerts.State{
		Fired:     make(map[string]time.Time),
		Snoozed:   make(map[string]time.Time),
		Dismissed: make(map[string]time.Time),
		CalendarHealth: map[string]*alerts.CalendarHealthState{
			"cal-a": {
				ConsecutiveFailures: 2,
				LastErrorKind:       "network",
				LastError:           "timeout",
				BackoffUntil:        past,
			},
		},
		LastSnapshot: &model.Snapshot{
			GeneratedAt: past,
			HealthState: "degraded",
			Calendars: []model.CalendarStatus{
				{ID: "cal-a", Name: "Calendar A", Kind: "ics", Enabled: true, ErrorKind: "network", Error: "timeout", BackoffUntil: past.Format(time.RFC3339)},
			},
		},
	}
	if err := alerts.SaveState(stateDir, st); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"health", "--json"}, &out, &errOut); rc != 0 {
		t.Fatalf("health --json failed: %s", errOut.String())
	}
	var report struct {
		Calendars []model.CalendarStatus `json:"calendars"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Calendars[0].BackoffUntil != "" {
		t.Fatalf("expected expired backoff hidden in health, got %q", report.Calendars[0].BackoffUntil)
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"status", "--json"}, &out, &errOut); rc != 0 {
		t.Fatalf("status --json failed: %s", errOut.String())
	}
	var statusSnap model.Snapshot
	if err := json.Unmarshal(out.Bytes(), &statusSnap); err != nil {
		t.Fatal(err)
	}
	if statusSnap.Calendars[0].BackoffUntil != "" {
		t.Fatalf("expected expired backoff hidden in status, got %q", statusSnap.Calendars[0].BackoffUntil)
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"add-ics", "--id", "cal-a", "--name", "Calendar A", "--file", icsB}, &out, &errOut); rc != 0 {
		t.Fatalf("add-ics update failed: %s", errOut.String())
	}
	reloaded, err := alerts.LoadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.CalendarHealth["cal-a"]; ok {
		t.Fatalf("expected CalendarHealth cleared when ICS FilePath changed")
	}

	st.CalendarHealth["cal-a"] = &alerts.CalendarHealthState{ConsecutiveFailures: 1, LastErrorKind: "network", LastError: "boom"}
	if err := alerts.SaveState(stateDir, st); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if rc := run([]string{"remove", "Calendar A"}, &out, &errOut); rc != 0 {
		t.Fatalf("remove by name failed: %s", errOut.String())
	}
	reloaded, err = alerts.LoadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.CalendarHealth["cal-a"]; ok {
		t.Fatalf("expected CalendarHealth cleared when calendar removed by name")
	}
}

func TestSyncCompactStripsDescriptionAndPrunesCache(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	stateDir := filepath.Join(tmp, "state")
	icsPath := filepath.Join(tmp, "meet-in-desc.ics")

	t.Setenv("OMARCHY_CALENDAR_CONFIG", cfgPath)
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", stateDir)

	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(12 * time.Minute)
	end := start.Add(30 * time.Minute)

	icsContent := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:desc-meet-1\r\n" +
		"DTSTART:" + start.Format("20060102T150405Z") + "\r\n" +
		"DTEND:" + end.Format("20060102T150405Z") + "\r\n" +
		"SUMMARY:Description Link Sync\r\n" +
		"DESCRIPTION:Join here https://meet.google.com/dsc-meet-lnk and lots of agenda notes\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	if err := os.WriteFile(icsPath, []byte(icsContent), 0o600); err != nil {
		t.Fatal(err)
	}

	icsCacheDir := filepath.Join(stateDir, "ics-cache")
	if err := os.MkdirAll(icsCacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(icsCacheDir, "old.json")
	freshFile := filepath.Join(icsCacheDir, "fresh.json")
	subDir := filepath.Join(icsCacheDir, "nested-dir")
	if err := os.WriteFile(oldFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(oldFile, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(subDir, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if rc := run([]string{"add-ics", "--name", "Work", "--account", "me@example.com", "--file", icsPath}, &out, &errOut); rc != 0 {
		t.Fatalf("add-ics failed: %s", errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"sync", "--json", "--compact"}, &out, &errOut); rc != 0 {
		t.Fatalf("sync --json --compact failed: %s", errOut.String())
	}

	trimmed := strings.TrimSuffix(out.String(), "\n")
	if strings.Contains(trimmed, "\n") {
		t.Fatalf("expected single-line compact JSON from sync, got:\n%s", out.String())
	}

	var snap model.Snapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal compact sync snapshot: %v", err)
	}
	if len(snap.Events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(snap.Events))
	}
	ev := snap.Events[0]
	if ev.Meeting == nil || ev.Meeting.URL != "https://meet.google.com/dsc-meet-lnk" {
		t.Fatalf("expected meeting link extracted from description, got %+v", ev.Meeting)
	}
	if ev.Description != "" {
		t.Fatalf("expected Description cleared in snapshot, got %q", ev.Description)
	}

	st, err := alerts.LoadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.LastSnapshot == nil || len(st.LastSnapshot.Events) != 1 || st.LastSnapshot.Events[0].Description != "" {
		t.Fatalf("expected Description cleared in state.json LastSnapshot, got %+v", st.LastSnapshot)
	}

	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("expected >7d cache file removed, stat err = %v", err)
	}
	if _, err := os.Stat(freshFile); err != nil {
		t.Fatalf("expected fresh cache file kept, stat err = %v", err)
	}
	if _, err := os.Stat(subDir); err != nil {
		t.Fatalf("expected subdirectory untouched by pruneOldCacheFiles, stat err = %v", err)
	}

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"status", "--json", "--compact"}, &out, &errOut); rc != 0 {
		t.Fatalf("status --json --compact failed: %s", errOut.String())
	}
	statusTrimmed := strings.TrimSuffix(out.String(), "\n")
	if strings.Contains(statusTrimmed, "\n") {
		t.Fatalf("expected single-line compact JSON from status, got:\n%s", out.String())
	}
}

func TestSyncAllCooldownSkipsStateWriteAndCheckAlertsSkipsBrowserDiscovery(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	stateDir := filepath.Join(tmp, "state")
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(binDir, "browser-called")
	if err := os.WriteFile(filepath.Join(binDir, "omarchy-cmd-default-browser"), []byte("#!/bin/sh\necho x > "+sentinel+"\necho google-chrome.desktop\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("OMARCHY_CALENDAR_CONFIG", cfgPath)
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", stateDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "empty-xdg"))
	t.Setenv("PATH", binDir)

	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = io.WriteString(w, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nEND:VCALENDAR\r\n")
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.SyncIntervalSeconds = 120
	cfg.Calendars = []model.CalendarSource{
		{ID: "remote-ics", Name: "Remote", Kind: "ics", URL: srv.URL + "/cal.ics", Enabled: true},
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if rc := run([]string{"sync", "--json"}, &out, &errOut); rc != 0 {
		t.Fatalf("initial sync failed (%d): %s", rc, errOut.String())
	}
	if hits != 1 {
		t.Fatalf("expected 1 fetch on initial sync, got %d", hits)
	}

	statePath := filepath.Join(stateDir, "state.json")
	past := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	if err := os.Chtimes(statePath, past, past); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	beforeIno := beforeInfo.Sys().(*syscall.Stat_t).Ino

	out.Reset()
	errOut.Reset()
	if rc := run([]string{"sync", "--json"}, &out, &errOut); rc != 0 {
		t.Fatalf("cooldown sync failed (%d): %s", rc, errOut.String())
	}
	if hits != 1 {
		t.Fatalf("expected 0 fetches on cooldown sync, got %d total", hits)
	}
	afterInfo, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	afterIno := afterInfo.Sys().(*syscall.Stat_t).Ino
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) || afterIno != beforeIno {
		t.Fatalf("state.json rewritten on all-cooldown sync: before=(%v,%d) after=(%v,%d)",
			beforeInfo.ModTime(), beforeIno, afterInfo.ModTime(), afterIno)
	}

	_ = os.Remove(sentinel)
	out.Reset()
	errOut.Reset()
	if rc := run([]string{"check-alerts", "--dry-run"}, &out, &errOut); rc != 0 {
		t.Fatalf("check-alerts failed (%d): %s", rc, errOut.String())
	}
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("expected check-alerts NOT to run browser discovery")
	}
}
