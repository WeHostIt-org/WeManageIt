package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/edition"
	"wemanageit/internal/modules/health"
)

// Switching editions on one database (docs/EDITIONS.md). Every edition
// runs every migration, so moving up to the full WeManageIt needs nothing;
// moving down to a standalone app leaves the data of modules it does not
// serve in the database, inactive. Core records the edition it last ran
// (settings key "edition") and, in a standalone edition, looks for such data
// once at start-up: when there is some, it logs a warning and keeps an
// Instance health warning open, which administrators see in the health
// banner, until the data is gone or Core runs an edition that serves it.

// editionData finds data a module keeps, by module: the table (checked to
// exist first) and an optional condition. Only modules whose rows are made
// by people, not seeded, are listed; a module missing here is not checked.
var editionData = map[string][2]string{
	"aci": {"aci_connections", ""},
	// Actions, which Procedures' action steps run.
	"actions": {"actions", ""},
	// Core add-ons (storage engines, collectors and the rest) are app
	// deployments of an addon: template; other app deployments are App
	// templates'.
	"addons":         {"app_deployments", "template_id LIKE 'addon:%'"},
	"appcatalog":     {"appcat_installs", "state<>'removed'"},
	"approvals":      {"approvals", ""},
	"apps":           {"apps", ""},
	"automation":     {"gitops_automations", ""},
	"backuppolicies": {"backup_policies", ""},
	"builders":       {"builders", ""},
	"builds":         {"builds", ""},
	"changes":        {"change_freezes", ""},
	"checkouts":      {"checkouts", ""},
	"costs":          {"cost_sources", ""},
	"dashboards":     {"dashboards", ""},
	"databases":      {"database_instances", "source<>'core'"},
	"files":          {"ssh_servers", ""},
	"fileshare":      {"file_shares", ""},
	"fleets":         {"fleet_deployments", ""},
	"flows":          {"flows", ""},
	"git":            {"git_repositories", ""},
	"gitops":         {"gitops_syncs", ""},
	"hosts":          {"host_management", ""},
	"incidents":      {"incidents", ""},
	"kubernetes":     {"environments", "kind='kubernetes'"},
	"monitoring":     {"monitoring_targets", ""},
	"pipelines":      {"pipelines", ""},
	"plugins":        {"plugins", ""},
	"proxmox":        {"proxmox_integrations", ""},
	"recovery":       {"recovery_objectives", ""},
	"registries":     {"registries", ""},
	"routes":         {"http_routes", ""},
	"runbooks":       {"runbooks", ""},
	"stacks":         {"stacks", ""},
	"startpage":      {"start_pages", ""},
	"swarm":          {"swarms", ""},
	"teleport":       {"teleport_connections", ""},
	"templates":      {"app_deployments", "template_id NOT LIKE 'addon:%'"},
	"triggers":       {"event_triggers", ""},
	"uptime":         {"uptime_monitors", ""},
	// Risk acceptances, suppressions and mitigations people recorded on
	// findings (WeSecureIt and the full WeManageIt).
	"vulnerabilities": {"vuln_exceptions", ""},
	"webviews":        {"webview_boards", ""},
	"websites":        {"website_releases", ""},
	"workspaces":      {"workspaces", ""},
}

// editionRecord is what the settings key "edition" holds.
type editionRecord struct {
	Edition string   `json:"edition"`
	Product string   `json:"product"`
	Modules []string `json:"modules"`
}

// editionHealthKey is the Instance health check of inactive data.
const editionHealthKey = "health:edition-data"

// inactiveData lists the modules e does not serve that keep data in db,
// sorted.
func inactiveData(ctx context.Context, db *pgxpool.Pool, e edition.Edition) ([]string, error) {
	if e.IsFull() {
		return nil, nil
	}
	out := []string{}
	for module, probe := range editionData {
		if e.Has(module) {
			continue
		}
		var exists bool
		if err := db.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, probe[0]).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		// Table names and conditions are the constants above, never input.
		q := "SELECT EXISTS(SELECT 1 FROM " + pgx.Identifier{probe[0]}.Sanitize()
		if probe[1] != "" {
			q += " WHERE " + probe[1]
		}
		if err := db.QueryRow(ctx, q+")").Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			out = append(out, module)
		}
	}
	sort.Strings(out)
	return out, nil
}

// recordEdition stores the edition Core runs and returns the one the
// database last ran: the zero record on a new database, and the full
// edition for a database that has users but no record (it was set up
// before editions existed, when Core was always the full WeManageIt).
func recordEdition(ctx context.Context, db *pgxpool.Pool, e edition.Edition) (editionRecord, error) {
	var prev editionRecord
	var raw []byte
	err := db.QueryRow(ctx, `SELECT value FROM settings WHERE key='edition'`).Scan(&raw)
	switch {
	case err == nil:
		_ = json.Unmarshal(raw, &prev)
	case errors.Is(err, pgx.ErrNoRows):
		var users bool
		if err = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users)`).Scan(&users); err != nil {
			return prev, err
		}
		if users {
			full := edition.MustGet(edition.Full)
			prev = editionRecord{Edition: full.ID, Product: full.Product}
		}
	default:
		return prev, err
	}
	e = e.Normalize()
	cur, _ := json.Marshal(editionRecord{Edition: e.ID, Product: e.Product, Modules: e.ModuleIDs()})
	_, err = db.Exec(ctx, `INSERT INTO settings(key,value) VALUES('edition',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, cur)
	return prev, err
}

// editionSwitch records the edition and, in a standalone edition on a
// database with data it does not run, logs a warning and returns the
// Instance health condition to keep open; nil when there is nothing to say.
// It never stops Core: the data stays as it was.
func editionSwitch(ctx context.Context, db *pgxpool.Pool, e edition.Edition) *health.Condition {
	e = e.Normalize()
	prev, err := recordEdition(ctx, db, e)
	if err != nil {
		slog.Warn("Could not record the edition Core runs", "error", err)
	}
	if prev.Edition != "" && prev.Edition != e.ID {
		slog.Info("This database last ran another edition", "previous", prev.Product, "edition", e.Product)
	}
	modules, err := inactiveData(ctx, db, e)
	if err != nil {
		slog.Warn("Could not look for data the edition does not run", "error", err)
		return nil
	}
	c := inactiveCondition(e, prev, modules)
	if c != nil {
		slog.Warn(c.Detail+". "+c.Action, "edition", e.ID, "modules", strings.Join(modules, ","))
	}
	return c
}

// inactiveCondition words the health warning for data of modules the
// edition does not run; nil when there is none.
func inactiveCondition(e edition.Edition, prev editionRecord, modules []string) *health.Condition {
	if len(modules) == 0 {
		return nil
	}
	from := ""
	if prev.Product != "" && prev.Edition != e.ID {
		from = ", which last ran " + prev.Product + ","
	}
	return &health.Condition{
		Key:   editionHealthKey,
		Title: "Inactive data",
		Level: "warning",
		Detail: "this database" + from + " has data that " + e.Product + " does not run: " + strings.Join(modules, ", ") +
			"; it stays in the database, but its pages and background work are off",
		Action: "Nothing is deleted. To use that data again, run the full WeManageIt on this database (docs/EDITIONS.md, Switching Editions); " +
			"otherwise acknowledge this warning.",
	}
}
