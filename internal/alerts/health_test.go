package alerts

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

func TestWithStateLockMutualExclusion(t *testing.T) {
	dir := t.TempDir()
	var active atomic.Int32
	var maxActive atomic.Int32
	var wg sync.WaitGroup

	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := WithStateLock(dir, 3*time.Second, func() error {
				cur := active.Add(1)
				for {
					prev := maxActive.Load()
					if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
						break
					}
				}
				time.Sleep(30 * time.Millisecond)
				active.Add(-1)
				return nil
			})
			if err != nil {
				t.Errorf("WithStateLock failed: %v", err)
			}
		}()
	}

	wg.Wait()
	if got := maxActive.Load(); got != 1 {
		t.Fatalf("max concurrent holders = %d, want 1", got)
	}

	info, err := os.Stat(filepath.Join(dir, lockFileName))
	if err != nil {
		t.Fatalf("stat lock file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("lock file mode = %o, want 0600", perm)
	}
}

func TestWithStateLockTimeout(t *testing.T) {
	dir := t.TempDir()
	locked := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)

	go func() {
		done <- WithStateLock(dir, time.Second, func() error {
			close(locked)
			<-release
			return nil
		})
	}()

	<-locked
	start := time.Now()
	err := WithStateLock(dir, 90*time.Millisecond, func() error {
		t.Fatal("callback must not run while lock is held")
		return nil
	})
	elapsed := time.Since(start)
	close(release)

	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
	if elapsed < 75*time.Millisecond {
		t.Fatalf("timed out too early: %s", elapsed)
	}
	if holderErr := <-done; holderErr != nil {
		t.Fatalf("holder error: %v", holderErr)
	}

	lockFile, err := os.OpenFile(filepath.Join(dir, lockFileName), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("reopen lock file: %v", err)
	}
	defer func() { _ = lockFile.Close() }()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("expected lock released after return, got %v", err)
	}
	_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
}

func TestWithLockFileIndependentNames(t *testing.T) {
	dir := t.TempDir()
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)

	go func() {
		done <- WithLockFile(dir, ".sync.lock", time.Second, func() error {
			close(entered)
			<-release
			return nil
		})
	}()

	<-entered
	if err := WithStateLock(dir, 200*time.Millisecond, func() error {
		return nil
	}); err != nil {
		close(release)
		t.Fatalf("WithStateLock must not block on .sync.lock: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("sync lock holder error: %v", err)
	}
}

func TestComputeBackoff(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		failures   int
		kind       string
		retryAfter time.Duration
		want       time.Duration
	}{
		{name: "1st failure", failures: 1, kind: "network", want: 2 * time.Minute},
		{name: "2nd failure", failures: 2, kind: "network", want: 5 * time.Minute},
		{name: "3rd failure", failures: 3, kind: "network", want: 15 * time.Minute},
		{name: "4th failure", failures: 4, kind: "network", want: 30 * time.Minute},
		{name: "5th failure capped", failures: 5, kind: "network", want: 60 * time.Minute},
		{name: "9th failure capped", failures: 9, kind: "rate_limited", want: 60 * time.Minute},
		{name: "retry-after overrides base", failures: 1, kind: "rate_limited", retryAfter: 12 * time.Minute, want: 12 * time.Minute},
		{name: "retry-after shorter than base ignored", failures: 3, kind: "rate_limited", retryAfter: 5 * time.Minute, want: 15 * time.Minute},
		{name: "retry-after capped at 60m", failures: 1, kind: "rate_limited", retryAfter: 2 * time.Hour, want: 60 * time.Minute},
		{name: "auth expired 30m", failures: 1, kind: "auth_expired", want: 30 * time.Minute},
		{name: "auth expired ignores shorter retry-after", failures: 1, kind: "auth_expired", retryAfter: 5 * time.Minute, want: 30 * time.Minute},
		{name: "auth expired allows longer capped retry-after", failures: 1, kind: "auth_expired", retryAfter: 90 * time.Minute, want: 60 * time.Minute},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeBackoff(tc.failures, tc.kind, tc.retryAfter, now)
			want := now.Add(tc.want)
			if !got.Equal(want) {
				t.Fatalf("ComputeBackoff() = %v, want %v (delta %s)", got, want, got.Sub(now))
			}
		})
	}
}

