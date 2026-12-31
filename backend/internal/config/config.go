package config

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
)

// Config holds runtime configuration for the ThinkTank Go backend.
type Config struct {
	Host        string
	Port        int
	DataDir     string
	SkillsDir   string
	Debug       bool
	UseKeychain bool
}

// Load parses command-line flags and environment variables into Config.
func Load() (*Config, error) {
	defaultDataDir := defaultAppDataDir()
	if envDir := os.Getenv("THINKTANK_DATA_DIR"); envDir != "" {
		defaultDataDir = envDir
	}
	defaultSkillsDir := os.Getenv("THINKTANK_SKILLS_DIR")

	cfg := &Config{}
	flag.StringVar(&cfg.Host, "host", "127.0.0.1", "HTTP server bind host")
	flag.IntVar(&cfg.Port, "port", 0, "HTTP server bind port (0 selects a random free port)")
	flag.StringVar(&cfg.DataDir, "data-dir", defaultDataDir, "Directory for SQLite database and attachments")
	flag.StringVar(&cfg.SkillsDir, "skills-dir", defaultSkillsDir, "Directory for globally installed agent skills (default: <data-dir>/skills)")
	flag.BoolVar(&cfg.Debug, "debug", false, "Enable debug mode")
	flag.BoolVar(&cfg.UseKeychain, "use-keychain", os.Getenv("THINKTANK_USE_KEYCHAIN") == "1", "Store the master encryption key in macOS Keychain (falls back to .secret.key)")
	flag.Parse()

	if cfg.SkillsDir == "" {
		cfg.SkillsDir = cfg.DefaultSkillsDir()
	}

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.AttachmentsDir(), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.QASandboxesDir(), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.SkillsDir, 0o755); err != nil {
		return nil, err
	}

	return cfg, nil
}

// DBPath returns the full path to the SQLite database file.
func (c *Config) DBPath() string {
	return filepath.Join(c.DataDir, "thinktank.db")
}

// AttachmentsDir returns the directory for local attachment storage.
func (c *Config) AttachmentsDir() string {
	return filepath.Join(c.DataDir, "attachments")
}

// QASandboxesDir returns the base directory for isolated per-specialist QA sandboxes.
func (c *Config) QASandboxesDir() string {
	return filepath.Join(c.DataDir, "qa_sandboxes")
}

// DefaultSkillsDir returns the default directory for globally installed skills under DataDir.
func (c *Config) DefaultSkillsDir() string {
	return filepath.Join(c.DataDir, "skills")
}

func defaultAppDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "./data"
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "ThinkTank")
	}
	return filepath.Join(home, ".thinktank")
}
