// Package recovery is Recovery orchestration (docs/RECOVERY.md): recovery
// objectives and coverage (phase RO1) and recovery plans (RO2). Running
// plans, drills and cutover are later phases; nothing here acts on a
// Server.
package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Seer decides what one person may see: a service, and a policy, guest or
// plan that protects one (by its permission kind and ID).
type Seer struct {
	Admin     bool
	Service   func(s ServiceFacts) bool
	Protector func(permKind, permID string) bool
	// Write reports whether the person may change the object; nil means
	// administrators only.
	Write func(permKind, permID string) bool
}

// Module serves Recovery.
type Module struct {
	// reports keeps each person's quarterly reports briefly (reportCacheFor).
	reports reportCache
	DB      *pgxpool.Pool
	// ReportLinks lists where a quarter's evidence lives elsewhere in
	// WeManageIt (Compliance evidence, Docs pages, the AI Knowledge store),
	// for the quarterly report; nil lists none.
	ReportLinks func(ctx context.Context, u platform.User, quarter string) []ReportReference
	// RecordEvidence records a quarterly report as one Compliance control's
	// evidence for the quarter, with Compliance's rules; nil in editions
	// without Compliance.
	RecordEvidence func(r *http.Request, framework, control, period, evidence, link string) error
	// Base is Core's public address, for links in recorded evidence.
	Base func(ctx context.Context) string
	// cutReads caches what DNS and route providers answered for previews
	// (cutoverReads), so opening Start Run does not call them each time.
	cutMu    sync.Mutex
	cutReads map[string]cutRead
	// Hosts reads the backup coverage of every Server with the agent; nil
	// in editions without backup policies.
	Hosts func(ctx context.Context, testDays int) ([]HostData, error)
	// Inventory reads a tenant's inventory; nil in editions without it.
	Inventory func(ctx context.Context, tenantID int64) (Graph, error)
	// Viewer builds what one person may see. Without it only
	// administrators see services.
	Viewer func(ctx context.Context, u platform.User) Seer
	// HasRight reports whether a person holds a right (auth).
	HasRight func(ctx context.Context, userID, right string) bool
	// Raise, Resolve and OpenAlerts open and close Recovery's alerts.
	Raise      func(ctx context.Context, e alerts.Event) error
	Resolve    func(ctx context.Context, key, message string) error
	OpenAlerts func(ctx context.Context, prefix string) ([]string, error)
	// Publish tells open pages that Recovery changed.
	Publish func(ctx context.Context, path string)

	// Items looks up what a plan step refers to (an Action, Procedure,
	// Flow, Runbook, Credential, backup policy or Server) as one person,
	// with their own role; ok is false when it does not exist.
	Items func(ctx context.Context, u platform.User, kind, id string) (Item, bool)
	// Catalog lists what one person may put in a step.
	Catalog func(ctx context.Context, u platform.User) (Catalog, error)
	// Runbook reads a Runbook's published steps, when the person may see
	// it.
	Runbook func(ctx context.Context, u platform.User, id string) (RunbookSource, bool, error)
	// OpenApproval, ApprovalState and CancelApproval reach Approvals, for
	// publishing plans; nil where Approvals are not served.
	OpenApproval   func(ctx context.Context, q PublishRequest) (string, error)
	ApprovalState  func(ctx context.Context, id string) (state, responder string, err error)
	CancelApproval func(ctx context.Context, planID string)
	// CheckApprovalGroups refuses approver groups that do not exist.
	CheckApprovalGroups func(ctx context.Context, groups []string) error

	// Running plans (RO3). Executors run step types through the code that
	// already does the work (backup restores, Actions, Procedures, Flows,
	// Runbooks, checks, Approvals, notifications); a step type with none
	// cannot run in this edition. Manual and wait steps need none.
	Executors map[string]Executor
	// UserNow reads a person's account as it is now: ok is false when it
	// is disabled or gone.
	UserNow func(ctx context.Context, id string) (platform.User, bool)
	// StepUp asks for a recent sign-in, answering the request itself when
	// there is none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Notify sends a run's notifications; nil sends none.
	Notify func(ctx context.Context, n Notice)
	// Freeze reports whether the Change Calendar freezes a run touching
	// the Servers.
	Freeze func(ctx context.Context, u platform.User, servers []string) (bool, string, error)
	// OpenRunApproval and CancelRunApproval reach Approvals for starting
	// runs, where the settings ask for one.
	OpenRunApproval   func(ctx context.Context, q RunApprovalRequest) (string, error)
	CancelRunApproval func(ctx context.Context, runID string)
	// Replica names this Core in step leases.
	Replica string
	// Vault gives the key that signs each published version's hash and each
	// run's record, so one changed in the database is refused.
	Vault *platform.Vault
	// Snapshot chooses the backup a restore step restores, as one person:
	// the newest snapshot of the policy that no safety backup made. Label
	// names it for people. Nil where backups are not served.
	Snapshot func(ctx context.Context, u platform.User, policyID string) (id, label string, err error)
	// SnapshotTime is when a snapshot was taken, for a drill's measured RPO.
	SnapshotTime func(ctx context.Context, id string) (time.Time, bool)

	// Drills (RO4). DrillServer reads a Server's name and tags, to show a
	// drill target is set apart; ok is false when it does not exist.
	DrillServer func(ctx context.Context, serverID string) (name string, tags []string, ok bool)
	// DrillExecutors run the step types a drill may use, on its isolated
	// target only: a restore restores into a temporary directory there
	// and removes it. A step type with none cannot be part of a drill.
	DrillExecutors map[string]Executor
	// CleanDrill removes what a finished drill left on its target; done is
	// false while work it started still runs, leftovers name what could
	// not be removed.
	CleanDrill func(ctx context.Context, c DrillCleanup) (leftovers []string, done bool)
	// BackupSource reports whether a Server is the source of any backup
	// policy: such a Server holds production data and is never a drill
	// target.
	BackupSource func(ctx context.Context, serverID string) bool
	// Ephemeral reaches Cloud for cloud drill targets, and Sandbox a Docker
	// host for Docker drill targets (WMI-1483); nil where not served, and
	// such targets cannot be saved or drilled.
	Ephemeral EphemeralServers
	Sandbox   SandboxFunc
	// Reach tries the endpoints from a drill's Server and answers those a
	// connection opened to, and how many it tried; PeerAddresses are the
	// addresses Servers' agents connect from. PolicyRepositories lists a
	// backup policy's repositories, and ProductionOptions the credentials
	// and repositories an administrator may mark production-only (WMI-1484).
	Reach              func(ctx context.Context, serverID string, endpoints []ReachEndpoint) (reachable []ReachEndpoint, checked int, err error)
	PeerAddresses      func(ctx context.Context, serverIDs []string) map[string]string
	PolicyRepositories func(ctx context.Context, policyID string) []string
	ProductionOptions  func(ctx context.Context) ProductionOptionLists
	// SnapshotRepository is the repository a backup snapshot is in.
	SnapshotRepository func(ctx context.Context, snapshot string) string

	// Cutover (RO5) reaches the DNS and route providers that plugins offer;
	// nil where none is served, and cutover and maintenance steps cannot
	// run. Lookup asks one public DNS server for a name, to check a
	// cutover from outside.
	Cutover CutoverHooks
	Lookup  func(ctx context.Context, server, name, typeName string) ([]string, error)

	now        func() time.Time
	collecting sync.Mutex
	wake       chan struct{}
	engineWake chan struct{}
}

