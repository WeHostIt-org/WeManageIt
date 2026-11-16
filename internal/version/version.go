// Package version holds the release version, set at build time with
// -ldflags "-X wemanageit/internal/version.Version=1.2.3".
package version

// Version is the semantic version of this build, or "dev" for local builds.
var Version = "dev"

// APILevel is the level of Core's API contract. Adding operations or
// fields keeps it; removing or renaming one raises it, so a client built
// for an earlier level knows it can no longer talk to this server.
const APILevel = 1

// DesktopMinVersion is the oldest WeManageIt Desktop that may connect to
// this server; empty allows every version. Raise it only when an older app
// would do harm, for example by misreading a changed operation.
var DesktopMinVersion = ""
