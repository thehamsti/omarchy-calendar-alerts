package alerts

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

func baseEvent(start time.Time) model.Event {
	return model.Event{
		ID:             "evt1",
		CalendarID:     "cal1",
		CalendarName:   "Work",
		AccountEmail:   "alex.rivera@company.com",
		Title:          "Weekly Engineering Sync",
		Start:          start,
		End:            start.Add(30 * time.Minute),
		Status:         "confirmed",
		ResponseStatus: "accepted",
		Meeting: &model.MeetingLink{
			URL:      "https://meet.google.com/abc-defg-hij",
			Provider: "google-meet",
			Label:    "Google Meet",
			Source:   "hangoutLink",
		},
	}
}

func TestEvaluateAlertsLeadStagesAndDedup(t *testing.T) {
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	ev := baseEvent(start)
	defaults := []int{10, 2, 0}
	st := newState()

	at10m := start.Add(-10 * time.Minute)
	got := EvaluateAlerts([]model.Event{ev}, st, defaults, true, at10m)
	if len(got) != 1 {
		t.Fatalf("at 10m: got %d alerts, want 1", len(got))
	}
	if got[0].StageKey != "lead:10" || got[0].Urgency != "normal" {
		t.Fatalf("at 10m: got stage=%s urgency=%s, want lead:10 normal", got[0].StageKey, got[0].Urgency)
	}
	if got[0].Summary != "In 10m: Weekly Engineering Sync" {
		t.Fatalf("at 10m: unexpected summary %q", got[0].Summary)
	}
	if got[0].Glyph != "\U000F0567" {
		t.Fatalf("at 10m: unexpected glyph %q", got[0].Glyph)
	}
	wantBody := "10:00–10:30 · alex.rivera@company.com\nGoogle Meet (company.com)"
	if got[0].Body != wantBody {
		t.Fatalf("at 10m: got body %q, want %q", got[0].Body, wantBody)
	}

	MarkFired(st, got[0], at10m)
	if again := EvaluateAlerts([]model.Event{ev}, st, defaults, true, at10m.Add(30*time.Second)); len(again) != 0 {
		t.Fatalf("dedup at 9.5m: got %d alerts, want 0", len(again))
	}

	at2m := start.Add(-2 * time.Minute)
	got = EvaluateAlerts([]model.Event{ev}, st, defaults, true, at2m)
	if len(got) != 1 || got[0].StageKey != "lead:2" || got[0].Urgency != "sticky" {
		t.Fatalf("at 2m: got %+v, want single lead:2 sticky", got)
	}
	if got[0].Summary != "In 2m: Weekly Engineering Sync" {
		t.Fatalf("at 2m: unexpected summary %q", got[0].Summary)
	}
	MarkFired(st, got[0], at2m)

	at0m := start.Add(15 * time.Second)
	got = EvaluateAlerts([]model.Event{ev}, st, defaults, true, at0m)
	if len(got) != 1 || got[0].StageKey != "lead:0" || got[0].Urgency != "critical" {
		t.Fatalf("at 0m: got %+v, want single lead:0 critical", got)
	}
	if got[0].Summary != "Starting now: Weekly Engineering Sync" {
		t.Fatalf("at 0m: unexpected summary %q", got[0].Summary)
	}
	MarkFired(st, got[0], at0m)

	if late := EvaluateAlerts([]model.Event{ev}, st, defaults, true, start.Add(3*time.Minute)); len(late) != 0 {
		t.Fatalf("after fired 0m: got %d alerts, want 0", len(late))
	}
}

