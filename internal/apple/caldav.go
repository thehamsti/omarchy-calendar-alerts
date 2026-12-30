package apple

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/ics"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/syncutil"
)

const (
	maxCalDAVBytes     = 10 * 1024 * 1024
	defaultHTTPTimeout = 20 * time.Second
	maxRedirects       = 10
)

type AppleCalendarInfo struct {
	Href           string `json:"href"`
	Name           string `json:"name"`
	Color          string `json:"color,omitempty"`
	CTag           string `json:"ctag,omitempty"`
	SupportsEvents bool   `json:"supportsEvents"`
}

type cachedCalendarData struct {
	UpdatedAt   string                `json:"updatedAt"`
	CTags       map[string]string     `json:"ctags,omitempty"`
	WindowStart string                `json:"windowStart,omitempty"`
	WindowEnd   string                `json:"windowEnd,omitempty"`
	Entries     []cachedCalendarEntry `json:"entries"`
}

type cachedCalendarEntry struct {
	Href         string `json:"href"`
	Name         string `json:"name,omitempty"`
	Color        string `json:"color,omitempty"`
	CalendarData string `json:"calendarData"`
}

type xmlNode struct {
	name     string
	attrs    []xml.Attr
	text     string
	textBuf  strings.Builder
	children []*xmlNode
}

func (n *xmlNode) attr(local string) string {
	want := strings.ToLower(local)
	for _, a := range n.attrs {
		if strings.ToLower(a.Name.Local) == want {
			return a.Value
		}
	}
	return ""
}

func (n *xmlNode) child(local string) *xmlNode {
	if n == nil {
		return nil
	}
	want := strings.ToLower(local)
	for _, c := range n.children {
		if c.name == want {
			return c
		}
	}
	return nil
}

func (n *xmlNode) childrenNamed(local string) []*xmlNode {
	if n == nil {
		return nil
	}
	want := strings.ToLower(local)
	var out []*xmlNode
	for _, c := range n.children {
		if c.name == want {
			out = append(out, c)
		}
	}
	return out
}

func parseXMLTree(data []byte) (*xmlNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var stack []*xmlNode
	var root *xmlNode

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			node := &xmlNode{
				name:  strings.ToLower(t.Name.Local),
				attrs: t.Attr,
			}
			if len(stack) == 0 {
				root = node
			} else {
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, node)
			}
			stack = append(stack, node)
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].textBuf.Write(t)
			}
		case xml.EndElement:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				top.text = top.textBuf.String()
				stack = stack[:len(stack)-1]
			}
		}
	}

	if root == nil {
		return nil, errors.New("empty XML response")
	}
	return root, nil
}

