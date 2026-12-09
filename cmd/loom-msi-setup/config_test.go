package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultMatchesPackagedTemplate(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "loom-default.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != defaultConfig {
		t.Fatal("embedded default differs from packaged template")
	}
}
