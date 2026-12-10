//go:build !windows

package main

import (
	"context"
	"fmt"
)

func cmdTray(_ context.Context, _ []string) error {
	return fmt.Errorf("tray is Windows-only; use 'serve' on this platform")
}
