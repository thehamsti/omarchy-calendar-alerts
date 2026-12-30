package routing

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/config"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

func envWith(bins ...string) Env {
	allowed := make(map[string]bool, len(bins))
	for _, b := range bins {
		allowed[b] = true
	}
	return Env{
		LookPath: func(file string) (string, error) {
			if allowed[file] {
				return "/usr/bin/" + file, nil
			}
			return "", errors.New("not found")
		},
	}
}

func writeJSON(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverAccountsSingleProfileMultiAccount(t *testing.T) {
	root := t.TempDir()
	chromeDir := filepath.Join(root, "google-chrome")

	writeJSON(t, filepath.Join(chromeDir, "Local State"), `{
		"profile": {
			"last_used": "Default",
			"info_cache": {
				"Default": {
					"name": "John",
					"user_name": "alex.personal@gmail.com",
					"hosted_domain": "NO_HOSTED_DOMAIN"
				}
			}
		}
	}`)
	writeJSON(t, filepath.Join(chromeDir, "Default", "Preferences"), `{
		"account_info": [
			{"email": "alex.personal@gmail.com", "hd": "NO_HOSTED_DOMAIN", "gaia": "secret-gaia-1"},
			{"email": "alex.rivera@company.com", "hd": "company.com", "gaia": "secret-gaia-2"},
			{"email": "john@hamsti.dev", "hd": "hamsti.dev"},
			{"email": "ALEX.PERSONAL@gmail.com", "hd": ""},
			{"email": "ops@company.com", "hd": "company.com"}
		]
	}`)

	accounts := DiscoverAccounts(root, "google-chrome-stable")
	if len(accounts) != 4 {
		t.Fatalf("got %d accounts, want 4: %+v", len(accounts), accounts)
	}

	var foundWork *model.DiscoveredAccount
	for i := range accounts {
		a := &accounts[i]
		if a.ProfileCount != 1 {
			t.Fatalf("ProfileCount = %d, want 1", a.ProfileCount)
		}
		if a.AccountCount != 4 {
			t.Fatalf("AccountCount = %d, want 4", a.AccountCount)
		}
		if !a.IsDefaultLaunch {
			t.Fatal("IsDefaultLaunch = false, want true")
		}
		if a.Email == "alex.personal@gmail.com" {
			if !a.IsPrimary || a.HostedDomain != "" {
				t.Fatalf("primary account mismatch: %+v", *a)
			}
		}
		if a.Email == "alex.rivera@company.com" {
			foundWork = a
		}
	}
	if foundWork == nil || foundWork.HostedDomain != "company.com" || foundWork.IsPrimary {
		t.Fatalf("work account mismatch: %+v", foundWork)
	}
}

func TestSingleProfileChromeUsesAuthUserWithoutProfileFlag(t *testing.T) {
	cfg := config.DefaultConfig()
	accounts := []model.DiscoveredAccount{
		{Email: "alex.personal@gmail.com", Browser: "google-chrome-stable", BrowserName: "Google Chrome", ProfileDir: "Default", IsPrimary: true, ProfileCount: 1, AccountCount: 4, IsDefaultLaunch: true},
		{Email: "alex.rivera@company.com", HostedDomain: "company.com", Browser: "google-chrome-stable", BrowserName: "Google Chrome", ProfileDir: "Default", IsPrimary: false, ProfileCount: 1, AccountCount: 4, IsDefaultLaunch: true},
		{Email: "a@example.com", Browser: "google-chrome-stable", BrowserName: "Google Chrome", ProfileDir: "Default", ProfileCount: 1, AccountCount: 4, IsDefaultLaunch: true},
		{Email: "b@example.com", Browser: "google-chrome-stable", BrowserName: "Google Chrome", ProfileDir: "Default", ProfileCount: 1, AccountCount: 4, IsDefaultLaunch: true},
	}

	plan, err := ResolveRouteWithEnv(
		"https://meet.google.com/abc-defg-hij?authuser=0&hs=122",
		"alex.rivera@company.com",
		nil,
		cfg,
		accounts,
		"google-chrome-stable",
		envWith("omarchy-launch-browser", "omarchy-cmd-browser-handoff"),
	)
	if err != nil {
		t.Fatalf("ResolveRouteWithEnv err = %v", err)
	}
	if plan.UseProfileFlag {
		t.Fatalf("UseProfileFlag = true, want false for single-profile Chrome: %+v", plan)
	}
	parsed, err := url.Parse(plan.FinalURL)
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Query()["authuser"]; !reflect.DeepEqual(got, []string{"alex.rivera@company.com"}) {
		t.Fatalf("authuser query = %v, want [alex.rivera@company.com]", got)
	}
	if parsed.Query().Get("hs") != "122" {
		t.Fatalf("lost existing query param hs in %q", plan.FinalURL)
	}
	if !reflect.DeepEqual(plan.Command, []string{"omarchy-launch-browser", plan.FinalURL}) {
		t.Fatalf("Command = %v, want [omarchy-launch-browser %s]", plan.Command, plan.FinalURL)
	}
	if plan.BadgeText != "alex.rivera@company.com · ?authuser" {
		t.Fatalf("BadgeText = %q", plan.BadgeText)
	}
}

func TestMultiProfileChromeUsesProfileFlagAndAuthUser(t *testing.T) {
	cfg := config.DefaultConfig()
	accounts := []model.DiscoveredAccount{
		{Email: "alex.personal@gmail.com", Browser: "google-chrome-stable", BrowserName: "Google Chrome", ProfileDir: "Default", ProfileName: "Personal", IsPrimary: true, ProfileCount: 2, AccountCount: 1, IsDefaultLaunch: true},
		{Email: "alex.rivera@company.com", HostedDomain: "company.com", Browser: "google-chrome-stable", BrowserName: "Google Chrome", ProfileDir: "Profile 1", ProfileName: "Work", IsPrimary: true, ProfileCount: 2, AccountCount: 1, IsDefaultLaunch: true},
	}

	plan, err := ResolveRouteWithEnv(
		"https://meet.google.com/xyz-abcd-efg",
		"alex.rivera@company.com",
		nil,
		cfg,
		accounts,
		"google-chrome-stable",
		envWith("omarchy-launch-browser", "omarchy-cmd-browser-handoff"),
	)
	if err != nil {
		t.Fatalf("ResolveRouteWithEnv err = %v", err)
	}
	if !plan.UseProfileFlag {
		t.Fatalf("UseProfileFlag = false, want true for multi-profile Chrome: %+v", plan)
	}
	if plan.ProfileDir != "Profile 1" {
		t.Fatalf("ProfileDir = %q, want Profile 1", plan.ProfileDir)
	}
	wantCmd := []string{"omarchy-cmd-browser-handoff", "google-chrome-stable", "--profile-directory=Profile 1", plan.FinalURL}
	if !reflect.DeepEqual(plan.Command, wantCmd) {
		t.Fatalf("Command = %v, want %v", plan.Command, wantCmd)
	}
	if plan.BadgeText != "alex.rivera@company.com · Profile 1 + ?authuser" {
		t.Fatalf("BadgeText = %q", plan.BadgeText)
	}
}

func TestGoogleRedirectUnwrapAndMeetingExtraction(t *testing.T) {
	wrapped := "https://www.google.com/url?q=https://meet.google.com/abc-defg-hij&sa=D"
	if got := UnwrapRedirectURL(wrapped); got != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("UnwrapRedirectURL(google) = %q", got)
	}

	safeLink := "https://nam04.safelinks.protection.outlook.com/?url=https%3A%2F%2Fteams.microsoft.com%2Fl%2Fmeetup-join%2F123&data=abc"
	if got := UnwrapRedirectURL(safeLink); got != "https://teams.microsoft.com/l/meetup-join/123" {
		t.Fatalf("UnwrapRedirectURL(safelinks) = %q", got)
	}

	link := ExtractMeetingLink("", "", "", "Join here (https://www.google.com/url?q=https%3A%2F%2Fmeet.google.com%2Fabc-defg-hij).")
	if link == nil || link.Provider != "google-meet" || link.URL != "https://meet.google.com/abc-defg-hij" || link.Source != "description" {
		t.Fatalf("ExtractMeetingLink = %+v", link)
	}

	cfg := config.DefaultConfig()
	plan, err := ResolveRouteWithEnv(wrapped, "alex.rivera@company.com", nil, cfg, nil, "google-chrome-stable", envWith())
	if err != nil {
		t.Fatal(err)
	}
	if plan.FinalURL != "https://meet.google.com/abc-defg-hij?authuser=alex.rivera%40company.com" {
		t.Fatalf("FinalURL = %q", plan.FinalURL)
	}
}

