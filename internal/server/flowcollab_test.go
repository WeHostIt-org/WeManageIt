package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// TestFlowCoediting covers a Flow's co-editing room: who may join, the
// relay of updates and presence to a late joiner, and the announcements of
// saves, restores and moves to the trash.
func TestFlowCoediting(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "flowcollab_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{21}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	admin := client()
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password-1", "setupToken": "setup"}, 200)
	people := map[string]*http.Client{}
	for _, name := range []string{"dana", "oscar", "vic"} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password-1", "role": "viewer"}, 201)
		people[name] = client()
		call(people[name], "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password-1"}, 200)
	}
	ws := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Patching"}, 200))
	for name, role := range map[string]string{"dana": "developer", "oscar": "operator", "vic": "viewer"} {
		call(admin, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	dana, oscar, vic := people["dana"], people["oscar"], people["vic"]

	graph := func(name string) map[string]any {
		return map[string]any{"nodes": []any{
			map[string]any{"id": "start", "name": "Start", "type": "trigger.manual", "position": []float64{0, 0}},
			map[string]any{"id": "a", "name": name, "type": "core.noop", "position": []float64{240, 0}},
		}, "edges": []any{map[string]any{"id": "e1", "source": "start", "sourceHandle": "main", "target": "a", "targetHandle": "main"}}}
	}
	flow := id(call(dana, "POST", "/api/flows", map[string]any{"workspaceId": ws, "name": "patch", "kind": "graph", "graph": graph("A")}, 200))

	dial := func(c *http.Client, path, protocol string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+path, &websocket.DialOptions{
			HTTPClient: c, HTTPHeader: http.Header{"Origin": {srv.URL}}, Subprotocols: []string{protocol}})
	}
	room := "/api/flows/" + flow + "/collaborate"
	// Only people who may edit the Flow join its room.
	for name, c := range map[string]*http.Client{"operator": oscar, "viewer": vic} {
		if _, res, err := dial(c, room, workspaces.CollabProtocol); err == nil || res == nil || res.StatusCode != 403 {
			t.Fatalf("a workspace %s cannot co-edit: %v", name, err)
		}
	}
	if _, res, err := dial(admin, "/api/flows/"+platform.ID()+"/collaborate", workspaces.CollabProtocol); err == nil || res == nil || res.StatusCode != 404 {
		t.Fatalf("a missing Flow has no room: %v", err)
	}
	if _, res, err := dial(dana, room, "other"); err == nil || res == nil || res.StatusCode != 400 {
		t.Fatalf("the subprotocol is required: %v", err)
	}

	type frame struct {
		text   map[string]any
		binary []byte
	}
	next := func(c *websocket.Conn) frame {
		t.Helper()
		rctx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		kind, data, err := c.Read(rctx)
		if err != nil {
			t.Fatal(err)
		}
		if kind == websocket.MessageText {
			var m map[string]any
			json.Unmarshal(data, &m)
			return frame{text: m}
		}
		return frame{binary: data}
	}
	expect := func(c *websocket.Conn, kind string) frame {
		t.Helper()
		for {
			f := next(c)
			if f.text != nil && f.text["type"] == kind {
				return f
			}
		}
	}
	first, _, err := dial(dana, room, workspaces.CollabProtocol)
	if err != nil {
		t.Fatal(err)
	}
	defer first.CloseNow()
	if hello := expect(first, "hello"); hello.text["seed"] != true || hello.text["you"].(map[string]any)["name"] != "dana" {
		t.Fatalf("the first editor seeds the saved Flow: %+v", hello.text)
	}
	expect(first, "synced")
	first.Write(ctx, websocket.MessageBinary, []byte{0, 1, 2})
	first.Write(ctx, websocket.MessageBinary, []byte{1, 7})
	second, _, err := dial(admin, room, workspaces.CollabProtocol)
	if err != nil {
		t.Fatal(err)
	}
	defer second.CloseNow()
	if hello := expect(second, "hello"); hello.text["seed"] != false || len(hello.text["peers"].([]any)) != 1 {
		t.Fatalf("a late joiner does not seed: %+v", hello.text)
	}
	if f := next(second); !bytes.Equal(f.binary, []byte{0, 1, 2}) {
		t.Fatalf("a late joiner gets the room's updates: %+v", f)
	}
	if f := next(second); !bytes.Equal(f.binary, []byte{1, 7}) {
		t.Fatalf("and the presence of the others: %+v", f)
	}
	expect(second, "synced")
	expect(first, "join")
	second.Write(ctx, websocket.MessageBinary, []byte{0, 3})
	if f := next(first); !bytes.Equal(f.binary, []byte{0, 3}) {
		t.Fatalf("updates relay: %+v", f)
	}
	// Each Flow has its own room.
	other := id(call(dana, "POST", "/api/flows", map[string]any{"workspaceId": ws, "name": "other", "kind": "graph", "graph": graph("B")}, 200))
	third, _, err := dial(dana, "/api/flows/"+other+"/collaborate", workspaces.CollabProtocol)
	if err != nil {
		t.Fatal(err)
	}
	if hello := expect(third, "hello"); hello.text["seed"] != true {
		t.Fatalf("another Flow has its own room: %+v", hello.text)
	}
	third.Close(websocket.StatusNormalClosure, "")

	// Saving, restoring and deleting are announced to the room.
	call(dana, "PUT", "/api/flows/"+flow, map[string]any{"name": "patch", "kind": "graph", "graph": graph("A2"), "version": 1}, 200)
	for _, c := range []*websocket.Conn{first, second} {
		if saved := expect(c, "saved"); saved.text["version"] != float64(2) || saved.text["by"] != "dana" {
			t.Fatalf("saved %+v", saved.text)
		}
	}
	call(admin, "POST", "/api/flows/"+flow+"/versions/1/restore", map[string]int{"version": 2}, 200)
	if saved := expect(first, "saved"); saved.text["version"] != float64(3) || saved.text["by"] != "root" {
		t.Fatalf("a restore is a save: %+v", saved.text)
	}
	first.Close(websocket.StatusNormalClosure, "")
	expect(second, "leave")
	call(dana, "DELETE", "/api/flows/"+flow, map[string]int{"version": 3}, 200)
	if deleted := expect(second, "deleted"); deleted.text["by"] != "dana" {
		t.Fatalf("deleted %+v", deleted.text)
	}
}
