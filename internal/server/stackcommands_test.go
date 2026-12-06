package server

import (
	"strings"
	"testing"
)

// TestStackCommandsPermissions: setting a Stack command takes an instance
// administrator, is audited with the old and new command, and is refused
// to others; saving without changing commands needs nothing more.
func TestStackCommandsPermissions(t *testing.T) {
	f := newIncidentFixture(t)
	commands := func(cmd string) map[string]any {
		return map[string]any{"update": map[string]any{"mode": "script", "command": cmd, "timeoutSeconds": 3600}}
	}
	config := func(cmd string) map[string]any {
		return map[string]any{"source": "host", "hostFiles": []string{"/opt/mailcow-dockerized/docker-compose.yml"}, "workingDirectory": "/opt/mailcow-dockerized", "commands": commands(cmd)}
	}
	var saved struct {
		ID      string
		Version int
	}
	f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "mailcowdockerized", "definition": "", "configuration": config("./update.sh")}, 200), &saved)
	f.decode(f.call(f.admin, "PUT", "/api/stacks/"+saved.ID, map[string]any{"environmentId": f.env, "name": "mailcowdockerized", "definition": "", "configuration": config("./update.sh --force"), "version": saved.Version}, 200), &saved)
	var details []string
	rows, err := f.app.Changes.DB.Query(f.ctx, `SELECT details::text FROM audit WHERE action='stack.commands' AND resource=$1 ORDER BY created_at`, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		details = append(details, d)
	}
	rows.Close()
	if len(details) != 2 || !strings.Contains(details[1], `./update.sh --force`) || !strings.Contains(details[1], `"old"`) || !strings.Contains(details[1], `"./update.sh"`) {
		t.Fatalf("audit: %v", details)
	}
	// Saving the same commands again is not a change.
	f.decode(f.call(f.admin, "PUT", "/api/stacks/"+saved.ID, map[string]any{"environmentId": f.env, "name": "mailcowdockerized", "definition": "", "configuration": config("./update.sh --force"), "version": saved.Version}, 200), &saved)
	var count int
	_ = f.app.Changes.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='stack.commands' AND resource=$1`, saved.ID).Scan(&count)
	if count != 2 {
		t.Fatalf("unchanged commands audited: %d", count)
	}
	// An operator may not change them.
	f.call(f.operator, "PUT", "/api/stacks/"+saved.ID, map[string]any{"environmentId": f.env, "name": "mailcowdockerized", "definition": "", "configuration": config("./evil.sh"), "version": saved.Version}, 403)
	// A command is refused where it cannot run: no working directory.
	f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "other", "definition": "", "configuration": map[string]any{"source": "host", "hostFiles": []string{"/srv/other/compose.yaml"}, "commands": commands("./update.sh")}}, 400)
}
