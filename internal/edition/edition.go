// Package edition says which of WeManageIt's modules a Core serves.
//
// WeManageIt ships as the full product and as standalone apps built from
// the same code: one server binary whose edition is chosen at start-up.
// Every edition builds every module, so every migration runs and the
// database schema is the same in all of them; an edition only decides
// which modules serve their routes and run their background work. That is
// what lets a standalone app become full WeManageIt by switching the image
// on the same database (docs/EDITIONS.md).
package edition

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync/atomic"
)

// Default is the edition used when WMI_EDITION is not set. An image bakes
// its own with -ldflags "-X wemanageit/internal/edition.Default=status".
var Default = Full

// Edition IDs.
const (
	Full            = "full"
	Status          = "status"
	Observe         = "observe"
	Vulnerabilities = "vulnerabilities"
	Backup          = "backup"
)

// Family is the product family every edition belongs to.
const Family = "WeManageIt"

// Edition is one way of running WeManageIt.
type Edition struct {
	// ID is the edition's stable name (WMI_EDITION).
	ID string
	// Product is the name the edition is shown under.
	Product string
	// Family is the product family, WeManageIt for every edition.
	Family string
	// ImageKey names the edition's image in the signed release manifest,
	// which the in-app upgrade resolves.
	ImageKey string
	// modules are the module IDs the edition serves; nil serves every module.
	modules map[string]bool
}

// Modules are every module ID (the packages under internal/modules that
// Core wires as modules).
var Modules = []string{
	"aci", "actions", "addons", "advertising", "agents", "ai", "alerts", "api", "appcatalog", "approvals", "apps", "audit", "auth", "automation",
	"backuppolicies", "backups", "builders", "builds", "business", "certificates", "changes", "chatops", "checkouts", "clienterrors", "cloud",
	"compliance", "cipipelines", "components", "connresources", "containers", "costs", "crowdsec", "dashboards", "databases", "datatables", "dbt", "delivery", "deliverymetrics", "devices", "docs", "duckdb",
	"encryption", "environments", "errortracking", "fail2ban", "files", "firewall", "fileshare", "fleets", "flows", "git", "gitops", "health",
	"hosts", "iac",
	"imports", "incidents", "instanceconfig", "inventory", "ipam", "jobs", "killswitches", "kubernetes", "live", "mcp", "metrics",
	"monitoring", "moves", "netquality", "notify", "observability", "opentelemetry", "performance", "pipelines", "plugins", "procedures",
	"proxmox", "push", "readiness", "recovery", "registries", "remote", "replicas", "resources", "rightsizing", "routes", "runbooks", "sampledata", "schedules", "search", "secanalytics", "secrets", "servicelogs",
	"settings", "software", "stacks", "startpage", "stepca", "storage", "supplychain", "swarm", "teleport", "templates", "tenancy", "terminals",
	"triggers", "updatebot", "updates", "uptime", "versions", "vulnerabilities", "webanalytics", "webhooks", "websites", "webviews",
	"work", "workers", "workspaces",
}

// Platform are the modules every edition serves: sign-in, users and
// security (with the report of how each network path is encrypted), the
// audit trail, settings, executions, their schedules and the switches that stop them,
// live updates, Core's own metrics, logs, traces, certificates, health,
// replicas and upgrades, the performance layer on Valkey, alerts and notification channels, ChatOps (whose
// commands need the modules they act on), the API and
// its catalog, tenants (docs/TENANCY.md), push notifications to browsers, and Core's own database snapshots (backups, with the
// Procedures and Schedules that run them).
var Platform = []string{
	"alerts", "api", "audit", "auth", "backups", "certificates", "chatops", "clienterrors", "encryption", "health", "jobs", "killswitches", "live",
	"metrics", "notify", "opentelemetry", "performance", "procedures", "push", "replicas", "resources", "schedules", "servicelogs",
	"settings", "tenancy", "versions",
}

// standalone are each standalone edition's modules beyond the platform.
var standalone = map[string]struct {
	product, image string
	modules        []string
}{
	// Uptime monitors, status pages and vantage points (agents on Servers),
	// and the incidents, on-call schedules and paging behind them.
	Status: {"WeMonitorIt", "wemonitorit", []string{"uptime", "agents", "environments", "startpage", "incidents"}},
	// Metrics, logs and traces in PostgreSQL, dashboards, and agents'
	// telemetry; storage engines, collectors and profiles come with Core
	// add-ons, which only the full edition runs (docs/WEOBSERVEIT.md).
	// Databases' live view of PostgreSQL and Valkey belongs here too.
	Observe: {"WeObserveIt", "weobserveit", []string{"observability", "dashboards", "databases", "netquality", "webanalytics", "errortracking", "rightsizing", "agents", "environments"}},
	// Scans of Servers, containers and registries, the software inventory,
	// remediation behind approvals, CrowdSec (read on agent Servers and
	// through Local APIs), Firewall Management (read-only) and Security
	// analytics (detection rules over the firewall's events and the audit
	// trail; logs need Observe, which this edition does not run), and Secrets
	// Management.
	Vulnerabilities: {"WeSecureIt", "wesecureit", []string{"vulnerabilities", "software", "supplychain", "environments", "containers", "registries", "updatebot", "approvals", "agents", "crowdsec", "firewall", "secanalytics", "secrets"}},
	// Backup policies, repositories and restores of Servers' data, run by
	// their agents through Procedures and Schedules.
	Backup: {"WeRecoverIt", "werecoverit", []string{"backuppolicies", "agents", "environments", "recovery"}},
}

