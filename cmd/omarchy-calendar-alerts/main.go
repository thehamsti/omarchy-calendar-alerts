package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/alerts"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/apple"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/config"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/google"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/ics"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/routing"
	"github.com/thehamsti/omarchy-calendar-alerts/internal/syncutil"
)

func main() {
	debug.SetMemoryLimit(32 << 20)
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}

	cmd := args[0]
	rest := args[1:]

	var err error
	switch cmd {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "sync":
		err = cmdSync(rest, stdout)
	case "status":
		err = cmdStatus(rest, stdout)
	case "health":
		err = cmdHealth(rest, stdout)
	case "accounts":
		err = cmdAccounts(rest, stdout)
	case "list":
		err = cmdList(rest, stdout)
	case "add-ics":
		err = cmdAddICS(rest, stdout)
	case "google-auth":
		err = cmdGoogleAuth(rest, stdout)
	case "google-calendars":
		err = cmdGoogleCalendars(rest, stdout)
	case "add-google":
		err = cmdAddGoogle(rest, stdout)
	case "apple-auth":
		err = cmdAppleAuth(rest, stdout)
	case "apple-calendars":
		err = cmdAppleCalendars(rest, stdout)
	case "add-apple":
		err = cmdAddApple(rest, stdout)
	case "remove":
		err = cmdRemove(rest, stdout)
	case "set-enabled":
		err = cmdSetEnabled(rest, stdout)
	case "open":
		err = cmdOpen(rest, stdout)
	case "join":
		err = cmdJoin(rest, stdout)
	case "snooze":
		err = cmdSnooze(rest, stdout)
	case "dismiss":
		err = cmdDismiss(rest, stdout)
	case "check-alerts":
		err = cmdCheckAlerts(rest, stdout)
	case "test-alert":
		err = cmdTestAlert(rest, stdout)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", cmd)
		printUsage(stderr)
		return 2
	}

	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `omarchy-calendar-alerts - Calendar alerts with smart account-aware meeting links

Usage:
  omarchy-calendar-alerts <command> [flags]

Commands:
  sync          Fetch configured calendars, enrich meeting routes, and optionally send alerts (--force bypasses cooldown/backoff)
  status        Print cached calendar status snapshot (or sync if none cached)
  health        Show sync health, cache status, backoff windows, and errors per calendar
  accounts      List Google accounts discovered across installed browser profiles
  list          List configured calendar sources
  add-ics           Add or update an ICS or webcal:// calendar source
  google-auth       Authorize a Google account via OAuth2 loopback + PKCE
  google-calendars  List Google Calendars for an authorized account
  add-google        Add Google Calendar API source(s) for an authorized account
  apple-auth        Verify/save Apple iCloud CalDAV credentials and import calendars
  apple-calendars   List calendars discovered for an authorized Apple ID
  add-apple         Add Apple iCloud CalDAV calendar(s) for an authorized Apple ID
  remove        Remove a configured calendar by ID or name
  open          Open a URL with smart account/profile routing (supports --dry-run)
  join          Join a cached calendar event's meeting link with smart routing
  snooze        Snooze alerts for an event
  dismiss       Dismiss alerts for an event
  check-alerts  Evaluate cached events and dispatch due Omarchy notifications
  test-alert    Send a preview notification toast to test alerts & smart routing`)
}

func reorderFlags(args []string, valueFlags map[string]bool) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") {
				name := strings.TrimLeft(arg, "-")
				if valueFlags[name] && i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
			continue
		}
		positional = append(positional, arg)
	}
	for _, p := range positional {
		if strings.HasPrefix(p, "-") {
			out := make([]string, 0, len(flags)+1+len(positional))
			out = append(out, flags...)
			out = append(out, "--")
			out = append(out, positional...)
			return out
		}
	}
	return append(flags, positional...)
}

func selfBinaryPath() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "omarchy-calendar-alerts"
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		return resolved
	}
	return exe
}

func writeJSON(w io.Writer, v any) error {
	return writeJSONWithIndent(w, v, false)
}

func writeJSONWithIndent(w io.Writer, v any, compact bool) error {
	enc := json.NewEncoder(w)
	if !compact {
		enc.SetIndent("", "  ")
	}
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func loadConfigAndEnv() (model.Config, string, string, []model.DiscoveredAccount, string, error) {
	cfgPath := config.DefaultConfigPath()
	stateDir := config.DefaultStateDir()
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return cfg, cfgPath, stateDir, nil, "", err
	}
	_, defaultBin := routing.DetectDefaultBrowser()
	accounts := routing.DiscoverLocalAccountsCachedWithBrowser(stateDir, defaultBin)
	return cfg, cfgPath, stateDir, accounts, defaultBin, nil
}

func cmdAccounts(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("accounts", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	desktopID, defaultBin := routing.DetectDefaultBrowser()
	accounts := routing.DiscoverLocalAccountsCachedWithBrowser(config.DefaultStateDir(), defaultBin)
	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"defaultBrowserDesktop": desktopID,
			"defaultBrowserBinary":  defaultBin,
			"accounts":              accounts,
		})
	}
	fmt.Fprintf(stdout, "Default browser: %s (%s)\n", defaultBin, desktopID)
	if len(accounts) == 0 {
		fmt.Fprintln(stdout, "No browser Google accounts discovered.")
		return nil
	}
	for _, a := range accounts {
		role := "secondary"
		if a.IsPrimary {
			role = "primary"
		}
		domain := ""
		if a.HostedDomain != "" {
			domain = " [" + a.HostedDomain + "]"
		}
		fmt.Fprintf(stdout, "  %-36s %s (%s, %s, %d/%d profiles)%s\n",
			a.Email, a.BrowserName, a.ProfileDir, role, 1, a.ProfileCount, domain)
	}
	return nil
}

func cmdList(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	showURLs := fs.Bool("show-urls", false, "include raw ICS URLs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfgPath := config.DefaultConfigPath()
	cfg, exists, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	cals := make([]model.CalendarSource, len(cfg.Calendars))
	copy(cals, cfg.Calendars)
	if !*showURLs {
		for i := range cals {
			if cals[i].URL != "" {
				cals[i].URL = "[redacted]"
			}
		}
	}
	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"configPath": cfgPath,
			"exists":     exists,
			"calendars":  cals,
		})
	}
	if len(cals) == 0 {
		fmt.Fprintf(stdout, "No calendars configured yet (%s).\n", cfgPath)
		return nil
	}
	for _, c := range cals {
		status := "enabled"
		if !c.Enabled {
			status = "disabled"
		}
		acct := c.AccountEmail
		if c.MeetingAccountEmail != "" && !strings.EqualFold(c.MeetingAccountEmail, c.AccountEmail) {
			if acct != "" {
				acct += " -> " + c.MeetingAccountEmail
			} else {
				acct = c.MeetingAccountEmail
			}
		}
		fmt.Fprintf(stdout, "  %-24s %-8s %-24s %-36s (%s)\n", c.ID, c.Kind, c.Name, acct, status)
	}
	return nil
}

func parseAlertsCSV(raw string) ([]int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	var out []int
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return nil, fmt.Errorf("invalid alert minute %q", p)
		}
		out = append(out, v)
	}
	return out, nil
}

func cmdAddICS(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("add-ics", flag.ContinueOnError)
	id := fs.String("id", "", "calendar ID (defaults to slugified name)")
	name := fs.String("name", "", "display name")
	account := fs.String("account", "", "Google/calendar account email for smart link routing")
	rawURL := fs.String("url", "", "private ICS feed URL (https://...)")
	filePath := fs.String("file", "", "local .ics file path")
	color := fs.String("color", "#4285F4", "accent hex color")
	browser := fs.String("browser", "", "optional browser binary override")
	profile := fs.String("profile", "", "optional browser profile override")
	alertsCSV := fs.String("alerts", "", "comma-separated alert lead minutes (e.g. 10,2,0)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if explicitID := strings.TrimSpace(*id); strings.HasPrefix(explicitID, "-") {
		return fmt.Errorf("invalid --id %q: must not start with '-'", explicitID)
	}
	if strings.TrimSpace(*name) == "" {
		return errors.New("--name is required")
	}
	if strings.TrimSpace(*rawURL) == "" && strings.TrimSpace(*filePath) == "" {
		return errors.New("either --url or --file is required")
	}
	alertMins, err := parseAlertsCSV(*alertsCSV)
	if err != nil {
		return err
	}

	cfgPath := config.DefaultConfigPath()
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return err
	}

	cal := model.CalendarSource{
		ID:             strings.TrimSpace(*id),
		Name:           strings.TrimSpace(*name),
		Kind:           "ics",
		AccountEmail:   strings.TrimSpace(*account),
		Color:          strings.TrimSpace(*color),
		Enabled:        true,
		URL:            strings.TrimSpace(*rawURL),
		FilePath:       strings.TrimSpace(*filePath),
		Browser:        strings.TrimSpace(*browser),
		BrowserProfile: strings.TrimSpace(*profile),
		AlertMinutes:   alertMins,
	}
	if cal.ID == "" {
		cal.ID = config.Slugify(cal.Name)
	}
	sourceChanged := false
	for _, existing := range cfg.Calendars {
		if existing.ID == cal.ID {
			sourceChanged = existing.URL != cal.URL || existing.FilePath != cal.FilePath
			break
		}
	}
	config.UpsertCalendar(&cfg, cal)
	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	if sourceChanged {
		if err := clearCalendarHealthIDs(config.DefaultStateDir(), cal.ID); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "Saved ICS calendar %q (id=%s, account=%s) to %s\n", cal.Name, cal.ID, cal.AccountEmail, cfgPath)
	return nil
}

