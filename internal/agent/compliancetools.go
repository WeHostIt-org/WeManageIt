package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// maxToolReport caps a tool's report.
const maxToolReport = 16 << 20

// toolBinary finds an installed tool at fixed paths on the host. It must
// be owned by root and not writable by group or others; the agent never
// downloads tools.
func (c *Client) toolBinary(names ...string) (string, error) {
	for _, dir := range []string{"usr/sbin", "usr/bin", "usr/local/sbin", "usr/local/bin"} {
		for _, n := range names {
			p := c.host(dir, n)
			info, err := os.Stat(p)
			if err != nil || info.IsDir() {
				continue
			}
			if uid, _ := owner(info); uid > 0 || info.Mode().Perm()&0o022 != 0 {
				return "", fmt.Errorf("%s is not owned by root or is writable by others; WeManageIt will not run it", "/"+filepath.ToSlash(filepath.Join(dir, n)))
			}
			return "/" + filepath.ToSlash(filepath.Join(dir, n)), nil
		}
	}
	return "", fmt.Errorf("%s is not installed on this server", names[0])
}

// runHost runs a host command and returns its standard output, up to one
// byte more than maxToolReport, which tells a report that is too large.
func (c *Client) runHost(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, string, error) {
	argv := append([]string{name}, args...)
	if c.config.HostRoot != "/" {
		argv = append([]string{"chroot", c.config.HostRoot}, argv...)
	}
	run := c.osCommand
	if run == nil {
		run = exec.CommandContext
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := run(ctx, argv[0], argv[1:]...)
	platform.IsolateCommand(cmd)
	// Keep an environment the command runner set (tests).
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	cmd.Env = append(base, "LANG=C", "LC_ALL=C")
	var stdout toolOutput
	stdout.max = maxToolReport + 1
	var stderr tail
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	return stdout.buf.Bytes(), stderr.String(), err
}

// toolOutput keeps the first max bytes. The buffer is a named field, as an
// embedded one's ReadFrom would let io.Copy, which os/exec uses, go around
// Write and so around the limit.
type toolOutput struct {
	buf bytes.Buffer
	max int
}

func (l *toolOutput) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		if len(p) > room {
			l.buf.Write(p[:room])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

// complianceTool answers a "compliance-tool" task: Lynis, OpenSCAP or
// kube-bench, only with -compliance-tools and -host-root.
func (c *Client) complianceTool(ctx context.Context, task agentprotocol.Task) agentprotocol.ComplianceToolResult {
	var in agentprotocol.ComplianceToolRequest
	if err := json.Unmarshal(task.Body, &in); err != nil {
		return agentprotocol.ComplianceToolResult{Error: "invalid request"}
	}
	res := agentprotocol.ComplianceToolResult{Tool: in.Tool}
	if !c.config.ComplianceTools {
		res.Error = "Compliance tools are not enabled on this server. Restart the agent with -compliance-tools to let it run Lynis, OpenSCAP or kube-bench"
		return res
	}
	if c.config.HostRoot == "" {
		res.Error = "Compliance tools need host access: start the agent with -host-root"
		return res
	}
	timeout := time.Duration(in.Timeout) * time.Second
	if timeout <= 0 || timeout > time.Hour {
		timeout = 20 * time.Minute
	}
	id := strings.ReplaceAll(task.ID, "-", "")
	if len(id) > 16 {
		id = id[:16]
	}
	var report []byte
	var err error
	switch in.Tool {
	case "lynis":
		bin, e := c.toolBinary("lynis")
		if e != nil {
			res.Error = e.Error()
			return res
		}
		if v, _, e := c.runHost(ctx, time.Minute, bin, "show", "version"); e == nil {
			res.Version = strings.TrimSpace(string(v))
		}
		file := "/tmp/wmi-lynis-" + id + ".dat"
		_, stderr, e := c.runHost(ctx, timeout, bin, "audit", "system", "--cronjob", "--quiet", "--no-colors", "--report-file", file)
		res.Output = stderr
		report, err = os.ReadFile(c.host(strings.TrimPrefix(file, "/")))
		_ = os.Remove(c.host(strings.TrimPrefix(file, "/")))
		if err != nil && e != nil {
			err = fmt.Errorf("lynis: %v", e)
		}
	case "openscap":
		bin, e := c.toolBinary("oscap")
		if e != nil {
			res.Error = e.Error()
			return res
		}
		ds := in.Datastream
		if ds == "" {
			ds = c.defaultDatastream()
		}
		if ds == "" || strings.Contains(ds, "..") || !strings.HasPrefix(ds, "/usr/share/") {
			res.Error = "No SCAP Security Guide datastream found under /usr/share/xml/scap/ssg/content; install scap-security-guide or name one"
			return res
		}
		profile := in.Profile
		if profile == "" {
			profile = "xccdf_org.ssgproject.content_profile_cis_level1_server"
		}
		if v, _, e := c.runHost(ctx, time.Minute, bin, "--version"); e == nil {
			res.Version = strings.SplitN(strings.TrimSpace(string(v)), "\n", 2)[0]
		}
		file := "/tmp/wmi-arf-" + id + ".xml"
		_, stderr, e := c.runHost(ctx, timeout, bin, "xccdf", "eval", "--profile", profile, "--results-arf", file, ds)
		res.Output = stderr
		report, err = os.ReadFile(c.host(strings.TrimPrefix(file, "/")))
		_ = os.Remove(c.host(strings.TrimPrefix(file, "/")))
		// oscap exits 2 when some rules fail; the report is what counts.
		if err != nil && e != nil {
			err = fmt.Errorf("oscap: %v", e)
		}
	case "kube-bench":
		bin, e := c.toolBinary("kube-bench")
		if e != nil {
			res.Error = e.Error()
			return res
		}
		var stderr string
		report, stderr, err = c.runHost(ctx, timeout, bin, "--json")
		res.Output = stderr
		if len(report) > 0 {
			err = nil
		}
	default:
		res.Error = "unknown tool"
		return res
	}
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if len(report) > maxToolReport {
		res.Error = "the report is larger than 16 MiB"
		return res
	}
	sum := sha256.Sum256(report)
	res.Report, res.SHA256 = report, hex.EncodeToString(sum[:])
	if len(res.Output) > 8<<10 {
		res.Output = res.Output[len(res.Output)-8<<10:]
	}
	return res
}

// defaultDatastream is the SCAP Security Guide datastream for this OS.
func (c *Client) defaultDatastream() string {
	rel := osRelease(c.config.HostRoot)
	id, ver := rel["ID"], rel["VERSION_ID"]
	major, _, _ := strings.Cut(ver, ".")
	dir := "usr/share/xml/scap/ssg/content"
	for _, name := range []string{"ssg-" + id + strings.ReplaceAll(ver, ".", "") + "-ds.xml", "ssg-" + id + major + "-ds.xml", "ssg-" + id + "-ds.xml"} {
		if _, err := os.Stat(c.host(dir, name)); err == nil {
			return "/" + dir + "/" + name
		}
	}
	return ""
}

var _ = errors.New
