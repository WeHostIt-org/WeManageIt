package agent

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"wemanageit/internal/agentprotocol"
)

// inMemory refuses a directory that is not on tmpfs or ramfs.
func inMemory(dir string) error {
	var s unix.Statfs_t
	if err := unix.Statfs(dir, &s); err != nil {
		return errors.New("The agent cannot read the file system of its directory for configuration files")
	}
	// Type is signed and 32 bits wide on some platforms, where RAMFS_MAGIC
	// does not fit.
	if t := uint32(s.Type); t != unix.TMPFS_MAGIC && t != unix.RAMFS_MAGIC {
		return errors.New("The directory set with -secret-files is on a disk. Choose one in memory (tmpfs), such as /run/wemanageit-files. Nothing was written.")
	}
	return nil
}

func swapOn() bool {
	b, err := os.ReadFile("/proc/swaps")
	return err == nil && strings.Count(strings.TrimSpace(string(b)), "\n") > 0
}

func ownFile(file *os.File, f agentprotocol.SecretFile) error {
	if f.UID != os.Geteuid() || f.GID != os.Getegid() {
		if err := file.Chown(f.UID, f.GID); err != nil {
			return errors.New("the agent may not give the file to that owner")
		}
	}
	return file.Chmod(fs.FileMode(f.Mode))
}

func fileOwner(info fs.FileInfo, f *agentprotocol.SecretFile) {
	f.Mode = uint32(info.Mode().Perm())
	if s, ok := info.Sys().(*syscall.Stat_t); ok {
		f.UID, f.GID = int(s.Uid), int(s.Gid)
	}
}
