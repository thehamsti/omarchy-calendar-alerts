package ics

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/syncutil"
)

const (
	maxICSBytes        = 10 * 1024 * 1024
	defaultHTTPTimeout = 15 * time.Second
)

var urlPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

type StaleCacheError struct {
	Err error
}

func (e *StaleCacheError) Error() string {
	return fmt.Sprintf("using cached calendar data after fetch failure: %v", e.Err)
}

func (e *StaleCacheError) Unwrap() error {
	return e.Err
}

type cacheMeta struct {
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
	UpdatedAt    string `json:"updatedAt,omitempty"`
}

func FetchCalendar(ctx context.Context, cal model.CalendarSource, selfEmails []string, windowStart, windowEnd time.Time, cacheDir string, client *http.Client) ([]model.Event, error) {
	events, _, err := FetchCalendarCached(ctx, cal, selfEmails, windowStart, windowEnd, cacheDir, client)
	return events, err
}

func FetchCalendarCached(ctx context.Context, cal model.CalendarSource, selfEmails []string, windowStart, windowEnd time.Time, cacheDir string, client *http.Client) (events []model.Event, cacheHit bool, err error) {
	if cal.FilePath != "" {
		data, err := os.ReadFile(cal.FilePath)
		if err != nil {
			return nil, false, fmt.Errorf("read local ICS calendar %q: %w", cal.ID, err)
		}
		ev, err := Parse(data, cal, selfEmails, windowStart, windowEnd)
		return ev, false, err
	}

	if cal.URL == "" {
		return nil, false, fmt.Errorf("calendar %q has neither filePath nor url", cal.ID)
	}

	fetchURL := normalizeICSURL(cal.URL)
	parsedURL, err := validateICSURL(fetchURL)
	if err != nil {
		return nil, false, err
	}

	var icsPath, metaPath string
	var meta cacheMeta
	var hasCache, hasMeta bool
	if cacheDir != "" {
		base := safeCacheBase(cal.ID)
		icsPath = filepath.Join(cacheDir, base+".ics")
		metaPath = filepath.Join(cacheDir, base+".meta.json")
		if _, err := os.Stat(icsPath); err == nil {
			hasCache = true
		}
		if b, err := os.ReadFile(metaPath); err == nil {
			if json.Unmarshal(b, &meta) == nil {
				hasMeta = true
			}
		}
	}

	readCache := func() ([]model.Event, error) {
		data, err := os.ReadFile(icsPath)
		if err != nil {
			return nil, fmt.Errorf("read cached ICS for %q: %w", cal.ID, err)
		}
		return Parse(data, cal, selfEmails, windowStart, windowEnd)
	}

	var reqClient http.Client
	if client == nil {
		baseClient := syncutil.NewHardenedHTTPClient(defaultHTTPTimeout)
		reqClient = *baseClient
	} else {
		reqClient = *client
		if reqClient.Timeout <= 0 {
			reqClient.Timeout = defaultHTTPTimeout
		}
	}
	prevCheckRedirect := reqClient.CheckRedirect
	reqClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := syncutil.CheckSafeRedirect(parsedURL, req, via); err != nil {
			return err
		}
		if prevCheckRedirect != nil {
			return prevCheckRedirect(req, via)
		}
		return nil
	}

	reqCtx, cancel := context.WithTimeout(
		syncutil.WithAllowLoopback(ctx, syncutil.IsLoopbackHost(parsedURL.Hostname())),
		defaultHTTPTimeout,
	)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fetchURL, nil)
	if err != nil {
		return nil, false, fmt.Errorf("build ICS request for %q: %s", cal.ID, redactMessage(err.Error(), fetchURL, parsedURL))
	}
	if hasCache {
		if meta.ETag != "" {
			req.Header.Set("If-None-Match", meta.ETag)
		}
		if meta.LastModified != "" {
			req.Header.Set("If-Modified-Since", meta.LastModified)
		}
	}

	resp, err := reqClient.Do(req)
	if err != nil {
		safeErr := sanitizeFetchError(cal.ID, err, fetchURL, parsedURL)
		if hasCache {
			ev, cacheErr := readCache()
			if cacheErr == nil {
				return ev, true, &StaleCacheError{Err: safeErr}
			}
		}
		return nil, false, safeErr
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		if hasCache {
			ev, err := readCache()
			if err != nil {
				return nil, false, err
			}
			return ev, true, nil
		}
		return nil, false, fmt.Errorf("fetch ICS calendar %q: HTTP 304 without cached data", cal.ID)
	}

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, false, &syncutil.AuthRequiredError{
			Provider: "ics",
			Account:  cal.AccountEmail,
			Message:  fmt.Sprintf("fetch ICS calendar %q requires authentication (HTTP %d)", cal.ID, resp.StatusCode),
			Err:      fmt.Errorf("unexpected HTTP status %d", resp.StatusCode),
		}
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		retryAfter := syncutil.ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		rlErr := &syncutil.RateLimitError{
			Provider:   "ics",
			RetryAfter: retryAfter,
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("fetch ICS calendar %q rate limited (HTTP %d)", cal.ID, resp.StatusCode),
		}
		if hasCache {
			ev, cacheErr := readCache()
			if cacheErr == nil {
				return ev, true, &StaleCacheError{Err: rlErr}
			}
		}
		return nil, false, rlErr
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		statusErr := fmt.Errorf("fetch ICS calendar %q: unexpected HTTP status %d", cal.ID, resp.StatusCode)
		if hasCache && isTransientStatus(resp.StatusCode) {
			ev, cacheErr := readCache()
			if cacheErr == nil {
				return ev, true, &StaleCacheError{Err: statusErr}
			}
		}
		return nil, false, statusErr
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxICSBytes+1))
	if err != nil {
		safeErr := sanitizeFetchError(cal.ID, err, fetchURL, parsedURL)
		if hasCache {
			ev, cacheErr := readCache()
			if cacheErr == nil {
				return ev, true, &StaleCacheError{Err: safeErr}
			}
		}
		return nil, false, safeErr
	}
	if len(body) > maxICSBytes {
		return nil, false, fmt.Errorf("fetch ICS calendar %q: response exceeds %d bytes", cal.ID, maxICSBytes)
	}

	parsedEvents, err := Parse(body, cal, selfEmails, windowStart, windowEnd)
	if err != nil {
		return nil, false, fmt.Errorf("parse ICS calendar %q: %w", cal.ID, err)
	}

	if cacheDir != "" {
		_ = os.MkdirAll(cacheDir, 0o700)
		_ = writeAtomicFileIfChanged(icsPath, body)
		etag := resp.Header.Get("ETag")
		lastMod := resp.Header.Get("Last-Modified")
		if !hasMeta || meta.ETag != etag || meta.LastModified != lastMod {
			newMeta := cacheMeta{
				ETag:         etag,
				LastModified: lastMod,
				UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
			}
			if mb, err := json.Marshal(newMeta); err == nil {
				_ = writeAtomicFileIfChanged(metaPath, mb)
			}
		}
	}

	return parsedEvents, false, nil
}

func normalizeICSURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "webcals://") {
		return "https://" + trimmed[len("webcals://"):]
	}
	if strings.HasPrefix(lower, "webcal://") {
		return "https://" + trimmed[len("webcal://"):]
	}
	return trimmed
}

func validateICSURL(raw string) (*url.URL, error) {
	u, err := url.Parse(normalizeICSURL(raw))
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid ICS URL")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		if syncutil.IsDisallowedRemoteHost(u.Hostname(), true) {
			return nil, fmt.Errorf("ICS URL host %q is not allowed", u.Hostname())
		}
		return u, nil
	case "http":
		host := u.Hostname()
		if syncutil.IsLoopbackHost(host) {
			return u, nil
		}
		return nil, fmt.Errorf("ICS URL must use https:// (got http:// for %s)", host)
	default:
		return nil, fmt.Errorf("ICS URL scheme %q is not allowed", u.Scheme)
	}
}

func isTransientStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= 500
}

func safeCacheBase(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" || out == "." || out == ".." || strings.Contains(out, "..") {
		sum := sha256.Sum256([]byte(id))
		return hex.EncodeToString(sum[:12])
	}
	return out
}

func sanitizeFetchError(calID string, err error, rawURL string, parsed *url.URL) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		msg := redactMessage(urlErr.Err.Error(), rawURL, parsed)
		var netErr net.Error
		if errors.As(urlErr.Err, &netErr) && netErr.Timeout() {
			return &syncutil.RedactedError{
				Msg: fmt.Sprintf("fetch ICS calendar %q timed out: %s", calID, msg),
				Err: err,
			}
		}
		return &syncutil.RedactedError{
			Msg: fmt.Sprintf("fetch ICS calendar %q failed: %s", calID, msg),
			Err: err,
		}
	}
	return &syncutil.RedactedError{
		Msg: fmt.Sprintf("fetch ICS calendar %q failed: %s", calID, redactMessage(err.Error(), rawURL, parsed)),
		Err: err,
	}
}

func redactMessage(msg string, rawURL string, parsed *url.URL) string {
	replacement := "[redacted-url]"
	if parsed != nil && parsed.Host != "" {
		replacement = fmt.Sprintf("%s://%s/[redacted]", parsed.Scheme, parsed.Host)
	}
	out := strings.ReplaceAll(msg, rawURL, replacement)
	if parsed != nil {
		if parsed.User != nil {
			if pw, ok := parsed.User.Password(); ok && pw != "" {
				out = strings.ReplaceAll(out, pw, "[redacted]")
				if escaped := url.QueryEscape(pw); escaped != pw {
					out = strings.ReplaceAll(out, escaped, "[redacted]")
				}
			}
		}
		if rawPath := parsed.EscapedPath(); len(rawPath) > 1 {
			out = strings.ReplaceAll(out, rawPath, "/[redacted]")
		}
		if len(parsed.Path) > 1 && parsed.Path != parsed.EscapedPath() {
			out = strings.ReplaceAll(out, parsed.Path, "/[redacted]")
		}
		if parsed.RawQuery != "" {
			out = strings.ReplaceAll(out, parsed.RawQuery, "[redacted]")
		}
	}
	out = urlPattern.ReplaceAllStringFunc(out, func(match string) string {
		if u, err := url.Parse(match); err == nil && u.Host != "" {
			return fmt.Sprintf("%s://%s/[redacted]", u.Scheme, u.Host)
		}
		return "[redacted-url]"
	})
	return out
}

func writeAtomicFileIfChanged(path string, data []byte) error {
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		if existing, readErr := os.ReadFile(path); readErr == nil && bytes.Equal(existing, data) {
			return nil
		}
	}
	return writeAtomicFile(path, data)
}

func writeAtomicFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
