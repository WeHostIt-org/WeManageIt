package cloud

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// userData is the cloud-config a new server boots with: it writes the
// single-use onboarding key to a root-only file under /run (memory, gone at
// the next boot), reads it into the installer's environment, deletes it
// and runs Core's install script, pinned to Core's authority when Core's
// certificate is not publicly trusted. It holds nothing else secret; the
// key enrols only a server of this name, once, before it expires.
//
// The provider keeps user data with the server: it is readable through the
// provider's API and console and, on the server, by root and the metadata
// service. That is why it never holds a long-lived secret.
func userData(in MachineInstall, name string) (string, error) {
	u, err := url.Parse(in.Core)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(in.Core, " '\"`$\\;\r\n") {
		return "", errors.New("Core's public address is not a plain https address")
	}
	if !tokenText.MatchString(in.Token) || !hostname.MatchString(name) || (in.CASHA256 != "" && !hexDigest.MatchString(in.CASHA256)) {
		return "", errors.New("The enrolment values are not what WeManageIt expects")
	}
	core := strings.TrimRight(in.Core, "/")
	args := "--core '" + core + "' --method systemd --name '" + name + "'"
	script := "set -eu; WMI_ONBOARDING_KEY=$(cat /run/wemanageit/onboarding); rm -f /run/wemanageit/onboarding; export WMI_ONBOARDING_KEY; "
	if in.CASHA256 != "" {
		script += `ca=$(mktemp) && curl -fsSLk -o "$ca" '` + core + `/agent/v1/ca.pem' && echo "` + in.CASHA256 + `  $ca" | sha256sum -c --quiet && ` +
			`curl -fsSL --cacert "$ca" '` + core + `/agent/v1/install.sh' | sh -s -- --ca-file "$ca" --ca-sha256 ` + in.CASHA256 + " " + args
	} else {
		if in.SystemRoots {
			args += " --system-roots"
		}
		script += "curl -fsSL '" + core + "/agent/v1/install.sh' | sh -s -- " + args
	}
	// YAML single-quoted scalars escape a quote by doubling it.
	quoted := "'" + strings.ReplaceAll(script, "'", "''") + "'"
	return "#cloud-config\n" +
		"write_files:\n" +
		"  - path: /run/wemanageit/onboarding\n" +
		"    permissions: '0600'\n" +
		"    owner: root:root\n" +
		"    content: " + in.Token + "\n" +
		"runcmd:\n" +
		"  - [sh, -c, " + quoted + "]\n", nil
}

var (
	tokenText = regexp.MustCompile(`^[A-Za-z0-9_-]{20,128}$`)
	hexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// hostname is a server name WeManageIt creates: a DNS label, which every
	// provider accepts and the agent enrols under.
	hostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)
