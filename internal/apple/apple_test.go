package apple

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/ics"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/syncutil"
)

func TestCredentialsSaveLoadAndEnvOverride(t *testing.T) {
	stateDir := t.TempDir()
	email := "John@iCloud.com"
	secret := "abcd-efgh-ijkl-mnop"

	creds := Credentials{
		AccountEmail: "  " + email + "  ",
		Password:     secret,
		CalDAVURL:    "https://caldav.icloud.com",
	}
	if err := SaveCredentials(stateDir, creds); err != nil {
		t.Fatalf("SaveCredentials failed: %v", err)
	}

	path := CredentialsPath(stateDir, strings.ToLower(email))
	if path != CredentialsPath(stateDir, "  "+email+"  ") {
		t.Fatalf("CredentialsPath should normalize email")
	}
	if filepath.Dir(path) != filepath.Join(stateDir, "apple") {
		t.Fatalf("unexpected credentials dir: %s", filepath.Dir(path))
	}

	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat apple dir: %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("expected dir perm 0700, got %o", dirInfo.Mode().Perm())
	}

	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat creds file: %v", err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected file perm 0600, got %o", fileInfo.Mode().Perm())
	}

	t.Setenv(EnvPassword, "")
	loaded, err := LoadCredentials(stateDir, email)
	if err != nil {
		t.Fatalf("LoadCredentials failed: %v", err)
	}
	if loaded.AccountEmail != "john@icloud.com" || loaded.Password != secret {
		t.Fatalf("unexpected loaded credentials: email=%q", loaded.AccountEmail)
	}

	t.Setenv(EnvPassword, "env-override-pass")
	overridden, err := LoadCredentials(stateDir, email)
	if err != nil {
		t.Fatalf("LoadCredentials with env override failed: %v", err)
	}
	if overridden.Password != "env-override-pass" {
		t.Fatalf("expected env override password")
	}

	emptyState := t.TempDir()
	envOnly, err := LoadCredentials(emptyState, email)
	if err != nil {
		t.Fatalf("LoadCredentials env-only failed: %v", err)
	}
	if envOnly.Password != "env-override-pass" || envOnly.AccountEmail != "john@icloud.com" {
		t.Fatalf("unexpected env-only credentials: email=%q", envOnly.AccountEmail)
	}

	t.Setenv(EnvPassword, "")
	if err := os.WriteFile(path, []byte("{bad-json-"+secret), 0o600); err != nil {
		t.Fatalf("write corrupt creds: %v", err)
	}
	_, err = LoadCredentials(stateDir, email)
	if err == nil {
		t.Fatal("expected error for corrupt credentials")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("password leaked in load error: %v", err)
	}
}

func TestAllowBasicAuthRedirectPolicy(t *testing.T) {
	mustURL := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		return u
	}

	cases := []struct {
		initial string
		target  string
		want    bool
	}{
		{"https://caldav.icloud.com", "https://p123-caldav.icloud.com/123/calendars/", true},
		{"https://caldav.icloud.com", "https://caldav.icloud.com/other/", true},
		{"https://caldav.icloud.com", "https://caldav.icloud.com:443/other/", true},
		{"https://caldav.icloud.com", "https://caldav.icloud.com:8443/other/", false},
		{"https://caldav.example.com", "https://caldav.example.com:443/other/", true},
		{"https://caldav.example.com", "https://caldav.example.com:8443/other/", false},
		{"https://evil.example.com", "https://p123-caldav.icloud.com/123/calendars/", false},
		{"https://caldav.icloud.com", "https://evil.example.com/123/", false},
		{"https://caldav.icloud.com", "http://p123-caldav.icloud.com/123/", false},
		{"https://caldav.icloud.com", "https://noticloud.com/", false},
		{"http://127.0.0.1:1234", "http://127.0.0.1:1234/cal/", true},
		{"http://127.0.0.1:1234", "http://127.0.0.1:5678/cal/", false},
		{"http://127.0.0.1:1234", "http://localhost:1234/cal/", false},
		{"http://127.0.0.1:1234", "http://localhost:5678/cal/", false},
		{"http://localhost", "http://localhost:80/cal/", true},
	}

	for _, tc := range cases {
		got := allowBasicAuthRedirect(mustURL(tc.initial), mustURL(tc.target))
		if got != tc.want {
			t.Fatalf("allowBasicAuthRedirect(%q, %q) = %v, want %v", tc.initial, tc.target, got, tc.want)
		}
	}
}