func DiscoverCalendars(ctx context.Context, client *http.Client, creds Credentials) ([]AppleCalendarInfo, error) {
	if err := validateCreds(&creds); err != nil {
		return nil, err
	}
	baseURL, err := validateCalDAVURL(creds.CalDAVURL)
	if err != nil {
		return nil, err
	}

	httpClient := newCalDAVClient(client)

	principalBody := `<?xml version="1.0" encoding="utf-8"?>` +
		`<d:propfind xmlns:d="DAV:"><d:prop><d:current-user-principal/></d:prop></d:propfind>`
	principalResp, finalURL, err := doCalDAV(ctx, httpClient, "PROPFIND", baseURL.String(), "0", principalBody, creds, baseURL)
	if err != nil {
		return nil, fmt.Errorf("caldav principal discovery: %w", err)
	}
	principalHref, err := extractNestedHref(principalResp, "current-user-principal")
	if err != nil {
		return nil, fmt.Errorf("caldav principal discovery: %w", err)
	}
	principalURL, err := resolveAndValidateURL(finalURL, principalHref, isLoopbackHost(baseURL.Hostname()))
	if err != nil {
		return nil, fmt.Errorf("caldav principal URL: %w", err)
	}
	if !allowBasicAuthRedirect(baseURL, principalURL) {
		return nil, errors.New("caldav principal URL: untrusted cross-origin href rejected")
	}

	homeBody := `<?xml version="1.0" encoding="utf-8"?>` +
		`<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><c:calendar-home-set/></d:prop></d:propfind>`
	homeResp, finalURL, err := doCalDAV(ctx, httpClient, "PROPFIND", principalURL.String(), "0", homeBody, creds, baseURL)
	if err != nil {
		return nil, fmt.Errorf("caldav home-set discovery: %w", err)
	}
	homeHref, err := extractNestedHref(homeResp, "calendar-home-set")
	if err != nil {
		return nil, fmt.Errorf("caldav home-set discovery: %w", err)
	}
	homeURL, err := resolveAndValidateURL(finalURL, homeHref, isLoopbackHost(baseURL.Hostname()))
	if err != nil {
		return nil, fmt.Errorf("caldav home-set URL: %w", err)
	}
	if !allowBasicAuthRedirect(baseURL, homeURL) {
		return nil, errors.New("caldav home-set URL: untrusted cross-origin href rejected")
	}

	listBody := `<?xml version="1.0" encoding="utf-8"?>` +
		`<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/" xmlns:cs="http://calendarserver.org/ns/">` +
		`<d:prop><d:resourcetype/><d:displayname/><c:supported-calendar-component-set/><a:calendar-color/><cs:getctag/></d:prop></d:propfind>`
	listResp, finalURL, err := doCalDAV(ctx, httpClient, "PROPFIND", homeURL.String(), "1", listBody, creds, baseURL)
	if err != nil {
		return nil, fmt.Errorf("caldav calendar listing: %w", err)
	}

	return parseCalendarList(listResp, finalURL, baseURL)
}

func FetchEvents(ctx context.Context, client *http.Client, creds Credentials, cal model.CalendarSource, selfEmails []string, windowStart, windowEnd time.Time, cacheDir string) ([]model.Event, error) {
	events, _, err := FetchEventsCached(ctx, client, creds, cal, selfEmails, windowStart, windowEnd, cacheDir)
	return events, err
}

