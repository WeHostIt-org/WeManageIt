package cloud

import (
	"strings"
	"testing"
)

// poolInput is a pool on the changes fixture's Hetzner connection (rails: 3
// servers, 4 vCPU, 8 GB, 30 a month; cx22 costs 3.79).
func (c *changes) poolInput(name string, max int) PoolInput {
	return PoolInput{Name: name, Connection: c.conn.ID, Type: "cx22", Location: "nbg1", Image: "ubuntu-24.04", MinSize: 0, MaxSize: max,
		Mode: "off", Metric: "cpu", OutAbove: 75, InBelow: 25, SustainMinutes: 10, CooldownOutMinutes: 15, CooldownInMinutes: 60, MaxStep: 1, DrainMinutes: 15}
}

func (c *changes) addPool(in PoolInput) Pool {
	c.t.Helper()
	var p Pool
	code, body := c.call("admin", "POST", "/api/cloud/pools", in)
	c.decode(code, 201, body, &p)
	return p
}

// TestPoolRails: a pool whose maximum would pass a rail of its connection,
// together with the connection's other pools at their maximum and its
// servers outside pools, cannot be saved; the estimate says so first.
func TestPoolRails(t *testing.T) {
	c := newChanges(t, false)
	if code, _ := c.call("user", "POST", "/api/cloud/pools", c.poolInput("web", 2)); code != 403 {
		t.Fatal("a person who is not an administrator added a pool:", code)
	}
	// Four servers at most: the connection allows three.
	var b PoolBudget
	code, body := c.call("admin", "POST", "/api/cloud/pools/estimate", c.poolInput("web", 4))
	c.decode(code, 200, body, &b)
	if b.AtMax != "15.16" || b.UnitMonthly != "3.79" || !strings.Contains(b.Problem, "above its rail of 3") {
		t.Fatalf("estimate: %+v", b)
	}
	if code, _ := c.call("admin", "POST", "/api/cloud/pools", c.poolInput("web", 4)); code != 409 {
		t.Fatal("a pool past the server rail was saved:", code)
	}
	// A size larger than the rails allow.
	big := c.poolInput("big", 1)
	big.Type = "ccx63"
	if code, _ := c.call("admin", "POST", "/api/cloud/pools", big); code != 409 {
		t.Fatal("a pool of a size past the rails was saved:", code)
	}
	// An unknown price.
	odd := c.poolInput("odd", 1)
	odd.Type = "nope"
	if code, _ := c.call("admin", "POST", "/api/cloud/pools", odd); code != 409 {
		t.Fatal("a pool with no known price was saved:", code)
	}
	p := c.addPool(c.poolInput("web", 2))
	if p.AtMax != "7.58" || p.Mode != "off" || p.ScaleIn {
		t.Fatalf("pool: %+v", p)
	}
	// One server outside pools and this pool's two leave nothing for a
	// second pool.
	c.managed("solo-1")
	if code, body := c.call("admin", "POST", "/api/cloud/pools", c.poolInput("api", 1)); code != 409 || !strings.Contains(string(body), "4 servers") {
		t.Fatal("a second pool passed the rail with the first at its maximum:", code, string(body))
	}
	// Raising the first pool's maximum is checked the same way.
	in := c.poolInput("web", 3)
	in.Version = p.Version
	if code, _ := c.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in); code != 409 {
		t.Fatal("a raised maximum passed the rail:", code)
	}
	// The monthly rail: lower it below the pool at its maximum.
	conn, _ := c.m.connection(c.ctx, c.conn.ID)
	cin := ConnectionInput{Name: conn.Name, Sync: true, Actions: true, Destroy: true, MaxServers: 10, MaxVCPUs: 4, MaxMemoryGB: 8, MaxMonthly: "10", Revision: conn.Revision}
	code, body = c.call("admin", "PUT", "/api/cloud/providers/"+c.conn.ID, cin)
	c.decode(code, 200, body, nil)
	in.MaxSize = 2
	if code, body := c.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in); code != 409 || !strings.Contains(string(body), "monthly") {
		t.Fatal("a pool past the monthly rail was saved:", code, string(body))
	}
}