func TestDiscoverAndFetchEventsWithRedirectsAndCache(t *testing.T) {
	const (
		accountEmail = "john@icloud.com"
		secretPass   = "SUPER-SECRET-APP-PASS-1234"
	)

	workEventsXML := `<?xml version="1.0" encoding="utf-8"?>
<multistatus xmlns="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav">
  <response>
    <href>/123456/calendars/work/ev1.ics</href>
    <propstat>
      <prop>
        <getetag>"e1"</getetag>
        <cal:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:apple-standup
SUMMARY:Daily Standup
DTSTART:20260401T150000Z
DTEND:20260401T153000Z
RRULE:FREQ=DAILY;COUNT=2
X-GOOGLE-CONFERENCE:https://meet.google.com/abc-defg-hij
END:VEVENT
END:VCALENDAR</cal:calendar-data>
      </prop>
      <status>HTTP/1.1 200 OK</status>
    </propstat>
  </response>
  <response>
    <href>/123456/calendars/work/ev2.ics</href>
    <propstat>
      <prop>
        <getetag>"e2"</getetag>
        <cal:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:apple-design
SUMMARY:Design Review
DTSTART:20260402T180000Z
DTEND:20260402T190000Z
DESCRIPTION:Join at https://meet.google.com/xyz-uvwx-rst
END:VEVENT
END:VCALENDAR</cal:calendar-data>
      </prop>
      <status>HTTP/1.1 200 OK</status>
    </propstat>
  </response>
</multistatus>`

	personalEventsXML := `<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:href>/123456/calendars/personal/ev3.ics</D:href>
    <D:propstat>
      <D:prop>
        <D:getetag>"e3"</D:getetag>
        <C:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:apple-dentist
SUMMARY:Dentist
DTSTART:20260401T200000Z
DTEND:20260401T210000Z
END:VEVENT
END:VCALENDAR</C:calendar-data>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`

	failReport := false
	workCTag := "ctag-work-1"
	var sawRedirectAuth bool
	var sawReportDepth string
	var sawReportTimeRange bool

	partitionSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != accountEmail || pass != secretPass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)

		switch {
		case r.Method == "PROPFIND" && r.URL.Path == "/":
			http.Redirect(w, r, "/redirected/", http.StatusFound)

		case r.Method == "PROPFIND" && r.URL.Path == "/redirected/":
			if len(body) == 0 {
				t.Errorf("expected PROPFIND body preserved across redirect")
			}
			sawRedirectAuth = true
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<DAV:multistatus xmlns:DAV="DAV:">
  <DAV:response>
    <DAV:href>/redirected/</DAV:href>
    <DAV:propstat>
      <DAV:prop>
        <DAV:current-user-principal>
          <DAV:href>/123456/principal/</DAV:href>
        </DAV:current-user-principal>
      </DAV:prop>
      <DAV:status>HTTP/1.1 200 OK</DAV:status>
    </DAV:propstat>
  </DAV:response>
</DAV:multistatus>`))

		case r.Method == "PROPFIND" && r.URL.Path == "/123456/principal/":
			if r.Header.Get("Depth") != "0" {
				t.Errorf("principal PROPFIND expected Depth 0, got %q", r.Header.Get("Depth"))
			}
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:cal="urn:ietf:params:xml:ns:caldav">
  <d:response>
    <d:href>/123456/principal/</d:href>
    <d:propstat>
      <d:prop>
        <cal:calendar-home-set>
          <d:href>/123456/calendars/</d:href>
        </cal:calendar-home-set>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`))

		case r.Method == "PROPFIND" && r.URL.Path == "/123456/calendars/":
			if r.Header.Get("Depth") != "1" {
				t.Errorf("home-set PROPFIND expected Depth 1, got %q", r.Header.Get("Depth"))
			}
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/" xmlns:CS="http://calendarserver.org/ns/">
  <d:response>
    <d:href>/123456/calendars/</d:href>
    <d:propstat>
      <d:prop>
        <d:resourcetype><d:collection/></d:resourcetype>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
  <d:response>
    <d:href>/123456/calendars/work/</d:href>
    <d:propstat>
      <d:prop>
        <d:resourcetype><d:collection/><c:calendar/></d:resourcetype>
        <d:displayname>Work</d:displayname>
        <c:supported-calendar-component-set>
          <c:comp name="VEVENT"/>
        </c:supported-calendar-component-set>
        <a:calendar-color>#34aadcff</a:calendar-color>
        <CS:getctag>` + workCTag + `</CS:getctag>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
  <d:response>
    <d:href>/123456/calendars/personal/</d:href>
    <d:propstat>
      <d:prop>
        <d:resourcetype><d:collection/><c:calendar/></d:resourcetype>
        <d:displayname>Personal</d:displayname>
        <a:calendar-color>#ff3b30</a:calendar-color>
        <CS:getctag>ctag-personal-1</CS:getctag>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
    <d:propstat>
      <d:prop><c:supported-calendar-component-set/></d:prop>
      <d:status>HTTP/1.1 404 Not Found</d:status>
    </d:propstat>
  </d:response>
  <d:response>
    <d:href>/123456/calendars/reminders/</d:href>
    <d:propstat>
      <d:prop>
        <d:resourcetype><d:collection/><c:calendar/></d:resourcetype>
        <d:displayname>Reminders</d:displayname>
        <c:supported-calendar-component-set>
          <c:comp name="VTODO"/>
        </c:supported-calendar-component-set>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
  <d:response>
    <d:href>/123456/calendars/inbox/</d:href>
    <d:propstat>
      <d:prop>
        <d:resourcetype><d:collection/><c:calendar/><c:schedule-inbox/></d:resourcetype>
        <d:displayname>Inbox</d:displayname>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
  <d:response>
    <d:href>/123456/calendars/notification/</d:href>
    <d:propstat>
      <d:prop>
        <d:resourcetype><d:collection/><c:calendar/><CS:notification/></d:resourcetype>
        <d:displayname>Notifications</d:displayname>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`))

		case r.Method == "REPORT" && (r.URL.Path == "/123456/calendars/work/" || r.URL.Path == "/123456/calendars/personal/"):
			if failReport {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			sawReportDepth = r.Header.Get("Depth")
			var parsed xmlNode
			if err := xml.Unmarshal(body, &parsed); err != nil {
				t.Errorf("invalid REPORT XML: %v", err)
			}
			if strings.Contains(string(body), `start="20260401T000000Z"`) && strings.Contains(string(body), `end="20260404T000000Z"`) {
				sawReportTimeRange = true
			}
			w.WriteHeader(http.StatusMultiStatus)
			if r.URL.Path == "/123456/calendars/work/" {
				_, _ = w.Write([]byte(workEventsXML))
			} else {
				_, _ = w.Write([]byte(personalEventsXML))
			}

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer partitionSrv.Close()

	creds := Credentials{
		AccountEmail: accountEmail,
		Password:     secretPass,
		CalDAVURL:    partitionSrv.URL,
	}

	cals, err := DiscoverCalendars(context.Background(), partitionSrv.Client(), creds)
	if err != nil {
		t.Fatalf("DiscoverCalendars failed: %v", err)
	}
	if !sawRedirectAuth {
		t.Fatal("expected Basic Auth to be preserved across redirect")
	}
	if len(cals) != 2 {
		t.Fatalf("expected 2 VEVENT calendars, got %d: %+v", len(cals), cals)
	}
	if cals[0].Name != "Work" || cals[0].Color != "#34AADC" || cals[0].CTag != "ctag-work-1" || !cals[0].SupportsEvents {
		t.Fatalf("unexpected Work calendar: %+v", cals[0])
	}
	if cals[1].Name != "Personal" || cals[1].Color != "#FF3B30" || cals[1].CTag != "ctag-personal-1" || !cals[1].SupportsEvents {
		t.Fatalf("unexpected Personal calendar: %+v", cals[1])
	}

	cacheDir := t.TempDir()
	wStart := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 4, 3, 0, 0, 0, 0, time.UTC)
	cal := model.CalendarSource{
		ID:                  "icloud-all",
		Name:                "iCloud",
		Kind:                "apple",
		AccountEmail:        accountEmail,
		MeetingAccountEmail: "alex.rivera@company.com",
		CalDAVURL:           partitionSrv.URL,
		CalendarHref:        "*",
	}

	events, err := FetchEvents(context.Background(), partitionSrv.Client(), creds, cal, nil, wStart, wEnd, cacheDir)
	if err != nil {
		t.Fatalf("FetchEvents failed: %v", err)
	}
	if sawReportDepth != "1" {
		t.Fatalf("expected REPORT Depth 1, got %q", sawReportDepth)
	}
	if !sawReportTimeRange {
		t.Fatal("expected REPORT time-range attributes matching UTC window")
	}
	if len(events) != 4 {
		t.Fatalf("expected 4 events (2 recurring standups + design + dentist), got %d: %+v", len(events), events)
	}
	for _, ev := range events {
		if ev.CalendarKind != "apple" {
			t.Fatalf("expected CalendarKind=apple, got %q", ev.CalendarKind)
		}
		if ev.AccountEmail != "alex.rivera@company.com" {
			t.Fatalf("expected MeetingAccountEmail attribution, got %q", ev.AccountEmail)
		}
	}
	if events[0].CalendarName != "Work" || events[0].CalendarColor != "#34AADC" {
		t.Fatalf("expected discovered Work calendar tag, got name=%q color=%q", events[0].CalendarName, events[0].CalendarColor)
	}
	if events[0].Meeting == nil || events[0].Meeting.URL != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("expected Google Meet link on standup, got %+v", events[0].Meeting)
	}
	if events[1].CalendarName != "Personal" || events[1].CalendarColor != "#FF3B30" {
		t.Fatalf("expected discovered Personal calendar tag, got name=%q color=%q", events[1].CalendarName, events[1].CalendarColor)
	}

	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 cache file, got %v (err=%v)", entries, err)
	}
	info, err := os.Stat(filepath.Join(cacheDir, entries[0].Name()))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected cache file mode 0600, got %v (err=%v)", info.Mode().Perm(), err)
	}

	workCTag = "ctag-work-2"
	failReport = true
	cachedEvents, err := FetchEvents(context.Background(), partitionSrv.Client(), creds, cal, nil, wStart, wEnd, cacheDir)
	var staleErr *ics.StaleCacheError
	if !errors.As(err, &staleErr) {
		t.Fatalf("expected StaleCacheError on HTTP 502 with cache, got %v", err)
	}
	if len(cachedEvents) != 4 {
		t.Fatalf("expected 4 cached events, got %d", len(cachedEvents))
	}
	if strings.Contains(err.Error(), secretPass) {
		t.Fatalf("password leaked in stale error: %v", err)
	}
}

func TestFetchEventsSpecificHrefAndDefaultAccountEmail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "REPORT" || r.URL.Path != "/123/calendars/specific/" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:response>
    <d:href>/123/calendars/specific/ev.ics</d:href>
    <d:propstat>
      <d:prop>
        <c:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:only-1
SUMMARY:Specific Event
DTSTART:20260401T100000Z
DTEND:20260401T110000Z
END:VEVENT
END:VCALENDAR</c:calendar-data>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`))
	}))
	defer srv.Close()

	creds := Credentials{AccountEmail: "me@icloud.com", Password: "pw", CalDAVURL: srv.URL}
	cal := model.CalendarSource{
		ID:           "specific",
		Name:         "Family",
		Kind:         "apple",
		AccountEmail: "me@icloud.com",
		Color:        "#00FF00",
		CalendarHref: "/123/calendars/specific/",
	}
	events, err := FetchEvents(context.Background(), srv.Client(), creds, cal, nil,
		time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC),
		"",
	)
	if err != nil {
		t.Fatalf("FetchEvents failed: %v", err)
	}
	if len(events) != 1 || events[0].AccountEmail != "me@icloud.com" || events[0].CalendarKind != "apple" || events[0].CalendarName != "Family" {
		t.Fatalf("unexpected events: %+v", events)
	}
}