func TestZoomAndTeamsSkipAuthUserButKeepMultiProfile(t *testing.T) {
	cfg := config.DefaultConfig()
	accounts := []model.DiscoveredAccount{
		{Email: "alex.personal@gmail.com", Browser: "google-chrome-stable", BrowserName: "Google Chrome", ProfileDir: "Default", ProfileCount: 2, AccountCount: 1, IsDefaultLaunch: true},
		{Email: "alex.rivera@company.com", Browser: "google-chrome-stable", BrowserName: "Google Chrome", ProfileDir: "Profile 1", ProfileCount: 2, AccountCount: 1, IsDefaultLaunch: true},
	}

	for _, raw := range []string{
		"https://us02web.zoom.us/j/123456789?pwd=xyz",
		"https://teams.microsoft.com/l/meetup-join/19%3ameeting_abc/0",
	} {
		plan, err := ResolveRouteWithEnv(raw, "alex.rivera@company.com", nil, cfg, accounts, "google-chrome-stable", envWith())
		if err != nil {
			t.Fatalf("ResolveRouteWithEnv(%q) err = %v", raw, err)
		}
		if plan.FinalURL != raw {
			t.Fatalf("non-Google URL mutated: got %q, want %q", plan.FinalURL, raw)
		}
		if !plan.UseProfileFlag || plan.ProfileDir != "Profile 1" {
			t.Fatalf("expected multi-profile routing for %q, got %+v", raw, plan)
		}
		wantCmd := []string{"google-chrome-stable", "--profile-directory=Profile 1", raw}
		if !reflect.DeepEqual(plan.Command, wantCmd) {
			t.Fatalf("Command = %v, want %v", plan.Command, wantCmd)
		}
	}
}

