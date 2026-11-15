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
