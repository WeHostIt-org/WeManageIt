//go:build !windows

package agent

import (
	"context"
	"errors"
	"path/filepath"
)

// keepPrivate does nothing here: the file mode closes the identity to
// others.
func keepPrivate(string) error { return nil }

func windowsService() bool { return false }

func startWindowsHelper(context.Context, string, []string, string) error {
	return errors.New("Windows services are on Windows only")
}

func restartWindowsService() error { return errors.New("Windows services are on Windows only") }

func realPath(p string) (string, error) { return filepath.EvalSymlinks(p) }

func replaceProgram(string, string) error { return errors.New("Windows services are on Windows only") }
