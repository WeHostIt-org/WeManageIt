//go:build windows

package agent

import "os"

// privateFile is always true on Windows, where the agent does not change
// firewalls; the directory's access list protects it.
func privateFile(os.FileInfo) bool { return true }

// keepOwner does nothing on Windows, where no host firewall file is
// written.
func keepOwner(*os.File, os.FileInfo) error { return nil }