func parseCSVStrings(raw string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func resolveGoogleCredsPath(explicit, cfgPath string, cfg model.Config) string {
	resolved := strings.TrimSpace(explicit)
	if resolved == "" {
		resolved = strings.TrimSpace(cfg.GoogleOAuthCredsPath)
	}
	if resolved == "" {
		candidate := filepath.Join(filepath.Dir(cfgPath), "google-oauth.json")
		if _, err := os.Stat(candidate); err == nil {
			resolved = candidate
		}
	}
	return resolved
}

func isGoogleHolidayCalendar(id string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(id)), "#holiday@group.v.calendar.google.com")
}

func googleCalendarDisplayName(item google.GoogleCalendarInfo, fallback string) string {
	if s := strings.TrimSpace(item.SummaryOverride); s != "" {
		return s
	}
	if s := strings.TrimSpace(item.Summary); s != "" {
		return s
	}
	return fallback
}

func selectGoogleCalendars(list []google.GoogleCalendarInfo, calendarIDs []string, primaryOnly, allSelected, includeHolidays bool) ([]google.GoogleCalendarInfo, error) {
	if len(calendarIDs) > 0 {
		var selected []google.GoogleCalendarInfo
		seen := make(map[string]bool)
		var missing []string
		for _, want := range calendarIDs {
			var matched *google.GoogleCalendarInfo
			for i := range list {
				if list[i].ID == want || (strings.EqualFold(want, "primary") && list[i].Primary) {
					matched = &list[i]
					break
				}
			}
			if matched == nil {
				missing = append(missing, want)
				continue
			}
			if !seen[matched.ID] {
				seen[matched.ID] = true
				selected = append(selected, *matched)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("Google calendar ID(s) not found: %s", strings.Join(missing, ", "))
		}
		return selected, nil
	}

	if primaryOnly {
		for _, item := range list {
			if item.Primary {
				return []google.GoogleCalendarInfo{item}, nil
			}
		}
		return nil, nil
	}

	if allSelected {
		var selected []google.GoogleCalendarInfo
		for _, item := range list {
			if !item.Selected && !item.Primary {
				continue
			}
			if !includeHolidays && isGoogleHolidayCalendar(item.ID) {
				continue
			}
			selected = append(selected, item)
		}
		return selected, nil
	}

	for _, item := range list {
		if item.Primary {
			return []google.GoogleCalendarInfo{item}, nil
		}
	}
	return nil, nil
}

func uniqueCalendarID(cfg model.Config, base string, matchExisting func(model.CalendarSource) bool) string {
	for _, existing := range cfg.Calendars {
		if matchExisting(existing) && existing.ID != "" {
			return existing.ID
		}
	}
	slug := config.Slugify(base)
	if slug == "" {
		slug = "calendar"
	}
	taken := make(map[string]bool, len(cfg.Calendars))
	for _, existing := range cfg.Calendars {
		taken[existing.ID] = true
	}
	if !taken[slug] {
		return slug
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", slug, n)
		if !taken[candidate] {
			return candidate
		}
	}
}

func googleCalendarSourceID(cfg model.Config, accountEmail, calendarID, calName string) string {
	prefix := strings.TrimSpace(accountEmail)
	if idx := strings.IndexByte(prefix, '@'); idx > 0 {
		prefix = prefix[:idx]
	}
	base := calName
	if prefix != "" && !strings.Contains(strings.ToLower(calName), strings.ToLower(prefix)) {
		base = prefix + "-" + calName
	}
	return uniqueCalendarID(cfg, base, func(existing model.CalendarSource) bool {
		return strings.EqualFold(existing.Kind, "google") &&
			strings.EqualFold(existing.AccountEmail, accountEmail) &&
			existing.CalendarID == calendarID
	})
}

func appleCalendarSourceID(cfg model.Config, accountEmail, href, calName string) string {
	slug := config.Slugify(calName)
	if slug == "" {
		slug = "calendar"
	}
	base := "apple-" + slug
	targetHref := strings.TrimRight(strings.ToLower(strings.TrimSpace(href)), "/")
	return uniqueCalendarID(cfg, base, func(existing model.CalendarSource) bool {
		return strings.EqualFold(existing.Kind, "apple") &&
			strings.EqualFold(existing.AccountEmail, accountEmail) &&
			strings.TrimRight(strings.ToLower(strings.TrimSpace(existing.CalendarHref)), "/") == targetHref
	})
}

func cmdGoogleCalendars(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("google-calendars", flag.ContinueOnError)
	account := fs.String("account", "", "Google account email")
	credsPath := fs.String("credentials", "", "path to Google Cloud OAuth Desktop credentials.json")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	email := strings.TrimSpace(*account)
	if email == "" {
		return errors.New("--account is required")
	}

	cfg, cfgPath, stateDir, _, _, err := loadConfigAndEnv()
	if err != nil {
		return err
	}
	resolvedCreds := resolveGoogleCredsPath(*credsPath, cfgPath, cfg)
	creds, err := google.LoadCredentials(resolvedCreds)
	if err != nil {
		return err
	}

	ctx := context.Background()
	httpClient := &http.Client{Timeout: 15 * time.Second}
	tok, err := google.EnsureValidToken(ctx, creds, email, stateDir, httpClient)
	if err != nil {
		return err
	}
	list, err := google.ListCalendars(ctx, httpClient, tok)
	if err != nil {
		return err
	}

	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"account":   email,
			"calendars": list,
		})
	}
	if len(list) == 0 {
		fmt.Fprintf(stdout, "No Google calendars found for %s.\n", email)
		return nil
	}
	for _, item := range list {
		var flags []string
		if item.Primary {
			flags = append(flags, "primary")
		}
		if item.Selected {
			flags = append(flags, "selected")
		}
		flagStr := strings.Join(flags, ",")
		if flagStr == "" {
			flagStr = "-"
		}
		name := googleCalendarDisplayName(item, item.ID)
		color := item.BackgroundColor
		if color == "" {
			color = "-"
		}
		role := item.AccessRole
		if role == "" {
			role = "-"
		}
		fmt.Fprintf(stdout, "  %-40s %-26s %-16s %-9s %s\n", item.ID, name, flagStr, color, role)
	}
	return nil
}

func cmdGoogleAuth(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("google-auth", flag.ContinueOnError)
	account := fs.String("account", "", "Google account email to authorize (e.g. alex.rivera@company.com)")
	credsPath := fs.String("credentials", "", "path to Google Cloud OAuth Desktop credentials.json")
	addCalendars := fs.Bool("add-calendars", true, "automatically add calendar(s) to config after auth")
	allSelected := fs.Bool("all-selected", true, "add all selected and primary calendars")
	calendarIDsCSV := fs.String("calendar-ids", "", "comma-separated Google Calendar IDs to add")
	primaryOnly := fs.Bool("primary-only", false, "add only the primary calendar")
	includeHolidays := fs.Bool("include-holidays", false, "include Google holiday calendars when using --all-selected")
	name := fs.String("name", "", "calendar display name when adding a single calendar")
	color := fs.String("color", "#4285F4", "accent hex color")
	if err := fs.Parse(args); err != nil {
		return err
	}
	visited := visitedFlags(fs)

	email := strings.TrimSpace(*account)
	if email == "" {
		return errors.New("--account is required (e.g. --account alex.rivera@company.com)")
	}

	cfg, cfgPath, stateDir, accounts, defaultBin, err := loadConfigAndEnv()
	if err != nil {
		return err
	}

	resolvedCreds := resolveGoogleCredsPath(*credsPath, cfgPath, cfg)
	creds, err := google.LoadCredentials(resolvedCreds)
	if err != nil {
		return fmt.Errorf("%w (pass --credentials /path/to/credentials.json or set GOOGLE_OAUTH_CLIENT_ID/GOOGLE_OAUTH_CLIENT_SECRET)", err)
	}

	openBrowser := func(authURL string) error {
		fmt.Fprintf(stdout, "Authorize URL: %s\n", authURL)
		plan, rErr := routing.ResolveRoute(authURL, email, nil, cfg, accounts, defaultBin)
		if rErr != nil {
			return rErr
		}
		fmt.Fprintf(stdout, "Opening browser for %s...\n", email)
		return routing.Launch(plan)
	}

	ctx := context.Background()
	tok, err := google.AuthorizeAccount(ctx, creds, email, stateDir, openBrowser)
	if err != nil {
		return err
	}

	if resolvedCreds != "" && cfg.GoogleOAuthCredsPath == "" {
		cfg.GoogleOAuthCredsPath = resolvedCreds
	}

	if *addCalendars {
		calendarIDs := parseCSVStrings(*calendarIDsCSV)
		var added []model.CalendarSource

		list, listErr := google.ListCalendars(ctx, nil, tok)
		if listErr == nil {
			selected, sErr := selectGoogleCalendars(list, calendarIDs, *primaryOnly, *allSelected, *includeHolidays)
			if sErr != nil {
				return sErr
			}
			for _, item := range selected {
				calName := googleCalendarDisplayName(item, email)
				if len(selected) == 1 && strings.TrimSpace(*name) != "" {
					calName = strings.TrimSpace(*name)
				}
				calColor := strings.TrimSpace(item.BackgroundColor)
				if calColor == "" {
					calColor = strings.TrimSpace(*color)
				}
				cal := mergeExistingCalendar(cfg, model.CalendarSource{
					ID:           googleCalendarSourceID(cfg, email, item.ID, calName),
					Name:         calName,
					Kind:         "google",
					AccountEmail: email,
					CalendarID:   item.ID,
					Color:        calColor,
					Enabled:      true,
				}, len(selected) == 1 && visited["name"], visited["color"])
				config.UpsertCalendar(&cfg, cal)
				added = append(added, cal)
			}
		} else if len(calendarIDs) > 0 {
			return listErr
		}

		if len(added) == 0 && len(calendarIDs) == 0 {
			calName := strings.TrimSpace(*name)
			if calName == "" {
				calName = email
			}
			cal := mergeExistingCalendar(cfg, model.CalendarSource{
				ID:           googleCalendarSourceID(cfg, email, "primary", calName),
				Name:         calName,
				Kind:         "google",
				AccountEmail: email,
				CalendarID:   "primary",
				Color:        strings.TrimSpace(*color),
				Enabled:      true,
			}, visited["name"], visited["color"])
			config.UpsertCalendar(&cfg, cal)
			added = append(added, cal)
		}

		if err := config.Save(cfgPath, cfg); err != nil {
			return err
		}
		if err := clearAccountCalendarHealth(stateDir, cfg, "google", email); err != nil {
			return err
		}
		notifyBarRefresh()
		for _, cal := range added {
			fmt.Fprintf(stdout, "Authorized %s and saved Google Calendar %q (id=%s)\n", email, cal.Name, cal.ID)
		}
		return nil
	}

	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	if err := clearAccountCalendarHealth(stateDir, cfg, "google", email); err != nil {
		return err
	}
	notifyBarRefresh()
	fmt.Fprintf(stdout, "Authorized Google account %s (token saved)\n", email)
	return nil
}

