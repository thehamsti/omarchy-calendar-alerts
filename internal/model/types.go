package model

import "time"

type CalendarSource struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Kind                string   `json:"kind"` // "ics" | "google" | "apple"
	AccountEmail        string   `json:"accountEmail,omitempty"`
	MeetingAccountEmail string   `json:"meetingAccountEmail,omitempty"`
	Color               string   `json:"color,omitempty"`
	Enabled             bool     `json:"enabled"`
	URL                 string   `json:"url,omitempty"`
	FilePath            string   `json:"filePath,omitempty"`
	CalendarID          string   `json:"calendarId,omitempty"` // For Google Calendar API ("primary" or calendar ID)
	CalDAVURL           string   `json:"caldavUrl,omitempty"`  // For Apple iCloud / CalDAV server URL
	CalendarHref        string   `json:"calendarHref,omitempty"`
	Browser             string   `json:"browser,omitempty"`
	BrowserProfile      string   `json:"browserProfile,omitempty"`
	AlertMinutes        []int    `json:"alertMinutes,omitempty"`
	IncludeAllDay       *bool    `json:"includeAllDay,omitempty"`
	IgnoreDeclined      *bool    `json:"ignoreDeclined,omitempty"`
	SelfEmails          []string `json:"selfEmails,omitempty"`
}

type RoutingOverride struct {
	Browser         string `json:"browser,omitempty"`
	BrowserProfile  string `json:"browserProfile,omitempty"`
	GoogleRouting   string `json:"googleRouting,omitempty"` // "authuser" (default) | "account_chooser" | "none"
	OpenAsAppWindow bool   `json:"openAsAppWindow,omitempty"`
}

type Config struct {
	Version              int                        `json:"version"`
	SyncIntervalSeconds  int                        `json:"syncIntervalSeconds"`
	LookaheadHours       int                        `json:"lookaheadHours"`
	DefaultAlertMinutes  []int                      `json:"defaultAlertMinutes"`
	RespectValarm        bool                       `json:"respectValarm"`
	IncludeAllDay        bool                       `json:"includeAllDay"`
	IgnoreDeclined       bool                       `json:"ignoreDeclined"`
	GoogleRoutingMode    string                     `json:"googleRoutingMode"` // "authuser" | "account_chooser" | "none"
	PlaySound            bool                       `json:"playSound"`
	SoundFile            string                     `json:"soundFile,omitempty"`
	GoogleOAuthCredsPath string                     `json:"googleOAuthCredsPath,omitempty"`
	SelfEmails           []string                   `json:"selfEmails,omitempty"`
	AccountRoutes        map[string]RoutingOverride `json:"accountRoutes,omitempty"`
	DomainRoutes         map[string]RoutingOverride `json:"domainRoutes,omitempty"`
	Calendars            []CalendarSource           `json:"calendars"`
}

type DiscoveredAccount struct {
	Email           string `json:"email"`
	HostedDomain    string `json:"hostedDomain,omitempty"`
	Browser         string `json:"browser"`
	BrowserName     string `json:"browserName"`
	ProfileDir      string `json:"profileDir"`
	ProfileName     string `json:"profileName,omitempty"`
	IsPrimary       bool   `json:"isPrimary"`
	ProfileCount    int    `json:"profileCount"`
	AccountCount    int    `json:"accountCount"`
	IsDefaultLaunch bool   `json:"isDefaultLaunch"`
}

type MeetingLink struct {
	URL      string `json:"url"`
	Provider string `json:"provider"` // "google-meet" | "zoom" | "teams" | "webex" | "slack" | "jitsi" | "whereby" | "cal" | "other"
	Label    string `json:"label"`    // e.g. "Google Meet", "Zoom", "Teams"
	Source   string `json:"source"`   // "conferenceData" | "hangoutLink" | "x-google-conference" | "location" | "description"
}

