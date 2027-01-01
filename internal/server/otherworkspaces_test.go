package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// TestOtherWorkspaces: incidents, issues, spaces and Runbooks list in the
// workspaces they have a stored link to, and in no other.
func TestOtherWorkspaces(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Audit.DB
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	server, monitor := platform.ID(), platform.ID()
	for id, kind := range map[string]string{server: "hardware", monitor: "external"} {
		exec(`INSERT INTO inventory_assets(id,key,kind,source,name,fingerprint) VALUES($1,$2,$3,'manual',$3,'')`, id, "test:"+id, kind)
	}
	var backupAlert string
	if err := db.QueryRow(f.ctx, `INSERT INTO alerts(key,type,level,title,message,started_at) VALUES('late-backup','backup_run','warning','Backup failed','x',now()) RETURNING id::text`).Scan(&backupAlert); err != nil {
		t.Fatal(err)
	}

	// Incidents: where it was declared, what it names, its alerts, findings.
	type incident struct {
		ID         string   `json:"id"`
		Title      string   `json:"title"`
		Workspaces []string `json:"workspaces"`
	}
	open := func(title string, more map[string]any) incident {
		t.Helper()
		body := map[string]any{"title": title, "severity": 3}
		for k, v := range more {
			body[k] = v
		}
		var i incident
		f.decode(f.call(f.admin, "POST", "/api/incidents", body, 201), &i)
		return i
	}
	open("Nowhere", nil)
	open("Declared in Status", map[string]any{"workspace": "status"})
	open("A rack failed", map[string]any{"assetIds": []string{server}, "workspace": "observe"})
	alerted := open("Backups fail", nil)
	exec(`INSERT INTO incident_signals(incident_id,alert_id,how) VALUES($1,$2,'manual')`, alerted.ID, backupAlert)
	found := open("A finding", nil)
	exec(`UPDATE incidents SET source='vulnerability' WHERE id=$1`, found.ID)
	f.call(f.admin, "POST", "/api/incidents", map[string]any{"title": "x", "severity": 3, "workspace": "nowhere"}, 400)
	f.call(f.admin, "GET", "/api/incidents?workspace=nowhere", nil, 400)
	incidents := func(ws string) map[string][]string {
		t.Helper()
		var p struct {
			Items []incident `json:"items"`
		}
		f.decode(f.call(f.admin, "GET", "/api/incidents?workspace="+ws, nil, 200), &p)
		out := map[string][]string{}
		for _, i := range p.Items {
			out[i.Title] = i.Workspaces
		}
		return out
	}
	all := incidents("")
	if want := map[string][]string{"Nowhere": {}, "Declared in Status": {"status"}, "A rack failed": {"infrastructure", "observe"}, "Backups fail": {"backup-recovery"}, "A finding": {"security-access"}}; len(all) != len(want) {
		t.Fatalf("all incidents %v", all)
	} else {
		for title, ws := range want {
			got := slices.Clone(all[title])
			slices.Sort(got)
			if !slices.Equal(got, ws) {
				t.Errorf("%s is in %v, want %v", title, got, ws)
			}
			// What a row says and what the filter finds agree.
			for _, id := range []string{"infrastructure", "observe", "status", "backup-recovery", "security-access"} {
				if _, listed := incidents(id)[title]; listed != slices.Contains(ws, id) {
					t.Errorf("%s listed in %s: %v", title, id, listed)
				}
			}
		}
	}

	// Issues: their project, where they were created, and their links.
	type project struct {
		ID           string   `json:"id"`
		Key          string   `json:"key"`
		IssueTypeIDs []string `json:"issueTypeIds"`
		Workspaces   []string `json:"workspaces"`
	}
	var ops, other project
	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "BAD", "name": "Bad", "template": "software", "workspaces": []string{"nowhere"}}, 400)
	f.decode(f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "OPS", "name": "Ops", "template": "software", "workspaces": []string{"infrastructure", "infrastructure"}}, 201), &ops)
	f.decode(f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "OTH", "name": "Other", "template": "software"}, 201), &other)
	if !slices.Equal(ops.Workspaces, []string{"infrastructure"}) || other.Workspaces == nil || len(other.Workspaces) != 0 {
		t.Fatalf("projects %+v %+v", ops, other)
	}
	var types []struct{ ID, Name string }
	f.decode(f.call(f.admin, "GET", "/api/work/issue-types", nil, 200), &types)
	create := func(p project, summary, ws string) string {
		t.Helper()
		typeID := ""
		for _, x := range types {
			if x.Name == "Task" && slices.Contains(p.IssueTypeIDs, x.ID) {
				typeID = x.ID
			}
		}
		var i struct{ ID, Key string }
		f.decode(f.call(f.admin, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": typeID, "summary": summary, "workspace": ws}, 201), &i)
		return i.ID
	}
	create(ops, "Named by its project", "")
	create(other, "Made in Observe", "observe")
	create(other, "In none", "")
	asset, alert := create(other, "Linked to a rack", ""), create(other, "Linked to an alert", "")
	exec(`INSERT INTO work_refs(tenant_id,issue_id,kind,ref) VALUES(1,$1,'asset',$2),(1,$3,'alert',$4)`, asset, server, alert, backupAlert)
	issues := func(query string) string {
		t.Helper()
		var p struct {
			Items []struct{ Summary string } `json:"items"`
			Total int                        `json:"total"`
		}
		f.decode(f.call(f.admin, "GET", "/api/work/issues?"+query, nil, 200), &p)
		out := []string{}
		for _, i := range p.Items {
			out = append(out, i.Summary)
		}
		slices.Sort(out)
		return strings.Join(out, "|")
	}
	for query, want := range map[string]string{
		"workspace=infrastructure":             "Linked to a rack|Named by its project",
		"workspace=infrastructure&project=OTH": "Linked to a rack",
		"workspace=observe":                    "Made in Observe",
		"workspace=backup-recovery":            "Linked to an alert",
		"workspace=security-access":            "",
	} {
		if got := issues(query); got != want {
			t.Errorf("issues %s: %s, want %s", query, got, want)
		}
	}
	f.call(f.admin, "GET", "/api/work/issues?workspace=nowhere", nil, 400)

	// Spaces: the workspaces they name, kept by a save that leaves them out.
	type space struct {
		ID         string   `json:"id"`
		Key        string   `json:"key"`
		Name       string   `json:"name"`
		Visibility string   `json:"visibility"`
		Version    int      `json:"version"`
		Workspaces []string `json:"workspaces"`
	}
	var s space
	f.decode(f.call(f.admin, "POST", "/api/docs/spaces", map[string]any{"key": "net", "name": "Network", "visibility": "internal", "workspaces": []string{"infrastructure"}}, 201), &s)
	body := map[string]any{"key": s.Key, "name": "Networks", "visibility": s.Visibility, "version": s.Version}
	f.decode(f.call(f.admin, "PUT", "/api/docs/spaces/"+s.ID, body, 200), &s)
	if s.Name != "Networks" || !slices.Equal(s.Workspaces, []string{"infrastructure"}) {
		t.Fatalf("space kept %+v", s)
	}
	body["version"], body["workspaces"] = s.Version, []string{}
	f.decode(f.call(f.admin, "PUT", "/api/docs/spaces/"+s.ID, body, 200), &s)
	if s.Workspaces == nil || len(s.Workspaces) != 0 {
		t.Fatalf("space cleared %+v", s)
	}
	body["version"], body["workspaces"] = s.Version, []string{"nowhere"}
	f.call(f.admin, "PUT", "/api/docs/spaces/"+s.ID, body, 400)

	// Runbooks: written in a workspace, or linked to something of it.
	type runbook struct {
		ID         string   `json:"id"`
		Name       string   `json:"name"`
		Version    int      `json:"version"`
		Workspaces []string `json:"workspaces"`
	}
	book := func(name, area string) runbook {
		t.Helper()
		var b runbook
		f.decode(f.call(f.admin, "POST", "/api/runbooks", map[string]any{"workspaceId": workspaces.DefaultID, "name": name, "draft": map[string]any{"steps": []map[string]any{{"id": "look", "kind": "instruction", "title": "Look"}}}, "area": area}, 201), &b)
		return b
	}
	book("Plain", "")
	book("Written in Backup", "backup-recovery")
	linked := book("For alerts", "")
	link := func(want int, links ...string) {
		t.Helper()
		list := []map[string]any{}
		for _, l := range links {
			kind, ref, _ := strings.Cut(l, "=")
			list = append(list, map[string]any{"kind": kind, "ref": ref})
		}
		f.call(f.admin, "PUT", "/api/runbooks/"+linked.ID+"/links", map[string]any{"links": list}, want)
	}
	link(400, "workspace=nowhere")
	link(200, "alert-type=backup_run", "asset="+server)
	var books []runbook
	f.decode(f.call(f.admin, "GET", "/api/runbooks", nil, 200), &books)
	got := map[string]string{}
	for _, b := range books {
		slices.Sort(b.Workspaces)
		got[b.Name] = strings.Join(b.Workspaces, " ")
	}
	if want := map[string]string{"Plain": "", "Written in Backup": "backup-recovery", "For alerts": "backup-recovery incidents infrastructure"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Runbooks %v, want %v", got, want)
	}
}
