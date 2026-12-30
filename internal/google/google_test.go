package google

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/ics"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/syncutil"
)

func TestLoadCredentials(t *testing.T) {
	dir := t.TempDir()

	installedPath := filepath.Join(dir, "installed.json")
	if err := os.WriteFile(installedPath, []byte(`{"installed":{"client_id":"cid-1","client_secret":"sec-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	creds, err := LoadCredentials(installedPath)
	if err != nil {
		t.Fatalf("installed LoadCredentials failed: %v", err)
	}
	if creds.ClientID != "cid-1" || creds.ClientSecret != "sec-1" || creds.AuthURI != DefaultAuthURI || creds.TokenURI != DefaultTokenURI {
		t.Fatalf("unexpected installed creds: %+v", creds)
	}

	webPath := filepath.Join(dir, "web.json")
	if err := os.WriteFile(webPath, []byte(`{"web":{"client_id":"cid-web","client_secret":"sec-web","token_uri":"https://custom/token"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	creds, err = LoadCredentials(webPath)
	if err != nil {
		t.Fatalf("web LoadCredentials failed: %v", err)
	}
	if creds.ClientID != "cid-web" || creds.TokenURI != "https://custom/token" {
		t.Fatalf("unexpected web creds: %+v", creds)
	}

	flatPath := filepath.Join(dir, "flat.json")
	if err := os.WriteFile(flatPath, []byte(`{"client_id":"cid-flat","client_secret":"sec-flat"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	creds, err = LoadCredentials(flatPath)
	if err != nil {
		t.Fatalf("flat LoadCredentials failed: %v", err)
	}
	if creds.ClientID != "cid-flat" {
		t.Fatalf("unexpected flat creds: %+v", creds)
	}

	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "cid-env")
	t.Setenv("GOOGLE_OAUTH_CLIENT_SECRET", "sec-env")
	creds, err = LoadCredentials("")
	if err != nil {
		t.Fatalf("env LoadCredentials failed: %v", err)
	}
	if creds.ClientID != "cid-env" || creds.ClientSecret != "sec-env" {
		t.Fatalf("unexpected env creds: %+v", creds)
	}
}

func TestTokenPersistenceAndRefresh(t *testing.T) {
	stateDir := t.TempDir()
	email := "Alice@Example.com"

	refreshCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshCalls++
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if r.FormValue("grant_type") != "refresh_token" || r.FormValue("refresh_token") != "ref-123" {
			t.Errorf("unexpected refresh form: %v", r.Form)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "new-access",
			"token_type":   "Bearer",
			"expires_in":   3600,
		})
	}))
	defer srv.Close()

	creds := OAuthClientCredentials{
		ClientID:     "cid",
		ClientSecret: "sec",
		TokenURI:     srv.URL,
	}

	orig := &Token{
		AccessToken:  "old-access",
		RefreshToken: "ref-123",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(30 * time.Second),
		AccountEmail: email,
	}
	if err := SaveToken(stateDir, orig); err != nil {
		t.Fatalf("SaveToken failed: %v", err)
	}

	path := TokenPath(stateDir, email)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat token file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected token perm 0600, got %o", info.Mode().Perm())
	}

	got, err := EnsureValidToken(context.Background(), creds, email, stateDir, srv.Client())
	if err != nil {
		t.Fatalf("EnsureValidToken refresh failed: %v", err)
	}
	if refreshCalls != 1 {
		t.Fatalf("expected 1 refresh call, got %d", refreshCalls)
	}
	if got.AccessToken != "new-access" || got.RefreshToken != "ref-123" {
		t.Fatalf("unexpected refreshed token: %+v", got)
	}

	got2, err := EnsureValidToken(context.Background(), creds, email, stateDir, srv.Client())
	if err != nil {
		t.Fatalf("EnsureValidToken cached failed: %v", err)
	}
	if refreshCalls != 1 || got2.AccessToken != "new-access" {
		t.Fatalf("expected no extra refresh call, got %d calls", refreshCalls)
	}
}

func TestAuthorizeAccountPKCE(t *testing.T) {
	stateDir := t.TempDir()
	var capturedChallenge string
	var capturedVerifier string

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		capturedVerifier = r.FormValue("code_verifier")
		if r.FormValue("code") != "auth-code-xyz" {
			t.Errorf("unexpected code: %q", r.FormValue("code"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "tok-access",
			"refresh_token": "tok-refresh",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	}))
	defer tokenSrv.Close()

	creds := OAuthClientCredentials{
		ClientID:     "cid",
		ClientSecret: "sec",
		AuthURI:      "https://accounts.example.com/auth",
		TokenURI:     tokenSrv.URL,
	}

	openBrowser := func(authURL string) error {
		u, err := url.Parse(authURL)
		if err != nil {
			return err
		}
		q := u.Query()
		if q.Get("scope") != CalendarReadonlyScope {
			t.Errorf("unexpected scope: %q", q.Get("scope"))
		}
		if q.Get("code_challenge_method") != "S256" {
			t.Errorf("expected S256, got %q", q.Get("code_challenge_method"))
		}
		if q.Get("login_hint") != "user@example.com" {
			t.Errorf("unexpected login_hint: %q", q.Get("login_hint"))
		}
		capturedChallenge = q.Get("code_challenge")
		redirect := q.Get("redirect_uri")
		state := q.Get("state")

		go func() {
			cbURL := redirect + "?code=auth-code-xyz&state=" + url.QueryEscape(state)
			resp, err := http.Get(cbURL)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	}

	tok, err := AuthorizeAccount(context.Background(), creds, "user@example.com", stateDir, openBrowser)
	if err != nil {
		t.Fatalf("AuthorizeAccount failed: %v", err)
	}
	if tok.AccessToken != "tok-access" || tok.RefreshToken != "tok-refresh" {
		t.Fatalf("unexpected token: %+v", tok)
	}
	sum := sha256.Sum256([]byte(capturedVerifier))
	wantChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if capturedChallenge != wantChallenge {
		t.Fatalf("PKCE challenge mismatch: got %q want %q", capturedChallenge, wantChallenge)
	}
	info, err := os.Stat(TokenPath(stateDir, "user@example.com"))
	if err != nil {
		t.Fatalf("stat saved token: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600, got %o", info.Mode().Perm())
	}
}

func TestListCalendarsAndFetchEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/users/me/calendarList":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":              "primary",
						"summary":         "Personal",
						"backgroundColor": "#123456",
						"primary":         true,
					},
					{
						"id":      "team@group.calendar.google.com",
						"summary": "Team",
					},
				},
			})
		case "/calendars/primary/events":
			if r.URL.Query().Get("pageToken") == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"nextPageToken": "page-2",
					"items": []map[string]any{
						{
							"id":       "ev-1",
							"iCalUID":  "uid-1@google.com",
							"status":   "confirmed",
							"htmlLink": "https://www.google.com/calendar/event?eid=1",
							"summary":  "Design Review",
							"start":    map[string]string{"dateTime": "2026-06-01T15:00:00Z"},
							"end":      map[string]string{"dateTime": "2026-06-01T16:00:00Z"},
							"organizer": map[string]string{
								"email": "lead@example.com",
							},
							"attendees": []map[string]any{
								{"email": "me@example.com", "self": true, "responseStatus": "accepted"},
							},
							"conferenceData": map[string]any{
								"conferenceSolution": map[string]any{
									"key": map[string]string{"type": "hangoutsMeet"},
								},
								"entryPoints": []map[string]string{
									{"entryPointType": "phone", "uri": "tel:+15551234567"},
									{"entryPointType": "video", "uri": "https://meet.google.com/xyz-abcd-efg"},
								},
							},
							"reminders": map[string]any{
								"useDefault": false,
								"overrides": []map[string]any{
									{"method": "popup", "minutes": 15},
									{"method": "popup", "minutes": 5},
								},
							},
						},
					},
				})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{
						{
							"id":          "ev-2",
							"status":      "tentative",
							"summary":     "Coffee Chat",
							"hangoutLink": "https://meet.google.com/legacy-link",
							"start":       map[string]string{"dateTime": "2026-06-01T18:00:00Z"},
							"end":         map[string]string{"dateTime": "2026-06-01T18:30:00Z"},
							"reminders":   map[string]any{"useDefault": true},
						},
						{
							"id":      "ev-3",
							"status":  "confirmed",
							"summary": "Offsite",
							"start":   map[string]string{"date": "2026-06-02"},
							"end":     map[string]string{"date": "2026-06-03"},
						},
					},
				})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	origBase := BaseURL
	BaseURL = srv.URL
	defer func() { BaseURL = origBase }()

	tok := &Token{AccessToken: "test-token"}
	cals, err := ListCalendars(context.Background(), srv.Client(), tok)
	if err != nil {
		t.Fatalf("ListCalendars failed: %v", err)
	}
	if len(cals) != 2 || !cals[0].Primary {
		t.Fatalf("unexpected calendars: %+v", cals)
	}

	cal := model.CalendarSource{
		ID:           "gcal-main",
		Name:         "Google Main",
		Kind:         "google",
		AccountEmail: "me@example.com",
		CalendarID:   "primary",
	}
	wStart := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 6, 4, 0, 0, 0, 0, time.UTC)

	events, err := FetchEvents(context.Background(), srv.Client(), tok, cal, wStart, wEnd)
	if err != nil {
		t.Fatalf("FetchEvents failed: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 events across 2 pages, got %d", len(events))
	}

	e1 := events[0]
	if e1.AccountEmail != "me@example.com" || e1.ResponseStatus != "accepted" || e1.HTMLURL == "" {
		t.Fatalf("unexpected event 1 metadata: %+v", e1)
	}
	if e1.Meeting == nil || e1.Meeting.Source != "conferenceData" || e1.Meeting.Provider != "google-meet" || e1.Meeting.URL != "https://meet.google.com/xyz-abcd-efg" {
		t.Fatalf("unexpected event 1 meeting: %+v", e1.Meeting)
	}
	if !reflect.DeepEqual(e1.ValarmMinutes, []int{5, 15}) {
		t.Fatalf("unexpected event 1 reminders: %v", e1.ValarmMinutes)
	}

	e2 := events[1]
	if e2.Meeting == nil || e2.Meeting.Source != "hangoutLink" || e2.Meeting.URL != "https://meet.google.com/legacy-link" {
		t.Fatalf("unexpected event 2 meeting: %+v", e2.Meeting)
	}
	if len(e2.ValarmMinutes) != 0 {
		t.Fatalf("expected no valarm overrides when useDefault=true, got %v", e2.ValarmMinutes)
	}

	e3 := events[2]
	if !e3.AllDay || e3.End.Sub(e3.Start) != 24*time.Hour {
		t.Fatalf("unexpected event 3 all-day values: %+v", e3)
	}
}

func TestEnsureValidTokenAuthErrors(t *testing.T) {
	stateDir := t.TempDir()
	creds := OAuthClientCredentials{ClientID: "cid", ClientSecret: "sec"}

	_, err := EnsureValidToken(context.Background(), creds, "missing@example.com", stateDir, nil)
	var authErr *syncutil.AuthRequiredError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected AuthRequiredError for missing token, got %v", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected wrapped os.ErrNotExist, got %v", err)
	}

	cases := []struct {
		name   string
		status int
		code   string
	}{
		{"invalid_grant_400", http.StatusBadRequest, "invalid_grant"},
		{"unauthorized_client_401", http.StatusUnauthorized, "unauthorized_client"},
		{"invalid_client_400", http.StatusBadRequest, "invalid_client"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error":             tc.code,
					"error_description": "revoked",
				})
			}))
			defer srv.Close()

			email := tc.name + "@example.com"
			if err := SaveToken(stateDir, &Token{
				AccessToken:  "old",
				RefreshToken: "ref",
				Expiry:       time.Now().Add(-time.Minute),
				AccountEmail: email,
			}); err != nil {
				t.Fatal(err)
			}

			c := creds
			c.TokenURI = srv.URL
			_, err := EnsureValidToken(context.Background(), c, email, stateDir, srv.Client())
			var gotAuth *syncutil.AuthRequiredError
			if !errors.As(err, &gotAuth) {
				t.Fatalf("expected AuthRequiredError for %s, got %v", tc.name, err)
			}
			if gotAuth.Provider != "google" || gotAuth.Account != email {
				t.Fatalf("unexpected AuthRequiredError fields: %+v", gotAuth)
			}
		})
	}
}

func TestFetchEventsCachedETagRateLimitAndAuthErrors(t *testing.T) {
	mode := "ok"
	var sawIfNoneMatch string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawIfNoneMatch = r.Header.Get("If-None-Match")
		switch mode {
		case "ok":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"etag-v1"`)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":          "ev-1",
						"summary":     strings.Repeat("T", 600),
						"location":    strings.Repeat("L", 1200),
						"description": strings.Repeat("D", 4500),
						"start":       map[string]string{"dateTime": "2026-06-01T15:00:00Z"},
						"end":         map[string]string{"dateTime": "2026-06-01T16:00:00Z"},
					},
					{
						"id":      "ev-outside",
						"summary": "Outside Window",
						"start":   map[string]string{"dateTime": "2026-06-02T18:00:00Z"},
						"end":     map[string]string{"dateTime": "2026-06-02T18:30:00Z"},
					},
				},
			})
		case "304":
			w.WriteHeader(http.StatusNotModified)
		case "429":
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		case "403_quota":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"errors": []map[string]string{
						{"reason": "rateLimitExceeded"},
					},
				},
			})
		case "401":
			w.WriteHeader(http.StatusUnauthorized)
		case "many":
			items := make([]map[string]any, 0, 520)
			for i := 0; i < 520; i++ {
				items = append(items, map[string]any{
					"id":      fmt.Sprintf("ev-%d", i),
					"summary": "Item",
					"start":   map[string]string{"dateTime": "2026-06-01T15:00:00Z"},
					"end":     map[string]string{"dateTime": "2026-06-01T15:30:00Z"},
				})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		}
	}))
	defer srv.Close()

	origBase := BaseURL
	BaseURL = srv.URL
	defer func() { BaseURL = origBase }()

	cacheDir := t.TempDir()
	tok := &Token{AccessToken: "tok", AccountEmail: "me@example.com"}
	cal := model.CalendarSource{
		ID:           "gcal-cache",
		Name:         "Main",
		Kind:         "google",
		AccountEmail: "me@example.com",
		CalendarID:   "primary",
	}
	wStart := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 6, 2, 23, 0, 0, 0, time.UTC)

	events, cacheHit, err := FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, cacheDir)
	if err != nil {
		t.Fatalf("initial FetchEventsCached failed: %v", err)
	}
	if cacheHit {
		t.Fatal("expected cacheHit=false on initial fetch")
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}
	if utf8.RuneCountInString(events[0].Title) != maxTitleRunes ||
		utf8.RuneCountInString(events[0].Location) != maxLocationRunes ||
		utf8.RuneCountInString(events[0].Description) != maxDescriptionRunes {
		t.Fatalf("expected bounded event strings, got title=%d loc=%d desc=%d",
			utf8.RuneCountInString(events[0].Title),
			utf8.RuneCountInString(events[0].Location),
			utf8.RuneCountInString(events[0].Description))
	}

	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 cache files (.json + .meta.json), got %v (err=%v)", entries, err)
	}
	for _, entry := range entries {
		info, statErr := os.Stat(filepath.Join(cacheDir, entry.Name()))
		if statErr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("expected cache file %s perm 0600, got %v (err=%v)", entry.Name(), info.Mode().Perm(), statErr)
		}
	}

	mode = "304"
	narrowEnd := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)
	events, cacheHit, err = FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, narrowEnd, cacheDir)
	if err != nil {
		t.Fatalf("304 FetchEventsCached failed: %v", err)
	}
	if sawIfNoneMatch != `"etag-v1"` {
		t.Fatalf("expected If-None-Match \"etag-v1\", got %q", sawIfNoneMatch)
	}
	if !cacheHit || len(events) != 1 {
		t.Fatalf("expected cacheHit=true with 1 filtered event on 304, got cacheHit=%v len=%d", cacheHit, len(events))
	}

	mode = "429"
	events, cacheHit, err = FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, cacheDir)
	var staleErr *ics.StaleCacheError
	var rlErr *syncutil.RateLimitError
	if !errors.As(err, &staleErr) || !errors.As(err, &rlErr) {
		t.Fatalf("expected StaleCacheError wrapping RateLimitError on 429, got %v", err)
	}
	if rlErr.RetryAfter != 120*time.Second {
		t.Fatalf("expected RetryAfter 120s, got %v", rlErr.RetryAfter)
	}
	if !cacheHit || len(events) != 2 {
		t.Fatalf("expected stale cache preserved on 429, got cacheHit=%v len=%d", cacheHit, len(events))
	}

	mode = "403_quota"
	events, cacheHit, err = FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, cacheDir)
	if !errors.As(err, &staleErr) || !errors.As(err, &rlErr) {
		t.Fatalf("expected StaleCacheError wrapping RateLimitError on 403 rateLimitExceeded, got %v", err)
	}
	if !cacheHit || len(events) != 2 {
		t.Fatalf("expected stale cache preserved on 403 quota error, got cacheHit=%v len=%d", cacheHit, len(events))
	}

	mode = "401"
	_, _, err = FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, cacheDir)
	var authErr *syncutil.AuthRequiredError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected AuthRequiredError on 401, got %v", err)
	}

	mode = "many"
	events, cacheHit, err = FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, t.TempDir())
	if err != nil {
		t.Fatalf("many FetchEventsCached failed: %v", err)
	}
	if cacheHit || len(events) != maxEventsPerCalendar {
		t.Fatalf("expected capped %d events, got cacheHit=%v len=%d", maxEventsPerCalendar, cacheHit, len(events))
	}
}