func TestEvaluateAlertsCoalescesMultipleDueStages(t *testing.T) {
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	ev := baseEvent(start)
	ev.AlertMinutes = []int{3, 2, 0}
	st := newState()

	now := start.Add(-90 * time.Second)
	got := EvaluateAlerts([]model.Event{ev}, st, nil, false, now)
	if len(got) != 1 {
		t.Fatalf("coalesce: got %d alerts, want 1", len(got))
	}
	if got[0].StageKey != "lead:2" || got[0].LeadMinutes != 2 {
		t.Fatalf("coalesce: got %s (lead %d), want lead:2", got[0].StageKey, got[0].LeadMinutes)
	}

	MarkFired(st, got[0], now)
	if _, ok := st.Fired["evt1:lead:2"]; !ok {
		t.Fatalf("expected evt1:lead:2 in Fired map, got %v", st.Fired)
	}
	if _, ok := st.Fired["evt1:lead:3"]; !ok {
		t.Fatalf("expected skipped coarser evt1:lead:3 in Fired map, got %v", st.Fired)
	}

	if again := EvaluateAlerts([]model.Event{ev}, st, nil, false, now.Add(10*time.Second)); len(again) != 0 {
		t.Fatalf("after coalesce mark: got %d alerts, want 0", len(again))
	}
}

func TestEvaluateAlertsZeroLeadLateWakeWindow(t *testing.T) {
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	ev := baseEvent(start)
	ev.End = start.Add(10 * time.Minute)
	st := newState()

	got := EvaluateAlerts([]model.Event{ev}, st, []int{10, 0}, false, start.Add(4*time.Minute))
	if len(got) != 1 || got[0].StageKey != "lead:0" || got[0].Urgency != "critical" {
		t.Fatalf("at +4m: got %+v, want lead:0 critical", got)
	}
	if got := EvaluateAlerts([]model.Event{ev}, st, []int{10, 0}, false, start.Add(6*time.Minute)); len(got) != 0 {
		t.Fatalf("at +6m on 10m meeting: got %d alerts, want 0", len(got))
	}
}

func TestEvaluateAlertsZeroLeadExtendedLateWindow(t *testing.T) {
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	meeting30m := baseEvent(start)
	meeting30m.End = start.Add(30 * time.Minute)
	st := newState()

	got := EvaluateAlerts([]model.Event{meeting30m}, st, []int{10, 0}, false, start.Add(7*time.Minute))
	if len(got) != 1 || got[0].StageKey != "lead:0" || got[0].Urgency != "critical" {
		t.Fatalf("at +7m on 30m meeting: got %+v, want lead:0 critical", got)
	}
	if !strings.HasPrefix(got[0].Summary, "Started 7m ago: ") {
		t.Fatalf("at +7m summary = %q, want prefix %q", got[0].Summary, "Started 7m ago: ")
	}
	if got := EvaluateAlerts([]model.Event{meeting30m}, st, []int{10, 0}, false, start.Add(11*time.Minute)); len(got) != 0 {
		t.Fatalf("at +11m on 30m meeting: got %d alerts, want 0", len(got))
	}

	meeting10m := baseEvent(start)
	meeting10m.End = start.Add(10 * time.Minute)
	if got := EvaluateAlerts([]model.Event{meeting10m}, st, []int{10, 0}, false, start.Add(6*time.Minute)); len(got) != 0 {
		t.Fatalf("at +6m on 10m meeting: got %d alerts, want 0", len(got))
	}
}

func TestEvaluateAlertsSnoozeSuppressesAndRefires(t *testing.T) {
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	ev := baseEvent(start)
	st := newState()
	wake := start.Add(-5 * time.Minute)
	SnoozeEvent(st, ev.ID, wake)

	annotated := ApplyUserState([]model.Event{ev}, st, start.Add(-10*time.Minute))
	if annotated[0].SnoozedUntil == nil || !annotated[0].SnoozedUntil.Equal(wake) {
		t.Fatalf("expected SnoozedUntil=%v, got %v", wake, annotated[0].SnoozedUntil)
	}

	if got := EvaluateAlerts(annotated, st, []int{10, 2, 0}, false, start.Add(-10*time.Minute)); len(got) != 0 {
		t.Fatalf("while snoozed: got %d alerts, want 0", len(got))
	}

	got := EvaluateAlerts(annotated, st, []int{10, 2, 0}, false, wake.Add(30*time.Second))
	wantStage := fmt.Sprintf("snooze:%d", wake.Unix())
	if len(got) != 1 || got[0].StageKey != wantStage {
		t.Fatalf("at snooze wake: got %+v, want %s", got, wantStage)
	}

	MarkFired(st, got[0], wake.Add(30*time.Second))
	if _, ok := st.Snoozed[ev.ID]; ok {
		t.Fatalf("expected consumed snooze entry to be deleted")
	}
	if _, ok := st.Fired["evt1:"+wantStage]; !ok {
		t.Fatalf("expected snooze stage recorded in Fired")
	}
}