// Rights Recovery checks itself.
const (
	RightView    = "recovery.view"
	RightManage  = "recovery.manage"
	RightApprove = "recovery.approve"
	// RightRun starts runs of published plans and works them: pause,
	// resume, cancel, skip, retry, decide and roll back.
	RightRun = "recovery.run"
	// RightBreakGlass is the Change Calendar right that lets a run start
	// during a freeze and without its Approval.
	RightBreakGlass = "changes.override"
	// RightDrill starts drills of published plans on isolated drill
	// targets and works them; scheduled drills run as a holder of it.
	RightDrill = "recovery.drill"
)

// New prepares Recovery's tables.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	if err := migrate(ctx, db); err != nil {
		return nil, err
	}
	return &Module{DB: db, now: time.Now, wake: make(chan struct{}, 1), engineWake: make(chan struct{}, 1), Replica: platform.ID()}, nil
}

// Register adds Recovery's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/recovery/overview", m.overview)
	mux.HandleFunc("GET /api/recovery/services", m.services)
	mux.HandleFunc("PUT /api/recovery/objectives", m.saveObjectives)
	mux.HandleFunc("POST /api/recovery/objectives/review", m.reviewObjectives)
	mux.HandleFunc("POST /api/recovery/evaluate", m.evaluate)
	mux.HandleFunc("GET /api/recovery/settings", m.getSettings)
	mux.HandleFunc("PUT /api/recovery/settings", noAI(m.putSettings))
	mux.HandleFunc("GET /api/recovery/plans", m.listPlans)
	mux.HandleFunc("POST /api/recovery/plans", m.createPlan)
	mux.HandleFunc("POST /api/recovery/plans/import", m.importPlan)
	mux.HandleFunc("POST /api/recovery/plans/import-runbook", m.importRunbook)
	mux.HandleFunc("GET /api/recovery/plans/{id}", m.getPlan)
	mux.HandleFunc("PUT /api/recovery/plans/{id}", m.updatePlan)
	mux.HandleFunc("POST /api/recovery/plans/{id}/archive", m.archivePlan)
	mux.HandleFunc("POST /api/recovery/plans/{id}/restore", m.restorePlan)
	mux.HandleFunc("POST /api/recovery/plans/{id}/validate", m.validatePlan)
	mux.HandleFunc("GET /api/recovery/plans/{id}/suggestions", m.suggestions)
	mux.HandleFunc("POST /api/recovery/plans/{id}/publish", m.publishPlan)
	mux.HandleFunc("POST /api/recovery/plans/{id}/withdraw", m.withdrawPlan)
	mux.HandleFunc("GET /api/recovery/plans/{id}/versions", m.listVersions)
	mux.HandleFunc("GET /api/recovery/plans/{id}/versions/{version}", m.getVersion)
	mux.HandleFunc("GET /api/recovery/plans/{id}/diff", m.diffPlan)
	mux.HandleFunc("GET /api/recovery/plans/{id}/export", m.exportPlan)
	mux.HandleFunc("GET /api/recovery/catalog", m.catalog)
	mux.HandleFunc("GET /api/recovery/plans/{id}/run-preview", m.runPreview)
	mux.HandleFunc("POST /api/recovery/plans/{id}/runs", noAI(m.startRun))
	mux.HandleFunc("GET /api/recovery/runs", m.listRuns)
	mux.HandleFunc("GET /api/recovery/runs/{id}", m.getRun)
	mux.HandleFunc("GET /api/recovery/runs/{id}/pictures/{picture}", noAI(m.runPicture))
	mux.HandleFunc("POST /api/recovery/runs/{id}/pause", noAI(m.pauseRun))
	mux.HandleFunc("POST /api/recovery/runs/{id}/resume", noAI(m.resumeRun))
	mux.HandleFunc("POST /api/recovery/runs/{id}/cancel", noAI(m.cancelRun))
	mux.HandleFunc("POST /api/recovery/runs/{id}/rollback", noAI(m.rollbackRun))
	mux.HandleFunc("POST /api/recovery/runs/{id}/steps/{step}/complete", noAI(m.completeStep))
	mux.HandleFunc("POST /api/recovery/runs/{id}/steps/{step}/skip", noAI(m.skipStep))
	mux.HandleFunc("POST /api/recovery/runs/{id}/steps/{step}/retry", noAI(m.retryStep))
	mux.HandleFunc("POST /api/recovery/runs/{id}/steps/{step}/decide", noAI(m.decideStep))
	mux.HandleFunc("GET /api/recovery/production-credentials", noAI(m.getProductionCredentials))
	mux.HandleFunc("PUT /api/recovery/production-credentials", noAI(m.putProductionCredentials))
	mux.HandleFunc("GET /api/recovery/drill-targets", m.listDrillTargets)
	mux.HandleFunc("POST /api/recovery/drill-targets", noAI(m.saveDrillTarget))
	mux.HandleFunc("PUT /api/recovery/drill-targets/{id}", noAI(m.saveDrillTarget))
	mux.HandleFunc("GET /api/recovery/drill-schedules", m.listDrillSchedules)
	mux.HandleFunc("POST /api/recovery/drill-schedules", noAI(m.saveDrillSchedule))
	mux.HandleFunc("PUT /api/recovery/drill-schedules/{id}", noAI(m.saveDrillSchedule))
	mux.HandleFunc("GET /api/recovery/plans/{id}/drill-preview", m.drillPreview)
	mux.HandleFunc("POST /api/recovery/plans/{id}/drills", noAI(m.startDrill))
	mux.HandleFunc("GET /api/recovery/drill-results", m.drillResults)
	mux.HandleFunc("GET /api/recovery/reports/quarter", m.report)
	mux.HandleFunc("POST /api/recovery/reports/quarter/evidence", noAI(m.recordEvidence))
	mux.HandleFunc("GET /api/recovery/cutover-providers", m.listCutoverProviders)
	mux.HandleFunc("GET /api/recovery/cutover-providers/{id}/records", m.listCutoverRecords)
	mux.HandleFunc("POST /api/recovery/runs/{id}/steps/{step}/revert", noAI(m.revertStep))
	mux.HandleFunc("POST /api/recovery/plans/{id}/failback", noAI(m.failbackPlan))
}