func TestEvaluateFailureAlertsAuthExpiredDedupAndRecovery(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	st := newState()

	statuses := []model.CalendarStatus{
		{ID: "g1", Name: "Primary", Kind: "google", AccountEmail: "alex.rivera@company.com", Enabled: true, Error: "invalid_grant", ErrorKind: "auth_expired", UsingCache: true},
		{ID: "g2", Name: "Engineering", Kind: "google", AccountEmail: "alex.rivera@company.com", Enabled: true, Error: "invalid_grant", ErrorKind: "auth_expired"},
		{ID: "g3", Name: "Interviews", Kind: "google", AccountEmail: "alex.rivera@company.com", Enabled: true, Error: "invalid_grant", ErrorKind: "auth_expired"},
		{ID: "g4", Name: "PTO", Kind: "google", AccountEmail: "Alex.Rivera@company.com", Enabled: true, Error: "invalid_grant", ErrorKind: "auth_expired"},
		{ID: "a1", Name: "iCloud Home", Kind: "apple", AccountEmail: "me@icloud.com", Enabled: true, Error: "401 Unauthorized", ErrorKind: "auth_expired"},
		{ID: "d1", Name: "Disabled", Kind: "google", AccountEmail: "disabled@example.com", Enabled: false, Error: "invalid_grant", ErrorKind: "auth_expired"},
	}

	for _, cs := range statuses {
		if cs.Enabled {
			RecordCalendarFailure(st, cs.ID, cs.ErrorKind, cs.Error, 0, now)
		}
	}

	alerts := EvaluateFailureAlerts(statuses, st, now)
	if len(alerts) != 2 {
		t.Fatalf("got %d alerts, want 2 (1 deduped google + 1 apple): %+v", len(alerts), alerts)
	}
	if alerts[0].Summary != "Sign-in required: alex.rivera@company.com" {
		t.Fatalf("unexpected google summary: %q", alerts[0].Summary)
	}
	if alerts[0].Urgency != "sticky" || alerts[0].Glyph != "\U000F002A" {
		t.Fatalf("unexpected google urgency/glyph: %+v", alerts[0])
	}
	wantBody := "Calendar sync paused for Primary. Reconnect to keep meeting alerts working. (showing cached schedule)"
	if alerts[0].Body != wantBody {
		t.Fatalf("got body %q, want %q", alerts[0].Body, wantBody)
	}

	for _, fa := range alerts {
		MarkFailureNotified(st, fa, statuses, now)
	}
	for _, id := range []string{"g1", "g2", "g3", "g4", "a1"} {
		h := st.CalendarHealth[id]
		if h == nil || !h.NotifiedOutage || h.LastNotifiedKind != "auth_expired" || !h.LastNotifiedAt.Equal(now) {
			t.Fatalf("calendar %s not marked notified: %+v", id, h)
		}
	}

	if again := EvaluateFailureAlerts(statuses, st, now.Add(2*time.Hour)); len(again) != 0 {
		t.Fatalf("expected cooldown to suppress alerts, got %+v", again)
	}

	afterCooldown := EvaluateFailureAlerts(statuses, st, now.Add(FailureNotifyCooldown))
	if len(afterCooldown) != 2 {
		t.Fatalf("expected alerts after cooldown, got %d", len(afterCooldown))
	}

	wasOutage := RecordCalendarSuccess(st, "g1", now.Add(30*time.Minute))
	if !wasOutage {
		t.Fatal("expected RecordCalendarSuccess to report prior notified outage")
	}
	if backedOff, _ := IsBackedOff(st, "g1", now.Add(30*time.Minute)); backedOff {
		t.Fatal("expected backoff cleared after success")
	}
	if h := st.CalendarHealth["g1"]; h.ConsecutiveFailures != 0 || h.LastErrorKind != "" || h.NotifiedOutage {
		t.Fatalf("expected health reset after success, got %+v", h)
	}

	RecordCalendarFailure(st, "g1", "auth_expired", "invalid_grant again", 0, now.Add(35*time.Minute))
	refired := EvaluateFailureAlerts(statuses[:1], st, now.Add(35*time.Minute))
	if len(refired) != 1 {
		t.Fatalf("expected future outage after recovery to notify again, got %d", len(refired))
	}

	ClearCalendarHealth(st, "a1")
	if _, ok := st.CalendarHealth["a1"]; ok {
		t.Fatal("expected ClearCalendarHealth to remove entry")
	}
}

