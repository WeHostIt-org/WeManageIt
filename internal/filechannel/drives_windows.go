package filechannel

import "golang.org/x/sys/windows"

// windowsDrives are the computer's own drives; a network drive belongs to
// whoever connected it.
func windowsDrives() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	out := []string{}
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		letter := string(rune('A' + i))
		root, err := windows.UTF16PtrFromString(letter + `:\`)
		if err != nil {
			continue
		}
		if kind := windows.GetDriveType(root); kind == windows.DRIVE_FIXED || kind == windows.DRIVE_REMOVABLE || kind == windows.DRIVE_CDROM {
			out = append(out, letter)
		}
	}
	return out
}
