package routing

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

var googleAuthUserHosts = map[string]bool{
	"meet.google.com":     true,
	"calendar.google.com": true,
	"docs.google.com":     true,
	"drive.google.com":    true,
	"slides.google.com":   true,
	"sheets.google.com":   true,
	"mail.google.com":     true,
}

var googleUserPrefixHosts = map[string]bool{
	"calendar.google.com": true,
	"docs.google.com":     true,
	"drive.google.com":    true,
	"slides.google.com":   true,
	"sheets.google.com":   true,
	"mail.google.com":     true,
}

var consumerEmailDomains = map[string]bool{
	"gmail.com":      true,
	"googlemail.com": true,
	"outlook.com":    true,
	"hotmail.com":    true,
	"live.com":       true,
	"icloud.com":     true,
	"me.com":         true,
	"mac.com":        true,
	"yahoo.com":      true,
	"proton.me":      true,
	"protonmail.com": true,
}

var googleUserIndexPathRe = regexp.MustCompile(`^((?:/[a-z]+)?)?/u/\d+(/.*|$)`)

type Env struct {
	LookPath func(file string) (string, error)
}

var defaultEnv = Env{LookPath: exec.LookPath}

func (e Env) hasExecutable(name string) bool {
	look := e.LookPath
	if look == nil {
		look = exec.LookPath
	}
	_, err := look(name)
	return err == nil
}

func IsGoogleAuthUserHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if idx := strings.IndexByte(h, ':'); idx >= 0 {
		h = h[:idx]
	}
	return googleAuthUserHosts[h]
}

func RewriteGoogleURL(rawURL string, accountEmail string, mode string) (string, string) {
	unwrapped := UnwrapRedirectURL(rawURL)
	email := strings.TrimSpace(accountEmail)
	effectiveMode := strings.ToLower(strings.TrimSpace(mode))
	if effectiveMode == "" {
		effectiveMode = "authuser"
	}
	if email == "" || effectiveMode == "none" {
		return unwrapped, ""
	}
	u, err := url.Parse(unwrapped)
	if err != nil {
		return unwrapped, ""
	}
	host := strings.ToLower(u.Hostname())
	if !IsGoogleAuthUserHost(host) {
		return unwrapped, ""
	}

	if googleUserPrefixHosts[host] {
		if m := googleUserIndexPathRe.FindStringSubmatch(u.Path); m != nil {
			prefix := m[1]
			rest := m[2]
			if rest == "" {
				rest = "/"
			}
			u.Path = prefix + rest
			u.RawPath = ""
		}
	}

	q := u.Query()
	for k := range q {
		if strings.EqualFold(k, "authuser") {
			delete(q, k)
		}
	}

	if effectiveMode == "account_chooser" {
		u.RawQuery = q.Encode()
		chooser := &url.URL{
			Scheme: "https",
			Host:   "accounts.google.com",
			Path:   "/AccountChooser",
		}
		cq := url.Values{}
		cq.Set("Email", email)
		cq.Set("continue", u.String())
		chooser.RawQuery = cq.Encode()
		return chooser.String(), "account_chooser"
	}

	q.Set("authuser", email)
	u.RawQuery = q.Encode()
	return u.String(), "authuser"
}

func emailDomain(email string) string {
	idx := strings.LastIndexByte(email, '@')
	if idx < 0 || idx == len(email)-1 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(email[idx+1:]))
}

func pickDiscoveredAccount(accounts []model.DiscoveredAccount, match func(a model.DiscoveredAccount) bool) (model.DiscoveredAccount, bool) {
	var best model.DiscoveredAccount
	found := false
	score := func(a model.DiscoveredAccount) int {
		s := 0
		if a.AccountCount == 1 {
			s += 4
		}
		if a.IsDefaultLaunch {
			s += 2
		}
		if a.IsPrimary {
			s += 1
		}
		return s
	}
	bestScore := -1
	for _, a := range accounts {
		if !match(a) {
			continue
		}
		sc := score(a)
		if !found || sc > bestScore {
			best = a
			bestScore = sc
			found = true
		}
	}
	return best, found
}