func TestAccountChooserAndWorkspacePathStripping(t *testing.T) {
	got, kind := RewriteGoogleURL("https://calendar.google.com/calendar/u/0/r/eventedit?eid=abc&authuser=0", "work@company.com", "account_chooser")
	if kind != "account_chooser" {
		t.Fatalf("kind = %q, want account_chooser", kind)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "accounts.google.com" || u.Path != "/AccountChooser" {
		t.Fatalf("unexpected chooser URL: %q", got)
	}
	if u.Query().Get("Email") != "work@company.com" {
		t.Fatalf("Email = %q", u.Query().Get("Email"))
	}
	if cont := u.Query().Get("continue"); cont != "https://calendar.google.com/calendar/r/eventedit?eid=abc" {
		t.Fatalf("continue = %q", cont)
	}

	docsGot, docsKind := RewriteGoogleURL("https://docs.google.com/document/u/2/d/doc123/edit?authuser=2", "work@company.com", "authuser")
	if docsKind != "authuser" || docsGot != "https://docs.google.com/document/d/doc123/edit?authuser=work%40company.com" {
		t.Fatalf("docs rewrite = (%q, %q)", docsGot, docsKind)
	}

	noneGot, noneKind := RewriteGoogleURL("https://meet.google.com/abc-defg-hij", "work@company.com", "none")
	if noneKind != "" || noneGot != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("none rewrite = (%q, %q)", noneGot, noneKind)
	}
}

