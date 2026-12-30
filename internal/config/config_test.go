package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

func TestDefaultPaths(t *testing.T) {
	t.Setenv("OMARCHY_CALENDAR_CONFIG", "")
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-cfg")
	t.Setenv("XDG_STATE_HOME", "/tmp/xdg-state")

	if got, want := DefaultConfigPath(), "/tmp/xdg-cfg/omarchy-calendar-alerts/config.json"; got != want {
		t.Fatalf("DefaultConfigPath() = %q, want %q", got, want)
	}
	if got, want := DefaultStateDir(), "/tmp/xdg-state/omarchy-calendar-alerts"; got != want {
		t.Fatalf("DefaultStateDir() = %q, want %q", got, want)
	}

	t.Setenv("OMARCHY_CALENDAR_CONFIG", "/custom/config.json")
	t.Setenv("OMARCHY_CALENDAR_STATE_DIR", "/custom/state")

	if got, want := DefaultConfigPath(), "/custom/config.json"; got != want {
		t.Fatalf("DefaultConfigPath() override = %q, want %q", got, want)
	}
	if got, want := DefaultStateDir(), "/custom/state"; got != want {
		t.Fatalf("DefaultStateDir() override = %q, want %q", got, want)
	}
}

func TestDefaultConfigValues(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Version != 1 {
		t.Fatalf("Version = %d, want 1", cfg.Version)
	}
	if cfg.SyncIntervalSeconds != 300 {
		t.Fatalf("SyncIntervalSeconds = %d, want 300", cfg.SyncIntervalSeconds)
	}
	if cfg.LookaheadHours != 36 {
		t.Fatalf("LookaheadHours = %d, want 36", cfg.LookaheadHours)
	}
	if !reflect.DeepEqual(cfg.DefaultAlertMinutes, []int{10, 2, 0}) {
		t.Fatalf("DefaultAlertMinutes = %v, want [10 2 0]", cfg.DefaultAlertMinutes)
	}
	if !cfg.RespectValarm {
		t.Fatal("RespectValarm = false, want true")
	}
	if cfg.IncludeAllDay {
		t.Fatal("IncludeAllDay = true, want false")
	}
	if !cfg.IgnoreDeclined {
		t.Fatal("IgnoreDeclined = false, want true")
	}
	if cfg.GoogleRoutingMode != "authuser" {
		t.Fatalf("GoogleRoutingMode = %q, want %q", cfg.GoogleRoutingMode, "authuser")
	}
	if cfg.PlaySound {
		t.Fatal("PlaySound = true, want false")
	}
	if cfg.Calendars == nil || len(cfg.Calendars) != 0 {
		t.Fatalf("Calendars = %#v, want empty non-nil slice", cfg.Calendars)
	}
}

