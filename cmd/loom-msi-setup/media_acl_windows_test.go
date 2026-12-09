//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func testNamedSD(t *testing.T, path string) *windows.SECURITY_DESCRIPTOR {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, readControl)
	if err != nil {
		t.Fatal(err)
	}
	return sd
}

func testMediaHandles(t *testing.T, path string, grant bool) []windows.Handle {
	t.Helper()
	parents, err := openParent(filepath.Dir(path), false)
	if err != nil {
		t.Fatal(err)
	}
	h, err := openMediaRelative(parents[len(parents)-1], filepath.Base(path), true, grant)
	if err != nil {
		closeHandles(parents)
		t.Fatal(err)
	}
	return append(parents, h)
}

func aclBytes(t *testing.T, sd *windows.SECURITY_DESCRIPTOR) [][]byte {
	t.Helper()
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	var result [][]byte
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			t.Fatal(err)
		}
		result = append(result, bytes.Clone(unsafe.Slice((*byte)(unsafe.Pointer(ace)), int(ace.Header.AceSize))))
	}
	return result
}

func TestMediaGrantPreservesDescriptorAndIsIdempotent(t *testing.T) {
	for _, dir := range []bool{false, true} {
		sd, err := windows.SecurityDescriptorFromString("O:SYG:BAD:PAI(A;;FA;;;SY)(A;;FA;;;BA)(A;OICIID;FR;;;BU)")
		if err != nil {
			t.Fatal(err)
		}
		before := sd.String()
		updated, changed, err := mediaDescriptorWithGrant(sd, dir)
		if err != nil || !changed {
			t.Fatalf("grant: changed=%v err=%v", changed, err)
		}
		if sd.String() != before {
			t.Fatal("grant builder mutated original descriptor")
		}
		for _, getSID := range []func(*windows.SECURITY_DESCRIPTOR) (*windows.SID, bool, error){
			(*windows.SECURITY_DESCRIPTOR).Owner, (*windows.SECURITY_DESCRIPTOR).Group,
		} {
			old, _, _ := getSID(sd)
			now, _, _ := getSID(updated)
			if old.String() != now.String() {
				t.Fatal("owner or group changed")
			}
		}
		oldControl, _, _ := sd.Control()
		newControl, _, _ := updated.Control()
		if oldControl != newControl {
			t.Fatalf("DACL control changed: %#x => %#x", oldControl, newControl)
		}
		old, now := aclBytes(t, sd), aclBytes(t, updated)
		if len(now) != len(old)+1 {
			t.Fatal("expected exactly one added ACE")
		}
		for i, raw := range old {
			index := i
			if i >= 2 { // New explicit allow must precede inherited ACEs.
				index++
			}
			if !bytes.Equal(raw, now[index]) {
				t.Fatal("existing ACE was rewritten")
			}
		}
		if again, changed, err := mediaDescriptorWithGrant(updated, dir); err != nil || changed || again.String() != updated.String() {
			t.Fatalf("grant not idempotent: changed=%v err=%v", changed, err)
		}
	}
	for _, sddl := range []string{"D:NO_ACCESS_CONTROL", "D:(D;;FW;;;WD)(A;;FA;;;SY)"} {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := mediaDescriptorWithGrant(sd, true); err == nil {
			t.Fatalf("accepted unsafe ACL %s", sddl)
		}
	}
}