func TestEvaluateAlertsSkipsIneligibleEvents(t *testing.T) {
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	now := start.Add(-5 * time.Minute)

	dismissed := baseEvent(start)
	dismissed.ID = "dismissed"
	dismissed.Dismissed = true

	stateDismissed := baseEvent(start)
	stateDismissed.ID = "state-dismissed"

	cancelled := baseEvent(start)
	cancelled.ID = "cancelled"
	cancelled.Status = "CANCELLED"

	declined := baseEvent(start)
	declined.ID = "declined"
	declined.ResponseStatus = "Declined"

	testAlert := baseEvent(start)
	testAlert.ID = "test-alert:1234567890"

	allDay := baseEvent(start)
	allDay.ID = "all-day"
	allDay.AllDay = true

	ended := baseEvent(start.Add(-1 * time.Hour))
	ended.ID = "ended"

	st := newState()
	DismissEvent(st, stateDismissed.ID, now)

	events := []model.Event{dismissed, stateDismissed, cancelled, declined, testAlert, allDay, ended}
	if got := EvaluateAlerts(events, st, []int{5}, true, now); len(got) != 0 {
		t.Fatalf("expected 0 alerts for ineligible events, got %+v", got)
	}
}

func TestEvaluateAlertsSnoozeSupersedesDueLeadAndExpiredFallsThrough(t *testing.T) {
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	defaults := []int{10, 2, 0}

	t.Run("snooze wake supersedes due lead:0", func(t *testing.T) {
		ev := baseEvent(start)
		st := newState()
		wake := start.Add(-15 * time.Second)
		SnoozeEvent(st, ev.ID, wake)

		got := EvaluateAlerts([]model.Event{ev}, st, defaults, false, wake.Add(5*time.Second))
		wantStage := fmt.Sprintf("snooze:%d", wake.Unix())
		if len(got) != 1 || got[0].StageKey != wantStage {
			t.Fatalf("at snooze wake: got %+v, want %s", got, wantStage)
		}
		MarkFired(st, got[0], wake.Add(5*time.Second))

		if _, ok := st.Fired["evt1:lead:0"]; !ok {
			t.Fatalf("expected evt1:lead:0 superseded in Fired, got %v", st.Fired)
		}
		if _, ok := st.Fired["evt1:lead:2"]; !ok {
			t.Fatalf("expected evt1:lead:2 superseded in Fired, got %v", st.Fired)
		}
		if _, ok := st.Fired["evt1:lead:10"]; !ok {
			t.Fatalf("expected evt1:lead:10 superseded in Fired, got %v", st.Fired)
		}

		if again := EvaluateAlerts([]model.Event{ev}, st, defaults, false, wake.Add(30*time.Second)); len(again) != 0 {
			t.Fatalf("expected no double alert 30s after snooze wake, got %+v", again)
		}
	})

	t.Run("expired snooze falls through to future lead:0", func(t *testing.T) {
		ev := baseEvent(start)
		st := newState()
		expiredWake := start.Add(-20 * time.Minute)
		SnoozeEvent(st, ev.ID, expiredWake)

		now := start.Add(-10 * time.Second)
		got := EvaluateAlerts([]model.Event{ev}, st, defaults, false, now)
		if len(got) != 1 || got[0].StageKey != "lead:0" {
			t.Fatalf("after expired snooze: got %+v, want lead:0", got)
		}
	})
}