func browserProfileCount(accounts []model.DiscoveredAccount, browser string) int {
	base := filepath.Base(strings.TrimSpace(browser))
	if base == "" {
		return 0
	}
	profiles := make(map[string]struct{})
	maxCount := 0
	for _, a := range accounts {
		if filepath.Base(strings.TrimSpace(a.Browser)) != base {
			continue
		}
		if a.ProfileCount > maxCount {
			maxCount = a.ProfileCount
		}
		if a.ProfileDir != "" {
			profiles[a.ProfileDir] = struct{}{}
		}
	}
	if len(profiles) > maxCount {
		return len(profiles)
	}
	return maxCount
}

func ResolveRoute(rawURL string, accountEmail string, cal *model.CalendarSource, cfg model.Config, accounts []model.DiscoveredAccount, defaultBinary string) (model.RoutePlan, error) {
	return ResolveRouteWithEnv(rawURL, accountEmail, cal, cfg, accounts, defaultBinary, defaultEnv)
}

func ResolveRouteWithEnv(rawURL string, accountEmail string, cal *model.CalendarSource, cfg model.Config, accounts []model.DiscoveredAccount, defaultBinary string, env Env) (model.RoutePlan, error) {
	unwrapped := UnwrapRedirectURL(rawURL)
	if !IsSafeURL(unwrapped) {
		return model.RoutePlan{}, fmt.Errorf("unsafe or invalid URL: %q", rawURL)
	}

	plan := model.RoutePlan{
		OriginalURL: rawURL,
		FinalURL:    unwrapped,
	}

	if scheme, isNative := isNativeScheme(unwrapped); isNative {
		plan.UseNativeHandler = true
		plan.Command = []string{"xdg-open", unwrapped}
		plan.RoutingReason = fmt.Sprintf("native %s URL handler", scheme)
		plan.BadgeText = scheme + " app"
		return plan, nil
	}

	email := strings.ToLower(strings.TrimSpace(accountEmail))
	if email == "" && cal != nil {
		email = strings.ToLower(strings.TrimSpace(cal.AccountEmail))
	}
	plan.AccountEmail = email
	domain := emailDomain(email)

	googleMode := strings.TrimSpace(cfg.GoogleRoutingMode)
	if googleMode == "" {
		googleMode = "authuser"
	}

	var (
		browserBinary           string
		profileDir              string
		profileName             string
		explicitProfileOverride bool
		openAsAppWindow         bool
		routeSource             string
		matchedAccount          *model.DiscoveredAccount
	)

	applyOverride := func(ov model.RoutingOverride, source string) {
		if ov.Browser != "" {
			browserBinary = strings.TrimSpace(ov.Browser)
		}
		if ov.BrowserProfile != "" {
			profileDir = strings.TrimSpace(ov.BrowserProfile)
			explicitProfileOverride = true
		}
		if ov.GoogleRouting != "" {
			googleMode = strings.TrimSpace(ov.GoogleRouting)
		}
		if ov.OpenAsAppWindow {
			openAsAppWindow = true
		}
		routeSource = source
	}

	if email != "" {
		if ov, ok := cfg.AccountRoutes[email]; ok {
			applyOverride(ov, "account route override")
		} else if domain != "" {
			if ov, ok := cfg.DomainRoutes[domain]; ok {
				applyOverride(ov, "domain route override")
			}
		}
	}
	if cal != nil && (strings.TrimSpace(cal.Browser) != "" || strings.TrimSpace(cal.BrowserProfile) != "") {
		if strings.TrimSpace(cal.Browser) != "" {
			browserBinary = strings.TrimSpace(cal.Browser)
		}
		if strings.TrimSpace(cal.BrowserProfile) != "" {
			profileDir = strings.TrimSpace(cal.BrowserProfile)
			explicitProfileOverride = true
		}
		routeSource = "calendar override"
	}

	if email != "" {
		if m, ok := pickDiscoveredAccount(accounts, func(a model.DiscoveredAccount) bool {
			return strings.EqualFold(a.Email, email) && (browserBinary == "" || filepath.Base(a.Browser) == filepath.Base(browserBinary))
		}); ok {
			mc := m
			matchedAccount = &mc
		} else if domain != "" && !consumerEmailDomains[domain] {
			if m, ok := pickDiscoveredAccount(accounts, func(a model.DiscoveredAccount) bool {
				hd := strings.ToLower(strings.TrimSpace(a.HostedDomain))
				ed := emailDomain(a.Email)
				return (hd == domain || ed == domain) && (browserBinary == "" || filepath.Base(a.Browser) == filepath.Base(browserBinary))
			}); ok {
				mc := m
				matchedAccount = &mc
			}
		}
	}

	if browserBinary == "" && matchedAccount != nil {
		browserBinary = matchedAccount.Browser
		if routeSource == "" {
			if strings.EqualFold(matchedAccount.Email, email) {
				routeSource = "discovered account"
			} else {
				routeSource = "discovered domain"
			}
		}
	}
	if browserBinary == "" {
		browserBinary = strings.TrimSpace(defaultBinary)
		if routeSource == "" && browserBinary != "" {
			routeSource = "default browser"
		}
	}

	if profileDir == "" && matchedAccount != nil && filepath.Base(matchedAccount.Browser) == filepath.Base(browserBinary) {
		profileDir = matchedAccount.ProfileDir
		profileName = matchedAccount.ProfileName
	} else if profileDir != "" && profileName == "" {
		for _, a := range accounts {
			if filepath.Base(a.Browser) == filepath.Base(browserBinary) && a.ProfileDir == profileDir && a.ProfileName != "" {
				profileName = a.ProfileName
				break
			}
		}
	}

	plan.Browser = browserBinary
	plan.BrowserName = browserDisplayName(browserBinary)
	plan.ProfileDir = profileDir
	plan.ProfileName = profileName

	profileCount := browserProfileCount(accounts, browserBinary)
	if isChromiumBinary(browserBinary) && profileDir != "" {
		if explicitProfileOverride || profileCount > 1 {
			plan.UseProfileFlag = true
		}
	}

	finalURL, rewriteKind := RewriteGoogleURL(unwrapped, email, googleMode)
	plan.FinalURL = finalURL

	isDefault := defaultBinary != "" && filepath.Base(browserBinary) == filepath.Base(defaultBinary)
	switch {
	case isDefault && !plan.UseProfileFlag && !openAsAppWindow && env.hasExecutable("omarchy-launch-browser"):
		plan.Command = []string{"omarchy-launch-browser", finalURL}
		plan.UseOmarchyHandoff = true
	case isChromiumBinary(browserBinary) && plan.UseProfileFlag && !openAsAppWindow && isDefault && env.hasExecutable("omarchy-cmd-browser-handoff"):
		plan.Command = []string{"omarchy-cmd-browser-handoff", browserBinary, "--profile-directory=" + plan.ProfileDir, finalURL}
		plan.UseOmarchyHandoff = true
	case browserBinary != "":
		cmd := []string{browserBinary}
		if plan.UseProfileFlag && isChromiumBinary(browserBinary) {
			cmd = append(cmd, "--profile-directory="+plan.ProfileDir)
		}
		if openAsAppWindow && isChromiumBinary(browserBinary) {
			cmd = append(cmd, "--app="+finalURL)
		} else {
			cmd = append(cmd, finalURL)
		}
		plan.Command = cmd
	default:
		plan.Command = []string{"xdg-open", finalURL}
	}

	plan.BadgeText = buildBadgeText(email, plan.BrowserName, plan.ProfileDir, plan.UseProfileFlag, rewriteKind)
	plan.RoutingReason = buildRoutingReason(routeSource, plan.BrowserName, plan.ProfileDir, plan.UseProfileFlag, rewriteKind, email)
	return plan, nil
}

