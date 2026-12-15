// Package config loads and saves Kino settings and applies environment overrides.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// Config holds all application configuration.
type Config struct {
	Server  ServerConfig  `yaml:"server"`
	Player  PlayerConfig  `yaml:"player"`
	UI      UIConfig      `yaml:"ui"`
	Menu    MenuConfig    `yaml:"menu,omitempty"`
	Logging LoggingConfig `yaml:"logging"`

	path string // the file Load read; Save writes back to it
}

// ServerType identifies which kind of media server is configured.
type ServerType string

const (
	Plex     ServerType = "plex"
	Jellyfin ServerType = "jellyfin"
	Kivo     ServerType = "kivo"
)

// ServerConfig holds media server configuration.
type ServerConfig struct {
	Type     ServerType `yaml:"type"`                // "plex", "jellyfin" or "kivo"
	URL      string     `yaml:"url"`                 // Server URL
	Token    string     `yaml:"token"`               // Plex token, Jellyfin API key or Kivo session token
	UserID   string     `yaml:"user_id,omitempty"`   // Jellyfin and Kivo
	Username string     `yaml:"username,omitempty"`  // Jellyfin and Kivo (display)
	DeviceID string     `yaml:"device_id,omitempty"` // Unique per-install device identifier
}

// PlayerConfig holds media player configuration.
type PlayerConfig struct {
	Command   string   `yaml:"command,omitempty"`
	Args      []string `yaml:"args,omitempty"`
	StartFlag string   `yaml:"start_flag,omitempty"` // e.g., "--start=%d" or "--start-time=%d"
}

// MenuConfig holds launcher mode (kino pick) configuration.
type MenuConfig struct {
	Command []string `yaml:"command,omitempty"` // dmenu-style launcher argv, e.g. ["fuzzel", "--dmenu"]; detected when empty
}

// UIConfig holds UI configuration.
type UIConfig struct {
	ShowWatchStatus   bool `yaml:"show_watch_status"`   // Mark watched and in-progress items
	ShowLibraryCounts bool `yaml:"show_library_counts"` // Show known library item counts, independently of loading activity
}

// LoggingConfig holds logging configuration.
type LoggingConfig struct {
	File  string `yaml:"file"`
	Level string `yaml:"level"`
}

// Load reads the config file from the default directory or the working
// directory, applies KINO_* environment overrides, and remembers the file so
// Save writes back to the same place.
func Load() (*Config, error) {
	cfg := defaultConfig()

	if file := findConfigFile(); file != "" {
		cfg.path = file
		data, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("error reading config file: %w", err)
		}
		// Credentials require private permissions even when the file exists.
		_ = os.Chmod(file, 0o600)
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("error parsing config: %w", err)
		}
		// Persist a generated device ID for already-configured installs before
		// applying transient KINO_* env overrides, so env values are never
		// written back to config.yaml.
		if cfg.Server.DeviceID == "" && os.Getenv("KINO_SERVER_DEVICE_ID") == "" {
			cfg.Server.DeviceID = generateDeviceID()
			if err := cfg.Save(); err != nil {
				return nil, fmt.Errorf("failed to save device ID: %w", err)
			}
		}
	}

	if err := applyEnv(cfg); err != nil {
		return nil, fmt.Errorf("error parsing config: %w", err)
	}

	// Ensure fresh installs (no config file yet) also have a unique device ID
	// ready for setup. Media servers (Jellyfin in particular) revoke tokens
	// when another login reuses the same device ID.
	if cfg.Server.DeviceID == "" {
		cfg.Server.DeviceID = generateDeviceID()
	}

	return cfg, nil
}

// Save writes the configuration back to the file it was loaded from (a
// ./config.yaml stays in place instead of forking a stale copy into the
// default path), or to the default path for fresh installs.
func (c *Config) Save() error {
	file := c.path
	if file == "" {
		dir := defaultConfigPath()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("failed to create config directory: %w", err)
		}
		file = filepath.Join(dir, "config.yaml")
		c.path = file
	}

	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("failed to encode config: %w", err)
	}
	// The config file contains the server token: never world-readable.
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}
	_ = os.Chmod(file, 0o600)
	return nil
}

// ClearServer removes the server and credentials, keeping the device ID and
// all other settings, and saves the result.
func (c *Config) ClearServer() error {
	c.Server = ServerConfig{DeviceID: c.Server.DeviceID}
	return c.Save()
}

// IsConfigured returns true if the server URL and token are set.
func (c *Config) IsConfigured() bool {
	return c.Server.URL != "" && c.Server.Token != ""
}

// defaultConfig returns the default configuration.
func defaultConfig() *Config {
	return &Config{
		UI: UIConfig{
			ShowWatchStatus:   true,
			ShowLibraryCounts: false,
		},
		Logging: LoggingConfig{
			File:  defaultLogPath(),
			Level: "INFO",
		},
	}
}

// defaultLogPath returns the default log file path for the current OS
func defaultLogPath() string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(os.Getenv("APPDATA"), "kino", "kino.log")
	default:
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".local", "share", "kino", "kino.log")
	}
}

// ThemePath locates the optional theme beside the active config file.
func (c *Config) ThemePath() string {
	dir := defaultConfigPath()
	if c.path != "" {
		dir = filepath.Dir(c.path)
	}
	return filepath.Join(dir, "theme.yaml")
}

// defaultConfigPath returns the default config file path for the current OS
func defaultConfigPath() string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(os.Getenv("APPDATA"), "kino")
	default:
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".config", "kino")
	}
}

// findConfigFile locates an existing config file in the default directory or
// the working directory.
func findConfigFile() string {
	for _, dir := range []string{defaultConfigPath(), "."} {
		for _, name := range []string{"config.yaml", "config.yml"} {
			p := filepath.Join(dir, name)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p
			}
		}
	}
	return ""
}

func applyEnv(cfg *Config) error {
	setString := func(env string, dst *string) {
		if v, ok := os.LookupEnv(env); ok && v != "" {
			*dst = v
		}
	}
	setBool := func(env string, dst *bool) error {
		v, ok := os.LookupEnv(env)
		if !ok || v == "" {
			return nil
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid %s=%q: %w", env, v, err)
		}
		*dst = b
		return nil
	}

	if v, ok := os.LookupEnv("KINO_SERVER_TYPE"); ok && v != "" {
		cfg.Server.Type = ServerType(v)
	}
	setString("KINO_SERVER_URL", &cfg.Server.URL)
	setString("KINO_SERVER_TOKEN", &cfg.Server.Token)
	setString("KINO_SERVER_USER_ID", &cfg.Server.UserID)
	setString("KINO_SERVER_USERNAME", &cfg.Server.Username)
	setString("KINO_SERVER_DEVICE_ID", &cfg.Server.DeviceID)
	setString("KINO_PLAYER_COMMAND", &cfg.Player.Command)
	setString("KINO_PLAYER_START_FLAG", &cfg.Player.StartFlag)
	setString("KINO_LOGGING_FILE", &cfg.Logging.File)
	setString("KINO_LOGGING_LEVEL", &cfg.Logging.Level)
	if err := setBool("KINO_UI_SHOW_WATCH_STATUS", &cfg.UI.ShowWatchStatus); err != nil {
		return err
	}
	if err := setBool("KINO_UI_SHOW_LIBRARY_COUNTS", &cfg.UI.ShowLibraryCounts); err != nil {
		return err
	}
	return nil
}

// generateDeviceID returns a random unique identifier for this install
func generateDeviceID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		// Entropy failure permits authentication with a shared device ID.
		return "kino-tui-client"
	}
	return "kino-" + hex.EncodeToString(buf)
}
