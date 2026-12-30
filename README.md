<img src="assets/icon.svg" width="64" height="64" alt="">

# omarchy-calendar-alerts

Native [Omarchy](https://omarchy.org) Shell calendar alerts plugin (`hamsti.calendar-alerts`) + single-binary Go CLI (`omarchy-calendar-alerts`) with **multi-calendar support (Google Calendar API, Apple iCloud CalDAV, and ICS/`webcal://` feeds)** and **smart account-aware meeting link routing**.

## Why smart account routing?

Most calendar alert widgets open raw `https://meet.google.com/xxx-yyyy-zzz` links, which Google routes to browser session slot `0` (often your default personal Gmail) whenever multiple Google accounts share a browser profile.

`omarchy-calendar-alerts` handles both browser setups automatically:

1. **Single browser profile with multiple signed-in Google accounts** (e.g. Chrome `Default` signed into `alex@gmail.com` and `alex@company.com`): reads non-sensitive signed-in account metadata (`email`, `hd`) from Chromium `Preferences` (`account_info[]`) — never touching cookies, tokens, or `gaia` IDs — omits `--profile-directory` so Chrome opens a tab in your existing window, unwraps `google.com/url?q=...` and SafeLinks redirects, replaces any stale `authuser=0`, and appends `?authuser=<calendar-account-email>`.
2. **Multiple browser profiles** (e.g. separate Personal and Work Chrome/Chromium/Brave/Edge/Vivaldi profiles): matches the calendar's account email or domain to its dedicated profile and launches via `--profile-directory=<dir>` (using `omarchy-cmd-browser-handoff` when targeting the default browser).
3. **Non-Google meetings** (Zoom, Microsoft Teams, Webex, Slack Huddle, Jitsi, Whereby, Around, Tuple, Cal.com, Gather, Chime): never appends `authuser`, delegates native schemes (`zoommtg://`, `zoomus://`, `slack://`) to `xdg-open`, and still routes web meeting links to the matched work browser profile when configured.

## Features

- **Multi-calendar & multi-provider:** Mix multiple Google accounts, Apple iCloud CalDAV accounts, private ICS URLs, `webcal://` subscriptions, and local `.ics` files in one unified schedule with per-calendar filter pills.
- **Native Omarchy alerts:** Sticky/critical desktop toasts via `omarchy-notification-send` with inline **Join Meet / Join Zoom / Join Teams**, **Snooze 5m**, and **Dismiss** buttons (clicking the toast joins directly).
- **In-widget account management:** Click the gear icon (`⚙`, shortcut `,`) in the panel to view connected calendars, toggle them on/off, remove them, connect discovered Chrome Google accounts in 1 click, or add Apple iCloud / ICS feeds directly from the UI.
- **Low RAM, low CPU, rate-limit safe:**
  - Single ~8 MB zero-dependency Go binary (`debug.SetMemoryLimit(32 MiB)`), pure-Go `mimeapps.list` browser detection, mtime-cached browser profile discovery, zero-write/zero-`fsync` unchanged caches, and 7-day disk cache GC.
  - 5-minute default sync with ±10% jitter, 60s per-calendar cooldown, Google API partial-response `fields`, Apple CalDAV `CTag` fast-path, `Retry-After` + exponential backoff (`2m → 60m`), and advisory `flock` locking.
  - Exact one-shot alert scheduling (~3 `check-alerts` spawns per meeting), wake-from-suspend catch-up, extended late-start recovery (`min(10m, duration/2)`), lazy-loaded Settings view, and 30s idle panel unloading across multi-monitor bars.
- **Actionable failure notifications:** Deduplicated sticky alerts with 1-click **Reconnect** when Google OAuth tokens or Apple credentials expire, and **Retry Now** alerts after 3 consecutive sync failures (continuing to show cached events in the meantime).

## Prerequisites

- [Omarchy Linux](https://omarchy.org) (Quickshell `omarchy-shell`, `omarchy-notification-send`)
- Go 1.24+ (for building from source)
- Optional: Node.js & `qmllint` for running the plugin test/lint suite

## Installation

```bash
git clone https://github.com/thehamsti/omarchy-calendar-alerts.git
cd omarchy-calendar-alerts

# Build the Go binary, validate the plugin, install to ~/.local/bin and
# ~/.config/omarchy/plugins/hamsti.calendar-alerts, and restart omarchy-shell:
./scripts/install.sh --restart

# Add the widget to your Omarchy bar:
omarchy bar put hamsti.calendar-alerts --section centerEnd
```

## Setup Guide

First, verify which Google accounts were auto-discovered from your browser profiles:

```bash
omarchy-calendar-alerts accounts
```

You can connect calendars either **inside the widget** (click the bar widget → gear icon `⚙` or press `,`) or via the CLI below.

### Option A: Google Calendar API v3 (Recommended for Google Workspace & Gmail)

Multi-account OAuth 2.0 (loopback + PKCE) with auto-discovery of all calendars per account, structured meeting links (`conferenceData` / `hangoutLink`), and live RSVP status.

1. **Create a Google Cloud OAuth Desktop client (one-time):**
   - Open [Google Cloud Console](https://console.cloud.google.com/) and create a project (e.g. `omarchy-calendar-alerts`).
   - Enable the **Google Calendar API** under **APIs & Services → Library**.
   - Open **Google Auth Platform → Overview → Get started**, name the app, and choose **External** audience (so both personal Gmail and work Google Workspace accounts can sign in).
   - Under **Audience → Test users**, add every Google email address you plan to connect.
   - Under **Clients → Create client**, select **Desktop app** and download the JSON file.
   - Move the downloaded credentials file into place with `0600` permissions:
     ```bash
     mkdir -p ~/.config/omarchy-calendar-alerts && chmod 700 ~/.config/omarchy-calendar-alerts
     mv ~/Downloads/client_secret_*.json ~/.config/omarchy-calendar-alerts/google-oauth.json
     chmod 600 ~/.config/omarchy-calendar-alerts/google-oauth.json
     ```
     *(Alternatively, set `GOOGLE_OAUTH_CLIENT_ID` and `GOOGLE_OAUTH_CLIENT_SECRET` in your environment.)*

2. **Authorize one or more Google accounts:**
   - Either click **`+ Connect`** next to any discovered account inside the widget's **Settings** panel, or run:
     ```bash
     # Authorize and import all selected calendars for each account:
     omarchy-calendar-alerts google-auth --account alex@company.com --all-selected
     omarchy-calendar-alerts google-auth --account alex@gmail.com --all-selected

     # Inspect calendars on an authorized account:
     omarchy-calendar-alerts google-calendars --account alex@company.com

     # Add a specific secondary/shared calendar by ID:
     omarchy-calendar-alerts add-google \
       --account alex@company.com \
       --calendar-id "team@group.calendar.google.com" \
       --name "Engineering"
     ```

   > **Note:** Google Cloud OAuth apps in **Testing** mode expire refresh tokens after 7 days. When a token expires, the widget notifies you with a 1-click **Reconnect** button (which refreshes auth without resetting your enabled/disabled calendars or overrides).

### Option B: Apple Calendar (iCloud CalDAV)

Connect any number of Apple IDs and iCloud calendars directly over CalDAV (`https://caldav.icloud.com`).

1. Sign in at [account.apple.com](https://account.apple.com) → **Sign-In and Security → App-Specific Passwords** and generate a password for `omarchy-calendar-alerts`.
2. Connect via the widget's **Settings → `+ Add Apple iCloud Account`**, or via the CLI:
   ```bash
   # Prompts securely for the app-specific password (never passed on argv):
   omarchy-calendar-alerts apple-auth --account alex@icloud.com

   # Optional: if your Apple Calendar events contain Google Meet links for work,
   # assign a Google account so smart routing opens them under that account:
   omarchy-calendar-alerts apple-auth \
     --account alex@icloud.com \
     --meeting-account alex@company.com

   # List or add specific Apple calendars later:
   omarchy-calendar-alerts apple-calendars --account alex@icloud.com
   omarchy-calendar-alerts add-apple --account alex@icloud.com --calendar "Home"
   ```
   *(For headless scripts, pass `--password-stdin` or `--password-env OMARCHY_CALENDAR_APPLE_PASSWORD`.)*

### Option C: Private ICS / `webcal://` Feeds (Zero OAuth Setup)

Works with Google Calendar (**Settings → Integrate calendar → Secret address in iCal format**), Apple Calendar public `webcal://` links, Outlook/365, Fastmail, and local `.ics` files.

```bash
omarchy-calendar-alerts add-ics \
  --name "Work" \
  --account alex@company.com \
  --url "https://calendar.google.com/calendar/ical/.../basic.ics" \
  --color "#34A853"

# Apple public calendar subscription (webcal:// is automatically normalized to https://):
omarchy-calendar-alerts add-ics \
  --name "Family" \
  --url "webcal://p123-caldav.icloud.com/published/..."
```

## Testing Smart Routing & Notifications

```bash
# Dry-run smart meeting link resolution without opening a browser:
omarchy-calendar-alerts open "https://meet.google.com/abc-defg-hij" \
  --account alex@company.com --dry-run

# Inspect configured calendars and sync/backoff/cache health:
omarchy-calendar-alerts list
omarchy-calendar-alerts health

# Trigger a manual sync bypassing cooldown/backoff:
omarchy-calendar-alerts sync --force

# Send a live preview toast with Join Meet / Snooze 5m / Dismiss buttons:
omarchy-calendar-alerts test-alert --account alex@company.com
```

## Bar Widget, Shortcuts & IPC

- **Left-click:** Toggle the schedule & meeting spotlight panel
- **Middle-click:** Join the next meeting immediately (smart-routed)
- **Right-click:** Force sync all calendars now
- **Panel keys:**
  - `↑`/`↓` or `j`/`k` — select event (auto-scrolls)
  - `Enter` — join meeting / open event
  - `s` — snooze selected event for 5 minutes
  - `d` — dismiss alerts for selected event
  - `r` — force refresh all calendars
  - `,` — toggle Accounts & Settings view
  - `Esc` — close panel (or unfocus text input)
- **IPC:** `omarchy-shell hamsti.calendar-alerts toggle | open | close | refresh | joinNext | testAlert`

## Configuration & Data Locations

All user data stays local with `0700` directories and `0600` files:

- `~/.config/omarchy-calendar-alerts/config.json` — calendars, alert lead times, lookahead window, routing overrides
- `~/.config/omarchy-calendar-alerts/google-oauth.json` — Google Cloud Desktop OAuth client credentials (optional)
- `~/.local/state/omarchy-calendar-alerts/` — alert state (`state.json`), OAuth tokens (`tokens/`), Apple credentials (`apple/`), and HTTP caches

Optional routing overrides in `config.json`:

```json
{
  "syncIntervalSeconds": 300,
  "lookaheadHours": 168,
  "defaultAlertMinutes": [10, 2, 0],
  "googleRoutingMode": "authuser",
  "accountRoutes": {
    "alex@company.com": {
      "browser": "google-chrome-stable",
      "browserProfile": "Default",
      "googleRouting": "authuser"
    }
  },
  "domainRoutes": {
    "company.com": {
      "googleRouting": "authuser"
    }
  }
}
```

Set `"googleRoutingMode": "account_chooser"` if you prefer Google's `AccountChooser` endpoint over direct `?authuser=<email>`.

## Development & Verification

```bash
./scripts/check.sh
```

Runs `gofmt`, `go vet ./...`, `go test -race ./...`, `node plugin/tests/model.test.js`, `qmllint`, and `omarchy plugin validate plugin`.

## License

[MIT](LICENSE)
