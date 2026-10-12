package main

import (
	"os"
	"path/filepath"
)

// Windows keeps the agent's files under ProgramData. Docker is not reached
// through a socket there, so Docker features are unavailable; backups of
// paths and commands work.
func defaultPaths() (keyFile, identity, socket string) {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	dir := filepath.Join(base, "WeManageIt")
	return filepath.Join(dir, "enrollment.key"), filepath.Join(dir, "identity.json"), filepath.Join(dir, "docker.sock")
}
