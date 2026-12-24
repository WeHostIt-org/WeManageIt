// Package compliance scores assets against hardening benchmarks and
// policies written in CEL, detects configuration drift, enforces policies
// at admission, records waivers with owners and expiry dates, remediates
// through reviewed plans and produces auditor reports (see
// docs/design/compliance-drift.md).
package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Module is the compliance and drift module.
type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Jobs         *jobs.Module
	Environments *environments.Module

	// Facts asks a server's agent for facts (agents.Module.Facts).
	Facts func(ctx context.Context, agent string, in agentprotocol.FactsRequest) (agentprotocol.Facts, error)
	// Tool runs Lynis, OpenSCAP or kube-bench through an agent started with
	// -compliance-tools (agents.Module.ComplianceTool).
	Tool func(ctx context.Context, agent string, in agentprotocol.ComplianceToolRequest) (agentprotocol.ComplianceToolResult, error)
	// Cluster reads cluster facts and runs kube-bench through a cluster
	// connection; nil disables cluster checks.
	Cluster Cluster
	// Stacks lists saved stacks and their running containers for drift and
	// inputs; GitOps plans syncs read-only.
	Stacks StackSource
	// Swarms reads what the connected Swarms run.
	Swarms func(ctx context.Context) ([]RunningSwarm, error)
	GitOps GitOpsSource
	// GitStacks checks Git Stacks against their repository (the git
	// module); nil leaves the git-stack detector out.
	GitStacks GitStackSource
	// Fleets reads fleet governance reports (findings and drift) and rules.
	Fleets FleetSource
	// Backups reports an asset's backup coverage for the asset subject
	// (protected, unverified, stale, unprotected or stateless).
	Backups func(ctx context.Context, environmentID, kind, target string) (string, error)
	// ImageVulns summarizes an image's open vulnerabilities (critical,
	// high, kev); AssetVulns a server's (overdue, critical).
	ImageVulns func(ctx context.Context, environmentID, image string) (map[string]any, error)
	AssetVulns func(ctx context.Context, environmentID string) (map[string]any, error)
	// Inventory describes assets (name, owner, project, stage, criticality,
	// tags) from the service map and inventory; nil falls back to Core's own
	// modules and resource metadata.
	Inventory func(ctx context.Context, key string) (AssetInfo, bool)
	// PluginBundles lists the installed plugins' checks and benchmarks,
	// and PluginFacts asks a plugin for a fact family about an asset
	// (plugin API 6 item 51, plugins.go); nil leaves plugin checks out.
	PluginBundles func(ctx context.Context) ([]PluginBundle, error)
	PluginFacts   func(ctx context.Context, plugin, family, assetKey string) (any, error)
	// Endpoints discovers TLS endpoints from routes, websites, monitors and
	// Core; Probe dials an endpoint through the probe guard.
	Endpoints func(ctx context.Context) ([]DiscoveredEndpoint, error)
	Probe     func(ctx context.Context, host string, port int, internal bool) (TLSObservation, error)
	// OpenApproval opens an approval; Alerts raises and resolves
	// compliance alerts.
	OpenApproval func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	Raise        func(ctx context.Context, key, level, envID, kind, id, name, title, message string, details map[string]string) error
	Resolve      func(ctx context.Context, key, message string) error
	// AlertEvent records a one-time compliance alert (a blocked change).
	AlertEvent func(ctx context.Context, key, level, envID, title, message string, details map[string]string) error
	// Procedure and Action prepare a remediation step's run; Reconcile runs
	// a Core reconcile action (stack redeploy, GitOps apply, sync now).
	Procedure func(ctx context.Context, id string) (jobs.Prepared, error)
	Action    func(ctx context.Context, id string, args map[string]any) (jobs.Prepared, error)
	Reconcile func(ctx context.Context, kind, target string, out io.Writer) error
	// Notify delivers reports and waiver reminders to the Alerters.
	Notify func(ctx context.Context, key, title, message string) error
	// Window says whether a maintenance window is open now (vulnerability
	// policy windows), for plans run in the next window.
	Window func(ctx context.Context, environmentID string) (bool, error)

	// FindProcedure finds an installed Procedure for a fix binding (a
	// starter name such as builtin/harden-sshd, or an ID).
	FindProcedure func(ctx context.Context, name string) (id, display string, ok bool)
	// InstanceName names the instance on reports.
	InstanceName func(ctx context.Context) string

	// HasRight and StepUp serve deploy policies (deploy_http.go): who may
	// write them, and the recent sign-in an override needs.
	HasRight func(ctx context.Context, userID, right string) bool
	StepUp   func(w http.ResponseWriter, r *http.Request) bool

	Now func() time.Time

	mu    sync.Mutex
	cache map[string]compiled
	wake  chan struct{}
}

