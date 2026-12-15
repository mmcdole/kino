package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Environment-only nested keys must participate in config unmarshaling.
func TestEnvVarOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", home)
	t.Setenv("KINO_SERVER_TOKEN", "env-token")
	t.Setenv("KINO_LOGGING_LEVEL", "DEBUG")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Token != "env-token" {
		t.Fatalf("KINO_SERVER_TOKEN ignored: token = %q", cfg.Server.Token)
	}
	if cfg.Logging.Level != "DEBUG" {
		t.Fatalf("KINO_LOGGING_LEVEL ignored: level = %q", cfg.Logging.Level)
	}
}

// TestLoadConfigGeneratesDeviceID verifies that an already-configured install
// without a device_id (pre-existing config.yaml) gets a unique ID generated
// and persisted, so the ID stays stable across runs.
func TestLoadConfigGeneratesDeviceID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", home) // windows

	configDir := filepath.Join(home, ".config", "kino")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	existing := `server:
  type: "jellyfin"
  url: "http://localhost:8096"
  token: "abc123"
  user_id: "user1"
`
	configFile := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(configFile, []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Server.DeviceID == "" {
		t.Fatal("expected device ID to be generated")
	}
	if cfg.Server.DeviceID == "kino-tui-client" {
		t.Fatal("device ID should be unique, not the legacy shared ID")
	}
	if !strings.HasPrefix(cfg.Server.DeviceID, "kino-") {
		t.Fatalf("unexpected device ID format: %q", cfg.Server.DeviceID)
	}

	// Must be persisted so the same ID is used on the next run
	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), cfg.Server.DeviceID) {
		t.Fatalf("device ID %q not persisted to config file:\n%s", cfg.Server.DeviceID, data)
	}

	// Existing credentials must survive the rewrite
	if !strings.Contains(string(data), "abc123") {
		t.Fatalf("token lost when persisting device ID:\n%s", data)
	}

	// The config file contains the token: it must not be world-readable,
	// including files with permissive modes.
	info, err := os.Stat(configFile)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config file mode = %o, want 600", perm)
	}
}

// Signing out clears credentials in the file that was loaded, and keeps the
// device ID and unrelated settings.
func TestClearServerKeepsOtherSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", home)
	dir := filepath.Join(home, ".config", "kino")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.yaml")
	existing := "server:\n  url: http://x\n  token: secret\n  device_id: kino-1\nplayer:\n  command: mpv\n"
	if err := os.WriteFile(file, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := loaded.ClearServer(); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Token != "" || cfg.Server.URL != "" {
		t.Fatalf("credentials survived sign-out: %+v", cfg.Server)
	}
	if cfg.Server.DeviceID != "kino-1" || cfg.Player.Command != "mpv" {
		t.Fatalf("sign-out lost settings: %+v", cfg)
	}
}

func TestEnvVarBoolOverridesAndCWDConfigSaveBack(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", home)
	t.Setenv("KINO_UI_SHOW_WATCH_STATUS", "false")
	t.Setenv("KINO_UI_SHOW_LIBRARY_COUNTS", "true")
	t.Chdir(work)

	cwdFile := filepath.Join(work, "config.yaml")
	initial := "server:\n  type: kivo\n  url: http://kivo.local\n  token: secret-tok-123\n  device_id: dev-1\nplayer:\n  command: mpv\n  args:\n    - --no-terminal\n"
	if err := os.WriteFile(cwdFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.UI.ShowWatchStatus {
		t.Fatal("KINO_UI_SHOW_WATCH_STATUS=false ignored")
	}
	if !cfg.UI.ShowLibraryCounts {
		t.Fatal("KINO_UI_SHOW_LIBRARY_COUNTS=true ignored")
	}
	if len(cfg.Player.Args) != 1 || cfg.Player.Args[0] != "--no-terminal" {
		t.Fatalf("player args = %v", cfg.Player.Args)
	}

	if err := cfg.ClearServer(); err != nil {
		t.Fatalf("ClearServer: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "kino", "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("expected ClearServer to write back to ./config.yaml, not default dir")
	}
	data, err := os.ReadFile(cwdFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret-tok-123") {
		t.Fatalf("token still present in ./config.yaml:\n%s", data)
	}
}

// Persisting a missing device_id on Load must not write ephemeral KINO_*
// environment overrides into config.yaml.
func TestDeviceIDPersistenceDoesNotWriteEnvOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", home)
	t.Setenv("KINO_SERVER_TOKEN", "ephemeral-env-token")
	t.Setenv("KINO_LOGGING_LEVEL", "DEBUG")

	dir := filepath.Join(home, ".config", "kino")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.yaml")
	existing := "server:\n  type: jellyfin\n  url: http://localhost:8096\n  token: disk-token\nlogging:\n  level: INFO\n"
	if err := os.WriteFile(file, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Token != "ephemeral-env-token" || cfg.Logging.Level != "DEBUG" {
		t.Fatalf("env overrides not applied in memory: %+v", cfg)
	}
	if cfg.Server.DeviceID == "" {
		t.Fatal("device ID not generated")
	}

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if strings.Contains(content, "ephemeral-env-token") || strings.Contains(content, "DEBUG") {
		t.Fatalf("transient env overrides leaked into config.yaml:\n%s", content)
	}
	if !strings.Contains(content, "disk-token") || !strings.Contains(content, cfg.Server.DeviceID) {
		t.Fatalf("disk token or generated device ID missing:\n%s", content)
	}
}

func TestThemePath(t *testing.T) {
	cfg := Config{}
	if got := cfg.ThemePath(); got != filepath.Join(defaultConfigPath(), "theme.yaml") {
		t.Fatalf("default theme path = %q", got)
	}
	cfg.path = filepath.Join("local", "config.yml")
	if got := cfg.ThemePath(); got != filepath.Join("local", "theme.yaml") {
		t.Fatalf("local theme path = %q", got)
	}
}
