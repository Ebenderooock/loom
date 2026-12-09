//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const maxMediaObjects = 100000

type mediaEntry struct {
	name string
	id   uint64
	attr uint32
}

type mediaObject struct {
	handle   windows.Handle
	dir      bool
	owned    bool // roots belong to prepareMedia; descendants belong to the plan
	before   *windows.SECURITY_DESCRIPTOR
	after    *windows.SECURITY_DESCRIPTOR
	children []mediaEntry
	parent   windows.Handle // selected roots additionally revalidate their directory entry
	name     string
	id       [3]uint32 // volume serial + 64-bit NTFS file ID
}

type mediaPlan []mediaObject

func (p mediaPlan) close() {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i].owned {
			_ = windows.CloseHandle(p[i].handle)
		}
	}
}

func openMediaRelative(parent windows.Handle, name string, dir, grant bool) (windows.Handle, error) {
	return openMediaObject(parent, name, dir, grant, false, nil)
}

func openMediaObject(parent windows.Handle, name string, dir, grant, create bool, sd *windows.SECURITY_DESCRIPTOR) (windows.Handle, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `\/:`) {
		return 0, errors.New("invalid media path component")
	}
	n, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: parent, ObjectName: n,
		Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE, SecurityDescriptor: sd}
	oa.Length = uint32(unsafe.Sizeof(oa))
	access := uint32(windows.READ_CONTROL | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE)
	options := uint32(windows.FILE_OPEN_REPARSE_POINT | windows.FILE_SYNCHRONOUS_IO_NONALERT)
	if dir {
		access |= windows.FILE_LIST_DIRECTORY | windows.FILE_TRAVERSE
		options |= windows.FILE_DIRECTORY_FILE
	} else {
		// Attribute/security-only opens do not participate in normal data
		// sharing checks. READ_DATA is required to pin a regular file against
		// delete/rename, even when setup never reads its contents.
		access |= windows.FILE_READ_DATA
		options |= windows.FILE_NON_DIRECTORY_FILE | windows.FILE_OPEN_NO_RECALL
	}
	requiredAccess := access
	if grant {
		requiredAccess |= windows.WRITE_DAC
		// SetSecurityInfo explicitly documents nonpropagation for handles
		// opened with MAXIMUM_ALLOWED. Do not replace this with WRITE_DAC:
		// the inheritance behavior is part of the setter's contract.
		// Require the rights we need separately after opening; MAXIMUM_ALLOWED
		// alone does not guarantee READ_DATA, enumeration or WRITE_DAC.
		// NtCreateFile also requires explicit SYNCHRONIZE when using
		// FILE_SYNCHRONOUS_IO_NONALERT (as CreateFile normally adds).
		access = windows.MAXIMUM_ALLOWED | windows.SYNCHRONIZE
	}
	disposition := uint32(windows.FILE_OPEN)
	if create {
		disposition = windows.FILE_CREATE
	}
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	// No sharing for data writers or delete/rename handles. Attribute-only
	// handles can still exist, so recheck attributes and link counts before
	// every DACL write; do not claim that pinning alone freezes all metadata.
	err = windows.NtCreateFile(&h, access, &oa, &status, nil, 0,
		windows.FILE_SHARE_READ, disposition, options, 0, 0)
	if err != nil {
		return 0, err
	}
	if grant {
		grantedAccess, err := mediaGrantedAccess(h)
		if err != nil {
			_ = windows.CloseHandle(h)
			return 0, fmt.Errorf("cannot inspect media handle access: %w", err)
		}
		if grantedAccess&requiredAccess != requiredAccess {
			_ = windows.CloseHandle(h)
			return 0, fmt.Errorf("media handle lacks required read, enumeration or ACL access (required=%#x actual=%#x)",
				requiredAccess, grantedAccess)
		}
	}
	return h, nil
}

// FileAccessInformation (8) returns FILE_ACCESS_INFORMATION.AccessFlags for
// this exact handle, not the current user's effective rights at a pathname.
// https://learn.microsoft.com/windows-hardware/drivers/ddi/ntifs/nf-ntifs-ntqueryinformationfile
func mediaGrantedAccess(h windows.Handle) (uint32, error) {
	var access uint32
	var status windows.IO_STATUS_BLOCK
	err := windows.NtQueryInformationFile(h, &status, (*byte)(unsafe.Pointer(&access)),
		uint32(unsafe.Sizeof(access)), 8)
	if err != nil {
		return 0, err
	}
	if status.Information != uintptr(unsafe.Sizeof(access)) {
		return 0, errors.New("invalid media handle access information")
	}
	return access, nil
}

