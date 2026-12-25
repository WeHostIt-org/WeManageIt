package ipam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

type fixture struct {
	*testing.T
	ctx    context.Context
	m      *Module
	mux    *http.ServeMux
	mu     sync.Mutex
	now    time.Time
	grants Grants
	role   string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "ipam_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	f := &fixture{T: t, ctx: ctx, m: m, mux: http.NewServeMux(), now: time.Now().UTC().Truncate(time.Second), grants: Grants{All: true, Reads: true}, role: "admin"}
	m.Clock = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	m.GrantsFor = func(context.Context, platform.User) Grants { return f.grants }
	m.Register(f.mux)
	return f
}

func (f *fixture) call(method, path string, body any, want int, out any) string {
	f.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "u1", Username: "sam", Role: f.role}))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != want {
		f.Fatalf("%s %s: %d, not %d: %s", method, path, w.Code, want, w.Body)
	}
	if out != nil {
		reflect.ValueOf(out).Elem().SetZero()
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.Fatal(err)
		}
	}
	return w.Body.String()
}

func (f *fixture) add(kind string, values map[string]any) Object {
	f.Helper()
	var o Object
	f.call("POST", "/api/ipam/objects/"+kind, Input{Values: values}, 201, &o)
	return o
}

func (f *fixture) audited(action string) (n int) {
	f.Helper()
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action=$1`, action).Scan(&n); err != nil {
		f.Fatal(err)
	}
	return n
}

func TestCIDR(t *testing.T) {
	at := netip.MustParseAddr
	texts := func(list []netip.Addr) string {
		out := []string{}
		for _, a := range list {
			out = append(out, a.String())
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		prefix string
		pool   bool
		taken  []span
		want   string
	}{
		{"192.0.2.0/29", false, nil, "192.0.2.1 192.0.2.2 192.0.2.3"},
		{"192.0.2.0/29", true, nil, "192.0.2.0 192.0.2.1 192.0.2.2"},
		{"192.0.2.0/29", false, []span{{at("192.0.2.1"), at("192.0.2.3")}, one(at("192.0.2.5"))}, "192.0.2.4 192.0.2.6"},
		{"192.0.2.0/31", false, nil, "192.0.2.0 192.0.2.1"},
		{"192.0.2.7/32", false, nil, "192.0.2.7"},
		{"255.255.255.248/29", true, []span{{at("255.255.255.248"), at("255.255.255.254")}}, "255.255.255.255"},
		{"2001:db8::/64", false, []span{one(at("2001:db8::1"))}, "2001:db8::2 2001:db8::3 2001:db8::4"},
		{"ffff:ffff:ffff:ffff:ffff:ffff:ffff:fffe/127", false, nil, "ffff:ffff:ffff:ffff:ffff:ffff:ffff:fffe ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"},
		{"2001:db8::/64", false, []span{{at("192.0.2.1"), at("192.0.2.3")}}, "2001:db8::1 2001:db8::2 2001:db8::3"},
	} {
		if got := texts(freeAddresses(usable(netip.MustParsePrefix(c.prefix), c.pool), c.taken, 3)); got != c.want {
			t.Errorf("%s pool %v: %s, not %s", c.prefix, c.pool, got, c.want)
		}
	}
	for _, c := range []struct {
		in, want string
		length   int
		taken    []string
	}{
		{"10.0.0.0/8", "10.0.0.0/24", 24, nil},
		{"10.0.0.0/8", "10.0.2.0/24", 24, []string{"10.0.0.0/24", "10.0.1.128/32"}},
		{"10.0.0.0/23", "", 24, []string{"10.0.0.0/24", "10.0.1.0/30"}},
		{"2001:db8::/32", "2001:db8:1::/48", 48, []string{"2001:db8::/64"}},
	} {
		taken := []span{}
		for _, p := range c.taken {
			taken = append(taken, network(netip.MustParsePrefix(p)))
		}
		got := ""
		if n, ok := freeNetwork(netip.MustParsePrefix(c.in), c.length, taken); ok {
			got = n.String()
		}
		if got != c.want {
			t.Errorf("/%d in %s: %q, not %q", c.length, c.in, got, c.want)
		}
	}
	for _, bad := range []string{"192.0.2.1/24", "192.0.2.0", "::ffff:192.0.2.0/120", "fe80::%eth0/64", "192.0.2.0/33"} {
		if _, err := ParseNetwork(bad); err == nil {
			t.Errorf("read %q", bad)
		}
	}
	if r := reverseName(at("192.0.2.10")); r != "10.2.0.192.in-addr.arpa" {
		t.Error(r)
	}
	if r := reverseName(at("2001:db8::1")); r != "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa" {
		t.Error(r)
	}
}

func TestObjects(t *testing.T) {
	f := setup(t)
	site := f.add("sites", map[string]any{"name": "Amsterdam"})
	room := f.add("sites", map[string]any{"name": "Room 1", "parent": site.ID})
	f.call("PUT", "/api/ipam/objects/sites/"+site.ID, Input{Values: map[string]any{"name": "Amsterdam", "parent": room.ID}, Version: 1}, 400, nil)
	blue := f.add("routing-domains", map[string]any{"name": "Blue"})
	// The same network in two routing domains; twice in one is refused.
	f.add("prefixes", map[string]any{"prefix": "10.0.0.0/24"})
	inBlue := f.add("prefixes", map[string]any{"prefix": "10.0.0.0/24", "routingDomain": blue.ID, "site": room.ID})
	f.call("POST", "/api/ipam/objects/prefixes", Input{Values: map[string]any{"prefix": "10.0.0.0/24"}}, 409, nil)
	f.call("POST", "/api/ipam/objects/prefixes", Input{Values: map[string]any{"prefix": "10.0.0.1/24"}}, 400, nil)
	f.call("POST", "/api/ipam/objects/prefixes", Input{Values: map[string]any{"prefix": "10.1.0.0/24", "nope": 1}}, 400, nil)
	f.call("GET", "/api/ipam/objects/servers", nil, 404, nil)
	if inBlue.Refs["routingDomain"].Name != "Blue" {
		t.Fatalf("%+v", inBlue)
	}

	// Racks: a device fits, and two do not share units on one side.
	rack := f.add("racks", map[string]any{"name": "R1", "site": room.ID, "units": 10})
	a := f.add("devices", map[string]any{"name": "sw-1", "role": "switch", "rack": rack.ID, "unit": 9, "height": 2})
	if a.Refs["site"].Name != "Room 1" {
		t.Fatalf("a device is where its rack is: %+v", a.Refs)
	}
	f.call("POST", "/api/ipam/objects/devices", Input{Values: map[string]any{"name": "x", "rack": rack.ID, "unit": 10}}, 409, nil)
	f.call("POST", "/api/ipam/objects/devices", Input{Values: map[string]any{"name": "x", "rack": rack.ID, "unit": 10, "height": 2}}, 400, nil)
	b := f.add("devices", map[string]any{"name": "srv-1", "rack": rack.ID, "unit": 10, "face": "rear"})
	f.call("PUT", "/api/ipam/objects/racks/"+rack.ID, Input{Values: map[string]any{"name": "R1", "site": room.ID, "units": 8}, Version: 1}, 409, nil)
	f.add("power-feeds", map[string]any{"name": "A", "rack": rack.ID, "volts": 230, "amps": 16})
	f.add("devices", map[string]any{"name": "pdu-1", "role": "power", "rack": rack.ID})
	var e Elevation
	f.call("GET", "/api/ipam/racks/"+rack.ID+"/elevation", nil, 200, &e)
	if e.Units != 10 || len(e.Slots) != 2 || e.Used != 2 || len(e.Loose) != 1 || len(e.Power) != 1 {
		t.Fatalf("%+v", e)
	}

	p1 := f.add("interfaces", map[string]any{"name": "ge-0", "device": a.ID, "mac": "00-00-5E-00-53-01"})
	p2 := f.add("interfaces", map[string]any{"name": "eth0", "device": b.ID})
	cable := f.add("cables", map[string]any{"name": "C1", "a": p1.ID, "b": p2.ID, "type": "fibre"})
	f.call("POST", "/api/ipam/objects/cables", Input{Values: map[string]any{"a": p2.ID, "b": p1.ID}}, 409, nil)
	var top Topology
	f.call("GET", "/api/ipam/topology", nil, 200, &top)
	if len(top.Nodes) != 3 || len(top.Links) != 1 || top.Links[0].Kind != "cable" {
		t.Fatalf("%+v", top)
	}
	f.add("addresses", map[string]any{"address": "10.0.0.10", "interface": p2.ID, "dnsName": "srv-1.example.com"})

	// Search: by address in any routing domain, by hardware address in any
	// notation, by name, and an address nobody wrote down.
	for q, want := range map[string]string{"10.0.0.10": "10.0.0.10", "0000.5e00.5301": "ge-0", "srv-1.ex": "10.0.0.10", "Amster": "Amsterdam", "10.0.0.77": "10.0.0.0/24", "C1": "C1"} {
		var hits []Hit
		f.call("GET", "/api/ipam/search?q="+url.QueryEscape(q), nil, 200, &hits)
		if !slices.ContainsFunc(hits, func(h Hit) bool { return h.Name == want }) {
			t.Errorf("%s does not find %s: %+v", q, want, hits)
		}
	}

	// Deleting lists what depends on it and asks for the name.
	var uses []Dependant
	f.call("GET", "/api/ipam/objects/devices/"+a.ID+"/dependants", nil, 200, &uses)
	if len(uses) != 1 || uses[0].Effect != "removed" || uses[0].Kind != "interfaces" {
		t.Fatalf("%+v", uses)
	}
	f.call("DELETE", "/api/ipam/objects/devices/"+a.ID, nil, 409, nil)
	f.call("DELETE", "/api/ipam/objects/devices/"+a.ID+"?confirm=sw-1", nil, 200, nil)
	f.call("GET", "/api/ipam/objects/cables/"+cable.ID, nil, 404, nil)
	f.call("DELETE", "/api/ipam/objects/routing-domains/"+blue.ID+"?confirm=Blue", nil, 409, nil)
	var details string
	if err := f.m.DB.QueryRow(f.ctx, `SELECT details::text FROM audit WHERE action='ipam.devices.delete'`).Scan(&details); err != nil || !strings.Contains(details, "sw-1") || !strings.Contains(details, "ge-0") {
		t.Fatal(details, err)
	}
	// A stale version is refused.
	f.call("PUT", "/api/ipam/objects/racks/"+rack.ID, Input{Values: map[string]any{"name": "R1", "site": room.ID, "units": 20}, Version: 1}, 200, nil)
	f.call("PUT", "/api/ipam/objects/racks/"+rack.ID, Input{Values: map[string]any{"name": "R1", "site": room.ID, "units": 21}, Version: 1}, 409, nil)
}

// TestReservations: the next free address, a key that repeats, networks, and
// many requests at once that never share an address.
func TestReservations(t *testing.T) {
	f := setup(t)
	f.add("prefixes", map[string]any{"prefix": "192.0.2.0/27"})
	f.add("ranges", map[string]any{"start": "192.0.2.1", "end": "192.0.2.4", "use": "dhcp"})
	f.add("addresses", map[string]any{"address": "192.0.2.5"})
	in := map[string]any{"prefix": "192.0.2.0/27", "key": "pipeline/web/1", "dnsName": "web.example.com", "minutes": 10}
	var one, again Reservation
	f.call("POST", "/api/ipam/reservations", in, 200, &one)
	f.call("POST", "/api/ipam/reservations", in, 200, &again)
	if !one.Created || again.Created || one.Addresses[0].Name != "192.0.2.6" || again.Addresses[0].ID != one.Addresses[0].ID {
		t.Fatalf("%+v %+v", one, again)
	}
	in["count"], in["dnsName"] = 2, ""
	f.call("POST", "/api/ipam/reservations", in, 409, nil)

	var wait sync.WaitGroup
	var mu sync.Mutex
	got := map[string]int{}
	full := 0
	for i := range 30 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			b, _ := json.Marshal(map[string]any{"prefix": "192.0.2.0/27", "key": fmt.Sprintf("load-%d", i)})
			r := httptest.NewRequest("POST", "/api/ipam/reservations", bytes.NewReader(b))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			f.mux.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "u", Username: "ci", Role: "admin"})))
			mu.Lock()
			defer mu.Unlock()
			if w.Code == 409 {
				full++
				return
			}
			var out Reservation
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Addresses) != 1 {
				t.Errorf("%d %s", w.Code, w.Body)
				return
			}
			got[out.Addresses[0].Name]++
		}()
	}
	wait.Wait()
	// 30 usable, less 4 in the range, one assigned and one reserved.
	if len(got) != 24 || full != 6 {
		t.Fatalf("%d addresses, %d refused: %v", len(got), full, got)
	}
	// Time ends the first one.
	f.mu.Lock()
	f.now = f.now.Add(11 * time.Minute)
	f.mu.Unlock()
	var next Reservation
	f.call("POST", "/api/ipam/reservations", map[string]any{"prefix": "192.0.2.0/27", "key": "after"}, 200, &next)
	if next.Addresses[0].Name != "192.0.2.6" {
		t.Fatal(next.Addresses[0].Name)
	}
	f.call("DELETE", "/api/ipam/reservations?key=after", nil, 200, nil)
	if out := f.call("DELETE", "/api/ipam/reservations?key=after", nil, 200, nil); !strings.Contains(out, "0") {
		t.Fatal(out)
	}

	f.add("prefixes", map[string]any{"prefix": "2001:db8::/32", "status": "container"})
	f.call("POST", "/api/ipam/reservations", map[string]any{"prefix": "2001:db8::/32", "key": "v6"}, 409, nil)
	var net Reservation
	f.call("POST", "/api/ipam/reservations", map[string]any{"prefix": "2001:db8::/32", "key": "v6", "length": 48}, 200, &net)
	if len(net.Prefixes) != 1 || net.Prefixes[0].Name != "2001:db8::/48" {
		t.Fatalf("%+v", net)
	}
	var tree []Branch
	f.call("GET", "/api/ipam/tree", nil, 200, &tree)
	if len(tree) != 3 || tree[2].Depth != 1 || tree[0].Used < 90 {
		t.Fatalf("%+v", tree)
	}
}

// TestRights: a permission on a prefix or site covers what is in it, and
// nothing else is shown, changed or widened.
func TestRights(t *testing.T) {
	f := setup(t)
	east, west := f.add("sites", map[string]any{"name": "East"}), f.add("sites", map[string]any{"name": "West"})
	mine := f.add("prefixes", map[string]any{"prefix": "10.1.0.0/16"})
	f.add("prefixes", map[string]any{"prefix": "10.0.0.0/8", "site": west.ID})
	other := f.add("prefixes", map[string]any{"prefix": "10.2.0.0/16"})
	inside := f.add("addresses", map[string]any{"address": "10.1.0.1"})
	outside := f.add("addresses", map[string]any{"address": "10.2.0.1"})
	rack := f.add("racks", map[string]any{"name": "secret-rack", "site": west.ID})
	f.role = "operator"
	level := "read"
	f.grants = Grants{Permit: func(kind, id, l string) bool {
		order := map[string]int{"read": 1, "execute": 2, "write": 3}
		return (kind == "prefix" && id == mine.ID || kind == "site" && id == east.ID) && order[l] <= order[level]
	}}
	var page Page
	f.call("GET", "/api/ipam/objects/addresses", nil, 200, &page)
	if page.Total != 1 || page.Items[0].ID != inside.ID || page.Items[0].CanWrite {
		t.Fatalf("%+v", page)
	}
	f.call("GET", "/api/ipam/objects/addresses/"+outside.ID, nil, 404, nil)
	f.call("GET", "/api/ipam/racks/"+rack.ID+"/elevation", nil, 404, nil)
	for _, path := range []string{"/api/ipam/search?q=secret", "/api/ipam/search?q=10.2.0.1", "/api/ipam/tree", "/api/ipam/export?format=json", "/api/ipam/topology"} {
		if out := f.call("GET", path, nil, 200, nil); strings.Contains(out, "secret") || strings.Contains(out, "10.2.0") || strings.Contains(out, "West") {
			t.Errorf("%s shows too much: %s", path, out)
		}
	}
	f.call("POST", "/api/ipam/reservations", map[string]any{"prefix": "10.1.0.0/16", "key": "k"}, 403, nil)
	level = "execute"
	f.call("POST", "/api/ipam/reservations", map[string]any{"prefix": "10.1.0.0/16", "key": "k"}, 200, nil)
	f.call("POST", "/api/ipam/reservations", map[string]any{"prefix": "10.2.0.0/16", "key": "k2"}, 404, nil)
	f.call("POST", "/api/ipam/objects/addresses", Input{Values: map[string]any{"address": "10.1.0.9"}}, 403, nil)
	level = "write"
	f.call("POST", "/api/ipam/objects/addresses", Input{Values: map[string]any{"address": "10.1.0.9"}}, 201, nil)
	f.call("POST", "/api/ipam/objects/addresses", Input{Values: map[string]any{"address": "10.2.0.9"}}, 403, nil)
	f.call("POST", "/api/ipam/objects/prefixes", Input{Values: map[string]any{"prefix": "10.1.4.0/24"}}, 201, nil)
	// A wider prefix would give everything in it.
	f.call("POST", "/api/ipam/objects/prefixes", Input{Values: map[string]any{"prefix": "10.0.0.0/7", "site": east.ID}}, 403, nil)
	f.call("PUT", "/api/ipam/objects/prefixes/"+mine.ID, Input{Values: map[string]any{"prefix": "10.0.0.0/12"}, Version: 1}, 403, nil)
	f.call("DELETE", "/api/ipam/objects/prefixes/"+other.ID, nil, 404, nil)
	f.call("POST", "/api/ipam/objects/racks", Input{Values: map[string]any{"name": "r", "site": west.ID}}, 400, nil)
	f.call("POST", "/api/ipam/objects/racks", Input{Values: map[string]any{"name": "r", "site": east.ID}}, 201, nil)
	csv := "address,routingDomain\n10.1.0.50,\n10.2.0.50,\n"
	f.call("POST", "/api/ipam/import", ImportInput{Format: "csv", Kind: "addresses", Content: csv}, 403, nil)
	f.call("GET", "/api/ipam/objects/addresses?q=10.1.0.50", nil, 200, &page)
	if page.Total != 0 {
		t.Fatal("half an import was kept")
	}
	// What is about the platform needs the right itself.
	for _, c := range [][2]string{{"GET", "discovery"}, {"POST", "discovery/run"}, {"PUT", "settings"}, {"PUT", "sources"}, {"POST", "findings/x"}, {"GET", "dns"}, {"GET", "dns/providers"}, {"GET", "dns/drift"}, {"PUT", "dns/zones"}, {"DELETE", "dns/zones/x"}, {"POST", "dns/changes"}} {
		f.call(c[0], "/api/ipam/"+c[1], map[string]any{}, 403, nil)
	}
}

func TestJudge(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at, net := netip.MustParseAddr, netip.MustParsePrefix
	ago := func(d time.Duration) *time.Time { x := now.Add(-d); return &x }
	day := 24 * time.Hour
	p := plan{
		prefixes: []planPrefix{{"", net("10.0.0.0/16"), "active"}, {"", net("10.0.1.0/24"), "active"}, {"blue", net("10.0.1.0/24"), "active"}},
		addresses: []planAddress{
			{id: "a", address: at("10.0.1.1"), status: "assigned", lastSeen: ago(time.Hour)},
			{id: "b", address: at("10.0.1.2"), status: "assigned", lastSeen: ago(60 * day)},
			{id: "c", address: at("10.0.1.3"), status: "assigned", created: now.Add(-60 * day)},
			{id: "d", address: at("10.0.1.4"), status: "assigned", role: "shared", lastSeen: ago(time.Hour)},
			{id: "e", address: at("10.0.1.5"), status: "reserved", created: now.Add(-60 * day)},
			{id: "f", vrf: "blue", address: at("10.0.1.3"), status: "assigned", created: now.Add(-60 * day)},
		},
		sightings: []sighting{
			{address: at("10.0.1.1"), mac: "aa", name: "one", iface: "eth0", network: net("10.0.1.0/24"), last: now},
			{address: at("10.0.1.1"), mac: "bb", name: "two", iface: "eth0", last: now},
			{address: at("10.0.1.4"), mac: "aa", name: "one", last: now},
			{address: at("10.0.1.4"), mac: "bb", name: "two", last: now},
			{address: at("10.0.1.9"), mac: "cc", name: "one", iface: "eth0", last: now},
			{address: at("10.0.2.1"), mac: "dd", name: "one", iface: "eth1", network: net("10.0.2.0/24"), last: now},
			{address: at("10.0.1.8"), mac: "ee", name: "three", iface: "eth0", network: net("10.0.0.0/20"), last: now},
			{address: at("172.16.0.9"), mac: "ff", name: "one", iface: "eth2", last: now},
		},
	}
	got := []string{}
	for _, f := range judge(p, now, time.Hour, 30*day) {
		got = append(got, f.Kind+" "+f.Subject)
	}
	slices.Sort(got)
	want := []string{"duplicate 10.0.1.1", "network 10.0.2.0/24", "overlap 10.0.0.0/20", "stale 10.0.1.2", "unknown 10.0.1.8", "unknown 10.0.1.9", "unknown 10.0.2.1", "unseen 10.0.1.3"}
	if !slices.Equal(got, want) {
		t.Fatalf("\n got %v\nwant %v", got, want)
	}
}

func TestDiscovery(t *testing.T) {
	f := setup(t)
	env := platform.ID()
	leases := []Lease{{Address: "192.0.2.200", MAC: "00:00:5e:00:53:aa", Name: "laptop"}, {Address: "nonsense"}}
	f.m.Servers = func(context.Context) ([]Server, error) {
		return []Server{{ID: env, Agent: env, Name: "web-1", Model: "X1"}}, nil
	}
	var asked atomic.Int32
	f.m.Facts = func(context.Context, string) (agentprotocol.NetworkFacts, error) {
		asked.Add(1)
		return agentprotocol.NetworkFacts{State: agentprotocol.ExposureOK, Interfaces: []agentprotocol.NetworkInterface{
			{Name: "eth0", MAC: "00:00:5e:00:53:01", MTU: 1500, SpeedMbps: 10000, Addresses: []string{"192.0.2.10/24", "fe80::1/64", "bogus"}},
			{Name: "docker0", MAC: "00:00:5e:00:53:02", Virtual: true, Addresses: []string{"172.17.0.1/16"}},
			{Name: "bad\x1b[2J", Addresses: []string{"192.0.2.66/24"}},
		}, Neighbours: []agentprotocol.NetworkNeighbour{{Address: "192.0.2.77", MAC: "00:00:5e:00:53:77", Interface: "eth0"}, {Address: "172.17.0.2", MAC: "00:00:5e:00:53:03", Interface: "docker0"}}}, nil
	}
	f.m.Cloud = func(context.Context) ([]CloudAddress, error) {
		return []CloudAddress{{Address: "198.51.100.7", Server: "cloud-1", Provider: "Example Cloud"}}, nil
	}
	f.m.Providers = func(context.Context) ([]Provider, error) {
		return []Provider{{ID: "p|c", Name: "DHCP", Leases: true}}, nil
	}
	f.m.Leases = func(context.Context, string) ([]Lease, error) { return leases, nil }

	// Off by default: nothing is read.
	var d Discovery
	f.call("POST", "/api/ipam/discovery/run", nil, 200, &d)
	var page Page
	if f.call("GET", "/api/ipam/objects/devices", nil, 200, &page); page.Total != 0 || d.Settings.Discovery || len(d.Sources) != 1 || d.Sources[0].Enabled {
		t.Fatalf("%+v %+v", page, d)
	}
	f.add("prefixes", map[string]any{"prefix": "192.0.2.0/24"})
	d.Settings.Discovery, d.Settings.Cloud = true, true
	f.call("PUT", "/api/ipam/settings", d.Settings, 200, nil)
	f.call("PUT", "/api/ipam/settings", d.Settings, 409, nil)
	f.call("PUT", "/api/ipam/sources", SourceInput{Kind: "dhcp", Ref: "p|c", Enabled: true}, 200, nil)
	f.call("POST", "/api/ipam/discovery/run", nil, 200, &d)
	// The sources are not read again at once, and never two at a time.
	first := asked.Load()
	if f.call("POST", "/api/ipam/discovery/run", nil, 200, &d); asked.Load() != first || first != 1 {
		t.Fatalf("the agent was asked %d times", asked.Load())
	}
	later := func(by time.Duration) {
		f.mu.Lock()
		f.now = f.now.Add(by)
		f.mu.Unlock()
	}
	later(2 * time.Minute)
	conn, err := f.m.DB.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(context.Background(), `SELECT pg_advisory_lock(hashtext(current_schema() || ':wmi.ipam.discovery'))`); err != nil {
		t.Fatal(err)
	}
	f.call("POST", "/api/ipam/discovery/run", nil, 409, nil)
	if _, err := conn.Exec(context.Background(), `SELECT pg_advisory_unlock_all()`); err != nil {
		t.Fatal(err)
	}
	conn.Release()
	f.call("POST", "/api/ipam/discovery/run", nil, 200, &d)
	if f.call("GET", "/api/ipam/objects/devices", nil, 200, &page); page.Total != 1 || page.Items[0].Name != "web-1" || page.Items[0].Values["asset"] != "server:"+env || page.Items[0].Source != "agent" {
		t.Fatalf("%+v", page)
	}
	if f.call("GET", "/api/ipam/objects/interfaces", nil, 200, &page); page.Total != 1 || page.Items[0].Values["speed"] != float64(10000) {
		t.Fatalf("%+v", page)
	}
	f.call("GET", "/api/ipam/objects/addresses", nil, 200, &page)
	names := map[string]string{}
	for _, a := range page.Items {
		names[a.Name] = a.Source + " " + a.Values["status"].(string)
	}
	if len(names) != 3 || names["192.0.2.10"] != "agent assigned" || names["198.51.100.7"] != "cloud assigned" || names["192.0.2.200"] != "dhcp dhcp" {
		t.Fatalf("%v", names)
	}
	if len(d.Findings) != 1 || d.Findings[0].Kind != "unknown" || d.Findings[0].Subject != "192.0.2.77" {
		t.Fatalf("%+v", d.Findings)
	}
	f.call("POST", "/api/ipam/findings/"+d.Findings[0].ID, FindingInput{Ignored: true}, 400, nil)
	f.call("POST", "/api/ipam/findings/"+d.Findings[0].ID, FindingInput{Ignored: true, Reason: "A printer"}, 200, nil)
	// A lease that ended goes a day later; an ignored finding stays so.
	leases = nil
	f.mu.Lock()
	f.now = f.now.Add(25 * time.Hour)
	f.mu.Unlock()
	f.call("POST", "/api/ipam/discovery/run", nil, 200, &d)
	if f.call("GET", "/api/ipam/objects/addresses?q=192.0.2.200", nil, 200, &page); page.Total != 0 || len(d.Findings) != 1 || !d.Findings[0].Ignored {
		t.Fatalf("%+v %+v", page, d.Findings)
	}
}

// TestDiscoveryBounds: an agent writes only to addresses of its own Server,
// and of networks a person put the Server in.
func TestDiscoveryBounds(t *testing.T) {
	f := setup(t)
	env, ctx := platform.ID(), context.Background()
	server := Server{ID: env, Agent: env, Name: "web-1"}
	facts := agentprotocol.NetworkFacts{State: agentprotocol.ExposureOK, Interfaces: []agentprotocol.NetworkInterface{
		{Name: "eth0", MAC: "00:00:5e:00:53:01", Addresses: []string{"192.0.2.10/24", "198.51.100.1/24", "203.0.113.5/24"}},
	}, Neighbours: []agentprotocol.NetworkNeighbour{{Address: "198.51.100.2", MAC: "00:00:5e:00:53:02", Interface: "eth0"}, {Address: "192.0.2.2", MAC: "00:00:5e:00:53:03", Interface: "eth0"}}}
	site := f.add("sites", map[string]any{"name": "Here"})
	f.add("prefixes", map[string]any{"prefix": "192.0.2.0/24", "site": site.ID})
	f.add("prefixes", map[string]any{"prefix": "198.51.100.0/24"})
	for _, a := range []string{"192.0.2.10", "192.0.2.2", "198.51.100.1", "198.51.100.2"} {
		f.add("addresses", map[string]any{"address": a})
	}
	touched := func(address string) (seen, mac, linked bool) {
		t.Helper()
		if err := f.m.DB.QueryRow(ctx, `SELECT last_seen IS NOT NULL,mac<>'',interface_id IS NOT NULL FROM ipam_addresses WHERE tenant_id=1 AND address=$1::inet`, address).Scan(&seen, &mac, &linked); err != nil {
			t.Fatal(address, err)
		}
		return seen, mac, linked
	}
	if err := f.m.takeFacts(ctx, server, facts); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"192.0.2.10", "192.0.2.2", "198.51.100.1", "198.51.100.2"} {
		if seen, mac, linked := touched(a); seen || mac || linked {
			t.Errorf("%s was written to by a Server nobody put in its network", a)
		}
	}
	// One that nobody wrote down is new, and the Server's own.
	if seen, mac, linked := touched("203.0.113.5"); !seen || !mac || !linked {
		t.Error("the Server's own address was not written down")
	}
	if _, err := f.m.DB.Exec(ctx, `UPDATE ipam_devices SET site_id=$1::uuid WHERE environment_id=$2::uuid`, site.ID, env); err != nil {
		t.Fatal(err)
	}
	if err := f.m.takeFacts(ctx, server, facts); err != nil {
		t.Fatal(err)
	}
	if seen, mac, linked := touched("192.0.2.10"); !seen || !mac || !linked {
		t.Error("the Server's site did not let it fill in its address")
	}
	if seen, _, _ := touched("192.0.2.2"); !seen {
		t.Error("a neighbour at the Server's site was not seen")
	}
	if seen, mac, linked := touched("198.51.100.1"); seen || mac || linked {
		t.Error("the site opened another network")
	}
}

func TestDrift(t *testing.T) {
	zones := []DNSZone{{ID: "f", Name: "example.com", Provider: "p", Zone: "z1", TTL: 300}, {ID: "r", Name: "2.0.192.in-addr.arpa", Provider: "p", Zone: "z2"}}
	list := []named{{name: "web.example.com", address: netip.MustParseAddr("192.0.2.1")}, {name: "db.example.com", address: netip.MustParseAddr("192.0.2.2")}, {vrf: "blue", name: "x.example.com", address: netip.MustParseAddr("192.0.2.3")}, {name: "a.example.org", address: netip.MustParseAddr("192.0.2.4")}}
	rows, matches := drift(zones, list, map[string][]Record{
		"f": {{ID: "1", Type: "A", Name: "Web.example.com.", Content: "192.0.2.1"}, {ID: "2", Type: "a", Name: "db.example.com", Content: "192.0.2.99"}, {ID: "3", Type: "A", Name: "old.example.com", Content: "192.0.2.50"}, {ID: "4", Type: "MX", Name: "example.com", Content: "mail"}, {ID: "5", Type: "A", Name: "evil.example.net", Content: "192.0.2.1"}},
		"r": {{ID: "6", Type: "PTR", Name: "1.2.0.192.in-addr.arpa", Content: "web.example.com."}},
	})
	got := []string{}
	for _, d := range rows {
		got = append(got, d.State+" "+d.Type+" "+d.Name+" "+d.Have+">"+d.Want)
	}
	want := []string{"missing PTR 2.2.0.192.in-addr.arpa >db.example.com", "missing PTR 4.2.0.192.in-addr.arpa >a.example.org", "different A db.example.com 192.0.2.99>192.0.2.2", "extra A old.example.com 192.0.2.50>"}
	if matches != 2 || !slices.Equal(got, want) {
		t.Fatalf("%d\n got %v\nwant %v", matches, got, want)
	}
	// A zone that was not read is not judged.
	if rows, _ := drift(zones, list, map[string][]Record{}); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
}

// TestDNSChanges: changes wait for an approval, change only what is still as
// it was, and are never deletions.
func TestDNSChanges(t *testing.T) {
	f := setup(t)
	records := []Record{{ID: "1", Type: "A", Name: "web.example.com", Content: "192.0.2.9", TTL: 60}, {ID: "2", Type: "A", Name: "gone.example.com", Content: "192.0.2.8"}}
	var applied []RecordChange
	f.m.Records = func(context.Context, string) ([]Zone, error) {
		return []Zone{{ID: "z", Name: "example.com", Records: records}}, nil
	}
	f.m.Apply = func(_ context.Context, provider, key string, list []RecordChange) ([]RecordResult, error) {
		applied = append(applied, list...)
		out := []RecordResult{}
		for range list {
			out = append(out, RecordResult{OK: true})
		}
		return out, nil
	}
	var asked approvals.Request
	f.m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		asked = q
		return approvals.Approval{ID: platform.ID()}, nil
	}
	f.add("addresses", map[string]any{"address": "192.0.2.1", "dnsName": "web.example.com"})
	f.add("addresses", map[string]any{"address": "192.0.2.2", "dnsName": "new.example.com"})
	f.call("PUT", "/api/ipam/dns/zones", DNSZone{Provider: "p|c", Zone: "other"}, 400, nil)
	f.call("PUT", "/api/ipam/dns/zones", DNSZone{Provider: "p|c", Zone: "z", Name: "evil.example.net"}, 200, nil)
	var report DriftReport
	f.call("GET", "/api/ipam/dns/drift", nil, 200, &report)
	if len(report.Rows) != 3 {
		t.Fatalf("%+v", report)
	}
	keys := map[string]string{}
	for _, r := range report.Rows {
		keys[r.State] = r.Key
	}
	f.call("POST", "/api/ipam/dns/changes", DNSChangeInput{Records: []string{keys["extra"]}}, 400, nil)
	f.call("POST", "/api/ipam/dns/changes", DNSChangeInput{Records: []string{"0"}}, 409, nil)
	var c DNSChange
	f.call("POST", "/api/ipam/dns/changes", DNSChangeInput{Records: []string{keys["missing"], keys["different"]}}, 200, &c)
	if c.State != "approval" || len(applied) != 0 || !asked.DisallowSelf || !asked.RequireAuth || !strings.Contains(asked.Description, "192.0.2.9 to 192.0.2.1") {
		t.Fatalf("%+v %+v", c, asked)
	}
	// One record moved while the approval waited.
	records[0].Content = "192.0.2.10"
	f.m.ApprovalResolved(f.ctx, approvals.Approval{RunID: c.ID, State: "approved", Responder: "alex"})
	f.m.ApprovalResolved(f.ctx, approvals.Approval{RunID: c.ID, State: "approved", Responder: "alex"})
	var done DNS
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		f.call("GET", "/api/ipam/dns", nil, 200, &done)
		if done.Changes[0].State != "running" || time.Now().After(deadline) {
			break
		}
	}
	if c = done.Changes[0]; c.State != "applied" || c.DecidedBy != "alex" || len(applied) != 1 || applied[0].From != "" || applied[0].Name != "new.example.com" {
		t.Fatalf("%+v %+v", c, applied)
	}
	if f.audited("ipam.dns.request") != 1 || f.audited("ipam.dns.apply") != 1 {
		t.Fatal("not audited")
	}
	// Without an approval, a recent sign-in is needed.
	step := false
	f.m.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		if !step {
			platform.Error(w, 403, "Sign in again")
		}
		return step
	}
	s, _, _ := f.m.settings(f.ctx)
	s.ApproveDNS = false
	f.call("PUT", "/api/ipam/settings", s, 403, nil)
	step = true
	f.call("PUT", "/api/ipam/settings", s, 200, nil)
	step = false
	f.call("POST", "/api/ipam/dns/changes", DNSChangeInput{Records: []string{keys["missing"]}}, 403, nil)
	f.m.Apply = func(context.Context, string, string, []RecordChange) ([]RecordResult, error) {
		return nil, errors.New("offline")
	}
	step = true
	f.call("POST", "/api/ipam/dns/changes", DNSChangeInput{Records: []string{keys["missing"]}}, 200, &c)
	if c.State != "failed" || !strings.Contains(c.Rows[0].Result, "offline") {
		t.Fatalf("%+v", c)
	}
}

func TestExchange(t *testing.T) {
	f := setup(t)
	netbox := `{"sites":[{"name":"HQ","parent":null},{"name":"Lab","parent":{"name":"HQ"}}],
 "racks":{"count":1,"results":[{"name":"R1","site":{"name":"HQ"},"u_height":42}]},
 "vlans":[{"vid":20,"name":"servers","status":{"value":"active","label":"Active"}}],
 "vrfs":[{"name":"Blue","rd":"65000:1"}],
 "devices":[{"name":"sw1","role":{"name":"Switch"},"device_type":{"model":"M1","manufacturer":{"name":"Example"}},"site":{"name":"HQ"},"rack":{"name":"R1"},"position":10.0,"face":{"value":"front"},"status":{"value":"active"},"custom_fields":{"owner":"net"}}],
 "interfaces":[{"name":"ge-0","device":{"name":"sw1"},"type":{"value":"1000base-t"},"mac_address":"00:00:5E:00:53:09","speed":1000000}],
 "prefixes":[{"prefix":"10.0.0.0/8","status":{"value":"container"}},{"prefix":"10.0.20.0/24","vlan":{"vid":20,"name":"servers"},"vrf":null,"status":{"value":"active"},"role":{"name":"Production"},"scope":{"name":"HQ"}}],
 "ip_ranges":[{"start_address":"10.0.20.100/24","end_address":"10.0.20.150/24","role":{"name":"DHCP"}}],
 "ip_addresses":[{"address":"10.0.20.1/24","status":{"value":"active"},"role":{"value":"vrrp"},"dns_name":"gw.example.com","assigned_object":{"name":"ge-0","device":{"name":"sw1"}}},{"address":"10.0.20.1/24","vrf":{"name":"Blue"}}]}`
	var res ImportResult
	f.call("POST", "/api/ipam/import", ImportInput{Format: "netbox", Content: netbox, Preview: true}, 200, &res)
	var page Page
	if f.call("GET", "/api/ipam/objects/sites", nil, 200, &page); res.Created != 12 || page.Total != 0 {
		t.Fatalf("%+v %d", res, page.Total)
	}
	f.call("POST", "/api/ipam/import", ImportInput{Format: "netbox", Content: netbox}, 200, &res)
	f.call("POST", "/api/ipam/import", ImportInput{Format: "netbox", Content: netbox}, 200, &res)
	if res.Created != 0 || res.Updated != 0 || res.Unchanged != 12 {
		t.Fatalf("again: %+v", res)
	}
	f.call("GET", "/api/ipam/objects/addresses?q=gw.example.com", nil, 200, &page)
	if a := page.Items[0]; a.Values["role"] != "shared" || a.Refs["interface"].Name != "sw1 ge-0" {
		t.Fatalf("%+v", a)
	}
	f.call("GET", "/api/ipam/objects/devices", nil, 200, &page)
	if d := page.Items[0]; d.Values["unit"] != float64(10) || d.Fields["owner"] != "net" || d.Values["manufacturer"] != "Example" || d.Values["role"] != "switch" {
		t.Fatalf("%+v", d)
	}

	// Its CSV exports name other columns the same way.
	f.call("POST", "/api/ipam/import", ImportInput{Format: "netbox", Kind: "prefixes", Content: "\ufeffPrefix,Status,VRF,cf_team\n10.9.0.0/24,Active,Blue,core\n"}, 200, &res)
	if res.Created != 1 {
		t.Fatalf("%+v", res)
	}

	php := `{"vrf":[{"vrfId":"3","name":"Blue"}],"vlans":[{"vlanId":"7","number":"30","name":"voice"}],
 "subnets":{"code":200,"success":true,"data":[{"id":"1","subnet":"10.30.0.0","mask":"24","vlanId":"7","vrfId":"0","description":"Phones"},{"id":"2","subnet":"","mask":"","isFolder":"1","description":"Folder"}]},
 "addresses":[{"ip":"10.30.0.1","hostname":"Phone Gateway","is_gateway":"1","tag":"2","mac":"00:00:5e:00:53:30"},{"ip":"10.30.0.2","hostname":"pbx.example.com","tag":"3"}]}`
	f.call("POST", "/api/ipam/import", ImportInput{Format: "phpipam", Content: php}, 200, &res)
	if res.Created != 4 || len(res.Skipped) != 1 {
		t.Fatalf("%+v", res)
	}
	f.call("GET", "/api/ipam/objects/addresses?within=10.30.0.0/24", nil, 200, &page)
	if page.Total != 2 || page.Items[0].Values["role"] != "gateway" || page.Items[0].Description != "Phone Gateway" || page.Items[1].Values["status"] != "reserved" {
		t.Fatalf("%+v", page)
	}

	// An export goes back in unchanged, elsewhere it creates the same.
	before := f.call("GET", "/api/ipam/export?format=json", nil, 200, nil)
	f.call("POST", "/api/ipam/import", ImportInput{Format: "wemanageit", Content: before}, 200, &res)
	if res.Created+res.Updated != 0 {
		t.Fatalf("%+v", res)
	}
	g := setup(t)
	g.call("POST", "/api/ipam/import", ImportInput{Format: "wemanageit", Content: before}, 200, &res)
	if after := g.call("GET", "/api/ipam/export?format=json", nil, 200, nil); after != before {
		t.Fatalf("\n%s\n%s", before, after)
	}
	g.add("sites", map[string]any{"name": "=cmd()"})
	out := g.call("GET", "/api/ipam/export?format=csv&kind=sites", nil, 200, nil)
	if !strings.Contains(out, "'=cmd()") {
		t.Fatal(out)
	}
	g.call("POST", "/api/ipam/import", ImportInput{Format: "csv", Kind: "sites", Content: out}, 200, &res)
	if res.Created != 0 {
		t.Fatalf("%+v", res)
	}
	// One bad row keeps the others out, and says which it is.
	if msg := g.call("POST", "/api/ipam/import", ImportInput{Format: "csv", Kind: "vlans", Content: "vid;name\n40;ok\n5000;bad\n"}, 400, nil); !strings.Contains(msg, "row 2") {
		t.Fatal(msg)
	}
	g.call("GET", "/api/ipam/objects/vlans?q=40", nil, 200, &page)
	if page.Total != 0 {
		t.Fatal("half an import was kept")
	}
	for _, bad := range []ImportInput{{Format: "x"}, {Format: "netbox", Content: "[]"}, {Format: "netbox", Content: "{}"}, {Format: "wemanageit", Content: "{}"}, {Format: "csv", Kind: "prefixes"}, {Format: "csv", Kind: "prefixes", Content: "nope\n1\n"}} {
		g.call("POST", "/api/ipam/import", bad, 400, nil)
	}
}
