package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
)

type pangolinProfile struct {
	API, Routes, Edition, EditionBasis string
	Capabilities                       []struct{ Name, State, Detail string }
}

func (p pangolinProfile) state(name string) string {
	for _, c := range p.Capabilities {
		if c.Name == name {
			return c.State + ": " + c.Detail
		}
	}
	return "missing"
}

// newPangolinConnection adds a connection to a stand-in with a key and
// returns its ID.
func newPangolinConnection(f *backupFixture, p *pangolintest.Server, name, key string, extra map[string]any) string {
	p.Contract(f.t)
	body := map[string]any{"name": name, "url": p.API(), "orgId": "acme", "apiKey": key, "caPem": p.CA(), "dashboardUrl": "https://pangolin.example.com"}
	for k, v := range extra {
		body[k] = v
	}
	return idFrom(f.call("POST", "/api/pangolin/connections", body, 200))
}

// TestPangolinAdapter discovers which routes, edition and permissions a
// connection has, retries reads that fail transiently, explains refused
// operations, and undoes partial operations from their journal.
func TestPangolinAdapter(t *testing.T) {
	f := newBackupFixture(t)
	p := pangolintest.New()
	defer p.Close()
	p.SeedDemo()
	p.Keys["reader"] = pangolintest.Key{Org: "acme", Actions: map[string]bool{"getOrg": true, "listSites": true, "listResources": true, "listTargets": true}}

	id := newPangolinConnection(f, p, "Edge", "org-key", nil)
	discover := func(conn string) pangolinProfile {
		var prof pangolinProfile
		json.Unmarshal(f.call("POST", "/api/pangolin/connections/"+conn+"/capabilities", nil, 200), &prof)
		return prof
	}
	prof := discover(id)
	if prof.API != "v1" || prof.Routes != "public-resource" || prof.Edition != "Enterprise" {
		t.Fatalf("profile %+v", prof)
	}
	for _, name := range []string{"sites", "resources", "privateResources", "domains", "roles", "healthChecks", "actionLogs", "createSites"} {
		if !strings.HasPrefix(prof.state(name), "available") {
			t.Fatalf("%s: %s", name, prof.state(name))
		}
	}
	if !strings.HasPrefix(prof.state("publish"), "unchecked") {
		t.Fatalf("changes are not probed: %s", prof.state("publish"))
	}
	// Probing only reads; site defaults are generated, not saved.
	for _, req := range p.Requests {
		if !strings.HasPrefix(req, "GET ") {
			t.Fatalf("discovery changed something: %s", req)
		}
	}

	// Editions are told apart by what they serve.
	p.Unlicensed["logs"] = true
	if prof = discover(id); prof.Edition != "Community" || !strings.HasPrefix(prof.state("actionLogs"), "edition") {
		t.Fatalf("unlicensed %+v", prof)
	}
	p.Unlicensed["logs"] = false

	// A key limited to reading sites and resources.
	reader := newPangolinConnection(f, p, "Reader", "reader", nil)
	prof = discover(reader)
	if !strings.HasPrefix(prof.state("resources"), "available") || !strings.HasPrefix(prof.state("domains"), "denied") ||
		!strings.HasPrefix(prof.state("createSites"), "denied") || prof.Edition != "Unknown" {
		t.Fatalf("reader %+v", prof)
	}

	// Older releases with only /resource routes.
	p.Legacy = true
	if prof = discover(id); prof.Routes != "resource" || !strings.HasPrefix(prof.state("resources"), "available") {
		t.Fatalf("legacy %+v", prof)
	}
	p.Legacy = false
	// A server with neither is not a supported Integration API.
	other := idFrom(f.call("POST", "/api/pangolin/connections", map[string]any{"name": "Wrong", "url": p.Server.URL + "/elsewhere", "orgId": "acme", "apiKey": "org-key", "caPem": p.CA()}, 200))
	if body := string(f.call("POST", "/api/pangolin/connections/"+other+"/capabilities", nil, 502)); !strings.Contains(body, "neither /public-resources nor /resources") {
		t.Fatalf("unsupported %s", body)
	}

	// Reads are retried on 503 up to three times.
	p.Fail["/org/acme/sites"] = 2
	before := len(p.Requests)
	if prof = discover(id); !strings.HasPrefix(prof.state("sites"), "available") {
		t.Fatalf("retried %+v", prof)
	}
	tries := 0
	for _, req := range p.Requests[before:] {
		if req == "GET /org/acme/sites" {
			tries++
		}
	}
	if tries != 3 {
		t.Fatalf("sites read %d times", tries)
	}
	p.Fail["/org/acme/sites"] = 5
	if prof = discover(id); !strings.HasPrefix(prof.state("sites"), "failed") || !strings.Contains(prof.state("sites"), "503") {
		t.Fatalf("exhausted %+v", prof)
	}
	p.Fail["/org/acme/sites"] = 0

	// Refusals become actionable errors.
	var unsupported *pangolin.UnsupportedError
	err := pangolin.Explain("Publishing", &pangolin.APIError{Status: 403, Path: "/org/acme/public-resource", Message: "Key does not have permission perform this action"})
	if !errors.As(err, &unsupported) || !strings.Contains(err.Error(), "API Keys") {
		t.Fatalf("explained %v", err)
	}
	if err = pangolin.Explain("Streaming", &pangolin.APIError{Status: 403, Path: "/x", Message: "This feature requires an Enterprise license"}); !strings.Contains(err.Error(), "not part of this Pangolin edition") {
		t.Fatalf("edition %v", err)
	}

	// An operation that created a resource and target, then failed, is
	// undone from its journal.
	ctx := context.Background()
	m := f.app.Pangolin
	c, conn, err := m.Connect(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	c.Backoff = 10 * time.Millisecond
	op, err := m.Begin(ctx, conn.ID, "publish", "test", "backup-admin")
	if err != nil {
		t.Fatal(err)
	}
	var res struct{ ResourceID int }
	if err = c.Do(ctx, "PUT", "/org/acme/public-resource", map[string]any{"name": "Half", "mode": "http", "domainId": "dom-example", "subdomain": "half"}, &res); err != nil {
		t.Fatal(err)
	}
	op.Record(ctx, pangolin.Step{Action: "create", Object: "resource", ID: itoa(res.ResourceID), Undo: "/public-resource/" + itoa(res.ResourceID)})
	var target struct{ TargetID int }
	if err = c.Do(ctx, "PUT", "/public-resource/"+itoa(res.ResourceID)+"/target", map[string]any{"siteId": 1, "ip": "half", "port": 80, "method": "http"}, &target); err != nil {
		t.Fatal(err)
	}
	op.Record(ctx, pangolin.Step{Action: "create", Object: "target", ID: itoa(target.TargetID), Undo: "/target/" + itoa(target.TargetID)})
	op.Finish(ctx, errors.New("setting access failed"))
	var ops []pangolin.Operation
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+id+"/operations", nil, 200), &ops)
	if len(ops) != 1 || ops[0].State != "failed" || len(ops[0].Steps) != 2 {
		t.Fatalf("operations %+v", ops)
	}
	var undone pangolin.Operation
	json.Unmarshal(f.call("POST", "/api/pangolin/operations/"+op.ID+"/undo", nil, 200), &undone)
	if undone.State != "undone" || !undone.Steps[0].Undone || !undone.Steps[1].Undone {
		t.Fatalf("undone %+v", undone)
	}
	p.Lock()
	left := len(p.Resources)
	p.Unlock()
	if left != 2 {
		t.Fatalf("%d resources after undo", left)
	}
	f.call("POST", "/api/pangolin/operations/"+op.ID+"/undo", nil, 409)

	// An operation a stopped Core left running is marked interrupted and
	// can be undone; objects already gone count as removed.
	op, _ = m.Begin(ctx, conn.ID, "publish", "test", "backup-admin")
	op.Record(ctx, pangolin.Step{Action: "create", Object: "target", ID: "999", Undo: "/target/999"})
	if err = m.Interrupted(ctx); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(f.call("POST", "/api/pangolin/operations/"+op.ID+"/undo", nil, 200), &undone)
	if undone.State != "undone" {
		t.Fatalf("interrupted %+v", undone)
	}
}
