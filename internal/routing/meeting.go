package routing

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

var (
	urlExtractRe = regexp.MustCompile(`(?i)(?:https?|zoommtg|zoomus|slack|msteams|webex)://[^\s<>"]+`)
	safeSchemes  = map[string]bool{
		"https":   true,
		"http":    true,
		"zoommtg": true,
		"zoomus":  true,
		"slack":   true,
		"msteams": true,
		"webex":   true,
	}
	nativeSchemes = map[string]bool{
		"zoommtg": true,
		"zoomus":  true,
		"slack":   true,
		"msteams": true,
		"webex":   true,
	}
)

func UnwrapRedirectURL(raw string) string {
	current := strings.TrimSpace(raw)
	for range 3 {
		u, err := url.Parse(current)
		if err != nil {
			return current
		}
		host := strings.ToLower(u.Hostname())
		var target string
		switch {
		case (host == "www.google.com" || host == "google.com") && u.Path == "/url":
			q := u.Query()
			if v := strings.TrimSpace(q.Get("q")); v != "" {
				target = v
			} else if v := strings.TrimSpace(q.Get("url")); v != "" {
				target = v
			}
		case strings.HasSuffix(host, ".safelinks.protection.outlook.com"):
			target = strings.TrimSpace(u.Query().Get("url"))
		}
		if target == "" {
			return current
		}
		parsedTarget, err := url.Parse(target)
		if err != nil || parsedTarget.Scheme == "" {
			return current
		}
		if target == current {
			return current
		}
		current = target
	}
	return current
}

func IsSafeURL(raw string) bool {
	if raw == "" {
		return false
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if !safeSchemes[scheme] {
		return false
	}
	if u.User != nil {
		return false
	}
	if (scheme == "http" || scheme == "https") && u.Hostname() == "" {
		return false
	}
	return true
}

func isNativeScheme(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if nativeSchemes[scheme] {
		return scheme, true
	}
	return "", false
}

func ClassifyMeetingURL(raw string) *model.MeetingLink {
	unwrapped := UnwrapRedirectURL(raw)
	if !IsSafeURL(unwrapped) {
		return nil
	}
	u, err := url.Parse(unwrapped)
	if err != nil {
		return nil
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	path := u.Path
	pathLower := strings.ToLower(path)
	trimmedPath := strings.Trim(path, "/")

	switch scheme {
	case "zoommtg", "zoomus":
		return &model.MeetingLink{URL: unwrapped, Provider: "zoom", Label: "Zoom"}
	case "msteams":
		return &model.MeetingLink{URL: unwrapped, Provider: "teams", Label: "Microsoft Teams"}
	case "webex":
		return &model.MeetingLink{URL: unwrapped, Provider: "webex", Label: "Webex"}
	case "slack":
		return &model.MeetingLink{URL: unwrapped, Provider: "slack", Label: "Slack Huddle"}
	}

	switch {
	case host == "meet.google.com" && trimmedPath != "":
		return &model.MeetingLink{URL: unwrapped, Provider: "google-meet", Label: "Google Meet"}
	case (host == "zoom.us" || strings.HasSuffix(host, ".zoom.us")) && hasAnyPrefix(pathLower, "/j/", "/wc/join/", "/my/", "/s/", "/w/"):
		return &model.MeetingLink{URL: unwrapped, Provider: "zoom", Label: "Zoom"}
	case host == "teams.microsoft.com" && (strings.HasPrefix(pathLower, "/l/meetup-join/") || (strings.HasPrefix(pathLower, "/meet/") && strings.Trim(pathLower[len("/meet/"):], "/") != "")):
		return &model.MeetingLink{URL: unwrapped, Provider: "teams", Label: "Microsoft Teams"}
	case host == "teams.live.com" && strings.HasPrefix(pathLower, "/meet/"):
		return &model.MeetingLink{URL: unwrapped, Provider: "teams", Label: "Microsoft Teams"}
	case (host == "webex.com" || strings.HasSuffix(host, ".webex.com")) && hasAnyPrefix(pathLower, "/meet/", "/join/", "/wbxmjs/"):
		return &model.MeetingLink{URL: unwrapped, Provider: "webex", Label: "Webex"}
	case host == "app.slack.com" && strings.HasPrefix(pathLower, "/huddle/"):
		return &model.MeetingLink{URL: unwrapped, Provider: "slack", Label: "Slack Huddle"}
	case host == "meet.jit.si" && trimmedPath != "":
		return &model.MeetingLink{URL: unwrapped, Provider: "jitsi", Label: "Jitsi"}
	case host == "whereby.com" && trimmedPath != "":
		return &model.MeetingLink{URL: unwrapped, Provider: "whereby", Label: "Whereby"}
	case host == "meet.around.co" && trimmedPath != "":
		return &model.MeetingLink{URL: unwrapped, Provider: "around", Label: "Around"}
	case host == "tuple.app" && trimmedPath != "":
		return &model.MeetingLink{URL: unwrapped, Provider: "tuple", Label: "Tuple"}
	case host == "app.cal.com" && strings.HasPrefix(pathLower, "/video/"):
		return &model.MeetingLink{URL: unwrapped, Provider: "cal", Label: "Cal Video"}
	case host == "app.gather.town" && trimmedPath != "":
		return &model.MeetingLink{URL: unwrapped, Provider: "gather", Label: "Gather"}
	case (host == "chime.aws" || strings.HasSuffix(host, ".chime.aws")) && trimmedPath != "":
		return &model.MeetingLink{URL: unwrapped, Provider: "chime", Label: "Amazon Chime"}
	}

	return nil
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func stripTrailingPunctuation(raw string) string {
	return strings.TrimRight(raw, ").,>];'\"}")
}

func extractKnownMeetingFromText(text string, source string) *model.MeetingLink {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	matches := urlExtractRe.FindAllString(text, -1)
	for _, m := range matches {
		candidate := stripTrailingPunctuation(m)
		if link := ClassifyMeetingURL(candidate); link != nil {
			link.Source = source
			return link
		}
	}
	return nil
}

func ExtractMeetingLink(preferredURL string, preferredSource string, location string, description string) *model.MeetingLink {
	if pref := strings.TrimSpace(preferredURL); pref != "" {
		unwrapped := UnwrapRedirectURL(pref)
		if IsSafeURL(unwrapped) {
			source := strings.TrimSpace(preferredSource)
			if source == "" {
				source = "conferenceData"
			}
			if link := ClassifyMeetingURL(unwrapped); link != nil {
				link.Source = source
				return link
			}
			return &model.MeetingLink{
				URL:      unwrapped,
				Provider: "other",
				Label:    "Meeting",
				Source:   source,
			}
		}
	}

	if link := extractKnownMeetingFromText(location, "location"); link != nil {
		return link
	}
	if link := extractKnownMeetingFromText(description, "description"); link != nil {
		return link
	}
	return nil
}
