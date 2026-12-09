package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ebenderooock/loom/internal/kernel/config"
)

func TestTrayConfigUsesSeparateUserDataAndPreservesSettings(t *testing.T) {
	root := filepath.Join(t.TempDir(), "user's Loom")
	path, logPath, err := prepareTrayConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigDir != filepath.Join(root, "config") || cfg.DataDir != filepath.Join(root, "data") ||
		cfg.Storage.SQLite.Path != filepath.Join(root, "data", "loom.db") ||
		logPath != filepath.Join(root, "logs", "loom.log") || cfg.HTTP.Addr != "127.0.0.1:1925" {
		t.Fatalf("unexpected per-user configuration: %+v, log=%s", cfg, logPath)
	}
	custom := []byte("# user settings must survive\nhttp:\n  addr: '127.0.0.1:1926'\n")
	if err := os.WriteFile(path, custom, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := prepareTrayConfig(root); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || string(actual) != string(custom) {
		t.Fatalf("existing configuration changed: %q, %v", actual, err)
	}
}

func TestTrayConfigReportsInvalidExistingConfig(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config", "loom.yaml")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := prepareTrayConfig(root); err == nil {
		t.Fatal("expected error for configuration path occupied by a directory")
	}
}

func TestTrayURLUsesConfiguredAddressAndBase(t *testing.T) {
	for _, tc := range []struct{ addr, base, want string }{
		{":1925", "", "http://127.0.0.1:1925/"},
		{"0.0.0.0:1926", "/loom/", "http://127.0.0.1:1926/loom/"},
		{"[::]:1925", "", "http://[::1]:1925/"},
		{"192.168.1.20:1925", "/loom", "http://192.168.1.20:1925/loom/"},
	} {
		got, err := trayHTTPURL(tc.addr, tc.base)
		if err != nil || got != tc.want {
			t.Errorf("%s %s: got %q, %v; want %q", tc.addr, tc.base, got, err, tc.want)
		}
	}
	if _, err := trayHTTPURL("not-an-address", ""); err == nil {
		t.Fatal("expected invalid address error")
	}
}
