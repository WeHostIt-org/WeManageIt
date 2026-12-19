package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Limits on what a Fail2ban status reports.
const (
	fail2banMaxJails  = 200
	fail2banMaxBans   = 5000
	fail2banMaxOutput = 8 << 20
)

// fail2banJailName is what a jail may be called in a request; jails are
// also checked against the ones Fail2ban lists.
var fail2banJailName = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,64}$`)

// f2bRun runs fail2ban-client with args and returns its output (stdout and
// stderr) and exit code; err is set only when it could not run at all.
type f2bRun func(ctx context.Context, args ...string) (string, int, error)

// capped keeps the first max bytes written to it.
type capped struct {
	buf bytes.Buffer
	max int
	cut bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room < len(p) {
		c.cut = true
		if room > 0 {
			c.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

// fail2banHostBinary reports whether the host has fail2ban-client.
func fail2banHostBinary(root string) bool { return hostBinary(root, "fail2ban-client") }

// hostBinary reports whether the host has a program in its usual places.
func hostBinary(root, name string) bool {
	_, ok := hostBinaryPath(root, name)
	return ok
}

// hostBinaryPath finds a program in the host's usual places and returns
// its absolute path as the host sees it (inside root), so it is run by
// that path and never looked up in PATH.
func hostBinaryPath(root, name string) (string, bool) {
	for _, dir := range []string{"usr/bin", "usr/local/bin", "usr/sbin", "bin", "sbin", "usr/local/sbin"} {
		if st, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), name)); err == nil && !st.IsDir() {
			return "/" + dir + "/" + name, true
		}
	}
	return "", false
}

// fail2banRunner finds where Fail2ban runs: on the host (-host-root) when
// it has fail2ban-client, else in a running container whose image is named
// fail2ban. mode is "host" or "container:<name>"; a nil runner with state
// and message says why there is none.
func (c *Client) fail2banRunner(ctx context.Context) (run f2bRun, mode, state, message string) {
	return c.toolRunner(ctx, "fail2ban-client", "fail2ban", "Fail2ban", fail2banMaxOutput)
}

// toolRunner finds where a security tool runs, for the fixed commands
// Fail2ban and CrowdSec are read and changed with: on the host
// (-host-root) when it has binary, else in the first running container
// whose image name contains image. Output is capped at max bytes. mode is
// "host" or "container:<name>"; a nil runner with state and message says
// why there is none.
func (c *Client) toolRunner(ctx context.Context, binary, image, product string, max int) (run f2bRun, mode, state, message string) {
	if root := c.config.HostRoot; root != "" && hostBinary(root, binary) {
		return c.hostTool(root, binary, max), "host", "", ""
	}
	if id, name, ok := c.toolContainer(ctx, image); ok {
		return c.containerTool(id, binary, max), "container:" + name, "", ""
	}
	if c.config.HostRoot == "" {
		return nil, "", agentprotocol.Fail2banUnavailable, "Start the agent with -host-root to read " + product + " on the host"
	}
	return nil, "", agentprotocol.Fail2banNotInstalled, product + " is not installed on this Server"
}

// hostTool runs a fixed program on the host (chrooted into root unless it
// is /), its arguments each their own, never through a shell.
func (c *Client) hostTool(root, binary string, max int) f2bRun {
	return func(ctx context.Context, args ...string) (string, int, error) {
		argv := append([]string{binary}, args...)
		if root != "/" {
			argv = append([]string{"chroot", root}, argv...)
		}
		start := c.osCommand
		if start == nil {
			start = exec.CommandContext
		}
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := start(ctx, argv[0], argv[1:]...)
		platform.IsolateCommand(cmd)
		base := cmd.Env
		if base == nil {
			base = os.Environ()
		}
		cmd.Env = append(base, "LANG=C", "LC_ALL=C")
		out := &capped{max: max}
		cmd.Stdout, cmd.Stderr = out, out
		cmd.WaitDelay = 5 * time.Second
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return out.buf.String(), exit.ExitCode(), nil
		}
		if err != nil {
			return out.buf.String(), -1, err
		}
		return out.buf.String(), 0, nil
	}
}

// toolContainer finds the first running container whose image name
// contains image.
func (c *Client) toolContainer(ctx context.Context, image string) (id, name string, ok bool) {
	if c.docker == nil {
		return "", "", false
	}
	var list []struct {
		ID    string `json:"Id"`
		Image string
		Names []string
	}
	if err := c.dockerJSON(ctx, "GET", "/containers/json", nil, &list); err != nil {
		return "", "", false
	}
	for _, ct := range list {
		if !strings.Contains(strings.ToLower(ct.Image), image) {
			continue
		}
		id, name = ct.ID, ct.ID
		if len(name) > 12 {
			name = name[:12]
		}
		if len(ct.Names) > 0 {
			name = strings.TrimPrefix(ct.Names[0], "/")
		}
		return id, name, true
	}
	return "", "", false
}

// containerTool runs a fixed program inside a container.
func (c *Client) containerTool(id, binary string, max int) f2bRun {
	return func(ctx context.Context, args ...string) (string, int, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		out := &capped{max: max}
		code, err := c.dockerExec(ctx, id, append([]string{binary}, args...), []string{"LANG=C", "LC_ALL=C"}, out)
		return out.buf.String(), code, err
	}
}

// fail2banLocation is the host's time zone, which fail2ban-client prints
// ban times in.
func (c *Client) fail2banLocation(mode string) *time.Location {
	if mode == "host" && c.config.HostRoot != "" {
		if b, err := os.ReadFile(filepath.Join(c.config.HostRoot, "etc", "localtime")); err == nil {
			if loc, err := time.LoadLocationFromTZData("host", b); err == nil {
				return loc
			}
		}
	}
	return time.Local
}

// fail2banStatus answers a Fail2banStatusTask.
func (c *Client) fail2banStatus(ctx context.Context) agentprotocol.Fail2banStatus {
	run, mode, state, message := c.fail2banRunner(ctx)
	if run == nil {
		return agentprotocol.Fail2banStatus{State: state, Message: message, Jails: []agentprotocol.Fail2banJail{}, CheckedAt: time.Now().UTC()}
	}
	res := readFail2ban(ctx, run, c.fail2banLocation(mode))
	res.Mode = mode
	return res
}

// readFail2ban reads Fail2ban's version, jails, counters, settings and
// banned addresses through run, read-only.
func readFail2ban(ctx context.Context, run f2bRun, loc *time.Location) agentprotocol.Fail2banStatus {
	res := agentprotocol.Fail2banStatus{State: agentprotocol.Fail2banOK, Jails: []agentprotocol.Fail2banJail{}, CheckedAt: time.Now().UTC()}
	out, code, err := run(ctx, "ping")
	switch {
	case err != nil:
		res.State, res.Message = agentprotocol.Fail2banError, "Could not run fail2ban-client: "+err.Error()
		return res
	case code != 0:
		res.State, res.Message = agentprotocol.Fail2banNotRunning, "Fail2ban is not running: "+firstLine(out)
		return res
	}
	if out, code, err = run(ctx, "version"); err == nil && code == 0 {
		res.Version = parseFail2banVersion(out)
	}
	out, code, err = run(ctx, "status")
	if err != nil || code != 0 {
		res.State, res.Message = agentprotocol.Fail2banError, "fail2ban-client status failed: "+firstLine(out)
		return res
	}
	jails := parseFail2banJailList(out)
	if len(jails) > fail2banMaxJails {
		jails, res.Truncated = jails[:fail2banMaxJails], true
	}
	for _, name := range jails {
		if ctx.Err() != nil {
			res.State, res.Message = agentprotocol.Fail2banError, "Reading Fail2ban took too long"
			return res
		}
		out, code, err := run(ctx, "status", name)
		if err != nil || code != 0 {
			continue
		}
		j, listed := parseFail2banJail(out)
		j.Name = name
		for key, dst := range map[string]**int{"bantime": &j.BanTime, "findtime": &j.FindTime, "maxretry": &j.MaxRetry} {
			if out, code, err := run(ctx, "get", name, key); err == nil && code == 0 {
				if n, err := strconv.Atoi(strings.TrimSpace(out)); err == nil {
					*dst = &n
				}
			}
		}
		// Fail2ban 1.0 and later tell when each ban started and ends.
		if out, code, err := run(ctx, "get", name, "banip", "--with-time"); err == nil && code == 0 && withTime.MatchString(out) {
			j.Bans = parseFail2banBanTimes(out, loc)
		} else {
			for _, a := range listed {
				j.Bans = append(j.Bans, agentprotocol.Fail2banBan{Address: a})
			}
		}
		if j.Bans == nil {
			j.Bans = []agentprotocol.Fail2banBan{}
		}
		if len(j.Bans) > fail2banMaxBans {
			j.Bans, res.Truncated = j.Bans[:fail2banMaxBans], true
		}
		res.Jails = append(res.Jails, j)
	}
	return res
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

var fail2banVersion = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?(?:\.dev\d*)?`)

