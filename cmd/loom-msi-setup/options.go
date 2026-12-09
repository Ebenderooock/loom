package main

import (
	"errors"
	"regexp"
	"strings"
)

// These values are public, nonsecret MSI properties. Passwords are consumed
// only by Windows Installer / WiX, never by the setup executable.
type installOptions struct {
	mode, account, download, library string
}

var accountPart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_. -]{0,63}$`)

func (o installOptions) validate() error {
	switch o.mode {
	case "virtual":
		if !strings.EqualFold(o.account, `NT SERVICE\Loom`) {
			return errors.New("virtual mode requires NT SERVICE\\Loom")
		}
	case "localservice":
		if !strings.EqualFold(o.account, `NT AUTHORITY\LocalService`) {
			return errors.New("LocalService identity mismatch")
		}
	case "localsystem":
		if !strings.EqualFold(o.account, "LocalSystem") {
			return errors.New("LocalSystem identity mismatch")
		}
	case "newuser", "existinguser":
		parts := strings.Split(o.account, `\`)
		if len(parts) != 2 || (parts[0] != "." && !accountPart.MatchString(parts[0])) ||
			!accountPart.MatchString(parts[1]) || strings.HasSuffix(parts[1], ".") ||
			strings.HasSuffix(parts[1], " ") {
			return errors.New("use a qualified local or domain user; managed/computer accounts are unsupported")
		}
		if o.mode == "newuser" && parts[0] != "." {
			return errors.New("new service users must be local accounts")
		}
	case "tray":
		if o.account != "" || o.download != "" || o.library != "" {
			return errors.New("tray mode must not provision service accounts or machine data folders")
		}
		return nil
	default:
		return errors.New("unsupported installation mode")
	}
	for _, path := range []string{o.download, o.library} {
		if err := validateMediaPath(path); err != nil {
			return err
		}
	}
	if strings.EqualFold(o.download, o.library) {
		return errors.New("choose separate dedicated download and library folders")
	}
	return nil
}

func validateMediaPath(path string) error {
	if len(path) < 6 || len(path) > 240 || path[1] != ':' || path[2] != '\\' ||
		!((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) {
		return errors.New("choose a dedicated canonical local NTFS folder, not a drive root or network path")
	}
	for _, part := range strings.Split(path[3:], `\`) {
		if part == "" || part == "." || part == ".." ||
			strings.ContainsAny(part, `/:*?"<>|~`+"\r\n\t") ||
			strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return errors.New("unsupported folder path component")
		}
		base := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" ||
			(len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
				base[3] >= '0' && base[3] <= '9') {
			return errors.New("device names are unsupported folder components")
		}
		for _, c := range part {
			if c < 32 {
				return errors.New("control characters are unsupported in folder names")
			}
		}
	}
	return nil
}
