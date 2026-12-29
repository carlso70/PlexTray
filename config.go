package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	defaultServerURL    = "http://127.0.0.1:32400"
	defaultPollInterval = 10
	minPollInterval     = 3
	maxPollInterval     = 300
)

// Config holds persisted user settings for PlexTray.
type Config struct {
	ServerURL          string `json:"server_url"`
	Token              string `json:"token"`
	PollIntervalSec    int    `json:"poll_interval_sec"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify"`
}

func DefaultConfig() Config {
	return Config{
		ServerURL:       defaultServerURL,
		PollIntervalSec: defaultPollInterval,
	}
}

// ConfigPath returns the path to config.json.
// On Windows it sits beside PlexTray.exe; on Linux it prefers a portable
// config.json beside the binary if one already exists, otherwise
// $XDG_CONFIG_HOME/plextray/config.json (~/.config/plextray/config.json).
func ConfigPath() string {
	exe, err := os.Executable()
	local := "config.json"
	if err == nil {
		local = filepath.Join(filepath.Dir(exe), "config.json")
	}
	if runtime.GOOS != "linux" {
		return local
	}
	if _, statErr := os.Stat(local); statErr == nil {
		return local
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "plextray", "config.json")
	}
	return local
}

// Normalize cleans and bounds configuration fields.
func (c *Config) Normalize() {
	c.ServerURL = strings.TrimSpace(c.ServerURL)
	c.ServerURL = strings.TrimRight(c.ServerURL, "/")
	if c.ServerURL == "" {
		c.ServerURL = defaultServerURL
	} else {
		lower := strings.ToLower(c.ServerURL)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			c.ServerURL = "http://" + c.ServerURL
		}
	}
	c.Token = strings.TrimSpace(c.Token)
	if c.PollIntervalSec < minPollInterval {
		c.PollIntervalSec = defaultPollInterval
	}
	if c.PollIntervalSec > maxPollInterval {
		c.PollIntervalSec = maxPollInterval
	}
}

// LoadConfig reads config from disk; if missing, returns defaults and exists=false.
func LoadConfig(path string) (Config, bool, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, false, nil
		}
		return cfg, false, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig(), true, err
	}
	cfg.Normalize()
	return cfg, true, nil
}

// SaveConfig atomically writes config JSON to disk.
func SaveConfig(path string, cfg Config) error {
	cfg.Normalize()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Fallback overwrite on Windows if destination exists.
		_ = os.Remove(tmp)
		return os.WriteFile(path, data, 0o600)
	}
	return nil
}