type RoutePlan struct {
	OriginalURL       string   `json:"originalUrl"`
	FinalURL          string   `json:"finalUrl"`
	AccountEmail      string   `json:"accountEmail,omitempty"`
	Browser           string   `json:"browser,omitempty"`
	BrowserName       string   `json:"browserName,omitempty"`
	ProfileDir        string   `json:"profileDir,omitempty"`
	ProfileName       string   `json:"profileName,omitempty"`
	UseProfileFlag    bool     `json:"useProfileFlag"`
	UseNativeHandler  bool     `json:"useNativeHandler"`
	UseOmarchyHandoff bool     `json:"useOmarchyHandoff"`
	RoutingReason     string   `json:"routingReason"`
	BadgeText         string   `json:"badgeText,omitempty"`
	Command           []string `json:"command"`
}

type Event struct {
	ID             string       `json:"id"`
	UID            string       `json:"uid,omitempty"`
	CalendarID     string       `json:"calendarId"`
	CalendarName   string       `json:"calendarName"`
	CalendarKind   string       `json:"calendarKind,omitempty"`
	CalendarColor  string       `json:"calendarColor,omitempty"`
	AccountEmail   string       `json:"accountEmail,omitempty"`
	Title          string       `json:"title"`
	Description    string       `json:"description,omitempty"`
	Location       string       `json:"location,omitempty"`
	Start          time.Time    `json:"start"`
	End            time.Time    `json:"end"`
	AllDay         bool         `json:"allDay"`
	Status         string       `json:"status,omitempty"`         // "confirmed" | "tentative" | "cancelled"
	ResponseStatus string       `json:"responseStatus,omitempty"` // "accepted" | "tentative" | "declined" | "needsAction"
	OrganizerEmail string       `json:"organizerEmail,omitempty"`
	HTMLURL        string       `json:"htmlUrl,omitempty"`
	Meeting        *MeetingLink `json:"meeting,omitempty"`
	Route          *RoutePlan   `json:"route,omitempty"`
	AlertMinutes   []int        `json:"alertMinutes,omitempty"`
	ValarmMinutes  []int        `json:"valarmMinutes,omitempty"`
	SnoozedUntil   *time.Time   `json:"snoozedUntil,omitempty"`
	Dismissed      bool         `json:"dismissed,omitempty"`
}

type CalendarStatus struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Kind                string `json:"kind"`
	AccountEmail        string `json:"accountEmail,omitempty"`
	Color               string `json:"color,omitempty"`
	Enabled             bool   `json:"enabled"`
	EventCount          int    `json:"eventCount"`
	LastSync            string `json:"lastSync,omitempty"`
	Error               string `json:"error,omitempty"`
	ErrorKind           string `json:"errorKind,omitempty"` // "" | "auth_expired" | "rate_limited" | "network" | "parse" | "unknown"
	UsingCache          bool   `json:"usingCache,omitempty"`
	CacheHit            bool   `json:"cacheHit,omitempty"`
	BackoffUntil        string `json:"backoffUntil,omitempty"`
	ConsecutiveFailures int    `json:"consecutiveFailures,omitempty"`
}

type Snapshot struct {
	GeneratedAt        time.Time           `json:"generatedAt"`
	ConfigPath         string              `json:"configPath"`
	HasCalendars       bool                `json:"hasCalendars"`
	DefaultBrowser     string              `json:"defaultBrowser"`
	HealthState        string              `json:"healthState,omitempty"` // "ok" | "degraded" | "auth_required"
	Calendars          []CalendarStatus    `json:"calendars"`
	DiscoveredAccounts []DiscoveredAccount `json:"discoveredAccounts"`
	Events             []Event             `json:"events"`
	AlertsSent         int                 `json:"alertsSent,omitempty"`
	FailureAlertsSent  int                 `json:"failureAlertsSent,omitempty"`
	Warnings           []string            `json:"warnings,omitempty"`
}
