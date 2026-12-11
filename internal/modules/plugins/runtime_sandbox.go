package plugins

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/sandbox"
)

// Handlers run with Deno's permissions, and around them as much of an
// operating-system sandbox as the host allows: on Linux with bubblewrap,
// new namespaces with Core's files out of sight and the network off when
// the handler reaches nothing; without it, when Core runs as root, as the
// unprivileged user nobody. Either way V8's heap is capped, and direct
// network access never reaches loopback, link-local or cloud metadata
// addresses, nor private ones unless the connection names such a host.

// pluginMemoryMB caps a handler's V8 heap unless Module.MemoryMB says
// otherwise; pluginProcesses caps the plugin user's processes and threads.
const (
	pluginMemoryMB  = 512
	pluginProcesses = 1024
)

// denied are address ranges handlers never reach directly, whatever a
// host name resolves to: Deno checks --deny-net against resolved
// addresses. Loopback is left out when a handler is allowed a loopback
// host (such as Core's own API address), and private ranges when the
// connection names a private or internal host.
var (
	deniedAlways      = []string{"0.0.0.0/8", "169.254.0.0/16", "100.100.100.200", "[fd00:ec2::254]"}
	deniedLoopback    = []string{"127.0.0.0/8", "[::1]"}
	deniedPrivate     = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10"}
	_, sharedSpace, _ = net.ParseCIDR("100.64.0.0/10")
)

// denyNet lists the ranges to deny for a run allowed hosts. private says
// the connection itself names a host, which may be on a private network.
func denyNet(allowed []string, private bool) []string {
	loopback := false
	for _, h := range allowed {
		host := h
		if x, _, err := net.SplitHostPort(h); err == nil {
			host = x
		}
		host = strings.Trim(host, "[]")
		ip := net.ParseIP(host)
		switch {
		case host == "localhost" || (ip != nil && ip.IsLoopback()):
			loopback = true
		case ip != nil && (ip.IsPrivate() || sharedSpace.Contains(ip)):
			private = true
		}
	}
	out := append([]string{}, deniedAlways...)
	if !loopback {
		out = append(out, deniedLoopback...)
	}
	if !private {
		out = append(out, deniedPrivate...)
	}
	return out
}

// privateLiteral says whether host (with or without a port) is localhost or
// an address literal on loopback, a private network or shared address
// space: the ranges denyNet leaves out for such a host.
func privateLiteral(host string) bool {
	if x, _, err := net.SplitHostPort(host); err == nil {
		host = x
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || sharedSpace.Contains(ip) || ip.IsUnspecified())
}

// hostPort gives a host its port: 80 for the host of an http field, else
// 443, so a handler reaches only the port it is meant to.
func hostPort(host string, http bool) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	port := "443"
	if http {
		port = "80"
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), port)
}

// denoProbe remembers, per Deno binary, whether it takes address ranges
// in --deny-net, and whether bubblewrap can run it as nobody.
var denoProbe sync.Map

type denoAbilities struct {
	denyRanges, bwrap bool
}

func probeDeno(deno string) denoAbilities {
	if v, ok := denoProbe.Load(deno); ok {
		return v.(denoAbilities)
	}
	var a denoAbilities
	if dir, err := os.MkdirTemp("", "wmi-deno-probe-*"); err == nil {
		file := filepath.Join(dir, "probe.js")
		if os.WriteFile(file, []byte("0;\n"), 0o600) == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			cmd := exec.CommandContext(ctx, deno, "run", "--quiet", "--no-prompt", "--no-config", "--deny-net="+strings.Join(denyNet(nil, false), ","), file)
			cmd.Env = []string{"NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1", "DENO_DIR=" + filepath.Join(dir, "cache"), "HOME=" + dir}
			a.denyRanges = cmd.Run() == nil
			cancel()
		}
		os.RemoveAll(dir)
	}
	if sandbox.Available() == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		args := bwrapArgs(sandbox.Wrap(sandbox.Profile{Mode: "process", Network: "none"}, os.TempDir(), map[string]bool{filepath.Dir(deno): false}, []string{deno, "--version"}, false))
		a.bwrap = exec.CommandContext(ctx, args[0], args[1:]...).Run() == nil
		cancel()
	}
	denoProbe.Store(deno, a)
	return a
}

// bwrapArgs runs a sandbox.Wrap command line as nobody inside its user
// namespace.
func bwrapArgs(wrapped []string) []string {
	return slices.Insert(wrapped, 1, "--unshare-user", "--uid", fmt.Sprint(pluginUID), "--gid", fmt.Sprint(pluginGID))
}

// confinement is how one handler run is confined beyond Deno's flags.
type confinement struct {
	// Bwrap runs Deno inside bubblewrap; Nobody runs it as the plugin user.
	Bwrap, Nobody bool
}

// command builds the handler's command line: Deno inside bubblewrap when
// it works here, else Deno itself, under prlimit when it runs as nobody.
func (c confinement) command(deno string, flags []string, code, dir, denoDir string, network bool) []string {
	argv := append([]string{deno}, flags...)
	if c.Bwrap {
		profile := sandbox.Profile{Mode: "process", Network: "full"}
		if !network {
			profile.Network = "none"
		}
		extra := map[string]bool{filepath.Dir(deno): false, code: false, denoDir: true}
		return bwrapArgs(sandbox.Wrap(profile, dir, extra, argv, false))
	}
	if c.Nobody {
		if prlimit, err := exec.LookPath("prlimit"); err == nil {
			return append([]string{prlimit, fmt.Sprintf("--nproc=%d", pluginProcesses), "--"}, argv...)
		}
	}
	return argv
}
