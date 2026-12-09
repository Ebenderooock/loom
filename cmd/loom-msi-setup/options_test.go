package main

import "testing"

func TestInstallOptions(t *testing.T) {
	for _, mode := range []struct{ mode, account string }{
		{"virtual", `NT SERVICE\Loom`}, {"localservice", `NT AUTHORITY\LocalService`},
		{"localsystem", "LocalSystem"}, {"newuser", `.\LoomWorker`},
		{"existinguser", `DOMAIN\Worker`},
	} {
		o := installOptions{mode.mode, mode.account, `C:\Media\Downloads`, `D:\Media\Library`}
		if err := o.validate(); err != nil {
			t.Errorf("%s: %v", mode.mode, err)
		}
	}
	if err := (installOptions{mode: "tray"}).validate(); err != nil {
		t.Fatal(err)
	}
	for _, o := range []installOptions{
		{"virtual", "LocalSystem", `C:\Downloads`, `C:\Library`},
		{"newuser", `DOMAIN\Worker`, `C:\Downloads`, `C:\Library`},
		{"existinguser", `.\Worker$`, `C:\Downloads`, `C:\Library`},
		{"tray", "", `C:\Downloads`, ""},
		{"existinguser", `.\Worker" --bad`, `C:\Downloads`, `C:\Library`},
	} {
		if o.validate() == nil {
			t.Errorf("accepted unsafe options: %+v", o)
		}
	}
}

func TestMediaPathSyntax(t *testing.T) {
	for _, path := range []string{`C:\`, `C:\Users\..`, `\\server\share`, `C:\x\`,
		`C:\x:stream`, `C:\x.`, `C:\x\..\Windows`, `C:\x"`, "C:\\x\n",
		`C:\PROGRA~1\Media`, `C:\NUL`, `C:\COM1.txt`, `C:\AUX\Media`} {
		if validateMediaPath(path) == nil {
			t.Errorf("accepted %q", path)
		}
	}
}