// TestPoolGuards: a pool may only propose or act on a connection that
// allows changes, scale in on one that allows destroying; the thresholds
// keep their gap; loosening asks for a recent sign-in; an archived pool
// had no servers left.
func TestPoolGuards(t *testing.T) {
	c := newChanges(t, false)
	ro := c.connect(DigitalOcean, false)
	c.sync(ro.ID)
	in := PoolInput{Name: "ro", Connection: ro.ID, Type: "s-1vcpu-1gb", Location: "fra1", Image: "ubuntu-24-04-x64", MaxSize: 1, Mode: "propose",
		Metric: "cpu", OutAbove: 75, InBelow: 25, SustainMinutes: 10, CooldownOutMinutes: 15, CooldownInMinutes: 60, MaxStep: 1, DrainMinutes: 15}
	if code, _ := c.call("admin", "POST", "/api/cloud/pools", in); code != 409 {
		t.Fatal("a pool proposed changes on a read-only connection:", code)
	}
	in.Mode, in.ScaleIn = "simulate", true
	if code, _ := c.call("admin", "POST", "/api/cloud/pools", in); code != 409 {
		t.Fatal("a pool scaled in on a connection that does not allow destroying:", code)
	}
	in.ScaleIn = false
	c.addPool(in)
	gap := c.poolInput("gap", 1)
	gap.OutAbove, gap.InBelow = 60, 50
	if code, _ := c.call("admin", "POST", "/api/cloud/pools", gap); code != 400 {
		t.Fatal("thresholds without a gap were accepted:", code)
	}
	p := c.addPool(c.poolInput("web", 2))
	c.stepUp = false
	up := c.poolInput("web", 2)
	up.Version, up.Mode = p.Version, "act"
	if code, _ := c.call("admin", "PUT", "/api/cloud/pools/"+p.ID, up); code != 403 {
		t.Fatal("a pool was set to act without a recent sign-in:", code)
	}
	up.Mode, up.ScaleIn = "off", true
	if code, _ := c.call("admin", "PUT", "/api/cloud/pools/"+p.ID, up); code != 403 {
		t.Fatal("scale-in was turned on without a recent sign-in:", code)
	}
	// Tightening never asks.
	up.ScaleIn, up.MaxSize = false, 1
	code, body := c.call("admin", "PUT", "/api/cloud/pools/"+p.ID, up)
	c.decode(code, 200, body, &p)
	c.stepUp = true
	var audits int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM audit WHERE action IN ('cloud.pool.add','cloud.pool.change')`).Scan(&audits)
	if audits != 3 {
		t.Fatal("pool changes audited:", audits)
	}
	if code, _ := c.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/archive", nil); code != 204 {
		t.Fatal("an empty pool was not archived:", code)
	}
	var list []Pool
	code, body = c.call("admin", "GET", "/api/cloud/pools", nil)
	c.decode(code, 200, body, &list)
	if len(list) != 1 {
		t.Fatal("pools after archiving:", len(list))
	}
}

// TestPoolNotByTag: the wmi-pool tag at the provider never makes a server a
// pool's: a server found carrying it, even with this installation's tags,
// is not counted, listed or chosen as the pool's.
func TestPoolNotByTag(t *testing.T) {
	c := newChanges(t, false)
	p := c.addPool(c.poolInput("web", 2))
	_, installation, _ := c.m.settings(c.ctx)
	c.fake.add(Hetzner, "web-abc123", map[string]string{tagInstall: installation, tagPool: p.ID})
	c.fake.add(Hetzner, "web-def456", map[string]string{tagPool: p.ID})
	c.sync(c.conn.ID)
	got, _ := c.m.pool(c.ctx, c.m.DB, p.ID)
	if got.Size != 0 {
		t.Fatal("servers tagged by hand count as the pool's:", got.Size)
	}
	var list ServerList
	code, body := c.call("admin", "GET", "/api/cloud/servers?pool="+p.ID, nil)
	c.decode(code, 200, body, &list)
	if len(list.Servers) != 0 {
		t.Fatal("servers tagged by hand are listed as the pool's:", len(list.Servers))
	}
	var n int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM cloud_servers WHERE pool_id IS NOT NULL`).Scan(&n)
	if n != 0 {
		t.Fatal("a found server was given a pool")
	}
}
