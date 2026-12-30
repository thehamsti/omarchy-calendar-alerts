package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

const appDirName = "omarchy-calendar-alerts"

func DefaultConfigPath() string {
	if override := strings.TrimSpace(os.Getenv("OMARCHY_CALENDAR_CONFIG")); override != "" {
		return override
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, appDirName, "config.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".config", appDirName, "config.json")
	}
	return filepath.Join(home, ".config", appDirName, "config.json")
}

func DefaultStateDir() string {
	if override := strings.TrimSpace(os.Getenv("OMARCHY_CALENDAR_STATE_DIR")); override != "" {
		return override
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdg != "" {
		return filepath.Join(xdg, appDirName)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".local", "state", appDirName)
	}
	return filepath.Join(home, ".local", "state", appDirName)
}

func DefaultConfig() model.Config {
	return model.Config{
		Version:             1,
		SyncIntervalSeconds: 300,
		LookaheadHours:      36,
		DefaultAlertMinutes: []int{10, 2, 0},
		RespectValarm:       true,
		IncludeAllDay:       false,
		IgnoreDeclined:      true,
		GoogleRoutingMode:   "authuser",
		PlaySound:           false,
		Calendars:           []model.CalendarSource{},
	}
}

type rawConfig struct {
	Version              *int                             `json:"version"`
	SyncIntervalSeconds  *int                             `json:"syncIntervalSeconds"`
	LookaheadHours       *int                             `json:"lookaheadHours"`
	DefaultAlertMinutes  *[]int                           `json:"defaultAlertMinutes"`
	RespectValarm        *bool                            `json:"respectValarm"`
	IncludeAllDay        *bool                            `json:"includeAllDay"`
	IgnoreDeclined       *bool                            `json:"ignoreDeclined"`
	GoogleRoutingMode    *string                          `json:"googleRoutingMode"`
	PlaySound            *bool                            `json:"playSound"`
	SoundFile            *string                          `json:"soundFile"`
	GoogleOAuthCredsPath *string                          `json:"googleOAuthCredsPath"`
	SelfEmails           *[]string                        `json:"selfEmails"`
	AccountRoutes        map[string]model.RoutingOverride `json:"accountRoutes"`
	DomainRoutes         map[string]model.RoutingOverride `json:"domainRoutes"`
	Calendars            *[]model.CalendarSource          `json:"calendars"`
}

func Load(path string) (model.Config, bool, error) {
	if path == "" {
		path = DefaultConfigPath()
	}
	cfg := DefaultConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, false, nil
		}
		return cfg, false, fmt.Errorf("read config %s: %w", path, err)
	}

	var raw rawConfig
	if err := json.Unmarshal(data, &raw); err != nil {
		return cfg, true, fmt.Errorf("parse config %s: %w", path, err)
	}

	if raw.Version != nil && *raw.Version > 0 {
		cfg.Version = *raw.Version
	}
	if raw.SyncIntervalSeconds != nil && *raw.SyncIntervalSeconds > 0 {
		cfg.SyncIntervalSeconds = *raw.SyncIntervalSeconds
	}
	if raw.LookaheadHours != nil && *raw.LookaheadHours > 0 {
		cfg.LookaheadHours = *raw.LookaheadHours
	}
	if raw.DefaultAlertMinutes != nil {
		cfg.DefaultAlertMinutes = slices.Clone(*raw.DefaultAlertMinutes)
	}
	if raw.RespectValarm != nil {
		cfg.RespectValarm = *raw.RespectValarm
	}
	if raw.IncludeAllDay != nil {
		cfg.IncludeAllDay = *raw.IncludeAllDay
	}
	if raw.IgnoreDeclined != nil {
		cfg.IgnoreDeclined = *raw.IgnoreDeclined
	}
	if raw.GoogleRoutingMode != nil && strings.TrimSpace(*raw.GoogleRoutingMode) != "" {
		cfg.GoogleRoutingMode = strings.TrimSpace(*raw.GoogleRoutingMode)
	}
	if raw.PlaySound != nil {
		cfg.PlaySound = *raw.PlaySound
	}
	if raw.SoundFile != nil {
		cfg.SoundFile = *raw.SoundFile
	}
	if raw.GoogleOAuthCredsPath != nil {
		cfg.GoogleOAuthCredsPath = *raw.GoogleOAuthCredsPath
	}
	if raw.SelfEmails != nil {
		cfg.SelfEmails = slices.Clone(*raw.SelfEmails)
	}
	if raw.AccountRoutes != nil {
		cfg.AccountRoutes = normalizeRouteMap(raw.AccountRoutes)
	}
	if raw.DomainRoutes != nil {
		cfg.DomainRoutes = normalizeRouteMap(raw.DomainRoutes)
	}
	if raw.Calendars != nil {
		cfg.Calendars = slices.Clone(*raw.Calendars)
	}
	if cfg.Calendars == nil {
		cfg.Calendars = []model.CalendarSource{}
	}

	return cfg, true, nil
}

