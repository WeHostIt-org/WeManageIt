package auth

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// perfPermFixture is the permissions fixture with people's permissions kept
// in a (fake) Valkey, and every request passing the layer's Writes, as in a
// whole Core.
func perfPermFixture(t *testing.T) (permFixture, *perfcache.Layer, *valkeytest.Server) {
	p, l, srv, _ := perfPermFixtureRaw(t)
	return p, l, srv
}

// perfPermFixtureRaw also gives the handler without Writes: what Flow
// nodes, MCP and assistant tools, Docs and Work reach in process.
func perfPermFixtureRaw(t *testing.T) (permFixture, *perfcache.Layer, *valkeytest.Server, http.Handler) {
	t.Helper()
	p := newPermFixture(t)
	srv := valkeytest.Start(t, "secret")
	client := valkey.New(valkey.Options{Address: srv.Addr, Password: "secret", Timeout: time.Second})
	t.Cleanup(func() { client.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	settings := perfcache.Defaults()
	settings.Lifetimes[perfcache.Permissions] = perfcache.MaxPermissionLifetime
	layer := &perfcache.Layer{Prefix: "wmi:auth:", Cache: client, Data: client, Seal: vault.SealFor, Open: vault.OpenFor,
		KeyMAC: vault.Derive("perfcache.keys"), Settings: func() perfcache.Settings { return settings }}
	p.m.Perf = layer
	raw := p.handler
	p.handler = layer.Writes(p.handler)
	return p, layer, srv, raw
}

func permissionHits(l *perfcache.Layer) int64 {
	for _, k := range l.Stats().Kinds {
		if k.Kind == perfcache.Permissions {
			return k.Hits
		}
	}
	return 0
}

// TestKeptPermissionsNeverOutliveAChange: with people's permissions kept
// for the longest lifetime allowed, every change to them takes effect on
// the very next request: a group membership, a resource permission, a
// role template assignment, a change outside any request (a directory
// sync), a revoked session, a suspended account. With Valkey gone,
// permissions are read from PostgreSQL.
func TestKeptPermissionsNeverOutliveAChange(t *testing.T) {
	p, layer, srv := perfPermFixture(t)
	ctx := context.Background()
	p.settings(t, func(s *AccessSettings) { s.Mode = "resources" })
	opID, operator := p.addUser(t, "otto", "operator")
	dev := p.servers["dev-1"]
	restart := "/api/environments/" + dev + "/containers/web/restart"
	health := "/api/environments/" + dev + "/health"

	// Kept: the second read of the same person's permissions is a hit.
	p.call(t, "GET", health, nil, operator, 403)
	p.call(t, "GET", health, nil, operator, 403)
	if permissionHits(layer) == 0 {
		t.Fatal("permissions were not kept, so this test proves nothing")
	}

	// Group: joining opens, leaving closes, at once.
	g := decode[Group](t, p.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Team", "role": ""}, p.admin, 200))
	p.grant(t, "group:"+g.ID, "server", "*", "execute")
	p.call(t, "POST", restart, nil, operator, 403)
	p.call(t, "PUT", "/api/iam/groups/"+g.ID+"/members/"+opID, nil, p.admin, 200)
	p.call(t, "POST", restart, nil, operator, 200)
	p.call(t, "POST", restart, nil, operator, 200)
	p.call(t, "DELETE", "/api/iam/groups/"+g.ID+"/members/"+opID, nil, p.admin, 200)
	p.call(t, "POST", restart, nil, operator, 403)

	// Resource permission: granted, kept, revoked.
	perm := p.grant(t, "user:"+opID, "server", dev, "execute")
	p.call(t, "POST", restart, nil, operator, 200)
	p.call(t, "POST", restart, nil, operator, 200)
	p.call(t, "DELETE", "/api/iam/permissions/"+perm.ID, nil, p.admin, 200)
	p.call(t, "POST", restart, nil, operator, 403)

	// Role template: assigned and unassigned.
	vID, _ := p.addUser(t, "val", "viewer")
	role := decode[RoleTemplate](t, p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "Backups", "rights": []string{"backup.operate"}}, p.admin, 200))
	page := perfcache.Page(ctx)
	if p.m.Permits(page, vID, "right:backup.operate") {
		t.Fatal("a right before it was assigned")
	}
	p.call(t, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + vID}, p.admin, 200)
	if !p.m.Permits(page, vID, "right:backup.operate") || !p.m.Permits(page, vID, "right:backup.operate") {
		t.Fatal("an assigned right was not held")
	}
	p.call(t, "DELETE", "/api/iam/roles/"+role.ID+"/assignments/user:"+vID, nil, p.admin, 200)
	if p.m.Permits(page, vID, "right:backup.operate") {
		t.Fatal("an unassigned right was still held from the kept copy")
	}

	// A change outside any request (a scheduled directory sync) ends the
	// kept copies too.
	p.call(t, "POST", restart, nil, operator, 403)
	if _, err := p.m.DB.Exec(ctx, `INSERT INTO iam_permissions(id,principal,kind,target,level,specific) VALUES(gen_random_uuid(),$1,'server',$2,'execute','{}')`, "user:"+opID, dev); err != nil {
		t.Fatal(err)
	}
	p.m.accessChanged(ctx)
	p.call(t, "POST", restart, nil, operator, 200)
	if _, err := p.m.DB.Exec(ctx, `DELETE FROM iam_permissions WHERE principal=$1`, "user:"+opID); err != nil {
		t.Fatal(err)
	}
	p.m.accessChanged(ctx)
	p.call(t, "POST", restart, nil, operator, 403)

	// Sessions and accounts are never kept: suspension and a revoked
	// session end access at once.
	p.grant(t, "user:"+opID, "server", dev, "read")
	p.call(t, "GET", health, nil, operator, 200)
	p.call(t, "PUT", "/api/authentication/users/"+opID, map[string]string{"status": "suspended", "reason": "Leave"}, p.admin, 200)
	p.call(t, "GET", health, nil, operator, 401)

	vicID, viewer := p.addUser(t, "vic", "viewer")
	p.grant(t, "user:"+vicID, "server", dev, "read")
	p.call(t, "GET", health, nil, viewer, 200)
	p.call(t, "GET", health, nil, viewer, 200)
	// The session is revoked (as by an administrator, or sign-out).
	if _, err := p.m.DB.Exec(ctx, `DELETE FROM sessions WHERE user_id::text=$1`, vicID); err != nil {
		t.Fatal(err)
	}
	p.call(t, "GET", health, nil, viewer, http.StatusUnauthorized)

	// Valkey gone: permissions come from PostgreSQL, so a revocation made
	// while it is down holds as well.
	wID, writer := p.addUser(t, "wes", "viewer")
	wp := p.grant(t, "user:"+wID, "server", dev, "execute")
	p.call(t, "POST", restart, nil, writer, 200)
	srv.Close()
	p.call(t, "DELETE", "/api/iam/permissions/"+wp.ID, nil, p.admin, 200)
	p.call(t, "POST", restart, nil, writer, 403)
}