// parseFail2banVersion reads "1.0.2" or "Fail2Ban v0.11.2".
func parseFail2banVersion(out string) string {
	return fail2banVersion.FindString(out)
}

// fail2banField is a "|- Name:\tvalue" line of fail2ban-client status.
func fail2banField(line string) (string, string, bool) {
	line = strings.TrimLeft(line, " |`-")
	k, v, ok := strings.Cut(line, ":")
	return strings.TrimSpace(k), strings.TrimSpace(v), ok
}

// parseFail2banJailList reads the jail list of fail2ban-client status.
func parseFail2banJailList(out string) []string {
	jails := []string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := fail2banField(line); ok && k == "Jail list" {
			for _, j := range strings.Split(v, ",") {
				if j = strings.TrimSpace(j); fail2banJailName.MatchString(j) {
					jails = append(jails, j)
				}
			}
		}
	}
	return jails
}

// parseFail2banJail reads fail2ban-client status <jail>: its counters and
// the banned addresses it lists.
func parseFail2banJail(out string) (agentprotocol.Fail2banJail, []string) {
	var j agentprotocol.Fail2banJail
	var banned []string
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := fail2banField(line)
		if !ok {
			continue
		}
		n, _ := strconv.ParseInt(v, 10, 64)
		switch k {
		case "Currently failed":
			j.CurrentFailed = int(n)
		case "Total failed":
			j.TotalFailed = n
		case "Currently banned":
			j.CurrentBanned = int(n)
		case "Total banned":
			j.TotalBanned = n
		case "Banned IP list":
			for _, a := range strings.Fields(v) {
				if addr, err := netip.ParseAddr(a); err == nil {
					banned = append(banned, addr.String())
				}
			}
		}
	}
	return j, banned
}

