//go:build windows

package agent

import "os"

// privateFile is always true on Windows, where the agent does not change
// firewalls; the directory's access list protects it.
func privateFile(os.FileInfo) bool { return true }
