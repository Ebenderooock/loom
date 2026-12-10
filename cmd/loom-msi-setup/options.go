package main

import (
	"errors"
	"regexp"
	"strings"
)

// These values are public, nonsecret MSI properties. Passwords are consumed
// only by Windows Installer / WiX, never by the setup executable.
type installOptions struct {
	mode, account string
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
		if o.account != "" {
			return errors.New("tray mode must not provision a service account")
		}
	default:
		return errors.New("unsupported installation mode")
	}
	return nil
}
