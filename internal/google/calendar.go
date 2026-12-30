package google

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/ics"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/syncutil"
)

var BaseURL = "https://www.googleapis.com/calendar/v3"

const (
	maxCalendarPages     = 10
	maxEventPages        = 10
	maxAPIBytes          = 10 * 1024 * 1024
	maxEventsPerCalendar = 500
	maxTitleRunes        = 500
	maxLocationRunes     = 1000
	maxDescriptionRunes  = 4000
	calendarListFields   = "nextPageToken,items(id,summary,summaryOverride,backgroundColor,primary,selected,accessRole,timeZone)"
	eventsListFields     = "etag,nextPageToken,items(id,iCalUID,status,htmlLink,summary,description,location,hangoutLink,start,end,organizer/email,attendees(email,self,responseStatus),conferenceData(conferenceSolution(key/type,name),entryPoints(entryPointType,uri,label)),reminders)"
)

type eventsCacheMeta struct {
	ETag      string `json:"etag,omitempty"`
	QueryMin  string `json:"queryMin,omitempty"`
	QueryMax  string `json:"queryMax,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type apiErrorBody struct {
	Error struct {
		Message string `json:"message"`
		Errors  []struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"errors"`
	} `json:"error"`
}

var errNotModified = errors.New("not modified")

type GoogleCalendarInfo struct {
	ID              string `json:"id"`
	Summary         string `json:"summary"`
	SummaryOverride string `json:"summaryOverride,omitempty"`
	BackgroundColor string `json:"backgroundColor,omitempty"`
	Primary         bool   `json:"primary,omitempty"`
	Selected        bool   `json:"selected,omitempty"`
	AccessRole      string `json:"accessRole,omitempty"`
	TimeZone        string `json:"timeZone,omitempty"`
}

type calendarListResponse struct {
	Items         []GoogleCalendarInfo `json:"items"`
	NextPageToken string               `json:"nextPageToken"`
}

type eventsListResponse struct {
	ETag          string     `json:"etag"`
	Items         []apiEvent `json:"items"`
	NextPageToken string     `json:"nextPageToken"`
}

type apiEvent struct {
	ID             string             `json:"id"`
	ICalUID        string             `json:"iCalUID"`
	Status         string             `json:"status"`
	HTMLLink       string             `json:"htmlLink"`
	Summary        string             `json:"summary"`
	Description    string             `json:"description"`
	Location       string             `json:"location"`
	HangoutLink    string             `json:"hangoutLink"`
	Start          apiEventDateTime   `json:"start"`
	End            apiEventDateTime   `json:"end"`
	Organizer      apiPerson          `json:"organizer"`
	Attendees      []apiAttendee      `json:"attendees"`
	ConferenceData *apiConferenceData `json:"conferenceData"`
	Reminders      apiReminders       `json:"reminders"`
}