// Settings say what Recovery judges and how strictly.
type Settings struct {
	// Kinds are the kinds of service in scope (Kinds).
	Kinds []string `json:"kinds"`
	// IntervalMinutes is how often facts are collected.
	IntervalMinutes int `json:"intervalMinutes"`
	// TestDays is how recent restore evidence must be.
	TestDays int `json:"testDays"`
	// AlertRPO and AlertUntested turn the alerts on.
	AlertRPO      bool `json:"alertRpo"`
	AlertUntested bool `json:"alertUntested"`
	// LocationSites maps the places copies are kept to their sites.
	LocationSites map[string]string `json:"locationSites"`
	// PublishApproval asks for an Approval before a plan is published, by
	// a member of ApprovalGroups (any approver when empty); SelfApproval
	// lets whoever asked approve it.
	PublishApproval bool     `json:"publishApproval"`
	ApprovalGroups  []string `json:"approvalGroups"`
	SelfApproval    bool     `json:"selfApproval"`
	// MaxPlans caps the plans kept, archived ones included.
	MaxPlans int `json:"maxPlans"`
	// RunApproval asks for an Approval (by ApprovalGroups) before a run
	// starts, unless it is started with break-glass.
	RunApproval bool `json:"runApproval"`
	// MaxActiveRuns caps the runs active at once.
	MaxActiveRuns int `json:"maxActiveRuns"`
	// NotifyRuns sends notifications when runs start, need someone and
	// finish.
	NotifyRuns bool `json:"notifyRuns"`
	// DrillTag is the Server tag that sets a Server apart for drills.
	DrillTag string `json:"drillTag"`
	// MaxDrillMinutes ends a drill that runs longer, and cleans it up.
	MaxDrillMinutes int `json:"maxDrillMinutes"`
	// NotifyDrills sends notifications when drills fail or leave leftovers.
	NotifyDrills bool `json:"notifyDrills"`
	// CutoverResolvers are the public DNS servers a cutover asks, from
	// outside, whether its change shows yet.
	CutoverResolvers []string  `json:"cutoverResolvers"`
	Version          int       `json:"version"`
	UpdatedBy        string    `json:"updatedBy"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

func defaultSettings() Settings {
	return Settings{Kinds: slices.Clone(Kinds), IntervalMinutes: 30, TestDays: 90, AlertRPO: true, AlertUntested: true,
		LocationSites: map[string]string{}, ApprovalGroups: []string{}, MaxPlans: 500, MaxActiveRuns: 20, NotifyRuns: true,
		DrillTag: "recovery-drill", MaxDrillMinutes: 240, NotifyDrills: true, CutoverResolvers: slices.Clone(defaultResolvers)}
}

// defaultResolvers are public DNS servers run by different organisations,
// so one cache does not decide what "outside" sees.
var defaultResolvers = []string{"1.1.1.1", "8.8.8.8", "9.9.9.9"}

// notPublic are address ranges that are not on the public internet, or
// that lead somewhere other than the address they name (translation and
// tunnel prefixes): shared address space, protocol assignments,
// documentation, benchmarking, reserved, NAT64, 6to4, Teredo, ORCHIDv2 and
// unique-local addresses.
var notPublic = func() []netip.Prefix {
	out := []netip.Prefix{}
	for _, p := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/32", "2001:2::/48", "2001:10::/28", "2001:20::/28",
		"2001:db8::/32", "2002::/16", "3fff::/20", "fc00::/7"} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}()

// publicAddress reports an address on the public internet that names
// itself: global unicast, not private, not mapped from IPv4, and outside
// every range in notPublic.
func publicAddress(a netip.Addr) bool {
	if a.Is4In6() || a.Zone() != "" || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() {
		return false
	}
	return !slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(a) })
}

// resolversValid checks the cutover resolvers: 1 to 5 public IP addresses.
func resolversValid(list []string) ([]string, error) {
	out := []string{}
	for _, v := range list {
		a, err := netip.ParseAddr(strings.TrimSpace(v))
		if err != nil || !publicAddress(a) {
			return nil, errors.New("Each cutover resolver is a public IP address")
		}
		if !slices.Contains(out, a.String()) {
			out = append(out, a.String())
		}
	}
	if len(out) < 1 || len(out) > 5 {
		return nil, errors.New("Check cutovers with 1 to 5 public DNS servers")
	}
	return out, nil
}

// settings reads a tenant's settings, or the defaults.
func (m *Module) settings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, tenantID int64) (Settings, error) {
	s := defaultSettings()
	var sites, resolvers []byte
	err := q.QueryRow(ctx, `SELECT kinds,interval_minutes,test_days,alert_rpo,alert_untested,location_sites,publish_approval,approval_groups,self_approval,
 max_plans,run_approval,max_active_runs,notify_runs,drill_tag,max_drill_minutes,notify_drills,cutover_resolvers,version,updated_by,updated_at FROM recovery_settings WHERE tenant_id=$1`, tenantID).Scan(&s.Kinds, &s.IntervalMinutes, &s.TestDays, &s.AlertRPO, &s.AlertUntested, &sites,
		&s.PublishApproval, &s.ApprovalGroups, &s.SelfApproval, &s.MaxPlans, &s.RunApproval, &s.MaxActiveRuns, &s.NotifyRuns, &s.DrillTag, &s.MaxDrillMinutes, &s.NotifyDrills, &resolvers, &s.Version, &s.UpdatedBy, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultSettings(), nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(sites, &s.LocationSites); err != nil || s.LocationSites == nil {
		s.LocationSites = map[string]string{}
	}
	if err := json.Unmarshal(resolvers, &s.CutoverResolvers); err != nil || len(s.CutoverResolvers) == 0 {
		s.CutoverResolvers = slices.Clone(defaultResolvers)
	}
	return s, nil
}

func (s Settings) rules() Rules {
	return Rules{TestDays: s.TestDays, LocationSites: s.LocationSites, StaleAfter: 3 * time.Duration(s.IntervalMinutes) * time.Minute}
}

// isAdmin reports whether the request's person is an administrator in
// their own right: a right that raised the request does not count.
func isAdmin(r *http.Request) bool {
	u := platform.CurrentUser(r)
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		return d.Role == "admin"
	}
	return u.Role == "admin"
}

// may reports whether the request's person is an administrator or holds
// one of the rights.
func (m *Module) may(r *http.Request, rights ...string) bool {
	if isAdmin(r) {
		return true
	}
	if m.HasRight == nil {
		return false
	}
	u := platform.CurrentUser(r)
	for _, right := range rights {
		if m.HasRight(r.Context(), u.ID, right) {
			return true
		}
	}
	return false
}

// seer is what the request's person may see.
func (m *Module) seer(r *http.Request) Seer {
	if m.Viewer != nil {
		u := platform.CurrentUser(r)
		if d, ok := platform.DelegationFrom(r.Context()); ok {
			u.Role = d.Role
		}
		return m.Viewer(r.Context(), u)
	}
	admin := isAdmin(r)
	return Seer{Admin: admin, Service: func(ServiceFacts) bool { return admin }, Protector: func(string, string) bool { return admin }}
}

// loadFacts reads a tenant's last collection; ok is false before the
// first.
func (m *Module) loadFacts(ctx context.Context, tenantID int64) (Facts, bool, error) {
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT facts FROM recovery_facts WHERE tenant_id=$1`, tenantID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Facts{Services: []ServiceFacts{}, Problems: []string{}, Locations: []Location{}}, false, nil
	}
	if err != nil {
		return Facts{}, false, err
	}
	var f Facts
	if err := json.Unmarshal(raw, &f); err != nil {
		return Facts{}, false, err
	}
	return f, true, nil
}