func TestEvaluateAlertsRespectsValarm(t *testing.T) {
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	ev := baseEvent(start)
	ev.Meeting = nil
	ev.ValarmMinutes = []int{15}
	st := newState()

	now := start.Add(-15 * time.Minute)
	if got := EvaluateAlerts([]model.Event{ev}, st, []int{10}, false, now); len(got) != 0 {
		t.Fatalf("respectValarm=false: got %d alerts, want 0", len(got))
	}
	got := EvaluateAlerts([]model.Event{ev}, st, []int{10}, true, now)
	if len(got) != 1 || got[0].StageKey != "lead:15" {
		t.Fatalf("respectValarm=true: got %+v, want lead:15", got)
	}
	if got[0].Glyph != "\U000F00ED" {
		t.Fatalf("non-meeting glyph: got %q, want calendar icon", got[0].Glyph)
	}
}

func TestMarkupNeutralized(t *testing.T) {
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	ev := baseEvent(start)
	ev.Title = "<b>Launch</b>\nReview <script>"
	ev.AccountEmail = ""
	ev.CalendarName = "<Team> Calendar"
	ev.Meeting = nil
	ev.Location = "Room <42>"

	got := EvaluateAlerts([]model.Event{ev}, newState(), []int{10}, false, start.Add(-10*time.Minute))
	if len(got) != 1 {
		t.Fatalf("got %d alerts, want 1", len(got))
	}
	if strings.ContainsAny(got[0].Summary, "<>\n") {
		t.Fatalf("summary contains raw markup or newline: %q", got[0].Summary)
	}
	if strings.ContainsAny(got[0].Body, "<>") {
		t.Fatalf("body contains raw angle brackets: %q", got[0].Body)
	}
}

func TestStatePersistenceAndPruning(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	st := newState()
	st.Fired["old:lead:10"] = now.Add(-49 * time.Hour)
	st.Fired["recent:lead:10"] = now.Add(-1 * time.Hour)
	st.Snoozed["old-snooze"] = now.Add(-50 * time.Hour)
	st.Snoozed["recent-snooze"] = now.Add(10 * time.Minute)
	st.Dismissed["old-dismiss"] = now.Add(-49 * time.Hour)
	st.Dismissed["recent-dismiss"] = now.Add(-2 * time.Hour)
	st.LastSnapshot = &model.Snapshot{
		GeneratedAt: now,
		ConfigPath:  "/tmp/config.json",
	}

	if err := SaveState(dir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	info, err := os.Stat(filepath.Join(dir, stateFileName))
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode=%o, want 0600", info.Mode().Perm())
	}

	loaded, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if _, ok := loaded.Fired["old:lead:10"]; ok {
		t.Fatalf("expected old fired entry to be pruned")
	}
	if _, ok := loaded.Fired["recent:lead:10"]; !ok {
		t.Fatalf("expected recent fired entry to be kept")
	}
	if _, ok := loaded.Snoozed["old-snooze"]; ok {
		t.Fatalf("expected old snooze entry to be pruned")
	}
	if _, ok := loaded.Snoozed["recent-snooze"]; !ok {
		t.Fatalf("expected recent snooze entry to be kept")
	}
	if _, ok := loaded.Dismissed["old-dismiss"]; ok {
		t.Fatalf("expected old dismissed entry to be pruned")
	}
	if _, ok := loaded.Dismissed["recent-dismiss"]; !ok {
		t.Fatalf("expected recent dismissed entry to be kept")
	}
	if loaded.LastSnapshot == nil || loaded.LastSnapshot.ConfigPath != "/tmp/config.json" {
		t.Fatalf("LastSnapshot not preserved: %+v", loaded.LastSnapshot)
	}

	corruptDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(corruptDir, stateFileName), []byte("{bad json"), 0o600); err != nil {
		t.Fatalf("write corrupt state: %v", err)
	}
	recovered, err := LoadState(corruptDir)
	if err == nil {
		t.Fatalf("expected error for corrupt state file")
	}
	if !strings.Contains(err.Error(), "parse state") {
		t.Fatalf("unexpected corrupt state error: %v", err)
	}
	var corruptErr *CorruptStateError
	if !isCorruptStateErr(err, &corruptErr) {
		t.Fatalf("expected *CorruptStateError, got %T: %v", err, err)
	}
	if recovered == nil || recovered.Fired == nil || recovered.Snoozed == nil || recovered.Dismissed == nil {
		t.Fatalf("expected initialized empty state on corrupt file, got %+v", recovered)
	}
	if _, statErr := os.Stat(filepath.Join(corruptDir, stateFileName+".corrupt")); statErr != nil {
		t.Fatalf("expected corrupt backup file: %v", statErr)
	}

	dirAsState := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirAsState, stateFileName), 0o700); err != nil {
		t.Fatalf("mkdir state file path: %v", err)
	}
	unreadable, err := LoadState(dirAsState)
	if err == nil {
		t.Fatalf("expected read error when state path is a directory")
	}
	if isCorruptStateErr(err, &corruptErr) {
		t.Fatalf("read error must not be *CorruptStateError: %v", err)
	}
	if unreadable != nil {
		t.Fatalf("expected nil state on non-corrupt read error, got %+v", unreadable)
	}

	missing, err := LoadState(t.TempDir())
	if err != nil {
		t.Fatalf("missing state returned error: %v", err)
	}
	if missing.Fired == nil || missing.Snoozed == nil || missing.Dismissed == nil {
		t.Fatalf("expected initialized maps for missing state")
	}
}