// TestMeasureKeptPermissions times permission checks read from PostgreSQL
// and from kept copies, for docs/PERFORMANCE.md. It runs only when
// WMI_PERF_MEASURE is set.
func TestMeasureKeptPermissions(t *testing.T) {
	if os.Getenv("WMI_PERF_MEASURE") == "" {
		t.Skip("set WMI_PERF_MEASURE to measure")
	}
	p, layer, _ := perfPermFixture(t)
	ctx := context.Background()
	id, _ := p.addUser(t, "mia", "operator")
	for _, s := range []string{"prod-1", "dev-1"} {
		p.grant(t, "user:"+id, "server", p.servers[s], "read")
	}
	const n = 300
	measure := func() time.Duration {
		start := time.Now()
		for range n {
			p.m.Permits(ctx, id, "right:backup.operate")
		}
		return time.Since(start) / n
	}
	p.m.Perf = nil
	live := measure()
	p.m.Perf = layer
	kept := measure()
	t.Logf("permission check: %v from PostgreSQL, %v kept (%d hits)", live, kept, permissionHits(layer))
}

// TestChangesMadeInProcessEndKeptCopies: a change that does not pass
// Writes (a Flow node, an MCP or assistant tool, Docs, Work, a leader
// loop) ends kept permissions where it is made.
func TestChangesMadeInProcessEndKeptCopies(t *testing.T) {
	p, layer, _, raw := perfPermFixtureRaw(t)
	ctx := context.Background()
	p.settings(t, func(s *AccessSettings) { s.Mode = "resources" })
	opID, operator := p.addUser(t, "olga", "operator")
	health := "/api/environments/" + p.servers["dev-1"] + "/health"
	p.call(t, "GET", health, nil, operator, 403)
	p.call(t, "GET", health, nil, operator, 403)
	hits := permissionHits(layer)
	if hits == 0 {
		t.Fatal("not kept")
	}
	// Granted through the handler chain in process, which has no Writes.
	wrapped := p.handler
	p.handler = raw
	p.grant(t, "user:"+opID, "server", p.servers["dev-1"], "read")
	p.handler = wrapped
	p.call(t, "GET", health, nil, operator, 200)
	// Changing requests and background checks never read kept copies.
	before := permissionHits(layer)
	p.m.Permits(ctx, opID, "right:backup.operate")
	p.m.Permits(perfcache.Fresh(perfcache.Page(ctx)), opID, "right:backup.operate")
	if permissionHits(layer) != before {
		t.Fatal("a background or fresh check read a kept copy")
	}
	// A leader loop's change (entitlements that expire) ends them too.
	bumps := layer.Stats().Bumps
	if _, err := p.m.expireEntitlements(ctx); err != nil {
		t.Fatal(err)
	}
	if layer.Stats().Bumps == bumps {
		t.Fatal("expiring entitlements did not end kept permissions")
	}
}