func normalizeRouteMap(in map[string]model.RoutingOverride) map[string]model.RoutingOverride {
	out := make(map[string]model.RoutingOverride, len(in))
	for k, v := range in {
		norm := strings.ToLower(strings.TrimSpace(k))
		if norm == "" {
			continue
		}
		out[norm] = v
	}
	return out
}

func Save(path string, cfg model.Config) error {
	if path == "" {
		path = DefaultConfigPath()
	}
	if cfg.Version <= 0 {
		cfg.Version = 1
	}
	if strings.TrimSpace(cfg.GoogleRoutingMode) == "" {
		cfg.GoogleRoutingMode = "authuser"
	}
	if cfg.Calendars == nil {
		cfg.Calendars = []model.CalendarSource{}
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp config: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename config %s: %w", path, err)
	}
	cleanup = false
	return nil
}

func MinSyncCooldown(cfg model.Config) time.Duration {
	if cfg.SyncIntervalSeconds <= 0 {
		return 60 * time.Second
	}
	secs := min(max(cfg.SyncIntervalSeconds/2, 15), 60)
	return time.Duration(secs) * time.Second
}

func EffectiveAlertMinutes(cfg model.Config, cal *model.CalendarSource) []int {
	if cal != nil && len(cal.AlertMinutes) > 0 {
		return slices.Clone(cal.AlertMinutes)
	}
	return slices.Clone(cfg.DefaultAlertMinutes)
}

func EffectiveIncludeAllDay(cfg model.Config, cal *model.CalendarSource) bool {
	if cal != nil && cal.IncludeAllDay != nil {
		return *cal.IncludeAllDay
	}
	return cfg.IncludeAllDay
}

func EffectiveIgnoreDeclined(cfg model.Config, cal *model.CalendarSource) bool {
	if cal != nil && cal.IgnoreDeclined != nil {
		return *cal.IgnoreDeclined
	}
	return cfg.IgnoreDeclined
}

func EffectiveSelfEmails(cfg model.Config, cal *model.CalendarSource) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(email string) {
		norm := strings.ToLower(strings.TrimSpace(email))
		if norm == "" {
			return
		}
		if _, ok := seen[norm]; ok {
			return
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	for _, e := range cfg.SelfEmails {
		add(e)
	}
	if cal != nil {
		add(cal.AccountEmail)
		for _, e := range cal.SelfEmails {
			add(e)
		}
	}
	return out
}

func UpsertCalendar(cfg *model.Config, cal model.CalendarSource) {
	if cfg == nil {
		return
	}
	if strings.TrimSpace(cal.ID) == "" {
		slug := Slugify(cal.Name)
		if slug == "" {
			slug = "calendar"
		}
		cal.ID = slug
	}
	for i := range cfg.Calendars {
		if cfg.Calendars[i].ID == cal.ID {
			cfg.Calendars[i] = cal
			return
		}
	}
	cfg.Calendars = append(cfg.Calendars, cal)
}

func RemoveCalendar(cfg *model.Config, idOrName string) bool {
	if cfg == nil {
		return false
	}
	target := strings.ToLower(strings.TrimSpace(idOrName))
	if target == "" {
		return false
	}
	for i, cal := range cfg.Calendars {
		if strings.ToLower(strings.TrimSpace(cal.ID)) == target || strings.ToLower(strings.TrimSpace(cal.Name)) == target {
			cfg.Calendars = slices.Delete(cfg.Calendars, i, i+1)
			return true
		}
	}
	return false
}

func Slugify(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
