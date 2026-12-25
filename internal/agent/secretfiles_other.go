//go:build !linux

package agent

import (
	"errors"
	"io/fs"
	"os"

	"wemanageit/internal/agentprotocol"
)

func inMemory(string) error {
	return errors.New("Configuration files need a Linux server: this one has no storage in memory for them")
}

func swapOn() bool { return false }

func ownFile(*os.File, agentprotocol.SecretFile) error { return nil }

func fileOwner(fs.FileInfo, *agentprotocol.SecretFile) {}