func TestLoadMissingAndPartialDefaults(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")

	cfg, exists, err := Load(missing)
	if err != nil {
		t.Fatalf("Load(missing) err = %v", err)
	}
	if exists {
		t.Fatal("Load(missing) exists = true, want false")
	}
	if cfg.SyncIntervalSeconds != 300 || cfg.GoogleRoutingMode != "authuser" {
		t.Fatalf("Load(missing) did not return defaults: %+v", cfg)
	}

	partial := filepath.Join(dir, "partial.json")
	if err := os.WriteFile(partial, []byte(`{"respectValarm": false, "includeAllDay": true, "ignoreDeclined": false, "playSound": true, "defaultAlertMinutes": []}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, exists, err = Load(partial)
	if err != nil {
		t.Fatalf("Load(partial) err = %v", err)
	}
	if !exists {
		t.Fatal("Load(partial) exists = false, want true")
	}
	if cfg.RespectValarm {
		t.Fatal("expected explicit respectValarm=false to override default")
	}
	if !cfg.IncludeAllDay {
		t.Fatal("expected explicit includeAllDay=true to override default")
	}
	if cfg.IgnoreDeclined {
		t.Fatal("expected explicit ignoreDeclined=false to override default")
	}
	if !cfg.PlaySound {
		t.Fatal("expected explicit playSound=true to override default")
	}
	if cfg.DefaultAlertMinutes == nil || len(cfg.DefaultAlertMinutes) != 0 {
		t.Fatalf("expected explicit empty defaultAlertMinutes, got %#v", cfg.DefaultAlertMinutes)
	}
	if cfg.SyncIntervalSeconds != 300 || cfg.LookaheadHours != 36 || cfg.GoogleRoutingMode != "authuser" {
		t.Fatalf("omitted fields should keep defaults: %+v", cfg)
	}
}

func TestSavePermissionsAndRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "cfg")
	path := filepath.Join(dir, "config.json")

	cfg := DefaultConfig()
	cfg.PlaySound = true
	cfg.SelfEmails = []string{"user@example.com"}
	UpsertCalendar(&cfg, model.CalendarSource{
		Name:         "Work Calendar",
		Kind:         "google",
		AccountEmail: "alex.rivera@company.com",
		Enabled:      true,
	})

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save() err = %v", err)
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("dir perm = %o, want 700", perm)
	}

	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("file perm = %o, want 600", perm)
	}

	loaded, exists, err := Load(path)
	if err != nil {
		t.Fatalf("Load() err = %v", err)
	}
	if !exists {
		t.Fatal("expected config to exist after Save")
	}
	if !reflect.DeepEqual(loaded, cfg) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", loaded, cfg)
	}
	if entries, err := os.ReadDir(dir); err != nil {
		t.Fatal(err)
	} else {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".config-") {
				t.Fatalf("leftover temp file %q", e.Name())
			}
		}
	}
}

func TestEffectiveHelpersAndCalendarOps(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SelfEmails = []string{"Me@Example.com", "alt@example.com"}

	allDay := true
	ignoreDeclined := false
	cal := model.CalendarSource{
		Name:           "Acme Work",
		Kind:           "google",
		AccountEmail:   "Alex.Rivera@company.com",
		AlertMinutes:   []int{15, 5},
		IncludeAllDay:  &allDay,
		IgnoreDeclined: &ignoreDeclined,
		SelfEmails:     []string{"me@example.com", "alias@company.com"},
		Enabled:        true,
	}

	if got := EffectiveAlertMinutes(cfg, &cal); !reflect.DeepEqual(got, []int{15, 5}) {
		t.Fatalf("EffectiveAlertMinutes(cal) = %v, want [15 5]", got)
	}
	if got := EffectiveAlertMinutes(cfg, nil); !reflect.DeepEqual(got, []int{10, 2, 0}) {
		t.Fatalf("EffectiveAlertMinutes(nil) = %v, want [10 2 0]", got)
	}
	if !EffectiveIncludeAllDay(cfg, &cal) || EffectiveIncludeAllDay(cfg, nil) {
		t.Fatal("EffectiveIncludeAllDay mismatch")
	}
	if EffectiveIgnoreDeclined(cfg, &cal) || !EffectiveIgnoreDeclined(cfg, nil) {
		t.Fatal("EffectiveIgnoreDeclined mismatch")
	}
	wantSelf := []string{"me@example.com", "alt@example.com", "alex.rivera@company.com", "alias@company.com"}
	if got := EffectiveSelfEmails(cfg, &cal); !reflect.DeepEqual(got, wantSelf) {
		t.Fatalf("EffectiveSelfEmails = %v, want %v", got, wantSelf)
	}

	UpsertCalendar(&cfg, cal)
	if len(cfg.Calendars) != 1 || cfg.Calendars[0].ID != "acme-work" {
		t.Fatalf("UpsertCalendar did not slugify/insert: %+v", cfg.Calendars)
	}

	updated := cfg.Calendars[0]
	updated.Color = "#00ff00"
	UpsertCalendar(&cfg, updated)
	if len(cfg.Calendars) != 1 || cfg.Calendars[0].Color != "#00ff00" {
		t.Fatalf("UpsertCalendar did not update in place: %+v", cfg.Calendars)
	}

	if !RemoveCalendar(&cfg, "Acme Work") {
		t.Fatal("RemoveCalendar by name returned false")
	}
	if len(cfg.Calendars) != 0 {
		t.Fatalf("expected 0 calendars, got %d", len(cfg.Calendars))
	}
	if RemoveCalendar(&cfg, "missing") {
		t.Fatal("RemoveCalendar for missing returned true")
	}

	if got := Slugify("  Team Sync — Q4 / 2026!! "); got != "team-sync-q4-2026" {
		t.Fatalf("Slugify = %q, want %q", got, "team-sync-q4-2026")
	}
}

func TestMinSyncCooldown(t *testing.T) {
	tests := []struct {
		name     string
		interval int
		want     time.Duration
	}{
		{name: "unset defaults to 60s", interval: 0, want: 60 * time.Second},
		{name: "negative defaults to 60s", interval: -30, want: 60 * time.Second},
		{name: "clamps low to 15s", interval: 10, want: 15 * time.Second},
		{name: "boundary 30s gives 15s", interval: 30, want: 15 * time.Second},
		{name: "60s gives half", interval: 60, want: 30 * time.Second},
		{name: "90s gives half", interval: 90, want: 45 * time.Second},
		{name: "120s gives 60s", interval: 120, want: 60 * time.Second},
		{name: "300s caps at 60s", interval: 300, want: 60 * time.Second},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := model.Config{SyncIntervalSeconds: tc.interval}
			if got := MinSyncCooldown(cfg); got != tc.want {
				t.Fatalf("MinSyncCooldown(%d) = %s, want %s", tc.interval, got, tc.want)
			}
		})
	}
}

func TestLoadNormalizesRouteMapKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := `{
		"accountRoutes": {
			"  Alice@Example.COM ": {"browser": "brave", "browserProfile": "Profile 2"}
		},
		"domainRoutes": {
			"  Company.COM  ": {"browser": "chromium", "openAsAppWindow": true}
		}
	}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, exists, err := Load(path)
	if err != nil || !exists {
		t.Fatalf("Load failed: exists=%v err=%v", exists, err)
	}
	if ov, ok := cfg.AccountRoutes["alice@example.com"]; !ok || ov.Browser != "brave" || ov.BrowserProfile != "Profile 2" {
		t.Fatalf("expected normalized accountRoutes key, got %+v", cfg.AccountRoutes)
	}
	if ov, ok := cfg.DomainRoutes["company.com"]; !ok || ov.Browser != "chromium" || !ov.OpenAsAppWindow {
		t.Fatalf("expected normalized domainRoutes key, got %+v", cfg.DomainRoutes)
	}
}
