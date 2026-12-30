package cloud

import (
	"errors"
	"net/netip"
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
//
// With a baseline the server is hardened after the agent installed, so a
// step that fails there never keeps it from enrolling: the clock is kept
// in time, SSH takes keys only, security updates install themselves, and
// the server's own firewall lets in SSH and what the firewall template
// lets in. Ports a container publishes are opened by Docker itself.
func userData(in MachineInstall, name string, b *Baseline) (string, error) {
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
	quoted := yamlQuote(script)
	head, files, run := "", "", ""
	if b != nil {
		harden, err := b.script()
		if err != nil {
			return "", err
		}
		head = "ntp:\n  enabled: true\nssh_pwauth: false\n"
		files = "  - path: /etc/ssh/sshd_config.d/00-wemanageit.conf\n" +
			"    permissions: '0644'\n" +
			"    content: |\n" +
			"      PasswordAuthentication no\n" +
			"      KbdInteractiveAuthentication no\n" +
			"      PermitRootLogin prohibit-password\n"
		run = "  - [sh, -c, " + yamlQuote(harden) + "]\n"
	}
	return "#cloud-config\n" + head +
		"write_files:\n" + files +
		"  - path: /run/wemanageit/onboarding\n" +
		"    permissions: '0600'\n" +
		"    owner: root:root\n" +
		"    content: " + in.Token + "\n" +
		"runcmd:\n" +
		"  - [sh, -c, " + quoted + "]\n" + run, nil
}

func yamlQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// Baseline is what hardens a new server; Rules are the firewall
// template's.
type Baseline struct{ Rules []FirewallRule }

// script is the hardening as one shell script. Every value in it was
// checked when the template was saved, and is checked again here.
func (b *Baseline) script() (string, error) {
	ufw, fwd := "ufw limit 22/tcp; ", "firewall-cmd --permanent --add-service=ssh; "
	for _, r := range b.Rules {
		if r.Protocol != "tcp" && r.Protocol != "udp" || r.Ports != "" && !portsRE.MatchString(r.Ports) {
			// Both firewalls let ping in by themselves.
			continue
		}
		port := strings.ReplaceAll(firstNonEmpty(r.Ports, "1-65535"), "-", ":")
		for _, from := range r.from() {
			p, err := netip.ParsePrefix(from)
			if err != nil {
				return "", errors.New("The firewall template has a source that is not a network")
			}
			ufw += "ufw allow proto " + r.Protocol + " from " + p.String() + " to any port " + port + "; "
			family := "ipv4"
			if p.Addr().Is6() {
				family = "ipv6"
			}
			fwd += `firewall-cmd --permanent --add-rich-rule='rule family="` + family + `" source address="` + p.String() + `" port port="` + strings.ReplaceAll(port, ":", "-") + `" protocol="` + r.Protocol + `" accept'; `
		}
	}
	return "exec >/var/log/wemanageit-baseline.log 2>&1; " +
		"(systemctl reload ssh || systemctl reload sshd) ; " +
		"if command -v apt-get >/dev/null; then export DEBIAN_FRONTEND=noninteractive; " +
		"apt-get -o DPkg::Lock::Timeout=300 update; apt-get -o DPkg::Lock::Timeout=300 install -y unattended-upgrades ufw; " +
		`printf 'APT::Periodic::Update-Package-Lists "1";\nAPT::Periodic::Unattended-Upgrade "1";\n' >/etc/apt/apt.conf.d/20auto-upgrades; ` +
		"ufw default deny incoming; ufw default allow outgoing; " + ufw + "ufw --force enable; " +
		"elif command -v dnf >/dev/null; then dnf install -y dnf-automatic firewalld; " +
		"sed -i 's/^apply_updates.*/apply_updates = yes/;s/^upgrade_type.*/upgrade_type = security/' /etc/dnf/automatic.conf; systemctl enable --now dnf-automatic.timer firewalld; " +
		fwd + "firewall-cmd --reload; fi; true", nil
}

var (
	tokenText = regexp.MustCompile(`^[A-Za-z0-9_-]{20,128}$`)
	hexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// hostname is a server name WeManageIt creates: a DNS label, which every
	// provider accepts and the agent enrols under.
	hostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)