func FetchEventsCached(ctx context.Context, client *http.Client, creds Credentials, cal model.CalendarSource, selfEmails []string, windowStart, windowEnd time.Time, cacheDir string) (events []model.Event, cacheHit bool, err error) {
	if creds.CalDAVURL == "" && cal.CalDAVURL != "" {
		creds.CalDAVURL = cal.CalDAVURL
	}
	if err := validateCreds(&creds); err != nil {
		return nil, false, err
	}
	baseURL, err := validateCalDAVURL(creds.CalDAVURL)
	if err != nil {
		return nil, false, err
	}

	fetchAll := cal.CalendarHref == "" || cal.CalendarHref == "*"
	var cachePath string
	var cached cachedCalendarData
	var hasCache bool
	if cacheDir != "" {
		key := cal.ID
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(creds.AccountEmail)) + "|" + cal.CalendarHref
		}
		sum := sha256.Sum256([]byte(key))
		cachePath = filepath.Join(cacheDir, hex.EncodeToString(sum[:16])+".json")
		if raw, readErr := os.ReadFile(cachePath); readErr == nil {
			if unmarshalErr := json.Unmarshal(raw, &cached); unmarshalErr == nil {
				hasCache = true
			}
		}
	}

	parseEntries := func(entries []cachedCalendarEntry) ([]model.Event, error) {
		var out []model.Event
		for _, entry := range entries {
			effectiveCal := cal
			if fetchAll {
				if entry.Name != "" {
					effectiveCal.Name = entry.Name
				}
				if entry.Color != "" {
					effectiveCal.Color = entry.Color
				}
			}
			parsed, err := ics.Parse([]byte(entry.CalendarData), effectiveCal, selfEmails, windowStart, windowEnd)
			if err != nil {
				return nil, fmt.Errorf("parse Apple calendar data: %w", err)
			}
			for i := range parsed {
				parsed[i].CalendarKind = "apple"
				if cal.MeetingAccountEmail != "" {
					parsed[i].AccountEmail = cal.MeetingAccountEmail
				} else {
					parsed[i].AccountEmail = cal.AccountEmail
				}
			}
			out = append(out, parsed...)
		}
		sort.Slice(out, func(i, j int) bool {
			if !out[i].Start.Equal(out[j].Start) {
				return out[i].Start.Before(out[j].Start)
			}
			return out[i].ID < out[j].ID
		})
		return out, nil
	}

	fallbackCache := func(fetchErr error) ([]model.Event, bool, error) {
		var authErr *syncutil.AuthRequiredError
		if errors.As(fetchErr, &authErr) {
			return nil, false, fetchErr
		}
		if !hasCache {
			return nil, false, fetchErr
		}
		ev, err := parseEntries(cached.Entries)
		if err != nil {
			return nil, false, fetchErr
		}
		return ev, true, &ics.StaleCacheError{Err: fetchErr}
	}

	wsUTC := windowStart.UTC()
	weUTC := windowEnd.UTC()
	queryStart := time.Date(wsUTC.Year(), wsUTC.Month(), wsUTC.Day(), 0, 0, 0, 0, time.UTC)
	queryEnd := time.Date(weUTC.Year(), weUTC.Month(), weUTC.Day(), 0, 0, 0, 0, time.UTC).Add(24 * time.Hour)

	httpClient := newCalDAVClient(client)
	var targets []AppleCalendarInfo
	if fetchAll {
		discovered, err := DiscoverCalendars(ctx, httpClient, creds)
		if err != nil {
			return fallbackCache(err)
		}
		targets = discovered
		if hasCache && len(targets) > 0 && len(cached.CTags) == len(targets) && cacheCoversWindow(cached, windowStart, windowEnd) {
			allMatch := true
			for _, target := range targets {
				if target.CTag == "" || cached.CTags[target.Href] != target.CTag {
					allMatch = false
					break
				}
			}
			if allMatch {
				if ev, parseErr := parseEntries(cached.Entries); parseErr == nil {
					return ev, true, nil
				}
			}
		}
	} else {
		targetURL, err := resolveAndValidateURL(baseURL, cal.CalendarHref, isLoopbackHost(baseURL.Hostname()))
		if err != nil {
			return nil, false, fmt.Errorf("caldav calendar href: %w", err)
		}
		target := AppleCalendarInfo{
			Href:           targetURL.String(),
			Name:           cal.Name,
			Color:          cal.Color,
			SupportsEvents: true,
		}
		if cachePath != "" {
			ctag, ctagErr := fetchCTag(ctx, httpClient, target.Href, creds, baseURL)
			if ctagErr != nil {
				var authErr *syncutil.AuthRequiredError
				var rlErr *syncutil.RateLimitError
				if errors.As(ctagErr, &authErr) || errors.As(ctagErr, &rlErr) {
					return fallbackCache(ctagErr)
				}
			} else {
				target.CTag = ctag
			}
		}
		if hasCache && target.CTag != "" && cached.CTags[target.Href] == target.CTag && cacheCoversWindow(cached, windowStart, windowEnd) {
			ev, parseErr := parseEntries(cached.Entries)
			if parseErr == nil {
				return ev, true, nil
			}
		}
		targets = []AppleCalendarInfo{target}
	}

	reportBody := buildCalendarQueryXML(queryStart, queryEnd)
	cachedByHref := make(map[string][]cachedCalendarEntry)
	canReusePerTarget := hasCache && cacheCoversWindow(cached, windowStart, windowEnd)
	if canReusePerTarget {
		for _, entry := range cached.Entries {
			cachedByHref[entry.Href] = append(cachedByHref[entry.Href], entry)
		}
	}

	var entries []cachedCalendarEntry
	ctags := make(map[string]string, len(targets))
	issuedReport := false
	for _, target := range targets {
		if target.CTag != "" {
			ctags[target.Href] = target.CTag
		}
		if canReusePerTarget && target.CTag != "" && cached.CTags[target.Href] == target.CTag {
			entries = append(entries, cachedByHref[target.Href]...)
			continue
		}
		issuedReport = true
		data, _, err := doCalDAV(ctx, httpClient, "REPORT", target.Href, "1", reportBody, creds, baseURL)
		if err != nil {
			return fallbackCache(err)
		}
		blobs, err := extractCalendarData(data)
		if err != nil {
			return fallbackCache(err)
		}
		for _, blob := range blobs {
			entries = append(entries, cachedCalendarEntry{
				Href:         target.Href,
				Name:         target.Name,
				Color:        target.Color,
				CalendarData: blob,
			})
		}
	}

	parsedEvents, err := parseEntries(entries)
	if err != nil {
		return nil, false, err
	}

	if cachePath != "" {
		queryStartStr := queryStart.Format(time.RFC3339)
		queryEndStr := queryEnd.Format(time.RFC3339)
		contentChanged := !hasCache ||
			!maps.Equal(cached.CTags, ctags) ||
			cached.WindowStart != queryStartStr ||
			cached.WindowEnd != queryEndStr ||
			!slices.Equal(cached.Entries, entries)
		if contentChanged {
			if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err == nil {
				payload := cachedCalendarData{
					UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
					CTags:       ctags,
					WindowStart: queryStartStr,
					WindowEnd:   queryEndStr,
					Entries:     entries,
				}
				if encoded, err := json.Marshal(payload); err == nil {
					_ = writeAtomicFileIfChanged(cachePath, encoded)
				}
			}
		}
	}

	return parsedEvents, !issuedReport, nil
}

