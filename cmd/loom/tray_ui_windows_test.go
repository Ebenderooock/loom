//go:build windows

package main

import (
	"bytes"
	"image/png"
	"testing"
)

func TestTrayLoomIcon(t *testing.T) {
	image, err := png.Decode(bytes.NewReader(trayIconPNG))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, alpha := image.At(0, 0).RGBA(); alpha != 0 {
		t.Fatal("tray logo must retain a transparent background")
	}
	icon, err := loadTrayIcon()
	if err != nil {
		t.Fatal(err)
	}
	result, _, err := trayUser32.NewProc("DestroyIcon").Call(uintptr(icon))
	if result == 0 {
		t.Fatalf("release Loom tray icon: %v", err)
	}
}