// GetFileInformationByHandleEx enumerates the pinned directory, not its path.
// FILE_ID_BOTH_DIR_INFO has a 104-byte fixed prefix on both supported 64-bit
// architectures. Names and file IDs are checked again after relative opening.
func mediaEntries(h windows.Handle) ([]mediaEntry, error) {
	buffer := make([]byte, 64*1024)
	class := uint32(windows.FileIdBothDirectoryRestartInfo)
	var entries []mediaEntry
	for {
		err := windows.GetFileInformationByHandleEx(h, class, &buffer[0], uint32(len(buffer)))
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			break
		}
		if err != nil {
			return nil, err
		}
		class = windows.FileIdBothDirectoryInfo
		batch, err := parseMediaEntries(buffer)
		if err != nil {
			return nil, err
		}
		entries = append(entries, batch...)
		if len(entries) > maxMediaObjects {
			return nil, errors.New("media tree exceeds the 100000-object setup limit")
		}
	}
	slices.SortFunc(entries, func(a, b mediaEntry) int { return strings.Compare(a.name, b.name) })
	for i := 1; i < len(entries); i++ {
		if entries[i].name == entries[i-1].name {
			return nil, errors.New("media directory changed during enumeration")
		}
	}
	return entries, nil
}

func parseMediaEntries(buffer []byte) ([]mediaEntry, error) {
	var entries []mediaEntry
	for {
		if len(buffer) < 104 {
			return nil, errors.New("invalid media enumeration record")
		}
		next := int(binary.LittleEndian.Uint32(buffer))
		length := int(binary.LittleEndian.Uint32(buffer[60:]))
		if length == 0 || length%2 != 0 || length > len(buffer)-104 ||
			(next != 0 && (next < 104+length || next > len(buffer))) {
			return nil, errors.New("invalid media enumeration name")
		}
		text := make([]uint16, length/2)
		for i := range text {
			text[i] = binary.LittleEndian.Uint16(buffer[104+i*2:])
			if text[i] == 0 {
				return nil, errors.New("invalid media enumeration component")
			}
		}
		name := windows.UTF16ToString(text)
		if name != "." && name != ".." {
			if strings.ContainsAny(name, `\/:`) {
				return nil, errors.New("invalid media enumeration component")
			}
			entries = append(entries, mediaEntry{name, binary.LittleEndian.Uint64(buffer[96:]),
				binary.LittleEndian.Uint32(buffer[56:])})
		}
		if next == 0 {
			return entries, nil
		}
		buffer = buffer[next:]
	}
}

func snapshotMedia(roots []windows.Handle, grant bool) (plan mediaPlan, err error) {
	defer func() {
		if err != nil {
			plan.close()
			plan = nil
		}
	}()
	for _, root := range roots {
		plan = append(plan, mediaObject{handle: root, dir: true})
	}
	seen := map[[3]uint32]bool{}
	for i := 0; i < len(plan); i++ {
		node := &plan[i]
		if err = checkObject(node.handle, node.dir); err != nil {
			return plan, err
		}
		var info windows.ByHandleFileInformation
		if err = windows.GetFileInformationByHandle(node.handle, &info); err != nil {
			return plan, err
		}
		id := [3]uint32{info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow}
		if seen[id] {
			return plan, errors.New("duplicate object in approved media trees")
		}
		seen[id] = true
		node.id = id
		node.before, err = windows.GetSecurityInfo(node.handle, windows.SE_FILE_OBJECT, readControl)
		if err != nil {
			return plan, err
		}
		var changed bool
		node.after, changed, err = mediaDescriptorWithGrant(node.before, node.dir)
		if err != nil {
			return plan, err
		}
		if changed && !grant {
			return plan, errors.New("approved media permissions changed; maintenance never grants new access")
		}
		if !node.dir {
			continue
		}
		node.children, err = mediaEntries(node.handle)
		if err != nil {
			return plan, err
		}
		// Copy before appending, which may reallocate plan.
		parent, children := node.handle, node.children
		for _, child := range children {
			if len(plan) >= maxMediaObjects {
				return plan, errors.New("media tree exceeds the 100000-object setup limit")
			}
			dir := child.attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0
			h, openErr := openMediaRelative(parent, child.name, dir, grant)
			if openErr != nil {
				return plan, fmt.Errorf("media changed, is linked or is in use; close media apps and retry: %w", openErr)
			}
			plan = append(plan, mediaObject{handle: h, dir: dir, owned: true})
			if err = windows.GetFileInformationByHandle(h, &info); err != nil {
				return plan, err
			}
			if uint64(info.FileIndexHigh)<<32|uint64(info.FileIndexLow) != child.id ||
				info.FileAttributes != child.attr {
				return plan, errors.New("media object changed during enumeration")
			}
		}
	}
	return plan, nil
}

