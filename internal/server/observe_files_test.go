package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestObserveShareFileSource covers O17's connected-folder location: a CSV
// data source reads its file from a share through the grants of the
// account that added it (none: refused; Read: works), the read is
// recorded in the share's Activity, and a path outside the share is
// refused.
func TestObserveShareFileSource(t *testing.T) {
	f := newFileChannelFixture(t)
	dir := filepath.Join(f.root, "srv", "reports")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "load.csv"), []byte("host,load\nweb-1,0.5\nweb-2,1.5\n"), 0o644)
	os.WriteFile(filepath.Join(f.root, "srv", "secret.csv"), []byte("a\n1\n"), 0o644)
	var share struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Reports", "slug": "reports", "source": "folder", "environmentId": f.server, "path": "/srv/reports", "protocols": []string{"web"}}, 201), &share)
	var ds struct{ UID string }
	json.Unmarshal(f.call("POST", "/api/observe/datasources", map[string]any{"kind": "csv", "name": "Load Report",
		"settings": map[string]any{"location": "share", "share": "reports", "path": "/load.csv", "cacheSeconds": 0}}, 201), &ds)
	type health struct {
		OK    *bool
		Error string
	}
	var h health
	json.Unmarshal(f.call("POST", "/api/observe/datasources/"+ds.UID+"/test", nil, 200), &h)
	if h.OK == nil || *h.OK {
		t.Fatalf("read without a grant: %+v", h)
	}
	var me struct{ ID string }
	json.Unmarshal(f.call("GET", "/api/me", nil, 200), &me)
	if me.ID == "" {
		t.Fatal("no user ID")
	}
	f.call("POST", "/api/file-shares/"+share.ID+"/grants", map[string]any{"principal": "user", "userId": me.ID, "level": "read"}, 201)
	json.Unmarshal(f.call("POST", "/api/observe/datasources/"+ds.UID+"/test", nil, 200), &h)
	if h.OK == nil || !*h.OK {
		t.Fatalf("read with a grant: %+v", h)
	}
	var cols []string
	json.Unmarshal(f.call("GET", "/api/observe/datasources/"+ds.UID+"/metadata?what=columns", nil, 200), &cols)
	if strings.Join(cols, ",") != "host,load" {
		t.Fatalf("columns %v", cols)
	}
	activity := string(f.call("GET", "/api/file-shares/"+share.ID+"/activity", nil, 200))
	if !strings.Contains(activity, "/load.csv") || !strings.Contains(activity, "observe:") {
		t.Fatalf("the read is not in Activity: %.400s", activity)
	}
	// A path that leaves the share is refused.
	var bad struct{ UID string }
	json.Unmarshal(f.call("POST", "/api/observe/datasources", map[string]any{"kind": "csv", "name": "Escape",
		"settings": map[string]any{"location": "share", "share": "reports", "path": "/../secret.csv"}}, 201), &bad)
	json.Unmarshal(f.call("POST", "/api/observe/datasources/"+bad.UID+"/test", nil, 200), &h)
	if h.OK == nil || *h.OK {
		t.Fatalf("a path outside the share was read: %+v", h)
	}
}
