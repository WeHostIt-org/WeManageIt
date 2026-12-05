package observability

import (
	"fmt"
	"strings"

	"wemanageit/internal/edition"
	"wemanageit/internal/telemetry/query"
)

// What a standalone app that runs Observe without Core add-ons leaves out
// (WeObserveIt, docs/WEOBSERVEIT.md): metrics, logs and traces are stored in
// PostgreSQL only, OTLP arrives over HTTP only (OTLP over gRPC goes through
// the Alloy Gateway add-on), profiles need the Pyroscope add-on, and scrape
// discovery from a Server's containers needs Containers. External data
// sources, agents' telemetry, scrape jobs, rules and dashboards stay.

// serves reports whether Core's edition serves a module; a nil Serves (the
// full edition) serves every module.
func (m *Module) serves(module string) bool { return m.Serves == nil || m.Serves(module) }

// enginesIncluded reports whether signals may be stored in an engine other
// than PostgreSQL: storage engines and collectors come with Core add-ons.
func (m *Module) enginesIncluded() bool { return m.serves("addons") }

// enginesNotIncluded is the answer to a switch to a storage engine where
// engines are left out.
func enginesNotIncluded() string {
	return "Storage engines are not included in " + edition.Product() + ": it keeps metrics, logs and traces in its PostgreSQL database. " +
		"The full WeManageIt runs VictoriaMetrics, VictoriaLogs and Jaeger"
}

// grpcNotIncluded is the gRPC status message for OTLP over gRPC where the
// Alloy Gateway add-on is left out.
func grpcNotIncluded(signal string) string {
	return "OTLP over gRPC is not included in " + edition.Product() + ": send OTLP over HTTP to /otlp/v1/" + signal
}

// noProfileStore is the answer while no profile store is in use.
func (m *Module) noProfileStore() string {
	if !m.enginesIncluded() {
		return "Profiles are not included in " + edition.Product() + ": they need the Pyroscope add-on of the full WeManageIt"
	}
	return errNoStore.Error()
}

// containerDiscoveryNotIncluded refuses scrape discovery from a Server's
// containers where Containers is left out.
func containerDiscoveryNotIncluded() string {
	return "discovery.containers: discovery from a Server's containers is not included in " + edition.Product() +
		"; list the targets, or use HTTP service discovery"
}

// productName names a built-in data source ("WeManageIt metrics") after
// the running edition ("WeObserveIt metrics"); its UID stays the same.
func productName(name string) string {
	if rest, ok := strings.CutPrefix(name, edition.Family+" "); ok {
		return edition.Product() + " " + rest
	}
	return name
}

// familyModules are the modules whose tables each virtual metric family
// (query.Families) reads.
var familyModules = map[string]string{"wmi_host_": "monitoring", "wmi_kube_": "kubernetes", "wmi_uptime_": "uptime"}

// ServedFamilies drops the virtual metric families of modules the edition
// does not serve, so their data (left by the full WeManageIt) stays
// inactive in queries too. Server wiring calls it once, after Serves.
func (m *Module) ServedFamilies() {
	if m.Serves == nil || m.Engine == nil {
		return
	}
	kept := []query.Family{}
	for _, f := range m.Engine.Families {
		if module, ok := familyModules[f.Prefix()]; ok && !m.Serves(module) {
			continue
		}
		kept = append(kept, f)
	}
	m.Engine.Families = kept
}

// inventoryModules are the modules whose list each inventory entity reads
// (inventoryPaths).
var inventoryModules = map[string]string{
	"servers": "environments", "alerts": "alerts", "monitors": "uptime", "stacks": "stacks", "jobs": "jobs", "agents": "agents",
	"images": "updates", "vulnerabilities": "vulnerabilities", "inventory": "inventory", "incidents": "incidents",
}

// inventoryEntities lists what the inventory source offers in this edition.
func (m *Module) inventoryEntities() []string {
	out := []string{}
	for _, e := range InventoryEntities() {
		if m.serves(inventoryModules[e]) {
			out = append(out, e)
		}
	}
	return out
}

// inventoryNotIncluded refuses an inventory entity of an absent module.
func inventoryNotIncluded(entity string) error {
	return fmt.Errorf("inventory entity %q is not included in %s", entity, edition.Product())
}