func TestGoogleAuditRegressions(t *testing.T) {
	t.Run("concurrent EnsureValidToken serializes refresh", func(t *testing.T) {
		stateDir := t.TempDir()
		email := "Race@Example.com"
		if err := SaveToken(stateDir, &Token{
			AccessToken:  "expired",
			RefreshToken: "ref-1",
			Expiry:       time.Now().Add(-time.Minute),
			AccountEmail: email,
		}); err != nil {
			t.Fatal(err)
		}

		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			time.Sleep(40 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "refreshed-tok",
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
		}))
		defer srv.Close()

		creds := OAuthClientCredentials{ClientID: "cid", TokenURI: srv.URL}
		var wg sync.WaitGroup
		for range 5 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				tok, err := EnsureValidToken(context.Background(), creds, email, stateDir, srv.Client())
				if err != nil {
					t.Errorf("EnsureValidToken err: %v", err)
					return
				}
				if tok.AccessToken != "refreshed-tok" {
					t.Errorf("unexpected token %q", tok.AccessToken)
				}
			}()
		}
		wg.Wait()
		if got := calls.Load(); got != 1 {
			t.Fatalf("expected 1 refresh call, got %d", got)
		}
		lockInfo, err := os.Stat(TokenPath(stateDir, email) + ".lock")
		if err != nil {
			t.Fatalf("expected lockfile: %v", err)
		}
		if lockInfo.Mode().Perm() != 0o600 {
			t.Fatalf("expected lockfile perm 0600, got %o", lockInfo.Mode().Perm())
		}
	})

	t.Run("validateTokenURI and rate limit mapping", func(t *testing.T) {
		for _, bad := range []string{
			"http://oauth2.googleapis.com/token",
			"https://10.0.0.1/token",
			"https://169.254.169.254/latest/meta-data/",
			"https://100.64.0.1/token",
			"ftp://oauth2.googleapis.com/token",
		} {
			if _, err := validateTokenURI(bad); err == nil {
				t.Fatalf("expected validateTokenURI(%q) rejected", bad)
			}
		}

		for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "45")
				w.WriteHeader(status)
				_, _ = w.Write([]byte("slow down"))
			}))
			_, err := postTokenRequest(context.Background(), srv.Client(), srv.URL, url.Values{"grant_type": {"refresh_token"}})
			srv.Close()
			var rlErr *syncutil.RateLimitError
			if !errors.As(err, &rlErr) || rlErr.StatusCode != status || rlErr.RetryAfter != 45*time.Second {
				t.Fatalf("status %d expected RateLimitError(45s), got %v", status, err)
			}
		}
	})

	t.Run("callback rejects stray state and missing code without aborting", func(t *testing.T) {
		stateDir := t.TempDir()
		tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "ok-tok",
				"expires_in":   3600,
			})
		}))
		defer tokenSrv.Close()

		creds := OAuthClientCredentials{ClientID: "cid", AuthURI: "https://accounts.example.com/auth", TokenURI: tokenSrv.URL}
		var badStateStatus, missingCodeStatus int
		tok, err := AuthorizeAccount(context.Background(), creds, "u@example.com", stateDir, func(authURL string) error {
			u, _ := url.Parse(authURL)
			q := u.Query()
			redirect := q.Get("redirect_uri")
			state := q.Get("state")
			go func() {
				r1, err := http.Get(redirect + "?code=evil&state=wrong")
				if err == nil {
					badStateStatus = r1.StatusCode
					_ = r1.Body.Close()
				}
				r2, err := http.Get(redirect + "?state=" + url.QueryEscape(state))
				if err == nil {
					missingCodeStatus = r2.StatusCode
					_ = r2.Body.Close()
				}
				r3, err := http.Get(redirect + "?code=real-code&state=" + url.QueryEscape(state))
				if err == nil {
					_ = r3.Body.Close()
				}
			}()
			return nil
		})
		if err != nil {
			t.Fatalf("AuthorizeAccount failed after stray callbacks: %v", err)
		}
		if tok.AccessToken != "ok-tok" {
			t.Fatalf("unexpected token: %+v", tok)
		}
		if badStateStatus != http.StatusBadRequest || missingCodeStatus != http.StatusBadRequest {
			t.Fatalf("expected 400 for bad state (%d) and missing code (%d)", badStateStatus, missingCodeStatus)
		}
	})

	t.Run("calendar queryMin -24h, ETag rules, corrupt 304 retry, classifyConference", func(t *testing.T) {
		var sawTimeMin string
		var sawIfNoneMatch []string
		step := "multipage"
		reqNum := 0

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqNum++
			sawTimeMin = r.URL.Query().Get("timeMin")
			sawIfNoneMatch = append(sawIfNoneMatch, r.Header.Get("If-None-Match"))
			w.Header().Set("Content-Type", "application/json")
			switch step {
			case "multipage":
				if r.URL.Query().Get("pageToken") == "" {
					w.Header().Set("ETag", `"mp-etag"`)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"nextPageToken": "p2",
						"items": []map[string]any{{
							"id": "e1", "summary": "P1",
							"start": map[string]string{"dateTime": "2026-06-01T10:00:00Z"},
							"end":   map[string]string{"dateTime": "2026-06-01T11:00:00Z"},
						}},
					})
				} else {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"items": []map[string]any{{
							"id": "e2", "summary": "P2",
							"start": map[string]string{"dateTime": "2026-06-01T12:00:00Z"},
							"end":   map[string]string{"dateTime": "2026-06-01T13:00:00Z"},
						}},
					})
				}
			case "corrupt304":
				if r.Header.Get("If-None-Match") != "" {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("ETag", `"fresh-etag"`)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{{
						"id": "e-fresh", "summary": "Fresh",
						"start": map[string]string{"dateTime": "2026-06-01T14:00:00Z"},
						"end":   map[string]string{"dateTime": "2026-06-01T15:00:00Z"},
					}},
				})
			}
		}))
		defer srv.Close()

		origBase := BaseURL
		BaseURL = srv.URL
		defer func() { BaseURL = origBase }()

		cacheDir := t.TempDir()
		tok := &Token{AccessToken: "tok", AccountEmail: "u@example.com"}
		cal := model.CalendarSource{ID: "gcal-reg", Name: "Reg", Kind: "google", AccountEmail: "u@example.com", CalendarID: "primary"}
		wStart := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		wEnd := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)

		if _, _, err := FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, cacheDir); err != nil {
			t.Fatalf("multipage fetch failed: %v", err)
		}
		if sawTimeMin != "2026-05-31T00:00:00Z" {
			t.Fatalf("expected timeMin 24h before startOfUTCDay (2026-05-31T00:00:00Z), got %q", sawTimeMin)
		}
		entries, _ := os.ReadDir(cacheDir)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".meta.json") {
				b, _ := os.ReadFile(filepath.Join(cacheDir, e.Name()))
				var m eventsCacheMeta
				_ = json.Unmarshal(b, &m)
				if m.ETag != "" {
					t.Fatalf("expected empty ETag for multipage response, got %q", m.ETag)
				}
				m.ETag = `"stale-etag"`
				encoded, _ := json.Marshal(m)
				_ = os.WriteFile(filepath.Join(cacheDir, e.Name()), encoded, 0o600)
			} else if strings.HasSuffix(e.Name(), ".json") {
				_ = os.WriteFile(filepath.Join(cacheDir, e.Name()), []byte("{corrupt"), 0o600)
			}
		}

		sawIfNoneMatch = nil
		step = "corrupt304"
		ev, hit, err := FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, cacheDir)
		if err != nil {
			t.Fatalf("corrupt cache 304 retry failed: %v", err)
		}
		if hit || len(ev) != 1 || ev[0].Title != "Fresh" {
			t.Fatalf("unexpected retry result: hit=%v ev=%+v", hit, ev)
		}
		if !reflect.DeepEqual(sawIfNoneMatch, []string{`"stale-etag"`, ""}) {
			t.Fatalf("expected 304 retry without If-None-Match, got %v", sawIfNoneMatch)
		}

		if p, _ := classifyConference("", "https://evil-zoom.us.attacker.com/j/123"); p != "other" {
			t.Fatalf("expected spoofed zoom host classified as other, got %q", p)
		}
		if p, _ := classifyConference("", "https://notzoom.us/j/123"); p != "other" {
			t.Fatalf("expected suffix spoof host classified as other, got %q", p)
		}
		if p, _ := classifyConference("", "https://us02web.zoom.us/j/123"); p != "zoom" {
			t.Fatalf("expected subdomain zoom host classified as zoom, got %q", p)
		}
		if p, _ := classifyConference("", "https://meet.google.com/abc"); p != "google-meet" {
			t.Fatalf("expected exact meet host classified as google-meet, got %q", p)
		}
	})
}

