package probe

import (
	"os"
	"slices"
)

// ChromiumPaths are the browser executables a setting may name; the
// UPTIME_CHROMIUM environment variable may name any other.
var ChromiumPaths = []string{
	"/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/lib/chromium/chromium", "/snap/bin/chromium",
	"/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/opt/google/chrome/chrome",
	"/usr/bin/microsoft-edge", "/usr/bin/microsoft-edge-stable", "/usr/bin/brave-browser",
	"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium",
}

// ChromiumAllowed says whether a setting may name path as the browser:
// one of ChromiumPaths or the environment's own choice. A setting changed
// over the API must not be able to start any other program.
func ChromiumAllowed(path string) bool {
	if path == "" {
		return true
	}
	if env := os.Getenv("UPTIME_CHROMIUM"); env != "" && path == env {
		return true
	}
	return slices.Contains(ChromiumPaths, path)
}