// IDs are the edition IDs, full first.
func IDs() []string { return []string{Full, Status, Observe, Vulnerabilities, Backup} }

// Known reports whether id is a module ID.
func Known(id string) bool {
	for _, m := range Modules {
		if m == id {
			return true
		}
	}
	return false
}

// Get returns an edition by ID.
func Get(id string) (Edition, error) {
	if id == Full {
		return Edition{ID: Full, Product: "WeManageIt", Family: Family, ImageKey: "server"}, nil
	}
	s, ok := standalone[id]
	if !ok {
		return Edition{}, fmt.Errorf("unknown edition %q: use one of %s", id, strings.Join(IDs(), ", "))
	}
	e := Edition{ID: id, Product: s.product, Family: Family, ImageKey: s.image, modules: map[string]bool{}}
	for _, m := range Platform {
		e.modules[m] = true
	}
	for _, m := range s.modules {
		e.modules[m] = true
	}
	return e, nil
}

// MustGet is Get for IDs known to exist, such as the constants above.
func MustGet(id string) Edition {
	e, err := Get(id)
	if err != nil {
		panic(err)
	}
	return e
}

// WithModules adds modules to a standalone edition (WMI_MODULES); the
// full edition already serves every module. Unknown IDs are an error.
func (e Edition) WithModules(ids []string) (Edition, error) {
	var unknown []string
	for _, id := range ids {
		if !Known(id) {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) > 0 {
		return e, fmt.Errorf("unknown module %s in WMI_MODULES", strings.Join(unknown, ", "))
	}
	if e.modules == nil {
		return e, nil
	}
	modules := make(map[string]bool, len(e.modules)+len(ids))
	for m := range e.modules {
		modules[m] = true
	}
	for _, id := range ids {
		modules[id] = true
	}
	e.modules = modules
	return e, nil
}

// IsFull reports whether the edition serves every module. The zero
// Edition is the full edition, so code that does not choose one keeps
// WeManageIt as it always was.
func (e Edition) IsFull() bool { return e.modules == nil }

// Has reports whether the edition serves a module.
func (e Edition) Has(module string) bool { return e.modules == nil || e.modules[module] }

// Normalize fills in the full edition's names for the zero Edition.
func (e Edition) Normalize() Edition {
	if e.ID == "" && e.modules == nil {
		return MustGet(Full)
	}
	return e
}

// ModuleIDs are the module IDs the edition serves, sorted.
func (e Edition) ModuleIDs() []string {
	out := []string{}
	for _, m := range Modules {
		if e.Has(m) {
			out = append(out, m)
		}
	}
	sort.Strings(out)
	return out
}

// Manifest is what Core says about its edition before sign-in.
type Manifest struct {
	Edition string   `json:"edition"`
	Product string   `json:"product"`
	Family  string   `json:"family"`
	Modules []string `json:"modules"`
}

// Manifest describes the edition for clients.
func (e Edition) Manifest() Manifest {
	e = e.Normalize()
	return Manifest{Edition: e.ID, Product: e.Product, Family: e.Family, Modules: e.ModuleIDs()}
}

// Parse reads an edition ID and a comma-separated WMI_MODULES list.
func Parse(id, modules string) (Edition, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		id = Default
	}
	e, err := Get(id)
	if err != nil {
		return e, err
	}
	var extra []string
	for _, m := range strings.Split(modules, ",") {
		if m = strings.ToLower(strings.TrimSpace(m)); m != "" {
			extra = append(extra, m)
		}
	}
	return e.WithModules(extra)
}

// running is the product name of the edition this process serves, for
// messages that name the product (sign-in mail, status pages, alerts).
var running atomic.Value

// SetRunning records the edition this process serves (server.NewWithOptions
// does, once it knows); Product then names it.
func SetRunning(e Edition) { running.Store(e.Normalize().Product) }

// Product is the name of the edition this process serves: WeManageIt until
// SetRunning says otherwise, so code that never chooses an edition reads as
// it always did.
func Product() string {
	if p, ok := running.Load().(string); ok && p != "" {
		return p
	}
	return Family
}

// FromEnv reads WMI_EDITION (Default when unset) and WMI_MODULES.
func FromEnv() (Edition, error) {
	return Parse(os.Getenv("WMI_EDITION"), os.Getenv("WMI_MODULES"))
}