func TestBuildNotificationArgs(t *testing.T) {
	bin := "/usr/local/bin/omarchy-calendar-alerts"
	start := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)

	t.Run("meeting sticky", func(t *testing.T) {
		ev := baseEvent(start)
		alert := buildPendingAlert(ev, "lead:2", 2, 2.0, nil)
		got := BuildNotificationArgs(alert, bin)
		want := []string{
			"--app-name", "Calendar Alerts",
			"-g", "\U000F0567",
			"-u", "normal", "--sticky",
			alert.Summary, alert.Body,
			"--action", "Join Meet", bin, "join",
			"--action", "Snooze 5m", bin, "snooze", "--minutes", "5",
			"--action", "Dismiss", bin, "dismiss",
			"--with", "evt1",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got  %#v\nwant %#v", got, want)
		}
	})

	t.Run("html event critical with account", func(t *testing.T) {
		ev := baseEvent(start)
		ev.Meeting = nil
		ev.HTMLURL = "https://calendar.google.com/calendar/event?eid=123"
		alert := buildPendingAlert(ev, "lead:0", 0, 0.0, nil)
		got := BuildNotificationArgs(alert, bin)
		want := []string{
			"--app-name", "Calendar Alerts",
			"-g", "\U000F00ED",
			"-u", "critical",
			alert.Summary, alert.Body,
			"--action", "Open Event", bin, "open", ev.HTMLURL, "--account", ev.AccountEmail,
			"--action", "Snooze 5m", bin, "snooze", "--minutes", "5", "evt1",
			"--action", "Dismiss", bin, "dismiss", "evt1",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got  %#v\nwant %#v", got, want)
		}
	})

	t.Run("html event without account", func(t *testing.T) {
		ev := baseEvent(start)
		ev.Meeting = nil
		ev.AccountEmail = ""
		ev.HTMLURL = "https://calendar.google.com/calendar/event?eid=123"
		alert := buildPendingAlert(ev, "lead:10", 10, 10.0, nil)
		got := BuildNotificationArgs(alert, bin)
		want := []string{
			"--app-name", "Calendar Alerts",
			"-g", "\U000F00ED",
			"-u", "normal",
			alert.Summary, alert.Body,
			"--action", "Open Event", bin, "open", ev.HTMLURL,
			"--action", "Snooze 5m", bin, "snooze", "--minutes", "5", "evt1",
			"--action", "Dismiss", bin, "dismiss", "evt1",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got  %#v\nwant %#v", got, want)
		}
	})

	t.Run("plain event normal", func(t *testing.T) {
		ev := baseEvent(start)
		ev.Meeting = nil
		ev.HTMLURL = ""
		alert := buildPendingAlert(ev, "lead:10", 10, 10.0, nil)
		got := BuildNotificationArgs(alert, bin)
		want := []string{
			"--app-name", "Calendar Alerts",
			"-g", "\U000F00ED",
			"-u", "normal",
			alert.Summary, alert.Body,
			"--action", "Snooze 5m", bin, "snooze", "--minutes", "5",
			"--action", "Dismiss", bin, "dismiss",
			"--with", "evt1",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got  %#v\nwant %#v", got, want)
		}
	})
}

