package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsMSIDefaultPaths(t *testing.T) {
	clearEnv(t)
	template, err := os.ReadFile(filepath.Join("..", "..", "..", "packaging", "windows", "loom-default.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(configDir, "loom.yaml")
	if err := os.WriteFile(configFile, template, 0o600); err != nil {
		t.Fatal(err)
	}
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(configDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(previous); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})
	cfg, err := Load(configFile)
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]string{
		"config": cfg.ConfigDir, "data": cfg.DataDir, "database": cfg.Storage.SQLite.Path,
	} {
		abs, err := filepath.Abs(got)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"config": configDir, "data": filepath.Join(root, "data"),
			"database": filepath.Join(root, "data", "loom.db"),
		}[name]
		if abs != want {
			t.Errorf("%s path = %q, want %q", name, abs, want)
		}
	}
	if cfg.HTTP.Addr != "127.0.0.1:1925" {
		t.Errorf("HTTP address = %q", cfg.HTTP.Addr)
	}
}
