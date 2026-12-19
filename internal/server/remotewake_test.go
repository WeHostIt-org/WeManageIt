package server

import (
	"context"
	"fmt"
	"testing"
)

// TestRemoteWake covers Wake-on-LAN: a MAC address only on a connection to
// a host behind its server, a Wake only for people who may open the
// connection now (others do not find it), one Wake every 30 seconds, and
// the agent asked with the connection's own MAC address.
func TestRemoteWake(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Changes.DB
	ctx := f.ctx
	const agentEnv = "7d4e3c2b-6a5f-4e41-9c0d-1f2a3b4c5d70"
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-06','agent://'||$1::text,'{}')`, agentEnv); err != nil {
		t.Fatal(err)
	}
	type wakeCall struct{ agent, mac string }
	woken := []wakeCall{}
	f.app.Remote.Wake = func(ctx context.Context, agentID, mac string) ([]string, error) {
		woken = append(woken, wakeCall{agentID, mac})
		return []string{"192.168.1.255", "255.255.255.255"}, nil
	}
	// The server itself is never woken through its own agent, and the MAC
	// address must be a host's own.
	f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Self", "environmentId": agentEnv, "wakeMac": "00:11:22:aa:bb:cc"}, 400)
	for _, bad := range []string{"ff:ff:ff:ff:ff:ff", "01:00:5e:00:00:01", "00:00:00:00:00:00", "nope"} {
		f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Desk", "environmentId": agentEnv, "protocol": "vnc", "host": "10.0.0.40", "wakeMac": bad}, 400)
	}
	conn := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "Desk", "environmentId": agentEnv, "protocol": "vnc", "host": "10.0.0.40",
		"wakeMac": "00-11-22-AA-BB-CC"}, 201), &conn)
	if conn["wakeMac"] != "00:11:22:aa:bb:cc" {
		t.Fatalf("stored %v", conn["wakeMac"])
	}
	id := conn["id"].(string)
	plain := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": "No Wake", "environmentId": agentEnv, "protocol": "vnc", "host": "10.0.0.41"}, 201), &plain)

	// Without Connect access the connection is not found.
	f.call(f.viewer, "POST", "/api/remote/connections/"+id+"/wake", nil, 404)
	f.call(f.admin, "POST", "/api/remote/connections/"+plain["id"].(string)+"/wake", nil, 409)
	var got map[string][]string
	f.decode(f.call(f.admin, "POST", "/api/remote/connections/"+id+"/wake", nil, 202), &got)
	if len(got["sent"]) != 2 || len(woken) != 1 || woken[0] != (wakeCall{agentEnv, "00:11:22:aa:bb:cc"}) {
		t.Fatalf("wake %v %v", got, woken)
	}
	f.call(f.admin, "POST", "/api/remote/connections/"+id+"/wake", nil, 429)
	if len(woken) != 1 {
		t.Fatalf("woken again: %v", woken)
	}
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='remote.connection.wake' AND resource=$1`, "remote-connection:"+id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit %d %v", n, err)
	}
	// Wakes are counted, not connections: the first host woken again after
	// 30 seconds counts twice in the minute.
	if _, err := db.Exec(ctx, `UPDATE remote_connections SET woken_at=now()-interval '40 seconds' WHERE id::text=$1`, id); err != nil {
		t.Fatal(err)
	}
	f.call(f.admin, "POST", "/api/remote/connections/"+id+"/wake", nil, 202)
	// At most ten Wakes a minute through one agent, over its connections.
	for i := 0; i < 9; i++ {
		var more map[string]any
		f.decode(f.call(f.admin, "POST", "/api/remote/connections", map[string]any{"name": fmt.Sprintf("Desk %d", i), "environmentId": agentEnv, "protocol": "vnc",
			"host": fmt.Sprintf("10.0.1.%d", i+1), "wakeMac": fmt.Sprintf("00:11:22:aa:bc:%02x", i)}, 201), &more)
		want := 202
		if i == 8 {
			want = 429
		}
		f.call(f.admin, "POST", "/api/remote/connections/"+more["id"].(string)+"/wake", nil, want)
	}
	if len(woken) != 10 {
		t.Fatalf("agent bound: %d Wakes sent", len(woken))
	}
}
