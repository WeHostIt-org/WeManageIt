package probe

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeExec answers one command with fixed output and records the call.
type fakeExec struct {
	out  string
	err  error
	call []string
}

func (f *fakeExec) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	f.call = append([]string{name}, args...)
	return []byte(f.out), f.err
}

func TestAgentOnly(t *testing.T) {
	exit := errors.New("exit status 3")
	pm2List := `[{"name":"api","pm2_env":{"status":"online"}},{"name":"worker","pm2_env":{"status":"online"}},{"name":"worker","pm2_env":{"status":"stopped"}},{"name":"cron","pm2_env":{"status":"errored"}}]`
	tests := []struct {
		name string
		goos string
		spec Spec
		out  string
		err  error
		up   bool
		msg  string
		cmd  []string
	}{
		{name: "systemd active", goos: "linux", spec: Spec{Type: "system-service", ServiceName: "nginx.service"}, out: "active\n",
			up: true, msg: "active", cmd: []string{"systemctl", "is-active", "nginx.service"}},
		{name: "systemd failed", goos: "linux", spec: Spec{Type: "system-service", ServiceName: "nginx"}, out: "failed\n", err: exit, msg: "failed"},
		{name: "systemd inactive", goos: "linux", spec: Spec{Type: "system-service", ServiceName: "getty@tty1"}, out: "inactive\n", err: exit, msg: "inactive"},
		{name: "systemd missing", goos: "linux", spec: Spec{Type: "system-service", ServiceName: "nginx"}, err: errors.New(`exec: "systemctl": executable file not found in $PATH`),
			msg: `systemctl: exec: "systemctl": executable file not found in $PATH`},
		{name: "windows running", goos: "windows", spec: Spec{Type: "system-service", ServiceName: "Spooler"},
			out: "\r\nSERVICE_NAME: Spooler \r\n        TYPE               : 110  WIN32_OWN_PROCESS\r\n        STATE              : 4  RUNNING \r\n", up: true, msg: "running",
			cmd: []string{"sc", "query", "Spooler"}},
		{name: "windows stopped", goos: "windows", spec: Spec{Type: "system-service", ServiceName: "Spooler"},
			out: "SERVICE_NAME: Spooler\r\n        STATE              : 1  STOPPED\r\n", err: exit, msg: "stopped"},
		{name: "windows start pending", goos: "windows", spec: Spec{Type: "system-service", ServiceName: "Spooler"},
			out: "        STATE              : 2  START_PENDING\r\n", msg: "start pending"},
		{name: "windows unknown", goos: "windows", spec: Spec{Type: "system-service", ServiceName: "nope"},
			out: "[SC] EnumQueryServicesStatus:OpenService FAILED 1060:\r\n\r\nThe specified service does not exist as an installed service.\r\n", err: exit, msg: "service nope not found"},
		{name: "pm2 online", spec: Spec{Type: "pm2", ServiceName: "api"}, out: "[PM2] Spawning PM2 daemon\n" + pm2List + "\n", up: true, msg: "online", cmd: []string{"pm2", "jlist"}},
		{name: "pm2 partly stopped", spec: Spec{Type: "pm2", ServiceName: "worker"}, out: pm2List, msg: "1 of 2 instances stopped"},
		{name: "pm2 errored", spec: Spec{Type: "pm2", ServiceName: "cron"}, out: pm2List, msg: "errored"},
		{name: "pm2 not found", spec: Spec{Type: "pm2", ServiceName: "web"}, out: pm2List, msg: "process web not found in PM2"},
		{name: "pm2 broken", spec: Spec{Type: "pm2", ServiceName: "web"}, out: "pm2: command not found\n", err: errors.New("exit status 127"), msg: "pm2 jlist: pm2: command not found"},
		{name: "tailscale pong", spec: Spec{Type: "tailscale-ping", TailscaleHost: "nas"}, out: "pong from nas (100.101.102.103) via DERP(fra) in 45ms\n",
			up: true, msg: "pong from nas (100.101.102.103) via DERP(fra) in 45ms"},
		{name: "tailscale direct", spec: Spec{Type: "tailscale-ping", TailscaleHost: "100.101.102.103"}, out: "pong from nas (100.101.102.103) via 192.168.1.20:41641 in 1.5ms\n",
			up: true, msg: "pong from nas (100.101.102.103) via 192.168.1.20:41641 in 1.5ms"},
		{name: "tailscale timeout", spec: Spec{Type: "tailscale-ping", TailscaleHost: "nas"}, out: "timeout waiting for ping reply\n", err: errors.New("exit status 1"),
			msg: "tailscale ping: timeout waiting for ping reply"},
	}
	defer func(g string) { serviceGOOS = g }(serviceGOOS)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			serviceGOOS = tt.goos
			if err := Validate(&tt.spec); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			if !AgentOnly(tt.spec.Type) {
				t.Fatalf("%s is not agent-only", tt.spec.Type)
			}
			f := &fakeExec{out: tt.out, err: tt.err}
			r := Run(context.Background(), &tt.spec, &Env{Exec: f.run})
			if r.Up != tt.up || r.Message != tt.msg {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, tt.up, tt.msg)
			}
			if tt.cmd != nil && !slices.Equal(f.call, tt.cmd) {
				t.Fatalf("ran %q, want %q", f.call, tt.cmd)
			}
		})
	}
}