func buildBadgeText(email, browserName, profileDir string, useProfile bool, rewriteKind string) string {
	var parts []string
	if email != "" {
		parts = append(parts, email)
	} else if browserName != "" {
		parts = append(parts, browserName)
	}

	var routeDetails []string
	if useProfile && profileDir != "" {
		routeDetails = append(routeDetails, profileDir)
	}
	switch rewriteKind {
	case "authuser":
		routeDetails = append(routeDetails, "?authuser")
	case "account_chooser":
		routeDetails = append(routeDetails, "chooser")
	}

	if len(routeDetails) > 0 {
		sep := " + "
		if len(parts) > 0 {
			return parts[0] + " · " + strings.Join(routeDetails, sep)
		}
		return strings.Join(routeDetails, sep)
	}
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}

func buildRoutingReason(routeSource, browserName, profileDir string, useProfile bool, rewriteKind, email string) string {
	var details []string
	if routeSource != "" {
		details = append(details, routeSource)
	}
	if browserName != "" {
		if useProfile && profileDir != "" {
			details = append(details, fmt.Sprintf("%s (%s)", browserName, profileDir))
		} else {
			details = append(details, browserName)
		}
	}
	switch rewriteKind {
	case "authuser":
		details = append(details, fmt.Sprintf("authuser=%s", email))
	case "account_chooser":
		details = append(details, fmt.Sprintf("AccountChooser for %s", email))
	}
	return strings.Join(details, "; ")
}