func cmdAddGoogle(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("add-google", flag.ContinueOnError)
	id := fs.String("id", "", "calendar source ID")
	name := fs.String("name", "", "display name")
	account := fs.String("account", "", "Google account email")
	calendarID := fs.String("calendar-id", "primary", "Google Calendar ID")
	allSelected := fs.Bool("all-selected", false, "import all selected and primary calendars for this authorized account")
	includeHolidays := fs.Bool("include-holidays", false, "include Google holiday calendars when using --all-selected")
	credsPath := fs.String("credentials", "", "path to Google Cloud OAuth Desktop credentials.json")
	color := fs.String("color", "#4285F4", "accent hex color")
	browser := fs.String("browser", "", "optional browser binary override")
	profile := fs.String("profile", "", "optional browser profile override")
	alertsCSV := fs.String("alerts", "", "comma-separated alert lead minutes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	visited := visitedFlags(fs)
	if explicitID := strings.TrimSpace(*id); strings.HasPrefix(explicitID, "-") {
		return fmt.Errorf("invalid --id %q: must not start with '-'", explicitID)
	}
	email := strings.TrimSpace(*account)
	if email == "" {
		return errors.New("--account is required")
	}
	alertMins, err := parseAlertsCSV(*alertsCSV)
	if err != nil {
		return err
	}

	cfg, cfgPath, stateDir, _, _, err := loadConfigAndEnv()
	if err != nil {
		return err
	}

	if *allSelected {
		resolvedCreds := resolveGoogleCredsPath(*credsPath, cfgPath, cfg)
		creds, err := google.LoadCredentials(resolvedCreds)
		if err != nil {
			return err
		}
		ctx := context.Background()
		httpClient := &http.Client{Timeout: 15 * time.Second}
		tok, err := google.EnsureValidToken(ctx, creds, email, stateDir, httpClient)
		if err != nil {
			return err
		}
		list, err := google.ListCalendars(ctx, httpClient, tok)
		if err != nil {
			return err
		}
		selected, err := selectGoogleCalendars(list, nil, false, true, *includeHolidays)
		if err != nil {
			return err
		}
		if len(selected) == 0 {
			return fmt.Errorf("no selected Google calendars found for %s", email)
		}
		var saved []model.CalendarSource
		for _, item := range selected {
			calName := googleCalendarDisplayName(item, email)
			calColor := strings.TrimSpace(item.BackgroundColor)
			if calColor == "" {
				calColor = strings.TrimSpace(*color)
			}
			cal := mergeExistingCalendar(cfg, model.CalendarSource{
				ID:             googleCalendarSourceID(cfg, email, item.ID, calName),
				Name:           calName,
				Kind:           "google",
				AccountEmail:   email,
				CalendarID:     item.ID,
				Color:          calColor,
				Enabled:        true,
				Browser:        strings.TrimSpace(*browser),
				BrowserProfile: strings.TrimSpace(*profile),
				AlertMinutes:   alertMins,
			}, false, visited["color"])
			config.UpsertCalendar(&cfg, cal)
			saved = append(saved, cal)
		}
		if err := config.Save(cfgPath, cfg); err != nil {
			return err
		}
		for _, cal := range saved {
			fmt.Fprintf(stdout, "Saved Google calendar %q (id=%s, account=%s)\n", cal.Name, cal.ID, cal.AccountEmail)
		}
		return nil
	}

	calID := strings.TrimSpace(*calendarID)
	if calID == "" {
		calID = "primary"
	}
	calName := strings.TrimSpace(*name)
	if calName == "" {
		calName = email
	}
	cal := model.CalendarSource{
		ID:             strings.TrimSpace(*id),
		Name:           calName,
		Kind:           "google",
		AccountEmail:   email,
		CalendarID:     calID,
		Color:          strings.TrimSpace(*color),
		Enabled:        true,
		Browser:        strings.TrimSpace(*browser),
		BrowserProfile: strings.TrimSpace(*profile),
		AlertMinutes:   alertMins,
	}
	if cal.ID == "" {
		if calID == "primary" {
			cal.ID = googleCalendarSourceID(cfg, email, calID, cal.Name)
		} else {
			nameOrID := strings.TrimSpace(*name)
			if nameOrID == "" {
				nameOrID = calID
			}
			cal.ID = googleCalendarSourceID(cfg, email, calID, nameOrID)
		}
	}
	cal = mergeExistingCalendar(cfg, cal, visited["name"], visited["color"])
	config.UpsertCalendar(&cfg, cal)
	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Saved Google calendar %q (id=%s, account=%s)\n", cal.Name, cal.ID, cal.AccountEmail)
	return nil
}

func readApplePassword(passwordStdin bool, passwordEnv string) (string, error) {
	passwordEnv = strings.TrimSpace(passwordEnv)
	if passwordStdin && passwordEnv != "" {
		return "", errors.New("specify only one of --password-stdin or --password-env")
	}
	if passwordStdin {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
		if err != nil {
			return "", fmt.Errorf("read password from stdin: %w", err)
		}
		pw := strings.TrimSpace(string(data))
		if pw == "" {
			return "", errors.New("empty Apple app-specific password on stdin")
		}
		return pw, nil
	}
	if passwordEnv != "" {
		pw := strings.TrimSpace(os.Getenv(passwordEnv))
		if pw == "" {
			return "", fmt.Errorf("environment variable %s is empty or unset", passwordEnv)
		}
		return pw, nil
	}
	if pw := strings.TrimSpace(os.Getenv(apple.EnvPassword)); pw != "" {
		return pw, nil
	}
	if fi, err := os.Stdin.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
		fmt.Fprint(os.Stderr, "Apple app-specific password: ")
		sttyOff := exec.Command("stty", "-echo")
		sttyOff.Stdin = os.Stdin
		echoDisabled := sttyOff.Run() == nil
		defer func() {
			if echoDisabled {
				sttyOn := exec.Command("stty", "echo")
				sttyOn.Stdin = os.Stdin
				_ = sttyOn.Run()
				fmt.Fprintln(os.Stderr)
			}
		}()
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read password prompt: %w", err)
		}
		pw := strings.TrimSpace(line)
		if pw == "" {
			return "", errors.New("empty Apple app-specific password")
		}
		return pw, nil
	}
	return "", fmt.Errorf("missing Apple app-specific password (use --password-stdin, --password-env, or %s)", apple.EnvPassword)
}

func matchAppleCalendars(list []apple.AppleCalendarInfo, selector string) []apple.AppleCalendarInfo {
	target := strings.TrimSpace(selector)
	targetLower := strings.ToLower(target)
	targetTrimmed := strings.TrimRight(targetLower, "/")
	var matched []apple.AppleCalendarInfo
	for _, item := range list {
		hrefLower := strings.TrimRight(strings.ToLower(strings.TrimSpace(item.Href)), "/")
		nameLower := strings.ToLower(strings.TrimSpace(item.Name))
		if nameLower == targetLower || hrefLower == targetTrimmed {
			matched = append(matched, item)
			continue
		}
		if u, err := url.Parse(item.Href); err == nil {
			pathLower := strings.TrimRight(strings.ToLower(u.Path), "/")
			if pathLower != "" && pathLower == targetTrimmed {
				matched = append(matched, item)
			}
		}
	}
	return matched
}