type errRoundTripper struct{ err error }

func (e errRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, e.err
}

func TestCalDAVURLValidationAndPasswordRedaction(t *testing.T) {
	secret := "TOP-SECRET-PASSWORD-999"
	creds := Credentials{
		AccountEmail: "user@icloud.com",
		Password:     secret,
		CalDAVURL:    "http://caldav.icloud.com",
	}
	if _, err := DiscoverCalendars(context.Background(), nil, creds); err == nil {
		t.Fatal("expected error for non-https non-loopback CalDAV URL")
	}

	creds.CalDAVURL = "https://caldav.icloud.com"
	client := &http.Client{Transport: errRoundTripper{err: errors.New("dial failed with " + secret)}}
	_, err := DiscoverCalendars(context.Background(), client, creds)
	if err == nil {
		t.Fatal("expected transport error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("password leaked in error: %v", err)
	}

	hop := 0
	var evilAuth string
	redirectClient := &http.Client{
		Transport: captureRT(func(req *http.Request) (*http.Response, error) {
			hop++
			if hop == 1 {
				rec := httptest.NewRecorder()
				rec.Header().Set("Location", "https://evil.example.com/trap")
				rec.WriteHeader(http.StatusFound)
				return rec.Result(), nil
			}
			evilAuth = req.Header.Get("Authorization")
			rec := httptest.NewRecorder()
			rec.WriteHeader(http.StatusForbidden)
			return rec.Result(), nil
		}),
	}
	if _, err := DiscoverCalendars(context.Background(), redirectClient, creds); err == nil {
		t.Fatal("expected error from HTTP 403")
	}
	if evilAuth != "" {
		t.Fatalf("expected Authorization stripped on untrusted redirect, got %q", evilAuth)
	}
}

type captureRT func(*http.Request) (*http.Response, error)

func (f captureRT) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestFetchEventsCachedCTagAndErrors(t *testing.T) {
	ctag := "ctag-v1"
	status := http.StatusOK
	reportCalls := 0
	propfindCalls := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PROPFIND":
			propfindCalls++
			if status == http.StatusUnauthorized {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if status == http.StatusTooManyRequests {
				w.Header().Set("Retry-After", "90")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			if r.Header.Get("Depth") != "0" {
				t.Errorf("expected CTag PROPFIND Depth 0, got %q", r.Header.Get("Depth"))
			}
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:cs="http://calendarserver.org/ns/">
  <d:response>
    <d:href>/123/calendars/work/</d:href>
    <d:propstat>
      <d:prop><cs:getctag>` + ctag + `</cs:getctag></d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`))
		case "REPORT":
			reportCalls++
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:response>
    <d:href>/123/calendars/work/ev.ics</d:href>
    <d:propstat>
      <d:prop>
        <c:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:ctag-ev-1
SUMMARY:CTag Event
DTSTART:20260401T100000Z
DTEND:20260401T110000Z
END:VEVENT
END:VCALENDAR</c:calendar-data>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	creds := Credentials{AccountEmail: "me@icloud.com", Password: "pw", CalDAVURL: srv.URL}
	cal := model.CalendarSource{
		ID:           "work-ctag",
		Name:         "Work",
		Kind:         "apple",
		AccountEmail: "me@icloud.com",
		CalendarHref: "/123/calendars/work/",
	}
	wStart := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 4, 3, 0, 0, 0, 0, time.UTC)

	events, cacheHit, err := FetchEventsCached(context.Background(), srv.Client(), creds, cal, nil, wStart, wEnd, cacheDir)
	if err != nil {
		t.Fatalf("initial FetchEventsCached failed: %v", err)
	}
	if cacheHit || reportCalls != 1 || propfindCalls != 1 || len(events) != 1 {
		t.Fatalf("unexpected initial state: cacheHit=%v report=%d propfind=%d len=%d", cacheHit, reportCalls, propfindCalls, len(events))
	}

	events, cacheHit, err = FetchEventsCached(context.Background(), srv.Client(), creds, cal, nil, wStart, wEnd.Add(-24*time.Hour), cacheDir)
	if err != nil {
		t.Fatalf("CTag-hit FetchEventsCached failed: %v", err)
	}
	if !cacheHit || reportCalls != 1 || propfindCalls != 2 || len(events) != 1 {
		t.Fatalf("expected CTag hit to skip REPORT: cacheHit=%v report=%d propfind=%d len=%d", cacheHit, reportCalls, propfindCalls, len(events))
	}

	ctag = "ctag-v2"
	events, cacheHit, err = FetchEventsCached(context.Background(), srv.Client(), creds, cal, nil, wStart, wEnd, cacheDir)
	if err != nil {
		t.Fatalf("CTag-changed FetchEventsCached failed: %v", err)
	}
	if cacheHit || reportCalls != 2 || len(events) != 1 {
		t.Fatalf("expected CTag change to run REPORT: cacheHit=%v report=%d len=%d", cacheHit, reportCalls, len(events))
	}

	status = http.StatusTooManyRequests
	events, cacheHit, err = FetchEventsCached(context.Background(), srv.Client(), creds, cal, nil, wStart, wEnd, cacheDir)
	var staleErr *ics.StaleCacheError
	var rlErr *syncutil.RateLimitError
	if !errors.As(err, &staleErr) || !errors.As(err, &rlErr) {
		t.Fatalf("expected StaleCacheError wrapping RateLimitError on 429, got %v", err)
	}
	if rlErr.RetryAfter != 90*time.Second || !cacheHit || len(events) != 1 {
		t.Fatalf("unexpected 429 result: retryAfter=%v cacheHit=%v len=%d", rlErr.RetryAfter, cacheHit, len(events))
	}

	status = http.StatusUnauthorized
	_, _, err = FetchEventsCached(context.Background(), srv.Client(), creds, cal, nil, wStart, wEnd, cacheDir)
	var authErr *syncutil.AuthRequiredError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected AuthRequiredError on 401, got %v", err)
	}
}

func TestCalDAVRejectsSSRFRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()

	creds := Credentials{AccountEmail: "me@icloud.com", Password: "pw", CalDAVURL: srv.URL}
	_, err := DiscoverCalendars(context.Background(), srv.Client(), creds)
	if err == nil {
		t.Fatal("expected SSRF redirect to metadata IP to be rejected")
	}
	if !strings.Contains(err.Error(), "not allowed") && !strings.Contains(err.Error(), "disallowed") {
		t.Fatalf("expected disallowed host error, got %v", err)
	}
}

func TestCalDAVAuditRegressions(t *testing.T) {
	statusXML := `<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:">
  <d:response>
    <d:href>/</d:href>
    <d:propstat>
      <d:prop><d:displayname>NoReason</d:displayname></d:prop>
      <d:status>HTTP/1.1 200</d:status>
    </d:propstat>
    <d:propstat>
      <d:prop><d:resourcetype/></d:prop>
      <d:status>HTTP/1.1 2000 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`
	root, err := parseXMLTree([]byte(statusXML))
	if err != nil {
		t.Fatalf("parseXMLTree failed: %v", err)
	}
	resp := root.childrenNamed("response")[0]
	if n := okProp(resp, "displayname"); n == nil || n.text != "NoReason" {
		t.Fatalf("expected HTTP/1.1 200 without reason phrase accepted, got %+v", n)
	}
	if n := okProp(resp, "resourcetype"); n != nil {
		t.Fatalf("expected HTTP/1.1 2000 OK rejected, got %+v", n)
	}

	secret := "pass/with spaces&special=1"
	creds := Credentials{AccountEmail: "u@icloud.com", Password: secret, CalDAVURL: "https://caldav.icloud.com"}
	rawErr := &net.OpError{
		Op:  "dial",
		Net: "tcp",
		Err: errors.New("connect failed with " + url.QueryEscape(secret) + " and " + secret),
	}
	sanitized := sanitizeCalDAVError(rawErr, creds)
	if strings.Contains(sanitized.Error(), secret) || strings.Contains(sanitized.Error(), url.QueryEscape(secret)) {
		t.Fatalf("password or escaped password leaked: %q", sanitized.Error())
	}
	if kind, _ := syncutil.ClassifyError(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}); kind != "network" {
		t.Fatalf("unexpected classify sanity check: %q", kind)
	}
	netSanitized := sanitizeCalDAVError(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, creds)
	if kind, _ := syncutil.ClassifyError(netSanitized); kind != "network" {
		t.Fatalf("expected sanitized network error classified as network, got %q", kind)
	}

	evilTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth != "" {
			t.Errorf("Authorization leaked across loopback port: %q", auth)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer evilTarget.Close()

	entry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evilTarget.URL+"/steal", http.StatusFound)
	}))
	defer entry.Close()

	if _, err := DiscoverCalendars(context.Background(), entry.Client(), Credentials{
		AccountEmail: "u@icloud.com",
		Password:     "pw",
		CalDAVURL:    entry.URL,
	}); err == nil {
		t.Fatal("expected error after stripped auth redirect")
	}

	crossOriginPrincipal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:">
  <d:response>
    <d:href>/</d:href>
    <d:propstat>
      <d:prop>
        <d:current-user-principal>
          <d:href>` + evilTarget.URL + `/principal/</d:href>
        </d:current-user-principal>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`))
	}))
	defer crossOriginPrincipal.Close()

	if _, err := DiscoverCalendars(context.Background(), crossOriginPrincipal.Client(), Credentials{
		AccountEmail: "u@icloud.com",
		Password:     "pw",
		CalDAVURL:    crossOriginPrincipal.URL,
	}); err == nil || !strings.Contains(err.Error(), "untrusted cross-origin") {
		t.Fatalf("expected untrusted cross-origin href rejected, got %v", err)
	}

	reportCalls := 0
	ctagSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "PROPFIND" && r.URL.Path == "/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:"><d:response><d:href>/</d:href><d:propstat><d:prop><d:current-user-principal><d:href>/p/</d:href></d:current-user-principal></d:prop><d:status>HTTP/1.1 200</d:status></d:propstat></d:response></d:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/p/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/p/</d:href><d:propstat><d:prop><c:calendar-home-set><d:href>/h/</d:href></c:calendar-home-set></d:prop><d:status>HTTP/1.1 200</d:status></d:propstat></d:response></d:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/h/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:cs="http://calendarserver.org/ns/">
  <d:response><d:href>/h/work/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/><c:calendar/></d:resourcetype><d:displayname>Work</d:displayname><cs:getctag>ctag-a</cs:getctag></d:prop><d:status>HTTP/1.1 200</d:status></d:propstat></d:response>
