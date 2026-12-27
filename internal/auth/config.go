// Package auth holds profiles, stored credentials and sign-in.
package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// DefaultEndpoint is the platform's public API.
const DefaultEndpoint = "https://console.datadack.cloud"

// DefaultProfile is used when none is named.
const DefaultProfile = "default"

// Profile is one named set of settings. It holds no secret: the credential is
// in the store that CredentialStore names.
type Profile struct {
	Endpoint  string `json:"endpoint,omitempty"`
	AccountID string `json:"account_id,omitempty"`
	Output    string `json:"output,omitempty"`

	CredentialKind  string `json:"credential_kind,omitempty"`  // access_key | signing_key
	CredentialID    string `json:"credential_id,omitempty"`    // public part, safe to show
	CredentialStore string `json:"credential_store,omitempty"` // keychain | file
}

// Config is config.json.
type Config struct {
	Profiles map[string]*Profile `json:"profiles"`
	// AutoUpdate is on, notify or off; empty is on.
	AutoUpdate string `json:"auto_update,omitempty"`
}

var profileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// CheckProfileName refuses a name that could not be a file name.
func CheckProfileName(name string) error {
	if !profileName.MatchString(name) {
		return errors.New("a profile name is 1-64 letters, digits, - or _")
	}
	return nil
}

const (
	dirName    = ".ddc"
	oldDirName = ".datadack" // before 0.3.1
)

// Dir is the CLI's directory: $DATADACK_CONFIG_DIR, or ~/.ddc. Until MoveDir has
// moved it, that is the old one when there is one.
func Dir() (string, error) {
	if d := os.Getenv("DATADACK_CONFIG_DIR"); d != "" {
		return filepath.Abs(d)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding your home directory: %w", err)
	}
	dir, old := filepath.Join(home, dirName), filepath.Join(home, oldDirName)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		if st, err := os.Lstat(old); err == nil && st.IsDir() {
			return old, nil
		}
	}
	return dir, nil
}

// MoveDir renames the old directory, sign-ins included, to the new name. dir is
// what Dir returned. When it cannot, the old one stays in use.
func MoveDir(dir string) (string, bool) {
	if filepath.Base(dir) != oldDirName {
		return dir, false
	}
	to := filepath.Join(filepath.Dir(dir), dirName)
	if err := os.Rename(dir, to); err != nil {
		if _, err := os.Lstat(to); err == nil {
			return to, false // another command was first
		}
		return dir, false
	}
	return to, true
}

// LoadConfig reads config.json; a missing file is an empty config.
func LoadConfig(dir string) (*Config, error) {
	cfg := &Config{Profiles: map[string]*Profile{}}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", filepath.Join(dir, "config.json"), err)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]*Profile{}
	}
	return cfg, nil
}

// Save writes config.json atomically.
func (c *Config) Save(dir string) error { return SaveJSON(dir, "config.json", c) }

// SaveJSON writes a private file in the CLI's directory atomically.
func SaveJSON(dir, name string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := privateDir(dir); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, name), append(raw, '\n'))
}

// CheckEndpoint normalises an API address. Credentials travel to it, so it is
// https, or http to this machine only.
func CheckEndpoint(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("endpoint %q is not a URL such as %s", raw, DefaultEndpoint)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return "", errors.New("the endpoint is only a scheme and a host, such as " + DefaultEndpoint)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		host := u.Hostname()
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("the endpoint must use https (http is allowed only for localhost)")
		}
	default:
		return "", errors.New("the endpoint must use https")
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}