type apiEventDateTime struct {
	Date     string `json:"date"`
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

type apiPerson struct {
	Email string `json:"email"`
}

type apiAttendee struct {
	Email          string `json:"email"`
	Self           bool   `json:"self"`
	ResponseStatus string `json:"responseStatus"`
}

type apiConferenceData struct {
	ConferenceSolution struct {
		Key struct {
			Type string `json:"type"`
		} `json:"key"`
		Name string `json:"name"`
	} `json:"conferenceSolution"`
	EntryPoints []apiEntryPoint `json:"entryPoints"`
}

type apiEntryPoint struct {
	EntryPointType string `json:"entryPointType"`
	URI            string `json:"uri"`
	Label          string `json:"label"`
}

type apiReminders struct {
	UseDefault bool `json:"useDefault"`
	Overrides  []struct {
		Method  string `json:"method"`
		Minutes int    `json:"minutes"`
	} `json:"overrides"`
}

func ListCalendars(ctx context.Context, client *http.Client, token *Token) ([]GoogleCalendarInfo, error) {
	if token == nil || token.AccessToken == "" {
		return nil, fmt.Errorf("missing Google OAuth access token")
	}
	if client == nil {
		client = syncutil.NewHardenedHTTPClient(15 * time.Second)
	}

	var all []GoogleCalendarInfo
	pageToken := ""
	base := strings.TrimRight(BaseURL, "/")

	for page := 0; page < maxCalendarPages; page++ {
		u, err := url.Parse(base + "/users/me/calendarList")
		if err != nil {
			return nil, fmt.Errorf("build calendarList URL: %w", err)
		}
		q := u.Query()
		q.Set("fields", calendarListFields)
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		u.RawQuery = q.Encode()

		var resp calendarListResponse
		if _, err := getJSON(ctx, client, token, token.AccountEmail, u.String(), "", &resp); err != nil {
			return nil, fmt.Errorf("list Google calendars: %w", err)
		}
		all = append(all, resp.Items...)
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}

	return all, nil
}

func FetchEvents(ctx context.Context, client *http.Client, token *Token, cal model.CalendarSource, windowStart, windowEnd time.Time) ([]model.Event, error) {
	events, _, err := FetchEventsCached(ctx, client, token, cal, windowStart, windowEnd, "")
	return events, err
}

func FetchEventsCached(ctx context.Context, client *http.Client, token *Token, cal model.CalendarSource, windowStart, windowEnd time.Time, cacheDir string) (events []model.Event, cacheHit bool, err error) {
	if token == nil || token.AccessToken == "" {
		return nil, false, &syncutil.AuthRequiredError{
			Provider: "google",
			Account:  cal.AccountEmail,
			Message:  "missing Google OAuth access token",
		}
	}
	if client == nil {
		client = syncutil.NewHardenedHTTPClient(15 * time.Second)
	}

	accountEmail := cal.AccountEmail
	if accountEmail == "" {
		accountEmail = token.AccountEmail
	}

	googleCalID := cal.CalendarID
	if googleCalID == "" {
		googleCalID = "primary"
	}

	wsUTC := windowStart.UTC()
	weUTC := windowEnd.UTC()
	queryMin := time.Date(wsUTC.Year(), wsUTC.Month(), wsUTC.Day(), 0, 0, 0, 0, time.UTC).Add(-24 * time.Hour)
	queryMax := time.Date(weUTC.Year(), weUTC.Month(), weUTC.Day(), 0, 0, 0, 0, time.UTC).Add(24 * time.Hour)

	queryMinStr := queryMin.Format(time.RFC3339)
	queryMaxStr := queryMax.Format(time.RFC3339)

	var dataPath, metaPath string
	var meta eventsCacheMeta
	var hasCache, hasMeta bool
	if cacheDir != "" {
		key := fmt.Sprintf("%s|%s|%s|%s",
			cal.ID,
			googleCalID,
			windowStart.UTC().Format("2006-01-02"),
			windowEnd.UTC().Format("2006-01-02"),
		)
		sum := sha256.Sum256([]byte(key))
		baseName := hex.EncodeToString(sum[:])
		dataPath = filepath.Join(cacheDir, baseName+".json")
		metaPath = filepath.Join(cacheDir, baseName+".meta.json")
		if _, statErr := os.Stat(dataPath); statErr == nil {
			hasCache = true
		}
		if mb, readErr := os.ReadFile(metaPath); readErr == nil {
			if json.Unmarshal(mb, &meta) == nil {
				hasMeta = true
			}
		}
	}

	readCached := func() ([]model.Event, bool) {
		if !hasCache || dataPath == "" {
			return nil, false
		}
		raw, readErr := os.ReadFile(dataPath)
		if readErr != nil {
			return nil, false
		}
		var cached []model.Event
		if unmarshalErr := json.Unmarshal(raw, &cached); unmarshalErr != nil {
			return nil, false
		}
		return filterEventsToWindow(cached, windowStart, windowEnd), true
	}

	fallbackStale := func(fetchErr error) ([]model.Event, bool, error) {
		var authErr *syncutil.AuthRequiredError
		if errors.As(fetchErr, &authErr) {
			return nil, false, fetchErr
		}
		if shouldFallbackToCache(fetchErr) {
			if cached, ok := readCached(); ok {
				return cached, true, &ics.StaleCacheError{Err: fetchErr}
			}
		}
		return nil, false, fetchErr
	}

	base := strings.TrimRight(BaseURL, "/")
	endpoint := fmt.Sprintf("%s/calendars/%s/events", base, url.PathEscape(googleCalID))

	var allEvents []model.Event
	var firstPageETag string
	pageToken := ""
	pageCount := 0
	hasMorePages := false
	retriedWithoutETag := false

	for page := 0; page < maxEventPages; page++ {
		u, parseErr := url.Parse(endpoint)
		if parseErr != nil {
			return nil, false, fmt.Errorf("build events URL for %q: %w", cal.ID, parseErr)
		}
		q := u.Query()
		q.Set("singleEvents", "true")
		q.Set("orderBy", "startTime")
		q.Set("timeMin", queryMinStr)
		q.Set("timeMax", queryMaxStr)
		q.Set("maxResults", "250")
		q.Set("fields", eventsListFields)
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		u.RawQuery = q.Encode()

		ifNoneMatch := ""
		if page == 0 && !retriedWithoutETag && hasCache && meta.ETag != "" &&
			meta.QueryMin == queryMinStr && meta.QueryMax == queryMaxStr {
			ifNoneMatch = meta.ETag
		}

		var resp eventsListResponse
		etag, getErr := getJSON(ctx, client, token, accountEmail, u.String(), ifNoneMatch, &resp)
		if errors.Is(getErr, errNotModified) {
			if cached, ok := readCached(); ok {
				return cached, true, nil
			}
			if ifNoneMatch != "" && !retriedWithoutETag {
				retriedWithoutETag = true
				page--
				continue
			}
			return nil, false, fmt.Errorf("fetch Google events for %q: HTTP 304 without valid cache", cal.ID)
		}
		if getErr != nil {
			return fallbackStale(fmt.Errorf("fetch Google events for %q: %w", cal.ID, getErr))
		}
		if page == 0 {
			firstPageETag = strings.TrimSpace(etag)
			if firstPageETag == "" {
				firstPageETag = strings.TrimSpace(resp.ETag)
			}
		}

		for _, item := range resp.Items {
			if len(allEvents) >= maxEventsPerCalendar {
				break
			}
			ev, ok := convertAPIEvent(item, cal)
			if !ok {
				continue
			}
			allEvents = append(allEvents, ev)
		}

		pageCount++
		if resp.NextPageToken != "" {
			hasMorePages = true
		}
		if len(allEvents) >= maxEventsPerCalendar || resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}

	if pageCount != 1 || hasMorePages || len(allEvents) >= maxEventsPerCalendar {
		firstPageETag = ""
	}

	if cacheDir != "" {
		if mkErr := os.MkdirAll(cacheDir, 0o700); mkErr == nil {
			if encoded, mErr := json.Marshal(allEvents); mErr == nil {
				_ = writeAtomicFileIfChanged(dataPath, encoded)
			}
			if !hasMeta || meta.ETag != firstPageETag || meta.QueryMin != queryMinStr || meta.QueryMax != queryMaxStr {
				newMeta := eventsCacheMeta{
					ETag:      firstPageETag,
					QueryMin:  queryMinStr,
					QueryMax:  queryMaxStr,
					UpdatedAt: time.Now().UTC().Format(time.RFC3339),
				}
				if mb, mErr := json.Marshal(newMeta); mErr == nil {
					_ = writeAtomicFileIfChanged(metaPath, mb)
				}
			}
		}
	}

	return filterEventsToWindow(allEvents, windowStart, windowEnd), false, nil
}

type transientHTTPStatusError struct {
	StatusCode int
}

func (e *transientHTTPStatusError) Error() string {
	return fmt.Sprintf("Google Calendar API HTTP %d", e.StatusCode)
}

func shouldFallbackToCache(err error) bool {
	kind, _ := syncutil.ClassifyError(err)
	if kind == "rate_limited" || kind == "network" {
		return true
	}
	var statusErr *transientHTTPStatusError
	return errors.As(err, &statusErr) && statusErr.StatusCode >= 500
}

func isGoogleRateLimitBody(body []byte) bool {
	var apiErr apiErrorBody
	if err := json.Unmarshal(body, &apiErr); err == nil {
		for _, item := range apiErr.Error.Errors {
			switch item.Reason {
			case "rateLimitExceeded", "userRateLimitExceeded", "quotaExceeded":
				return true
			}
		}
	}
	s := string(body)
	return strings.Contains(s, "rateLimitExceeded") ||
		strings.Contains(s, "userRateLimitExceeded") ||
		strings.Contains(s, "quotaExceeded")
}

func filterEventsToWindow(events []model.Event, windowStart, windowEnd time.Time) []model.Event {
	out := make([]model.Event, 0, len(events))
	for _, ev := range events {
		if ev.End.After(ev.Start) {
			if ev.End.After(windowStart) && ev.Start.Before(windowEnd) {
				out = append(out, ev)
			}
		} else if !ev.Start.Before(windowStart) && ev.Start.Before(windowEnd) {
			out = append(out, ev)
		}
	}
	return out
}

func truncateRunes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}

