//go:build windows

package agent

import "os"

// fileInode is unknown on Windows, where the agent does not read /proc.
func fileInode(os.FileInfo) (uint64, bool) { return 0, false }

func fileLinks(os.FileInfo) uint64 { return 1 }