func formatAppleCalendarNames(list []apple.AppleCalendarInfo) string {
	var names []string
	for _, item := range list {
		if item.Name != "" {
			names = append(names, item.Name)
		} else {
			names = append(names, item.Href)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

func cmdAppleAuth(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("apple-auth", flag.ContinueOnError)
	account := fs.String("account", "", "Apple ID email")
	caldavURL := fs.String("caldav-url", apple.DefaultCalDAVURL, "CalDAV server URL")
	passwordStdin := fs.Bool("password-stdin", false, "read Apple app-specific password from stdin")
	passwordEnv := fs.String("password-env", "", "environment variable containing Apple app-specific password")
	meetingAccount := fs.String("meeting-account", "", "optional Google account email used to route meeting links")
	all := fs.Bool("all", true, "import all discovered VEVENT calendars")
	calendar := fs.String("calendar", "", "import only the calendar matching this name or href")
	if err := fs.Parse(args); err != nil {
		return err
	}

	appleID := strings.ToLower(strings.TrimSpace(*account))
	if appleID == "" {
		return errors.New("--account is required")
	}
	password, err := readApplePassword(*passwordStdin, *passwordEnv)
	if err != nil {
		return err
	}

	serverURL := strings.TrimSpace(*caldavURL)
	if serverURL == "" {
		serverURL = apple.DefaultCalDAVURL
	}
	creds := apple.Credentials{
		AccountEmail: appleID,
		Password:     password,
		CalDAVURL:    serverURL,
	}

	ctx := context.Background()
	discovered, err := apple.DiscoverCalendars(ctx, nil, creds)
	if err != nil {
		return err
	}

	var selected []apple.AppleCalendarInfo
	if strings.TrimSpace(*calendar) != "" {
		selected = matchAppleCalendars(discovered, *calendar)
		if len(selected) == 0 {
			return fmt.Errorf("Apple calendar %q not found (available: %s)", *calendar, formatAppleCalendarNames(discovered))
		}
	} else if *all {
		selected = discovered
	}

	cfgPath := config.DefaultConfigPath()
	stateDir := config.DefaultStateDir()
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return err
	}

	if err := apple.SaveCredentials(stateDir, creds); err != nil {
		return err
	}

	meetingAcct := strings.TrimSpace(*meetingAccount)
	var added []model.CalendarSource
	for _, info := range selected {
		calName := strings.TrimSpace(info.Name)
		if calName == "" {
			calName = info.Href
		}
		cal := mergeExistingCalendar(cfg, model.CalendarSource{
			ID:                  appleCalendarSourceID(cfg, appleID, info.Href, calName),
			Name:                calName,
			Kind:                "apple",
			AccountEmail:        appleID,
			MeetingAccountEmail: meetingAcct,
			CalDAVURL:           creds.CalDAVURL,
			CalendarHref:        info.Href,
			Color:               info.Color,
			Enabled:             true,
		}, false, false)
		config.UpsertCalendar(&cfg, cal)
		added = append(added, cal)
	}

	if len(added) > 0 {
		if err := config.Save(cfgPath, cfg); err != nil {
			return err
		}
		if err := clearAccountCalendarHealth(stateDir, cfg, "apple", appleID); err != nil {
			return err
		}
		notifyBarRefresh()
		for _, cal := range added {
			fmt.Fprintf(stdout, "Authorized %s and saved Apple Calendar %q (id=%s)\n", appleID, cal.Name, cal.ID)
		}
		return nil
	}

	if err := clearAccountCalendarHealth(stateDir, cfg, "apple", appleID); err != nil {
		return err
	}
	notifyBarRefresh()
	fmt.Fprintf(stdout, "Authorized Apple account %s (credentials saved; %d calendars discovered)\n", appleID, len(discovered))
	return nil
}

func cmdAppleCalendars(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("apple-calendars", flag.ContinueOnError)
	account := fs.String("account", "", "Apple ID email")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	appleID := strings.ToLower(strings.TrimSpace(*account))
	if appleID == "" {
		return errors.New("--account is required")
	}
	stateDir := config.DefaultStateDir()
	creds, err := apple.LoadCredentials(stateDir, appleID)
	if err != nil {
		return err
	}
	if creds.CalDAVURL == "" {
		creds.CalDAVURL = apple.DefaultCalDAVURL
	}

	list, err := apple.DiscoverCalendars(context.Background(), nil, creds)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"account":   creds.AccountEmail,
			"caldavUrl": creds.CalDAVURL,
			"calendars": list,
		})
	}
	if len(list) == 0 {
		fmt.Fprintf(stdout, "No Apple calendars found for %s.\n", appleID)
		return nil
	}
	for _, item := range list {
		name := item.Name
		if name == "" {
			name = "(untitled)"
		}
		color := item.Color
		if color == "" {
			color = "-"
		}
		fmt.Fprintf(stdout, "  %-28s %-9s %s\n", name, color, item.Href)
	}
	return nil
}

func cmdAddApple(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("add-apple", flag.ContinueOnError)
	account := fs.String("account", "", "Apple ID email")
	calendar := fs.String("calendar", "", "calendar name or href to add")
	all := fs.Bool("all", false, "add all discovered VEVENT calendars")
	meetingAccount := fs.String("meeting-account", "", "optional Google account email used to route meeting links")
	name := fs.String("name", "", "display name override (single calendar only)")
	color := fs.String("color", "", "accent hex color override")
	browser := fs.String("browser", "", "optional browser binary override")
	profile := fs.String("profile", "", "optional browser profile override")
	if err := fs.Parse(args); err != nil {
		return err
	}
	visited := visitedFlags(fs)

	appleID := strings.ToLower(strings.TrimSpace(*account))
	if appleID == "" {
		return errors.New("--account is required")
	}
	if *all && strings.TrimSpace(*calendar) != "" {
		return errors.New("specify only one of --all or --calendar")
	}

	cfgPath := config.DefaultConfigPath()
	stateDir := config.DefaultStateDir()
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	creds, err := apple.LoadCredentials(stateDir, appleID)
	if err != nil {
		return err
	}
	if creds.CalDAVURL == "" {
		creds.CalDAVURL = apple.DefaultCalDAVURL
	}

	discovered, err := apple.DiscoverCalendars(context.Background(), nil, creds)
	if err != nil {
		return err
	}

	var selected []apple.AppleCalendarInfo
	switch {
	case *all:
		selected = discovered
	case strings.TrimSpace(*calendar) != "":
		selected = matchAppleCalendars(discovered, *calendar)
		if len(selected) == 0 {
			return fmt.Errorf("Apple calendar %q not found (available: %s)", *calendar, formatAppleCalendarNames(discovered))
		}
	case len(discovered) == 1:
		selected = discovered
	default:
		return fmt.Errorf("multiple Apple calendars found; specify --calendar <name-or-href> or --all (available: %s)", formatAppleCalendarNames(discovered))
	}

	meetingAcct := strings.TrimSpace(*meetingAccount)
	var saved []model.CalendarSource
	for _, info := range selected {
		calName := strings.TrimSpace(info.Name)
		if calName == "" {
			calName = info.Href
		}
		if len(selected) == 1 && strings.TrimSpace(*name) != "" {
			calName = strings.TrimSpace(*name)
		}
		calColor := strings.TrimSpace(*color)
		if calColor == "" {
			calColor = info.Color
		}
		cal := mergeExistingCalendar(cfg, model.CalendarSource{
			ID:                  appleCalendarSourceID(cfg, appleID, info.Href, calName),
			Name:                calName,
			Kind:                "apple",
			AccountEmail:        appleID,
			MeetingAccountEmail: meetingAcct,
			CalDAVURL:           creds.CalDAVURL,
			CalendarHref:        info.Href,
			Color:               calColor,
			Enabled:             true,
			Browser:             strings.TrimSpace(*browser),
			BrowserProfile:      strings.TrimSpace(*profile),
		}, len(selected) == 1 && visited["name"], visited["color"])
		config.UpsertCalendar(&cfg, cal)
		saved = append(saved, cal)
	}

	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	for _, cal := range saved {
		fmt.Fprintf(stdout, "Saved Apple calendar %q (id=%s, account=%s)\n", cal.Name, cal.ID, cal.AccountEmail)
	}
	return nil
}

func cmdRemove(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: remove <id-or-name>")
	}
	cfgPath := config.DefaultConfigPath()
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	target := strings.ToLower(strings.TrimSpace(args[0]))
	var removedID string
	for _, cal := range cfg.Calendars {
		if strings.ToLower(strings.TrimSpace(cal.ID)) == target || strings.ToLower(strings.TrimSpace(cal.Name)) == target {
			removedID = cal.ID
			break
		}
	}
	if !config.RemoveCalendar(&cfg, args[0]) {
		return fmt.Errorf("calendar %q not found", args[0])
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	if err := clearCalendarHealthIDs(config.DefaultStateDir(), removedID); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Removed calendar %q\n", args[0])
	return nil
}

