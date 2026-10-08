// Package version holds the release version, set at build time with
// -ldflags "-X wemanageit/internal/version.Version=1.2.3".
package version

// Version is the semantic version of this build, or "dev" for local builds.
var Version = "dev"
