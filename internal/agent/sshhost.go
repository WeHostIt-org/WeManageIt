package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/agentprotocol"
)

// SSH certificate files. install.sh --ssh-certificates writes the sshd
// drop-in that points at them and lets the agent write sshDir.
var (
	sshDropIn  = "/etc/ssh/sshd_config.d/50-wemanageit.conf"
	sshDir     = "/etc/ssh/wemanageit"
	sshHostKey = "/etc/ssh/ssh_host_ed25519_key.pub"
	// sshReload reloads sshd after the files change; tests replace it.
	sshReload = func(ctx context.Context) error {
		var last error
		for _, unit := range []string{"ssh", "sshd"} {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			out, err := exec.CommandContext(ctx, "systemctl", "reload", unit).CombinedOutput()
			cancel()
			if err == nil {
				return nil
			}
			last = errors.New(strings.TrimSpace(string(out)))
		}
		return errors.New("Could not reload sshd: " + last.Error())
	}
	sshPort = func(ctx context.Context) int {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "sshd", "-T").Output()
		if err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if f := strings.Fields(line); len(f) == 2 && f[0] == "port" {
					if p, err := strconv.Atoi(f[1]); err == nil {
						return p
					}
				}
			}
		}
		return 22
	}
)

var unixLogin = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)

func (c *Client) sshHost(ctx context.Context, task agentprotocol.Task, out *resultWriter) error {
	if !c.config.Tunnel {
		return errors.New("SSH certificates are not set up on this server. Run install.sh --ssh-certificates on it.")
	}
	var state agentprotocol.SSHHostState
	var err error
	switch task.Action {
	case "inspect":
		state = sshInspect(ctx)
	case "install":
		var in agentprotocol.SSHHost
		if json.Unmarshal(task.Body, &in) != nil {
			return errors.New("Invalid SSH certificate request")
		}
		if state = sshInspect(ctx); !state.SetUp {
			return errors.New(state.Message)
		}
		if err = sshInstall(in, state.HostKey); err != nil {
			return err
		}
		err = sshReload(ctx)
	case "remove":
		if err = sshInstall(agentprotocol.SSHHost{}, ""); err == nil {
			err = sshReload(ctx)
		}
		state = sshInspect(ctx)
	default:
		return errors.New("Unknown SSH certificate operation")
	}
	if err != nil {
		return err
	}
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	out.header.Set("Content-Type", "application/json")
	_, err = out.Write(body)
	return err
}

func sshInspect(ctx context.Context) agentprotocol.SSHHostState {
	s := agentprotocol.SSHHostState{Port: 22}
	s.Hostname, _ = os.Hostname()
	key, err := os.ReadFile(sshHostKey)
	if err != nil {
		s.Message = "This server has no Ed25519 SSH host key (" + sshHostKey + "); is OpenSSH installed?"
		return s
	}
	s.HostKey = strings.TrimSpace(string(key))
	if _, err = os.Stat(sshDropIn); err != nil {
		s.Message = "Run install.sh --ssh-certificates on this server first: sshd does not trust WeManageIt's certificates yet."
		return s
	}
	s.SetUp = true
	s.Port = sshPort(ctx)
	return s
}

// sshInstall writes the host certificate, the user authorities and one
// principals file per login, replacing what was there. An empty in turns
// certificate logins off: no authorities and no principals.
// serverIDPattern is a Server ID Core sends: a UUID.
var serverIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func sshInstall(in agentprotocol.SSHHost, hostKey string) error {
	if in.Certificate != "" {
		pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(in.Certificate))
		cert, ok := pub.(*ssh.Certificate)
		if err != nil || !ok || cert.CertType != ssh.HostCert {
			return errors.New("Core sent an invalid host certificate")
		}
		if host, _, _, _, err := ssh.ParseAuthorizedKey([]byte(hostKey)); err != nil || string(host.Marshal()) != string(cert.Key.Marshal()) {
			return errors.New("The host certificate is for another host key")
		}
	}
	for _, ca := range in.UserCAs {
		if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(ca)); err != nil || strings.ContainsAny(ca, "\n\r") {
			return errors.New("Core sent an invalid user certificate authority")
		}
	}
	for _, login := range in.Logins {
		if !unixLogin.MatchString(login) {
			return errors.New("Invalid login " + strconv.Quote(login))
		}
	}
	principals := filepath.Join(sshDir, "principals")
	if err := os.MkdirAll(principals, 0o755); err != nil {
		return err
	}
	write := func(name, content string) error {
		tmp := name + ".tmp"
		if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
			return err
		}
		return os.Rename(tmp, name)
	}
	cas := ""
	if len(in.UserCAs) > 0 {
		cas = strings.Join(in.UserCAs, "\n") + "\n"
	}
	if err := write(filepath.Join(sshDir, "user_cas.pub"), cas); err != nil {
		return err
	}
	if in.Certificate != "" {
		if err := write(filepath.Join(sshDir, "ssh_host_ed25519_key-cert.pub"), strings.TrimSpace(in.Certificate)+"\n"); err != nil {
			return err
		}
	}
	if in.ServerID != "" && !serverIDPattern.MatchString(in.ServerID) {
		return errors.New("Core sent an invalid Server ID")
	}
	keep := map[string]bool{}
	for _, login := range in.Logins {
		keep[login] = true
		names := login + "\n"
		if in.ServerID != "" {
			names += login + "@" + in.ServerID + "\n"
		}
		if err := write(filepath.Join(principals, login), names); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(principals)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			_ = os.Remove(filepath.Join(principals, e.Name()))
		}
	}
	return nil
}
