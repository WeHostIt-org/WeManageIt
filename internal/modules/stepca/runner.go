package stepca

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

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

// RunnerAccess signs one short-lived SSH user certificate for login, for a
// run acting as user, and reports the Servers it may reach: those set up for
// SSH certificates where a rule lets user log in as login. A rule that asks
// for a recent sign-in leaves the Server out: an automated run has none.
func (m *Module) RunnerAccess(ctx context.Context, user platform.User, envIDs []string, login, keyID string) (RunnerGrant, error) {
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
	var known strings.Builder
	fmt.Fprintf(&known, "@cert-authority * %s\n", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(authority))))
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
		g.Hosts[id] = RunnerHost{Address: addr, Port: h.Port}
		if pin, _, _, _, err := ssh.ParseAuthorizedKey([]byte(h.HostKey)); err == nil {
			host := addr
			if h.Port != 22 {
				host = "[" + addr + "]:" + strconv.Itoa(h.Port)
			}
			fmt.Fprintf(&known, "%s %s\n", host, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pin))))
		}
	}
	if len(g.Hosts) == 0 {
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
		cert, err = c.SignSSH(ctx, p, key, ca.UserCert, "wmi:"+user.Username+":"+keyID, []string{login}, ca.UserCertLifetime)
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
	g.KnownHosts = known.String()
	return g, nil
}