func cacheCoversWindow(cached cachedCalendarData, windowStart, windowEnd time.Time) bool {
	if cached.WindowStart == "" || cached.WindowEnd == "" {
		return false
	}
	cs, err := time.Parse(time.RFC3339, cached.WindowStart)
	if err != nil {
		return false
	}
	ce, err := time.Parse(time.RFC3339, cached.WindowEnd)
	if err != nil {
		return false
	}
	return !windowStart.Before(cs) && !windowEnd.After(ce)
}

func fetchCTag(ctx context.Context, client *http.Client, targetHref string, creds Credentials, authOrigin *url.URL) (string, error) {
	ctagBody := `<?xml version="1.0" encoding="utf-8"?>` +
		`<d:propfind xmlns:d="DAV:" xmlns:cs="http://calendarserver.org/ns/">` +
		`<d:prop><cs:getctag/></d:prop></d:propfind>`
	raw, _, err := doCalDAV(ctx, client, "PROPFIND", targetHref, "0", ctagBody, creds, authOrigin)
	if err != nil {
		return "", err
	}
	root, err := parseXMLTree(raw)
	if err != nil {
		return "", err
	}
	for _, resp := range root.childrenNamed("response") {
		if node := okProp(resp, "getctag"); node != nil {
			return strings.TrimSpace(node.text), nil
		}
	}
	return "", nil
}

func validateCreds(creds *Credentials) error {
	creds.AccountEmail = strings.TrimSpace(creds.AccountEmail)
	creds.CalDAVURL = strings.TrimSpace(creds.CalDAVURL)
	if creds.AccountEmail == "" {
		return errors.New("missing Apple account email")
	}
	if creds.Password == "" {
		return errors.New("missing Apple app-specific password")
	}
	if creds.CalDAVURL == "" {
		creds.CalDAVURL = DefaultCalDAVURL
	}
	return nil
}

func validateCalDAVURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid CalDAV URL")
	}
	host := u.Hostname()
	switch strings.ToLower(u.Scheme) {
	case "https":
		if syncutil.IsDisallowedRemoteHost(host, true) {
			return nil, fmt.Errorf("CalDAV host %q is not allowed", host)
		}
		return u, nil
	case "http":
		if syncutil.IsDisallowedRemoteHost(host, true) {
			return nil, fmt.Errorf("CalDAV host %q is not allowed", host)
		}
		if isLoopbackHost(host) {
			return u, nil
		}
		return nil, fmt.Errorf("CalDAV URL must use https:// (got http:// for %s)", host)
	default:
		return nil, fmt.Errorf("CalDAV URL scheme %q is not allowed", u.Scheme)
	}
}