func TestIsSafeURLAndNativeSchemes(t *testing.T) {
	safe := []string{
		"https://meet.google.com/abc-defg-hij",
		"http://localhost:8080/call",
		"zoommtg://zoom.us/join?confno=123",
		"slack://channel?team=T1&id=C1",
		"msteams://l/meetup-join/abc",
		"webex://meet/foo",
	}
	for _, s := range safe {
		if !IsSafeURL(s) {
			t.Fatalf("IsSafeURL(%q) = false, want true", s)
		}
	}

	unsafe := []string{
		"",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"data:text/html,<script>alert(1)</script>",
		"https://user:pass@meet.google.com/abc-defg-hij",
		"https://meet.google.com/abc\ndef",
		"https://meet.google.com/abc def",
		"https:///no-host",
	}
	for _, u := range unsafe {
		if IsSafeURL(u) {
			t.Fatalf("IsSafeURL(%q) = true, want false", u)
		}
		if _, err := ResolveRoute(u, "", nil, config.DefaultConfig(), nil, "google-chrome-stable"); err == nil {
			t.Fatalf("ResolveRoute(%q) succeeded, want error", u)
		}
	}

	native, err := ResolveRoute("zoommtg://zoom.us/join?confno=123", "me@example.com", nil, config.DefaultConfig(), nil, "google-chrome-stable")
	if err != nil {
		t.Fatalf("ResolveRoute(zoommtg) err = %v", err)
	}
	if !native.UseNativeHandler || !reflect.DeepEqual(native.Command, []string{"xdg-open", "zoommtg://zoom.us/join?confno=123"}) {
		t.Fatalf("native route mismatch: %+v", native)
	}
}

func TestClassifyAllMeetingProviders(t *testing.T) {
	cases := []struct {
		url      string
		provider string
	}{
		{"https://meet.google.com/abc-defg-hij", "google-meet"},
		{"https://us02web.zoom.us/j/123456789", "zoom"},
		{"https://zoom.us/wc/join/12345", "zoom"},
		{"https://zoom.us/my/john", "zoom"},
		{"https://us02web.zoom.us/s/98765", "zoom"},
		{"zoomus://zoom.us/join?confno=123", "zoom"},
		{"https://teams.microsoft.com/l/meetup-join/19%3ameeting", "teams"},
		{"https://teams.live.com/meet/938475", "teams"},
		{"https://acme.webex.com/meet/john", "webex"},
		{"https://acme.webex.com/wbxmjs/joinservice/sites/acme", "webex"},
		{"https://app.slack.com/huddle/T123/C456", "slack"},
		{"https://meet.jit.si/my-room", "jitsi"},
		{"https://whereby.com/my-room", "whereby"},
		{"https://meet.around.co/r/abc", "around"},
		{"https://tuple.app/c/xyz", "tuple"},
		{"https://app.cal.com/video/abc123", "cal"},
		{"https://app.gather.town/app/abc/office", "gather"},
		{"https://chime.aws/1234567890", "chime"},
	}

	for _, tc := range cases {
		got := ClassifyMeetingURL(tc.url)
		if got == nil || got.Provider != tc.provider {
			t.Fatalf("ClassifyMeetingURL(%q) = %+v, want provider %q", tc.url, got, tc.provider)
		}
	}

	if got := ClassifyMeetingURL("https://meet.google.com/"); got != nil {
		t.Fatalf("expected root meet.google.com not to classify as meeting, got %+v", got)
	}
}

func TestRouteOverridePrecedence(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.DomainRoutes = map[string]model.RoutingOverride{
		"company.com": {Browser: "brave", BrowserProfile: "Profile 2"},
	}
	cfg.AccountRoutes = map[string]model.RoutingOverride{
		"alex.rivera@company.com": {Browser: "chromium", BrowserProfile: "Profile 3"},
	}
	cal := &model.CalendarSource{
		AccountEmail:   "alex.rivera@company.com",
		Browser:        "google-chrome-stable",
		BrowserProfile: "Profile 9",
	}

	plan, err := ResolveRouteWithEnv("https://meet.google.com/abc-defg-hij", "", cal, cfg, nil, "firefox", envWith())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Browser != "google-chrome-stable" || plan.ProfileDir != "Profile 9" || !plan.UseProfileFlag {
		t.Fatalf("calendar override should win: %+v", plan)
	}

	plan, err = ResolveRouteWithEnv("https://meet.google.com/abc-defg-hij", "alex.rivera@company.com", nil, cfg, nil, "firefox", envWith())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Browser != "chromium" || plan.ProfileDir != "Profile 3" {
		t.Fatalf("account override should win over domain: %+v", plan)
	}

	plan, err = ResolveRouteWithEnv("https://meet.google.com/abc-defg-hij", "other@company.com", nil, cfg, nil, "firefox", envWith())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Browser != "brave" || plan.ProfileDir != "Profile 2" {
		t.Fatalf("domain override should apply: %+v", plan)
	}
}

