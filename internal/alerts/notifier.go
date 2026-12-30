package alerts

import (
	"os"
	"os/exec"
	"strings"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

const (
	AppName          = "Calendar Alerts"
	defaultSoundFile = "/usr/share/sounds/freedesktop/stereo/message-new-instant.oga"
)

var (
	runNotify = func(name string, args ...string) error {
		return exec.Command(name, args...).Run()
	}
	runOutput = func(name string, args ...string) ([]byte, error) {
		return exec.Command(name, args...).Output()
	}
	runAsync = func(name string, args ...string) error {
		return exec.Command(name, args...).Start()
	}
	lookPath = exec.LookPath
	statFile = os.Stat
)

func BuildNotificationArgs(alert PendingAlert, binaryPath string) []string {
	args := []string{
		"--app-name", AppName,
		"-g", alert.Glyph,
	}

	switch alert.Urgency {
	case "critical":
		args = append(args, "-u", "critical")
	case "sticky":
		args = append(args, "-u", "normal", "--sticky")
	default:
		args = append(args, "-u", "normal")
	}

	args = append(args, alert.Summary, alert.Body)

	switch {
	case alert.Event.Meeting != nil:
		args = append(args,
			"--action", joinActionLabel(alert.Event.Meeting), binaryPath, "join",
			"--action", "Snooze 5m", binaryPath, "snooze", "--minutes", "5",
			"--action", "Dismiss", binaryPath, "dismiss",
			"--with", alert.Event.ID,
		)
	case isHTTPURL(alert.Event.HTMLURL):
		args = append(args, "--action", "Open Event", binaryPath, "open", alert.Event.HTMLURL)
		if alert.Event.AccountEmail != "" && !strings.HasPrefix(alert.Event.AccountEmail, "-") {
			args = append(args, "--account", alert.Event.AccountEmail)
		}
		args = append(args,
			"--action", "Snooze 5m", binaryPath, "snooze", "--minutes", "5", alert.Event.ID,
			"--action", "Dismiss", binaryPath, "dismiss", alert.Event.ID,
		)
	default:
		args = append(args,
			"--action", "Snooze 5m", binaryPath, "snooze", "--minutes", "5",
			"--action", "Dismiss", binaryPath, "dismiss",
			"--with", alert.Event.ID,
		)
	}

	return args
}

func Send(alert PendingAlert, binaryPath string, playSound bool, soundFile string) error {
	args := BuildNotificationArgs(alert, binaryPath)
	if err := runNotify("omarchy-notification-send", args...); err != nil {
		return err
	}
	if playSound {
		playAlertSound(soundFile)
	}
	return nil
}

func BuildFailureNotificationArgs(fa FailureAlert, binaryPath string) []string {
	args := []string{
		"--app-name", AppName,
		"-g", fa.Glyph,
		"-u", "normal",
	}
	if fa.Urgency == "sticky" {
		args = append(args, "--sticky")
	}

	args = append(args, sanitizeText(fa.Summary), sanitizeText(fa.Body))

	switch {
	case fa.ErrorKind == "auth_expired" && strings.EqualFold(strings.TrimSpace(fa.CalendarKind), "google") && isSafeAccountArg(fa.AccountEmail):
		args = append(args,
			"--action", "Reconnect", binaryPath, "google-auth", "--account", strings.TrimSpace(fa.AccountEmail), "--add-calendars=false",
			"--action", "Open Panel", "omarchy-shell", "hamsti.calendar-alerts", "open",
		)
	case fa.ErrorKind == "auth_expired":
		args = append(args,
			"--action", "Open Settings", "omarchy-shell", "hamsti.calendar-alerts", "open",
		)
	default:
		args = append(args,
			"--action", "Retry Now", binaryPath, "sync", "--force", "--check-alerts",
			"--action", "Open Panel", "omarchy-shell", "hamsti.calendar-alerts", "open",
		)
	}

	return args
}

func SendFailure(fa FailureAlert, binaryPath string) error {
	args := BuildFailureNotificationArgs(fa, binaryPath)
	return runNotify("omarchy-notification-send", args...)
}

func sanitizeText(s string) string {
	return strings.TrimSpace(markupReplacer.Replace(s))
}

func isSafeAccountArg(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") {
		return false
	}
	return !strings.ContainsAny(trimmed, " \t\r\n")
}

func playAlertSound(soundFile string) {
	if isDND() {
		return
	}
	target := soundFile
	if target == "" {
		target = defaultSoundFile
	}
	if _, err := statFile(target); err != nil {
		return
	}
	for _, candidate := range []string{"pw-play", "paplay"} {
		if path, err := lookPath(candidate); err == nil {
			_ = runAsync(path, target)
			return
		}
	}
}

func isDND() bool {
	out, err := runOutput("omarchy-shell", "notifications", "isDnd")
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func joinActionLabel(m *model.MeetingLink) string {
	switch m.Provider {
	case "google-meet":
		return "Join Meet"
	case "zoom":
		return "Join Zoom"
	case "teams":
		return "Join Teams"
	case "webex":
		return "Join Webex"
	case "slack":
		return "Join Slack"
	case "jitsi":
		return "Join Jitsi"
	case "whereby":
		return "Join Whereby"
	}
	label := strings.TrimSpace(m.Label)
	switch label {
	case "Google Meet":
		return "Join Meet"
	case "Microsoft Teams":
		return "Join Teams"
	case "":
		return "Join Meeting"
	default:
		return "Join " + strings.TrimPrefix(label, "Google ")
	}
}

func isHTTPURL(raw string) bool {
	return strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://")
}
