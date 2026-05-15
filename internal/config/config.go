// Package config persists user state (HA URL, tokens, entity overrides, prefs)
// to %PROGRAMDATA%\HAPower\config.json so the tray (admin user) and the
// Windows service (LocalSystem) share the same file.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Config is the on-disk shape. Keep field names stable; add new ones with
// omitempty so older configs still load.
type Config struct {
	HomeAssistantURL string `json:"home_assistant_url,omitempty"`

	// RefreshToken is the HA refresh token from the OAuth flow.
	RefreshToken string `json:"refresh_token,omitempty"`

	// ClientID is the loopback URL we presented during the OAuth flow.
	ClientID string `json:"client_id,omitempty"`

	// HostSlug is the suffix appended to every entity_id. Defaults to a
	// slugified hostname on first run; user-editable on the settings page
	// for users with multiple PCs that share a hostname.
	HostSlug string `json:"host_slug,omitempty"`

	// SensorIntervalSec is how often sensor values are pushed to HA.
	// Buttons are event-driven; this only governs the sensor poller.
	SensorIntervalSec int `json:"sensor_interval_sec,omitempty"`

	// RunAtStartup mirrors the HKCU Run-key state for tray mode.
	// Ignored when ServiceMode is true.
	RunAtStartup bool `json:"run_at_startup,omitempty"`

	// ServiceMode is true when the Windows service is the active runtime.
	// Toggle on the settings page flips this and (un)installs the service.
	ServiceMode bool `json:"service_mode,omitempty"`
}

func (c *Config) Defaults() {
	if c.SensorIntervalSec <= 0 {
		c.SensorIntervalSec = 15
	}
}

// Path returns the absolute config-file path; the parent dir is created.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Dir returns the machine-wide config directory. On Windows that's
// %PROGRAMDATA%\HAPower; on other platforms (tests on Linux) it falls back
// to ~/.config/ha-power.
func Dir() (string, error) {
	if pd := os.Getenv("PROGRAMDATA"); pd != "" {
		return filepath.Join(pd, "HAPower"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "ha-power"), nil
}

var saveMu sync.Mutex

// Load reads the config from disk. A missing file returns an empty Config
// with defaults filled in.
func Load() (*Config, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c := &Config{}
			c.Defaults()
			return c, nil
		}
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	c.Defaults()
	return &c, nil
}

// Save writes config atomically (temp file + rename).
func Save(c *Config) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	p, err := Path()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