func cmdSetEnabled(args []string, stdout io.Writer) error {
	if len(args) < 2 {
		return errors.New("usage: set-enabled <id-or-name> <true|false>")
	}
	target := strings.ToLower(strings.TrimSpace(args[0]))
	enabled, err := strconv.ParseBool(strings.TrimSpace(args[1]))
	if err != nil {
		return fmt.Errorf("invalid enabled value %q (use true or false)", args[1])
	}
	cfgPath := config.DefaultConfigPath()
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	found := false
	for i := range cfg.Calendars {
		if strings.ToLower(strings.TrimSpace(cfg.Calendars[i].ID)) == target ||
			strings.ToLower(strings.TrimSpace(cfg.Calendars[i].Name)) == target {
			cfg.Calendars[i].Enabled = enabled
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("calendar %q not found", args[0])
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	stateWord := "disabled"
	if enabled {
		stateWord = "enabled"
	}
	fmt.Fprintf(stdout, "Calendar %q %s\n", args[0], stateWord)
	return nil
}

const (
	stateLockTimeout  = 5 * time.Second
	syncLockFileName  = ".sync.lock"
	syncLockTimeout   = 30 * time.Second
	maxSnapshotEvents = 500
	cacheMaxAge       = 7 * 24 * time.Hour
)

func pruneOldCacheFiles(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func loadStateOrRecover(stateDir string) (*alerts.State, error) {
	st, err := alerts.LoadState(stateDir)
	if err != nil {
		var corruptErr *alerts.CorruptStateError
		if errors.As(err, &corruptErr) {
			return st, nil
		}
		return nil, err
	}
	return st, nil
}

func visitedFlags(fs *flag.FlagSet) map[string]bool {
	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	return visited
}

func mergeExistingCalendar(cfg model.Config, incoming model.CalendarSource, nameExplicit, colorExplicit bool) model.CalendarSource {
	for _, existing := range cfg.Calendars {
		if existing.ID != incoming.ID {
			continue
		}
		incoming.Enabled = existing.Enabled
		if incoming.Browser == "" {
			incoming.Browser = existing.Browser
		}
		if incoming.BrowserProfile == "" {
			incoming.BrowserProfile = existing.BrowserProfile
		}
		if len(incoming.AlertMinutes) == 0 {
			incoming.AlertMinutes = existing.AlertMinutes
		}
		if existing.IncludeAllDay != nil {
			incoming.IncludeAllDay = existing.IncludeAllDay
		}
		if existing.IgnoreDeclined != nil {
			incoming.IgnoreDeclined = existing.IgnoreDeclined
		}
		if len(existing.SelfEmails) > 0 {
			incoming.SelfEmails = existing.SelfEmails
		}
		if incoming.MeetingAccountEmail == "" {
			incoming.MeetingAccountEmail = existing.MeetingAccountEmail
		}
		if !nameExplicit && existing.Name != "" {
			incoming.Name = existing.Name
		}
		if !colorExplicit && existing.Color != "" {
			incoming.Color = existing.Color
		}
		break
	}
	return incoming
}

func notifyBarRefresh() {
	path, err := exec.LookPath("omarchy-shell")
	if err != nil {
		return
	}
	_ = exec.Command(path, "-q", "hamsti.calendar-alerts", "refresh").Start()
}

func clearCalendarHealthIDs(stateDir string, calIDs ...string) error {
	if len(calIDs) == 0 {
		return nil
	}
	return alerts.WithStateLock(stateDir, stateLockTimeout, func() error {
		st, err := loadStateOrRecover(stateDir)
		if err != nil {
			return err
		}
		changed := false
		for _, calID := range calIDs {
			if calID == "" {
				continue
			}
			if st.CalendarHealth != nil {
				if _, ok := st.CalendarHealth[calID]; ok {
					changed = true
				}
			}
			alerts.ClearCalendarHealth(st, calID)
		}
		if !changed {
			return nil
		}
		return alerts.SaveState(stateDir, st)
	})
}

func clearAccountCalendarHealth(stateDir string, cfg model.Config, kind, accountEmail string) error {
	targetKind := strings.ToLower(strings.TrimSpace(kind))
	targetEmail := strings.ToLower(strings.TrimSpace(accountEmail))
	if targetEmail == "" {
		return nil
	}
	var ids []string
	for _, cal := range cfg.Calendars {
		if strings.ToLower(strings.TrimSpace(cal.Kind)) == targetKind &&
			strings.EqualFold(strings.TrimSpace(cal.AccountEmail), targetEmail) {
			ids = append(ids, cal.ID)
		}
	}
	return clearCalendarHealthIDs(stateDir, ids...)
}

func healthUpdatedConcurrently(initial, fresh *alerts.State, calID string, syncStartedAt time.Time) bool {
	var initH, freshH *alerts.CalendarHealthState
	if initial != nil && initial.CalendarHealth != nil {
		initH = initial.CalendarHealth[calID]
	}
	if fresh != nil && fresh.CalendarHealth != nil {
		freshH = fresh.CalendarHealth[calID]
	}
	if initH != nil && freshH == nil {
		return true
	}
	if freshH != nil && freshH.LastSyncedAt.After(syncStartedAt) {
		return true
	}
	return false
}

func reconcileCalendarHealth(statuses []model.CalendarStatus, st *alerts.State, now time.Time) {
	for i := range statuses {
		cs := &statuses[i]
		var h *alerts.CalendarHealthState
		if st != nil && st.CalendarHealth != nil {
			h = st.CalendarHealth[cs.ID]
		}
		if h == nil {
			cs.ConsecutiveFailures = 0
			cs.BackoffUntil = ""
			cs.ErrorKind = ""
			cs.Error = ""
			continue
		}
		cs.ConsecutiveFailures = h.ConsecutiveFailures
		cs.ErrorKind = h.LastErrorKind
		cs.Error = h.LastError
		if h.BackoffUntil.After(now) {
			cs.BackoffUntil = h.BackoffUntil.Format(time.RFC3339)
		} else {
			cs.BackoffUntil = ""
		}
		if !h.LastSyncedAt.IsZero() {
			cs.LastSync = h.LastSyncedAt.Format(time.RFC3339)
		}
	}
}

func cachedEventsForCalendar(st *alerts.State, calID string, now time.Time) []model.Event {
	if st == nil || st.LastSnapshot == nil {
		return nil
	}
	var out []model.Event
	for _, ev := range st.LastSnapshot.Events {
		if ev.CalendarID == calID && ev.End.After(now) {
			out = append(out, ev)
		}
	}
	return out
}

func isRemoteCalendar(cal model.CalendarSource) bool {
	kind := strings.ToLower(strings.TrimSpace(cal.Kind))
	if kind == "" {
		kind = "ics"
	}
	switch kind {
	case "google", "apple":
		return true
	case "ics":
		return strings.TrimSpace(cal.FilePath) == "" && strings.TrimSpace(cal.URL) != ""
	default:
		return false
	}
}

type calFetchResult struct {
	status      model.CalendarStatus
	events      []model.Event
	warn        string
	cacheHit    bool
	cooldownHit bool
	fetchErr    error
	didFetch    bool
}

func fetchCalendarResults(ctx context.Context, cfg model.Config, cfgPath, stateDir string, initialState *alerts.State, lookaheadHours int, force bool, now time.Time) []calFetchResult {
	if lookaheadHours <= 0 {
		lookaheadHours = cfg.LookaheadHours
	}
	if lookaheadHours <= 0 {
		lookaheadHours = 36
	}

	windowStart := now.Add(-15 * time.Minute)
	windowEnd := now.Add(time.Duration(lookaheadHours) * time.Hour)
	icsCacheDir := filepath.Join(stateDir, "ics-cache")
	googleCacheDir := filepath.Join(stateDir, "google-cache")
	appleCacheDir := filepath.Join(stateDir, "apple-cache")
	httpClient := syncutil.NewHardenedHTTPClient(20 * time.Second)
	minCooldown := config.MinSyncCooldown(cfg)

	var (
		googleCredsOnce sync.Once
		googleCreds     google.OAuthClientCredentials
		googleCredsErr  error
	)
	loadGoogleCreds := func() (google.OAuthClientCredentials, error) {
		googleCredsOnce.Do(func() {
			path := resolveGoogleCredsPath("", cfgPath, cfg)
			googleCreds, googleCredsErr = google.LoadCredentials(path)
		})
		return googleCreds, googleCredsErr
	}

	const maxConcurrentFetches = 6
	results := make([]calFetchResult, len(cfg.Calendars))
	sem := make(chan struct{}, maxConcurrentFetches)
	var wg sync.WaitGroup

	for i := range cfg.Calendars {
		cal := cfg.Calendars[i]
		status := model.CalendarStatus{
			ID:           cal.ID,
			Name:         cal.Name,
			Kind:         cal.Kind,
			AccountEmail: cal.AccountEmail,
			Color:        cal.Color,
			Enabled:      cal.Enabled,
		}
		if !cal.Enabled {
			results[i] = calFetchResult{status: status}
			continue
		}

		if !force {
			if backedOff, until := alerts.IsBackedOff(initialState, cal.ID, now); backedOff {
				cached := cachedEventsForCalendar(initialState, cal.ID, now)
				status.UsingCache = true
				status.CacheHit = true
				status.BackoffUntil = until.Format(time.RFC3339)
				status.EventCount = len(cached)
				var warn string
				if h := initialState.CalendarHealth[cal.ID]; h != nil {
					status.ConsecutiveFailures = h.ConsecutiveFailures
					status.ErrorKind = h.LastErrorKind
					status.Error = h.LastError
					if !h.LastSyncedAt.IsZero() {
						status.LastSync = h.LastSyncedAt.Format(time.RFC3339)
					}
					if h.LastError != "" {
						warn = fmt.Sprintf("%s: %s (backed off until %s)", cal.Name, h.LastError, status.BackoffUntil)
					}
				}
				results[i] = calFetchResult{status: status, events: cached, warn: warn}
				continue
			}

			if isRemoteCalendar(cal) && initialState != nil && initialState.LastSnapshot != nil {
				if h := initialState.CalendarHealth[cal.ID]; h != nil && h.ConsecutiveFailures == 0 && !h.LastSyncedAt.IsZero() && now.Sub(h.LastSyncedAt) < minCooldown {
					cached := cachedEventsForCalendar(initialState, cal.ID, now)
					status.CacheHit = true
					status.UsingCache = true
					status.LastSync = h.LastSyncedAt.Format(time.RFC3339)
					status.EventCount = len(cached)
					results[i] = calFetchResult{status: status, events: cached, cooldownHit: true}
					continue
				}
			}
		}

		wg.Add(1)
		go func(idx int, cal model.CalendarSource, status model.CalendarStatus) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			selfEmails := config.EffectiveSelfEmails(cfg, &cal)
			kind := strings.ToLower(strings.TrimSpace(cal.Kind))
			if kind == "" {
				kind = "ics"
			}

			var fetched []model.Event
			var cacheHit bool
			var fetchErr error

			switch kind {
			case "ics":
				fetched, cacheHit, fetchErr = ics.FetchCalendarCached(ctx, cal, selfEmails, windowStart, windowEnd, icsCacheDir, httpClient)
			case "google":
				creds, cErr := loadGoogleCreds()
				if cErr != nil {
					fetchErr = cErr
				} else {
					tok, tErr := google.EnsureValidToken(ctx, creds, cal.AccountEmail, stateDir, httpClient)
					if tErr != nil {
						fetchErr = tErr
					} else {
						fetched, cacheHit, fetchErr = google.FetchEventsCached(ctx, httpClient, tok, cal, windowStart, windowEnd, googleCacheDir)
					}
				}
			case "apple":
				creds, cErr := apple.LoadCredentials(stateDir, cal.AccountEmail)
				if cErr != nil {
					fetchErr = cErr
				} else {
					if creds.CalDAVURL == "" && cal.CalDAVURL != "" {
						creds.CalDAVURL = cal.CalDAVURL
					}
					fetched, cacheHit, fetchErr = apple.FetchEventsCached(ctx, httpClient, creds, cal, selfEmails, windowStart, windowEnd, appleCacheDir)
				}
			default:
				fetchErr = fmt.Errorf("unsupported calendar kind %q", cal.Kind)
			}

			results[idx] = calFetchResult{
				status:   status,
				events:   fetched,
				cacheHit: cacheHit,
				fetchErr: fetchErr,
				didFetch: true,
			}
		}(i, cal, status)
	}

	wg.Wait()
	return results
}

func mergeSnapshotResults(cfg model.Config, cfgPath string, accounts []model.DiscoveredAccount, defaultBin string, results []calFetchResult, initialState, freshState *alerts.State, syncStartedAt, now time.Time) model.Snapshot {
	snap := model.Snapshot{
		GeneratedAt:        now,
		ConfigPath:         cfgPath,
		HasCalendars:       len(cfg.Calendars) > 0,
		DefaultBrowser:     defaultBin,
		Calendars:          make([]model.CalendarStatus, 0, len(cfg.Calendars)),
		DiscoveredAccounts: accounts,
		Events:             []model.Event{},
	}

	for i := range results {
		r := results[i]
		cal := cfg.Calendars[i]
		updatedConcurrently := healthUpdatedConcurrently(initialState, freshState, cal.ID, syncStartedAt)

		if !r.didFetch {
			status := r.status
			warn := r.warn
			if updatedConcurrently {
				var freshH *alerts.CalendarHealthState
				if freshState != nil && freshState.CalendarHealth != nil {
					freshH = freshState.CalendarHealth[cal.ID]
				}
				if freshH == nil {
					status.ConsecutiveFailures = 0
					status.ErrorKind = ""
					status.Error = ""
					status.BackoffUntil = ""
					warn = ""
				} else {
					status.ConsecutiveFailures = freshH.ConsecutiveFailures
					status.ErrorKind = freshH.LastErrorKind
					status.Error = freshH.LastError
					if freshH.BackoffUntil.After(now) {
						status.BackoffUntil = freshH.BackoffUntil.Format(time.RFC3339)
					} else {
						status.BackoffUntil = ""
					}
					if !freshH.LastSyncedAt.IsZero() {
						status.LastSync = freshH.LastSyncedAt.Format(time.RFC3339)
					}
				}
			}
			snap.Calendars = append(snap.Calendars, status)
			if warn != "" {
				snap.Warnings = append(snap.Warnings, warn)
			}
			if len(r.events) > 0 {
				snap.Events = append(snap.Events, r.events...)
			}
			continue
		}

		status := r.status
		fetched := r.events
		var warn string

		if updatedConcurrently {
			var freshH *alerts.CalendarHealthState
			if freshState != nil && freshState.CalendarHealth != nil {
				freshH = freshState.CalendarHealth[cal.ID]
			}
			if r.fetchErr != nil {
				var staleErr *ics.StaleCacheError
				if errors.As(r.fetchErr, &staleErr) {
					status.CacheHit = r.cacheHit
				} else {
					fetched = cachedEventsForCalendar(freshState, cal.ID, now)
				}
				status.UsingCache = len(fetched) > 0
			} else {
				status.CacheHit = r.cacheHit
			}
			if freshH != nil {
				status.ConsecutiveFailures = freshH.ConsecutiveFailures
				status.ErrorKind = freshH.LastErrorKind
				status.Error = freshH.LastError
				if freshH.BackoffUntil.After(now) {
					status.BackoffUntil = freshH.BackoffUntil.Format(time.RFC3339)
				}
				if !freshH.LastSyncedAt.IsZero() {
					status.LastSync = freshH.LastSyncedAt.Format(time.RFC3339)
				}
			}
		} else if r.fetchErr == nil {
			alerts.RecordCalendarSuccess(freshState, cal.ID, now)
			status.CacheHit = r.cacheHit
			status.LastSync = now.Format(time.RFC3339)
		} else {
			var staleErr *ics.StaleCacheError
			var underlying error
			if errors.As(r.fetchErr, &staleErr) {
				underlying = staleErr.Err
				status.CacheHit = r.cacheHit
			} else {
				underlying = r.fetchErr
				fetched = cachedEventsForCalendar(freshState, cal.ID, now)
			}
			errorKind, retryAfter := syncutil.ClassifyError(underlying)
			h := alerts.RecordCalendarFailure(freshState, cal.ID, errorKind, underlying.Error(), retryAfter, now)
			status.Error = h.LastError
			status.ErrorKind = errorKind
			status.ConsecutiveFailures = h.ConsecutiveFailures
			status.UsingCache = len(fetched) > 0
			if !h.BackoffUntil.IsZero() {
				status.BackoffUntil = h.BackoffUntil.Format(time.RFC3339)
			}
			if !h.LastSyncedAt.IsZero() {
				status.LastSync = h.LastSyncedAt.Format(time.RFC3339)
			}
			warn = fmt.Sprintf("%s: %s", cal.Name, h.LastError)
		}

		kind := strings.ToLower(strings.TrimSpace(cal.Kind))
		if kind == "" {
			kind = "ics"
		}
		includeAllDay := config.EffectiveIncludeAllDay(cfg, &cal)
		ignoreDeclined := config.EffectiveIgnoreDeclined(cfg, &cal)
		leadMins := config.EffectiveAlertMinutes(cfg, &cal)

		var kept []model.Event
		for j := range fetched {
			ev := fetched[j]
			if !includeAllDay && ev.AllDay {
				continue
			}
			if ignoreDeclined && strings.EqualFold(ev.ResponseStatus, "declined") {
				continue
			}
			if strings.EqualFold(ev.Status, "cancelled") {
				continue
			}
			if !ev.End.After(now) {
				continue
			}
			ev.AlertMinutes = leadMins
			ev.CalendarKind = kind
			if cal.MeetingAccountEmail != "" {
				ev.AccountEmail = cal.MeetingAccountEmail
			} else if ev.AccountEmail == "" {
				ev.AccountEmail = cal.AccountEmail
			}
			if ev.CalendarColor == "" {
				ev.CalendarColor = cal.Color
			}
			routing.EnrichEvent(&ev, &cal, cfg, accounts, defaultBin)
			ev.Description = ""
			kept = append(kept, ev)
		}

		status.EventCount = len(kept)
		snap.Calendars = append(snap.Calendars, status)
		if warn != "" {
			snap.Warnings = append(snap.Warnings, warn)
		}
		if len(kept) > 0 {
			snap.Events = append(snap.Events, kept...)
		}
	}

	sort.Slice(snap.Events, func(i, j int) bool {
		if !snap.Events[i].Start.Equal(snap.Events[j].Start) {
			return snap.Events[i].Start.Before(snap.Events[j].Start)
		}
		if snap.Events[i].Title != snap.Events[j].Title {
			return snap.Events[i].Title < snap.Events[j].Title
		}
		return snap.Events[i].ID < snap.Events[j].ID
	})
	if len(snap.Events) > maxSnapshotEvents {
		snap.Events = snap.Events[:maxSnapshotEvents]
	}

	snap.HealthState = alerts.ComputeHealthState(snap.Calendars)
	snap.Events = alerts.ApplyUserState(snap.Events, freshState, now)
	return snap
}

func dispatchDueAlerts(snap *model.Snapshot, st *alerts.State, cfg model.Config, now time.Time, dryRun bool) int {
	pending := alerts.EvaluateAlerts(snap.Events, st, cfg.DefaultAlertMinutes, cfg.RespectValarm, now)
	if len(pending) == 0 {
		return 0
	}
	bin := selfBinaryPath()
	sent := 0
	for _, a := range pending {
		if dryRun {
			sent++
			continue
		}
		if err := alerts.Send(a, bin, cfg.PlaySound, cfg.SoundFile); err != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("notification failed for %s: %v", a.Event.Title, err))
			continue
		}
		alerts.MarkFired(st, a, now)
		sent++
	}
	snap.AlertsSent = sent
	return sent
}

