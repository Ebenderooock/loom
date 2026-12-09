//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestManagedDescriptorPolicy(t *testing.T) {
	for _, tc := range []struct {
		name string
		sddl string
		dir  bool
		ok   bool
	}{
		{"directory", directorySDDL, true, true},
		{"file", fileSDDL, false, true},
		{"untrusted owner", "O:WDG:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;LS)", true, false},
		{"unprotected", "O:SYG:SYD:(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;LS)", true, false},
		{"everyone write", "O:SYG:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;WD)", true, false},
		{"excess service access", "O:SYG:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;LS)", true, false},
		{"deny ace", "O:SYG:SYD:P(D;OICI;FW;;;WD)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tc.sddl)
			if err != nil {
				t.Fatal(err)
			}
			if got := checkDescriptor(sd, tc.dir, !tc.dir, modifyAccess) == nil; got != tc.ok {
				t.Fatalf("checkDescriptor = %v, want %v", got, tc.ok)
			}
		})
	}
}

func TestInstallationAncestorDescriptorPolicy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sddl  string
		final bool
		ok    bool
	}{
		{"normal parent", "O:SYG:SYD:(A;;FA;;;SY)(A;;FA;;;BA)(A;;FRFX;;;BU)", true, true},
		{"untrusted owner", "O:WDG:SYD:(A;;FA;;;SY)(A;;FR;;;BU)", true, false},
		{"parent create denied", "O:SYG:SYD:(A;;FA;;;SY)(A;;0x2;;;BU)", true, false},
		{"ancestor delete-child denied", "O:SYG:SYD:(A;;FA;;;SY)(A;;0x40;;;BU)", false, false},
		{"ancestor write-attributes denied", "O:SYG:SYD:(A;;FA;;;SY)(A;;0x100;;;BU)", false, false},
		{"inherit-only ignored", "O:SYG:SYD:(A;OICIIO;FA;;;CO)(A;;FA;;;SY)", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tc.sddl)
			if err != nil {
				t.Fatal(err)
			}
			if got := checkInstallAncestorDescriptor(sd, tc.final) == nil; got != tc.ok {
				t.Fatalf("checkInstallAncestorDescriptor = %v, want %v", got, tc.ok)
			}
		})
	}
}

func TestInitializeRefusesExistingData(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "Loom")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(root, "sentinel")
	if err := os.WriteFile(sentinel, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setup(parent, true); !errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) {
		t.Fatalf("existing root must fail with collision, got %v", err)
	}
	b, err := os.ReadFile(sentinel)
	if err != nil || string(b) != "preserve" {
		t.Fatalf("existing data changed: %q, %v", b, err)
	}
}

func TestInitializeRefusesJunctionTarget(t *testing.T) {
	parent, target := t.TempDir(), t.TempDir()
	sentinel := filepath.Join(target, "sentinel")
	if err := os.WriteFile(sentinel, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(parent, "Loom")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if err := setup(parent, true); !errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) &&
		!errors.Is(err, windows.STATUS_REPARSE_POINT_ENCOUNTERED) {
		t.Fatalf("reparse point must be rejected, got %v", err)
	}
	b, err := os.ReadFile(sentinel)
	if err != nil || string(b) != "preserve" {
		t.Fatalf("reparse target changed: %q, %v", b, err)
	}
}

func TestVerifyRefusesUnsafeDirectoryACL(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "Loom")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}

	sentinel := filepath.Join(root, "sentinel")
	if err := os.WriteFile(sentinel, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setup(parent, false); err == nil || !strings.Contains(err.Error(), "data root:") {
		t.Fatalf("unmanaged directory ACL must be rejected, got %v", err)
	}
	if b, err := os.ReadFile(sentinel); err != nil || string(b) != "preserve" {
		t.Fatalf("verification changed data: %q, %v", b, err)
	}
}

func TestPinnedDirectoryCannotBeReplaced(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "held")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	handles, err := openParent(parent, false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeHandles(handles)
	h, err := openRelative(handles[len(handles)-1], "held", true, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(parent, "moved")); err == nil {
		_ = windows.CloseHandle(h)
		t.Fatal("directory was renamed while its handle was pinned")
	}
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(parent, "moved")); err != nil {
		t.Fatalf("rename after releasing handle: %v", err)
	}
}
