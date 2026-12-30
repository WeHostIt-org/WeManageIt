package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/modules/runbooks"
	"wemanageit/internal/modules/uptime"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// planItems are the workspace items a recovery plan step may refer to:
// their table and their kind for workspace permissions.
var planItems = map[string]struct{ table, kind, module string }{
	"action":     {"actions", "action", "actions"},
	"procedure":  {"procedures", "procedure", "procedures"},
	"flow":       {"flows", "flow", "flows"},
	"runbook":    {"runbooks", "runbook", "runbooks"},
	"credential": {"connection_resources", "resource", "connresources"},
}

// wireRecoveryPlans connects recovery plans (RO2) to what their steps
// refer to, as the person asking with their own role, to Runbooks for
// importing and to Approvals for publishing, each only where the edition
// serves it (WeRecoverIt has no Actions, Runbooks, Credentials or
// Approvals, so its plans restore backups, check, wait and hold manual
// steps).
func wireRecoveryPlans(m *recovery.Module, db *pgxpool.Pool, ap *approvals.Module, has func(string) bool) {
	m.Items = func(ctx context.Context, u platform.User, kind, id string) (recovery.Item, bool) {
		t := int64(tenant.Of(ctx))
		var name string
		switch kind {
		case "backup-policy", "server":
			table := map[string]string{"backup-policy": "backup_policies", "server": "environments"}[kind]
			if err := db.QueryRow(ctx, `SELECT name FROM `+table+` WHERE id::text=$1 AND tenant_id=$2`, id, t).Scan(&name); err != nil {
				return recovery.Item{}, false
			}
			level := 0
			if m.Viewer != nil && m.Viewer(ctx, u).Protector(kind, id) {
				level = 2
			}
			return recovery.Item{Name: name, Level: level}, true
		}
		if kind == "uptime-monitor" {
			var typ string
			if !has("uptime") || m.Viewer == nil || db.QueryRow(ctx, `SELECT name,type FROM uptime_monitors WHERE id::text=$1 AND tenant_id=$2`, id, t).Scan(&name, &typ) != nil || !uptime.CanProbe(typ) {
				return recovery.Item{}, false
			}
			see, level := m.Viewer(ctx, u), 0
			switch {
			case see.Write != nil && see.Write(kind, id):
				level = 2
			case see.Protector(kind, id):
				level = 1
			}
			return recovery.Item{Name: name, Level: level}, true
		}
		if kind == "proxmox-cluster" {
			// Verifying a Proxmox backup is an administrator's, as Verify on
			// the Backups tab is.
			if !has("proxmox") || db.QueryRow(ctx, `SELECT name FROM proxmox_integrations WHERE id::text=$1 AND tenant_id=$2`, id, t).Scan(&name) != nil {
				return recovery.Item{}, false
			}
			level := 1
			if u.Role == "admin" {
				level = 2
			}
			return recovery.Item{Name: name, Level: level}, true
		}
		info, ok := planItems[kind]
		if !ok || !has(info.module) {
			return recovery.Item{}, false
		}
		published := 1
		sql := `SELECT name,1 FROM ` + info.table + ` WHERE id::text=$1 AND tenant_id=$2`
		if kind == "runbook" {
			sql = `SELECT name,published_version FROM runbooks WHERE id::text=$1 AND tenant_id=$2 AND deleted_at IS NULL`
		}
		if err := db.QueryRow(ctx, sql, id, t).Scan(&name, &published); err != nil {
			return recovery.Item{}, false
		}
		level, found := workspaces.ItemLevel(ctx, db, u, info.kind, id)
		if !found {
			return recovery.Item{}, false
		}
		return recovery.Item{Name: name, Level: min(level, 2), Unpublished: published == 0}, true
	}
	m.Catalog = func(ctx context.Context, u platform.User) (recovery.Catalog, error) {
		t := int64(tenant.Of(ctx))
		var c recovery.Catalog
		list := func(sql string, keep func(id string) bool) ([]recovery.CatalogEntry, error) {
			rows, err := db.Query(ctx, sql, t)
			if err != nil {
				return nil, err
			}
			all := []recovery.CatalogEntry{}
			for rows.Next() {
				var e recovery.CatalogEntry
				if err := rows.Scan(&e.ID, &e.Name); err != nil {
					rows.Close()
					return nil, err
				}
				all = append(all, e)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, err
			}
			out := []recovery.CatalogEntry{}
			for _, e := range all {
				if keep(e.ID) {
					out = append(out, e)
				}
			}
			return out, nil
		}
		see := recovery.Seer{Protector: func(string, string) bool { return u.Role == "admin" }}
		if m.Viewer != nil {
			see = m.Viewer(ctx, u)
		}
		item := func(kind string, need int) func(string) bool {
			return func(id string) bool {
				level, found := workspaces.ItemLevel(ctx, db, u, planItems[kind].kind, id)
				return found && level >= need
			}
		}
		var err error
		if c.Servers, err = list(`SELECT id::text,name FROM environments WHERE tenant_id=$1 ORDER BY lower(name) LIMIT 2000`,
			func(id string) bool { return see.Protector("server", id) }); err != nil {
			return c, err
		}
		if c.Policies, err = list(`SELECT id::text,name FROM backup_policies WHERE tenant_id=$1 ORDER BY lower(name) LIMIT 2000`,
			func(id string) bool { return see.Protector("backup-policy", id) }); err != nil {
			return c, err
		}
		c.StepTypes = []string{recovery.StepManual}
		for _, t := range []string{recovery.StepAction, recovery.StepProcedure, recovery.StepFlow, recovery.StepRunbook} {
			if has(planItems[t].module) {
				c.StepTypes = append(c.StepTypes, t)
			}
		}
		c.StepTypes = append(c.StepTypes, recovery.StepRestore, recovery.StepCheck, recovery.StepWait, recovery.StepVerify)
		c.Monitors = []recovery.CatalogEntry{}
		if has("uptime") {
			if c.Monitors, err = list(`SELECT id::text,name FROM uptime_monitors WHERE tenant_id=$1 AND type NOT IN ('push','group','manual') ORDER BY lower(name) LIMIT 2000`,
				func(id string) bool { return see.Protector("uptime-monitor", id) }); err != nil {
				return c, err
			}
		}
		// Database probes run in restore tests; a Proxmox backup
		// verification needs the Proxmox area and an administrator.
		c.Probes = append([]string{}, recovery.Probes[1:]...)
		c.ProxmoxClusters = []recovery.CatalogEntry{}
		if has("proxmox") {
			c.Probes = append([]string{recovery.ProbeProxmox}, c.Probes...)
			if u.Role == "admin" {
				if c.ProxmoxClusters, err = list(`SELECT id::text,name FROM proxmox_integrations WHERE tenant_id=$1 ORDER BY lower(name) LIMIT 500`, func(string) bool { return true }); err != nil {
					return c, err
				}
			}
		}
		if has("approvals") {
			c.StepTypes = append(c.StepTypes, recovery.StepApproval)
		}
		if has("notify") {
			c.StepTypes = append(c.StepTypes, recovery.StepNotify)
		}
		if has("plugins") {
			c.StepTypes = append(c.StepTypes, recovery.StepCutover, recovery.StepMaintenance)
		}
		for _, x := range []struct {
			kind string
			need int
			dst  *[]recovery.CatalogEntry
			sql  string
		}{
			{"action", 2, &c.Actions, `SELECT id::text,name FROM actions WHERE tenant_id=$1 ORDER BY lower(name) LIMIT 1000`},
			{"procedure", 2, &c.Procedures, `SELECT id::text,name FROM procedures WHERE tenant_id=$1 ORDER BY lower(name) LIMIT 1000`},
			{"flow", 2, &c.Flows, `SELECT id::text,name FROM flows WHERE tenant_id=$1 ORDER BY lower(name) LIMIT 1000`},
			{"runbook", 1, &c.Runbooks, `SELECT id::text,name FROM runbooks WHERE tenant_id=$1 AND deleted_at IS NULL AND published_version>0 ORDER BY lower(name) LIMIT 1000`},
			{"credential", 2, &c.Credentials, `SELECT id::text,name FROM connection_resources WHERE tenant_id=$1 ORDER BY lower(name) LIMIT 1000`},
		} {
			if !has(planItems[x.kind].module) {
				*x.dst = []recovery.CatalogEntry{}
				continue
			}
			if *x.dst, err = list(x.sql, item(x.kind, x.need)); err != nil {
				return c, err
			}
		}
		return c, nil
	}
	m.Runbook = func(ctx context.Context, u platform.User, id string) (recovery.RunbookSource, bool, error) {
		if !has("runbooks") {
			return recovery.RunbookSource{}, false, nil
		}
		var src recovery.RunbookSource
		var raw []byte
		err := db.QueryRow(ctx, `SELECT r.name,v.definition FROM runbooks r JOIN runbook_versions v ON v.runbook_id=r.id AND v.version=r.published_version
 WHERE r.id::text=$1 AND r.tenant_id=$2 AND r.deleted_at IS NULL`, id, int64(tenant.Of(ctx))).Scan(&src.Name, &raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return src, false, nil
		}
		if err != nil {
			return src, false, err
		}
		if level, found := workspaces.ItemLevel(ctx, db, u, "runbook", id); !found || level < 1 {
			return src, false, nil
		}
		var d runbooks.Definition
		if err := json.Unmarshal(raw, &d); err != nil {
			return src, false, err
		}
		for _, s := range d.Steps {
			src.Steps = append(src.Steps, recovery.RunbookStep{Kind: s.Kind, Title: s.Title, Section: s.Section, Body: s.Body, Item: s.Item, Arguments: s.Arguments})
		}
		return src, true, nil
	}
	if ap == nil || !has("approvals") {
		return
	}
	m.OpenApproval = func(ctx context.Context, q recovery.PublishRequest) (string, error) {
		a, err := ap.Open(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: "recovery", RunID: q.PlanID, Key: q.Key, Title: q.Title,
			Description: q.Description, RequireAuth: true, DisallowSelf: q.DisallowSelf, Groups: q.Groups, StartedBy: q.StartedBy})
		return a.ID, err
	}
	m.ApprovalState = func(ctx context.Context, id string) (string, string, error) {
		a, err := ap.ByID(ctx, id)
		return a.State, a.Responder, err
	}
	m.CancelApproval = func(ctx context.Context, planID string) { ap.Close(ctx, "recovery", planID) }
	m.CheckApprovalGroups = func(ctx context.Context, groups []string) error {
		return ap.Check(ctx, workspaces.DefaultID, groups, 0)
	}
	// Publishing a plan: whoever answers needs the Recovery approval right
	// (or is an administrator) and must see the whole plan; the author may
	// not answer unless the settings allow it.
	ap.RegisterKind("recovery", approvals.Kind{StepUp: true,
		Permit: func(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
			return m.PermitApproval(ctx, a.RunID, u)
		},
		Resolved: func(ctx context.Context, a approvals.Approval) { m.Resolved(ctx, a.RunID, a.ID, a.State, a.Responder) }})
}