func resolveAndValidateURL(base *url.URL, href string, allowLoopback ...bool) (*url.URL, error) {
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return nil, errors.New("invalid CalDAV href")
	}
	resolved := base.ResolveReference(ref)
	u, err := validateCalDAVURL(resolved.String())
	if err != nil {
		return nil, err
	}
	lb := base != nil && isLoopbackHost(base.Hostname())
	if len(allowLoopback) > 0 {
		lb = allowLoopback[0]
	}
	if syncutil.IsDisallowedRemoteHost(u.Hostname(), lb) {
		return nil, fmt.Errorf("CalDAV host %q is not allowed", u.Hostname())
	}
	return u, nil
}

func newCalDAVClient(base *http.Client) *http.Client {
	if base == nil {
		c := syncutil.NewHardenedHTTPClient(defaultHTTPTimeout)
		c.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
		return c
	}
	c := http.Client{
		Timeout:   defaultHTTPTimeout,
		Transport: base.Transport,
		Jar:       base.Jar,
	}
	if base.Timeout > 0 {
		c.Timeout = base.Timeout
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &c
}

func normalizedOrigin(u *url.URL) (scheme, port, hostPort string) {
	scheme = strings.ToLower(u.Scheme)
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	port = u.Port()
	if port == "" {
		switch scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	if port != "" {
		hostPort = net.JoinHostPort(host, port)
	} else {
		hostPort = host
	}
	return scheme, port, hostPort
}

func allowBasicAuthRedirect(initial, target *url.URL) bool {
	if initial == nil || target == nil {
		return false
	}
	initialScheme, initialPort, initialOrigin := normalizedOrigin(initial)
	targetScheme, targetPort, targetOrigin := normalizedOrigin(target)
	initialHost := strings.TrimSuffix(strings.ToLower(initial.Hostname()), ".")
	targetHost := strings.TrimSuffix(strings.ToLower(target.Hostname()), ".")

	if isLoopbackHost(initialHost) && isLoopbackHost(targetHost) {
		if targetScheme != "http" && targetScheme != "https" {
			return false
		}
		if initialScheme == "https" && targetScheme != "https" {
			return false
		}
		return initialOrigin == targetOrigin
	}
	if initialScheme != "https" || targetScheme != "https" {
		return false
	}
	if initialOrigin == targetOrigin {
		return true
	}
	return isICloudHost(initialHost) && isICloudHost(targetHost) && initialPort == "443" && targetPort == "443"
}

func isICloudHost(host string) bool {
	h := strings.ToLower(host)
	return h == "icloud.com" || strings.HasSuffix(h, ".icloud.com")
}

func isLoopbackHost(host string) bool {
	return syncutil.IsLoopbackHost(host)
}

func isRedirectStatus(code int) bool {
	return code == http.StatusMovedPermanently ||
		code == http.StatusFound ||
		code == http.StatusTemporaryRedirect ||
		code == http.StatusPermanentRedirect
}

func doCalDAV(ctx context.Context, client *http.Client, method, targetURL, depth, body string, creds Credentials, authOrigin *url.URL) ([]byte, *url.URL, error) {
	initialURL, err := validateCalDAVURL(targetURL)
	if err != nil {
		return nil, nil, err
	}
	origin := authOrigin
	if origin == nil {
		origin = initialURL
	}
	allowLoopback := isLoopbackHost(origin.Hostname())
	reqCtx, cancel := context.WithTimeout(syncutil.WithAllowLoopback(ctx, allowLoopback), defaultHTTPTimeout)
	defer cancel()

	currentURL := initialURL
	sendAuth := allowBasicAuthRedirect(origin, initialURL)
	var via []*http.Request

	for hop := 0; ; hop++ {
		req, err := http.NewRequestWithContext(reqCtx, method, currentURL.String(), strings.NewReader(body))
		if err != nil {
			return nil, currentURL, sanitizeCalDAVError(fmt.Errorf("build %s request: %w", method, err), creds)
		}
		if sendAuth {
			req.SetBasicAuth(creds.AccountEmail, creds.Password)
		}
		req.Header.Set("Depth", depth)
		req.Header.Set("Content-Type", "application/xml; charset=utf-8")

		resp, err := client.Do(req)
		if err != nil {
			return nil, currentURL, sanitizeCalDAVError(fmt.Errorf("%s request failed: %w", method, err), creds)
		}

		if isRedirectStatus(resp.StatusCode) {
			loc := resp.Header.Get("Location")
			_ = resp.Body.Close()
			if loc == "" {
				return nil, currentURL, fmt.Errorf("%s returned HTTP %d without Location", method, resp.StatusCode)
			}
			if hop >= maxRedirects {
				return nil, currentURL, errors.New("stopped after too many redirects")
			}
			nextURL, err := resolveAndValidateURL(currentURL, loc, allowLoopback)
			if err != nil {
				return nil, currentURL, fmt.Errorf("%s redirect invalid: %w", method, err)
			}
			via = append(via, req)
			nextReq := &http.Request{URL: nextURL}
			if err := syncutil.CheckSafeRedirect(initialURL, nextReq, via); err != nil {
				return nil, currentURL, fmt.Errorf("%s redirect invalid: %w", method, err)
			}
			sendAuth = sendAuth && allowBasicAuthRedirect(origin, nextURL)
			currentURL = nextURL
			continue
		}

		defer resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, currentURL, &syncutil.AuthRequiredError{
				Provider: "apple",
				Account:  creds.AccountEmail,
				Message:  "Apple iCloud authentication failed; check app-specific password",
				Err:      fmt.Errorf("%s returned HTTP %d", method, resp.StatusCode),
			}
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			retryAfter := syncutil.ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
			return nil, currentURL, &syncutil.RateLimitError{
				Provider:   "apple",
				RetryAfter: retryAfter,
				StatusCode: resp.StatusCode,
				Message:    fmt.Sprintf("%s rate limited (HTTP %d)", method, resp.StatusCode),
			}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, currentURL, fmt.Errorf("%s returned HTTP %d", method, resp.StatusCode)
		}

		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCalDAVBytes+1))
		if err != nil {
			return nil, currentURL, sanitizeCalDAVError(fmt.Errorf("read %s response: %w", method, err), creds)
		}
		if len(raw) > maxCalDAVBytes {
			return nil, currentURL, fmt.Errorf("%s response exceeds %d bytes", method, maxCalDAVBytes)
		}
		return raw, currentURL, nil
	}
}

