package server

import (
	"net/http"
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

// TestStackCommandPlacePermissions: a relative command such as ./update.sh
// is found in the working directory, so on a Stack with commands changing
// the working directory, the source or the Stack's files on the Server
// takes what changing the commands takes, and is audited with them. A
// person raised to edit and deploy the Stack may still change them on a
// Stack without commands.
func TestStackCommandPlacePermissions(t *testing.T) {
	f := newIncidentFixture(t)
	type stack struct {
		ID      string
		Version int
	}
	host := func(dir string, scripted bool) map[string]any {
		c := map[string]any{"source": "host", "hostFiles": []string{dir + "/docker-compose.yml"}, "workingDirectory": dir}
		if scripted {
			c["commands"] = map[string]any{"update": map[string]any{"mode": "script", "command": "./update.sh --force"}}
		}
		return c
	}
	save := func(c *http.Client, s *stack, name string, config map[string]any, definition string, want int) []byte {
		t.Helper()
		body := f.call(c, "PUT", "/api/stacks/"+s.ID, map[string]any{"environmentId": f.env, "name": name, "definition": definition, "configuration": config, "version": s.Version}, want)
		if want == 200 {
			f.decode(body, s)
		}
		return body
	}
	var scripted, plain stack
	f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "mailcow", "definition": "", "configuration": host("/opt/mailcow", true)}, 200), &scripted)
	f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "plain", "definition": "", "configuration": host("/opt/plain", false)}, 200), &plain)
	// The viewer may edit and deploy both Stacks and write to the Server.
	viewer := "user:" + f.ids["inc-viewer"]
	for _, g := range []map[string]any{
		{"principal": viewer, "kind": "server", "target": f.env, "level": "write"},
		{"principal": viewer, "kind": "stack", "target": scripted.ID, "level": "write"},
		{"principal": viewer, "kind": "stack", "target": scripted.ID, "level": "execute"},
		{"principal": viewer, "kind": "stack", "target": plain.ID, "level": "write"},
		{"principal": viewer, "kind": "stack", "target": plain.ID, "level": "execute"},
	} {
		g["specific"] = []string{}
		f.call(f.admin, "POST", "/api/iam/permissions", g, 200)
	}
	changes := map[string]func(dir string, scripted bool) (map[string]any, string){
		"workingDirectory": func(dir string, s bool) (map[string]any, string) {
			c := host(dir, s)
			c["workingDirectory"] = "/opt/attacker"
			return c, ""
		},
		"hostFiles": func(dir string, s bool) (map[string]any, string) {
			c := host(dir, s)
			c["hostFiles"] = []string{"/opt/attacker/docker-compose.yml"}
			return c, ""
		},
		"hostEnvFiles": func(dir string, s bool) (map[string]any, string) {
			c := host(dir, s)
			c["hostEnvFiles"] = []string{"/opt/attacker/.env"}
			return c, ""
		},
		"source": func(dir string, s bool) (map[string]any, string) {
			return map[string]any{"source": "editor", "files": []any{}, "hostFiles": []string{}}, "services: {}\n"
		},
	}
	for field, change := range changes {
		c, definition := change("/opt/mailcow", true)
		if body := save(f.viewer, &scripted, "mailcow", c, definition, 403); !strings.Contains(string(body), "instance administrators") {
			t.Fatalf("%s on a Stack with commands: %s", field, body)
		}
	}
	// The same changes work on a Stack without commands; each starts from
	// the Stack's own settings again.
	for _, field := range []string{"workingDirectory", "hostFiles", "hostEnvFiles", "source"} {
		c, definition := changes[field]("/opt/plain", false)
		save(f.viewer, &plain, "plain", c, definition, 200)
		if field != "source" {
			save(f.viewer, &plain, "plain", host("/opt/plain", false), "", 200)
		}
	}
	// An administrator may move the commands, audited with where they run.
	moved := host("/opt/mailcow", true)
	moved["workingDirectory"] = "/opt/mailcow-new"
	save(f.admin, &scripted, "mailcow", moved, "", 200)
	var details string
	if err := f.app.Changes.DB.QueryRow(f.ctx, `SELECT details::text FROM audit WHERE action='stack.commands' AND resource=$1 ORDER BY created_at DESC LIMIT 1`, scripted.ID).Scan(&details); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"/opt/mailcow-new"`, `"/opt/mailcow"`, `"workingDirectory"`, `"hostFiles"`, `"hostEnvFiles"`, `./update.sh --force`} {
		if !strings.Contains(details, want) {
			t.Fatalf("audit lacks %s: %s", want, details)
		}
	}
}
