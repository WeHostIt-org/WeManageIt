package stepca

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/platform"
	ca "wemanageit/internal/stepca"
)

// RunnerHost is where a Server's SSH daemon answers.
type RunnerHost struct {
	Address string
	Port    int
}

// RunnerGrant is SSH access for one automated run (an Ansible playbook):
// a key with one short-lived user certificate for one login, the hosts it
// may reach and the host keys to trust. Servers left out are in Skipped
// with the reason.
type RunnerGrant struct {
	Hosts       map[string]RunnerHost
	Skipped     map[string]string
	PrivateKey  string
	Certificate string
	KnownHosts  string
}

// RunnerCertMax is the longest a run certificate lasts.
const RunnerCertMax = ca.UserCertMax

// hostName is a strict DNS host name.
var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// runnerAddress checks an address a run connects to: an IP address or a
// strict host name, never one an SSH client could read as an option.
func runnerAddress(s string) bool {
	if strings.HasPrefix(s, "-") || len(s) > 253 {
		return false
	}
	return net.ParseIP(s) != nil || hostName.MatchString(s)
}

// RunPrincipal is the principal a run certificate carries for one Server:
// the agent lists it in that Server's principals file for the login, so the
// certificate is valid on the run's own Servers only.
func RunPrincipal(login, serverID string) string { return login + "@" + serverID }

// RunnerAccess signs one SSH user certificate for login, for a run acting
// as user, and reports the Servers it may reach: those set up for SSH
// certificates where a rule lets user log in as login, with an address
// Core knows that is valid and no other Server of the run shares. A rule
// that asks for a recent sign-in leaves the Server out: an automated run
// has none. The certificate names one principal per Server reached (login
// at that Server) and lasts lifetime, at most ca.UserCertMax; a lifetime of
// zero signs nothing and only reports the Servers.
func (m *Module) RunnerAccess(ctx context.Context, user platform.User, envIDs []string, login, keyID string, lifetime time.Duration) (RunnerGrant, error) {
	if lifetime > ca.UserCertMax {
		return RunnerGrant{}, fmt.Errorf("an SSH certificate lasts at most %d minutes", int(ca.UserCertMax.Minutes()))
	}
	g := RunnerGrant{Hosts: map[string]RunnerHost{}, Skipped: map[string]string{}}
	if !loginPattern.MatchString(login) {
		return g, errors.New("the login is not a Unix user name")
	}
	s, c, err := m.current(ctx)
	if err != nil {
		return g, err
	}
	if !s.UseSSH {
		return g, errors.New("SSH certificates are turned off (Core Add-ons › step-ca)")
	}
	authority, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s.SSHHostCA))
	if err != nil {
		return g, errors.New("step-ca's SSH host authority could not be read")
	}
	hostCA := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(authority)))
	pins := map[string]string{}
	for _, id := range envIDs {
		h, err := m.host(ctx, id)
		if err != nil {
			return g, err
		}
		if h.State != "ready" || len(h.Principals) == 0 {
			g.Skipped[id] = "SSH certificates are not set up on it"
			continue
		}
		allowed, err := m.LoginsFor(ctx, user, id)
		if err != nil {
			return g, err
		}
		i := slices.IndexFunc(allowed, func(a Allowed) bool { return a.Login == login })
		switch {
		case i < 0:
			g.Skipped[id] = user.Username + " may not log in as " + login
			continue
		case allowed[i].StepUp:
			g.Skipped[id] = "logging in as " + login + " needs a recent sign-in, which a run does not have"
			continue
		}
		// The Server's host name when it has one, else its name: both are
		// principals of its host certificate.
		addr := h.Principals[len(h.Principals)-1]
		if !runnerAddress(addr) {
			g.Skipped[id] = "its address is not a valid host name or IP address"
			continue
		}
		g.Hosts[id] = RunnerHost{Address: addr, Port: h.Port}
		if pin, _, _, _, err := ssh.ParseAuthorizedKey([]byte(h.HostKey)); err == nil {
			pins[id] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pin)))
		}
	}
	// An address two Servers share could reach either: both are left out.
	seen := map[string][]string{}
	for id, h := range g.Hosts {
		key := strings.ToLower(h.Address) + ":" + strconv.Itoa(h.Port)
		seen[key] = append(seen[key], id)
	}
	for _, ids := range seen {
		if len(ids) > 1 {
			for _, id := range ids {
				delete(g.Hosts, id)
				g.Skipped[id] = "another Server of the run has the same address"
			}
		}
	}
	// Each Server is trusted under its own address only: its host CA line
	// and its pinned host key, never a wildcard.
	ids := make([]string, 0, len(g.Hosts))
	for id := range g.Hosts {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var known strings.Builder
	principals := make([]string, 0, len(ids))
	for _, id := range ids {
		h := g.Hosts[id]
		host := h.Address
		if h.Port != 22 {
			host = "[" + h.Address + "]:" + strconv.Itoa(h.Port)
		}
		fmt.Fprintf(&known, "@cert-authority %s %s\n", host, hostCA)
		if pin := pins[id]; pin != "" {
			fmt.Fprintf(&known, "%s %s\n", host, pin)
		}
		principals = append(principals, RunPrincipal(login, id))
	}
	g.KnownHosts = known.String()
	if len(g.Hosts) == 0 || lifetime <= 0 {
		return g, nil
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return g, err
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		return g, err
	}
	p, err := m.sshProvisioner(s)
	if err != nil {
		return g, err
	}
	var cert *ssh.Certificate
	if err = m.retry(ctx, func(ctx context.Context) error {
		var err error
		cert, err = c.SignSSH(ctx, p, key, ca.UserCert, "wmi:"+user.Username+":"+keyID, principals, lifetime)
		return err
	}); err != nil {
		return g, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return g, err
	}
	g.PrivateKey = string(pem.EncodeToMemory(block))
	g.Certificate = string(ssh.MarshalAuthorizedKey(cert))
	return g, nil
}
