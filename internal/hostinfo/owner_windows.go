package hostinfo

import (
	"io/fs"
	"os"

	"golang.org/x/sys/windows"
)

var reOpenFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")

// keepOwner gives f the owner and the access list of the file it replaces,
// through handles, so that a path swapped meanwhile gets neither. What the
// old file took from its folder stays taken from there.
func keepOwner(r *os.Root, f *os.File, rel string, existing fs.FileInfo) error {
	no := func(error) error {
		return &Error{403, "The agent cannot keep who may open this file, so it does not replace it"}
	}
	old, err := r.Open(rel)
	if err != nil {
		return changeError(err)
	}
	defer old.Close()
	if now, err := old.Stat(); err != nil || !os.SameFile(now, existing) {
		return &Error{409, "The file was replaced by something else while it was put in place"}
	}
	const what = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetSecurityInfo(windows.Handle(old.Fd()), windows.SE_FILE_OBJECT, what)
	if err != nil {
		return no(err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return no(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return no(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return no(err)
	}
	inherit := windows.SECURITY_INFORMATION(windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if control&windows.SE_DACL_PROTECTED != 0 {
		inherit = windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	// The same file, opened again with the right to change its list.
	h, _, err := reOpenFile.Call(f.Fd(), windows.READ_CONTROL|windows.WRITE_DAC|windows.WRITE_OWNER, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, 0)
	if windows.Handle(h) == windows.InvalidHandle {
		return no(err)
	}
	defer windows.CloseHandle(windows.Handle(h))
	if err := windows.SetSecurityInfo(windows.Handle(h), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|inherit, nil, nil, dacl, nil); err != nil {
		return no(err)
	}
	// Who owns it only matters to the disk quota and to who may change the
	// list; the agent may lack the right to give files away.
	_ = windows.SetSecurityInfo(windows.Handle(h), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, owner, nil, nil, nil)
	return nil
}

// soleOwn: making another name for a file needs the right to write to it on
// Windows, so one planted in the way gives nobody anything.
func soleOwn(fs.FileInfo) bool { return true }

// openNoFollow refuses a link, before the open and for what was opened.
func openNoFollow(r *os.Root, rel string, flag int, perm fs.FileMode) (*os.File, error) {
	const links = fs.ModeSymlink | fs.ModeIrregular
	if info, err := r.Lstat(rel); err == nil && info.Mode()&links != 0 {
		return nil, errLink
	}
	f, err := r.OpenFile(rel, flag, perm)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err == nil {
		var at fs.FileInfo
		if at, err = r.Lstat(rel); err == nil && (at.Mode()&links != 0 || !os.SameFile(opened, at)) {
			err = errLink
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

const readFlag = os.O_RDONLY
