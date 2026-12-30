package syncutil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	MaxRetryAfter = 2 * time.Hour
	MaxRedirects  = 10
)

type AuthRequiredError struct {
	Provider string
	Account  string
	Message  string
	Err      error
}

func (e *AuthRequiredError) Error() string {
	if e == nil {
		return "authentication required"
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Provider != "" && e.Account != "" {
		return fmt.Sprintf("%s authentication required for %s", e.Provider, e.Account)
	}
	if e.Provider != "" {
		return fmt.Sprintf("%s authentication required", e.Provider)
	}
	return "authentication required"
}

func (e *AuthRequiredError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type RateLimitError struct {
	Provider   string
	RetryAfter time.Duration
	StatusCode int
	Message    string
	Err        error
}

func (e *RateLimitError) Error() string {
	if e == nil {
		return "rate limited"
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Provider != "" {
		if e.StatusCode > 0 {
			return fmt.Sprintf("%s rate limited (HTTP %d)", e.Provider, e.StatusCode)
		}
		return fmt.Sprintf("%s rate limited", e.Provider)
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("rate limited (HTTP %d)", e.StatusCode)
	}
	return "rate limited"
}

func (e *RateLimitError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type RedactedError struct {
	Msg string
	Err error
}

func (e *RedactedError) Error() string {
	if e == nil {
		return ""
	}
	return e.Msg
}

func (e *RedactedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type ParseError struct {
	Message string
	Err     error
}

func (e *ParseError) Error() string {
	if e == nil {
		return "parse error"
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "parse error"
}

func (e *ParseError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func ClassifyError(err error) (kind string, retryAfter time.Duration) {
	if err == nil {
		return "", 0
	}

	var authErr *AuthRequiredError
	if errors.As(err, &authErr) {
		return "auth_expired", 0
	}

	var rlErr *RateLimitError
	if errors.As(err, &rlErr) {
		return "rate_limited", rlErr.RetryAfter
	}

	var parseErr *ParseError
	if errors.As(err, &parseErr) {
		return "parse", 0
	}

	var netErr net.Error
	var dnsErr *net.DNSError
	var opErr *net.OpError
	if errors.As(err, &netErr) ||
		errors.As(err, &dnsErr) ||
		errors.As(err, &opErr) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) {
		return "network", 0
	}

	return "unknown", 0
}

func ParseRetryAfter(header string, now time.Time) time.Duration {
	raw := strings.TrimSpace(header)
	if raw == "" {
		return 0
	}

	if secs, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		maxSecs := int64(MaxRetryAfter / time.Second)
		if secs >= maxSecs {
			return MaxRetryAfter
		}
		return time.Duration(secs) * time.Second
	} else if errors.Is(err, strconv.ErrRange) {
		if strings.HasPrefix(raw, "-") {
			return 0
		}
		return MaxRetryAfter
	}

	layouts := []string{
		time.RFC1123,
		time.RFC850,
		time.ANSIC,
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			d := t.Sub(now)
			if d <= 0 {
				return 0
			}
			if d > MaxRetryAfter {
				return MaxRetryAfter
			}
			return d
		}
	}

	return 0
}

type allowLoopbackContextKey struct{}

func WithAllowLoopback(ctx context.Context, allow bool) context.Context {
	return context.WithValue(ctx, allowLoopbackContextKey{}, allow)
}

func allowLoopbackFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	allow, _ := ctx.Value(allowLoopbackContextKey{}).(bool)
	return allow
}

var disallowedRemotePrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("64:ff9b::/96"),
}

var sharedDialer = &net.Dialer{
	Timeout:   10 * time.Second,
	KeepAlive: 30 * time.Second,
}

func dialSafeContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	allowLoopback := allowLoopbackFromContext(ctx)
	if IsDisallowedRemoteHost(host, allowLoopback) {
		return nil, fmt.Errorf("dial to disallowed host %q rejected", host)
	}
	trimmed := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if parsedIP, parseErr := netip.ParseAddr(trimmed); parseErr == nil {
		if IsDisallowedRemoteIP(parsedIP, allowLoopback) {
			return nil, fmt.Errorf("dial to disallowed IP %q rejected", parsedIP)
		}
		return sharedDialer.DialContext(ctx, network, addr)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no IP addresses resolved for host %q", host)
	}
	for _, ipAddr := range ips {
		addrIP, ok := netip.AddrFromSlice(ipAddr.IP)
		if !ok {
			return nil, fmt.Errorf("invalid resolved IP for host %q", host)
		}
		if IsDisallowedRemoteIP(addrIP, allowLoopback) {
			return nil, fmt.Errorf("dial to disallowed resolved IP %q for host %q rejected", addrIP, host)
		}
	}
	var lastErr error
	for _, ipAddr := range ips {
		target := net.JoinHostPort(ipAddr.String(), port)
		conn, err := sharedDialer.DialContext(ctx, network, target)
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

var sharedTransport = &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           dialSafeContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          32,
	MaxIdleConnsPerHost:   8,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ResponseHeaderTimeout: 15 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
}

func NewHardenedHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &http.Client{
		Transport: sharedTransport,
		Timeout:   timeout,
	}
}

func IsLoopbackHost(host string) bool {
	h := normalizeHost(host)
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(h)
	if err != nil {
		return false
	}
	return addr.Unmap().IsLoopback()
}

func IsDisallowedRemoteIP(ip netip.Addr, allowLoopback bool) bool {
	if !ip.IsValid() {
		return true
	}
	addr := ip.Unmap()
	if addr.IsLoopback() {
		return !allowLoopback
	}
	if addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	for _, prefix := range disallowedRemotePrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func IsDisallowedRemoteHost(host string, allowLoopback bool) bool {
	h := normalizeHost(host)
	if h == "" {
		return true
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return !allowLoopback
	}
	addr, err := netip.ParseAddr(h)
	if err != nil {
		return false
	}
	return IsDisallowedRemoteIP(addr, allowLoopback)
}

func CheckSafeRedirect(initialURL *url.URL, req *http.Request, via []*http.Request) error {
	if len(via) >= MaxRedirects {
		return fmt.Errorf("stopped after %d redirects", MaxRedirects)
	}
	origin := initialURL
	if origin == nil && len(via) > 0 {
		origin = via[0].URL
	}
	allowLoopback := origin != nil && IsLoopbackHost(origin.Hostname())

	if req == nil || req.URL == nil || req.URL.Host == "" {
		return errors.New("redirect target URL is invalid")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if allowLoopback {
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("redirect scheme %q is not allowed", req.URL.Scheme)
		}
	} else if scheme != "https" {
		return fmt.Errorf("redirect must use https:// (got %s://)", req.URL.Scheme)
	}

	targetHost := req.URL.Hostname()
	if IsDisallowedRemoteHost(targetHost, allowLoopback) {
		return fmt.Errorf("redirect to disallowed host %q rejected", targetHost)
	}
	return nil
}

func normalizeHost(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if split, _, err := net.SplitHostPort(h); err == nil {
		h = split
	}
	h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	return h
}
