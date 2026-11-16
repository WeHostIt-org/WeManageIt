package agentprotocol

import (
	"fmt"
	"regexp"
	"time"
)

// Fixing vulnerable host packages (see docs/design/vulnerability-remediation.md):
// "os-candidates" asks the host's package manager which version of each
// package it would install and whether that version is at or above the
// advisory's fix, "os-processes" finds processes still using replaced
// files, "os-restart" restarts systemd units, and "os-update" installs
// exact versions or simulates it.

// PackageName and PackageVersion are what package names and versions may
// look like in these tasks: no shell or Lua metacharacters.
var (
	PackageName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:~-]{0,127}$`)
	PackageVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:~-]{0,127}$`)
	UnitName       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._:-]{0,127}\.(service|socket)$`)
)

// CandidateQuery is a package with its installed version and the version
// an advisory says fixes it.
type CandidateQuery struct {
	Name      string
	Installed string
	Fixed     string
}

// OSCandidatesRequest is the body of an "os-candidates" task. Refresh
// updates the package manager's metadata first (needs -os-updates).
type OSCandidatesRequest struct {
	Packages []CandidateQuery
	Refresh  bool
}

// PackageCandidate is the version the package manager would install.
// Compare is "ge" when it is at or above the fixed version, "lt" when it
// is below, and "" when it could not be compared; Evidence says how.
type PackageCandidate struct {
	Name       string `json:"name"`
	Installed  string `json:"installed"`
	Candidate  string `json:"candidate"`
	Newer      bool   `json:"newer"`
	Repository string `json:"repository"`
	Security   bool   `json:"security"`
	Fixed      string `json:"fixed"`
	Compare    string `json:"compare"`
	Evidence   string `json:"evidence"`
	// Current is the version installed now, where the package manager
	// says (apt); Installed is the one asked about.
	Current string `json:"current,omitempty"`
}

// OSCandidates answers an "os-candidates" task.
type OSCandidates struct {
	Distribution string             `json:"distribution"`
	Family       string             `json:"family"`
	Manager      string             `json:"manager"`
	MetadataAt   *time.Time         `json:"metadataAt"`
	Refreshed    bool               `json:"refreshed"`
	Candidates   []PackageCandidate `json:"candidates"`
	Command      string             `json:"command"`
	Error        string             `json:"error,omitempty"`
	// Repositories are the repositories a refresh could not read (Error)
	// or warned about; agents before them only set Error.
	Repositories []RepositoryProblem `json:"repositories,omitempty"`
}

// RepositoryProblem is a package repository a metadata refresh could not
// read, or warned about: its name (the sources file or repository ID),
// URL and what the package manager said.
type RepositoryProblem struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Message string `json:"message"`
	Error   bool   `json:"error"`
}

// OSProcessesRequest is the body of an "os-processes" task: only files of
// these packages count when it names any. Using lists every process that
// maps them, replaced or not, to predict what an install restarts.
type OSProcessesRequest struct {
	Packages []string
	Using    bool `json:",omitempty"`
}

// StaleUnit is a systemd unit whose processes still use replaced files.
type StaleUnit struct {
	Unit  string   `json:"unit"`
	PIDs  []int    `json:"pids"`
	Files []string `json:"files"`
}

// StaleContainer is a container whose processes still use replaced files.
type StaleContainer struct {
	ID    string   `json:"id"`
	Files []string `json:"files"`
}

// StaleProcess is a process outside units and containers.
type StaleProcess struct {
	PID     int      `json:"pid"`
	Command string   `json:"command"`
	Files   []string `json:"files"`
}

// OSProcesses answers an "os-processes" task: what still runs old copies
// of replaced files, and whether the server needs a restart. Visible says
// whether the agent sees the host's processes (pid: host for agents in a
// container).
type OSProcesses struct {
	Units          []StaleUnit      `json:"units"`
	Containers     []StaleContainer `json:"containers"`
	Other          []StaleProcess   `json:"other"`
	Kernel         string           `json:"kernel"`
	RebootRequired bool             `json:"rebootRequired"`
	RebootReasons  []string         `json:"rebootReasons"`
	Visible        bool             `json:"visible"`
	Error          string           `json:"error,omitempty"`
}

// OSRestartRequest is the body of an "os-restart" task.
type OSRestartRequest struct {
	Units []string
}

// UnitRestart is what restarting a unit did.
type UnitRestart struct {
	Unit   string `json:"unit"`
	Active string `json:"active"`
	Error  string `json:"error,omitempty"`
}

// OSRestart answers an "os-restart" task.
type OSRestart struct {
	Units []UnitRestart `json:"units"`
}

// InstallCommands are the package manager commands that install exactly
// the given versions (any newer one for packages without a version), or
// show what they would change when simulate is set, without a shell.
func InstallCommands(family string, packages []string, versions map[string]string, simulate bool) ([][]string, error) {
	spec := func(join string) []string {
		out := []string{}
		for _, p := range packages {
			if v := versions[p]; v != "" {
				out = append(out, p+join+v)
			} else {
				out = append(out, p)
			}
		}
		return out
	}
	switch family {
	case "debian", "ubuntu":
		install := []string{"apt-get", "install", "-y", "--only-upgrade"}
		if simulate {
			return [][]string{append(append(install, "-s"), spec("=")...)}, nil
		}
		return [][]string{{"apt-get", "update"}, append(install, spec("=")...)}, nil
	case "alpine", "wolfi", "chainguard":
		// Only packages already installed, at the version or newer: apk add
		// would install new packages, and =version could downgrade
		// (Security 18).
		installed := append([]string{"apk", "info", "-e"}, packages...)
		if simulate {
			return [][]string{installed, append([]string{"apk", "add", "--upgrade", "--simulate"}, spec(">=")...)}, nil
		}
		return [][]string{installed, {"apk", "update"}, append([]string{"apk", "add", "--upgrade"}, spec(">=")...)}, nil
	case "redhat", "rhel", "rocky", "alma", "almalinux", "centos", "fedora", "oracle", "ol", "amazon", "amzn", "azurelinux", "cbl-mariner":
		if simulate {
			return [][]string{append([]string{"dnf", "--assumeno", "upgrade"}, spec("-")...)}, nil
		}
		return [][]string{append([]string{"dnf", "-y", "upgrade"}, spec("-")...)}, nil
	case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "sles", "slem":
		// Only installed packages (rpm -q fails otherwise), at the version or
		// newer: no --oldpackage, so zypper never downgrades (Security 18).
		install := []string{"zypper", "--non-interactive", "install"}
		if simulate {
			install = append(install, "--dry-run")
		}
		return [][]string{append([]string{"rpm", "-q"}, packages...), append(install, spec(">=")...)}, nil
	case "arch", "archlinux", "manjaro", "endeavouros":
		// pacman cannot pin a version; the candidate check names the one the
		// repositories have.
		if simulate {
			return [][]string{append([]string{"pacman", "-S", "--needed", "--print"}, packages...)}, nil
		}
		return [][]string{append([]string{"pacman", "-S", "--noconfirm", "--needed"}, packages...)}, nil
	}
	return nil, fmt.Errorf("Installing packages on %s is not supported", family)
}
