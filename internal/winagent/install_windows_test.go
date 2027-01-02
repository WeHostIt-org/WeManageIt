package winagent

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateFolderAndFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := PrivateFolder(dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "identity.json")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Wine, where this also runs, gives new files no inherited list.
	wine := windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil
	if err := CheckPrivate(file); err != nil && !wine {
		t.Fatalf("a new file in the folder is open: %v", err)
	}
	// Somebody lets every user read it.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, _ := sd.DACL()
	if err := windows.SetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivate(file); err == nil {
		t.Fatal("a file every user can read passed as private")
	}
	if err := MakePrivate(file); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivate(file); err != nil {
		t.Fatal(err)
	}
}

func TestReplaceKeepsACopyUntilSwept(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.exe"), filepath.Join(dir, "agent.exe")
	os.WriteFile(src, []byte("new"), 0o755)
	os.WriteFile(dst, []byte("old"), 0o755)
	// A running program is open without sharing writes but may be renamed.
	name, _ := windows.UTF16PtrFromString(dst)
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := Replace(src, dst); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Fatalf("dst is %q", got)
	}
	windows.CloseHandle(h)
	Sweep(dst)
	if left, _ := filepath.Glob(dst + ".*"); len(left) != 0 {
		t.Fatalf("left behind: %q", left)
	}
}

func TestLogRotates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	l, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	big := make([]byte, maxLog-10)
	for range 2 {
		if _, err := l.Write(big); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{path, path + ".1"} {
		if info, err := os.Stat(p); err != nil || info.Size() != int64(len(big)) {
			t.Fatalf("%s: %v %v", p, info, err)
		}
	}
	l.(*Log).f.Close()
}
