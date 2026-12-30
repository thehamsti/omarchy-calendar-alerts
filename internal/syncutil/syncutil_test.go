package syncutil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestClassifyError(t *testing.T) {
	if kind, ra := ClassifyError(nil); kind != "" || ra != 0 {
		t.Fatalf("nil error = (%q, %v), want (\"\", 0)", kind, ra)
	}

	authErr := &AuthRequiredError{Provider: "google", Account: "a@b.com", Message: "reauth"}
	wrappedAuth := fmt.Errorf("sync failed: %w", authErr)
	if kind, ra := ClassifyError(wrappedAuth); kind != "auth_expired" || ra != 0 {
		t.Fatalf("wrapped auth error = (%q, %v), want (\"auth_expired\", 0)", kind, ra)
	}

	rlErr := &RateLimitError{Provider: "ics", RetryAfter: 45 * time.Second, StatusCode: 429}
	wrappedRL := fmt.Errorf("stale wrapper: %w", rlErr)
	if kind, ra := ClassifyError(wrappedRL); kind != "rate_limited" || ra != 45*time.Second {
		t.Fatalf("wrapped rate limit error = (%q, %v), want (\"rate_limited\", 45s)", kind, ra)
	}

	parseErr := &ParseError{Message: "bad json", Err: errors.New("unexpected EOF")}
	if kind, ra := ClassifyError(parseErr); kind != "parse" || ra != 0 {
		t.Fatalf("parse error = (%q, %v), want (\"parse\", 0)", kind, ra)
	}

	netCases := []error{
		context.DeadlineExceeded,
		fmt.Errorf("wrapped: %w", syscall.ECONNREFUSED),
		&net.DNSError{Err: "no such host", Name: "example.invalid"},
		&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNRESET},
	}
	for _, tc := range netCases {
		if kind, ra := ClassifyError(tc); kind != "network" || ra != 0 {
			t.Fatalf("ClassifyError(%v) = (%q, %v), want (\"network\", 0)", tc, kind, ra)
		}
	}

	if kind, ra := ClassifyError(errors.New("boom")); kind != "unknown" || ra != 0 {
		t.Fatalf("unknown error = (%q, %v), want (\"unknown\", 0)", kind, ra)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		header string
		want   time.Duration
	}{
		{"", 0},
		{"   ", 0},
		{"not-a-date", 0},
		{"0", 0},
		{"-15", 0},
		{"120", 120 * time.Second},
		{"999999", MaxRetryAfter},
		{"9999999999999999999", MaxRetryAfter},
		{now.Add(90 * time.Second).Format(time.RFC1123), 90 * time.Second},
		{now.Add(3 * time.Hour).Format(time.RFC1123), MaxRetryAfter},
		{now.Add(-10 * time.Second).Format(time.RFC1123), 0},
		{now.Add(45 * time.Second).Format(time.RFC850), 45 * time.Second},
		{now.Add(30 * time.Second).Format(time.ANSIC), 30 * time.Second},
	}

	for _, tc := range cases {
		got := ParseRetryAfter(tc.header, now)
		if got != tc.want {
			t.Fatalf("ParseRetryAfter(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestIsDisallowedRemoteHost(t *testing.T) {
	cases := []struct {
		host          string
		allowLoopback bool
		want          bool
	}{
		{"", false, true},
		{"localhost", false, true},
		{"localhost.", false, true},
		{"sub.localhost", false, true},
		{"localhost", true, false},
		{"127.0.0.1", false, true},
		{"127.0.0.1", true, false},
		{"::1", false, true},
		{"::1", true, false},
		{"[::1]:8080", false, true},
		{"[::1]:8080", true, false},
		{"::ffff:127.0.0.1", false, true},
		{"::ffff:127.0.0.1", true, false},
		{"::ffff:169.254.169.254", true, true},
		{"10.0.0.1", true, true},
		{"172.16.0.5", false, true},
		{"192.168.1.10", true, true},
		{"fc00::1", false, true},
		{"169.254.169.254", false, true},
		{"169.254.169.254", true, true},
		{"fe80::1", true, true},
		{"224.0.0.1", true, true},
		{"ff02::1", true, true},
		{"0.0.0.0", true, true},
		{"0.0.0.1", true, true},
		{"0.255.255.254", false, true},
		{"100.63.255.255", false, false},
		{"100.64.0.0", false, true},
		{"100.64.0.1", true, true},
		{"100.127.255.254", true, true},
		{"100.128.0.0", false, false},
		{"::ffff:100.64.0.1", true, true},
		{"64:ff9b::1", false, true},
		{"64:ff9b::169.254.169.254", true, true},
		{"64:ff9b::127.0.0.1", true, true},
		{"::", true, true},
		{"8.8.8.8", false, false},
		{"www.googleapis.com", false, false},
	}

	for _, tc := range cases {
		got := IsDisallowedRemoteHost(tc.host, tc.allowLoopback)
		if got != tc.want {
			t.Fatalf("IsDisallowedRemoteHost(%q, %v) = %v, want %v", tc.host, tc.allowLoopback, got, tc.want)
		}
	}
}

func TestCheckSafeRedirect(t *testing.T) {
	mustURL := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		return u
	}

	remoteInit := mustURL("https://calendar.example.com/feed.ics")
	loopbackInit := mustURL("http://127.0.0.1:8080/feed.ics")

	if err := CheckSafeRedirect(remoteInit, &http.Request{URL: mustURL("https://cdn.example.com/feed.ics")}, nil); err != nil {
		t.Fatalf("expected safe https redirect allowed, got %v", err)
	}
	if err := CheckSafeRedirect(remoteInit, &http.Request{URL: mustURL("http://cdn.example.com/feed.ics")}, nil); err == nil {
		t.Fatal("expected downgrade to http rejected")
	}
	for _, bad := range []string{
		"https://127.0.0.1/secret",
		"https://localhost/secret",
		"https://10.0.0.1/secret",
		"https://169.254.169.254/latest/meta-data/",
		"https://[::1]/secret",
	} {
		if err := CheckSafeRedirect(remoteInit, &http.Request{URL: mustURL(bad)}, nil); err == nil {
			t.Fatalf("expected remote redirect to %q rejected", bad)
		}
	}

	if err := CheckSafeRedirect(loopbackInit, &http.Request{URL: mustURL("http://localhost:9090/next")}, nil); err != nil {
		t.Fatalf("expected loopback redirect allowed, got %v", err)
	}
	if err := CheckSafeRedirect(loopbackInit, &http.Request{URL: mustURL("http://169.254.169.254/latest/meta-data/")}, nil); err == nil {
		t.Fatal("expected redirect to metadata IP rejected even from loopback")
	}

	via := make([]*http.Request, MaxRedirects)
	if err := CheckSafeRedirect(remoteInit, &http.Request{URL: mustURL("https://cdn.example.com/ok")}, via); err == nil {
		t.Fatal("expected redirect chain >= MaxRedirects rejected")
	}
}

func TestNewHardenedHTTPClient(t *testing.T) {
	c1 := NewHardenedHTTPClient(0)
	c2 := NewHardenedHTTPClient(12 * time.Second)
	if c1.Timeout != 20*time.Second {
		t.Fatalf("expected default timeout 20s, got %v", c1.Timeout)
	}
	if c2.Timeout != 12*time.Second {
		t.Fatalf("expected timeout 12s, got %v", c2.Timeout)
	}
	tr1, ok := c1.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", c1.Transport)
	}
	tr2, ok := c2.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", c2.Transport)
	}
	if tr1 != tr2 {
		t.Fatal("expected clients to share hardened transport")
	}
	if tr1.MaxIdleConns != 32 || tr1.MaxIdleConnsPerHost != 8 || tr1.IdleConnTimeout != 90*time.Second || tr1.TLSHandshakeTimeout != 10*time.Second || tr1.ResponseHeaderTimeout != 15*time.Second || !tr1.ForceAttemptHTTP2 {
		t.Fatalf("unexpected transport settings: %+v", tr1)
	}
}

