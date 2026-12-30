package apple

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultCalDAVURL = "https://caldav.icloud.com"
	EnvPassword      = "OMARCHY_CALENDAR_APPLE_PASSWORD"
)

type Credentials struct {
	AccountEmail string `json:"accountEmail"`
	Password     string `json:"password"`
	CalDAVURL    string `json:"caldavUrl,omitempty"`
}

func CredentialsPath(stateDir, accountEmail string) string {
	norm := strings.ToLower(strings.TrimSpace(accountEmail))
	sum := sha256.Sum256([]byte(norm))
	return filepath.Join(stateDir, "apple", hex.EncodeToString(sum[:16])+".json")
}

func SaveCredentials(stateDir string, creds Credentials) error {
	creds.AccountEmail = strings.ToLower(strings.TrimSpace(creds.AccountEmail))
	creds.CalDAVURL = strings.TrimSpace(creds.CalDAVURL)
	if creds.AccountEmail == "" {
		return errors.New("missing Apple account email")
	}
	if creds.Password == "" {
		return errors.New("missing Apple app-specific password")
	}

	path := CredentialsPath(stateDir, creds.AccountEmail)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create apple credentials directory: %w", err)
	}
	data, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return errors.New("marshal apple credentials failed")
	}
	if err := writeAtomicFile(path, data); err != nil {
		return fmt.Errorf("write apple credentials file: %w", err)
	}
	return nil
}

func LoadCredentials(stateDir, accountEmail string) (Credentials, error) {
	normEmail := strings.ToLower(strings.TrimSpace(accountEmail))
	if normEmail == "" {
		return Credentials{}, errors.New("missing Apple account email")
	}

	envPass := os.Getenv(EnvPassword)
	path := CredentialsPath(stateDir, normEmail)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && envPass != "" {
			return Credentials{
				AccountEmail: normEmail,
				Password:     envPass,
			}, nil
		}
		return Credentials{}, fmt.Errorf("read apple credentials for %q: %w", normEmail, err)
	}

	var creds Credentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return Credentials{}, fmt.Errorf("parse apple credentials for %q: invalid JSON", normEmail)
	}
	if creds.AccountEmail == "" {
		creds.AccountEmail = normEmail
	} else {
		creds.AccountEmail = strings.ToLower(strings.TrimSpace(creds.AccountEmail))
	}
	creds.CalDAVURL = strings.TrimSpace(creds.CalDAVURL)
	if envPass != "" {
		creds.Password = envPass
	}
	if creds.Password == "" {
		return Credentials{}, fmt.Errorf("missing Apple app-specific password for %q", normEmail)
	}
	return creds, nil
}

func writeAtomicFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