func EnrichEvent(ev *model.Event, cal *model.CalendarSource, cfg model.Config, accounts []model.DiscoveredAccount, defaultBinary string) {
	if ev == nil {
		return
	}
	accountEmail := ev.AccountEmail
	if strings.TrimSpace(accountEmail) == "" && cal != nil {
		accountEmail = cal.AccountEmail
	}
	if ev.Meeting == nil {
		ev.Meeting = ExtractMeetingLink("", "", ev.Location, ev.Description)
	} else {
		ev.Meeting = ExtractMeetingLink(ev.Meeting.URL, ev.Meeting.Source, ev.Location, ev.Description)
	}
	if ev.Meeting != nil && ev.Meeting.URL != "" {
		if plan, err := ResolveRoute(ev.Meeting.URL, accountEmail, cal, cfg, accounts, defaultBinary); err == nil {
			ev.Route = &plan
		}
	}
}

func ResolveEventOpenRoute(ev *model.Event, cal *model.CalendarSource, cfg model.Config, accounts []model.DiscoveredAccount, defaultBinary string) (model.RoutePlan, error) {
	if ev == nil {
		return model.RoutePlan{}, fmt.Errorf("event is nil")
	}
	target := strings.TrimSpace(ev.HTMLURL)
	if target == "" && ev.Meeting != nil {
		target = strings.TrimSpace(ev.Meeting.URL)
	}
	if target == "" {
		return model.RoutePlan{}, fmt.Errorf("event %q has no openable URL", ev.Title)
	}
	accountEmail := ev.AccountEmail
	if strings.TrimSpace(accountEmail) == "" && cal != nil {
		accountEmail = cal.AccountEmail
	}
	return ResolveRoute(target, accountEmail, cal, cfg, accounts, defaultBinary)
}

func Launch(plan model.RoutePlan) error {
	if len(plan.Command) == 0 {
		return fmt.Errorf("empty launch command")
	}
	if !IsSafeURL(plan.FinalURL) {
		return fmt.Errorf("unsafe final URL: %q", plan.FinalURL)
	}

	env := envWithoutBrowser(os.Environ())
	args := plan.Command

	if filepath.Base(args[0]) == "omarchy-cmd-browser-handoff" && len(args) >= 3 {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Env = env
		if err := cmd.Run(); err == nil {
			return nil
		}
		args = args[1:]
	}

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", args[0], err)
	}
	_ = cmd.Process.Release()
	return nil
}
