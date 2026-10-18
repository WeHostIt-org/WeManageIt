package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// agentName is a service, process or host name passed to a command as one
// argument: no leading dash (option injection), no spaces or shell
// characters.
var agentName = regexp.MustCompile(`^[A-Za-z0-9_.@:][A-Za-z0-9_.@:+-]{0,254}$`)

// serviceGOOS picks systemctl or sc; tests replace it.
var serviceGOOS = runtime.GOOS

const agentNeeded = "this check runs on an agent with -uptime"

func init() {
	RegisterAgentOnly("system-service", checkSystemService)
	RegisterValidator("system-service", validateAgentName("service name", func(s *Spec) string { return s.ServiceName }))
	RegisterAgentOnly("pm2", checkPM2)
	RegisterValidator("pm2", validateAgentName("process name", func(s *Spec) string { return s.ServiceName }))
	RegisterAgentOnly("tailscale-ping", checkTailscalePing)
	RegisterValidator("tailscale-ping", validateAgentName("Tailscale host", func(s *Spec) string { return s.TailscaleHost }))

	Register("docker", checkDocker)
	RegisterValidator("docker", func(s *Spec) error { return need("container", s.Container) })
}

func validateAgentName(what string, get func(*Spec) string) func(*Spec) error {
	return func(s *Spec) error {
		v := get(s)
		if err := need(what, v); err != nil {
			return err
		}
		if !agentName.MatchString(v) {
			return fmt.Errorf("%s %q may only hold letters, digits and . _ @ : + - and must not start with -", what, v)
		}
		return nil
	}
}

// agentArg returns the spec's name when it is safe as a command argument.
func agentArg(what, v string) (string, error) {
	if !agentName.MatchString(v) {
		return "", fmt.Errorf("%s %q is not valid", what, v)
	}
	return v, nil
}

// checkSystemService asks systemd (Linux) or the service manager
// (Windows) whether a service is running.
func checkSystemService(ctx context.Context, s *Spec, env *Env) Result {
	if env.Exec == nil {
		return fail(agentNeeded)
	}
	name, err := agentArg("service name", s.ServiceName)
	if err != nil {
		return fail("%s", err)
	}
	if serviceGOOS == "windows" {
		out, err := env.Exec(ctx, "sc", "query", name)
		text := string(out)
		if strings.Contains(text, "FAILED 1060") {
			return fail("service %s not found", name)
		}
		for _, l := range strings.Split(text, "\n") {
			k, v, found := strings.Cut(l, ":")
			if !found || strings.TrimSpace(k) != "STATE" {
				continue
			}
			// "STATE              : 4  RUNNING"
			f := strings.Fields(v)
			if len(f) < 2 {
				break
			}
			state := strings.ToLower(f[1])
			if f[1] == "RUNNING" {
				return ok("running")
			}
			return fail("%s", strings.ReplaceAll(state, "_", " "))
		}
		if err != nil {
			return fail("sc query: %s", agentErr(out, err))
		}
		return fail("sc query printed no state")
	}
	out, err := env.Exec(ctx, "systemctl", "is-active", name)
	state := strings.TrimSpace(firstLine(string(out)))
	switch {
	case state == "active":
		return ok("active")
	case state != "":
		// is-active exits non-zero for every other state.
		return fail("%s", state)
	case err != nil:
		return fail("systemctl: %s", agentErr(out, err))
	}
	return fail("systemctl printed no state")
}

// checkPM2 finds a PM2 process by name in pm2 jlist; it is up when every
// instance is online.
func checkPM2(ctx context.Context, s *Spec, env *Env) Result {
	if env.Exec == nil {
		return fail(agentNeeded)
	}
	name, err := agentArg("process name", s.ServiceName)
	if err != nil {
		return fail("%s", err)
	}
	out, err := env.Exec(ctx, "pm2", "jlist")
	var list []struct {
		Name   string `json:"name"`
		PM2Env struct {
			Status string `json:"status"`
		} `json:"pm2_env"`
	}
	parsed := false
	// PM2 may print notices ("[PM2] Spawning PM2 daemon") before the list.
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") && json.Unmarshal([]byte(l), &list) == nil {
			parsed = true
			break
		}
	}
	if !parsed {
		if err != nil {
			return fail("pm2 jlist: %s", agentErr(out, err))
		}
		return fail("pm2 jlist printed no process list")
	}
	total, online := 0, 0
	other := ""
	for _, p := range list {
		if p.Name != name {
			continue
		}
		total++
		if p.PM2Env.Status == "online" {
			online++
		} else if other == "" {
			other = p.PM2Env.Status
		}
	}
	switch {
	case total == 0:
		return fail("process %s not found in PM2", name)
	case online == total && total == 1:
		return ok("online")
	case online == total:
		return ok("online (%d instances)", total)
	case total == 1:
		return fail("%s", other)
	}
	return fail("%d of %d instances %s", total-online, total, other)
}

var tailscalePong = regexp.MustCompile(`pong from (\S+) .*\bin ([0-9.]+)(µs|us|ms|s)\b`)

// checkTailscalePing pings a tailnet host with tailscale ping.
func checkTailscalePing(ctx context.Context, s *Spec, env *Env) Result {
	if env.Exec == nil {
		return fail(agentNeeded)
	}
	host, err := agentArg("Tailscale host", s.TailscaleHost)
	if err != nil {
		return fail("%s", err)
	}
	wait := 5 * time.Second
	if d, ok := ctx.Deadline(); ok {
		// Leave the command a margin to answer; the extra half second
		// keeps coarse clocks from rounding up to the whole deadline.
		wait = max(time.Until(d)-1500*time.Millisecond, time.Second)
	}
	out, err := env.Exec(ctx, "tailscale", "ping", "--c", "1", "--timeout", fmt.Sprintf("%ds", int(wait.Seconds())), host)
	for _, l := range strings.Split(string(out), "\n") {
		m := tailscalePong.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		r := ok("%s", strings.TrimSpace(l))
		if d, perr := time.ParseDuration(m[2] + strings.Replace(m[3], "µs", "us", 1)); perr == nil {
			r.Latency = d
		}
		return r
	}
	if err != nil {
		return fail("tailscale ping: %s", agentErr(out, err))
	}
	if l := strings.TrimSpace(lastLine(string(out))); l != "" {
		return fail("%s", l)
	}
	return fail("no pong from %s", host)
}

// agentErr is a command's last output line, or its error.
func agentErr(out []byte, err error) string {
	if l := strings.TrimSpace(lastLine(string(out))); l != "" {
		return browserTrim(l, 200)
	}
	return err.Error()
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return l
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// checkDocker reports a container's state from its engine, as Kuma's
// Docker monitor does: up while running and, with a health check, healthy.
func checkDocker(ctx context.Context, s *Spec, env *Env) Result {
	if env.Docker == nil {
		return fail("no Docker engine for this monitor")
	}
	st, err := env.Docker(ctx, s.Container)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fail("Docker engine did not answer")
		}
		return fail("%s", err)
	}
	if !st.Exists {
		return fail("container not found")
	}
	switch st.State {
	case "running":
		switch st.Health {
		case "":
			return ok("running")
		case "healthy":
			return ok("running, healthy")
		case "starting":
			return fail("running, health check starting")
		}
		return fail("%s", st.Health)
	case "exited", "dead":
		return fail("%s (code %d)", st.State, st.ExitCode)
	case "restarting":
		return fail("restarting (%d restarts)", st.RestartCount)
	case "":
		return fail("container state unknown")
	}
	return fail("%s", st.State)
}
