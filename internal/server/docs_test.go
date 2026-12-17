package server

import "testing"

// TestDocsWiring checks the Docs workspace through the whole server: its
// routes are mounted for signed-in people, the module's own rights apply
// on top of the role check (a restricted space is invisible to others, a
// viewer may not create spaces by default), and a save made from an old
// revision is refused with the current page instead of overwriting it.
func TestDocsWiring(t *testing.T) {
	f := newIncidentFixture(t)
	var settings struct {
		CanCreateSpaces bool `json:"canCreateSpaces"`
	}
	f.decode(f.call(f.viewer, "GET", "/api/docs/settings", nil, 200), &settings)
	if settings.CanCreateSpaces {
		t.Fatal("viewers may create spaces by default")
	}
	f.call(f.viewer, "POST", "/api/docs/spaces", map[string]any{"name": "Viewer Space"}, 403)

	var space struct {
		ID         string `json:"id"`
		Key        string `json:"key"`
		Visibility string `json:"visibility"`
	}
	f.decode(f.call(f.operator, "POST", "/api/docs/spaces", map[string]any{"name": "Platform Notes"}, 201), &space)
	if space.Key != "platform-notes" || space.Visibility != "restricted" {
		t.Fatalf("space = %+v", space)
	}
	// Restricted: the viewer cannot see it, an administrator can.
	f.call(f.viewer, "GET", "/api/docs/spaces/"+space.Key, nil, 404)
	f.call(f.admin, "GET", "/api/docs/spaces/"+space.Key, nil, 200)

	var page struct {
		ID       string `json:"id"`
		Revision int    `json:"revision"`
	}
	f.decode(f.call(f.operator, "POST", "/api/docs/pages", map[string]any{"spaceId": space.ID, "title": "Backups", "body": "first"}, 201), &page)
	f.call(f.operator, "PUT", "/api/docs/pages/"+page.ID, map[string]any{"title": "Backups", "body": "second", "baseRevision": page.Revision}, 200)
	var conflict struct {
		Code    string `json:"code"`
		Current struct {
			Body string `json:"body"`
		} `json:"current"`
	}
	f.decode(f.call(f.admin, "PUT", "/api/docs/pages/"+page.ID, map[string]any{"title": "Backups", "body": "stale", "baseRevision": page.Revision}, 409), &conflict)
	if conflict.Code != "conflict" || conflict.Current.Body != "second" {
		t.Fatalf("conflict = %+v", conflict)
	}
	f.call(f.viewer, "GET", "/api/docs/pages/"+page.ID, nil, 404)
	f.call(f.viewer, "GET", "/api/docs/search?q=second", nil, 200)
}
