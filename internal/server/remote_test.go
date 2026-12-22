package server

import (
	"bytes"
	"context"
	"net"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/remote"
	"wemanageit/internal/terminal"
)

// pipeSession is a terminal session that ends when closed.
type pipeSession struct{ net.Conn }

func (pipeSession) Resize(int, int) error { return nil }
func (pipeSession) ExitCode() int         { return 0 }

// TestRemoteAccess covers Remote Access RA1 against the full server: the
// catalogue never shows a credential, non-administrators see and launch
// only what they could already reach, a launch goes through every terminal
// check and is audited, hosts and names are checked, and rows of another
// tenant never show.
func TestRemoteAccess(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Changes.DB
	ctx := f.ctx
	opened := 0
	f.app.Terminals.Agent = func(ctx context.Context, id string, spec terminal.Spec) (terminal.Session, error) {
		opened++
		a, b := net.Pipe()
		go func() { <-ctx.Done(); b.Close() }()
		return pipeSession{a}, nil
	}
	defer f.app.Terminals.Shutdown()
	if _, ok := f.app.Terminals.Remote.(*remote.Module); !ok {
		t.Fatal("terminals are not wired to Remote Access")
	}
	const agentEnv = "7d4f3a3e-6a7b-4c51-9d0e-1f2a3b4c5d6e"
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-01','agent://'||$1::text,'{}')`, agentEnv); err != nil {
		t.Fatal(err)
	}
	type catalogue struct {
		Folders     []map[string]any `json:"folders"`
		Connections []map[string]any `json:"connections"`
		Manage      bool             `json:"manage"`
	}

	// Every agent-managed server has an automatic SSH connection; servers
	// reached directly do not.
	var cat catalogue
	f.decode(f.call(f.admin, "GET", "/api/remote/connections", nil, 200), &cat)
	if !cat.Manage || len(cat.Connections) != 1 || cat.Connections[0]["id"] != "server:"+agentEnv || cat.Connections[0]["folderId"] != "servers" {
		t.Fatalf("admin catalogue %+v", cat)
	}
	// Whether the server's agent allows jumps, from what it reports: unknown
	// without a report, then off, then allowed.
	if _, known := cat.Connections[0]["online"]; known {
		t.Fatalf("reachability without an agent: %v", cat.Connections[0]["online"])
	}
	if cat.Connections[0]["jump"] != "unknown" {
		t.Fatalf("jump without a report: %v", cat.Connections[0]["jump"])
	}
	for _, c := range []struct{ options, want string }{{"{uptime}", "off"}, {"{uptime,jump}", "allowed"}} {
		if _, err := db.Exec(ctx, `INSERT INTO agents(id,options) VALUES($1::uuid,$2::text[]) ON CONFLICT (id) DO UPDATE SET options=EXCLUDED.options`, agentEnv, c.options); err != nil {
			t.Fatal(err)
		}
		f.decode(f.call(f.admin, "GET", "/api/remote/connections", nil, 200), &cat)
		if cat.Connections[0]["jump"] != c.want {
			t.Fatalf("jump with %s: %v", c.options, cat.Connections[0]["jump"])
		}
	}
	// Reachability is the agent's connection, with when it was last seen; an
	// agent that checks in now and then has a longer window.
	for _, c := range []struct {
		set  string
		want bool
	}{{"last_seen=now(),mode='standard'", true}, {"last_seen=now()-interval '5 minutes'", false},
		{"mode='async',checkin_seconds=300", true}, {"mode='standard',checkin_seconds=0", false}, {"last_seen=now()", true}} {
		if _, err := db.Exec(ctx, "UPDATE agents SET "+c.set+" WHERE id=$1::uuid", agentEnv); err != nil {
			t.Fatal(err)
		}
		f.decode(f.call(f.admin, "GET", "/api/remote/connections", nil, 200), &cat)
		if got := cat.Connections[0]; got["online"] != c.want || got["lastSeen"] == nil {
			t.Fatalf("after %s: online %v, last seen %v", c.set, got["online"], got["lastSeen"])
		}
	}

	// Validation: names, hosts and logins cannot carry injection, and a
	// host needs a Credential.
	folder := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/folders", map[string]any{"name": "Production"}, 201), &folder)
	f.call(f.admin, "POST", "/api/remote/folders", map[string]any{"name": "Servers"}, 400)
	f.call(f.admin, "POST", "/api/remote/folders", map[string]any{"name": "a‮b"}, 400)
	bad := []map[string]any{
		{"name": "x", "environmentId": f.env},                                 // not agent-managed
		{"name": "x", "environmentId": agentEnv, "host": "169.254.169.254"},   // metadata
		{"name": "x", "environmentId": agentEnv, "host": "127.0.0.1"},         // loopback
		{"name": "x", "environmentId": agentEnv, "host": "-oProxyCommand=sh"}, // option
		{"name": "x", "environmentId": agentEnv, "host": "db;reboot"},
		{"name": "x", "environmentId": agentEnv, "host": "db.internal"}, // no Credential
		{"name": "x", "environmentId": agentEnv, "login": "root;id"},
		{"name": "x", "environmentId": agentEnv, "login": "-oX"},
		{"name": "x\nInjected", "environmentId": agentEnv},
		{"name": "x", "environmentId": agentEnv, "protocol": "http"},
		{"name": "x", "environmentId": agentEnv, "host": "db.internal", "port": 70000},
		{"name": "x", "environmentId": agentEnv, "folderId": "00000000-0000-4000-8000-000000000001"},
		{"name": "x", "environmentId": agentEnv, "credential": "c", "workspace": "w"},
	}
	for _, in := range bad {
		f.call(f.admin, "POST", "/api/remote/connections", in, 400)
	}
	saved := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Edge As Deploy", "environmentId": agentEnv, "folderId": folder["id"],
		"tags": []string{"prod", "eu"}, "description": "Deploy user on the edge server"}, 201), &saved)
	rdp := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Office Desktop", "environmentId": agentEnv, "protocol": "rdp",
		"host": "10.20.0.15", "folderId": folder["id"]}, 201), &rdp)
	if rdp["port"] != float64(3389) || rdp["launchable"] != true || saved["launchable"] != true {
		t.Fatalf("saved %+v %+v", saved, rdp)
	}
	f.call(f.admin, "PUT", "/api/remote/connections/server:"+agentEnv, map[string]any{"name": "x", "environmentId": agentEnv}, 400)
	f.call(f.admin, "DELETE", "/api/remote/folders/"+folder["id"].(string), nil, 409)

	// The catalogue never holds a secret.
	body := f.call(f.admin, "GET", "/api/remote/connections", nil, 200)
	for _, word := range []string{"password", "privateKey", "passphrase", "secret"} {
		if bytes.Contains(bytes.ToLower(body), []byte(strings.ToLower(word))) {
			t.Fatalf("catalogue mentions %s: %s", word, body)
		}
	}

	// A viewer sees nothing and may not manage anything.
	f.decode(f.call(f.viewer, "GET", "/api/remote/connections", nil, 200), &cat)
	if cat.Manage || len(cat.Connections) != 0 || len(cat.Folders) != 0 {
		t.Fatalf("viewer catalogue %+v", cat)
	}
	f.call(f.viewer, "POST", "/api/remote/connections", map[string]any{"name": "x", "environmentId": agentEnv}, 403)
	f.call(f.viewer, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": "servers", "principal": "user:" + f.ids["inc-viewer"]}, 403)
	f.call(f.viewer, "GET", "/api/remote/connections/"+saved["id"].(string), nil, 404)

	// Connect access alone shows nothing: the viewer cannot open terminals
	// on the server.
	f.call(f.admin, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": folder["id"], "principal": "user:" + f.ids["inc-viewer"]}, 201)
	f.decode(f.call(f.viewer, "GET", "/api/remote/connections", nil, 200), &cat)
	if len(cat.Connections) != 0 {
		t.Fatalf("viewer without the Terminal permission sees %+v", cat.Connections)
	}
	launch := map[string]any{"connectionId": saved["id"], "environmentId": agentEnv, "target": "server"}
	f.call(f.viewer, "POST", "/api/terminals", launch, 403)

	// In resource mode with the Terminal permission on the server, the
	// viewer sees and launches what Connect access covers, and only that.
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + f.ids["inc-viewer"], "kind": "server", "target": agentEnv,
		"level": "execute", "specific": []string{"terminal"}}, 200)
	f.decode(f.call(f.viewer, "GET", "/api/remote/connections", nil, 200), &cat)
	if len(cat.Connections) != 2 || len(cat.Folders) != 1 || cat.Folders[0]["id"] != folder["id"] {
		t.Fatalf("granted viewer catalogue %+v", cat)
	}
	// The server's automatic connection is not covered: Connect access is
	// on the Production folder only.
	auto := map[string]any{"connectionId": "server:" + agentEnv, "environmentId": agentEnv, "target": "server"}
	f.call(f.viewer, "POST", "/api/terminals", auto, 404)
	// A launch must name the connection's own server.
	f.call(f.viewer, "POST", "/api/terminals", map[string]any{"connectionId": saved["id"], "environmentId": agentEnv, "target": "container", "container": "web"}, 400)
	// RDP opens through the graphical gateway, which is not set up here.
	f.call(f.viewer, "POST", "/api/terminals", map[string]any{"connectionId": rdp["id"], "environmentId": agentEnv, "target": "server"}, 409)
	// A launch may not log in as anyone but the connection's own login.
	asRoot := map[string]any{"connectionId": saved["id"], "environmentId": agentEnv, "target": "server", "login": "root"}
	if body := f.call(f.viewer, "POST", "/api/terminals", asRoot, 400); !bytes.Contains(body, []byte("its own login")) {
		t.Fatalf("another login: %s", body)
	}
	// A refusal before the connection is even looked up is audited too.
	f.call(f.viewer, "POST", "/api/terminals", map[string]any{"connectionId": saved["id"], "environmentId": agentEnv, "target": "container", "container": "bad name"}, 400)
	var early int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='remote.connection.launch' AND outcome='failure' AND resource=$1 AND details->>'reason' LIKE 'Choose a container%'`,
		"remote-connection:"+saved["id"].(string)).Scan(&early); err != nil || early != 1 {
		t.Fatalf("early refusal audited %d times: %v", early, err)
	}
	term := map[string]any{}
	f.decode(f.call(f.viewer, "POST", "/api/terminals", launch, 201), &term)
	if term["connectionId"] != saved["id"] || term["name"] != "Edge As Deploy" || opened != 1 {
		t.Fatalf("launched %+v (%d opened)", term, opened)
	}
	f.call(f.viewer, "PUT", "/api/remote/connections/"+saved["id"].(string)+"/favourite", nil, 200)
	f.decode(f.call(f.viewer, "GET", "/api/remote/connections", nil, 200), &cat)
	for _, c := range cat.Connections {
		if (c["id"] == saved["id"]) != (c["favourite"] == true) {
			t.Fatalf("favourite %+v", c)
		}
	}
	f.call(f.viewer, "PUT", "/api/remote/connections/server:"+agentEnv+"/favourite", nil, 404)

	// Every launch is audited, refusals included.
	var success, failure int
	if err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE outcome='success'),count(*) FILTER (WHERE outcome='failure') FROM audit WHERE action='remote.connection.launch'`).Scan(&success, &failure); err != nil {
		t.Fatal(err)
	}
	if success != 1 || failure < 3 {
		t.Fatalf("launch audit: %d successes, %d failures", success, failure)
	}
	var details string
	if err := db.QueryRow(ctx, `SELECT details::text FROM audit WHERE action='remote.connection.launch' AND outcome='success'`).Scan(&details); err != nil || !strings.Contains(details, agentEnv) {
		t.Fatalf("launch details %s %v", details, err)
	}

	// Rows of another tenant never show, even to the platform's
	// administrators, and cannot be launched.
	var other string
	if _, err := db.Exec(ctx, `INSERT INTO tenants(id,slug,name) VALUES(2,'other','Other') ON CONFLICT DO NOTHING`); err != nil {
		t.Logf("tenant row: %v", err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO remote_connections(name,protocol,environment_id,port,tenant_id) VALUES('Other Tenant',  'ssh',$1,22,2) RETURNING id::text`, agentEnv).Scan(&other); err != nil {
		t.Fatal(err)
	}
	body = f.call(f.admin, "GET", "/api/remote/connections", nil, 200)
	if bytes.Contains(body, []byte("Other Tenant")) {
		t.Fatalf("another tenant's connection shows: %s", body)
	}
	f.call(f.admin, "GET", "/api/remote/connections/"+other, nil, 404)
	f.call(f.admin, "POST", "/api/terminals", map[string]any{"connectionId": other, "environmentId": agentEnv, "target": "server"}, 404)

	// Revoking Connect access hides the connection again.
	var access []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/access", nil, 200), &access)
	if len(access) != 1 || access[0]["name"] != "inc-viewer" || access[0]["scopeName"] != "Production" {
		t.Fatalf("access %+v", access)
	}
	f.call(f.admin, "DELETE", "/api/remote/access/"+access[0]["id"].(string), nil, 200)
	f.decode(f.call(f.viewer, "GET", "/api/remote/connections", nil, 200), &cat)
	if len(cat.Connections) != 0 {
		t.Fatalf("after revoking: %+v", cat.Connections)
	}
	f.call(f.viewer, "POST", "/api/terminals", launch, 404)

	// Search: a grant to a group on a folder above a connection lets the
	// group's members find it; group changes re-index the type.
	st := f.app.Terminals.Remote.(*remote.Module).SearchType()
	if !slices.Contains(st.Paths, "/api/iam/groups") {
		t.Fatalf("search paths %v", st.Paths)
	}
	inner := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/folders", map[string]any{"name": "Inner", "parentId": folder["id"]}, 201), &inner)
	nested := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Nested", "environmentId": agentEnv, "folderId": inner["id"]}, 201), &nested)
	group := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "remote-team"}, 200), &group)
	f.call(f.admin, "PUT", "/api/iam/groups/"+group["id"].(string)+"/members/"+f.ids["inc-viewer"], nil, 200)
	f.call(f.admin, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": folder["id"], "principal": "group:" + group["id"].(string)}, 201)
	docs, err := st.Load(ctx, []string{nested["id"].(string)})
	if err != nil || len(docs) != 1 || !slices.Contains(docs[0].ACLAny, "user/"+f.ids["inc-viewer"]) {
		t.Fatalf("search document %+v: %v", docs, err)
	}
}