// New applies the module's schema.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.compliance.schema'))`); err != nil {
		return nil, err
	}
	for i, ddl := range []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7} {
		version := i + 1
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='compliance' AND version=$1)`, version).Scan(&applied); err != nil {
			return nil, err
		}
		if !applied {
			if _, err = tx.Exec(ctx, ddl); err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('compliance',$1)`, version); err != nil {
				return nil, err
			}
		}
	}
	if err = loadCatalog(ctx, tx); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Jobs: queue, cache: map[string]compiled{}, wake: make(chan struct{}, 1)}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Signal asks the background loop to look for due work now (an asset
// changed, a deploy finished).
func (m *Module) Signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Register adds the module's routes and job kinds.
func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("compliance.scan", m.executeScan)
	m.Jobs.Handle("compliance.evaluate", m.executeEvaluate)
	m.Jobs.Handle("compliance.drift", m.executeDrift)
	m.Jobs.Handle("compliance.remediate", m.executeRemediation)
	m.Jobs.Handle("compliance.dryrun", m.executeDryRun)
	m.Jobs.Handle("compliance.deploy", m.executeDeploy)
	m.registerDeploy(mux)

	mux.HandleFunc("GET /api/compliance/overview", m.overview)
	mux.HandleFunc("GET /api/compliance/scores", m.scores)
	mux.HandleFunc("GET /api/compliance/assets/{asset}", m.asset)
	mux.HandleFunc("GET /api/compliance/frameworks", m.frameworks)
	mux.HandleFunc("GET /api/compliance/frameworks/{id}", m.framework)
	mux.HandleFunc("PUT /api/compliance/frameworks/{id}", m.importFramework)
	mux.HandleFunc("DELETE /api/compliance/frameworks/{id}", m.removeFramework)
	mux.HandleFunc("PUT /api/compliance/frameworks/{id}/controls/{control}/evidence", m.manualEvidence)
	mux.HandleFunc("GET /api/compliance/checks", m.checks)
	mux.HandleFunc("GET /api/compliance/benchmarks", m.benchmarks)
	mux.HandleFunc("GET /api/compliance/assignments", m.assignments)
	mux.HandleFunc("POST /api/compliance/assignments", m.createAssignment)
	mux.HandleFunc("POST /api/compliance/assignments/review", m.reviewAssignment)
	mux.HandleFunc("PUT /api/compliance/assignments/{id}", m.updateAssignment)
	mux.HandleFunc("DELETE /api/compliance/assignments/{id}", m.removeAssignment)
	mux.HandleFunc("POST /api/compliance/scans", m.scanNow)
	mux.HandleFunc("POST /api/compliance/scans/review", m.reviewScan)
	mux.HandleFunc("GET /api/compliance/scans", m.scans)
	mux.HandleFunc("GET /api/compliance/scans/{id}", m.scan)
	mux.HandleFunc("GET /api/compliance/scans/{id}/raw", m.scanRaw)
	mux.HandleFunc("GET /api/compliance/findings", m.findings)
	mux.HandleFunc("GET /api/compliance/findings/{id}", m.finding)

	mux.HandleFunc("GET /api/compliance/policies", m.policies)
	mux.HandleFunc("POST /api/compliance/policies", m.createPolicy)
	mux.HandleFunc("GET /api/compliance/policies/templates", m.templatesList)
	mux.HandleFunc("POST /api/compliance/policies/test", m.testPolicy)
	mux.HandleFunc("POST /api/compliance/policies/convert", m.convertPolicies)
	mux.HandleFunc("GET /api/compliance/policies/{id}", m.policy)
	mux.HandleFunc("PUT /api/compliance/policies/{id}", m.updatePolicy)
	mux.HandleFunc("DELETE /api/compliance/policies/{id}", m.removePolicy)
	mux.HandleFunc("GET /api/compliance/admissions", m.admissions)

	mux.HandleFunc("GET /api/compliance/waivers", m.waivers)
	mux.HandleFunc("POST /api/compliance/waivers", m.requestWaiver)
	mux.HandleFunc("POST /api/compliance/waivers/review", m.reviewWaiver)
	mux.HandleFunc("GET /api/compliance/waivers/{id}/review", m.waiverReview)
	mux.HandleFunc("POST /api/compliance/waivers/{id}/renew", m.renewWaiver)
	mux.HandleFunc("POST /api/compliance/waivers/{id}/decision", m.decideWaiver)
	mux.HandleFunc("DELETE /api/compliance/waivers/{id}", m.revokeWaiver)

	mux.HandleFunc("GET /api/compliance/drift", m.driftList)
	mux.HandleFunc("POST /api/compliance/drift/check", m.driftCheck)
	mux.HandleFunc("GET /api/stacks/{id}/drift", m.stackDriftSummary)
	mux.HandleFunc("POST /api/stacks/{id}/drift/check", m.stackDriftCheck)
	mux.HandleFunc("GET /api/compliance/baselines", m.baselines)
	mux.HandleFunc("POST /api/compliance/baselines", m.createBaseline)
	mux.HandleFunc("POST /api/compliance/baselines/{id}/approve", m.approveBaseline)
	mux.HandleFunc("POST /api/compliance/baselines/{id}/accept", m.acceptBaseline)
	mux.HandleFunc("DELETE /api/compliance/baselines/{id}", m.removeBaseline)

	mux.HandleFunc("GET /api/compliance/endpoints", m.endpoints)
	mux.HandleFunc("POST /api/compliance/endpoints", m.addEndpoint)
	mux.HandleFunc("DELETE /api/compliance/endpoints/{id}", m.removeEndpoint)

	mux.HandleFunc("POST /api/compliance/plans", m.createPlan)
	mux.HandleFunc("POST /api/compliance/plans/review", m.reviewPlan)
	mux.HandleFunc("GET /api/compliance/plans/{id}/review", m.planReview)
	mux.HandleFunc("GET /api/compliance/plans", m.plans)
	mux.HandleFunc("GET /api/compliance/plans/{id}", m.plan)
	mux.HandleFunc("POST /api/compliance/plans/{id}/dry-run", m.dryRun)
	mux.HandleFunc("POST /api/compliance/plans/{id}/approval", m.requestPlanApproval)
	mux.HandleFunc("POST /api/compliance/plans/{id}/run", m.runPlan)
	mux.HandleFunc("DELETE /api/compliance/plans/{id}", m.removePlan)

	mux.HandleFunc("GET /api/compliance/reports", m.reportList)
	mux.HandleFunc("GET /api/compliance/reports/{kind}", m.report)
	mux.HandleFunc("GET /api/compliance/settings", m.getSettings)
	mux.HandleFunc("PUT /api/compliance/settings", m.saveSettings)
}

func reader(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "viewer", "operator", "admin")
}

func operator(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "operator", "admin")
}

func admin(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "admin")
}

// jsonb marshals v for a jsonb column, never as null.
func jsonb(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return []byte("{}")
	}
	return b
}

var errNotFound = errors.New("not found")