func TestParseMimeAppsAndEnrichEvent(t *testing.T) {
	dir := t.TempDir()
	mime := "[Added Associations]\nx-scheme-handler/https=ignored.desktop;\n\n[Default Applications]\nx-scheme-handler/https=omarchy-browser.desktop;google-chrome.desktop;\n"
	if err := os.WriteFile(filepath.Join(dir, "mimeapps.list"), []byte(mime), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := parseMimeAppsDefaultHTTPS(dir); got != "google-chrome.desktop" {
		t.Fatalf("parseMimeAppsDefaultHTTPS = %q, want google-chrome.desktop", got)
	}

	ev := &model.Event{
		Title:        "Standup",
		AccountEmail: "alex.rivera@company.com",
		Location:     "https://meet.google.com/abc-defg-hij.",
		HTMLURL:      "https://calendar.google.com/calendar/u/0/r/eventedit?eid=123",
	}
	EnrichEvent(ev, nil, config.DefaultConfig(), nil, "google-chrome-stable")
	if ev.Meeting == nil || ev.Meeting.Provider != "google-meet" || ev.Meeting.URL != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("EnrichEvent meeting = %+v", ev.Meeting)
	}
	if ev.Route == nil || ev.Route.FinalURL != "https://meet.google.com/abc-defg-hij?authuser=alex.rivera%40company.com" {
		t.Fatalf("EnrichEvent route = %+v", ev.Route)
	}

	openPlan, err := ResolveEventOpenRoute(ev, nil, config.DefaultConfig(), nil, "google-chrome-stable")
	if err != nil {
		t.Fatal(err)
	}
	if openPlan.FinalURL != "https://calendar.google.com/calendar/r/eventedit?authuser=alex.rivera%40company.com&eid=123" {
		t.Fatalf("ResolveEventOpenRoute FinalURL = %q", openPlan.FinalURL)
	}
}

func TestRoutingAuditRegressions(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.DomainRoutes = map[string]model.RoutingOverride{
		"company.com": {
			Browser:         "brave",
			GoogleRouting:   "account_chooser",
			OpenAsAppWindow: true,
		},
	}
	cal := &model.CalendarSource{
		AccountEmail:   "alex.rivera@company.com",
		BrowserProfile: "Profile 9",
	}
	plan, err := ResolveRouteWithEnv("https://meet.google.com/abc-defg-hij", "", cal, cfg, nil, "firefox", envWith())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Browser != "brave" || plan.ProfileDir != "Profile 9" || !plan.UseProfileFlag {
		t.Fatalf("expected calendar profile merged onto domain browser override, got %+v", plan)
	}
	if !reflect.DeepEqual(plan.Command, []string{"brave", "--profile-directory=Profile 9", "--app=" + plan.FinalURL}) {
		t.Fatalf("expected merged OpenAsAppWindow + GoogleRouting command, got %v", plan.Command)
	}
	if !reflect.DeepEqual(plan.BadgeText, "alex.rivera@company.com · Profile 9 + chooser") {
		t.Fatalf("unexpected BadgeText %q", plan.BadgeText)
	}

	accounts := []model.DiscoveredAccount{
		{Email: "other@gmail.com", Browser: "google-chrome-stable", ProfileDir: "Profile 5", ProfileCount: 2, AccountCount: 1},
		{Email: "exact@gmail.com", Browser: "chromium", ProfileDir: "Profile 2", ProfileCount: 2, AccountCount: 1},
	}
	noDomainFallback, err := ResolveRouteWithEnv("https://meet.google.com/abc-defg-hij", "stranger@gmail.com", nil, config.DefaultConfig(), accounts, "firefox", envWith())
	if err != nil {
		t.Fatal(err)
	}
	if noDomainFallback.Browser != "firefox" || noDomainFallback.ProfileDir != "" {
		t.Fatalf("expected gmail.com excluded from domain-only fallback, got %+v", noDomainFallback)
	}
	exactGmail, err := ResolveRouteWithEnv("https://meet.google.com/abc-defg-hij", "exact@gmail.com", nil, config.DefaultConfig(), accounts, "firefox", envWith())
	if err != nil {
		t.Fatal(err)
	}
	if exactGmail.Browser != "chromium" || exactGmail.ProfileDir != "Profile 2" {
		t.Fatalf("expected exact gmail match to still work, got %+v", exactGmail)
	}

	mailGot, mailKind := RewriteGoogleURL("https://mail.google.com/mail/u/2/?authuser=2#inbox", "work@company.com", "authuser")
	if mailKind != "authuser" || mailGot != "https://mail.google.com/mail/?authuser=work%40company.com#inbox" {
		t.Fatalf("mail.google.com rewrite = (%q, %q)", mailGot, mailKind)
	}

	if got := ClassifyMeetingURL("https://teams.microsoft.com/meet/123456789?p=abc"); got == nil || got.Provider != "teams" {
		t.Fatalf("expected teams.microsoft.com/meet/<id> classified as teams, got %+v", got)
	}
	if got := ClassifyMeetingURL("https://teams.microsoft.com/meet/"); got != nil {
		t.Fatalf("expected empty teams /meet/ not classified, got %+v", got)
	}
}

