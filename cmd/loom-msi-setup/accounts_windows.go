//go:build windows

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/mgr"
)

func managedSDDL(dir bool) string {
	flags := ""
	if dir {
		flags = "OICI"
	}
	s := fmt.Sprintf("O:SYG:SYD:P(A;%s;FA;;;SY)(A;%s;FA;;;BA)", flags, flags)
	if serviceSID != "S-1-5-18" {
		s += fmt.Sprintf("(A;%s;0x1301bf;;;%s)", flags, serviceSID)
	}
	return s
}

func resolveServiceSID(o installOptions) (string, error) {
	if o.mode == "localsystem" {
		return "S-1-5-18", nil
	}
	if o.mode == "localservice" {
		// SCM's invariant account name is not the localized account-lookup name.
		return "S-1-5-19", nil
	}
	account := o.account
	// LookupAccountName does not understand the SCM-style "." local domain.
	if name, ok := strings.CutPrefix(account, `.\`); ok {
		computer, err := windows.ComputerName()
		if err != nil {
			return "", err
		}
		account = computer + `\` + name
	}
	sid, _, kind, err := windows.LookupSID("", account)
	if err != nil {
		return "", fmt.Errorf("service account cannot be resolved: %w", err)
	}
	if o.mode == "newuser" || o.mode == "existinguser" {
		if kind != windows.SidTypeUser || sid.IsWellKnown(windows.WinLocalSystemSid) ||
			sid.IsWellKnown(windows.WinLocalServiceSid) || sid.IsWellKnown(windows.WinNetworkServiceSid) {
			return "", errors.New("advanced identity must resolve to a real user, not a group or built-in account")
		}
	}
	return sid.String(), nil
}

// SCM and HKLM are authoritative; neither a related ProductCode nor public MSI
// properties authorize adopting an externally modified service.
func verifyInstallation(o installOptions) error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `Software\Loom\Installer`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer key.Close()
	schema, _, err := key.GetIntegerValue("Managed")
	if err != nil || schema != 2 {
		return errors.New("unsupported installer state version; use the original uninstaller and preserve data separately")
	}
	for name, want := range map[string]string{
		"Mode": o.mode, "Account": o.account,
	} {
		got, _, err := key.GetStringValue(name)
		if err != nil || !strings.EqualFold(got, want) {
			return errors.New("installation choices changed or legacy MSI detected; uninstall, back up and set aside retained data, then reinstall explicitly")
		}
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService("Loom")
	if o.mode == "tray" {
		if err == nil {
			s.Close()
			return errors.New("tray MSI must not manage an existing service")
		}
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return err
	}
	if err != nil {
		return fmt.Errorf("managed service is missing: %w", err)
	}
	defer s.Close()
	config, err := s.Config()
	if err != nil {
		return err
	}
	pf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return err
	}
	pd, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return err
	}
	want := fmt.Sprintf(`"%s" service --config "%s" --log-file "%s"`,
		filepath.Join(pf, "Loom", "loom.exe"), filepath.Join(pd, "Loom", "config", "loom.yaml"),
		filepath.Join(pd, "Loom", "logs", "loom.log"))
	if !strings.EqualFold(config.BinaryPathName, want) {
		return errors.New("service command was changed outside MSI")
	}
	got := installOptions{mode: "existinguser", account: config.ServiceStartName}
	if strings.EqualFold(config.ServiceStartName, "LocalSystem") {
		got.mode = "localsystem"
	} else if strings.EqualFold(config.ServiceStartName, `NT AUTHORITY\LocalService`) {
		got.mode = "localservice"
	}
	wantSID, err := resolveServiceSID(o)
	if err != nil {
		return err
	}
	gotSID, err := resolveServiceSID(got)
	// LocalService and virtual accounts are not SidTypeUser.
	if strings.EqualFold(config.ServiceStartName, o.account) {
		gotSID, err = wantSID, nil
	}
	if err != nil || gotSID != wantSID {
		return errors.New("service identity was changed outside MSI; restore it before maintenance")
	}
	return nil
}

// WiX util.User creates a non-admin local account. The helper grants service
// logon to real users; only newly created accounts receive deny-interactive
// rights. Existing users' passwords, flags and memberships are never changed.
func addAccountRights(sidString string, rights ...string) error {
	sid, err := windows.StringToSid(sidString)
	if err != nil {
		return err
	}
	type objectAttributes struct {
		Length                   uint32
		RootDirectory            windows.Handle
		ObjectName               uintptr
		Attributes               uint32
		SecurityDescriptor       uintptr
		SecurityQualityOfService uintptr
	}
	type lsaString struct {
		Length, MaximumLength uint16
		Buffer                *uint16
	}
	advapi := windows.NewLazySystemDLL("advapi32.dll")
	open := advapi.NewProc("LsaOpenPolicy")
	add := advapi.NewProc("LsaAddAccountRights")
	closePolicy := advapi.NewProc("LsaClose")
	toWin := advapi.NewProc("LsaNtStatusToWinError")
	oa := objectAttributes{Length: uint32(unsafe.Sizeof(objectAttributes{}))}
	var policy windows.Handle
	status, _, _ := open.Call(0, uintptr(unsafe.Pointer(&oa)), 0x810, uintptr(unsafe.Pointer(&policy)))
	if status != 0 {
		code, _, _ := toWin.Call(status)
		return fmt.Errorf("open account policy: %w", windows.Errno(code))
	}
	defer closePolicy.Call(uintptr(policy))
	for _, name := range rights {
		text, err := windows.UTF16FromString(name)
		if err != nil {
			return err
		}
		right := lsaString{uint16((len(text) - 1) * 2), uint16(len(text) * 2), &text[0]}
		status, _, _ = add.Call(uintptr(policy), uintptr(unsafe.Pointer(sid)), uintptr(unsafe.Pointer(&right)), 1)
		if status != 0 {
			code, _, _ := toWin.Call(status)
			return fmt.Errorf("grant %s: %w", name, windows.Errno(code))
		}
	}
	return nil
}