// objectives reads a tenant's objectives by service key.
func (m *Module) objectives(ctx context.Context, tenantID int64) (map[string]Objective, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,service_key,COALESCE(rto_minutes,0),COALESCE(rpo_minutes,0),site,notes,excluded,version,updated_by,updated_at
 FROM recovery_objectives WHERE tenant_id=$1`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Objective{}
	for rows.Next() {
		var o Objective
		if err := rows.Scan(&o.ID, &o.ServiceKey, &o.RTOMinutes, &o.RPOMinutes, &o.Site, &o.Notes, &o.Excluded, &o.Version, &o.UpdatedBy, &o.UpdatedAt); err != nil {
			return nil, err
		}
		out[o.ServiceKey] = o
	}
	return out, rows.Err()
}

// Counts are how many of the services a person can see are in each
// state.
type Counts struct {
	Services    int `json:"services"`
	Protected   int `json:"protected"`
	Partial     int `json:"partial"`
	None        int `json:"none"`
	Unknown     int `json:"unknown"`
	Stateless   int `json:"stateless"`
	Excluded    int `json:"excluded"`
	RPOBreached int `json:"rpoBreached"`
	RPONotSet   int `json:"rpoNotSet"`
	Untested    int `json:"untested"`
	SingleCopy  int `json:"singleCopy"`
	SameSite    int `json:"sameSite"`
}

// judged judges every service the seer may see: facts, objectives and
// rules in, one pass, so the cost grows with the number of services.
func judged(f Facts, objs map[string]Objective, r Rules, now time.Time, see Seer) ([]Judged, Readiness, Counts) {
	list := []Judged{}
	scored := []Judged{}
	var c Counts
	for _, s := range f.Services {
		if !see.Service(s) {
			continue
		}
		var o *Objective
		if v, ok := objs[s.Key]; ok {
			o = &v
		}
		j := Judge(s, o, r, f.CollectedAt, now)
		for i := range j.Protectors {
			p := &j.Protectors[i]
			if !see.Protector(p.permKind, p.permID) {
				p.ID, p.Name, p.Hidden = "", "", true
			}
		}
		list = append(list, j)
		c.Services++
		switch j.Protection {
		case "protected":
			c.Protected++
		case "partial":
			c.Partial++
		case "none":
			c.None++
		case Unknown:
			c.Unknown++
		case Stateless:
			c.Stateless++
		case Excluded:
			c.Excluded++
		}
		if j.Protection != Stateless && j.Protection != Excluded {
			scored = append(scored, j)
		}
		for _, fd := range j.Findings {
			switch fd.Code {
			case FindRPOBreach:
				c.RPOBreached++
			case FindNoObjective:
				c.RPONotSet++
			case FindUntested, FindTestStale:
				c.Untested++
			case FindSingleCopy:
				c.SingleCopy++
			case FindSameSite:
				c.SameSite++
			}
		}
	}
	sort.SliceStable(list, func(a, b int) bool {
		if list[a].Score != list[b].Score {
			return list[a].Score < list[b].Score
		}
		return strings.ToLower(list[a].Name) < strings.ToLower(list[b].Name)
	})
	return list, Score(scored), c
}

// Overview is the Recovery page's summary.
type Overview struct {
	Readiness   Readiness  `json:"readiness"`
	Counts      Counts     `json:"counts"`
	CollectedAt *time.Time `json:"collectedAt"`
	// Stale says the facts are too old to rely on: every service reads as
	// unknown until they are collected again.
	Stale    bool     `json:"stale"`
	Problems []string `json:"problems"`
	// Worst are the least ready services, at most ten.
	Worst []Judged `json:"worst"`
	// CanManage says the person may change objectives and evaluate now;
	// CanConfigure that they may change the settings.
	CanManage    bool `json:"canManage"`
	CanConfigure bool `json:"canConfigure"`
}

func (m *Module) view(r *http.Request) ([]Judged, Overview, error) {
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	s, err := m.settings(ctx, m.DB, t)
	if err != nil {
		return nil, Overview{}, err
	}
	f, ok, err := m.loadFacts(ctx, t)
	if err != nil {
		return nil, Overview{}, err
	}
	objs, err := m.objectives(ctx, t)
	if err != nil {
		return nil, Overview{}, err
	}
	now := m.now()
	list, ready, counts := judged(f, objs, s.rules(), now, m.seer(r))
	o := Overview{Readiness: ready, Counts: counts, Problems: f.Problems, Worst: []Judged{},
		CanManage: m.may(r, RightManage), CanConfigure: isAdmin(r)}
	if o.Problems == nil {
		o.Problems = []string{}
	}
	if ok {
		at := f.CollectedAt
		o.CollectedAt = &at
		o.Stale = now.Sub(at) > s.rules().StaleAfter
	}
	for _, j := range list {
		if len(o.Worst) == 10 {
			break
		}
		if j.Protection != Stateless && j.Protection != Excluded && j.Score < 100 {
			o.Worst = append(o.Worst, j)
		}
	}
	return list, o, nil
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery needs the Recovery view right")
		return
	}
	_, o, err := m.view(r)
	if err != nil {
		platform.Error(w, 500, "Could not load Recovery")
		return
	}
	platform.JSON(w, 200, o)
}

// ServiceList is every service a person may see, judged.
type ServiceList struct {
	Services    []Judged   `json:"services"`
	CollectedAt *time.Time `json:"collectedAt"`
	Stale       bool       `json:"stale"`
	CanManage   bool       `json:"canManage"`
}

func (m *Module) services(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery needs the Recovery view right")
		return
	}
	list, o, err := m.view(r)
	if err != nil {
		platform.Error(w, 500, "Could not load Recovery")
		return
	}
	platform.JSON(w, 200, ServiceList{Services: list, CollectedAt: o.CollectedAt, Stale: o.Stale, CanManage: o.CanManage})
}

// ObjectiveInput changes one service's objectives. Version is the
// objective's current version, 0 when it has none yet.
type ObjectiveInput struct {
	ServiceKey string `json:"serviceKey"`
	RTOMinutes int    `json:"rtoMinutes"`
	RPOMinutes int    `json:"rpoMinutes"`
	Site       string `json:"site"`
	Notes      string `json:"notes"`
	Excluded   bool   `json:"excluded"`
	Version    int    `json:"version"`
}

// ObjectivesInput changes the objectives of up to 500 services at once:
// all or none.
type ObjectivesInput struct {
	Items []ObjectiveInput `json:"items"`
}

// errConflict is an edit made against a version that changed.
var errConflict = errors.New("conflict")

// checkObjectives checks a change of objectives and answers a refused one. It
// returns the facts and the objectives as they are now.
func (m *Module) checkObjectives(w http.ResponseWriter, r *http.Request, in ObjectivesInput) (Facts, map[string]Objective, bool) {
	if len(in.Items) == 0 || len(in.Items) > 500 {
		platform.Error(w, 400, "Send 1 to 500 objectives")
		return Facts{}, nil, false
	}
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	facts, _, err := m.loadFacts(ctx, t)
	if err != nil {
		platform.Error(w, 500, "Could not save the objectives")
		return facts, nil, false
	}
	// Only services the person can see: any other key reads as not found,
	// whether or not it exists.
	see := m.seer(r)
	visible := map[string]bool{}
	for _, s := range facts.Services {
		if see.Service(s) {
			visible[s.Key] = true
		}
	}
	seen := map[string]bool{}
	for _, it := range in.Items {
		switch {
		case !visible[it.ServiceKey]:
			platform.Error(w, 404, "Service not found")
			return facts, nil, false
		case seen[it.ServiceKey]:
			platform.Error(w, 400, "A service is listed twice")
			return facts, nil, false
		case it.RTOMinutes < 0 || it.RTOMinutes > 525600 || it.RPOMinutes < 0 || it.RPOMinutes > 525600:
			platform.Error(w, 400, "RTO and RPO are 0 (not set) to 525600 minutes")
			return facts, nil, false
		case len(it.Site) > 100 || len(it.Notes) > 2000:
			platform.Error(w, 400, "Site is up to 100 characters and notes up to 2000")
			return facts, nil, false
		case it.Version < 0:
			platform.Error(w, 400, "Version is 0 or more")
			return facts, nil, false
		}
		seen[it.ServiceKey] = true
	}
	// Excluding a service and naming its site change how every service is
	// judged, so only administrators set them; others keep what is there.
	current, err := m.objectives(ctx, t)
	if err != nil {
		platform.Error(w, 500, "Could not save the objectives")
		return facts, nil, false
	}
	if !isAdmin(r) {
		for _, it := range in.Items {
			cur := current[it.ServiceKey]
			if it.Excluded != cur.Excluded || strings.TrimSpace(it.Site) != cur.Site {
				platform.Error(w, 403, "Only administrators exclude services or set their site")
				return facts, nil, false
			}
		}
	}
	return facts, current, true
}

func (m *Module) saveObjectives(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Changing recovery objectives needs the Recovery manage right")
		return
	}
	var in ObjectivesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	if _, _, ok := m.checkObjectives(w, r, in); !ok {
		return
	}
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the objectives")
		return
	}
	defer tx.Rollback(ctx)
	saved := []Objective{}
	for _, it := range in.Items {
		o, err := saveObjective(ctx, tx, t, it, u.Username, m.now())
		if errors.Is(err, errConflict) {
			platform.Error(w, 409, "Someone else changed the objectives of a service; reload and try again")
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not save the objectives")
			return
		}
		saved = append(saved, o)
	}
	keys := []string{}
	for _, it := range in.Items {
		keys = append(keys, it.ServiceKey)
	}
	if err := platform.AuditTx(ctx, tx, r, "recovery.objectives.update", "recovery", "success", nil, map[string]any{"services": keys, "count": len(keys)}); err != nil {
		platform.Error(w, 500, "Could not save the objectives")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the objectives")
		return
	}
	m.publish(ctx)
	platform.JSON(w, 200, map[string]any{"objectives": saved})
}

// saveObjective creates (version 0) or changes one objective, refusing a
// stale version.
func saveObjective(ctx context.Context, tx pgx.Tx, t int64, it ObjectiveInput, by string, now time.Time) (Objective, error) {
	o := Objective{ServiceKey: it.ServiceKey, RTOMinutes: it.RTOMinutes, RPOMinutes: it.RPOMinutes, Site: strings.TrimSpace(it.Site), Notes: it.Notes,
		Excluded: it.Excluded, UpdatedBy: by, UpdatedAt: now}
	var err error
	if it.Version == 0 {
		o.ID, o.Version = platform.ID(), 1
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `INSERT INTO recovery_objectives(id,tenant_id,service_key,rto_minutes,rpo_minutes,site,notes,excluded,version,updated_by,updated_at)
 VALUES($1,$2,$3,NULLIF($4,0),NULLIF($5,0),$6,$7,$8,1,$9,$10) ON CONFLICT (tenant_id,service_key) DO NOTHING`,
			o.ID, t, o.ServiceKey, o.RTOMinutes, o.RPOMinutes, o.Site, o.Notes, o.Excluded, by, now)
		if err == nil && tag.RowsAffected() == 0 {
			return o, errConflict
		}
		return o, err
	}
	err = tx.QueryRow(ctx, `UPDATE recovery_objectives SET rto_minutes=NULLIF($4,0),rpo_minutes=NULLIF($5,0),site=$6,notes=$7,excluded=$8,version=version+1,updated_by=$9,updated_at=$10
 WHERE tenant_id=$1 AND service_key=$2 AND version=$3 RETURNING id::text,version`, t, o.ServiceKey, it.Version, o.RTOMinutes, o.RPOMinutes, o.Site, o.Notes, o.Excluded, by, now).Scan(&o.ID, &o.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, errConflict
	}
	return o, err
}

func (m *Module) publish(ctx context.Context) {
	if m.Publish != nil {
		m.Publish(ctx, "/recovery")
	}
}

// evaluate collects the facts now.
func (m *Module) evaluate(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Evaluating needs the Recovery manage right")
		return
	}
	if !m.collecting.TryLock() {
		platform.Error(w, 409, "An evaluation is already running")
		return
	}
	defer m.collecting.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	f, err := m.run(ctx, int64(tenant.Of(r.Context())))
	if err != nil {
		platform.Error(w, 500, "Could not evaluate")
		return
	}
	platform.Audit(m.DB, r, "recovery.evaluate", "recovery", "success")
	platform.JSON(w, 200, map[string]any{"collectedAt": f.CollectedAt})
}

// run collects and stores one tenant's facts, then raises and resolves
// its alerts.
func (m *Module) run(ctx context.Context, t int64) (Facts, error) {
	s, err := m.settings(ctx, m.DB, t)
	if err != nil {
		return Facts{}, err
	}
	started := m.now()
	f, err := m.collect(ctx, t, s)
	if err != nil {
		return f, err
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return f, err
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO recovery_facts(tenant_id,collected_at,took_ms,facts) VALUES($1,$2,$3,$4)
 ON CONFLICT (tenant_id) DO UPDATE SET collected_at=EXCLUDED.collected_at,took_ms=EXCLUDED.took_ms,facts=EXCLUDED.facts`,
		t, f.CollectedAt, int(m.now().Sub(started).Milliseconds()), raw); err != nil {
		return f, err
	}
	objs, err := m.objectives(ctx, t)
	if err == nil {
		m.alert(ctx, f, objs, s)
	}
	m.publish(ctx)
	return f, nil
}