func getJSON(ctx context.Context, client *http.Client, token *Token, accountEmail, rawURL, ifNoneMatch string, out any) (string, error) {
	reqCtx := ctx
	if parsed, parseErr := url.Parse(rawURL); parseErr == nil && syncutil.IsLoopbackHost(parsed.Hostname()) {
		reqCtx = syncutil.WithAllowLoopback(ctx, true)
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	req.Header.Set("Accept", "application/json")
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return resp.Header.Get("ETag"), errNotModified
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBytes+1))
	if err != nil {
		return "", err
	}
	if len(body) > maxAPIBytes {
		return "", fmt.Errorf("API response exceeds %d bytes", maxAPIBytes)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return "", &syncutil.AuthRequiredError{
			Provider: "google",
			Account:  accountEmail,
			Message:  "Google session expired; re-authenticate",
			Err:      fmt.Errorf("Google Calendar API HTTP %d", resp.StatusCode),
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden && isGoogleRateLimitBody(body)) {
		retryAfter := syncutil.ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		return "", &syncutil.RateLimitError{
			Provider:   "google",
			RetryAfter: retryAfter,
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("Google Calendar API rate limited (HTTP %d)", resp.StatusCode),
		}
	}
	if resp.StatusCode >= 500 {
		return "", &transientHTTPStatusError{StatusCode: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("Google Calendar API HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return "", &syncutil.ParseError{
			Message: "decode Google Calendar API response",
			Err:     err,
		}
	}
	return resp.Header.Get("ETag"), nil
}

func convertAPIEvent(item apiEvent, cal model.CalendarSource) (model.Event, bool) {
	start, end, allDay, ok := parseEventTimes(item.Start, item.End)
	if !ok {
		return model.Event{}, false
	}

	uid := item.ICalUID
	if uid == "" {
		uid = item.ID
	}

	var responseStatus string
	for _, att := range item.Attendees {
		if att.Self {
			responseStatus = att.ResponseStatus
			break
		}
	}

	var valarms []int
	if !item.Reminders.UseDefault && len(item.Reminders.Overrides) > 0 {
		seen := make(map[int]bool, len(item.Reminders.Overrides))
		for _, o := range item.Reminders.Overrides {
			if o.Minutes < 0 || seen[o.Minutes] {
				continue
			}
			seen[o.Minutes] = true
			valarms = append(valarms, o.Minutes)
		}
		sort.Ints(valarms)
	}

	return model.Event{
		ID:             fmt.Sprintf("%s:%s:%d", cal.ID, item.ID, start.Unix()),
		UID:            uid,
		CalendarID:     cal.ID,
		CalendarName:   cal.Name,
		CalendarColor:  cal.Color,
		AccountEmail:   cal.AccountEmail,
		Title:          truncateRunes(item.Summary, maxTitleRunes),
		Description:    truncateRunes(item.Description, maxDescriptionRunes),
		Location:       truncateRunes(item.Location, maxLocationRunes),
		Start:          start,
		End:            end,
		AllDay:         allDay,
		Status:         strings.ToLower(item.Status),
		ResponseStatus: responseStatus,
		OrganizerEmail: item.Organizer.Email,
		HTMLURL:        item.HTMLLink,
		Meeting:        extractMeetingLink(item),
		ValarmMinutes:  valarms,
	}, true
}

func parseEventTimes(s, e apiEventDateTime) (start, end time.Time, allDay, ok bool) {
	if s.Date != "" {
		loc := time.Local
		if s.TimeZone != "" {
			if loaded, err := time.LoadLocation(s.TimeZone); err == nil {
				loc = loaded
			}
		}
		st, err := time.ParseInLocation("2006-01-02", s.Date, loc)
		if err != nil {
			return time.Time{}, time.Time{}, false, false
		}
		var et time.Time
		if e.Date != "" {
			if parsed, err := time.ParseInLocation("2006-01-02", e.Date, loc); err == nil {
				et = parsed
			}
		}
		if et.IsZero() || !et.After(st) {
			et = st.AddDate(0, 0, 1)
		}
		return st, et, true, true
	}

	if s.DateTime == "" {
		return time.Time{}, time.Time{}, false, false
	}
	st, err := time.Parse(time.RFC3339, s.DateTime)
	if err != nil {
		return time.Time{}, time.Time{}, false, false
	}
	et := st
	if e.DateTime != "" {
		if parsed, err := time.Parse(time.RFC3339, e.DateTime); err == nil {
			et = parsed
		}
	}
	return st, et, false, true
}

func extractMeetingLink(item apiEvent) *model.MeetingLink {
	if item.ConferenceData != nil {
		for _, ep := range item.ConferenceData.EntryPoints {
			if strings.EqualFold(ep.EntryPointType, "video") && strings.TrimSpace(ep.URI) != "" {
				provider, label := classifyConference(item.ConferenceData.ConferenceSolution.Key.Type, ep.URI)
				return &model.MeetingLink{
					URL:      strings.TrimSpace(ep.URI),
					Provider: provider,
					Label:    label,
					Source:   "conferenceData",
				}
			}
		}
	}
	if strings.TrimSpace(item.HangoutLink) != "" {
		return &model.MeetingLink{
			URL:      strings.TrimSpace(item.HangoutLink),
			Provider: "google-meet",
			Label:    "Google Meet",
			Source:   "hangoutLink",
		}
	}
	return nil
}

func hostMatchesDomain(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func classifyConference(solutionType, rawURI string) (provider, label string) {
	st := strings.ToLower(solutionType)
	switch st {
	case "hangoutsmeet":
		return "google-meet", "Google Meet"
	}

	host := ""
	if u, err := url.Parse(rawURI); err == nil {
		host = strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	}
	switch {
	case hostMatchesDomain(host, "meet.google.com"):
		return "google-meet", "Google Meet"
	case hostMatchesDomain(host, "zoom.us"):
		return "zoom", "Zoom"
	case hostMatchesDomain(host, "teams.microsoft.com"):
		return "teams", "Teams"
	case hostMatchesDomain(host, "webex.com"):
		return "webex", "Webex"
	case hostMatchesDomain(host, "meet.jit.si"):
		return "jitsi", "Jitsi"
	case hostMatchesDomain(host, "whereby.com"):
		return "whereby", "Whereby"
	case hostMatchesDomain(host, "slack.com"):
		return "slack", "Slack"
	default:
		return "other", "Video Call"
	}
}

func writeAtomicFileIfChanged(path string, data []byte) error {
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		if existing, readErr := os.ReadFile(path); readErr == nil && bytes.Equal(existing, data) {
			return nil
		}
	}
	return writeAtomicFile(path, data)
}