func TestExistingMediaTreeReceivesScopedGrant(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	child := filepath.Join(root, "Season")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(child, "episode.mkv")
	if err := os.WriteFile(file, []byte("media sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideBefore := testNamedSD(t, outside).String()
	handles := testMediaHandles(t, root, true)
	defer closeHandles(handles)
	plan, err := snapshotMedia(handles[len(handles)-1:], true)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.close()
	if len(plan) != 3 {
		t.Fatalf("expected folder, child folder and file; got %d", len(plan))
	}
	if err := plan.apply(true); err != nil {
		t.Fatal(err)
	}
	for _, node := range plan {
		got, err := windows.GetSecurityInfo(node.handle, windows.SE_FILE_OBJECT, readControl)
		if err != nil {
			t.Fatal(err)
		}
		if _, changed, err := mediaDescriptorWithGrant(got, node.dir); err != nil || changed {
			t.Fatalf("selected object lacks grant: changed=%v err=%v", changed, err)
		}
	}
	if testNamedSD(t, outside).String() != outsideBefore {
		t.Fatal("grant affected an unapproved sibling")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "media sentinel" {
		t.Fatalf("media contents changed: %q, %v", data, err)
	}
}

func TestMediaNativeSetterDoesNotPropagate(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	child := filepath.Join(root, "existing.txt")
	if err := os.WriteFile(child, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	childBefore, outsideBefore := testNamedSD(t, child).String(), testNamedSD(t, outside).String()
	// If symlinks are available, also prove the setter does not follow them.
	_ = os.Symlink(outside, filepath.Join(root, "linked"))
	handles := testMediaHandles(t, root, true)
	defer closeHandles(handles)
	h := handles[len(handles)-1]
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, readControl)
	if err != nil {
		t.Fatal(err)
	}
	updated, _, err := mediaDescriptorWithGrant(sd, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := setMediaDACL(h, updated); err != nil {
		t.Fatal(err)
	}
	if testNamedSD(t, child).String() != childBefore || testNamedSD(t, outside).String() != outsideBefore {
		t.Fatal("native object-only ACL write propagated to existing children or a linked target")
	}
	future := filepath.Join(root, "future.txt")
	if err := os.WriteFile(future, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := mediaDescriptorWithGrant(testNamedSD(t, future), false); err != nil || changed {
		t.Fatalf("new child did not inherit grant: changed=%v err=%v", changed, err)
	}
}

func TestMediaSnapshotRejectsHardlinksWithoutChangingACLs(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	victim := filepath.Join(outside, "unapproved.txt")
	if err := os.WriteFile(victim, []byte("outside sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(victim, filepath.Join(root, "linked.txt")); err != nil {
		t.Fatal(err)
	}
	before, rootBefore := testNamedSD(t, victim).String(), testNamedSD(t, root).String()
	handles := testMediaHandles(t, root, true)
	defer closeHandles(handles)
	if plan, err := snapshotMedia(handles[len(handles)-1:], true); err == nil {
		plan.close()
		t.Fatal("snapshot accepted hardlinked media")
	}
	if testNamedSD(t, victim).String() != before || testNamedSD(t, root).String() != rootBefore {
		t.Fatal("refused hardlink scan changed ACLs")
	}
}

func TestMediaSnapshotRejectsReparseAndLateTreeChanges(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	before := testNamedSD(t, outside).String()
	link := filepath.Join(root, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	handles := testMediaHandles(t, root, true)
	defer closeHandles(handles)
	if plan, err := snapshotMedia(handles[len(handles)-1:], true); err == nil {
		plan.close()
		t.Fatal("snapshot accepted a reparse point")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	plan, err := snapshotMedia(handles[len(handles)-1:], true)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.close()
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err := plan.apply(true); err == nil {
		t.Fatal("grant accepted tree changed after snapshot")
	}
	if testNamedSD(t, outside).String() != before {
		t.Fatal("reparse target ACL changed")
	}
}

func TestMediaRejectsHardlinkAddedAfterSnapshot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	file := filepath.Join(root, "approved.mkv")
	if err := os.WriteFile(file, []byte("approved media"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, rootBefore := testNamedSD(t, file).String(), testNamedSD(t, root).String()
	handles := testMediaHandles(t, root, true)
	defer closeHandles(handles)
	plan, err := snapshotMedia(handles[len(handles)-1:], true)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.close()
	// Pinning prevents replacement, but do not assume it also prevents every
	// metadata-only hardlink operation on every Windows version.
	if err := os.Link(file, filepath.Join(outside, "new-alias.mkv")); err == nil {
		if err := plan.apply(true); err == nil {
			t.Fatal("grant accepted a hardlink added after the safety scan")
		}
	}
	if testNamedSD(t, file).String() != before || testNamedSD(t, root).String() != rootBefore {
		t.Fatal("late hardlink probe changed approved object ACLs")
	}
	if err := os.Rename(file, filepath.Join(outside, "moved.mkv")); err == nil {
		t.Fatal("pinned media file was moved outside its approved root")
	}
}

func TestMediaRollbackPreservesConcurrentRootEdit(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "existing.mkv")
	if err := os.WriteFile(file, []byte("existing media"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileBefore := testNamedSD(t, file).String()
	handles := testMediaHandles(t, root, true)
	defer closeHandles(handles)
	plan, err := snapshotMedia(handles[len(handles)-1:], true)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.close()
	// An unrelated editor changes the root after the snapshot. Children are
	// processed first; the stale-root check must roll back only our child
	// grants without overwriting the editor's root ACL.
	if err := setMediaDACL(plan[0].handle, plan[0].after); err != nil {
		t.Fatal(err)
	}
	concurrentRoot := testNamedSD(t, root).String()
	if err := plan.apply(true); err == nil {
		t.Fatal("grant accepted an ACL changed after snapshot")
	}
	if testNamedSD(t, file).String() != fileBefore {
		t.Fatal("failed grant did not roll back its own child ACL")
	}
	if testNamedSD(t, root).String() != concurrentRoot {
		t.Fatal("rollback overwrote an unrelated root ACL edit")
	}
}

func TestMediaEntryParser(t *testing.T) {
	name := utf16.Encode([]rune("Movie.mkv"))
	record := make([]byte, 104+len(name)*2)
	binary.LittleEndian.PutUint32(record[60:], uint32(len(name)*2))
	binary.LittleEndian.PutUint64(record[96:], 12345)
	for i, c := range name {
		binary.LittleEndian.PutUint16(record[104+i*2:], c)
	}
	entries, err := parseMediaEntries(record)
	if err != nil || len(entries) != 1 || entries[0].name != "Movie.mkv" || entries[0].id != 12345 {
		t.Fatalf("parse entries: %v, %v", entries, err)
	}
	for _, raw := range [][]byte{nil, record[:103], append([]byte{1, 0, 0, 0}, record[4:]...)} {
		if _, err := parseMediaEntries(raw); err == nil {
			t.Fatal("accepted malformed enumeration data")
		}
	}
}
