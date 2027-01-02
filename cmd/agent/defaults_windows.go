package main

import (
	"os"
	"path/filepath"
)

// Windows keeps the agent's files under ProgramData, and Docker listens on a
// named pipe there.
func defaultPaths() (keyFile, identity, socket string) {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	dir := filepath.Join(base, "WeManageIt")
	return filepath.Join(dir, "enrollment.key"), filepath.Join(dir, "identity.json"), `\\.\pipe\docker_engine`
}