func TestIsDisallowedRemoteIPAndRedactedError(t *testing.T) {
	if !IsDisallowedRemoteIP(netip.Addr{}, true) {
		t.Fatal("invalid addr must be disallowed")
	}
	if !IsDisallowedRemoteIP(netip.MustParseAddr("100.64.0.10"), true) {
		t.Fatal("CGNAT IP must be disallowed")
	}
	if !IsDisallowedRemoteIP(netip.MustParseAddr("0.1.2.3"), true) {
		t.Fatal("0.0.0.0/8 IP must be disallowed")
	}
	if !IsDisallowedRemoteIP(netip.MustParseAddr("64:ff9b::a9fe:a9fe"), true) {
		t.Fatal("NAT64 IP must be disallowed")
	}
	if IsDisallowedRemoteIP(netip.MustParseAddr("127.0.0.1"), true) {
		t.Fatal("loopback IP should be allowed when allowLoopback=true")
	}
	if !IsDisallowedRemoteIP(netip.MustParseAddr("127.0.0.1"), false) {
		t.Fatal("loopback IP should be disallowed when allowLoopback=false")
	}

	wrapped := &RedactedError{
		Msg: "fetch failed: [redacted]",
		Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED},
	}
	if strings.Contains(wrapped.Error(), "refused") {
		t.Fatalf("RedactedError leaked wrapped error: %q", wrapped.Error())
	}
	if kind, _ := ClassifyError(wrapped); kind != "network" {
		t.Fatalf("ClassifyError(RedactedError) = %q, want network", kind)
	}
}

func TestSharedTransportConnectTimeSSRFGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := NewHardenedHTTPClient(5 * time.Second)

	reqDenied, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := client.Do(reqDenied); err == nil {
		resp.Body.Close()
		t.Fatal("expected loopback dial rejected without WithAllowLoopback(true)")
	} else if !strings.Contains(err.Error(), "disallowed") {
		t.Fatalf("expected disallowed host error, got %v", err)
	}

	reqAllowed, err := http.NewRequestWithContext(WithAllowLoopback(context.Background(), true), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(reqAllowed)
	if err != nil {
		t.Fatalf("expected loopback dial allowed with WithAllowLoopback(true), got %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}

	reqCGNAT, err := http.NewRequestWithContext(WithAllowLoopback(context.Background(), true), http.MethodGet, "http://100.64.0.1:8080/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := client.Do(reqCGNAT); err == nil {
		resp.Body.Close()
		t.Fatal("expected CGNAT dial rejected even with allowLoopback=true")
	} else if !strings.Contains(err.Error(), "disallowed") {
		t.Fatalf("expected disallowed host error for CGNAT, got %v", err)
	}
}