func cmdSync(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON snapshot")
	compact := fs.Bool("compact", false, "output compact single-line JSON")
	checkAlerts := fs.Bool("check-alerts", false, "evaluate and send due notifications")
	force := fs.Bool("force", false, "bypass cooldown and backoff windows")
	lookahead := fs.Int("lookahead", 0, "override lookahead window in hours")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, cfgPath, stateDir, accounts, defaultBin, err := loadConfigAndEnv()
	if err != nil {
		return err
	}

	var snap model.Snapshot
	syncErr := alerts.WithLockFile(stateDir, syncLockFileName, syncLockTimeout, func() error {
		syncStartedAt := time.Now()

		var initialState *alerts.State
		if err := alerts.WithStateLock(stateDir, stateLockTimeout, func() error {
			var loadErr error
			initialState, loadErr = loadStateOrRecover(stateDir)
			return loadErr
		}); err != nil {
			return err
		}

		results := fetchCalendarResults(context.Background(), cfg, cfgPath, stateDir, initialState, *lookahead, *force, syncStartedAt)

		now := time.Now()
		var (
			pendingAlerts   []alerts.PendingAlert
			pendingFailures []alerts.FailureAlert
		)
		if err := alerts.WithStateLock(stateDir, stateLockTimeout, func() error {
			freshState, loadErr := loadStateOrRecover(stateDir)
			if loadErr != nil {
				return loadErr
			}
			snap = mergeSnapshotResults(cfg, cfgPath, accounts, defaultBin, results, initialState, freshState, syncStartedAt, now)
			if *checkAlerts {
				pendingAlerts = alerts.EvaluateAlerts(snap.Events, freshState, cfg.DefaultAlertMinutes, cfg.RespectValarm, now)
				pendingFailures = alerts.EvaluateFailureAlerts(snap.Calendars, freshState, now)
			}
			allCooldownCacheHits := !*checkAlerts && freshState.LastSnapshot != nil && len(freshState.LastSnapshot.Calendars) == len(cfg.Calendars)
			if allCooldownCacheHits {
				enabledCount := 0
				for i := range cfg.Calendars {
					cal := cfg.Calendars[i]
					if freshState.LastSnapshot.Calendars[i].ID != cal.ID || freshState.LastSnapshot.Calendars[i].Enabled != cal.Enabled {
						allCooldownCacheHits = false
						break
					}
					if !cal.Enabled {
						continue
					}
					enabledCount++
					if !results[i].cooldownHit || healthUpdatedConcurrently(initialState, freshState, cal.ID, syncStartedAt) {
						allCooldownCacheHits = false
						break
					}
				}
				if enabledCount == 0 {
					allCooldownCacheHits = false
				}
			}
			if allCooldownCacheHits {
				return nil
			}
			snapCopy := snap
			freshState.LastSnapshot = &snapCopy
			return alerts.SaveState(stateDir, freshState)
		}); err != nil {
			return err
		}

		if !*checkAlerts || (len(pendingAlerts) == 0 && len(pendingFailures) == 0) {
			return nil
		}

		bin := selfBinaryPath()
		var (
			sentAlerts   []alerts.PendingAlert
			sentFailures []alerts.FailureAlert
		)
		for _, a := range pendingAlerts {
			if err := alerts.Send(a, bin, cfg.PlaySound, cfg.SoundFile); err != nil {
				snap.Warnings = append(snap.Warnings, fmt.Sprintf("notification failed for %s: %v", a.Event.Title, err))
				continue
			}
			sentAlerts = append(sentAlerts, a)
		}
		for _, fa := range pendingFailures {
			if err := alerts.SendFailure(fa, bin); err != nil {
				snap.Warnings = append(snap.Warnings, fmt.Sprintf("failure notification error: %v", err))
				continue
			}
			sentFailures = append(sentFailures, fa)
		}
		snap.AlertsSent = len(sentAlerts)
		snap.FailureAlertsSent = len(sentFailures)

		if len(sentAlerts) == 0 && len(sentFailures) == 0 {
			return nil
		}

		return alerts.WithStateLock(stateDir, stateLockTimeout, func() error {
			freshState, loadErr := loadStateOrRecover(stateDir)
			if loadErr != nil {
				return loadErr
			}
			for _, a := range sentAlerts {
				alerts.MarkFired(freshState, a, now)
			}
			for _, fa := range sentFailures {
				alerts.MarkFailureNotified(freshState, fa, snap.Calendars, now)
			}
			if freshState.LastSnapshot != nil && freshState.LastSnapshot.GeneratedAt.Equal(snap.GeneratedAt) {
				freshState.LastSnapshot.AlertsSent = snap.AlertsSent
				freshState.LastSnapshot.FailureAlertsSent = snap.FailureAlertsSent
				freshState.LastSnapshot.Warnings = snap.Warnings
			}
			return alerts.SaveState(stateDir, freshState)
		})
	})
	if syncErr != nil {
		return syncErr
	}

	pruneOldCacheFiles(filepath.Join(stateDir, "google-cache"), cacheMaxAge)
	pruneOldCacheFiles(filepath.Join(stateDir, "apple-cache"), cacheMaxAge)
	pruneOldCacheFiles(filepath.Join(stateDir, "ics-cache"), cacheMaxAge)

	if *asJSON {
		return writeJSONWithIndent(stdout, snap, *compact)
	}
	printSnapshotHuman(stdout, snap)
	return nil
}