func (p mediaPlan) validateSnapshot() error {
	for _, node := range p {
		if err := checkObject(node.handle, node.dir); err != nil {
			return err
		}
		if node.parent != 0 {
			// A second data open with a narrower share mask can conflict with
			// the MAXIMUM_ALLOWED pin. Inspect the held parent's directory
			// entry instead; never loosen the original pin to reopen a path.
			entries, err := mediaEntries(node.parent)
			if err != nil {
				return fmt.Errorf("cannot revalidate approved media root: %w", err)
			}
			var parentInfo windows.ByHandleFileInformation
			if err := windows.GetFileInformationByHandle(node.parent, &parentInfo); err != nil {
				return err
			}
			if parentInfo.VolumeSerialNumber != node.id[0] {
				return errors.New("approved media root volume changed during setup")
			}
			found := false
			for _, entry := range entries {
				if strings.EqualFold(entry.name, node.name) {
					found = entry.id == uint64(node.id[1])<<32|uint64(node.id[2]) &&
						entry.attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0 &&
						entry.attr&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
					break
				}
			}
			if !found {
				return errors.New("approved media root changed during setup")
			}
		}
		if node.dir {
			got, err := mediaEntries(node.handle)
			if err != nil {
				return err
			}
			if !slices.Equal(got, node.children) {
				return errors.New("media contents changed during setup; close writers and retry")
			}
		}
	}
	return nil
}

func (p mediaPlan) apply(grant bool) (err error) {
	if err = p.validateSnapshot(); err != nil || !grant {
		return err
	}
	var changed []int
	defer func() {
		if err == nil {
			return
		}
		// Best effort, handle-only rollback while the original objects remain
		// pinned. Never overwrite an unrelated concurrent ACL edit.
		for _, i := range changed {
			node := &p[i]
			current, getErr := windows.GetSecurityInfo(node.handle, windows.SE_FILE_OBJECT, readControl)
			if getErr != nil || current.String() != node.after.String() {
				err = errors.Join(err, errors.New("media ACL changed concurrently; administrator must review approved folders"))
				continue
			}
			if setErr := setMediaDACL(node.handle, node.before); setErr != nil {
				err = errors.Join(err, setErr)
				continue
			}
			restored, getErr := windows.GetSecurityInfo(node.handle, windows.SE_FILE_OBJECT, readControl)
			if getErr != nil || restored.String() != node.before.String() {
				err = errors.Join(err, errors.New("media ACL rollback did not preserve the original descriptor; administrator must review approved folders"))
			}
		}
	}()
	// Descendants first, roots last. SetSecurityInfo is used only on the
	// MAXIMUM_ALLOWED handles from openMediaObject, suppressing propagation;
	// every existing file and protected child directory is explicit.
	for i := len(p) - 1; i >= 0; i-- {
		node := &p[i]
		if err = checkObject(node.handle, node.dir); err != nil {
			return err
		}
		current, getErr := windows.GetSecurityInfo(node.handle, windows.SE_FILE_OBJECT, readControl)
		if getErr != nil {
			return getErr
		}
		if current.String() != node.before.String() {
			return errors.New("media ACL changed concurrently; close ACL editors and retry")
		}
		if node.before.String() == node.after.String() {
			continue
		}
		if err = setMediaDACL(node.handle, node.after); err != nil {
			return err
		}
		changed = append(changed, i)
		if err = checkObject(node.handle, node.dir); err != nil {
			return err
		}
		actual, getErr := windows.GetSecurityInfo(node.handle, windows.SE_FILE_OBJECT, readControl)
		if getErr != nil {
			return getErr
		}
		if actual.String() != node.after.String() {
			beforeControl, _, _ := node.before.Control()
			wantControl, _, _ := node.after.Control()
			gotControl, _, _ := actual.Control()
			// Do not log account SIDs or pathnames from a user's descriptors.
			return fmt.Errorf("media descriptor %d was not preserved (control before=%#x expected=%#x actual=%#x); administrator must review approved folders",
				i, beforeControl, wantControl, gotControl)
		}
	}
	// A successful per-object write must not subsequently be changed by a
	// parent's inheritable ACE. Retain the full-descriptor assertion, not
	// merely an effective-access check.
	for _, node := range p {
		actual, getErr := windows.GetSecurityInfo(node.handle, windows.SE_FILE_OBJECT, readControl)
		if getErr != nil {
			return getErr
		}
		if actual.String() != node.after.String() {
			return errors.New("media descriptor changed after its verified write; administrator must review approved folders")
		}
	}
	return p.validateSnapshot()
}