func TestAPIRequestsSendFieldsParam(t *testing.T) {
	var calendarListGot, eventsListGot string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/users/me/calendarList":
			calendarListGot = r.URL.Query().Get("fields")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case "/calendars/primary/events":
			eventsListGot = r.URL.Query().Get("fields")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	origBase := BaseURL
	BaseURL = srv.URL
	defer func() { BaseURL = origBase }()

	tok := &Token{AccessToken: "tok", AccountEmail: "u@example.com"}
	if _, err := ListCalendars(context.Background(), srv.Client(), tok); err != nil {
		t.Fatalf("ListCalendars failed: %v", err)
	}
	if calendarListGot != calendarListFields {
		t.Fatalf("calendarList fields = %q, want %q", calendarListGot, calendarListFields)
	}

	cal := model.CalendarSource{ID: "gcal", Name: "Main", Kind: "google", AccountEmail: "u@example.com", CalendarID: "primary"}
	wStart := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC)
	if _, _, err := FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, t.TempDir()); err != nil {
		t.Fatalf("FetchEventsCached failed: %v", err)
	}
	if eventsListGot != eventsListFields {
		t.Fatalf("events.list fields = %q, want %q", eventsListGot, eventsListFields)
	}
}

func TestFetchEventsCachedSkipsRewriteOnIdenticalPayload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"same-etag"`)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{
					"id":      "ev-1",
					"summary": "Unchanged",
					"start":   map[string]string{"dateTime": "2026-06-01T15:00:00Z"},
					"end":     map[string]string{"dateTime": "2026-06-01T16:00:00Z"},
				},
			},
		})
	}))
	defer srv.Close()

	origBase := BaseURL
	BaseURL = srv.URL
	defer func() { BaseURL = origBase }()

	cacheDir := t.TempDir()
	tok := &Token{AccessToken: "tok", AccountEmail: "me@example.com"}
	cal := model.CalendarSource{ID: "gcal-same", Name: "Same", Kind: "google", AccountEmail: "me@example.com", CalendarID: "primary"}
	wStart := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	wEnd := time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC)

	if _, _, err := FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, cacheDir); err != nil {
		t.Fatalf("initial fetch failed: %v", err)
	}

	past := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 cache files, got %v (err=%v)", entries, err)
	}
	type fileStamp struct {
		path    string
		modTime time.Time
		ino     uint64
	}
	var before []fileStamp
	for _, entry := range entries {
		p := filepath.Join(cacheDir, entry.Name())
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		before = append(before, fileStamp{path: p, modTime: info.ModTime(), ino: st.Ino})
	}

	if _, _, err := FetchEventsCached(context.Background(), srv.Client(), tok, cal, wStart, wEnd, cacheDir); err != nil {
		t.Fatalf("second fetch failed: %v", err)
	}

	for _, b := range before {
		info, err := os.Stat(b.path)
		if err != nil {
			t.Fatalf("stat %s: %v", b.path, err)
		}
		st := info.Sys().(*syscall.Stat_t)
		if !info.ModTime().Equal(b.modTime) || st.Ino != b.ino {
			t.Fatalf("cache file %s was rewritten on identical payload: before=(%v,%d) after=(%v,%d)",
				b.path, b.modTime, b.ino, info.ModTime(), st.Ino)
		}
	}
}
