package agent

import (
	"os"
	"path/filepath"
	"runtime"
)

// bundled is a tool shipped next to the agent's executable, as in the
// platform archives, or "" when there is none.
func bundled(name string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(filepath.Dir(exe), name)
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return p
	}
	return ""
}

// useBundled prefers restic and rclone shipped next to the agent over
// those on PATH, unless other ones were configured.
func useBundled(config *Config) {
	if config.Restic == "" || config.Restic == "restic" {
		if p := bundled("restic"); p != "" {
			config.Restic = p
		}
	}
	if config.Rclone == "" {
		config.Rclone = bundled("rclone")
	}
}
