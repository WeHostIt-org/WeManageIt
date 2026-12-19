package proxmox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

var testUser = platform.User{Username: "tester", Role: "admin"}

// Regression tests for the PX1 security review.

func TestBearerAcceptsAnyCaseAndSpaces(t *testing.T) {
	for _, c := range []struct {
		header, want string
		ok           bool
	}{
		{"Bearer abc", "abc", true},
		{"bearer abc", "abc", true},
		{"BEARER   abc  ", "abc", true},
		{"  Bearer abc", "abc", true},
		{"Basic abc", "", false},
		{"Bearer", "", false},
		{"Bearer   ", "", false},
		{"", "", false},
	} {
		got, ok := bearer(c.header)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: %q %v, want %q %v", c.header, got, ok, c.want, c.ok)
		}
	}
}

func TestConfirmTextNamesDatastoreNamespaceAndConsoleCall(t *testing.T) {
	for _, c := range []struct {
		name string
		args pbsArgs
		want string
	}{
		{"forgetSnapshot", pbsArgs{"snapshot": "vm/100/x", "store": "store1"}, "vm/100/x in store1"},
		{"forgetSnapshot", pbsArgs{"snapshot": "vm/100/x", "store": "store1", "ns": "/a/b/"}, "vm/100/x in store1/a/b"},
		{"forgetGroup", pbsArgs{"group": "vm/100", "store": "store1"}, "vm/100 in store1"},
		{"pruneDatastore", pbsArgs{"store": "store1", "dryRun": false}, "store1"},
		{"pruneDatastore", pbsArgs{"store": "store1", "ns": "team", "dryRun": false}, "store1/team"},
		{"deleteNamespace", pbsArgs{"store": "store1", "ns": "team"}, "store1/team"},
		{"deleteJob", pbsArgs{"id": "v-1"}, "v-1"},
		{"apiConsole", pbsArgs{"method": "delete", "path": "/api2/json/admin/gc"}, "DELETE /admin/gc"},
		{"apiConsole", pbsArgs{"method": "GET", "path": "/version"}, ""},
		{"apiConsole", pbsArgs{"path": "/version"}, ""},
		{"startGc", pbsArgs{"store": "store1"}, ""},
	} {
		if got := pbsConfirmText(c.name, pbsHandlers[c.name], c.args); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.name, c.args, got, c.want)
		}
	}
}

func TestConsoleChangesNeedTypedConfirmation(t *testing.T) {
	m := &Module{}
	h := pbsHandlers["apiConsole"]
	_, err := m.RunPBS(context.Background(), nil, nil, testUser, "00000000-0000-0000-0000-000000000000", "apiConsole", h,
		pbsArgs{"method": "POST", "path": "/admin/gc/store1"}, "")
	if err == nil || err.Error() != "Type POST /admin/gc/store1 to confirm" {
		t.Fatalf("a console change without its confirmation: %v", err)
	}
	_, err = m.RunPBS(context.Background(), nil, nil, testUser, "00000000-0000-0000-0000-000000000000", "apiConsole", h,
		pbsArgs{"method": "POST", "path": "/admin/gc/store1"}, "POST /admin/gc")
	if err == nil || err.Error() != "Type POST /admin/gc/store1 to confirm" {
		t.Fatalf("a console change with the wrong confirmation: %v", err)
	}
}

