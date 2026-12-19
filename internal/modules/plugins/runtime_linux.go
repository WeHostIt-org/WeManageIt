//go:build linux

package plugins

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// pluginUID and pluginGID are who handlers run as instead of root: nobody.
const pluginUID, pluginGID = 65534, 65534

func runningAsRoot() bool { return os.Geteuid() == 0 }

// runAsNobody makes cmd run as the plugin user, with no other groups.
func runAsNobody(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Credential = &syscall.Credential{Uid: pluginUID, Gid: pluginGID, Groups: []uint32{}}
}

// nobodyRoot is where runs as nobody keep their files: a directory only
// root owns, which nobody may pass through but not list.
func nobodyRoot() (string, error) {
	root := filepath.Join("/tmp", "wemanageit-plugin-sandbox")
	if err := os.MkdirAll(root, 0o711); err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || st.Uid != 0 {
		return "", errors.New("the plugin sandbox directory is not root's own")
	}
	return root, os.Chmod(root, 0o711)
}

// giveToNobody makes a run's own directory nobody's.
func giveToNobody(dir string) error {
	return filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, pluginUID, pluginGID)
	})
}

// letNobodyIn lets nobody's group pass through and list dir, not change it.
func letNobodyIn(dir string) error {
	if err := os.Lchown(dir, 0, pluginGID); err != nil {
		return err
	}
	return os.Chmod(dir, 0o750)
}

// letNobodyRead lets nobody's group read a bundle's files, not change them.
func letNobodyRead(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Bundles hold only files and directories; anything else (a link)
		// is never followed to change what it points at.
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}
		if err := os.Lchown(p, 0, pluginGID); err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(p, 0o750)
		}
		return os.Chmod(p, 0o640)
	})
}
