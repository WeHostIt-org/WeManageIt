package hostinfo

import (
	"path"
	"strings"
)

// On Windows a host path starts with the drive: /C/Users. The file channel
// serves each drive by itself, so here a path is one on the drive that the
// root names, and the protected places are compared as /c/users.

// windowsProtected are the places on the system drive that changes never
// touch: what runs as the system, or for whoever signs in, lives there.
var windowsProtected = []string{
	"/windows", "/program files", "/program files (x86)", "/program files (arm)", "/program.exe",
	"/boot", "/bootmgr", "/bootnxt", "/efi", "/recovery", "/pagefile.sys", "/swapfile.sys", "/hiberfil.sys",
	// The agent's identity, and programs that start at sign-in.
	"/programdata/wemanageit agent", "/programdata/microsoft", "/programdata/package cache",
	// Folders that installers put on every program's search path, keys that
	// let people in, and container settings, which are the system on the
	// next start.
	"/programdata/chocolatey", "/programdata/ssh", "/programdata/docker",
	"/users/default", "/users/all users",
}

// On every drive.
var windowsDrive = []string{"/system volume information", "/$recycle.bin"}

// startup is where a person's own programs for sign-in are.
const startup = "/appdata/roaming/microsoft/windows/start menu"

// windowsName says why Windows would not take a name for what it looks
// like, or "".
func windowsName(name string) string {
	switch {
	case strings.ContainsAny(name, `:<>"|?*\`):
		return `Names on Windows cannot have \ : * ? " < > or |`
	case strings.HasSuffix(name, ".") && name != "." && name != "..", strings.HasSuffix(name, " "):
		return "Names on Windows cannot end with a dot or a space"
	}
	for _, r := range name {
		if r < ' ' {
			return "Names on Windows cannot have control characters"
		}
	}
	return ""
}

// CheckWindowsPath refuses a path with a name that Windows reads as another.
func CheckWindowsPath(p string) error {
	for _, name := range strings.Split(p, "/") {
		if why := windowsName(name); why != "" {
			return &Error{400, why}
		}
	}
	return nil
}

// drivePath is a path of Windows (C:\Data) as /c/data, or "".
func drivePath(p string) string {
	p = strings.ReplaceAll(strings.TrimPrefix(strings.TrimSpace(p), `\\?\`), `\`, "/")
	if len(p) < 3 || p[1] != ':' || p[2] != '/' {
		return ""
	}
	return path.Clean("/" + strings.ToLower(p[:1]+p[2:]))
}

// windowsProtectedBy is the protected place that changing p would change, or
// "". Both p and system (the system drive, /c) are in drivePath's form.
func windowsProtectedBy(p, system string, extra []string) string {
	p = strings.ToLower(p)
	for _, s := range windowsProtected {
		if covers(p, system+s) {
			return system + s
		}
	}
	for _, s := range extra {
		if covers(p, s) {
			return s
		}
	}
	// The drive itself is the folder that holds all of it.
	drive, rest, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	if rest == "" {
		return p
	}
	for _, s := range windowsDrive {
		if covers("/"+rest, s) {
			return "/" + drive + s
		}
	}
	// /c/users/ada and what is above or in the folder that starts programs.
	if person, below, _ := strings.Cut(strings.TrimPrefix(rest, "users/"), "/"); "/"+drive == system && strings.HasPrefix(rest, "users/") && covers("/"+below, startup) {
		return system + "/users/" + person + startup
	}
	return ""
}