func cmdHealth(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON health report")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfgPath := config.DefaultConfigPath()
	stateDir := config.DefaultStateDir()
	st, err := loadStateOrRecover(stateDir)
	if err != nil {
		return err
	}

	var statuses []model.CalendarStatus
	var generatedAt *time.Time
	var warnings []string
	if st.LastSnapshot != nil {
		t := st.LastSnapshot.GeneratedAt
		generatedAt = &t
		warnings = st.LastSnapshot.Warnings
		statuses = make([]model.CalendarStatus, len(st.LastSnapshot.Calendars))
		copy(statuses, st.LastSnapshot.Calendars)
	} else {
		cfg, _, cfgErr := config.Load(cfgPath)
		if cfgErr != nil {
			return cfgErr
		}
		statuses = make([]model.CalendarStatus, 0, len(cfg.Calendars))
		for _, cal := range cfg.Calendars {
			statuses = append(statuses, model.CalendarStatus{
				ID:           cal.ID,
				Name:         cal.Name,
				Kind:         cal.Kind,
				AccountEmail: cal.AccountEmail,
				Color:        cal.Color,
				Enabled:      cal.Enabled,
			})
		}
	}

	reconcileCalendarHealth(statuses, st, time.Now())

	healthState := alerts.ComputeHealthState(statuses)
	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"healthState": healthState,
			"generatedAt": generatedAt,
			"calendars":   statuses,
			"warnings":    warnings,
		})
	}

	fmt.Fprintf(stdout, "Health: %s\n", healthState)
	if generatedAt != nil {
		fmt.Fprintf(stdout, "Last snapshot: %s\n", generatedAt.Local().Format(time.RFC3339))
	}
	if len(statuses) == 0 {
		fmt.Fprintln(stdout, "No calendars configured.")
		return nil
	}
	fmt.Fprintf(stdout, "%-24s %-8s %-28s %6s  %-6s  %5s  %-20s  %-13s  %s\n",
		"ID", "KIND", "ACCOUNT", "EVENTS", "CACHE", "FAILS", "BACKOFF", "ERROR_KIND", "ERROR")
	for _, cs := range statuses {
		cacheStr := "-"
		switch {
		case cs.CacheHit && cs.UsingCache:
			cacheStr = "stale"
		case cs.CacheHit:
			cacheStr = "hit"
		case cs.UsingCache:
			cacheStr = "cache"
		}
		backoffStr := "-"
		if cs.BackoffUntil != "" {
			if t, parseErr := time.Parse(time.RFC3339, cs.BackoffUntil); parseErr == nil {
				backoffStr = t.Local().Format("15:04:05")
			} else {
				backoffStr = cs.BackoffUntil
			}
		}
		errKind := cs.ErrorKind
		if errKind == "" {
			errKind = "-"
		}
		errMsg := cs.Error
		if errMsg == "" {
			errMsg = "-"
		}
		fmt.Fprintf(stdout, "%-24s %-8s %-28s %6d  %-6s  %5d  %-20s  %-13s  %s\n",
			cs.ID, cs.Kind, cs.AccountEmail, cs.EventCount, cacheStr, cs.ConsecutiveFailures, backoffStr, errKind, errMsg)
	}
	return nil
}

func cmdStatus(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON snapshot")
	compact := fs.Bool("compact", false, "output compact single-line JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	stateDir := config.DefaultStateDir()
	st, err := loadStateOrRecover(stateDir)
	if err != nil {
		return err
	}
	if st.LastSnapshot != nil {
		now := time.Now()
		snap := *st.LastSnapshot
		if len(snap.Calendars) > 0 {
			calendars := make([]model.CalendarStatus, len(snap.Calendars))
			copy(calendars, snap.Calendars)
			reconcileCalendarHealth(calendars, st, now)
			snap.Calendars = calendars
			snap.HealthState = alerts.ComputeHealthState(calendars)
		}
		snap.Events = alerts.ApplyUserState(snap.Events, st, now)
		if *asJSON {
			return writeJSONWithIndent(stdout, snap, *compact)
		}
		printSnapshotHuman(stdout, snap)
		return nil
	}
	if *asJSON {
		syncArgs := []string{"--json"}
		if *compact {
			syncArgs = append(syncArgs, "--compact")
		}
		return cmdSync(syncArgs, stdout)
	}
	return cmdSync(nil, stdout)
}

func printSnapshotHuman(w io.Writer, snap model.Snapshot) {
	if len(snap.Events) == 0 {
		fmt.Fprintln(w, "No upcoming events in lookahead window.")
		return
	}
	for _, ev := range snap.Events {
		when := ev.Start.Local().Format("Mon 15:04")
		if ev.AllDay {
			when = ev.Start.Local().Format("Mon Jan 2") + " (all day)"
		}
		acct := ""
		if ev.AccountEmail != "" {
			acct = " [" + ev.AccountEmail + "]"
		}
		meeting := ""
		if ev.Meeting != nil {
			meeting = " -> " + ev.Meeting.Label
			if ev.Route != nil && ev.Route.BadgeText != "" {
				meeting += " (" + ev.Route.BadgeText + ")"
			}
		}
		fmt.Fprintf(w, "%-14s  %s%s%s\n", when, ev.Title, acct, meeting)
	}
}

func cmdOpen(args []string, stdout io.Writer) error {
	reordered := reorderFlags(args, map[string]bool{
		"account": true,
		"browser": true,
		"profile": true,
		"mode":    true,
	})
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	account := fs.String("account", "", "Google/calendar account email")
	browser := fs.String("browser", "", "browser binary override")
	profile := fs.String("profile", "", "browser profile directory override")
	mode := fs.String("mode", "", "Google routing mode: authuser | account_chooser | none")
	dryRun := fs.Bool("dry-run", false, "print resolved route without launching browser")
	asJSON := fs.Bool("json", false, "output resolved route plan as JSON")
	if err := fs.Parse(reordered); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: open [--account <email>] [--dry-run] [--json] <url>")
	}
	rawURL := fs.Arg(0)

	cfg, _, _, accounts, defaultBin, err := loadConfigAndEnv()
	if err != nil {
		return err
	}
	if strings.TrimSpace(*mode) != "" {
		cfg.GoogleRoutingMode = strings.TrimSpace(*mode)
	}

	var calOverride *model.CalendarSource
	if strings.TrimSpace(*browser) != "" || strings.TrimSpace(*profile) != "" {
		calOverride = &model.CalendarSource{
			AccountEmail:   strings.TrimSpace(*account),
			Browser:        strings.TrimSpace(*browser),
			BrowserProfile: strings.TrimSpace(*profile),
		}
	}

	plan, err := routing.ResolveRoute(rawURL, strings.TrimSpace(*account), calOverride, cfg, accounts, defaultBin)
	if err != nil {
		return err
	}

	if *dryRun {
		if *asJSON {
			return writeJSON(stdout, plan)
		}
		fmt.Fprintf(stdout, "Final URL: %s\nReason:    %s\nCommand:   %s\n", plan.FinalURL, plan.RoutingReason, strings.Join(plan.Command, " "))
		return nil
	}

	if err := routing.Launch(plan); err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, plan)
	}
	return nil
}

