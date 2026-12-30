package routing

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

const (
	accountsCacheFileName = "accounts-cache.json"
	accountsCacheTTL      = 10 * time.Minute
)

type chromiumSpec struct {
	relDir string
	binary string
	name   string
}

var chromiumSpecs = []chromiumSpec{
	{relDir: "google-chrome", binary: "google-chrome-stable", name: "Google Chrome"},
	{relDir: "chromium", binary: "chromium", name: "Chromium"},
	{relDir: filepath.Join("BraveSoftware", "Brave-Browser"), binary: "brave", name: "Brave"},
	{relDir: filepath.Join("BraveSoftware", "Brave-Origin"), binary: "brave-origin", name: "Brave Origin"},
	{relDir: "microsoft-edge", binary: "microsoft-edge-stable", name: "Edge"},
	{relDir: "vivaldi", binary: "vivaldi-stable", name: "Vivaldi"},
}

var desktopToBinary = map[string]string{
	"google-chrome.desktop":         "google-chrome-stable",
	"google-chrome-stable.desktop":  "google-chrome-stable",
	"chromium.desktop":              "chromium",
	"brave-browser.desktop":         "brave",
	"brave.desktop":                 "brave",
	"brave-origin.desktop":          "brave-origin",
	"microsoft-edge.desktop":        "microsoft-edge-stable",
	"microsoft-edge-stable.desktop": "microsoft-edge-stable",
	"vivaldi-stable.desktop":        "vivaldi-stable",
	"vivaldi.desktop":               "vivaldi-stable",
	"firefox.desktop":               "firefox",
	"zen.desktop":                   "zen-browser",
	"zen-browser.desktop":           "zen-browser",
}

var binaryDisplayNames = map[string]string{
	"google-chrome-stable":  "Google Chrome",
	"chromium":              "Chromium",
	"brave":                 "Brave",
	"brave-origin":          "Brave Origin",
	"microsoft-edge-stable": "Edge",
	"vivaldi-stable":        "Vivaldi",
	"firefox":               "Firefox",
	"zen-browser":           "Zen",
}

func desktopIDToBinary(desktopID string) string {
	id := strings.ToLower(strings.TrimSpace(desktopID))
	if bin, ok := desktopToBinary[id]; ok {
		return bin
	}
	return ""
}

func browserDisplayName(binary string) string {
	base := filepath.Base(strings.TrimSpace(binary))
	if name, ok := binaryDisplayNames[base]; ok {
		return name
	}
	return base
}

func isChromiumBinary(binary string) bool {
	base := filepath.Base(strings.TrimSpace(binary))
	for _, spec := range chromiumSpecs {
		if spec.binary == base {
			return true
		}
	}
	return false
}

func envWithoutBrowser(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		if strings.HasPrefix(kv, "BROWSER=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func DetectDefaultBrowser() (desktopID string, binary string) {
	if id := parseMimeAppsDefaultHTTPS(defaultConfigRoot()); id != "" {
		if bin := desktopIDToBinary(id); bin != "" {
			return id, bin
		}
	}

	if path, err := exec.LookPath("omarchy-cmd-default-browser"); err == nil {
		cmd := exec.Command(path)
		cmd.Env = envWithoutBrowser(os.Environ())
		if out, err := cmd.Output(); err == nil {
			id := strings.TrimSpace(string(out))
			if id != "" && id != "omarchy-browser.desktop" {
				return id, desktopIDToBinary(id)
			}
		}
	}

	if path, err := exec.LookPath("xdg-settings"); err == nil {
		cmd := exec.Command(path, "get", "default-web-browser")
		cmd.Env = envWithoutBrowser(os.Environ())
		if out, err := cmd.Output(); err == nil {
			id := strings.TrimSpace(string(out))
			if id != "" && id != "omarchy-browser.desktop" {
				return id, desktopIDToBinary(id)
			}
		}
	}

	return "", ""
}

func firstDesktopEntry(raw string) string {
	for _, entry := range strings.Split(raw, ";") {
		entry = strings.TrimSpace(entry)
		if entry != "" && entry != "omarchy-browser.desktop" {
			return entry
		}
	}
	return ""
}

func parseMimeAppsDefaultHTTPS(configRoot string) string {
	if configRoot == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(configRoot, "mimeapps.list"))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	inSection := false
	var httpsID, httpID string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			inSection = line == "[Default Applications]"
			continue
		}
		if !inSection {
			continue
		}
		if httpsID == "" && strings.HasPrefix(line, "x-scheme-handler/https=") {
			httpsID = firstDesktopEntry(strings.TrimPrefix(line, "x-scheme-handler/https="))
			continue
		}
		if httpID == "" && strings.HasPrefix(line, "x-scheme-handler/http=") {
			httpID = firstDesktopEntry(strings.TrimPrefix(line, "x-scheme-handler/http="))
		}
	}
	if httpsID != "" {
		return httpsID
	}
	return httpID
}

