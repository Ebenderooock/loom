package main

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallerCredentialAndTrayBoundary(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "loom.wxs"))
	if err != nil {
		t.Fatal(err)
	}
	d := xml.NewDecoder(strings.NewReader(string(b)))
	component := ""
	password, tray, nativeService, users := false, false, false, 0
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if end, ok := token.(xml.EndElement); ok && end.Name.Local == "Component" {
			component = ""
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		a := map[string]string{}
		for _, attr := range start.Attr {
			a[attr.Name.Local] = attr.Value
		}
		switch start.Name.Local {
		case "Component":
			component = a["Id"]
			if component == "LoomTrayExecutable" {
				tray = true
				if a["Condition"] != `LOOM_MODE = "tray"` {
					t.Fatal("tray executable is not isolated by mode")
				}
			}
		case "Property":
			if a["Id"] == "LOOM_PASSWORD" {
				password = a["Secure"] == "yes" && a["Hidden"] == "yes" && a["Value"] == ""
			}
		case "CustomAction":
			if strings.Contains(a["ExeCommand"], "PASSWORD") ||
				strings.Contains(strings.ToLower(a["ExeCommand"]), "powershell") {
				t.Fatal("helper must not transport credentials or execute a shell")
			}
		case "RegistryValue":
			if strings.Contains(strings.ToUpper(a["Name"]+a["Value"]), "PASSWORD") {
				t.Fatal("installer must not persist credentials")
			}
		case "ServiceInstall", "ServiceControl":
			if component == "LoomTrayExecutable" {
				t.Fatal("tray component contains service actions")
			}
			if start.Name.Local == "ServiceInstall" {
				nativeService = a["Account"] == "[LOOM_ACCOUNT]" && a["Password"] == "[LOOM_PASSWORD]"
			}
		case "User":
			users++
			if a["RemoveOnUninstall"] != "no" || a["UpdateIfExists"] != "no" {
				t.Fatal("user actions must preserve existing accounts and passwords")
			}
			if a["Id"] == "NewServiceUser" && a["FailIfExists"] != "yes" {
				t.Fatal("new-account setup must not adopt a preexisting account")
			}
		}
	}
	if !password || !tray || !nativeService || users != 2 {
		t.Fatalf("missing secure native authoring: password=%v tray=%v service=%v users=%d", password, tray, nativeService, users)
	}
}

func TestInstallerDialogs(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "loom-ui.wxs"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, mode := range []string{"virtual", "localservice", "localsystem", "newuser", "existinguser", "tray"} {
		if !strings.Contains(s, `RadioButton Value="`+mode+`"`) {
			t.Errorf("missing mode %s", mode)
		}
	}
	if !strings.Contains(s, `Property="LOOM_PASSWORD" Password="yes"`) {
		t.Fatal("password input is not masked")
	}
	for _, dialog := range []string{"LoomModeDlg", "LoomAccountDlg", "LoomReadyDlg", "LoomMaintenanceDlg"} {
		if !strings.Contains(s, `Dialog Id="`+dialog+`"`) {
			t.Errorf("missing dialog %s", dialog)
		}
	}
	if strings.Contains(s, "LOOM_DOWNLOAD") || strings.Contains(s, "LOOM_LIBRARY") ||
		strings.Contains(s, "LOOM_FOLDER_APPROVAL") {
		t.Fatal("installation must not require media folders before first-run setup")
	}
	if !strings.Contains(s, `Event="NewDialog" Value="LoomReadyDlg"`) {
		t.Fatal("service-account selection must lead directly to installation")
	}
	if !strings.Contains(s, `Publish Dialog="ExitDialog" Control="Finish" Event="EndDialog" Value="Return" Condition="1"`) {
		t.Fatal("successful installation must have an unconditional Finish close event")
	}
}

func TestRetainedDataGuardDoesNotBlockTrayOrMaintenance(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "loom.wxs"))
	if err != nil {
		t.Fatal(err)
	}
	d := xml.NewDecoder(strings.NewReader(string(b)))
	found := false
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "Custom" {
			continue
		}
		a := map[string]string{}
		for _, attr := range start.Attr {
			a[attr.Name.Local] = attr.Value
		}
		if a["Action"] != "RejectExistingData" {
			continue
		}
		found = true
		if a["Before"] != "InstallInitialize" ||
			a["Condition"] != `NOT Installed AND NOT WIX_UPGRADE_DETECTED AND LOOM_MODE <> "tray" AND LOOM_DATA_DIR_EXISTS` {
			t.Fatal("retained-data guard must precede installation and only reject fresh service installs")
		}
	}
	if !found {
		t.Fatal("missing actionable retained-data guard")
	}
}