func TestDiscoverAccountsCachedHitAndInvalidation(t *testing.T) {
	root := t.TempDir()
	chromeDir := filepath.Join(root, "google-chrome")
	localStatePath := filepath.Join(chromeDir, "Local State")
	prefsPath := filepath.Join(chromeDir, "Default", "Preferences")
	cacheDir := filepath.Join(t.TempDir(), "state")
	cachePath := filepath.Join(cacheDir, "accounts-cache.json")

	localStateContent := `{
		"profile": {
			"last_used": "Default",
			"info_cache": {
				"Default": {
					"name": "John",
					"user_name": "alice@example.com",
					"hosted_domain": "example.com"
				}
			}
		}
	}`
	prefsContent := `{"account_info":[{"email":"alice@example.com","hd":"example.com"}]}`
	writeJSON(t, localStatePath, localStateContent)
	writeJSON(t, prefsPath, prefsContent)

	initial := DiscoverAccountsCached(root, "google-chrome-stable", cachePath)
	if len(initial) != 1 || initial[0].Email != "alice@example.com" {
		t.Fatalf("initial accounts = %+v, want [alice@example.com]", initial)
	}

	dirInfo, err := os.Stat(cacheDir)
	if err != nil {
		t.Fatalf("stat cache dir: %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("cache dir perm = %o, want 0700", dirInfo.Mode().Perm())
	}
	cacheInfo, err := os.Stat(cachePath)
	if err != nil {
		t.Fatalf("stat cache file: %v", err)
	}
	if cacheInfo.Mode().Perm() != 0o600 {
		t.Fatalf("cache file perm = %o, want 0600", cacheInfo.Mode().Perm())
	}

	origStateInfo, err := os.Stat(localStatePath)
	if err != nil {
		t.Fatal(err)
	}
	corruptSameSize := strings.Repeat("x", len(localStateContent))
	if err := os.WriteFile(localStatePath, []byte(corruptSameSize), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(localStatePath, origStateInfo.ModTime(), origStateInfo.ModTime()); err != nil {
		t.Fatal(err)
	}

	cachedHit := DiscoverAccountsCached(root, "google-chrome-stable", cachePath)
	if len(cachedHit) != 1 || cachedHit[0].Email != "alice@example.com" {
		t.Fatalf("expected cache hit without re-reading Local State, got %+v", cachedHit)
	}

	if err := os.WriteFile(localStatePath, []byte(localStateContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(localStatePath, origStateInfo.ModTime(), origStateInfo.ModTime()); err != nil {
		t.Fatal(err)
	}

	updatedPrefs := `{"account_info":[{"email":"alice@example.com","hd":"example.com"},{"email":"bob@company.com","hd":"company.com"}]}`
	if err := os.WriteFile(prefsPath, []byte(updatedPrefs), 0o600); err != nil {
		t.Fatal(err)
	}
	invalidated := DiscoverAccountsCached(root, "google-chrome-stable", cachePath)
	if len(invalidated) != 2 {
		t.Fatalf("expected cache invalidated after Preferences size/content change, got %+v", invalidated)
	}

	sameSizePrefs := strings.Replace(updatedPrefs, "bob@company.com", "eve@company.com", 1)
	if len(sameSizePrefs) != len(updatedPrefs) {
		t.Fatalf("test setup error: expected equal length preferences JSON")
	}
	if err := os.WriteFile(prefsPath, []byte(sameSizePrefs), 0o600); err != nil {
		t.Fatal(err)
	}
	futureTime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(prefsPath, futureTime, futureTime); err != nil {
		t.Fatal(err)
	}
	mtimeInvalidated := DiscoverAccountsCached(root, "google-chrome-stable", cachePath)
	if len(mtimeInvalidated) != 2 || mtimeInvalidated[1].Email != "eve@company.com" {
		t.Fatalf("expected cache invalidated after Preferences mtime change, got %+v", mtimeInvalidated)
	}

	rawCache, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	var payload accountsCacheFile
	if err := json.Unmarshal(rawCache, &payload); err != nil {
		t.Fatal(err)
	}
	payload.UpdatedAt = time.Now().UTC().Add(-11 * time.Minute)
	staleBytes, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, staleBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prefsPath, []byte(prefsContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(prefsPath, futureTime, futureTime); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localStatePath, []byte(strings.Repeat("x", len(localStateContent))), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(localStatePath, origStateInfo.ModTime(), origStateInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	ttlExpired := DiscoverAccountsCached(root, "google-chrome-stable", cachePath)
	if len(ttlExpired) != 0 {
		t.Fatalf("expected TTL-expired cache to re-read Local State, got %+v", ttlExpired)
	}
}

func TestDetectDefaultBrowserMimeAppsFastPath(t *testing.T) {
	binDir := t.TempDir()
	sentinel := filepath.Join(binDir, "subprocess-ran")
	stubScript := "#!/bin/sh\necho ran > " + sentinel + "\necho firefox.desktop\n"
	if err := os.WriteFile(filepath.Join(binDir, "omarchy-cmd-default-browser"), []byte(stubScript), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	t.Run("prefers https over http and skips subprocess", func(t *testing.T) {
		cfgDir := t.TempDir()
		mime := "[Default Applications]\nx-scheme-handler/http=brave-browser.desktop;\nx-scheme-handler/https=omarchy-browser.desktop;google-chrome.desktop;\n"
		if err := os.WriteFile(filepath.Join(cfgDir, "mimeapps.list"), []byte(mime), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("XDG_CONFIG_HOME", cfgDir)

		id, bin := DetectDefaultBrowser()
		if id != "google-chrome.desktop" || bin != "google-chrome-stable" {
			t.Fatalf("got (%q, %q), want (google-chrome.desktop, google-chrome-stable)", id, bin)
		}
		if _, err := os.Stat(sentinel); err == nil {
			t.Fatal("expected omarchy-cmd-default-browser NOT executed when mimeapps.list matched")
		}
	})

	t.Run("falls back to http when https only omarchy-browser", func(t *testing.T) {
		cfgDir := t.TempDir()
		mime := "[Default Applications]\nx-scheme-handler/https=omarchy-browser.desktop;\nx-scheme-handler/http=omarchy-browser.desktop;chromium.desktop;\n"
		if err := os.WriteFile(filepath.Join(cfgDir, "mimeapps.list"), []byte(mime), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("XDG_CONFIG_HOME", cfgDir)

		id, bin := DetectDefaultBrowser()
		if id != "chromium.desktop" || bin != "chromium" {
			t.Fatalf("got (%q, %q), want (chromium.desktop, chromium)", id, bin)
		}
		if _, err := os.Stat(sentinel); err == nil {
			t.Fatal("expected omarchy-cmd-default-browser NOT executed when http fallback matched")
		}
	})

	t.Run("falls back to subprocess when mimeapps has unmapped desktop id", func(t *testing.T) {
		cfgDir := t.TempDir()
		mime := "[Default Applications]\nx-scheme-handler/https=unknown-browser.desktop;\n"
		if err := os.WriteFile(filepath.Join(cfgDir, "mimeapps.list"), []byte(mime), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("XDG_CONFIG_HOME", cfgDir)

		id, bin := DetectDefaultBrowser()
		if id != "firefox.desktop" || bin != "firefox" {
			t.Fatalf("got (%q, %q), want (firefox.desktop, firefox)", id, bin)
		}
		if _, err := os.Stat(sentinel); err != nil {
			t.Fatalf("expected fallback subprocess to execute, stat err = %v", err)
		}
	})
}
