package server

import (
	"testing"

	"wemanageit/internal/platform"
)

// TestAgentLogAllowPaths covers Security 18 (M-15): a server's writers may
// allow log files under /var/log only; other paths need an administrator,
// and root's home and Docker's container directories are refused for
// everyone.
func TestAgentLogAllowPaths(t *testing.T) {
	f := newInfraFixture(t, "sec18", nil)
	env := platform.ID()
	if _, err := f.app.Metrics.DB.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'edge-18',$2)`, env, "agent://"+env); err != nil {
		t.Fatal(err)
	}
	operator := f.user("sec18-operator", "operator")
	path := "/api/observe/agent-logs/" + env
	settings := func(version int, allow []string, files ...string) map[string]any {
		sources := []map[string]any{{"kind": "journald"}}
		if len(files) > 0 {
			sources = append(sources, map[string]any{"kind": "file", "paths": files})
		}
		return map[string]any{"mode": "all", "sources": sources, "allowPaths": allow, "redact": true, "version": version}
	}
	// Writers: /var/log is theirs, by default too; anything else is refused.
	f.call(operator, "PUT", path, settings(0, nil, "/var/log/nginx/*.log"), 200)
	f.call(operator, "PUT", path, settings(1, []string{"/srv/app/logs"}, "/srv/app/logs/app.log"), 403)
	f.call(operator, "PUT", path, settings(1, []string{"/etc"}), 403)
	f.call(operator, "PUT", path, settings(1, []string{"/var/log/app"}, "/var/log/app/app.log"), 200)
	// An administrator allows another path; the writer may keep it.
	f.call(f.admin, "PUT", path, settings(2, []string{"/var/log", "/srv/app/logs"}, "/srv/app/logs/app.log"), 200)
	f.call(operator, "PUT", path, settings(3, []string{"/var/log", "/srv/app/logs"}, "/srv/app/logs/app.log"), 200)
	f.call(operator, "PUT", path, settings(4, []string{"/var/log", "/srv/app/logs", "/opt"}), 403)
	// Never readable, even for an administrator.
	for _, p := range []string{"/root", "/root/app", "/var/lib/docker/containers", "/var/lib/docker", "/etc/docker"} {
		f.call(f.admin, "PUT", path, settings(4, []string{p}), 400)
	}
	// Docker's container configs stay out of reach through a broader path.
	f.call(f.admin, "PUT", path, settings(4, []string{"/var/lib"}, "/var/lib/docker/containers/x/config.v2.json"), 400)
}

// TestAgentLogEventChannels: a server's writers may read the Windows Event
// Log's System, Application and Setup channels; others, such as Security,
// need an administrator, and stay once added. (WMI-1651)
func TestAgentLogEventChannels(t *testing.T) {
	f := newInfraFixture(t, "winlog", nil)
	env := platform.ID()
	if _, err := f.app.Metrics.DB.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'win-01',$2)`, env, "agent://"+env); err != nil {
		t.Fatal(err)
	}
	operator := f.user("winlog-operator", "operator")
	path := "/api/observe/agent-logs/" + env
	settings := func(version int, channels ...string) map[string]any {
		return map[string]any{"mode": "errors", "sources": []map[string]any{{"kind": "eventlog", "channels": channels}}, "allowPaths": []string{}, "redact": true, "version": version}
	}
	f.call(operator, "PUT", path, settings(0, "system", "Application"), 200)
	f.call(operator, "PUT", path, settings(1, "System", "Security"), 403)
	f.call(f.admin, "PUT", path, settings(1, "/r:other-server"), 400)
	f.call(f.admin, "PUT", path, settings(1, "System", "Security", "Microsoft-Windows-TaskScheduler/Operational"), 200)
	f.call(operator, "PUT", path, settings(2, "Security"), 200)
	f.call(operator, "PUT", path, settings(3, "Windows PowerShell"), 403)
}
