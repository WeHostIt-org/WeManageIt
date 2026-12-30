package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/inventory"
)

// TestInventory covers the inventory end to end (docs/design/
// service-map-inventory.md): discovery of servers, stacks, containers and
// volumes from a fake engine, inferred edges, attributes and effective
// criticality, impact, resource-mode visibility, correlation with
// untrusted claims and conflicts, removal, history, export and manual
// assets.
func TestInventory(t *testing.T) {
	var mu sync.Mutex
	webID := strings.Repeat("a", 64)
	orphan := true
	engine := newFakeEngine()
	engine.Extra = func(w http.ResponseWriter, r *http.Request, path string, body []byte) bool {
		switch path {
		case "/info":
			io.WriteString(w, `{"ID":"ENGINE-1111","Name":"prod-docker-1","OperatingSystem":"Debian GNU/Linux 13","KernelVersion":"6.12.0","Architecture":"x86_64","NCPU":8,"MemTotal":34359738368,"ServerVersion":"28.1.0"}`)
			return true
		case "/containers/json":
			mu.Lock()
			defer mu.Unlock()
			rows := []string{
				`{"Id":"` + webID + `","Names":["/shop-web-1"],"Image":"registry.example.com/shop/web:1","State":"running","Status":"Up 2 hours (healthy)",
  "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"web"},"Ports":[{"IP":"0.0.0.0","PrivatePort":80,"PublicPort":8080,"Type":"tcp"}],
  "Mounts":[{"Type":"volume","Name":"shop_uploads","Destination":"/uploads","Driver":"local"}],"NetworkSettings":{"Networks":{"shop_default":{"IPAddress":"172.20.0.2"}}}}`,
				`{"Id":"` + strings.Repeat("b", 64) + `","Names":["/shop-db-1"],"Image":"postgres:18","State":"exited","Status":"Exited (1) 3 minutes ago",
  "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"db"},"Mounts":[{"Type":"volume","Name":"shop_db","Destination":"/var/lib/postgresql/data"}]}`,
			}
			if orphan {
				rows = append(rows, `{"Id":"`+strings.Repeat("c", 64)+`","Names":["/orphan"],"Image":"busybox","State":"running","Status":"Up 1 minute","Labels":{}}`)
			}
			io.WriteString(w, "["+strings.Join(rows, ",")+"]")
			return true
		}
		return false
	}
	f := newInfraFixture(t, "inventory", engine)
	ctx := context.Background()
	inv := f.app.Inventory
	if inv == nil {
		t.Fatal("App.Inventory is not wired")
	}
	f.call(f.admin, "POST", "/api/registries", map[string]any{"name": "Shop registry", "provider": "custom", "address": "registry.example.com", "username": "ci", "secret": "ci-registry-password", "environmentIds": []string{}, "groupIds": []string{}}, 200)
	var stack struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "shop", "definition": `services:
  web:
    image: registry.example.com/shop/web:1
    depends_on: [db]
    environment:
      DATABASE_HOST: db
      DB_PASSWORD: never-read
  db:
    image: postgres:18
`}, 200), &stack)
	if stack.ID == "" {
		t.Fatal("no stack ID")
	}
	collect := func() {
		t.Helper()
		if err := inv.CollectAll(ctx); err != nil {
			t.Fatalf("collect: %v", err)
		}
	}
	collect()

	type summary struct {
		ID, Key, Kind, Name, Health, Location string
		EffectiveCriticality                  int
	}
	type page struct {
		Items     []summary
		Total     int
		Kinds     map[string]int
		Attention inventory.Attention
	}
	list := func(c *http.Client, query string) page {
		t.Helper()
		var p page
		f.decode(f.call(c, "GET", "/api/inventory/assets?limit=500"+query, nil, 200), &p)
		return p
	}
	byKey := func(p page) map[string]summary {
		out := map[string]summary{}
		for _, s := range p.Items {
			out[s.Key] = s
		}
		return out
	}
	assets := byKey(list(f.admin, ""))
	webKey, dbKey := "container:"+f.env+"/shop-web-1", "container:"+f.env+"/shop-db-1"
	for _, k := range []string{"server:" + f.env, "stack:" + stack.ID, "stack-service:" + stack.ID + "/web", "stack-service:" + stack.ID + "/db", webKey, dbKey,
		"volume:" + f.env + "/shop_uploads", "container:" + f.env + "/orphan"} {
		if _, ok := assets[k]; !ok {
			t.Fatalf("missing %s in %v", k, keysOf(assets))
		}
	}
	if assets[webKey].Health != "ok" || assets[dbKey].Health != "down" || assets["stack:"+stack.ID].Health != "degraded" {
		t.Fatalf("health web %s db %s stack %s", assets[webKey].Health, assets[dbKey].Health, assets["stack:"+stack.ID].Health)
	}
	if assets[webKey].Location != "engine" {
		t.Fatalf("location %q", assets[webKey].Location)
	}

	// Relationships of the web container, with their evidence.
	type edge struct {
		ID, From, To, Type, Via, Origin, State string
		Evidence                               map[string]any
	}
	type rels struct {
		Edges []edge
		Nodes []struct {
			ID, Key  string
			LastSeen *time.Time
		}
	}
	relsOf := func(c *http.Client, key, query string, want int) rels {
		t.Helper()
		var r rels
		b := f.call(c, "GET", "/api/inventory/assets/"+esc(key)+"/relationships"+query, nil, want)
		if want == 200 {
			f.decode(b, &r)
		}
		return r
	}
	web := assets[webKey].ID
	r := relsOf(f.admin, web, "", 200)
	keyOfID := map[string]string{}
	for _, s := range assets {
		keyOfID[s.ID] = s.Key
	}
	// Each related resource says when it was last read, which its health is
	// as of.
	for _, n := range r.Nodes {
		if n.LastSeen == nil || time.Since(*n.LastSeen) > time.Hour {
			t.Fatalf("%s was last read %v", n.Key, n.LastSeen)
		}
	}
	has := func(r rels, from, typ, to string) *edge {
		for i, e := range r.Edges {
			if keyOfID[e.From] == from && e.Type == typ && keyOfID[e.To] == to {
				return &r.Edges[i]
			}
		}
		return nil
	}
	for _, want := range [][3]string{{webKey, "runs-on", "server:" + f.env}, {webKey, "part-of", "stack:" + stack.ID}, {webKey, "stores-on", "volume:" + f.env + "/shop_uploads"},
		{webKey, "part-of", "stack-service:" + stack.ID + "/web"}} {
		if has(r, want[0], want[1], want[2]) == nil {
			t.Fatalf("missing edge %v in %+v", want, r.Edges)
		}
	}
	if e := has(r, webKey, "part-of", "stack:"+stack.ID); e.Evidence["label"] != "com.docker.compose.project" {
		t.Fatalf("evidence %v", e.Evidence)
	}
	svcWeb := assets["stack-service:"+stack.ID+"/web"].ID
	r = relsOf(f.admin, svcWeb, "?state=suggested", 200)
	var suggested *edge
	for i, e := range r.Edges {
		if e.State == "suggested" && keyOfID[e.To] == "stack-service:"+stack.ID+"/db" {
			suggested = &r.Edges[i]
		}
	}
	// DATABASE_HOST suggests web → db; the password variable is never read.
	if suggested != nil {
		t.Fatalf("a suggestion duplicates the declared depends_on: %+v", suggested)
	}
	r = relsOf(f.admin, svcWeb, "", 200)
	if has(r, "stack-service:"+stack.ID+"/web", "depends-on", "stack-service:"+stack.ID+"/db") == nil {
		t.Fatalf("compose depends_on edge missing: %+v", r.Edges)
	}
	if regID := assets["registry:"+registryID(t, f)].ID; regID == "" || has(relsOf(f.admin, web, "", 200), webKey, "depends-on", "registry:"+registryID(t, f)) == nil {
		t.Fatal("container → registry edge missing")
	}

	// Attributes: a criticality-1 service the stack is part of makes the
	// server effectively criticality 1.
	var svc struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/inventory/assets", map[string]any{"kind": "service", "name": "Shop", "attributes": map[string]any{"criticality": 1, "tags": []string{"app:shop"}}}, 201), &svc)
	f.call(f.admin, "POST", "/api/inventory/edges", map[string]any{"from": "stack:" + stack.ID, "to": svc.ID, "type": "part-of", "reason": "The shop runs here"}, 201)
	f.call(f.admin, "POST", "/api/inventory/edges", map[string]any{"from": svc.ID, "to": "stack:" + stack.ID, "type": "part-of", "reason": "cycle"}, 409)
	f.call(f.admin, "POST", "/api/inventory/edges", map[string]any{"from": svc.ID, "to": svc.ID, "type": "depends-on", "reason": "self"}, 400)
	assets = byKey(list(f.admin, ""))
	if c := assets["server:"+f.env].EffectiveCriticality; c != 1 {
		t.Fatalf("server effective criticality %d", c)
	}
	var detail struct {
		Attributes      inventory.Attributes
		CriticalityFrom *inventory.Ref
		CanEdit         bool
		Facts           map[string]any
		Identifiers     []inventory.Identifier
	}
	f.decode(f.call(f.admin, "GET", "/api/inventory/assets/"+esc("server:"+f.env), nil, 200), &detail)
	if detail.CriticalityFrom == nil || detail.CriticalityFrom.ID != svc.ID || !detail.CanEdit || detail.Facts["hostname"] != "prod-docker-1" {
		t.Fatalf("detail %+v", detail)
	}
	if !slices.ContainsFunc(detail.Identifiers, func(i inventory.Identifier) bool { return i.Scheme == "docker-engine-id" && i.Value == "engine1111" }) {
		t.Fatalf("identifiers %+v", detail.Identifiers)
	}
	// WMI-1873: identifiers a plugin gives name one asset each, or none.
	if got := f.app.Inventory.Named(context.Background(), []string{"docker-engine-id:engine1111", "docker-engine-id:nothing", "docker-engine-id:engine1111", "not one"}); !slices.Equal(got, []string{assetID(t, f, "server:"+f.env)}) {
		t.Fatalf("named %v", got)
	}
	attrs := detail.Attributes
	attrs.Criticality, attrs.Stage, attrs.WarrantyEnd, attrs.AssetTag = 2, "production", "2030-01-31", "WMI-0001"
	attrs.Serial = "SRV-123"
	var saved inventory.Attributes
	f.decode(f.call(f.admin, "PUT", "/api/inventory/assets/"+esc("server:"+f.env)+"/attributes", attrs, 200), &saved)
	if saved.Version != attrs.Version+1 || saved.Stage != "production" || saved.Serial != "SRV-123" {
		t.Fatalf("saved %+v", saved)
	}
	f.call(f.admin, "PUT", "/api/inventory/assets/"+esc("server:"+f.env)+"/attributes", attrs, 409)
	var hist []struct{ Change string }
	f.decode(f.call(f.admin, "GET", "/api/inventory/assets/"+esc("server:"+f.env)+"/history", nil, 200), &hist)
	if !slices.ContainsFunc(hist, func(h struct{ Change string }) bool { return h.Change == "attributes" }) {
		t.Fatalf("history %+v", hist)
	}

	// Impact of rebooting the server, by target and by route.
	var imp inventory.Impact
	f.decode(f.call(f.admin, "POST", "/api/inventory/impact", map[string]any{"targets": []string{"server:" + f.env}, "operation": "reboot"}, 200), &imp)
	downKeys := []string{}
	for _, d := range imp.Down {
		downKeys = append(downKeys, d.Key)
	}
	for _, k := range []string{webKey, dbKey, "stack:" + stack.ID} {
		if !slices.Contains(downKeys, k) {
			t.Fatalf("%s not down: %v", k, downKeys)
		}
	}
	if imp.Highest != 1 || imp.Hidden != 0 {
		t.Fatalf("highest %d hidden %d", imp.Highest, imp.Hidden)
	}
	f.decode(f.call(f.admin, "POST", "/api/inventory/impact", map[string]any{"route": map[string]string{"method": "POST", "path": "/api/environments/" + f.env + "/containers/shop-web-1/stop"}}, 200), &imp)
	if len(imp.Targets) != 1 || imp.Targets[0].Key != webKey || imp.Operation != "stop" {
		t.Fatalf("route impact %+v", imp.Targets)
	}
	f.call(f.admin, "POST", "/api/inventory/impact", map[string]any{"route": map[string]string{"method": "POST", "path": "/api/environments/" + f.env + "/containers/shop-web-1/start"}}, 404)

	// Resource mode: a viewer with read on the server sees the server and
	// what is on it, not the stack; impact counts the stack without
	// naming it; writes need write.
	viewer := f.user("inv-viewer", "viewer")
	var viewerUser struct{ ID string }
	f.decode(f.call(viewer, "GET", "/api/me", nil, 200), &viewerUser)
	var access map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &access)
	access["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", access, 200)
	if p := list(viewer, ""); p.Total != 1 || p.Items[0].Key != "service:"+svc.ID {
		t.Fatalf("viewer without permissions sees %v", byKey(p))
	}
	f.call(viewer, "GET", "/api/inventory/assets/"+esc("server:"+f.env), nil, 404)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + viewerUser.ID, "kind": "server", "target": f.env, "level": "read"}, 200)
	seen := byKey(list(viewer, ""))
	if _, ok := seen[webKey]; !ok {
		t.Fatalf("viewer with read does not see containers: %v", keysOf(seen))
	}
	if _, ok := seen["stack:"+stack.ID]; ok {
		t.Fatal("viewer sees the stack without a stack permission")
	}
	f.decode(f.call(viewer, "POST", "/api/inventory/impact", map[string]any{"targets": []string{"server:" + f.env}, "operation": "reboot"}, 200), &imp)
	for _, d := range imp.Down {
		if d.Key == "stack:"+stack.ID || strings.HasPrefix(d.Key, "stack-service:") {
			t.Fatalf("impact named a hidden asset %s", d.Key)
		}
	}
	if imp.Hidden == 0 {
		t.Fatal("hidden assets were not counted")
	}
	f.call(viewer, "PUT", "/api/inventory/assets/"+esc("server:"+f.env)+"/attributes", saved, 403)
	f.call(viewer, "POST", "/api/inventory/assets", map[string]any{"kind": "hardware", "name": "Switch"}, 403)
	f.call(viewer, "GET", "/api/inventory/sources", nil, 403)
	// The Inventory management right allows editing without power over the
	// resource itself.
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + viewerUser.ID, "kind": "server", "target": f.env, "level": "write"}, 200)
	f.decode(f.call(f.admin, "GET", "/api/inventory/assets/"+esc("server:"+f.env), nil, 200), &detail)
	edit := detail.Attributes
	edit.Notes = "Rack A"
	f.call(viewer, "PUT", "/api/inventory/assets/"+esc("server:"+f.env)+"/attributes", edit, 200)
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &access)
	access["mode"] = "roles"
	f.call(f.admin, "PUT", "/api/iam/settings", access, 200)

	// Correlation: a guest and a server with the same SMBIOS UUID merge; an
	// untrusted claim does not; two servers claiming one machine-id are a
	// conflict.
	inv.AddSource(inventory.Source{Name: "test:machines", Collect: func(context.Context) (inventory.Batch, error) {
		uuid := inventory.Identifier{Scheme: "smbios-uuid", Value: "4C4C4544-0035-3010-8052-B4C04F4E4C32", Strength: 3, Trusted: true}
		mac := inventory.Identifier{Scheme: "mac", Value: "bc:24:11:aa:bb:cc", Strength: 2, Trusted: true}
		untrusted := uuid
		untrusted.Trusted = false
		return inventory.Batch{Complete: true, Assets: []inventory.Asset{
			{Key: "server:vm-agent", Kind: "server", Name: "vm-agent", PermKind: "server", PermID: f.env, Identifiers: []inventory.Identifier{uuid, mac}},
			{Key: "proxmox-guest:pve/101", Kind: "proxmox-guest", Name: "vm101", PermKind: "infrastructure", PermID: "pve", Identifiers: []inventory.Identifier{uuid, mac}},
			{Key: "server:rogue", Kind: "server", Name: "rogue", PermKind: "server", PermID: f.env, Identifiers: []inventory.Identifier{untrusted}},
			{Key: "server:clone-a", Kind: "server", Name: "clone-a", PermKind: "server", PermID: f.env, Identifiers: []inventory.Identifier{{Scheme: "machine-id", Value: "abc123", Strength: 3, Trusted: true}}},
			{Key: "server:clone-b", Kind: "server", Name: "clone-b", PermKind: "server", PermID: f.env, Identifiers: []inventory.Identifier{{Scheme: "machine-id", Value: "abc123", Strength: 3, Trusted: true}}},
		}}, nil
	}})
	collect()
	var merged struct {
		ID     string
		Facets []struct{ ID, Key string }
	}
	f.decode(f.call(f.admin, "GET", "/api/inventory/assets/"+esc("proxmox-guest:pve/101"), nil, 200), &merged)
	if len(merged.Facets) != 2 || merged.Facets[0].Key != "server:vm-agent" {
		t.Fatalf("guest not merged into the agent server: %+v", merged)
	}
	var rogue struct{ Facets []struct{ Key string } }
	f.decode(f.call(f.admin, "GET", "/api/inventory/assets/"+esc("server:rogue"), nil, 200), &rogue)
	if len(rogue.Facets) != 1 {
		t.Fatalf("an untrusted claim merged: %+v", rogue)
	}
	var matches []inventory.Match
	f.decode(f.call(f.admin, "GET", "/api/inventory/matches", nil, 200), &matches)
	conflict := slices.IndexFunc(matches, func(m inventory.Match) bool { return m.Conflict })
	if conflict < 0 {
		t.Fatalf("clones not flagged: %+v", matches)
	}
	// Splitting keeps them apart from then on.
	f.call(f.admin, "POST", "/api/inventory/assets/"+esc("server:vm-agent")+"/split", map[string]any{"facets": []string{merged.Facets[1].ID}}, 200)
	collect()
	f.decode(f.call(f.admin, "GET", "/api/inventory/assets/"+esc("proxmox-guest:pve/101"), nil, 200), &merged)
	if len(merged.Facets) != 1 {
		t.Fatalf("split did not hold: %+v", merged)
	}
	inv.RemoveSource("test:machines")

	// A recreated container keeps its asset and records it; a container
	// that disappears is removed after two collections.
	mu.Lock()
	webID = strings.Repeat("d", 64)
	orphan = false
	mu.Unlock()
	// The engine changed outside WeManageIt: the cached state shows it at
	// its next refresh (docs/CACHE.md); forget it to collect it now.
	f.app.State.Invalidate(ctx, f.env)
	collect()
	collect()
	f.decode(f.call(f.admin, "GET", "/api/inventory/assets/"+esc(webKey)+"/history", nil, 200), &hist)
	if !slices.ContainsFunc(hist, func(h struct{ Change string }) bool { return h.Change == "recreated" }) {
		t.Fatalf("recreate not recorded: %+v", hist)
	}
	if p := list(f.admin, "&state=removed"); !slices.ContainsFunc(p.Items, func(s summary) bool { return s.Key == "container:"+f.env+"/orphan" }) {
		t.Fatalf("orphan not removed: %v", byKey(p))
	}

	// Export: CSV with formula-safe cells, audited.
	res := f.raw(f.admin, "GET", "/api/inventory/export?format=csv")
	if !strings.HasPrefix(res, "id,key,kind,name") || !strings.Contains(res, webKey) {
		t.Fatalf("csv %.300s", res)
	}
	var audit []struct{ Action string }
	f.decode(f.call(f.admin, "GET", "/api/audit?action=inventory.export", nil, 200), &audit)
	if len(audit) == 0 {
		t.Fatal("export not audited")
	}

	// Graph: focus with depth, and grouped overview.
	var g inventory.Graph
	f.decode(f.call(f.admin, "GET", "/api/inventory/graph?focus="+url.QueryEscape(webKey)+"&depth=1", nil, 200), &g)
	if g.Focus != web || len(g.Nodes) < 4 || len(g.Edges) < 3 {
		t.Fatalf("focus graph %d nodes %d edges", len(g.Nodes), len(g.Edges))
	}
	f.decode(f.call(f.admin, "GET", "/api/inventory/graph?grouped=1&groupBy=kind", nil, 200), &g)
	if !g.Grouped || len(g.Groups) == 0 {
		t.Fatalf("grouped %+v", g.Groups)
	}

	// Hardware import: dry run, then create, then update by asset tag.
	csv := "name,kind,manufacturer,model,serial,assetTag,warrantyEnd,site\nCore switch,hardware,Ubiquiti,USW-24,F09F1,SW-1,2027-06-30,ams1\n"
	var imported inventory.ImportResult
	f.decode(f.call(f.admin, "POST", "/api/inventory/import", map[string]any{"csv": csv, "dryRun": true}, 200), &imported)
	if imported.Created != 1 || !imported.DryRun {
		t.Fatalf("dry run %+v", imported)
	}
	f.decode(f.call(f.admin, "POST", "/api/inventory/import", map[string]any{"csv": csv}, 200), &imported)
	f.decode(f.call(f.admin, "POST", "/api/inventory/import", map[string]any{"csv": strings.Replace(csv, "2027-06-30", "2028-06-30", 1)}, 200), &imported)
	if imported.Updated != 1 || imported.Created != 0 {
		t.Fatalf("re-import %+v", imported)
	}
	if p := list(f.admin, "&kind=hardware&warrantyBefore=2029-01-01"); p.Total != 1 {
		t.Fatalf("hardware %+v", p.Items)
	}
	f.call(f.admin, "POST", "/api/inventory/import", map[string]any{"csv": "name,secret\nx,y\n"}, 400)
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func registryID(t *testing.T, f *infraFixture) string {
	t.Helper()
	var list []struct{ ID string }
	f.decode(f.call(f.admin, "GET", "/api/registries", nil, 200), &list)
	if len(list) == 0 {
		t.Fatal("no registry")
	}
	return list[0].ID
}

func assetID(t *testing.T, f *infraFixture, key string) string {
	t.Helper()
	var a struct{ ID string }
	f.decode(f.call(f.admin, "GET", "/api/inventory/assets/"+esc(key), nil, 200), &a)
	return a.ID
}

// raw returns a GET's body as text.
func (f *infraFixture) raw(c *http.Client, method, path string) string {
	f.t.Helper()
	return string(f.call(c, method, path, nil, 200))
}

var _ = json.Marshal

func esc(key string) string { return url.PathEscape(key) }