// Start collects facts on every interval, on the active Core. Recovery is
// closed inside tenants, so it collects for the platform tenant only.
func (m *Module) Start(ctx context.Context) {
	go func() {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			case <-m.wake:
			}
			t := int64(tenant.Platform)
			wait := 30 * time.Minute
			if s, err := m.settings(ctx, m.DB, t); err == nil {
				wait = time.Duration(s.IntervalMinutes) * time.Minute
			}
			if m.collecting.TryLock() {
				runCtx, cancel := context.WithTimeout(tenant.With(ctx, tenant.Platform), 10*time.Minute)
				_, _ = m.run(runCtx, t)
				cancel()
				m.collecting.Unlock()
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(wait)
		}
	}()
}

// alert raises an alert for each service in scope with an objective whose
// RPO is breached or whose data was never restore-tested (or not
// recently), and resolves the ones that cleared. What is unknown neither
// raises nor resolves: an offline Server does not clear an alert.
func (m *Module) alert(ctx context.Context, f Facts, objs map[string]Objective, s Settings) {
	if m.Raise == nil || m.Resolve == nil {
		return
	}
	open := map[string]bool{}
	if m.OpenAlerts != nil {
		for _, prefix := range []string{alerts.RecoveryRPOBreach + ":", alerts.RecoveryUntested + ":"} {
			keys, err := m.OpenAlerts(ctx, prefix)
			if err != nil {
				return
			}
			for _, k := range keys {
				open[k] = true
			}
		}
	}
	all := Seer{Admin: true, Service: func(ServiceFacts) bool { return true }, Protector: func(string, string) bool { return true }}
	list, _, _ := judged(f, objs, s.rules(), m.now(), all)
	byKey := map[string]ServiceFacts{}
	for _, sf := range f.Services {
		byKey[sf.Key] = sf
	}
	want := map[string]bool{}
	known := map[string]bool{}
	for _, j := range list {
		if j.Protection == Unknown {
			// Keep whatever is open about it.
			known[alerts.RecoveryRPOBreach+":"+j.Key] = false
			known[alerts.RecoveryUntested+":"+j.Key] = false
			continue
		}
		known[alerts.RecoveryRPOBreach+":"+j.Key] = true
		known[alerts.RecoveryUntested+":"+j.Key] = true
		if j.Objective == nil || j.Objective.Excluded || j.Protection == Stateless {
			continue
		}
		sf := byKey[j.Key]
		if s.AlertRPO && j.RPOStatus == "breached" {
			key := alerts.RecoveryRPOBreach + ":" + j.Key
			want[key] = true
			if !open[key] {
				_ = m.Raise(ctx, alertEvent(sf, key, alerts.RecoveryRPOBreach, findingOf(j, FindRPOBreach)))
			}
		}
		if s.AlertUntested && (j.TestStatus == "never" || j.TestStatus == "stale") {
			key := alerts.RecoveryUntested + ":" + j.Key
			want[key] = true
			if !open[key] {
				msg := findingOf(j, FindUntested)
				if msg == "" {
					msg = findingOf(j, FindTestStale)
				}
				_ = m.Raise(ctx, alertEvent(sf, key, alerts.RecoveryUntested, msg))
			}
		}
	}
	for key := range open {
		if want[key] {
			continue
		}
		// Resolved only when the service was judged and the condition
		// cleared, or the service is gone from the facts altogether.
		k, seen := known[key]
		if seen && !k {
			continue
		}
		_ = m.Resolve(ctx, key, "Cleared")
	}
}

