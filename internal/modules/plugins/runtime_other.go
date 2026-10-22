//go:build !linux

package plugins

import (
	"errors"
	"os/exec"
)

// Elsewhere handlers run as Core's user, confined by Deno's permissions.
const pluginUID, pluginGID = 65534, 65534

func runningAsRoot() bool { return false }

func runAsNobody(*exec.Cmd) {}

func nobodyRoot() (string, error) { return "", errors.New("runs as nobody need Linux") }

func giveToNobody(string) error { return nil }

func letNobodyIn(string) error { return nil }

func letNobodyRead(string) error { return nil }
