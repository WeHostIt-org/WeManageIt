package firewall

import (
	"context"
	"testing"
)

// TestRightsNeedServerAccess: the auth gateway lets a right's holder
// through without the Server's own resource check, so the routes check it.
// A holder of the collection or exposure right who may only read a Server
// cannot change what is collected there or its expected ports, and a
// person who may not read it cannot see either.
func TestRightsNeedServerAccess(t *testing.T) {
	f := newFixture(t)
	f.m.HasRight = func(context.Context, string, string) bool { return true }
	f.m.CanWrite = func(context.Context, string, string) bool { return false }
	collect := "/api/environments/" + f.env + "/firewall/collect"
	expected := "/api/environments/" + f.env + "/firewall/expected"
	if code, body := f.call("operator", "PUT", collect, Collect{ProxyLog: false}); code != 403 {
		t.Fatalf("collect without write access: %d %s", code, body)
	}
	if code, body := f.call("operator", "PUT", expected, map[string]any{"version": 0}); code != 403 {
		t.Fatalf("expected ports without write access: %d %s", code, body)
	}
	var audits int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('firewall.collect','firewall.exposure.expected')`).Scan(&audits)
	if audits != 0 {
		t.Fatalf("a refused change was saved: %d audits", audits)
	}
	// With write access the same person may.
	f.m.CanWrite = func(_ context.Context, _, env string) bool { return env == f.env }
	if code, body := f.call("operator", "PUT", collect, Collect{ProxyLog: false}); code != 200 {
		t.Fatalf("collect with write access: %d %s", code, body)
	}
	// Reads are filtered to readable Servers.
	f.m.CanRead = func(context.Context, string, string, string) bool { return false }
	if code, _ := f.call("viewer", "GET", collect, nil); code != 404 {
		t.Fatalf("collect of an unreadable Server: %d", code)
	}
	if code, _ := f.call("viewer", "GET", expected, nil); code != 404 {
		t.Fatalf("expected ports of an unreadable Server: %d", code)
	}
	if code, _ := f.call("operator", "PUT", collect, Collect{ProxyLog: true, Version: 1}); code != 404 {
		t.Fatalf("collect change on an unreadable Server: %d", code)
	}
}
