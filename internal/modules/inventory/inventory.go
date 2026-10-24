// Package inventory keeps one inventory of everything WeManageIt knows
// (a CMDB-lite): assets projected from the other modules and from plugins,
// a typed relationship graph between them, ownership, projects,
// criticality, hardware lifecycle, change history, health, and the blast
// radius of disruptive operations (docs/design/service-map-inventory.md).
//
// The inventory is a projection: each module stays the owner of its data
// and is read through a Source. Only what no module has is kept here:
// attributes, manual assets and manual edges.
package inventory

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// Edge types (§4.2).
const (
	RunsOn      = "runs-on"
	PartOf      = "part-of"
	DependsOn   = "depends-on"
	RoutesTo    = "routes-to"
	BackedUpBy  = "backed-up-by"
	MonitoredBy = "monitored-by"
	StoresOn    = "stores-on"
	Provisions  = "provisions"
	// SameAs is not stored as an edge: a plugin relation of this type asks
	// for a correlation (§9.2).
	SameAs = "same-as"
)

// EdgeTypes are the stored edge types, in the order the UI lists them.
var EdgeTypes = []string{RunsOn, PartOf, DependsOn, RoutesTo, BackedUpBy, MonitoredBy, StoresOn, Provisions}

// Origins of edges (§4.3).
const (
	Discovered = "discovered"
	FromPlugin = "plugin"
	Inferred   = "inferred"
	Manual     = "manual"
	Trace      = "trace"
	Imported   = "import"
)

// Asset is one inventory asset as a source reports it.
type Asset struct {
	// Key is <kind>:<id>, stable across rediscovery (§4.1).
	Key  string
	Kind string
	Name string
	// Ref is the owning module's ID.
	Ref   string
	Facts map[string]any
	// PermKind and PermID name the permission that guards the asset
	// (§11.1); WorkspaceID its Automation workspace.
	PermKind, PermID string
	WorkspaceID      string
	// Scope is the part of the source the asset was read from (an
	// environment ID): when that part was unreachable, its assets are
	// kept as they were.
	Scope       string
	Identifiers []Identifier
}

// Identifier is a correlation identifier (§4.4).
type Identifier struct {
	Scheme string `json:"scheme"`
	Value  string `json:"value"`
	// Strength is 3 (strong), 2 (medium) or 1 (weak).
	Strength int `json:"strength"`
	// Trusted is false for identifiers reported by servers that are not
	// approved, or whose agent is revoked: they never merge or bind.
	Trusted bool `json:"trusted"`
}

// Edge is one relationship as a source reports it. From and To are keys;
// either may instead be an identifier ("mac:…") that Core resolves.
type Edge struct {
	From, To   string
	FromIdent  string
	ToIdent    string
	Type       string
	Via        string
	Label      string
	Origin     string
	Rule       string
	Evidence   map[string]any
	Confidence float64
}

// Batch is what one collection of a source returns.
type Batch struct {
	Assets []Asset
	Edges  []Edge
	// Complete batches remove what they no longer report; Unreachable
	// lists the scopes that could not be read, whose assets are kept.
	Complete    bool
	Unreachable []string
	// Removed expires assets at once (plugins' removed list).
	Removed []string
}

// Source is one collector (§6.1).
type Source struct {
	Name string
	// Interval overrides the collection interval (plugins).
	Interval time.Duration
	Collect  func(ctx context.Context) (Batch, error)
}

// Module is the inventory.
type Module struct {
	DB *pgxpool.Pool

	mu      sync.Mutex
	sources []Source
	touched map[string]bool
	wake    chan struct{}
	version int64 // bumped after each collection that changed something

	// Hooks set by server.go, so the inventory imports no module.

	// GrantsFor loads what a person may read (see Grants).
	GrantsFor func(ctx context.Context, u platform.User) Grants
	// Resolver answers DNS lookups for DNS enrichment through the probe
	// guard's resolver; nil turns enrichment off.
	Resolver func(ctx context.Context, host string) ([]string, error)
	// Incidents lists open incidents per asset ID (Incidents design).
	Incidents func(ctx context.Context, assetIDs []string) map[string][]IncidentRef
	// OnCall names who is on call for an owner group.
	OnCall func(ctx context.Context, groupID string) []string
	// Findings counts open compliance findings per asset key.
	Findings func(ctx context.Context, keys []string) map[string]FindingCounts
	// Alert raises an alert of the inventory's own types.
	Alert func(ctx context.Context, key, typ, level, title, message string, resolved bool)
	// AuditRetention is the audit trail's retention in days (0: keep).
	AuditRetention func(ctx context.Context) int
	// Publish sends inventory events to webhooks and triggers.
	Publish func(ctx context.Context, event string, data map[string]any)
	// Git reads one file of a known repository, for the Backstage import.
	GitFile func(ctx context.Context, repositoryID, path string) ([]byte, error)

	operations    []Operation
	health        healthCache
	pendingImport map[string]imported
}

// IncidentRef is an open incident on an asset.
type IncidentRef struct {
	ID       string `json:"id"`
	Number   string `json:"number"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
}

// FindingCounts are open compliance findings by severity.
type FindingCounts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	// Drift counts open drift items.
	Drift int `json:"drift"`
}

// New applies the inventory's migrations.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	if err := migrate(ctx, db); err != nil {
		return nil, err
	}
	return &Module{DB: db, touched: map[string]bool{}, wake: make(chan struct{}, 1)}, nil
}

// AddSource registers a collector. Sources are registered before Start.
func (m *Module) AddSource(s Source) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, o := range m.sources {
		if o.Name == s.Name {
			m.sources[i] = s
			return
		}
	}
	m.sources = append(m.sources, s)
}

// RemoveSource unregisters a collector (a plugin connection removed).
func (m *Module) RemoveSource(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, o := range m.sources {
		if o.Name == name {
			m.sources = append(m.sources[:i], m.sources[i+1:]...)
			return
		}
	}
}

// Touch asks for a source to be collected again soon (within seconds),
// after the owning module changed something. "" collects every source.
func (m *Module) Touch(source string) {
	m.mu.Lock()
	m.touched[source] = true
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Module) sourceList() []Source {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Source(nil), m.sources...)
}

// Version changes whenever a collection changed the inventory, so caches
// built from it (effective criticality, health) know when to refresh.
func (m *Module) Version() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.version
}

func (m *Module) bump() {
	m.mu.Lock()
	m.version++
	m.mu.Unlock()
}

func jsonOf(v any) []byte {
	b, _ := json.Marshal(v)
	if len(b) == 0 {
		return []byte("null")
	}
	return b
}

func itoa(n int) string { return strconv.Itoa(n) }
