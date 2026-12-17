package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		t.Setenv("SCHEMASYNC_CONFIG", "")
		t.Setenv("DATABASE_URL", "")
		t.Setenv("MIN_QUIET_WINDOW", "")

		cfg, err := Load("")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.MinQuietWindow != 336*time.Hour {
			t.Fatalf("got %s, want 336h", cfg.MinQuietWindow)
		}
	})

	t.Run("yaml overridden by env", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(p, []byte("database_url: postgres://from-yaml\nmin_quiet_window: 48h\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DATABASE_URL", "postgres://from-env")
		t.Setenv("MIN_QUIET_WINDOW", "72h")

		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.DatabaseURL != "postgres://from-env" {
			t.Fatalf("DatabaseURL = %q, want postgres://from-env", cfg.DatabaseURL)
		}
		if cfg.MinQuietWindow != 72*time.Hour {
			t.Fatalf("MinQuietWindow = %s, want 72h", cfg.MinQuietWindow)
		}
	})

	t.Run("rejects non-positive min_quiet_window", func(t *testing.T) {
		t.Setenv("MIN_QUIET_WINDOW", "0s")
		if _, err := Load(""); err == nil {
			t.Fatal("expected error for 0s min_quiet_window")
		}
	})
}