func setMediaDACL(h windows.Handle, sd *windows.SECURITY_DESCRIPTOR) error {
	// PRECONDITION: h comes from openMediaObject(grant=true), whose access
	// request includes MAXIMUM_ALLOWED (plus synchronous I/O's required
	// SYNCHRONIZE). SetSecurityInfo documents that these handles do not
	// propagate ACEs to existing children:
	// https://learn.microsoft.com/windows/win32/api/aclapi/nf-aclapi-setsecurityinfo
	// Raw NtSetSecurityObject did NOT meet that invariant in native testing.
	// No fallback to a path setter or an ordinary WRITE_DAC handle is safe.
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || !sd.IsValid() {
		return errors.New("refusing invalid media DACL")
	}
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION)
	if control&windows.SE_DACL_PROTECTED != 0 {
		info |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	// Do not request UNPROTECTED_DACL_SECURITY_INFORMATION: changing the
	// inheritance policy is not part of this grant. Only an existing
	// protected state is restated; owner/group/SACL are never written.
	return windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, info, nil, nil, acl, nil)
}

func mediaDescriptorWithGrant(sd *windows.SECURITY_DESCRIPTOR, dir bool) (*windows.SECURITY_DESCRIPTOR, bool, error) {
	acl, defaulted, err := sd.DACL()
	if err != nil || acl == nil || !sd.IsValid() {
		return nil, false, errors.New("media object requires a valid non-null DACL")
	}
	var aces [][]byte
	var granted, inherited uint32
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return nil, false, err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return nil, false, errors.New("deny, object-specific or conditional media ACE requires manual review; setup will not bypass it")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.IsValid() || int(ace.Header.AceSize) < 8+sid.Len() {
			return nil, false, errors.New("invalid media ACE")
		}
		aces = append(aces, bytes.Clone(unsafe.Slice((*byte)(unsafe.Pointer(ace)), int(ace.Header.AceSize))))
		if sid.String() == serviceSID {
			mask := uint32(ace.Mask)
			if mask&windows.GENERIC_ALL != 0 {
				mask |= modifyAccess
			}
			if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE == 0 {
				granted |= mask
			}
			if ace.Header.AceFlags&(windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE|windows.NO_PROPAGATE_INHERIT_ACE) ==
				windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE {
				inherited |= mask
			}
		}
	}
	if granted&modifyAccess == modifyAccess && (!dir || inherited&modifyAccess == modifyAccess) {
		return sd, false, nil
	}
	flags := ""
	if dir {
		flags = "OICI"
	}
	single, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:(A;%s;0x1301bf;;;%s)", flags, serviceSID))
	if err != nil {
		return nil, false, err
	}
	singleACL, _, err := single.DACL()
	if err != nil {
		return nil, false, err
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err = windows.GetAce(singleACL, 0, &ace); err != nil {
		return nil, false, err
	}
	added := bytes.Clone(unsafe.Slice((*byte)(unsafe.Pointer(ace)), int(ace.Header.AceSize)))
	// Keep every existing ACE byte-for-byte, inserting the new explicit allow
	// before inherited ACEs to preserve canonical explicit/inherited ordering.
	insert := len(aces)
	size := 8 + len(added)
	for i, raw := range aces {
		size += len(raw)
		if insert == len(aces) && raw[1]&windows.INHERITED_ACE != 0 {
			insert = i
		}
	}
	if size > 65535 || acl.AceCount == 65535 {
		return nil, false, errors.New("media DACL has no space for an additional scoped grant")
	}
	raw := make([]byte, 8, size)
	copy(raw, unsafe.Slice((*byte)(unsafe.Pointer(acl)), 8))
	binary.LittleEndian.PutUint16(raw[2:], uint16(size))
	binary.LittleEndian.PutUint16(raw[4:], acl.AceCount+1)
	for i, old := range aces {
		if i == insert {
			raw = append(raw, added...)
		}
		raw = append(raw, old...)
	}
	if insert == len(aces) {
		raw = append(raw, added...)
	}
	absolute, err := sd.ToAbsolute()
	if err != nil {
		return nil, false, err
	}
	if err = absolute.SetDACL((*windows.ACL)(unsafe.Pointer(&raw[0])), true, defaulted); err != nil {
		return nil, false, err
	}
	result, err := absolute.ToSelfRelative()
	runtime.KeepAlive(raw)
	return result, true, err
}
