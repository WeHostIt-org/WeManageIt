package hostinfo

import "testing"

func TestWindowsProtected(t *testing.T) {
	extra := []string{drivePath(`D:\Agent\wemanageit-agent.exe`)}
	for p, want := range map[string]bool{
		"/c/Windows/System32/drivers/etc/hosts": true, "/c/windows": true, "/c/WINDOWS.old": false, "/C/Program Files/App/app.ini": true, "/c/Program.exe": true, "/c": true, "/d": true,
		"/c/ProgramData": true, "/c/ProgramData/Example/app.json": false, "/c/ProgramData/WeManageIt Agent/identity.json": true,
		"/c/Users": true, "/c/Users/ada": true, "/c/Users/ada/Documents/a.txt": false, "/c/Users/ada/AppData/Local/x": false,
		"/c/Users/ada/AppData/Roaming/Microsoft/Windows/Start Menu/Programs/Startup/a.lnk": true, "/c/Users/ada/AppData": true,
		"/c/inetpub/wwwroot/web.config": false, "/d/Windows/x": false, "/d/Data/a.txt": false, "/d/$Recycle.Bin/x": true, "/d/agent": true, "/d/agent/other.txt": false,
	} {
		if got := windowsProtectedBy(p, "/c", extra); (got != "") != want {
			t.Errorf("%s: %q", p, got)
		}
	}
	for p, ok := range map[string]bool{"/Data/a.txt": true, "/Data/a.txt:hidden": false, "/Windows./x": false, "/Data /x": false, "/a/b?": false, "/a\x01": false, "/": true} {
		if err := CheckWindowsPath(p); (err == nil) != ok {
			t.Errorf("%q: %v", p, err)
		}
	}
	for in, want := range map[string]string{`C:\Data\`: "/c/data", `\\?\D:\`: "/d", `C:`: "", `\\server\share\x`: "", "/etc": ""} {
		if got := drivePath(in); got != want {
			t.Errorf("%s: %q, not %q", in, got, want)
		}
	}
}
