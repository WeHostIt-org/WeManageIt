package observability

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/edition"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/query"
)

// observeServes is what the observe edition (WeObserveIt) serves of the
// modules these checks ask about.
func observeServes(module string) bool { return edition.MustGet(edition.Observe).Has(module) }

// TestObserveLeavesOutEngines: WeObserveIt keeps signals in PostgreSQL and
// takes OTLP over HTTP only; the full edition (no Serves) has engines.
func TestObserveLeavesOutEngines(t *testing.T) {
	defer edition.SetRunning(edition.Edition{})
	edition.SetRunning(edition.MustGet(edition.Observe))
	full := &Module{}
	if !full.enginesIncluded() || !full.serves("containers") {
		t.Fatal("the full edition leaves something out")
	}
	m := &Module{Serves: observeServes, settings: Settings{Enabled: true}}
	if m.enginesIncluded() || m.serves("containers") || !m.serves("observability") {
		t.Fatal("WeObserveIt's limits are wrong")
	}

	// A switch to an engine is refused before anything is reached.
	req := httptest.NewRequest("POST", "/api/observe/storage/backends/metrics",
		strings.NewReader(`{"kind":"victoriametrics","url":"https://vm.example.test"}`))
	req.SetPathValue("signal", "metrics")
	req = req.WithContext(platform.WithUser(req.Context(), platform.User{ID: "u1", Username: "admin", Role: "admin"}))
	w := httptest.NewRecorder()
	m.setBackend(w, req)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "not included in WeObserveIt") {
		t.Fatalf("engine switch answered %d %s", w.Code, w.Body.String())
	}

	// OTLP over gRPC says to use OTLP/HTTP instead of installing a gateway.
	req = httptest.NewRequest("POST", "/opentelemetry.proto.collector.logs.v1.LogsService/Export", nil)
	req.Header.Set("Content-Type", "application/grpc")
	req.ProtoMajor = 2
	w = httptest.NewRecorder()
	m.grpcExport("logs")(w, req)
	msg, _ := url.PathUnescape(w.Header().Get("Grpc-Message"))
	if w.Header().Get("Grpc-Status") != "14" || !strings.Contains(msg, "/otlp/v1/logs") || !strings.Contains(msg, "WeObserveIt") {
		t.Fatalf("gRPC answered %q %q", w.Header().Get("Grpc-Status"), msg)
	}

	if got := m.noProfileStore(); !strings.Contains(got, "not included in WeObserveIt") {
		t.Fatalf("profiles: %q", got)
	}
	if got := full.noProfileStore(); got != errNoStore.Error() {
		t.Fatalf("full profiles: %q", got)
	}
}

// TestObserveScrapeDiscovery: without containers a scrape job cannot
// discover a Server's containers.
func TestObserveScrapeDiscovery(t *testing.T) {
	m := &Module{Serves: observeServes}
	body := `{"name":"web","scraper":"core","environmentId":"4f0c2b8e-1d43-4b8f-9a55-0c9b1e7f6a21","discovery":{"containers":true}}`
	req := httptest.NewRequest("POST", "/api/observe/scrape-jobs", strings.NewReader(body))
	req = req.WithContext(platform.WithUser(req.Context(), platform.User{ID: "u1", Username: "admin", Role: "admin"}))
	w := httptest.NewRecorder()
	m.saveJob(w, req, "", nil, 0)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "discovery.containers") {
		t.Fatalf("answered %d %s", w.Code, w.Body.String())
	}
}

// TestBuiltinSourceNames: the built-in data sources carry the running
// product's name.
func TestBuiltinSourceNames(t *testing.T) {
	defer edition.SetRunning(edition.Edition{})
	if got := builtinDatasources()[0].Name; got != "WeManageIt metrics" {
		t.Fatalf("full: %q", got)
	}
	edition.SetRunning(edition.MustGet(edition.Observe))
	for _, d := range builtinDatasources() {
		if !strings.HasPrefix(d.Name, "WeObserveIt ") || !strings.HasPrefix(d.UID, "wmi-") {
			t.Errorf("%s: %q", d.UID, d.Name)
		}
	}
}

// TestServedFamilies: WeObserveIt reads no Server monitoring, Kubernetes
// or uptime history in place; the full edition reads all three.
func TestServedFamilies(t *testing.T) {
	prefixes := func(m *Module) []string {
		var out []string
		for _, f := range m.Engine.Families {
			out = append(out, f.Prefix())
		}
		return out
	}
	full := &Module{Engine: &query.Engine{Families: query.Families(nil)}}
	full.ServedFamilies()
	if got := prefixes(full); len(got) != 3 {
		t.Fatalf("full: %v", got)
	}
	m := &Module{Serves: observeServes, Engine: &query.Engine{Families: query.Families(nil)}}
	m.ServedFamilies()
	if got := prefixes(m); len(got) != 0 {
		t.Fatalf("WeObserveIt: %v", got)
	}
}

// TestInventoryEntities: every inventory entity names its module, and
// WeObserveIt offers only those it serves.
func TestInventoryEntities(t *testing.T) {
	for _, e := range InventoryEntities() {
		if !edition.Known(inventoryModules[e]) {
			t.Errorf("%s: module %q", e, inventoryModules[e])
		}
	}
	if got, all := len((&Module{}).inventoryEntities()), len(InventoryEntities()); got != all {
		t.Fatalf("full edition offers %d of %d", got, all)
	}
	got := (&Module{Serves: observeServes}).inventoryEntities()
	if strings.Join(got, ",") != "agents,alerts,jobs,servers" {
		t.Fatalf("WeObserveIt offers %v", got)
	}
}