func cmdJoin(args []string, stdout io.Writer) error {
	reordered := reorderFlags(args, map[string]bool{})
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "print resolved route without launching")
	asJSON := fs.Bool("json", false, "output resolved route as JSON")
	if err := fs.Parse(reordered); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: join [--dry-run] [--json] <event-id>")
	}
	eventID := fs.Arg(0)

	cfg, _, stateDir, accounts, defaultBin, err := loadConfigAndEnv()
	if err != nil {
		return err
	}
	st, err := alerts.LoadState(stateDir)
	if err != nil {
		return err
	}
	if st.LastSnapshot == nil {
		return fmt.Errorf("no cached events found; run sync first")
	}

	var found *model.Event
	for i := range st.LastSnapshot.Events {
		if st.LastSnapshot.Events[i].ID == eventID {
			ev := st.LastSnapshot.Events[i]
			found = &ev
			break
		}
	}
	if found == nil {
		return fmt.Errorf("event %q not found in cached snapshot", eventID)
	}

	var calPtr *model.CalendarSource
	for i := range cfg.Calendars {
		if cfg.Calendars[i].ID == found.CalendarID {
			calPtr = &cfg.Calendars[i]
			break
		}
	}

	var plan model.RoutePlan
	if found.Meeting != nil && found.Meeting.URL != "" {
		plan, err = routing.ResolveRoute(found.Meeting.URL, found.AccountEmail, calPtr, cfg, accounts, defaultBin)
	} else {
		plan, err = routing.ResolveEventOpenRoute(found, calPtr, cfg, accounts, defaultBin)
	}
	if err != nil {
		return err
	}

	if *dryRun {
		if *asJSON {
			return writeJSON(stdout, plan)
		}
		fmt.Fprintf(stdout, "Event:     %s\nAccount:   %s\nFinal URL: %s\nReason:    %s\nCommand:   %s\n",
			found.Title, found.AccountEmail, plan.FinalURL, plan.RoutingReason, strings.Join(plan.Command, " "))
		return nil
	}

	if err := routing.Launch(plan); err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, plan)
	}
	return nil
}

func cmdSnooze(args []string, stdout io.Writer) error {
	reordered := reorderFlags(args, map[string]bool{"minutes": true})
	fs := flag.NewFlagSet("snooze", flag.ContinueOnError)
	minutes := fs.Int("minutes", 5, "minutes to snooze")
	if err := fs.Parse(reordered); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: snooze [--minutes 5] <event-id>")
	}
	if *minutes < 1 {
		*minutes = 1
	}
	eventID := fs.Arg(0)
	stateDir := config.DefaultStateDir()
	var until time.Time
	err := alerts.WithStateLock(stateDir, stateLockTimeout, func() error {
		st, loadErr := loadStateOrRecover(stateDir)
		if loadErr != nil {
			return loadErr
		}
		until = time.Now().Add(time.Duration(*minutes) * time.Minute)
		alerts.SnoozeEvent(st, eventID, until)
		return alerts.SaveState(stateDir, st)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Snoozed %s until %s\n", eventID, until.Local().Format("15:04"))
	return nil
}

func cmdDismiss(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: dismiss <event-id>")
	}
	eventID := args[0]
	stateDir := config.DefaultStateDir()
	err := alerts.WithStateLock(stateDir, stateLockTimeout, func() error {
		st, loadErr := loadStateOrRecover(stateDir)
		if loadErr != nil {
			return loadErr
		}
		alerts.DismissEvent(st, eventID, time.Now())
		return alerts.SaveState(stateDir, st)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Dismissed %s\n", eventID)
	return nil
}

func cmdCheckAlerts(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check-alerts", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "evaluate without dispatching notifications")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfgPath := config.DefaultConfigPath()
	stateDir := config.DefaultStateDir()
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if *dryRun {
		st, err := loadStateOrRecover(stateDir)
		if err != nil {
			return err
		}
		if st.LastSnapshot == nil {
			return nil
		}
		now := time.Now()
		snap := *st.LastSnapshot
		snap.Events = alerts.ApplyUserState(snap.Events, st, now)
		sent := dispatchDueAlerts(&snap, st, cfg, now, true)
		fmt.Fprintf(stdout, "Alerts dispatched: %d\n", sent)
		return nil
	}
	var sent int
	lockErr := alerts.WithStateLock(stateDir, stateLockTimeout, func() error {
		st, err := loadStateOrRecover(stateDir)
		if err != nil {
			return err
		}
		if st.LastSnapshot == nil {
			return nil
		}
		now := time.Now()
		snap := *st.LastSnapshot
		snap.Events = alerts.ApplyUserState(snap.Events, st, now)
		sent = dispatchDueAlerts(&snap, st, cfg, now, false)
		if sent > 0 {
			return alerts.SaveState(stateDir, st)
		}
		return nil
	})
	if lockErr != nil {
		return lockErr
	}
	fmt.Fprintf(stdout, "Alerts dispatched: %d\n", sent)
	return nil
}

func pickTestAccount(accounts []model.DiscoveredAccount, cfg model.Config) string {
	for _, cal := range cfg.Calendars {
		if cal.AccountEmail != "" {
			return cal.AccountEmail
		}
	}
	for _, a := range accounts {
		if a.HostedDomain != "" && !a.IsPrimary {
			return a.Email
		}
	}
	for _, a := range accounts {
		if a.HostedDomain != "" {
			return a.Email
		}
	}
	if len(accounts) > 0 {
		return accounts[0].Email
	}
	return "user@example.com"
}

func cmdTestAlert(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("test-alert", flag.ContinueOnError)
	meeting := fs.Bool("meeting", true, "include a sample Google Meet link")
	account := fs.String("account", "", "account email for smart link routing")
	title := fs.String("title", "Architecture Sync (Test)", "sample event title")
	meetURL := fs.String("url", "https://meet.google.com/abc-defg-hij", "sample meeting URL")
	minutes := fs.Int("minutes", 2, "minutes until sample event start")
	dryRun := fs.Bool("dry-run", false, "print notification argv instead of sending")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, cfgPath, stateDir, accounts, defaultBin, err := loadConfigAndEnv()
	if err != nil {
		return err
	}

	acct := strings.TrimSpace(*account)
	if acct == "" {
		acct = pickTestAccount(accounts, cfg)
	}

	now := time.Now()
	start := now.Add(time.Duration(*minutes) * time.Minute)
	ev := model.Event{
		ID:            fmt.Sprintf("test-alert:%d", now.Unix()),
		CalendarID:    "test",
		CalendarName:  "Test Calendar",
		CalendarColor: "#4285F4",
		AccountEmail:  acct,
		Title:         *title,
		Start:         start,
		End:           start.Add(30 * time.Minute),
		Status:        "confirmed",
	}
	if *meeting {
		ev.Location = *meetURL
	}
	routing.EnrichEvent(&ev, nil, cfg, accounts, defaultBin)

	urgency := "sticky"
	if *minutes <= 0 {
		urgency = "critical"
	} else if *minutes > 2 {
		urgency = "normal"
	}
	glyph := "\U000F00ED"
	bodyParts := []string{
		fmt.Sprintf("%s–%s", ev.Start.Local().Format("15:04"), ev.End.Local().Format("15:04")),
		acct,
	}
	if ev.Meeting != nil {
		glyph = "\U000F0567"
		label := ev.Meeting.Label
		if ev.Route != nil && ev.Route.BadgeText != "" {
			label = ev.Route.BadgeText
		}
		bodyParts = append(bodyParts, label)
	}
	summary := fmt.Sprintf("In %dm: %s", *minutes, ev.Title)
	if *minutes <= 0 {
		summary = "Starting now: " + ev.Title
	}
	pending := alerts.PendingAlert{
		Event:       ev,
		StageKey:    "test",
		LeadMinutes: *minutes,
		Urgency:     urgency,
		Summary:     summary,
		Body:        strings.Join(bodyParts, " · "),
		Glyph:       glyph,
	}

	bin := selfBinaryPath()
	if *dryRun {
		notifyArgs := alerts.BuildNotificationArgs(pending, bin)
		return writeJSON(stdout, map[string]any{
			"event":        ev,
			"notifyCmd":    append([]string{"omarchy-notification-send"}, notifyArgs...),
			"resolvedLink": ev.Route,
		})
	}

	if err := alerts.WithStateLock(stateDir, stateLockTimeout, func() error {
		st, loadErr := loadStateOrRecover(stateDir)
		if loadErr != nil {
			return loadErr
		}
		if st.LastSnapshot == nil {
			st.LastSnapshot = &model.Snapshot{
				GeneratedAt:        now,
				ConfigPath:         cfgPath,
				HasCalendars:       len(cfg.Calendars) > 0,
				DefaultBrowser:     defaultBin,
				DiscoveredAccounts: accounts,
				Events:             []model.Event{},
			}
		}
		filtered := make([]model.Event, 0, len(st.LastSnapshot.Events)+1)
		for _, existing := range st.LastSnapshot.Events {
			if !strings.HasPrefix(existing.ID, "test-alert:") {
				filtered = append(filtered, existing)
			}
		}
		filtered = append(filtered, ev)
		st.LastSnapshot.Events = filtered
		return alerts.SaveState(stateDir, st)
	}); err != nil {
		return err
	}
	if err := alerts.Send(pending, bin, cfg.PlaySound, cfg.SoundFile); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Sent test alert for %s (account: %s)\n", ev.Title, acct)
	if ev.Route != nil {
		fmt.Fprintf(stdout, "Smart route: %s (%s)\n", ev.Route.FinalURL, ev.Route.RoutingReason)
	}
	return nil
}
