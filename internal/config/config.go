// Package config loads SchemaSync configuration from environment variables and optional YAML files.
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// DefaultMinQuietWindow is 14 days (336 hours).
const DefaultMinQuietWindow = 336 * time.Hour

// Config holds runtime configuration for SchemaSync.
type Config struct {
	DatabaseURL    string
	MinQuietWindow time.Duration
}

type fileConfig struct {
	DatabaseURL    string `yaml:"database_url"`
	MinQuietWindow string `yaml:"min_quiet_window"`
}

// Load reads configuration from an optional YAML file (if path is non-empty or
// SCHEMASYNC_CONFIG is set) and overrides values with environment variables.
func Load(path string) (Config, error) {
	cfg := Config{
		MinQuietWindow: DefaultMinQuietWindow,
	}

	if path == "" {
		path = os.Getenv("SCHEMASYNC_CONFIG")
	}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("read config %s: %w", path, err)
		}
		var fc fileConfig
		if err := yaml.Unmarshal(data, &fc); err != nil {
			return Config{}, fmt.Errorf("parse config %s: %w", path, err)
		}
		if fc.DatabaseURL != "" && os.Getenv("DATABASE_URL") == "" {
			return Config{}, fmt.Errorf("use DATABASE_URL environment variable instead of database_url in YAML")
		}
		if fc.MinQuietWindow != "" {
			d, err := time.ParseDuration(fc.MinQuietWindow)
			if err != nil {
				return Config{}, fmt.Errorf("parse min_quiet_window in %s: %w", path, err)
			}
			cfg.MinQuietWindow = d
		}
	}

	if v := os.Getenv("DATABASE_URL"); v != "" {
		cfg.DatabaseURL = v
	}
	if v := os.Getenv("MIN_QUIET_WINDOW"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("parse MIN_QUIET_WINDOW %q: %w", v, err)
		}
		cfg.MinQuietWindow = d
	}

	if cfg.MinQuietWindow <= 0 {
		return Config{}, fmt.Errorf("min_quiet_window must be positive, got %s", cfg.MinQuietWindow)
	}
	return cfg, nil
}