func sanitizeCalDAVError(err error, creds Credentials) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if creds.Password != "" {
		msg = strings.ReplaceAll(msg, creds.Password, "[redacted]")
		if escaped := url.QueryEscape(creds.Password); escaped != creds.Password {
			msg = strings.ReplaceAll(msg, escaped, "[redacted]")
		}
	}
	return &syncutil.RedactedError{Msg: msg, Err: err}
}

func okProp(response *xmlNode, propName string) *xmlNode {
	for _, ps := range response.childrenNamed("propstat") {
		if statusNode := ps.child("status"); statusNode != nil {
			fields := strings.Fields(statusNode.text)
			if len(fields) >= 2 {
				if fields[1] != "200" {
					continue
				}
			} else if len(fields) == 1 && fields[0] != "200" {
				continue
			}
		}
		if propNode := ps.child("prop"); propNode != nil {
			if target := propNode.child(propName); target != nil {
				return target
			}
		}
	}
	return nil
}

func extractNestedHref(data []byte, propName string) (string, error) {
	root, err := parseXMLTree(data)
	if err != nil {
		return "", err
	}
	for _, resp := range root.childrenNamed("response") {
		prop := okProp(resp, propName)
		if prop == nil {
			continue
		}
		if hrefNode := prop.child("href"); hrefNode != nil {
			if href := strings.TrimSpace(hrefNode.text); href != "" {
				return href, nil
			}
		}
	}
	return "", fmt.Errorf("missing %s href in CalDAV response", propName)
}