func TestConsoleRefusesWeManageItsOwnTokenAndUser(t *testing.T) {
	c := &pbsClient{tokenID: "wemanageit@pbs!ops"}
	for _, a := range []pbsArgs{
		{"method": "DELETE", "path": "/access/users/wemanageit@pbs/token/ops"},
		{"method": "PUT", "path": "/access/users/wemanageit%40pbs"},
		{"method": "PUT", "path": "/access/users/WeManageIt@pbs"},
		{"method": "PUT", "path": "/access/acl", "params": `{"auth-id":"wemanageit@pbs!ops","path":"/","role":"NoAccess"}`},
		{"method": "PUT", "path": "/access/acl", "params": `{"auth-id":"wemanageit@pbs","path":"/","role":"NoAccess","delete":true}`},
	} {
		if err := consoleGuard(c, a); err == nil {
			t.Errorf("%v: allowed", a)
		}
	}
	for _, a := range []pbsArgs{
		{"method": "POST", "path": "/admin/datastore/store1/gc"},
		{"method": "PUT", "path": "/access/acl", "params": `{"auth-id":"backup@pbs","path":"/","role":"Audit"}`},
	} {
		if err := consoleGuard(c, a); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
}

func TestPruneDryRunsAreReads(t *testing.T) {
	for _, name := range []string{"pruneGroup", "pruneDatastore"} {
		if pbsWrites(name, pbsArgs{"store": "s"}) || pbsWrites(name, pbsArgs{"store": "s", "dryRun": true}) {
			t.Errorf("%s: a dry run counts as a change", name)
		}
		if !pbsWrites(name, pbsArgs{"store": "s", "dryRun": false}) {
			t.Errorf("%s: a prune is not a change", name)
		}
	}
	if pbsWrites("apiConsole", pbsArgs{"path": "/version"}) || !pbsWrites("apiConsole", pbsArgs{"method": "post", "path": "/x"}) {
		t.Error("the console's GET is a read and its POST a change")
	}
}

func TestAuditMasksNotificationTargetAddresses(t *testing.T) {
	a := pbsArgs{"name": "ops", "url": "https://hooks.example.org/T0/secret-path", "server": "smtp.example.org", "comment": "x"}
	got := auditInputs("createTarget", a)
	if got["url"] != "(set)" || got["server"] != "(set)" || got["name"] != "ops" {
		t.Fatalf("%v", got)
	}
	if auditInputs("createRemote", pbsArgs{"url": "https://pbs2.example.org:8007"})["url"] == "(set)" {
		t.Fatal("a remote's address is not a secret")
	}
}

func TestDownloadsAreLeavingCore(t *testing.T) {
	for _, name := range []string{"downloadFile", "downloadPath", "taskLogFile", "report"} {
		if !pbsLeaves[name] {
			t.Errorf("%s is not audited as leaving Core", name)
		}
	}
	if n := downloadSize(textDownload("a.txt", "hello")); n != 5 {
		t.Fatalf("text size %d", n)
	}
	if n := downloadSize(map[string]any{"file": map[string]any{"base64": "aGVsbG8gd29ybGQ="}}); n != 11 {
		t.Fatalf("base64 size %d", n)
	}
}

func TestOneTransportPerServer(t *testing.T) {
	a := sharedTransport("pbs:t1", "https://a.example.org", "", "x")
	if b := sharedTransport("pbs:t1", "https://a.example.org", "", "x"); a != b {
		t.Fatal("a second client made a second transport")
	}
	c := sharedTransport("pbs:t1", "https://b.example.org", "", "x")
	if c == a {
		t.Fatal("a new address kept the old transport")
	}
	n := transportCount()
	forgetTransport("pbs:t1")
	if transportCount() != n-1 {
		t.Fatal("a removed server's transport stayed")
	}
}

// TestPollCursorWaitsForACompleteRead: a failed read keeps the cursor, and
// the task list is read past 500 a page.
func TestPollCursorWaitsForACompleteRead(t *testing.T) {
	fail := false
	pages := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": v}) }
		switch r.URL.Path {
		case "/api2/json/admin/verify":
			if fail {
				http.Error(w, "boom", 500)
				return
			}
			write([]any{})
		case "/api2/json" + pbsNode + "/tasks":
			pages++
			start, _ := strconv.Atoi(r.URL.Query().Get("start"))
			n := 500
			if start >= 500 {
				n = 3
			}
			list := []any{}
			for i := 0; i < n; i++ {
				list = append(list, map[string]any{"upid": fmt.Sprintf("UPID:%d", start+i), "status": "OK", "endtime": 1, "worker_id": "store1:vm/100"})
			}
			write(list)
		default:
			write([]any{})
		}
	}))
	defer srv.Close()
	c := &pbsClient{id: "t", base: srv.URL + "/api2/json", http: srv.Client(), allowChanges: false}
	now := time.Unix(10_000, 0)
	events, next, complete := pbsHealth(context.Background(), c, 5_000, now)
	if !complete || next != now.Unix()-60 {
		t.Fatalf("complete %v next %d", complete, next)
	}
	if pages != 2 {
		t.Fatalf("read %d pages of tasks, want 2", pages)
	}
	backups := 0
	for _, e := range events {
		if e.Type == "backupFailed" {
			backups++
		}
	}
	if backups != 503 {
		t.Fatalf("%d backup events, want 503", backups)
	}
	fail = true
	if _, _, complete := pbsHealth(context.Background(), c, 5_000, now); complete {
		t.Fatal("a failed read counted as complete")
	}
}

// TestCompatRouteRechecksKeyScopes: a key scoped to plugins only cannot run
// a backup server operation through the retired plugin's call route.
func TestCompatRouteRechecksKeyScopes(t *testing.T) {
	m := &Module{ScopeOf: func(method, path string) string {
		if method == "POST" && path == "/api/proxmox-pbs/{id}/call/{handler}" {
			return "proxmox-pbs:write"
		}
		return "other:write"
	}}
	r := httptest.NewRequest("POST", "/api/plugins/wemanageit.pbs/call/datastores", nil)
	ctx := platform.WithScopes(platform.WithUser(r.Context(), testUser), []string{"plugins:write"})
	w := httptest.NewRecorder()
	m.PBSCompat(w, r.WithContext(ctx), "x", "datastores", nil, "")
	if w.Code != 403 || !strings.Contains(w.Body.String(), "proxmox-pbs:write") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
