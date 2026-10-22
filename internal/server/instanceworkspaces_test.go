package server

import (
	"testing"
)

// TestInstanceWorkspaces lets super administrators see every workspace's
// settings, change them for many workspaces at once (retention, colour,
// members added, re-roled and removed), and set the defaults new
// workspaces start with; other administrators only read them.
func TestInstanceWorkspaces(t *testing.T) {
	f := newInfraFixture(t, "instancews", nil)
	db := f.app.Workspaces.DB
	type ws struct {
		ID, Name, Color string
		TrashDays       int
		Default         bool
		Members, Admins int
	}
	type instance struct {
		SuperAdmin bool
		Workspaces []ws
		Defaults   struct {
			Color     string
			TrashDays int
			Members   []struct{ UserID, Username, Role string }
			Version   int
		}
	}
	var in instance
	f.decode(f.call(f.admin, "GET", "/api/instance/workspaces", nil, 200), &in)
	if !in.SuperAdmin || len(in.Workspaces) != 1 || !in.Workspaces[0].Default || in.Defaults.TrashDays != 30 || in.Defaults.Version != 0 {
		t.Fatalf("initial %+v", in)
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		f.decode(b, &v)
		return v.ID
	}
	ops := id(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "ops"}, 200))
	web := id(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "web"}, 200))
	f.user("ws-dev", "operator")
	var dev, admin string
	db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='ws-dev'`).Scan(&dev)
	db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='infra-admin'`).Scan(&admin)

	f.call(f.admin, "PUT", "/api/instance/workspaces", map[string]any{"ids": []string{ops}}, 400)
	f.call(f.admin, "PUT", "/api/instance/workspaces", map[string]any{"ids": []string{ops}, "trashDays": 400}, 400)
	f.call(f.admin, "PUT", "/api/instance/workspaces", map[string]any{"ids": []string{ops}, "addMembers": []map[string]string{{"userId": admin, "role": "viewer"}}}, 400)
	f.call(f.admin, "PUT", "/api/instance/workspaces", map[string]any{"ids": []string{ops, "00000000-0000-4000-8000-0000000000ff"}, "trashDays": 60}, 404)
	var res struct {
		Changed  int
		Instance instance
	}
	f.decode(f.call(f.admin, "PUT", "/api/instance/workspaces", map[string]any{"ids": []string{ops, web, ops}, "trashDays": 60, "color": "green",
		"addMembers": []map[string]string{{"userId": dev, "role": "developer"}}}, 200), &res)
	if res.Changed != 2 {
		t.Fatalf("changed %d", res.Changed)
	}
	for _, w := range res.Instance.Workspaces {
		if w.Default {
			if w.TrashDays != 30 || w.Members != 0 {
				t.Fatalf("default workspace changed %+v", w)
			}
			continue
		}
		if w.TrashDays != 60 || w.Color != "green" || w.Members != 1 {
			t.Fatalf("not changed %+v", w)
		}
	}
	// Re-roling and removing in many workspaces; removed members leave
	// groups too.
	db.Exec(f.ctx, `INSERT INTO workspace_groups(id,workspace_id,name,members) VALUES(gen_random_uuid(),$1,'oncall',ARRAY[$2::uuid])`, ops, dev)
	f.call(f.admin, "PUT", "/api/instance/workspaces", map[string]any{"ids": []string{ops}, "addMembers": []map[string]string{{"userId": dev, "role": "admin"}}}, 200)
	var role string
	db.QueryRow(f.ctx, `SELECT role FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2`, ops, dev).Scan(&role)
	if role != "admin" {
		t.Fatalf("role %q", role)
	}
	f.decode(f.call(f.admin, "PUT", "/api/instance/workspaces", map[string]any{"ids": []string{ops, web}, "removeMembers": []string{dev}}, 200), &res)
	var left, grouped int
	db.QueryRow(f.ctx, `SELECT count(*) FROM workspace_members WHERE user_id::text=$1`, dev).Scan(&left)
	db.QueryRow(f.ctx, `SELECT count(*) FROM workspace_groups WHERE $1::uuid=ANY(members)`, dev).Scan(&grouped)
	if left != 0 || grouped != 0 {
		t.Fatalf("still a member of %d workspaces and %d groups", left, grouped)
	}

	// Defaults apply to new workspaces, unless the creator says otherwise.
	f.call(f.admin, "PUT", "/api/instance/workspace-defaults", map[string]any{"color": "nope", "trashDays": 14, "version": 0}, 400)
	f.decode(f.call(f.admin, "PUT", "/api/instance/workspace-defaults", map[string]any{"color": "violet", "trashDays": 14,
		"members": []map[string]string{{"userId": dev, "role": "viewer"}}, "version": 0}, 200), &in)
	if in.Defaults.Version != 1 || in.Defaults.Color != "violet" || len(in.Defaults.Members) != 1 || in.Defaults.Members[0].Username != "ws-dev" {
		t.Fatalf("defaults %+v", in.Defaults)
	}
	f.call(f.admin, "PUT", "/api/instance/workspace-defaults", map[string]any{"color": "", "trashDays": 30, "version": 0}, 409)
	fresh := id(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "fresh"}, 200))
	var color string
	var days, members int
	db.QueryRow(f.ctx, `SELECT color,trash_days,(SELECT count(*) FROM workspace_members WHERE workspace_id=w.id AND role='viewer') FROM workspaces w WHERE id::text=$1`, fresh).Scan(&color, &days, &members)
	if color != "violet" || days != 14 || members != 1 {
		t.Fatalf("new workspace %s %d %d", color, days, members)
	}
	explicit := id(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "explicit", "trashDays": 90, "color": "red"}, 200))
	db.QueryRow(f.ctx, `SELECT color,trash_days FROM workspaces WHERE id::text=$1`, explicit).Scan(&color, &days)
	if color != "red" || days != 90 {
		t.Fatalf("explicit %s %d", color, days)
	}

	// Other administrators read; viewers do not.
	plain := f.user("plain-viewer", "viewer")
	f.call(plain, "GET", "/api/instance/workspaces", nil, 403)
	other := f.user("plain-admin", "admin")
	f.decode(f.call(other, "GET", "/api/instance/workspaces", nil, 200), &in)
	if in.SuperAdmin {
		t.Fatal("a plain administrator is not a super administrator")
	}
	f.call(other, "PUT", "/api/instance/workspaces", map[string]any{"ids": []string{ops}, "trashDays": 7}, 403)
	f.call(other, "PUT", "/api/instance/workspace-defaults", map[string]any{"trashDays": 7, "version": 1}, 403)
	var audited int
	db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('instance.workspaces.change','instance.workspace_defaults')`).Scan(&audited)
	if audited != 6 {
		t.Fatalf("%d audit entries", audited)
	}
}
