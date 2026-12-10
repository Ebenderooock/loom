//go:build windows

package main

import (
	"errors"
	"os"
	"os/user"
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
		{"file with propagated duplicates", "O:SYG:SYD:AI(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x1301bf;;;LS)(A;ID;FA;;;SY)(A;ID;FA;;;BA)(A;ID;0x1301bf;;;LS)", false, true},
		{"file duplicates missing trustee", "O:SYG:SYD:AI(A;;FA;;;SY)(A;;FA;;;BA)(A;ID;FA;;;SY)(A;ID;FA;;;BA)", false, false},
		{"file duplicates with everyone", "O:SYG:SYD:AI(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x1301bf;;;LS)(A;ID;FA;;;WD)", false, false},
		{"directory duplicates", "O:SYG:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;LS)(A;OICI;FA;;;SY)", true, false},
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

func TestSelectedIdentityDescriptors(t *testing.T) {
	saved := serviceSID
	defer func() { serviceSID = saved }()
	for _, sid := range []string{
		"S-1-5-18", "S-1-5-19",
		"S-1-5-80-123-456-789-123-456", // virtual service SID shape
		"S-1-5-21-123-456-789-1001",    // real user SID shape
	} {
		serviceSID = sid
		for _, dir := range []bool{false, true} {
			sd, err := windows.SecurityDescriptorFromString(managedSDDL(dir))
			if err != nil {
				t.Fatal(err)
			}
			if err := checkDescriptor(sd, dir, !dir, modifyAccess); err != nil {
				t.Errorf("selected SID %s directory=%v: %v", sid, dir, err)
			}
			if sid != "S-1-5-19" {
				other, err := windows.SecurityDescriptorFromString(directorySDDL)
				if err != nil {
					t.Fatal(err)
				}
				if checkDescriptor(other, true, false, modifyAccess) == nil {
					t.Errorf("accepted LocalService ACL for selected SID %s", sid)
				}
			}
		}
	}
	sd, err := windows.SecurityDescriptorFromString("O:SYG:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;AU)")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkDescriptor(sd, true, false, readExecute); err != nil {
		t.Fatalf("shared read-only executable policy: %v", err)
	}
}

func TestResolveBuiltInServiceIdentity(t *testing.T) {
	for _, tc := range []struct {
		options installOptions
		kind    windows.WELL_KNOWN_SID_TYPE
	}{
		{installOptions{mode: "localservice", account: `NT AUTHORITY\LocalService`}, windows.WinLocalServiceSid},
		{installOptions{mode: "localsystem", account: "LocalSystem"}, windows.WinLocalSystemSid},
	} {
		t.Run(tc.options.mode, func(t *testing.T) {
			value, err := resolveServiceSID(tc.options)
			if err != nil {
				t.Fatal(err)
			}
			sid, err := windows.StringToSid(value)
			if err != nil {
				t.Fatal(err)
			}
			if !sid.IsWellKnown(tc.kind) {
				t.Fatalf("wrong service principal: %s", value)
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

func TestPreflightNewDataIsReadOnly(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "Loom")
	if err := preflightNewData(parent); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preflight created a data root or failed to inspect it: %v", err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(root, "sentinel")
	if err := os.WriteFile(sentinel, []byte("retained settings"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := preflightNewData(parent); err == nil || !strings.Contains(err.Error(), "back up and set aside") {
		t.Fatalf("expected actionable retained-data refusal, got %v", err)
	}
	b, err := os.ReadFile(sentinel)
	if err != nil || string(b) != "retained settings" {
		t.Fatalf("preflight modified existing data: %q, %v", b, err)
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

// Exercise the real NT API for both directory and file options. In particular,
// FILE_DIRECTORY_FILE | FILE_OPEN_NO_RECALL fails before any path/ACL policy
// checks, so testing only refusal paths or cross-compiling cannot catch it.
func TestOpenRelativeNativeOptions(t *testing.T) {
	parent := t.TempDir()
	handles, err := openParent(parent, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeHandles(handles) }()
	parentHandle := handles[len(handles)-1]
	for _, tc := range []struct {
		name string
		dir  bool
	}{
		{"directory", true},
		{"file", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Create with a nil descriptor to inherit the temporary directory's
			// ACL; this low-level API test does not require setting SYSTEM owner.
			h, err := openRelative(parentHandle, tc.name, tc.dir, true, false, nil)
			if err != nil {
				t.Fatalf("exclusive create: %v", err)
			}
			defer windows.CloseHandle(h)
			if err := checkObject(h, tc.dir); err != nil {
				t.Fatalf("created object: %v", err)
			}
			if !tc.dir {
				var written uint32
				if err := windows.WriteFile(h, []byte("preserve"), &written, nil); err != nil || written != 8 {
					t.Fatalf("write new file: wrote %d, error %v", written, err)
				}
			}
			duplicate, err := openRelative(parentHandle, tc.name, tc.dir, true, false, nil)
			if err == nil {
				windows.CloseHandle(duplicate)
				t.Fatal("exclusive create accepted an existing object")
			}
			if !errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) {
				t.Fatalf("exclusive create collision: %v", err)
			}
			existing, err := openRelative(parentHandle, tc.name, tc.dir, false, false, nil)
			if err != nil {
				t.Fatalf("open existing: %v", err)
			}
			defer windows.CloseHandle(existing)
			if err := checkObject(existing, tc.dir); err != nil {
				t.Fatalf("existing object: %v", err)
			}
			// Type enforcement must remain in the native open, not be relaxed
			// merely to avoid incompatible directory options.
			wrongType, err := openRelative(parentHandle, tc.name, !tc.dir, false, false, nil)
			if err == nil {
				windows.CloseHandle(wrongType)
				t.Fatal("native open accepted the wrong object type")
			}
		})
	}
	b, err := os.ReadFile(filepath.Join(parent, "file"))
	if err != nil || string(b) != "preserve" {
		t.Fatalf("reopening modified file: %q, %v", b, err)
	}
}

func TestResolveLocalDotAccount(t *testing.T) {
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	computer, err := windows.ComputerName()
	if err != nil {
		t.Fatal(err)
	}
	domain, name, ok := strings.Cut(current.Username, `\`)
	if !ok || !strings.EqualFold(domain, computer) {
		t.Skip("current user is not a local account")
	}
	got, err := resolveServiceSID(installOptions{mode: "existinguser", account: `.\` + name})
	if err != nil {
		t.Fatal(err)
	}
	if got != current.Uid {
		t.Fatalf("resolved %s, want %s", got, current.Uid)
	}
}