func TestSendHonorsDNDAndInjectedRunners(t *testing.T) {
	origNotify, origOut, origAsync := runNotify, runOutput, runAsync
	origLook, origStat := lookPath, statFile
	t.Cleanup(func() {
		runNotify, runOutput, runAsync = origNotify, origOut, origAsync
		lookPath, statFile = origLook, origStat
	})

	sound := filepath.Join(t.TempDir(), "alert.oga")
	if err := os.WriteFile(sound, []byte("audio"), 0o600); err != nil {
		t.Fatalf("write sound: %v", err)
	}

	var notifyCmd string
	var notifyArgs []string
	var asyncCalls int
	runNotify = func(name string, args ...string) error {
		notifyCmd = name
		notifyArgs = args
		return nil
	}
	runAsync = func(name string, args ...string) error {
		asyncCalls++
		return nil
	}
	lookPath = func(file string) (string, error) {
		if file == "pw-play" {
			return "/usr/bin/pw-play", nil
		}
		return "", os.ErrNotExist
	}
	statFile = os.Stat

	alert := buildPendingAlert(baseEvent(time.Now().Add(2*time.Minute)), "lead:2", 2, 2.0, nil)

	runOutput = func(name string, args ...string) ([]byte, error) {
		return []byte("true\n"), nil
	}
	if err := Send(alert, "/bin/app", true, sound); err != nil {
		t.Fatalf("Send DND: %v", err)
	}
	if notifyCmd != "omarchy-notification-send" || len(notifyArgs) == 0 {
		t.Fatalf("unexpected notify call: %s %v", notifyCmd, notifyArgs)
	}
	if asyncCalls != 0 {
		t.Fatalf("expected sound suppressed during DND, got %d calls", asyncCalls)
	}

	runOutput = func(name string, args ...string) ([]byte, error) {
		return []byte("false\n"), nil
	}
	if err := Send(alert, "/bin/app", true, sound); err != nil {
		t.Fatalf("Send non-DND: %v", err)
	}
	if asyncCalls != 1 {
		t.Fatalf("expected sound played when not DND, got %d calls", asyncCalls)
	}
}

func isCorruptStateErr(err error, target **CorruptStateError) bool {
	return errors.As(err, target)
}

func TestSaveStateCompactSingleLineJSON(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	st := newState()
	st.Fired["evt:lead:10"] = now
	st.LastSnapshot = &model.Snapshot{
		GeneratedAt: now,
		ConfigPath:  "/tmp/config.json",
		Events: []model.Event{
			{ID: "evt", Title: "Sync", Start: now, End: now.Add(30 * time.Minute)},
		},
	}

	if err := SaveState(dir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, stateFileName))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), "\n") {
		t.Fatalf("expected compact single-line state.json, got:\n%s", string(raw))
	}
	if !json.Valid(raw) {
		t.Fatalf("state.json is not valid JSON: %s", string(raw))
	}

	loaded, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if !loaded.Fired["evt:lead:10"].Equal(now) {
		t.Fatalf("Fired mismatch: got %v want %v", loaded.Fired["evt:lead:10"], now)
	}
	if loaded.LastSnapshot == nil || len(loaded.LastSnapshot.Events) != 1 || loaded.LastSnapshot.Events[0].Title != "Sync" {
		t.Fatalf("LastSnapshot round-trip failed: %+v", loaded.LastSnapshot)
	}
}