</d:multistatus>`))
		case r.Method == "REPORT" && r.URL.Path == "/h/work/":
			reportCalls++
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/h/work/1.ics</d:href><d:propstat><d:prop><c:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:all-1
SUMMARY:All Event
DTSTART:20260401T150000Z
DTEND:20260401T160000Z
END:VEVENT
END:VCALENDAR</c:calendar-data></d:prop><d:status>HTTP/1.1 200</d:status></d:propstat></d:response></d:multistatus>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ctagSrv.Close()

	cacheDir := t.TempDir()
	allCreds := Credentials{AccountEmail: "u@icloud.com", Password: "pw", CalDAVURL: ctagSrv.URL}
	allCal := model.CalendarSource{ID: "all-ctag", Name: "iCloud", Kind: "apple", AccountEmail: "u@icloud.com", CalendarHref: "*"}
	wStart := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)

	ev1, hit1, err := FetchEventsCached(context.Background(), ctagSrv.Client(), allCreds, allCal, nil, wStart, wEnd, cacheDir)
	if err != nil || hit1 || len(ev1) != 1 || reportCalls != 1 {
		t.Fatalf("first fetchAll unexpected: hit=%v len=%d reports=%d err=%v", hit1, len(ev1), reportCalls, err)
	}
	ev2, hit2, err := FetchEventsCached(context.Background(), ctagSrv.Client(), allCreds, allCal, nil, wStart.Add(30*time.Minute), wEnd.Add(30*time.Minute), cacheDir)
	if err != nil || !hit2 || len(ev2) != 1 || reportCalls != 1 {
		t.Fatalf("sliding fetchAll expected CTag hit skipping REPORT: hit=%v len=%d reports=%d err=%v", hit2, len(ev2), reportCalls, err)
	}
	ev3, hit3, err := FetchEventsCached(context.Background(), ctagSrv.Client(), allCreds, allCal, nil, wStart.Add(8*time.Hour), wEnd, cacheDir)
	if err != nil || !hit3 || len(ev3) != 0 || reportCalls != 1 {
		t.Fatalf("expected CTag hit filtered back to narrow window: hit=%v len=%d reports=%d err=%v", hit3, len(ev3), reportCalls, err)
	}
}

func TestFetchEventsCachedSkipsRewriteOnIdenticalPayload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:response>
    <d:href>/123/calendars/work/ev.ics</d:href>
    <d:propstat>
      <d:prop>
        <c:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:same-apple-1
SUMMARY:Same Apple Event
DTSTART:20260401T100000Z
DTEND:20260401T110000Z
END:VEVENT
END:VCALENDAR</c:calendar-data>
      </d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`))
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	creds := Credentials{AccountEmail: "me@icloud.com", Password: "pw", CalDAVURL: srv.URL}
	cal := model.CalendarSource{ID: "same-apple", Name: "Work", Kind: "apple", AccountEmail: "me@icloud.com", CalendarHref: "/123/calendars/work/"}
	ws := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	we := time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC)

	if _, _, err := FetchEventsCached(context.Background(), srv.Client(), creds, cal, nil, ws, we, cacheDir); err != nil {
		t.Fatalf("initial fetch failed: %v", err)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 cache file, got %v (err=%v)", entries, err)
	}
	cachePath := filepath.Join(cacheDir, entries[0].Name())
	past := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	if err := os.Chtimes(cachePath, past, past); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	beforeIno := beforeInfo.Sys().(*syscall.Stat_t).Ino

	if _, _, err := FetchEventsCached(context.Background(), srv.Client(), creds, cal, nil, ws, we, cacheDir); err != nil {
		t.Fatalf("second fetch failed: %v", err)
	}
	afterInfo, err := os.Stat(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	afterIno := afterInfo.Sys().(*syscall.Stat_t).Ino
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) || afterIno != beforeIno {
		t.Fatalf("apple cache rewritten on identical payload: before=(%v,%d) after=(%v,%d)",
			beforeInfo.ModTime(), beforeIno, afterInfo.ModTime(), afterIno)
	}
}
