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

	"wemanageit/internal/backup"
	"wemanageit/internal/platform"
)

// TestSnapshotCoversSchema: snapshots (before every update, and on request)
// take Core's whole schema, so it holds nothing they refuse: no function,
// trigger, type, view or generated column of a module's own, other than
// the ones Core installs again on every start (internal/backup). A module
// that adds one fails here, by name, instead of in a longer test or on an
// installation's next update.
func TestSnapshotCoversSchema(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, "", "snapschema", 83)
	conn, err := core.db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err = backup.Dump(ctx, conn.Conn(), io.Discard, "test"); err != nil {
		t.Fatalf("snapshots refuse Core's schema: %v", err)
	}
}

// TestDocsSnapshotRestore takes a snapshot with Docs pages in it, restores
// it into an empty database, starts Core there and finds the pages by
// their words and tags, as before.
func TestDocsSnapshotRestore(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, "", "docssnap", 84)
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	core.call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	space := idOf(core.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Runbooks"}, 201))
	var page struct {
		ID       string `json:"id"`
		Revision int    `json:"revision"`
	}
	json.Unmarshal(core.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": space, "title": "Restore Drill", "body": "first draft"}, 201), &page)
	core.call(root, "PUT", "/api/docs/pages/"+page.ID, map[string]any{"title": "Restore Drill", "body": "the zebra crossing", "baseRevision": page.Revision}, 200)
	core.call(root, "PUT", "/api/docs/pages/"+page.ID+"/properties", map[string]any{"tags": []string{"quarterly"}}, 200)
	found := func(call func(*http.Client, string, string, any, int, ...string) []byte, c *http.Client, query string) bool {
		var res []struct {
			PageID string `json:"pageId"`
		}
		json.Unmarshal(call(c, "GET", "/api/docs/search?"+query, nil, 200), &res)
		return len(res) == 1 && res[0].PageID == page.ID
	}
	if !found(core.call, root, "q=zebra") || !found(core.call, root, "tags=quarterly") || found(core.call, root, "q=draft") {
		t.Fatal("search before the snapshot")
	}

	var snapshot bytes.Buffer
	conn, err := core.db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = backup.Dump(ctx, conn.Conn(), &snapshot, "test"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	conn.Release()

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "docsrestore_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	restoreConn, err := db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = backup.Restore(ctx, restoreConn.Conn(), &snapshot); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restoreConn.Release()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{84}, 32))
	app, err := NewWithOptions(db, vault, "", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatalf("Core on the restored database: %v", err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	call := func(c *http.Client, method, p string, body any, want int, _ ...string) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	jar2, _ := cookiejar.New(nil)
	again := &http.Client{Jar: jar2}
	call(again, "POST", "/api/auth/login", map[string]string{"username": "root", "password": "root-password"}, 200)
	if !found(call, again, "q=zebra") || !found(call, again, "tags=quarterly") || found(call, again, "q=draft") {
		t.Fatal("search after the restore")
	}
	// A page changed on the restored Core is indexed again, and its schema
	// can be snapshotted again.
	json.Unmarshal(call(again, "GET", "/api/docs/pages/"+page.ID, nil, 200), &page)
	call(again, "PUT", "/api/docs/pages/"+page.ID, map[string]any{"title": "Restore Drill", "body": "the giraffe crossing", "baseRevision": page.Revision}, 200)
	if !found(call, again, "q=giraffe") || found(call, again, "q=zebra") {
		t.Fatal("search after an edit on the restored Core")
	}
	conn2, err := db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.Release()
	if _, err = backup.Dump(ctx, conn2.Conn(), io.Discard, "test"); err != nil {
		t.Fatalf("snapshot of the restored Core: %v", err)
	}
}