// withTime is a line of fail2ban-client get <jail> banip --with-time:
// "203.0.113.5 \t2026-11-02 10:00:00 + 600 = 2026-11-02 10:10:00".
var withTime = regexp.MustCompile(`(?m)^(\S+)\s+(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d) \+ (-?\d+) = (\S+ \S+)`)

func parseFail2banBanTimes(out string, loc *time.Location) []agentprotocol.Fail2banBan {
	bans := []agentprotocol.Fail2banBan{}
	for _, m := range withTime.FindAllStringSubmatch(out, -1) {
		addr, err := netip.ParseAddr(m[1])
		if err != nil {
			continue
		}
		b := agentprotocol.Fail2banBan{Address: addr.String()}
		if t, err := time.ParseInLocation(time.DateTime, m[2], loc); err == nil {
			t = t.UTC()
			b.BannedAt = &t
			// A negative ban time is permanent.
			if secs, _ := strconv.Atoi(m[3]); secs >= 0 {
				end := t.Add(time.Duration(secs) * time.Second)
				b.EndsAt = &end
			}
		}
		bans = append(bans, b)
	}
	return bans
}

// checkFail2banAction validates an action's operation, jail and address.
func checkFail2banAction(in agentprotocol.Fail2banAction) (agentprotocol.Fail2banAction, error) {
	if in.Op != "ban" && in.Op != "unban" {
		return in, errors.New("Unknown Fail2ban operation")
	}
	if !fail2banJailName.MatchString(in.Jail) {
		return in, errors.New("Invalid jail name")
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(in.Address))
	if err != nil || addr.Zone() != "" {
		return in, errors.New("Give one IPv4 or IPv6 address")
	}
	in.Address = addr.Unmap().String()
	return in, nil
}

// fail2banAction answers a Fail2banActionTask: it bans or unbans one
// address in one jail that Fail2ban lists.
func (c *Client) fail2banAction(ctx context.Context, task agentprotocol.Task) agentprotocol.Fail2banActionResult {
	var in agentprotocol.Fail2banAction
	if err := json.Unmarshal(task.Body, &in); err != nil {
		return agentprotocol.Fail2banActionResult{Message: "Invalid request"}
	}
	run, _, _, message := c.fail2banRunner(ctx)
	if run == nil {
		return agentprotocol.Fail2banActionResult{Message: message}
	}
	return runFail2banAction(ctx, run, in)
}

func runFail2banAction(ctx context.Context, run f2bRun, in agentprotocol.Fail2banAction) agentprotocol.Fail2banActionResult {
	in, err := checkFail2banAction(in)
	if err != nil {
		return agentprotocol.Fail2banActionResult{Message: err.Error()}
	}
	out, code, err := run(ctx, "status")
	if err != nil || code != 0 {
		return agentprotocol.Fail2banActionResult{Message: "Fail2ban is not running: " + firstLine(out)}
	}
	found := false
	for _, j := range parseFail2banJailList(out) {
		found = found || j == in.Jail
	}
	if !found {
		return agentprotocol.Fail2banActionResult{Message: fmt.Sprintf("Fail2ban has no jail %q", in.Jail)}
	}
	verb := "banip"
	if in.Op == "unban" {
		verb = "unbanip"
	}
	out, code, err = run(ctx, "set", in.Jail, verb, in.Address)
	res := agentprotocol.Fail2banActionResult{Output: firstLine(out)}
	switch {
	case err != nil:
		res.Message = "Could not run fail2ban-client: " + err.Error()
	case code != 0:
		res.Message = "fail2ban-client refused: " + firstLine(out)
	default:
		res.OK = true
	}
	return res
}