func parseCalendarList(data []byte, baseURL *url.URL, authOrigin *url.URL) ([]AppleCalendarInfo, error) {
	root, err := parseXMLTree(data)
	if err != nil {
		return nil, err
	}
	allowLoopback := authOrigin != nil && isLoopbackHost(authOrigin.Hostname())
	var out []AppleCalendarInfo
	for _, resp := range root.childrenNamed("response") {
		hrefNode := resp.child("href")
		if hrefNode == nil {
			continue
		}
		rawHref := strings.TrimSpace(hrefNode.text)
		if rawHref == "" || isExcludedCalendarHref(rawHref) {
			continue
		}

		resType := okProp(resp, "resourcetype")
		if resType == nil || resType.child("calendar") == nil {
			continue
		}
		if hasExcludedResourceType(resType) {
			continue
		}

		supportsEvents := true
		if compSet := okProp(resp, "supported-calendar-component-set"); compSet != nil {
			comps := compSet.childrenNamed("comp")
			if len(comps) > 0 {
				supportsEvents = false
				for _, comp := range comps {
					if strings.EqualFold(strings.TrimSpace(comp.attr("name")), "VEVENT") {
						supportsEvents = true
						break
					}
				}
			}
		}
		if !supportsEvents {
			continue
		}

		resolved, err := resolveAndValidateURL(baseURL, rawHref, allowLoopback)
		if err != nil {
			continue
		}
		if authOrigin != nil && !allowBasicAuthRedirect(authOrigin, resolved) {
			continue
		}

		var name, color, ctag string
		if n := okProp(resp, "displayname"); n != nil {
			name = strings.TrimSpace(n.text)
		}
		if c := okProp(resp, "calendar-color"); c != nil {
			color = normalizeCalendarColor(c.text)
		}
		if t := okProp(resp, "getctag"); t != nil {
			ctag = strings.TrimSpace(t.text)
		}

		out = append(out, AppleCalendarInfo{
			Href:           resolved.String(),
			Name:           name,
			Color:          color,
			CTag:           ctag,
			SupportsEvents: true,
		})
	}
	return out, nil
}

func hasExcludedResourceType(resType *xmlNode) bool {
	for _, c := range resType.children {
		switch c.name {
		case "schedule-inbox", "schedule-outbox", "notification", "inbox", "outbox":
			return true
		}
	}
	return false
}

func isExcludedCalendarHref(rawHref string) bool {
	p := rawHref
	if u, err := url.Parse(rawHref); err == nil {
		p = u.Path
	}
	trimmed := strings.Trim(strings.ToLower(p), "/")
	if trimmed == "" {
		return false
	}
	parts := strings.Split(trimmed, "/")
	last := parts[len(parts)-1]
	return last == "inbox" || last == "outbox" || last == "notification" || last == "notifications"
}

func normalizeCalendarColor(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "#") {
		hexPart := s[1:]
		if (len(hexPart) == 6 || len(hexPart) == 8) && isHex(hexPart) {
			return "#" + strings.ToUpper(hexPart[:6])
		}
	}
	return ""
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func buildCalendarQueryXML(windowStart, windowEnd time.Time) string {
	start := windowStart.UTC().Format("20060102T150405Z")
	end := windowEnd.UTC().Format("20060102T150405Z")
	return `<?xml version="1.0" encoding="utf-8"?>` +
		`<c:calendar-query xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">` +
		`<d:prop><d:getetag/><c:calendar-data/></d:prop>` +
		`<c:filter><c:comp-filter name="VCALENDAR"><c:comp-filter name="VEVENT">` +
		`<c:time-range start="` + start + `" end="` + end + `"/>` +
		`</c:comp-filter></c:comp-filter></c:filter></c:calendar-query>`
}

func extractCalendarData(data []byte) ([]string, error) {
	root, err := parseXMLTree(data)
	if err != nil {
		return nil, err
	}
	var blobs []string
	for _, resp := range root.childrenNamed("response") {
		if cd := okProp(resp, "calendar-data"); cd != nil {
			if text := strings.TrimSpace(cd.text); text != "" {
				blobs = append(blobs, text)
			}
		}
	}
	return blobs, nil
}

func writeAtomicFileIfChanged(path string, data []byte) error {
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		if existing, readErr := os.ReadFile(path); readErr == nil && bytes.Equal(existing, data) {
			return nil
		}
	}
	return writeAtomicFile(path, data)
}