func TestMarkFailureNotifiedOnlyStampsAuthExpiredSiblings(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	st := newState()
	statuses := []model.CalendarStatus{
		{ID: "g-auth-1", Kind: "google", AccountEmail: "alice@example.com", Enabled: true, Error: "invalid_grant", ErrorKind: "auth_expired"},
		{ID: "g-auth-2", Kind: "google", AccountEmail: "Alice@Example.com", Enabled: true, Error: "invalid_grant", ErrorKind: "auth_expired"},
		{ID: "g-net", Kind: "google", AccountEmail: "alice@example.com", Enabled: true, Error: "timeout", ErrorKind: "network"},
		{ID: "g-ok", Kind: "google", AccountEmail: "alice@example.com", Enabled: true},
	}

	fa := FailureAlert{
		CalendarID:   "g-auth-1",
		CalendarKind: "google",
		AccountEmail: "alice@example.com",
		ErrorKind:    "auth_expired",
	}
	MarkFailureNotified(st, fa, statuses, now)

	for _, id := range []string{"g-auth-1", "g-auth-2"} {
		h := st.CalendarHealth[id]
		if h == nil || !h.NotifiedOutage || h.LastNotifiedKind != "auth_expired" {
			t.Fatalf("expected %s marked auth_expired notified, got %+v", id, h)
		}
	}
	for _, id := range []string{"g-net", "g-ok"} {
		if h := st.CalendarHealth[id]; h != nil && h.NotifiedOutage {
			t.Fatalf("expected non-auth_expired sibling %s untouched, got %+v", id, h)
		}
	}
}

func TestEvaluateFailureAlertsThresholdAndCooldown(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	st := newState()

	RecordCalendarFailure(st, "net1", "network", "dial tcp timeout", 0, now)
	statuses := []model.CalendarStatus{
		{ID: "net1", Name: "Team", Kind: "ics", Enabled: true, Error: "<b>dial tcp timeout</b>", ErrorKind: "network", UsingCache: true, ConsecutiveFailures: 1},
	}
	if got := EvaluateFailureAlerts(statuses, st, now); len(got) != 0 {
		t.Fatalf("1st failure should not notify, got %+v", got)
	}

	RecordCalendarFailure(st, "net1", "network", "dial tcp timeout", 0, now.Add(2*time.Minute))
	statuses[0].ConsecutiveFailures = 2
	if got := EvaluateFailureAlerts(statuses, st, now.Add(2*time.Minute)); len(got) != 0 {
		t.Fatalf("2nd failure should not notify, got %+v", got)
	}

	RecordCalendarFailure(st, "net1", "rate_limited", "HTTP 429", 0, now.Add(7*time.Minute))
	statuses[0].ConsecutiveFailures = 3
	statuses[0].ErrorKind = "rate_limited"
	statuses[0].Error = "HTTP 429"
	got := EvaluateFailureAlerts(statuses, st, now.Add(7*time.Minute))
	if len(got) != 1 {
		t.Fatalf("3rd failure should notify, got %d", len(got))
	}
	if got[0].Summary != "Calendar rate limited: Team" || got[0].Urgency != "normal" {
		t.Fatalf("unexpected rate limit alert: %+v", got[0])
	}
	if got[0].Body != "Upstream rate limit hit; backing off automatically. (showing cached schedule)" {
		t.Fatalf("unexpected rate limit body: %q", got[0].Body)
	}

	MarkFailureNotified(st, got[0], statuses, now.Add(7*time.Minute))
	if again := EvaluateFailureAlerts(statuses, st, now.Add(3*time.Hour)); len(again) != 0 {
		t.Fatalf("expected 6h cooldown to suppress rate_limited repeat, got %+v", again)
	}

	statuses[0].ErrorKind = "network"
	statuses[0].Error = "<script>boom</script>"
	netAlert := EvaluateFailureAlerts(statuses, st, now.Add(10*time.Minute))
	if len(netAlert) != 1 {
		t.Fatalf("different error kind should notify, got %d", len(netAlert))
	}
	if netAlert[0].Summary != "Calendar sync failing: Team" || strings.ContainsAny(netAlert[0].Body, "<>") {
		t.Fatalf("unexpected sanitized network alert: %+v", netAlert[0])
	}
}