func findingOf(j Judged, code string) string {
	for _, f := range j.Findings {
		if f.Code == code {
			return f.Message
		}
	}
	return ""
}

// alertEvent describes a Recovery alert. Alerts are scoped by Server and
// stack, so only Servers and stacks are named; for other kinds the alert
// says what kind of service it is and the page shows which, to those who
// may see it.
func alertEvent(s ServiceFacts, key, typ, message string) alerts.Event {
	e := alerts.Event{Key: key, Type: typ, Level: "warning", EnvironmentID: s.ServerID, Message: message,
		Details: map[string]string{"link": "#Recovery%20objectives"}}
	what := map[string]string{"server": "Server", "stack": "Stack", "database": "A database", "proxmox-guest": "A Proxmox guest", "k8s-namespace": "A Kubernetes namespace"}[s.Kind]
	named := s.Kind == "server" || s.Kind == "stack"
	if named {
		what += " " + s.Name
		e.ResourceName = s.Name
	}
	switch s.Kind {
	case "server":
		e.ResourceKind, e.ResourceID = "environment", s.PermID
	case "stack":
		e.ResourceKind, e.ResourceID = "stack", s.PermID
	}
	if typ == alerts.RecoveryRPOBreach {
		e.Title = what + " is past its recovery point objective"
	} else {
		e.Title = what + " has no recent restore test"
	}
	if !named {
		e.Message = "Open Recovery Objectives to see which service and why."
	}
	return e
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !isAdmin(r) {
		platform.Error(w, 403, "Recovery settings need an administrator")
		return
	}
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	s, err := m.settings(ctx, m.DB, t)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	f, _, err := m.loadFacts(ctx, t)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	if f.Locations == nil {
		f.Locations = []Location{}
	}
	platform.JSON(w, 200, map[string]any{"settings": s, "locations": f.Locations, "kinds": Kinds, "approvals": m.OpenApproval != nil})
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !isAdmin(r) {
		platform.Error(w, 403, "Recovery settings need an administrator")
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Kinds) == 0 {
		platform.Error(w, 400, "Pick at least one kind of service to judge")
		return
	}
	for _, k := range in.Kinds {
		if !slices.Contains(Kinds, k) {
			platform.Error(w, 400, "Unknown kind of service: "+k)
			return
		}
	}
	slices.Sort(in.Kinds)
	in.Kinds = slices.Compact(in.Kinds)
	// Clients from before drills send no drill settings: they keep the
	// defaults.
	if in.DrillTag == "" {
		in.DrillTag = "recovery-drill"
	}
	if in.MaxDrillMinutes == 0 {
		in.MaxDrillMinutes = 240
	}
	// Clients from before cutovers send no resolvers: they keep the
	// defaults.
	if in.CutoverResolvers == nil {
		in.CutoverResolvers = slices.Clone(defaultResolvers)
	}
	resolvers, err := resolversValid(in.CutoverResolvers)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.CutoverResolvers = resolvers
	switch {
	case in.IntervalMinutes < 5 || in.IntervalMinutes > 1440:
		platform.Error(w, 400, "The interval is 5 to 1440 minutes")
		return
	case in.TestDays < 1 || in.TestDays > 3650:
		platform.Error(w, 400, "Restore tests are recent for 1 to 3650 days")
		return
	case len(in.LocationSites) > 1000:
		platform.Error(w, 400, "Too many sites")
		return
	case in.MaxPlans < 1 || in.MaxPlans > 10000:
		platform.Error(w, 400, "Keep 1 to 10000 plans")
		return
	case in.MaxActiveRuns < 1 || in.MaxActiveRuns > 200:
		platform.Error(w, 400, "Allow 1 to 200 active runs")
		return
	case !drillTagValid(in.DrillTag):
		platform.Error(w, 400, "The drill tag is 1 to 100 letters, digits, dots, dashes or underscores")
		return
	case in.MaxDrillMinutes < 10 || in.MaxDrillMinutes > 2880:
		platform.Error(w, 400, "A drill may run 10 to 2880 minutes")
		return
	}
	sites := map[string]string{}
	for k, v := range in.LocationSites {
		v = strings.TrimSpace(v)
		if len(k) > 300 || len(v) > 100 {
			platform.Error(w, 400, "A site is up to 100 characters")
			return
		}
		if v != "" {
			sites[k] = v
		}
	}
	groups, err := approvalGroupsValid(in.ApprovalGroups)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.ApprovalGroups = groups
	if (in.PublishApproval || in.RunApproval) && m.OpenApproval == nil {
		platform.Error(w, 400, "Approvals are not available in this edition")
		return
	}
	if len(groups) > 0 && m.CheckApprovalGroups != nil {
		if err := m.CheckApprovalGroups(r.Context(), groups); err != nil {
			platform.Error(w, 400, "Approver groups: "+err.Error())
			return
		}
	}
	raw, _ := json.Marshal(sites)
	rawResolvers, _ := json.Marshal(in.CutoverResolvers)
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	defer tx.Rollback(ctx)
	before, err := m.settings(ctx, tx, t)
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "Someone else changed the settings; reload and try again")
		return
	}
	var version int
	err = tx.QueryRow(ctx, `INSERT INTO recovery_settings(tenant_id,kinds,interval_minutes,test_days,alert_rpo,alert_untested,location_sites,
 publish_approval,approval_groups,self_approval,max_plans,run_approval,max_active_runs,notify_runs,drill_tag,max_drill_minutes,notify_drills,cutover_resolvers,version,updated_by,updated_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,1,$8,$9)
 ON CONFLICT (tenant_id) DO UPDATE SET kinds=EXCLUDED.kinds,interval_minutes=EXCLUDED.interval_minutes,test_days=EXCLUDED.test_days,alert_rpo=EXCLUDED.alert_rpo,
 alert_untested=EXCLUDED.alert_untested,location_sites=EXCLUDED.location_sites,publish_approval=EXCLUDED.publish_approval,
 approval_groups=EXCLUDED.approval_groups,self_approval=EXCLUDED.self_approval,max_plans=EXCLUDED.max_plans,
 run_approval=EXCLUDED.run_approval,max_active_runs=EXCLUDED.max_active_runs,notify_runs=EXCLUDED.notify_runs,
 drill_tag=EXCLUDED.drill_tag,max_drill_minutes=EXCLUDED.max_drill_minutes,notify_drills=EXCLUDED.notify_drills,cutover_resolvers=EXCLUDED.cutover_resolvers,
 version=recovery_settings.version+1,updated_by=EXCLUDED.updated_by,updated_at=EXCLUDED.updated_at
 WHERE recovery_settings.version=$10 RETURNING version`,
		t, in.Kinds, in.IntervalMinutes, in.TestDays, in.AlertRPO, in.AlertUntested, raw, u.Username, m.now(), in.Version,
		in.PublishApproval, in.ApprovalGroups, in.SelfApproval, in.MaxPlans, in.RunApproval, in.MaxActiveRuns, in.NotifyRuns, in.DrillTag, in.MaxDrillMinutes, in.NotifyDrills, rawResolvers).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "Someone else changed the settings; reload and try again")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	after := in
	after.LocationSites, after.Version = sites, version
	if err := platform.AuditTx(ctx, tx, r, "recovery.settings.update", "recovery", "success", before, after); err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	m.publish(ctx)
	s, _ := m.settings(ctx, m.DB, t)
	platform.JSON(w, 200, s)
}
