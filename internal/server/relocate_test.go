package server

import "testing"

// TestRelocatePermissions: moving a Stack takes what editing it takes, and
// only an administrator removes the directory it left.
func TestRelocatePermissions(t *testing.T) {
	f := newIncidentFixture(t)
	var s struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "shop", "definition": "",
		"configuration": map[string]any{"source": "host", "hostFiles": []string{"/opt/shop/compose.yaml"}, "workingDirectory": "/opt/shop"}}, 200), &s)
	path := "/api/stacks/" + s.ID + "/relocate"
	move, old := map[string]any{}, map[string]string{"path": "/opt/shop"}
	f.call(f.viewer, "POST", path+"/preview", nil, 403)
	f.call(f.viewer, "POST", path, move, 403)
	f.call(f.viewer, "DELETE", path+"/old-directory", old, 403)
	grant := func(kind, target, level string) {
		f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + f.ids["inc-viewer"], "kind": kind, "target": target, "level": level, "specific": []string{}}, 200)
	}
	// Running the Stack is not enough to move it.
	grant("stack", s.ID, "execute")
	f.call(f.viewer, "POST", path, move, 403)
	grant("stack", s.ID, "write")
	f.call(f.viewer, "POST", path, move, 202)
	// Nor is editing it enough to delete files on its Server.
	f.call(f.viewer, "DELETE", path+"/old-directory", old, 403)
	grant("server", f.env, "write")
	f.call(f.viewer, "DELETE", path+"/old-directory", old, 403)
	f.call(f.admin, "DELETE", path+"/old-directory", old, 409)
}