func TestComputeHealthState(t *testing.T) {
	if got := ComputeHealthState([]model.CalendarStatus{
		{ID: "1", Enabled: true},
		{ID: "2", Enabled: false, Error: "invalid_grant", ErrorKind: "auth_expired"},
	}); got != "ok" {
		t.Fatalf("got %q, want ok", got)
	}

	if got := ComputeHealthState([]model.CalendarStatus{
		{ID: "1", Enabled: true, ConsecutiveFailures: 2},
	}); got != "degraded" {
		t.Fatalf("got %q, want degraded", got)
	}

	if got := ComputeHealthState([]model.CalendarStatus{
		{ID: "1", Enabled: true, Error: "timeout", ErrorKind: "network"},
		{ID: "2", Enabled: true, Error: "invalid_grant", ErrorKind: "auth_expired"},
	}); got != "auth_required" {
		t.Fatalf("got %q, want auth_required", got)
	}
}

func TestStatePrunesOnlyStaleHealthyCalendarHealth(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	st := newState()
	st.CalendarHealth["stale-healthy"] = &CalendarHealthState{
		LastSyncedAt: now.Add(-8 * 24 * time.Hour),
	}
	st.CalendarHealth["recent-healthy"] = &CalendarHealthState{
		LastSyncedAt: now.Add(-2 * 24 * time.Hour),
	}
	st.CalendarHealth["stale-failing"] = &CalendarHealthState{
		ConsecutiveFailures: 3,
		LastErrorKind:       "network",
		LastSyncedAt:        now.Add(-10 * 24 * time.Hour),
	}
	st.CalendarHealth["stale-backoff"] = &CalendarHealthState{
		BackoffUntil: now.Add(30 * time.Minute),
		LastSyncedAt: now.Add(-10 * 24 * time.Hour),
	}

	if err := SaveState(dir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	loaded, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if _, ok := loaded.CalendarHealth["stale-healthy"]; ok {
		t.Fatal("expected stale-healthy entry pruned")
	}
	for _, keep := range []string{"recent-healthy", "stale-failing", "stale-backoff"} {
		if _, ok := loaded.CalendarHealth[keep]; !ok {
			t.Fatalf("expected %s kept", keep)
		}
	}
}

func TestBuildFailureNotificationArgs(t *testing.T) {
	bin := "/usr/local/bin/omarchy-calendar-alerts"

	t.Run("google auth_expired", func(t *testing.T) {
		fa := FailureAlert{
			CalendarID:   "g1",
			CalendarName: "Work",
			CalendarKind: "google",
			AccountEmail: "alex.rivera@company.com",
			ErrorKind:    "auth_expired",
			Summary:      "Sign-in required: <alex.rivera@company.com>",
			Body:         "Calendar sync paused for <b>Work</b>.",
			Glyph:        "\U000F002A",
			Urgency:      "sticky",
		}
		got := BuildFailureNotificationArgs(fa, bin)
		want := []string{
			"--app-name", "Calendar Alerts",
			"-g", "\U000F002A",
			"-u", "normal", "--sticky",
			"Sign-in required: ‹alex.rivera@company.com›",
			"Calendar sync paused for ‹b›Work‹/b›.",
			"--action", "Reconnect", bin, "google-auth", "--account", "alex.rivera@company.com", "--add-calendars=false",
			"--action", "Open Panel", "omarchy-shell", "hamsti.calendar-alerts", "open",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got  %#v\nwant %#v", got, want)
		}
		verifyAgainstOmarchyNotificationSend(t, got)
	})

	t.Run("google auth_expired unsafe account falls back to settings", func(t *testing.T) {
		fa := FailureAlert{
			CalendarKind: "google",
			AccountEmail: "--inject",
			ErrorKind:    "auth_expired",
			Summary:      "Sign-in required",
			Body:         "Reconnect required.",
			Glyph:        "\U000F002A",
			Urgency:      "sticky",
		}
		got := BuildFailureNotificationArgs(fa, bin)
		want := []string{
			"--app-name", "Calendar Alerts",
			"-g", "\U000F002A",
			"-u", "normal", "--sticky",
			"Sign-in required",
			"Reconnect required.",
			"--action", "Open Settings", "omarchy-shell", "hamsti.calendar-alerts", "open",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got  %#v\nwant %#v", got, want)
		}
		verifyAgainstOmarchyNotificationSend(t, got)
	})

	t.Run("apple auth_expired", func(t *testing.T) {
		fa := FailureAlert{
			CalendarID:   "a1",
			CalendarName: "iCloud",
			CalendarKind: "apple",
			AccountEmail: "me@icloud.com",
			ErrorKind:    "auth_expired",
			Summary:      "Sign-in required: me@icloud.com",
			Body:         "Calendar sync paused for iCloud. Reconnect to keep meeting alerts working.",
			Glyph:        "\U000F002A",
			Urgency:      "sticky",
		}
		got := BuildFailureNotificationArgs(fa, bin)
		want := []string{
			"--app-name", "Calendar Alerts",
			"-g", "\U000F002A",
			"-u", "normal", "--sticky",
			fa.Summary,
			fa.Body,
			"--action", "Open Settings", "omarchy-shell", "hamsti.calendar-alerts", "open",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got  %#v\nwant %#v", got, want)
		}
		verifyAgainstOmarchyNotificationSend(t, got)
	})

	t.Run("network failure", func(t *testing.T) {
		fa := FailureAlert{
			CalendarID:   "n1",
			CalendarName: "Work",
			CalendarKind: "ics",
			ErrorKind:    "network",
			Summary:      "Calendar sync failing: Work",
			Body:         "dial tcp timeout (showing cached schedule)",
			Glyph:        "\U000F002A",
			Urgency:      "normal",
		}
		got := BuildFailureNotificationArgs(fa, bin)
		want := []string{
			"--app-name", "Calendar Alerts",
			"-g", "\U000F002A",
			"-u", "normal",
			fa.Summary,
			fa.Body,
			"--action", "Retry Now", bin, "sync", "--force", "--check-alerts",
			"--action", "Open Panel", "omarchy-shell", "hamsti.calendar-alerts", "open",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got  %#v\nwant %#v", got, want)
		}
		verifyAgainstOmarchyNotificationSend(t, got)
	})
}

func TestSendFailureUsesInjectedRunner(t *testing.T) {
	origNotify := runNotify
	t.Cleanup(func() { runNotify = origNotify })

	var gotCmd string
	var gotArgs []string
	runNotify = func(name string, args ...string) error {
		gotCmd = name
		gotArgs = args
		return nil
	}

	fa := FailureAlert{
		CalendarKind: "google",
		AccountEmail: "alex.rivera@company.com",
		ErrorKind:    "auth_expired",
		Summary:      "Sign-in required: alex.rivera@company.com",
		Body:         "Calendar sync paused.",
		Glyph:        "\U000F002A",
		Urgency:      "sticky",
	}
	if err := SendFailure(fa, "/bin/app"); err != nil {
		t.Fatalf("SendFailure: %v", err)
	}
	if gotCmd != "omarchy-notification-send" {
		t.Fatalf("got cmd %q, want omarchy-notification-send", gotCmd)
	}
	if !slices.Equal(gotArgs, BuildFailureNotificationArgs(fa, "/bin/app")) {
		t.Fatalf("SendFailure args mismatch: %#v", gotArgs)
	}
}

func verifyAgainstOmarchyNotificationSend(t *testing.T, args []string) {
	t.Helper()
	const scriptPath = "/usr/bin/omarchy-notification-send"
	if _, err := os.Stat(scriptPath); err != nil {
		t.Skip("omarchy-notification-send not installed")
	}

	fakeBin := t.TempDir()
	logFile := filepath.Join(fakeBin, "busctl.log")
	busctlStub := filepath.Join(fakeBin, "busctl")
	stub := "#!/bin/bash\nprintf '%s\\0' \"$@\" > \"" + logFile + "\"\n"
	if err := os.WriteFile(busctlStub, []byte(stub), 0o755); err != nil {
		t.Fatalf("write busctl stub: %v", err)
	}

	cmd := exec.Command(scriptPath, args...)
	cmd.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("omarchy-notification-send rejected args %#v: %v\n%s", args, err, out)
	}
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("expected busctl invocation: %v", err)
	}
	if !strings.Contains(string(data), "omarchy-actions") {
		t.Fatalf("expected omarchy-actions hint in busctl args: %q", string(data))
	}
}