func defaultConfigRoot() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return xdg
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config")
}

func DiscoverLocalAccounts() []model.DiscoveredAccount {
	_, defaultBin := DetectDefaultBrowser()
	return DiscoverAccounts(defaultConfigRoot(), defaultBin)
}

func DiscoverLocalAccountsCachedWithBrowser(stateDir, defaultBin string) []model.DiscoveredAccount {
	cachePath := ""
	if strings.TrimSpace(stateDir) != "" {
		cachePath = filepath.Join(stateDir, accountsCacheFileName)
	}
	return DiscoverAccountsCached(defaultConfigRoot(), defaultBin, cachePath)
}

func DiscoverLocalAccountsCached(stateDir string) []model.DiscoveredAccount {
	_, defaultBin := DetectDefaultBrowser()
	return DiscoverLocalAccountsCachedWithBrowser(stateDir, defaultBin)
}

type accountsCacheFile struct {
	Fingerprint string                    `json:"fingerprint"`
	UpdatedAt   time.Time                 `json:"updatedAt"`
	Accounts    []model.DiscoveredAccount `json:"accounts"`
}

func accountsFingerprint(configRoot, defaultBinary string) string {
	h := sha256.New()
	writePart := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	writePart(filepath.Clean(strings.TrimSpace(configRoot)))
	writePart(filepath.Base(strings.TrimSpace(defaultBinary)))

	type statEntry struct {
		relPath string
		size    int64
		modNano int64
	}
	var entries []statEntry
	statIfExists := func(relPath, fullPath string) {
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() {
			return
		}
		entries = append(entries, statEntry{
			relPath: filepath.ToSlash(relPath),
			size:    info.Size(),
			modNano: info.ModTime().UnixNano(),
		})
	}

	for _, spec := range chromiumSpecs {
		browserDir := filepath.Join(configRoot, spec.relDir)
		statIfExists(filepath.Join(spec.relDir, "Local State"), filepath.Join(browserDir, "Local State"))

		dirEntries, err := os.ReadDir(browserDir)
		if err != nil {
			continue
		}
		for _, de := range dirEntries {
			if !de.IsDir() && de.Type()&os.ModeSymlink == 0 {
				continue
			}
			rel := filepath.Join(spec.relDir, de.Name(), "Preferences")
			statIfExists(rel, filepath.Join(browserDir, de.Name(), "Preferences"))
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].relPath < entries[j].relPath
	})
	for _, e := range entries {
		writePart(e.relPath)
		writePart(strconv.FormatInt(e.size, 10))
		writePart(strconv.FormatInt(e.modNano, 10))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func writeAccountsCacheAtomic(cachePath string, payload accountsCacheFile) error {
	dir := filepath.Dir(cachePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".accounts-cache-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		cleanup()
		return err
	}
	return nil
}

func DiscoverAccountsCached(configRoot, defaultBinary, cachePath string) []model.DiscoveredAccount {
	if strings.TrimSpace(configRoot) == "" {
		return nil
	}
	cachePath = strings.TrimSpace(cachePath)
	if cachePath == "" {
		return DiscoverAccounts(configRoot, defaultBinary)
	}

	fp := accountsFingerprint(configRoot, defaultBinary)
	if data, err := os.ReadFile(cachePath); err == nil {
		var cached accountsCacheFile
		if json.Unmarshal(data, &cached) == nil && cached.Fingerprint == fp && !cached.UpdatedAt.IsZero() {
			if age := time.Since(cached.UpdatedAt); age >= 0 && age < accountsCacheTTL {
				return cached.Accounts
			}
		}
	}

	accounts := DiscoverAccounts(configRoot, defaultBinary)
	_ = writeAccountsCacheAtomic(cachePath, accountsCacheFile{
		Fingerprint: fp,
		UpdatedAt:   time.Now().UTC(),
		Accounts:    accounts,
	})
	return accounts
}

type localStateFile struct {
	Profile struct {
		LastUsed  string                         `json:"last_used"`
		InfoCache map[string]localStateInfoEntry `json:"info_cache"`
	} `json:"profile"`
}

type localStateInfoEntry struct {
	Name         string `json:"name"`
	UserName     string `json:"user_name"`
	HostedDomain string `json:"hosted_domain"`
}

type preferencesFile struct {
	AccountInfo []preferencesAccount `json:"account_info"`
}

type preferencesAccount struct {
	Email        string `json:"email"`
	HostedDomain string `json:"hd"`
}

func normalizeHostedDomain(hd string) string {
	trimmed := strings.TrimSpace(hd)
	if trimmed == "" || strings.EqualFold(trimmed, "NO_HOSTED_DOMAIN") {
		return ""
	}
	return strings.ToLower(trimmed)
}

func DiscoverAccounts(configRoot string, defaultBinary string) []model.DiscoveredAccount {
	if strings.TrimSpace(configRoot) == "" {
		return nil
	}
	var out []model.DiscoveredAccount
	defaultBase := filepath.Base(strings.TrimSpace(defaultBinary))

	for _, spec := range chromiumSpecs {
		browserDir := filepath.Join(configRoot, spec.relDir)
		stateData, err := os.ReadFile(filepath.Join(browserDir, "Local State"))
		if err != nil {
			continue
		}
		var state localStateFile
		if err := json.Unmarshal(stateData, &state); err != nil {
			continue
		}
		if len(state.Profile.InfoCache) == 0 {
			continue
		}

		profileDirs := make([]string, 0, len(state.Profile.InfoCache))
		for dir := range state.Profile.InfoCache {
			profileDirs = append(profileDirs, dir)
		}
		sort.Slice(profileDirs, func(i, j int) bool {
			if profileDirs[i] == "Default" {
				return true
			}
			if profileDirs[j] == "Default" {
				return false
			}
			return profileDirs[i] < profileDirs[j]
		})

		profileCount := len(profileDirs)
		isDefault := defaultBase != "" && spec.binary == defaultBase

		for _, dir := range profileDirs {
			info := state.Profile.InfoCache[dir]
			primaryEmail := strings.ToLower(strings.TrimSpace(info.UserName))

			type acctEntry struct {
				email        string
				hostedDomain string
			}
			var entries []acctEntry
			idxByEmail := make(map[string]int)
			addEntry := func(email, hd string) {
				normEmail := strings.TrimSpace(email)
				if normEmail == "" {
					return
				}
				key := strings.ToLower(normEmail)
				normHD := normalizeHostedDomain(hd)
				if idx, exists := idxByEmail[key]; exists {
					if entries[idx].hostedDomain == "" && normHD != "" {
						entries[idx].hostedDomain = normHD
					}
					return
				}
				idxByEmail[key] = len(entries)
				entries = append(entries, acctEntry{email: key, hostedDomain: normHD})
			}

			addEntry(info.UserName, info.HostedDomain)

			prefsData, err := os.ReadFile(filepath.Join(browserDir, dir, "Preferences"))
			if err == nil {
				var prefs preferencesFile
				if json.Unmarshal(prefsData, &prefs) == nil {
					for _, acc := range prefs.AccountInfo {
						addEntry(acc.Email, acc.HostedDomain)
					}
				}
			}

			accountCount := len(entries)
			for i, entry := range entries {
				isPrimary := false
				if primaryEmail != "" {
					isPrimary = entry.email == primaryEmail
				} else {
					isPrimary = i == 0
				}
				out = append(out, model.DiscoveredAccount{
					Email:           entry.email,
					HostedDomain:    entry.hostedDomain,
					Browser:         spec.binary,
					BrowserName:     spec.name,
					ProfileDir:      dir,
					ProfileName:     strings.TrimSpace(info.Name),
					IsPrimary:       isPrimary,
					ProfileCount:    profileCount,
					AccountCount:    accountCount,
					IsDefaultLaunch: isDefault,
				})
			}
		}
	}

	return out
}
