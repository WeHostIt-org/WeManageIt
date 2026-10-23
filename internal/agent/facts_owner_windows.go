//go:build windows

package agent

import "os"

// owner is unknown on Windows; Linux checks are not applicable there.
func owner(os.FileInfo) (int, int) { return -1, -1 }