func TestAgentOnlySettings(t *testing.T) {
	r := Run(context.Background(), &Spec{Type: "pm2", ServiceName: "api"}, &Env{})
	if r.Up || r.Message != agentNeeded {
		t.Fatalf("without Exec: up=%v %q", r.Up, r.Message)
	}

	f := &fakeExec{out: "pong from nas (100.1.1.1) via DERP(fra) in 7ms"}
	s := Spec{Type: "tailscale-ping", TailscaleHost: "nas", TimeoutMs: 10000}
	r = Run(context.Background(), &s, &Env{Exec: f.run})
	if r.Latency != 7*time.Millisecond {
		t.Fatalf("latency %v, want 7ms", r.Latency)
	}
	if want := []string{"tailscale", "ping", "--c", "1", "--timeout", "8s", "nas"}; !slices.Equal(f.call, want) {
		t.Fatalf("ran %q, want %q", f.call, want)
	}

	bad := []string{"", "-x", "--help", "a b", "a;b", "$(id)", "a|b", "a`b`", "a/b", "a\nb", strings.Repeat("a", 300)}
	for _, typ := range []string{"system-service", "pm2", "tailscale-ping"} {
		for _, name := range bad {
			s := Spec{Type: typ, ServiceName: name, TailscaleHost: name}
			if Validate(&s) == nil {
				t.Fatalf("Validate(%s, %q) passed", typ, name)
			}
			// The check refuses it too, without running anything.
			f := &fakeExec{}
			if r := Run(context.Background(), &s, &Env{Exec: f.run}); r.Up || f.call != nil {
				t.Fatalf("%s %q: up=%v, ran %q", typ, name, r.Up, f.call)
			}
		}
	}
}

func TestDocker(t *testing.T) {
	tests := []struct {
		state ContainerState
		err   error
		up    bool
		msg   string
	}{
		{ContainerState{Exists: true, State: "running"}, nil, true, "running"},
		{ContainerState{Exists: true, State: "running", Health: "healthy"}, nil, true, "running, healthy"},
		{ContainerState{Exists: true, State: "running", Health: "unhealthy"}, nil, false, "unhealthy"},
		{ContainerState{Exists: true, State: "running", Health: "starting"}, nil, false, "running, health check starting"},
		{ContainerState{Exists: true, State: "exited", ExitCode: 137}, nil, false, "exited (code 137)"},
		{ContainerState{Exists: true, State: "restarting", RestartCount: 4}, nil, false, "restarting (4 restarts)"},
		{ContainerState{Exists: true, State: "paused"}, nil, false, "paused"},
		{ContainerState{}, nil, false, "container not found"},
		{ContainerState{}, errors.New("Cannot connect to the Docker daemon"), false, "Cannot connect to the Docker daemon"},
	}
	for _, tt := range tests {
		var asked string
		env := &Env{Docker: func(ctx context.Context, c string) (ContainerState, error) {
			asked = c
			return tt.state, tt.err
		}}
		s := Spec{Type: "docker", Container: "web-1"}
		r := Run(context.Background(), &s, env)
		if r.Up != tt.up || r.Message != tt.msg || asked != "web-1" {
			t.Fatalf("%+v: got up=%v %q (asked %q), want up=%v %q", tt.state, r.Up, r.Message, asked, tt.up, tt.msg)
		}
	}
	if r := Run(context.Background(), &Spec{Type: "docker", Container: "x"}, &Env{}); r.Up || r.Message != "no Docker engine for this monitor" {
		t.Fatalf("without engine: up=%v %q", r.Up, r.Message)
	}
	if Validate(&Spec{Type: "docker"}) == nil {
		t.Fatal("Validate passed without a container")
	}
}
