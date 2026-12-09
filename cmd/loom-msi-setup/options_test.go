package main

import "testing"

func TestInstallOptions(t *testing.T) {
	for _, mode := range []struct{ mode, account string }{
		{"virtual", `NT SERVICE\Loom`}, {"localservice", `NT AUTHORITY\LocalService`},
		{"localsystem", "LocalSystem"}, {"newuser", `.\LoomWorker`},
		{"existinguser", `DOMAIN\Worker`},
	} {
		o := installOptions{mode: mode.mode, account: mode.account}
		if err := o.validate(); err != nil {
			t.Errorf("%s: %v", mode.mode, err)
		}
	}
	if err := (installOptions{mode: "tray"}).validate(); err != nil {
		t.Fatal(err)
	}
	for _, o := range []installOptions{
		{"virtual", "LocalSystem"},
		{"localservice", "LocalSystem"},
		{"newuser", `DOMAIN\Worker`},
		{"existinguser", `.\Worker$`},
		{"tray", `NT AUTHORITY\LocalService`},
		{"existinguser", `.\Worker" --bad`},
	} {
		if o.validate() == nil {
			t.Errorf("accepted unsafe options: %+v", o)
		}
	}
}
