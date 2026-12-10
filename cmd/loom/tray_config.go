package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func prepareTrayConfig(root string) (string, string, error) {
	if !filepath.IsAbs(root) {
		return "", "", fmt.Errorf("tray data directory must be absolute")
	}
	configDir := filepath.Join(root, "config")
	dataDir := filepath.Join(root, "data")
	logDir := filepath.Join(root, "logs")
	for _, path := range []string{configDir, dataDir, logDir} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return "", "", fmt.Errorf("create tray directory: %w", err)
		}
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	content := fmt.Sprintf(`config_dir: %s
data_dir: %s
http:
  addr: '127.0.0.1:1925'
storage:
  engine: sqlite
  sqlite:
    path: %s
log:
  level: info
  format: json
`, quote(configDir), quote(dataDir), quote(filepath.Join(dataDir, "loom.db")))
	configPath := filepath.Join(configDir, "loom.yaml")
	file, err := os.OpenFile(configPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- fixed loom.yaml under the per-user tray config directory
	switch {
	case errors.Is(err, os.ErrExist):
		if _, err := os.ReadFile(configPath); err != nil { // #nosec G304 -- same fixed per-user tray configuration path
			return "", "", fmt.Errorf("read existing tray configuration: %w", err)
		}
	case err != nil:
		return "", "", fmt.Errorf("create tray configuration: %w", err)
	default:
		_, writeErr := file.WriteString(content)
		closeErr := file.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			return "", "", fmt.Errorf("write tray configuration: %w", err)
		}
	}
	return configPath, filepath.Join(logDir, "loom.log"), nil
}

func trayHTTPURL(addr, base string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return "", fmt.Errorf("invalid tray HTTP listen address %q", addr)
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(host, port), Path: strings.TrimRight(base, "/") + "/"}
	return u.String(), nil
}
