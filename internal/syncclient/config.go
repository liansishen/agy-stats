package syncclient

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"agy-stats/internal/source"
	"agy-stats/internal/syncproto"
)

// Config holds persisted user settings and multi-device sync configuration.
type Config struct {
	DataDir string `json:"data_dir"`

	SyncEnabled  bool   `json:"sync_enabled"`
	ServerURL    string `json:"server_url"`
	Token        string `json:"token"`
	DeviceID     string `json:"device_id"`
	DeviceName   string `json:"device_name"`
	SyncMetadata bool   `json:"sync_metadata"`

	ThemeMode               int  `json:"theme_mode"`
	RefreshMode             int  `json:"refresh_mode"`
	TPSMode                 int  `json:"tps_mode"`
	IncludeSubagent         bool `json:"include_subagent"`
	IncludeInterruptedSpeed bool `json:"include_interrupted_speed"`
}

func DefaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "agy-stats", "config.json")
}

func DefaultMirrorCachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "agy-stats", "sync-mirror-v1.gob")
}

func DefaultConfig(defaultDataDir string) Config {
	if strings.TrimSpace(defaultDataDir) == "" {
		defaultDataDir = source.DefaultDataDir()
	}
	devID := source.ReadInstallationID(defaultDataDir)
	if devID == "" {
		devID = uuid.NewString()
	}
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "My-PC"
	}
	return Config{
		DataDir:                 defaultDataDir,
		SyncEnabled:             false,
		ServerURL:               "",
		Token:                   "",
		DeviceID:                devID,
		DeviceName:              host,
		SyncMetadata:            true, // default enabled per user preference
		ThemeMode:               0,
		RefreshMode:             1, // 5s
		TPSMode:                 0, // weighted
		IncludeSubagent:         true,
		IncludeInterruptedSpeed: false,
	}
}

func LoadConfig(path, defaultDataDir string) Config {
	cfg := DefaultConfig(defaultDataDir)
	if strings.TrimSpace(path) == "" {
		return cfg
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return DefaultConfig(defaultDataDir)
	}
	cfg.Normalize(defaultDataDir)
	return cfg
}

func (c *Config) Normalize(defaultDataDir string) {
	if strings.TrimSpace(c.DataDir) == "" {
		if defaultDataDir != "" {
			c.DataDir = defaultDataDir
		} else {
			c.DataDir = source.DefaultDataDir()
		}
	}
	c.ServerURL = syncproto.NormalizeServerURL(c.ServerURL)
	c.Token = strings.TrimSpace(c.Token)
	c.DeviceID = strings.TrimSpace(c.DeviceID)
	if c.DeviceID == "" {
		c.DeviceID = source.ReadInstallationID(c.DataDir)
		if c.DeviceID == "" {
			c.DeviceID = uuid.NewString()
		}
	}
	c.DeviceName = strings.TrimSpace(c.DeviceName)
	if c.DeviceName == "" {
		if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
			c.DeviceName = strings.TrimSpace(host)
		} else {
			c.DeviceName = c.DeviceID
		}
	}
	if c.ThemeMode < 0 || c.ThemeMode > 2 {
		c.ThemeMode = 0
	}
	if c.RefreshMode < 0 || c.RefreshMode > 3 {
		c.RefreshMode = 1
	}
	if c.TPSMode < 0 || c.TPSMode > 1 {
		c.TPSMode = 0
	}
}

func SaveConfig(path string, cfg Config) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	cfg.Normalize("")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
