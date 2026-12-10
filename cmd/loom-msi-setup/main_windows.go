//go:build windows

package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	directorySDDL = "O:SYG:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;LS)"
	fileSDDL      = "O:SYG:SYD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x1301bf;;;LS)"
	fullAccess    = 0x1f01ff
	modifyAccess  = 0x1301bf
	readExecute   = 0x1200a9
	readControl   = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
)

// Defaults keep the descriptor unit fixtures independent of account lookup.
var serviceSID = "S-1-5-19"

func main() {
	if len(os.Args) != 4 || (os.Args[1] != "initialize" && os.Args[1] != "verify" &&
		os.Args[1] != "preflight-new" && os.Args[1] != "preflight-existing") {
		fmt.Fprintln(os.Stderr, "expected action, mode, account")
		os.Exit(1)
	}
	o := installOptions{mode: os.Args[2], account: os.Args[3]}
	err := o.validate()
	if err == nil && os.Args[1] == "preflight-existing" {
		err = verifyInstallation(o)
	}
	if err == nil && strings.HasPrefix(os.Args[1], "preflight-") {
		var parent string
		parent, err = windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
		if err == nil {
			err = preflightInstall(parent, os.Args[1] == "preflight-new")
		}
		if err == nil && os.Args[1] == "preflight-new" && o.mode != "tray" {
			parent, err = windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
			if err == nil {
				err = preflightNewData(parent)
			}
		}
	} else if err == nil && o.mode != "tray" {
		serviceSID, err = resolveServiceSID(o)
		if err == nil && os.Args[1] == "initialize" {
			switch o.mode {
			case "newuser":
				err = addAccountRights(serviceSID, "SeServiceLogonRight",
					"SeDenyInteractiveLogonRight", "SeDenyRemoteInteractiveLogonRight")
			case "existinguser":
				err = addAccountRights(serviceSID, "SeServiceLogonRight")
			}
		}
		var parent string
		if err == nil {
			parent, err = windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
		}
		if err == nil {
			err = setup(parent, os.Args[1] == "initialize")
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Loom MSI setup refused: %v\n", err)
		os.Exit(1)
	}
}

// openParent pins every ancestor without following a reparse point. Relative
// handle opens below it are not affected by pathname substitution.
func openParent(path string, initialize bool) ([]windows.Handle, error) {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' || !filepath.IsAbs(path) ||
		filepath.Clean(path) != path || len(path) < 3 {
		return nil, errors.New("setup parent must be a canonical local path")
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return nil, err
	}
	access := uint32(windows.READ_CONTROL | windows.FILE_READ_ATTRIBUTES | windows.FILE_GENERIC_EXECUTE | windows.FILE_LIST_DIRECTORY)
	if initialize && len(path) == 3 {
		access |= windows.FILE_GENERIC_WRITE
	}
	h, err := windows.CreateFile(root, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	handles := []windows.Handle{h}
	if err := checkObject(h, true); err != nil {
		closeHandles(handles)
		return nil, err
	}
	parts := strings.Split(path[3:], `\`)
	if len(path) == 3 {
		parts = nil
	}
	for i, part := range parts {
		h, err = openRelative(h, part, true, false, initialize && i == len(parts)-1, nil)
		if err != nil {
			closeHandles(handles)
			return nil, err
		}
		handles = append(handles, h)
		if err := checkObject(h, true); err != nil {
			closeHandles(handles)
			return nil, err
		}
	}
	var fs [32]uint16
	if err := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))); err != nil {
		closeHandles(handles)
		return nil, err
	}
	if !strings.EqualFold(windows.UTF16ToString(fs[:]), "NTFS") {
		closeHandles(handles)
		return nil, errors.New("setup parent must reside on NTFS")
	}
	return handles, nil
}

func closeHandles(handles []windows.Handle) {
	for i := len(handles) - 1; i >= 0; i-- {
		_ = windows.CloseHandle(handles[i])
	}
}

// Names are one fixed component, FILE_CREATE is exclusive, and there is no
// FILE_SHARE_DELETE. Never resolve a supplied absolute path or follow links.
func openRelative(parent windows.Handle, name string, dir, create, write bool, sd *windows.SECURITY_DESCRIPTOR) (windows.Handle, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `\/:`) {
		return 0, errors.New("invalid setup path component")
	}
	n, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	if !create {
		sd = nil
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: parent, ObjectName: n,
		Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE, SecurityDescriptor: sd}
	oa.Length = uint32(unsafe.Sizeof(oa))
	access := uint32(windows.FILE_READ_ATTRIBUTES | windows.READ_CONTROL | windows.SYNCHRONIZE)
	options := uint32(windows.FILE_OPEN_REPARSE_POINT | windows.FILE_SYNCHRONOUS_IO_NONALERT)
	if dir {
		// FILE_OPEN_NO_RECALL is not compatible with FILE_DIRECTORY_FILE:
		// NtCreateFile rejects that combination with STATUS_INVALID_PARAMETER.
		// Keep no-follow semantics for directories and validate their attributes
		// through the returned, pinned handle before using them as parents.
		// https://learn.microsoft.com/windows-hardware/drivers/ddi/ntifs/nf-ntifs-ntcreatefile
		options |= windows.FILE_DIRECTORY_FILE
		access |= windows.FILE_GENERIC_READ | windows.FILE_GENERIC_EXECUTE
		if create || write {
			access |= windows.FILE_GENERIC_WRITE
		}
	} else {
		options |= windows.FILE_NON_DIRECTORY_FILE | windows.FILE_OPEN_NO_RECALL
		if create {
			access |= windows.FILE_GENERIC_WRITE
		}
	}
	disposition := uint32(windows.FILE_OPEN)
	if create {
		disposition = windows.FILE_CREATE
	}
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access, &oa, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, disposition, options, 0, 0)
	if err != nil {
		return 0, fmt.Errorf("open %s: %w", name, err)
	}
	return h, nil
}

func checkObject(h windows.Handle, dir bool) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	unsupported := uint32(windows.FILE_ATTRIBUTE_REPARSE_POINT | windows.FILE_ATTRIBUTE_OFFLINE |
		windows.FILE_ATTRIBUTE_ENCRYPTED | windows.FILE_ATTRIBUTE_COMPRESSED | windows.FILE_ATTRIBUTE_SPARSE_FILE)
	if info.FileAttributes&unsupported != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir ||
		(!dir && info.NumberOfLinks != 1) {
		return errors.New("unsupported object attributes, wrong object type, or hardlinked config")
	}
	return nil
}

func checkDescriptor(sd *windows.SECURITY_DESCRIPTOR, dir, allowServiceOwner bool, serviceRights uint32) error {
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return errors.New("missing object owner")
	}
	ownerSID := owner.String()
	if ownerSID != "S-1-5-18" && ownerSID != "S-1-5-32-544" &&
		(!allowServiceOwner || ownerSID != serviceSID) {
		return errors.New("untrusted object owner")
	}
	control, _, err := sd.Control()
	if err != nil || (dir && control&windows.SE_DACL_PROTECTED == 0) {
		return errors.New("directory DACL is not protected")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return errors.New("unexpected object DACL")
	}
	trustee := serviceSID
	if serviceRights == readExecute {
		trustee = "S-1-5-11" // Authenticated Users: tray users and service logons.
	}
	expected := map[string]uint32{"S-1-5-18": fullAccess, "S-1-5-32-544": fullAccess}
	if _, privileged := expected[trustee]; !privileged {
		expected[trustee] = serviceRights
	}
	// Propagating the folder DACL can leave a file with both its explicit and
	// identical inherited grants; duplicates add no access.
	if int(acl.AceCount) != len(expected) && (dir || int(acl.AceCount) > 2*len(expected)) {
		return errors.New("unexpected object DACL")
	}
	missing := maps.Clone(expected)
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return errors.New("unsupported object ACE")
		}
		flags := ace.Header.AceFlags
		if dir && flags != windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE {
			return errors.New("unexpected directory ACE inheritance")
		}
		if !dir && flags & ^byte(windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE|windows.INHERITED_ACE) != 0 {
			return errors.New("unexpected file ACE flags")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)) // #nosec G103 -- Windows ACE contains the SID at this offset.
		want, ok := expected[sid.String()]
		if !ok || uint32(ace.Mask) != want {
			return errors.New("unexpected object ACE trustee or permissions")
		}
		delete(missing, sid.String())
	}
	if len(missing) != 0 || (dir && int(acl.AceCount) != len(expected)) {
		return errors.New("unexpected object DACL")
	}
	return nil
}

func checkManaged(h windows.Handle, dir, allowServiceOwner bool, serviceRights uint32) error {
	if err := checkObject(h, dir); err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, readControl)
	if err != nil {
		return err
	}
	return checkDescriptor(sd, dir, allowServiceOwner, serviceRights)
}

// Ancestors may grant ordinary users create access (notably a volume root),
// but must not permit replacing the next protected path component. The final
// Program Files directory must additionally prevent untrusted child creation.
func checkInstallAncestor(h windows.Handle, final bool) error {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, readControl)
	if err != nil {
		return err
	}
	return checkInstallAncestorDescriptor(sd, final)
}

func checkInstallAncestorDescriptor(sd *windows.SECURITY_DESCRIPTOR, final bool) error {
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !trustedInstallerSID(owner.String()) {
		return errors.New("untrusted Program Files ancestor owner")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return errors.New("missing Program Files ancestor DACL")
	}
	unsafeRights := uint32(windows.DELETE | windows.WRITE_DAC | windows.WRITE_OWNER |
		windows.FILE_WRITE_ATTRIBUTES | windows.FILE_WRITE_EA | windows.GENERIC_ALL | windows.GENERIC_WRITE | 0x40)
	if final {
		unsafeRights |= windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 || ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return errors.New("unsupported Program Files ancestor ACE")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)) // #nosec G103 -- Windows ACE contains the SID at this offset.
		if !trustedInstallerSID(sid.String()) && uint32(ace.Mask)&unsafeRights != 0 {
			return errors.New("untrusted account can replace an installation path")
		}
	}
	return nil
}

func trustedInstallerSID(sid string) bool {
	return sid == "S-1-5-18" || sid == "S-1-5-32-544" ||
		sid == "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
}

// MSI writes executable files only after this check. Unlike ProgramData, no
// untrusted identity may create or replace objects below Program Files.
func preflightInstall(parent string, initial bool) error {
	handles, err := openParent(parent, false)
	if err != nil {
		return err
	}
	defer func() { closeHandles(handles) }()
	for i, h := range handles {
		if err := checkInstallAncestor(h, i == len(handles)-1); err != nil {
			return err
		}
	}
	dir, err := openRelative(handles[len(handles)-1], "Loom", true, false, false, nil)
	if err != nil {
		if initial && errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) {
			return nil
		}
		return fmt.Errorf("installation directory: %w", err)
	}
	handles = append(handles, dir)
	if initial {
		return errors.New("installation directory already exists")
	}
	if err := checkManaged(dir, true, false, readExecute); err != nil {
		return fmt.Errorf("installation directory: %w", err)
	}
	exe, err := openRelative(dir, "loom.exe", false, false, false, nil)
	if errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) {
		return nil // Repair may restore a missing file in a trusted directory.
	}
	if err != nil {
		return fmt.Errorf("installed executable: %w", err)
	}
	handles = append(handles, exe)
	if err := checkManaged(exe, false, false, readExecute); err != nil {
		return fmt.Errorf("installed executable: %w", err)
	}
	return nil
}

func preflightNewData(parent string) error {
	handles, err := openParent(parent, false)
	if err != nil {
		return fmt.Errorf("inspect data parent: %w", err)
	}
	defer func() { closeHandles(handles) }()
	root, err := openRelative(handles[len(handles)-1], "Loom", true, false, false, nil)
	if errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect existing data root: %w", err)
	}
	handles = append(handles, root)
	return errors.New("existing Loom data found; back up and set aside the data folder before a fresh service installation")
}

// The only privileged writes use newly created objects held by handles. Verify
// is read-only. No MSI action writes or changes ACLs in these directories.
func setup(parent string, initialize bool) error {
	handles, err := openParent(parent, initialize)
	if err != nil {
		return err
	}
	defer func() { closeHandles(handles) }()
	dirSD, err := windows.SecurityDescriptorFromString(managedSDDL(true))
	if err != nil {
		return err
	}
	fileSD, err := windows.SecurityDescriptorFromString(managedSDDL(false))
	if err != nil {
		return err
	}
	root, err := openRelative(handles[len(handles)-1], "Loom", true, initialize, false, dirSD)
	if err != nil {
		return fmt.Errorf("data root must be absent on initial install and safe on maintenance: %w", err)
	}
	handles = append(handles, root)
	if err := checkManaged(root, true, false, modifyAccess); err != nil {
		return fmt.Errorf("data root: %w", err)
	}
	var config windows.Handle
	for _, name := range []string{"config", "data", "logs"} {
		h, err := openRelative(root, name, true, initialize, false, dirSD)
		if err != nil {
			return err
		}
		handles = append(handles, h)
		if err := checkManaged(h, true, false, modifyAccess); err != nil {
			return fmt.Errorf("%s directory: %w", name, err)
		}
		if name == "config" {
			config = h
		}
	}
	h, err := openRelative(config, "loom.yaml", false, initialize, false, fileSD)
	if err != nil {
		return err
	}
	handles = append(handles, h)
	if err := checkManaged(h, false, true, modifyAccess); err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	if initialize {
		data := []byte(defaultConfig)
		var written uint32
		if err := windows.WriteFile(h, data, &written, nil); err != nil {
			return err
		}
		if int(written) != len(data) {
			return errors.New("short write creating initial config")
		}
		if err := windows.FlushFileBuffers(h); err != nil {
			return err
		}
	}
	return nil
}
