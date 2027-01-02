package versions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/selfupgrade"
)

// In-app upgrades: when Core or an agent runs the :latest image, an
// administrator upgrades it from Settings → Versions. Each upgrade is a row
// in version_upgrades with its stage and log, which the progress page reads.
//
// Daily release checks are on by default (auto_check_set records that an
// administrator chose otherwise).
const upgradeSchema = `CREATE TABLE IF NOT EXISTS version_upgrades(id uuid PRIMARY KEY,kind text NOT NULL CHECK(kind IN ('core','agent')),target text NOT NULL,
 name text NOT NULL DEFAULT '',from_version text NOT NULL DEFAULT '',to_version text NOT NULL DEFAULT '',status text NOT NULL DEFAULT 'running',
 stage text NOT NULL DEFAULT 'queued',detail text NOT NULL DEFAULT '',log text NOT NULL DEFAULT '',requested_by text NOT NULL DEFAULT '',
 started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz);
CREATE INDEX IF NOT EXISTS version_upgrades_recent ON version_upgrades(kind,started_at DESC);
ALTER TABLE version_settings ADD COLUMN IF NOT EXISTS auto_check_set boolean NOT NULL DEFAULT false;
ALTER TABLE version_settings ADD COLUMN IF NOT EXISTS manifest text NOT NULL DEFAULT '';
ALTER TABLE version_settings ADD COLUMN IF NOT EXISTS manifest_signature text NOT NULL DEFAULT '';
UPDATE version_settings SET auto_check=true WHERE NOT auto_check_set AND NOT auto_check AND feed<>'';`

// noEnvironment matches only registries that apply everywhere, for Core's
// own pull.
const noEnvironment = "00000000-0000-0000-0000-000000000000"

// Upgrade is one in-app upgrade of Core or an agent. Status is running,
// succeeded, failed, rolled-back (the new version did not become healthy and
// the previous one runs again) or skipped. Stage is queued, backup, pull,
// restart, reconnect (agents) or done.
type Upgrade struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Target     string     `json:"target"`
	Name       string     `json:"name"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	Status     string     `json:"status"`
	Stage      string     `json:"stage"`
	Detail     string     `json:"detail"`
	Log        string     `json:"log"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

// UpgradesStarted lists the agent upgrades queued, in the order they run.
type UpgradesStarted struct {
	Upgrades []Upgrade `json:"upgrades"`
}

// Eligibility says whether Core or an agent can be upgraded from here.
type Eligibility struct {
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason"`
	Image    string `json:"image"`
	// Method is how an agent upgrades: container (its image is replaced)
	// or native (the system service replaces its binary).
	Method string `json:"method,omitempty"`
	// Valkey, for Core, says that the upgrade also adds a Valkey container
	// (Core requires one) and where, for the confirmation; empty when Core
	// already has Valkey.
	Valkey string `json:"valkey,omitempty"`
}

// upgrades holds what in-app upgrades need besides the database.
type upgrades struct {
	Jobs         *jobs.Module
	Environments *environments.Module
	// RegistryAuth resolves pull credentials (the Registries module's).
	RegistryAuth func(ctx context.Context, environmentID, image string) (string, string, error)
	// AgentDir holds the agent binaries Core serves (AGENT_DIR); native
	// upgrades send them. NativeUpgrade asks a systemd agent to replace
	// its binary (the agents module's NativeUpgrade).
	AgentDir      string
	NativeUpgrade func(ctx context.Context, id string, upgrade agentprotocol.NativeUpgrade, binary string, out io.Writer) error
	// Socket is Core's Docker socket.
	Socket string

	mu      sync.Mutex
	busy    bool
	core    Eligibility
	coreAt  time.Time
	started time.Time
}

const upgradeColumns = `id::text,kind,target,name,from_version,to_version,status,stage,detail,log,started_at,finished_at`

func scanUpgrade(row pgx.Row) (Upgrade, error) {
	var u Upgrade
	err := row.Scan(&u.ID, &u.Kind, &u.Target, &u.Name, &u.From, &u.To, &u.Status, &u.Stage, &u.Detail, &u.Log, &u.StartedAt, &u.FinishedAt)
	return u, err
}

func (m *Module) registerUpgrades(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/versions/upgrade/core", m.upgradeCoreNow)
	mux.HandleFunc("POST /api/versions/upgrade/agents", m.upgradeAgentsNow)
	mux.HandleFunc("GET /api/versions/upgrades/{id}", m.getUpgrade)
}

func (m *Module) socket() string {
	if m.Socket != "" {
		return m.Socket
	}
	return "/var/run/docker.sock"
}

func (m *Module) localEngine(ctx context.Context) (*containers.Engine, error) {
	return containers.NewEngine(ctx, environments.Environment{Name: "Core", Endpoint: "unix://" + m.socket()}, nil)
}

// coreEligibility checks, at most once a minute unless fresh, whether Core
// runs in a container on :latest that it can replace.
func (m *Module) coreEligibility(ctx context.Context, fresh bool) (Eligibility, selfupgrade.Target) {
	// A process-wide cache of platform settings: filled as the platform, so a
	// request confined to a tenant never fills it (docs/TENANCY.md, Caches).
	ctx = tenant.AsPlatform(ctx)
	m.mu.Lock()
	if !fresh && time.Since(m.coreAt) < time.Minute {
		defer m.mu.Unlock()
		return m.core, selfupgrade.Target{}
	}
	m.mu.Unlock()
	out, target := func() (Eligibility, selfupgrade.Target) {
		id := selfupgrade.OwnContainer()
		if id == "" {
			return Eligibility{Reason: "Core does not run in a container; upgrade it where it is installed"}, selfupgrade.Target{}
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		e, err := m.localEngine(ctx)
		if err != nil {
			return Eligibility{Reason: "Core cannot reach Docker at " + m.socket() + "; mount the socket to upgrade from here"}, selfupgrade.Target{}
		}
		defer e.Close()
		t, err := selfupgrade.Inspect(ctx, e, id)
		if err != nil {
			return Eligibility{Reason: "Core cannot read its own container: " + err.Error()}, selfupgrade.Target{}
		}
		ok, reason := selfupgrade.Eligible(t.Image)
		if ok && t.SocketSource == "" {
			ok, reason = false, "Core's container has no Docker socket mounted"
		}
		valkey := ""
		if ok {
			// Core requires Valkey: the upgrade adds one where it can and
			// refuses up front where it cannot (Swarm, Kubernetes, host
			// networking).
			c, err := selfupgrade.InspectCore(ctx, e, id)
			if err == nil {
				valkey, err = valkeyPreflight(c)
			}
			if err != nil {
				ok, reason, valkey = false, err.Error(), ""
			}
		}
		return Eligibility{Eligible: ok, Reason: reason, Image: t.Image, Valkey: valkey}, t
	}()
	m.mu.Lock()
	m.core, m.coreAt = out, time.Now()
	m.mu.Unlock()
	return out, target
}

// agentEligibility judges an agent from what it reports. Agents from before
// in-app upgrades report no container; they are checked when upgraded.
// Agents that run as the wemanageit-agent system service upgrade their
// binary themselves (native upgrades).
func agentEligibility(kind, container, image, install string) Eligibility {
	switch {
	case kind == "kubernetes":
		return Eligibility{Reason: "Upgrade a Kubernetes agent with its Helm chart or manifest"}
	case install == agentprotocol.InstallSystemd || install == agentprotocol.InstallWindows:
		return Eligibility{Eligible: true, Method: "native"}
	case container == "none":
		return Eligibility{Reason: "This agent does not run in a container, and it is either from before in-app upgrades of system services or not the wemanageit-agent service; upgrade it on the server with install.sh --upgrade"}
	case container == "":
		return Eligibility{Eligible: true}
	}
	ok, reason := selfupgrade.Eligible(image)
	return Eligibility{Eligible: ok, Reason: reason, Image: image, Method: "container"}
}

// recentUpgrades adds the latest Core upgrade and each agent's to o, while
// running or for an hour after.
func (m *Module) recentUpgrades(ctx context.Context, o *Overview) error {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (kind,target) `+upgradeColumns+` FROM version_upgrades
 WHERE status='running' OR finished_at>now()-interval '1 hour' ORDER BY kind,target,started_at DESC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	agents := map[string]*Upgrade{}
	for rows.Next() {
		u, err := scanUpgrade(rows)
		if err != nil {
			return err
		}
		u.Log = ""
		if u.Kind == "core" {
			if o.Upgrade == nil || u.StartedAt.After(o.Upgrade.StartedAt) {
				o.Upgrade = &u
			}
		} else {
			agents[u.Target] = &u
		}
	}
	for i := range o.Agents {
		o.Agents[i].LastUpgrade = agents[o.Agents[i].ID]
	}
	return rows.Err()
}

func (m *Module) getUpgrade(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	u, err := scanUpgrade(m.DB.QueryRow(r.Context(), `SELECT `+upgradeColumns+` FROM version_upgrades WHERE id::text=$1`, r.PathValue("id")))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Upgrade not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the upgrade")
		return
	}
	platform.JSON(w, 200, u)
}

// claim marks an upgrade as running so only one runs at a time.
func (m *Module) claim() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy {
		return false
	}
	m.busy = true
	return true
}

func (m *Module) release() {
	m.mu.Lock()
	m.busy = false
	m.mu.Unlock()
}

func (m *Module) running(ctx context.Context) bool {
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM version_upgrades WHERE status='running' AND started_at>now()-interval '30 minutes'`).Scan(&n)
	return n > 0
}

func (m *Module) insertUpgrade(ctx context.Context, u Upgrade, by string) (Upgrade, error) {
	return scanUpgrade(m.DB.QueryRow(ctx, `INSERT INTO version_upgrades(id,kind,target,name,from_version,to_version,requested_by) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+upgradeColumns,
		platform.ID(), u.Kind, u.Target, u.Name, u.From, u.To, by))
}

func (m *Module) stage(id, stage string) {
	_, _ = m.DB.Exec(context.Background(), `UPDATE version_upgrades SET stage=$2 WHERE id=$1`, id, stage)
}

func (m *Module) finish(id, status, detail string) {
	_, _ = m.DB.Exec(context.Background(), `UPDATE version_upgrades SET status=$2,detail=$3,stage='done',finished_at=now() WHERE id=$1 AND status IN ('running')`, id, status, detail)
}

// upgradeLog appends an upgrade's output to its row.
type upgradeLog struct {
	m  *Module
	id string
}

func (l upgradeLog) Write(p []byte) (int, error) {
	_, err := l.m.DB.Exec(context.Background(), `UPDATE version_upgrades SET log=right(log||$2,65536) WHERE id=$1`, l.id, string(p))
	return len(p), err
}

func (m *Module) upgradeCoreNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Backup bool `json:"backup"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	o, err := m.read(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load versions")
		return
	}
	if o.Update != "available" {
		platform.Error(w, 409, "No newer release is known; check for one first")
		return
	}
	eligible, target := m.coreEligibility(r.Context(), true)
	if !eligible.Eligible {
		platform.Error(w, 409, eligible.Reason)
		return
	}
	want, err := m.signedImage(r.Context(), m.serverImage(), o.Latest.Version)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	// Restarting Core stops a remediation run in the middle of a step on a
	// Server: wait for it, or cancel it, first.
	if n := remediationRuns(r.Context(), m.DB); n > 0 {
		platform.Error(w, 409, fmt.Sprintf("%d vulnerability remediation runs are changing Servers now. Upgrading restarts Core, which stops a run in the middle of its step; wait until they finish, or cancel them under Vulnerabilities, then upgrade", n))
		return
	}
	if !m.claim() {
		platform.Error(w, 409, "An upgrade is already running")
		return
	}
	if m.running(r.Context()) {
		m.release()
		platform.Error(w, 409, "An upgrade is already running")
		return
	}
	u, err := m.insertUpgrade(r.Context(), Upgrade{Kind: "core", Target: target.ID, Name: "Core", From: m.Current, To: o.Latest.Version}, platform.CurrentUser(r).Username)
	if err != nil {
		m.release()
		platform.Error(w, 500, "Could not start the upgrade")
		return
	}
	platform.Audit(m.DB, r, "versions.upgrade", "core", "started")
	go func() {
		defer m.release()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if eligible.Valkey != "" {
			fmt.Fprintln(upgradeLog{m, u.ID}, eligible.Valkey)
		}
		if err := m.upgradeCore(ctx, u, target, want, in.Backup); err != nil {
			m.finish(u.ID, "failed", err.Error())
		}
	}()
	platform.JSON(w, 202, u)
}

// remediationRuns counts the vulnerability remediation runs whose
// execution is pending or running now, on every tenant: 0 where they cannot
// be read (no Vulnerabilities module), so it never blocks an upgrade it
// cannot judge.
func remediationRuns(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) int {
	var n int
	if db.QueryRow(tenant.AsPlatform(ctx), `SELECT count(*) FROM vuln_runs r JOIN jobs j ON j.id=r.job_id WHERE r.status IN ('queued','running') AND j.state IN ('pending','running')`).Scan(&n) != nil {
		return 0
	}
	return n
}

// upgradeCore backs up the database when asked, pulls the new image and
// starts the helper, which replaces Core. The new Core records the outcome
// (reconcile).
func (m *Module) upgradeCore(ctx context.Context, u Upgrade, t selfupgrade.Target, want ManifestImage, backup bool) error {
	out := upgradeLog{m, u.ID}
	if backup {
		m.stage(u.ID, "backup")
		fmt.Fprintln(out, "Backing up the Core database.")
		p, err := jobs.Prepare("database.backup", "database-backup", "Back up the Core database before upgrading", map[string]string{"trigger": "upgrade"})
		if err == nil {
			err = m.Jobs.RunNow(ctx, p, out)
		}
		if err != nil {
			return fmt.Errorf("The database backup failed, so Core was not upgraded: %w", err)
		}
	}
	m.stage(u.ID, "pull")
	e, err := m.localEngine(ctx)
	if err != nil {
		return err
	}
	defer e.Close()
	newVersion := u.To
	if c, ok := Compare(newVersion, m.Current); !ok || c <= 0 {
		return fmt.Errorf("The signed release %s is not newer than Core's %s", newVersion, m.Current)
	}
	newID, err := m.pull(ctx, e, noEnvironment, t, want, newVersion, out)
	if err != nil {
		return err
	}
	m.stage(u.ID, "restart")
	fmt.Fprintf(out, "Starting the upgrade helper; Core restarts as %s.\n", newVersion)
	if _, err = selfupgrade.StartHelper(ctx, e, t, newID, u.ID, newVersion); err != nil {
		return fmt.Errorf("Could not start the upgrade helper: %w", err)
	}
	return nil
}

// pull pulls the release's image by its signed digest from t's repository,
// with the credentials that apply, checks that it is that digest and that
// its version label is version, and tags it as t's image for the helper.
// It returns the pulled image's ID. It fails when the image is the one t
// runs.
func (m *Module) pull(ctx context.Context, e *containers.Engine, environmentID string, t selfupgrade.Target, want ManifestImage, version string, out upgradeLog) (string, error) {
	auth := ""
	if m.RegistryAuth != nil {
		header, registry, err := m.RegistryAuth(ctx, environmentID, t.Image)
		if err != nil {
			return "", err
		}
		if header != "" {
			auth = header
			fmt.Fprintf(out, "Using credentials from registry %s.\n", registry)
		}
	}
	// By digest: the registry cannot substitute another image, and Docker
	// checks the content against the digest.
	ref := selfupgrade.Repository(t.Image) + "@" + want.Digest
	fmt.Fprintf(out, "Pulling %s (signed release %s).\n", ref, version)
	if err := selfupgrade.Pull(ctx, e, ref, auth, out); err != nil {
		if strings.Contains(err.Error(), "denied") || strings.Contains(err.Error(), "unauthorized") || strings.Contains(err.Error(), "authentication required") {
			return "", fmt.Errorf("%w. Add the registry with a read_registry token under Registries", err)
		}
		return "", err
	}
	img, err := selfupgrade.Image(ctx, e, ref)
	if err != nil {
		return "", err
	}
	if !img.HasDigest(want.Digest) {
		return "", fmt.Errorf("The pulled image is not the signed digest %s; the release was not installed", want.Digest)
	}
	if c, ok := Compare(img.Version, version); !ok || c != 0 {
		return "", fmt.Errorf("The pulled image's version label is %q, not the signed release %s; the release was not installed", img.Version, version)
	}
	if img.ID == t.ImageID {
		return "", fmt.Errorf("The signed release %s is the image that already runs", version)
	}
	if err = selfupgrade.TagImage(ctx, e, ref, t.Image); err != nil {
		return "", fmt.Errorf("Could not tag the pulled image as %s: %w", t.Image, err)
	}
	return img.ID, nil
}

func (m *Module) upgradeAgentsNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > 500 {
		platform.Error(w, 400, "Choose the agents to upgrade")
		return
	}
	o, err := m.read(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load versions")
		return
	}
	if o.Update == "available" {
		platform.Error(w, 409, "Upgrade Core to "+o.Latest.Version+" first; agents newer than Core are not supported")
		return
	}
	byID := map[string]AgentVersion{}
	for _, a := range o.Agents {
		byID[a.ID] = a
	}
	selected := []AgentVersion{}
	for _, id := range in.IDs {
		a, ok := byID[id]
		if !ok {
			platform.Error(w, 404, "Agent not found")
			return
		}
		if !a.Upgrade.Eligible {
			platform.Error(w, 409, a.Name+": "+a.Upgrade.Reason)
			return
		}
		selected = append(selected, a)
	}
	// Agents upgrade to Core's version, from the signed release for it.
	want, err := m.signedImage(r.Context(), "agent", m.Current)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	// System services need a signed binary for their platform.
	for _, a := range selected {
		if a.Upgrade.Method != "native" {
			continue
		}
		if _, _, _, err := m.nativeBinary(r.Context(), a.Platform); err != nil {
			platform.Error(w, 409, a.Name+": "+err.Error())
			return
		}
	}
	if !m.claim() {
		platform.Error(w, 409, "An upgrade is already running")
		return
	}
	if m.running(r.Context()) {
		m.release()
		platform.Error(w, 409, "An upgrade is already running")
		return
	}
	queued := []Upgrade{}
	for _, a := range selected {
		u, err := m.insertUpgrade(r.Context(), Upgrade{Kind: "agent", Target: a.ID, Name: a.Name, From: a.Version, To: m.Current}, platform.CurrentUser(r).Username)
		if err != nil {
			m.release()
			platform.Error(w, 500, "Could not start the upgrade")
			return
		}
		queued = append(queued, u)
	}
	platform.Audit(m.DB, r, "versions.upgrade", "agents", "started")
	go func() {
		defer m.release()
		for i, u := range queued {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			err := m.upgradeAgent(ctx, u, want)
			cancel()
			if err == nil {
				continue
			}
			var rolled *rolledBack
			if errors.As(err, &rolled) {
				m.finish(u.ID, "rolled-back", err.Error())
			} else {
				m.finish(u.ID, "failed", err.Error())
			}
			// One server at a time: stop at the first that did not upgrade.
			for _, rest := range queued[i+1:] {
				m.finish(rest.ID, "skipped", "Stopped after "+u.Name+" did not upgrade")
			}
			return
		}
	}()
	platform.JSON(w, 202, UpgradesStarted{queued})
}

type rolledBack struct{ message string }

func (e *rolledBack) Error() string { return e.message }

// Durations for agent upgrades, shortened in tests.
var (
	agentReconnect = 6 * time.Minute
	agentPoll      = 3 * time.Second
)

// upgradeAgent pulls the agent's image on its server and starts the helper
// there, through the agent, then waits until the agent reconnects with the
// new version and the helper reports it healthy. Agents that run as the
// system service replace their binary instead (upgradeNative).
func (m *Module) upgradeAgent(ctx context.Context, u Upgrade, want ManifestImage) error {
	var install, platform, version string
	if err := m.DB.QueryRow(ctx, `SELECT install,platform,version FROM agents WHERE id=$1`, u.Target).Scan(&install, &platform, &version); err == nil && (install == agentprotocol.InstallSystemd || install == agentprotocol.InstallWindows) {
		return m.upgradeNative(ctx, u, platform, version)
	}
	out := upgradeLog{m, u.ID}
	m.stage(u.ID, "pull")
	env, tls, err := m.Environments.Get(ctx, u.Target)
	if err != nil {
		return errors.New("The server is not available")
	}
	e, err := containers.NewEngine(ctx, env, tls, m.Environments.AgentTransport)
	if err != nil {
		return err
	}
	defer e.Close()
	var container, agentVersion string
	if err = m.DB.QueryRow(ctx, `SELECT container,version FROM agents WHERE id=$1`, u.Target).Scan(&container, &agentVersion); err != nil {
		return err
	}
	if container == "" || container == "none" {
		if container, err = findAgentContainer(ctx, e); err != nil {
			return err
		}
	}
	t, err := selfupgrade.Inspect(ctx, e, container)
	if err != nil {
		return fmt.Errorf("Cannot read the agent's container: %w", err)
	}
	if ok, reason := selfupgrade.Eligible(t.Image); !ok {
		return errors.New(reason)
	}
	// The signed release is Core's version (signedImage checked it).
	newVersion := m.Current
	if c, ok := Compare(newVersion, agentVersion); ok && c <= 0 {
		return fmt.Errorf("The agent already runs %s, not older than Core's %s", agentVersion, newVersion)
	}
	newID, err := m.pull(ctx, e, u.Target, t, want, newVersion, out)
	if err != nil {
		return err
	}
	m.stage(u.ID, "restart")
	fmt.Fprintf(out, "Starting the upgrade helper on %s.\n", u.Name)
	if _, err = selfupgrade.StartHelper(ctx, e, t, newID, u.ID, newVersion); err != nil {
		return fmt.Errorf("Could not start the upgrade helper: %w", err)
	}
	m.stage(u.ID, "reconnect")
	fmt.Fprintln(out, "Waiting for the agent to reconnect.")
	deadline := time.Now().Add(agentReconnect)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(agentPoll):
		}
		var current string
		_ = m.DB.QueryRow(ctx, `SELECT version FROM agents WHERE id=$1`, u.Target).Scan(&current)
		// The agent may be down while it restarts; errors are expected.
		helpers, err := selfupgrade.Helpers(ctx, e)
		if err != nil {
			continue
		}
		for _, h := range helpers {
			if h.ID != u.ID || h.Running {
				continue
			}
			fmt.Fprint(out, h.Log)
			_ = selfupgrade.Remove(ctx, e, h.Container)
			if h.ExitCode != 0 {
				if strings.Contains(h.Log, "previous version was restored") {
					return &rolledBack{"The new agent did not become healthy; the previous version runs again"}
				}
				return errors.New("The upgrade helper failed; see the log")
			}
			if newVersion == "" || current == newVersion {
				m.finish(u.ID, "succeeded", "Upgraded to "+current)
				return nil
			}
		}
	}
	return errors.New("The agent did not reconnect with the new version in time; check the server")
}

// findAgentContainer finds the agent's container on its server, for agents
// from before they reported it: the one running container whose command
// runs wemanageit-agent.
func findAgentContainer(ctx context.Context, e *containers.Engine) (string, error) {
	b, err := e.Call(ctx, "GET", "/containers/json", nil)
	if err != nil {
		return "", err
	}
	var list []struct {
		ID      string `json:"Id"`
		Command string
		Labels  map[string]string
	}
	if err = json.Unmarshal(b, &list); err != nil {
		return "", err
	}
	found := []string{}
	for _, c := range list {
		if strings.Contains(c.Command, "wemanageit-agent") && c.Labels[selfupgrade.LabelRole] == "" {
			found = append(found, c.ID)
		}
	}
	switch len(found) {
	case 0:
		return "", errors.New("The agent does not run in a container on this server; replace its binary instead")
	case 1:
		return found[0], nil
	}
	return "", errors.New("Several agent containers run on this server; upgrade them where they are deployed")
}

// RunUpgrades records upgrades that finished while Core restarted: it
// reads the helpers on Core's engine, often for the first minutes after
// start, then rarely.
func (m *Module) RunUpgrades(ctx context.Context) {
	// A process-wide cache of platform settings: filled as the platform, so a
	// request confined to a tenant never fills it (docs/TENANCY.md, Caches).
	ctx = tenant.AsPlatform(ctx)
	m.started = time.Now()
	// Agent upgrades run inside Core; a restart interrupts them.
	_, _ = m.DB.Exec(ctx, `UPDATE version_upgrades SET status='failed',stage='done',detail='Core restarted during the upgrade',finished_at=now()
 WHERE kind='agent' AND status='running' AND started_at<$1`, m.started)
	for {
		m.reconcile(ctx)
		wait := 5 * time.Second
		if time.Since(m.started) > 15*time.Minute {
			wait = 5 * time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (m *Module) reconcile(ctx context.Context) {
	var pending int
	if m.DB.QueryRow(ctx, `SELECT count(*) FROM version_upgrades WHERE kind='core' AND status='running'`).Scan(&pending) != nil || pending == 0 {
		return
	}
	if selfupgrade.OwnContainer() == "" {
		return
	}
	e, err := m.localEngine(ctx)
	if err != nil {
		return
	}
	defer e.Close()
	helpers, err := selfupgrade.Helpers(ctx, e)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, h := range helpers {
		seen[h.ID] = true
		if h.Running {
			continue
		}
		u, err := scanUpgrade(m.DB.QueryRow(ctx, `SELECT `+upgradeColumns+` FROM version_upgrades WHERE id::text=$1 AND kind='core'`, h.ID))
		if err != nil {
			continue
		}
		_, _ = upgradeLog{m, u.ID}.Write([]byte(h.Log))
		status, detail, outcome := "succeeded", "Upgraded to "+m.Current, "success"
		if h.ExitCode != 0 {
			status, detail, outcome = "failed", "The upgrade helper failed; see the log", "failure"
			if strings.Contains(h.Log, "previous version was restored") {
				status, detail = "rolled-back", "The new version did not become healthy; "+m.Current+" runs again"
			}
		}
		m.finish(u.ID, status, detail)
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "system", Action: "versions.upgrade.finished", Resource: "core", Outcome: outcome,
			Details: map[string]string{"from": u.From, "to": u.To, "status": status}})
		_ = selfupgrade.Remove(ctx, e, h.Container)
	}
	// A Core upgrade whose helper never ran or vanished.
	_, _ = m.DB.Exec(ctx, `UPDATE version_upgrades SET status='failed',stage='done',detail='The upgrade did not finish; check Core''s containers',finished_at=now()
 WHERE kind='core' AND status='running' AND started_at<now()-interval '20 minutes' AND NOT (id::text=ANY($1))`, keys(seen))
}

func keys(m map[string]bool) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}

// nativeTimeout is how long a natively upgraded agent has to reach Core
// before its helper puts the previous binary back; shortened in tests.
var nativeTimeout = 5 * time.Minute

// binaryName is a platform Core serves agent binaries for.
var binaryName = regexp.MustCompile(`^(linux-(amd64|arm64|arm)|windows-(amd64|arm64))$`)

// binaryPlatform is the name Core serves an agent binary under for a
// platform an agent reports (linux/amd64 → linux-amd64).
func binaryPlatform(platform string) string {
	return strings.ReplaceAll(platform, "/", "-")
}

// nativeBinary finds the agent binary for platform in AGENT_DIR and checks
// it against the signed release for Core's version, which it returns with
// its signature for the agent to check too.
func (m *Module) nativeBinary(ctx context.Context, platform string) (file, manifest, signature string, err error) {
	man, manifest, signature, err := m.signedRelease(ctx, m.Current)
	if err != nil {
		return "", "", "", err
	}
	name := binaryPlatform(platform)
	want, ok := man.Binaries[name]
	if !ok {
		how := "upgrade this agent on the server with install.sh --upgrade"
		if strings.HasPrefix(name, "windows-") {
			how = "run the install command on the computer again after Core is upgraded"
		}
		return "", "", "", fmt.Errorf("Release %s has no signed agent binary for %s; %s", m.Current, name, how)
	}
	dir := m.AgentDir
	if dir == "" {
		dir = os.Getenv("AGENT_DIR")
	}
	if dir == "" || !binaryName.MatchString(name) {
		return "", "", "", errors.New("This Core has no agent binaries (AGENT_DIR)")
	}
	file = filepath.Join(dir, "wemanageit-agent-"+name)
	if strings.HasPrefix(name, "windows-") {
		file += ".exe"
	}
	f, err := os.Open(file)
	if err != nil {
		return "", "", "", fmt.Errorf("This Core has no agent binary for %s", name)
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", "", "", err
	}
	if "sha256:"+hex.EncodeToString(h.Sum(nil)) != want {
		return "", "", "", fmt.Errorf("Core's agent binary for %s is not the one release %s signed; nothing was sent", name, m.Current)
	}
	return file, manifest, signature, nil
}

// upgradeNative upgrades an agent that runs as the wemanageit-agent system
// service: it sends the signed binary, the agent checks it against the
// release key it carries and starts a helper that swaps the binary and
// restarts the service, and Core waits until the agent reconnects with the
// new version. The helper puts the previous binary back when the new agent
// does not reach Core in time, and the agent reports that.
func (m *Module) upgradeNative(ctx context.Context, u Upgrade, platform, agentVersion string) error {
	out := upgradeLog{m, u.ID}
	if m.NativeUpgrade == nil {
		return errors.New("This Core cannot upgrade agents that run as a system service")
	}
	newVersion := m.Current
	if c, ok := Compare(newVersion, agentVersion); ok && c <= 0 {
		return fmt.Errorf("The agent already runs %s, not older than Core's %s", agentVersion, newVersion)
	}
	m.stage(u.ID, "download")
	file, manifest, signature, err := m.nativeBinary(ctx, platform)
	if err != nil {
		return err
	}
	name := binaryPlatform(platform)
	fmt.Fprintf(out, "Sending the signed %s agent for %s to %s.\n", newVersion, name, u.Name)
	upgrade := agentprotocol.NativeUpgrade{ID: u.ID, Version: newVersion, Platform: name, Manifest: manifest, Signature: signature, Timeout: nativeTimeout}
	if err = m.NativeUpgrade(ctx, u.Target, upgrade, file, out); err != nil {
		return fmt.Errorf("The agent did not start the upgrade: %w", err)
	}
	m.stage(u.ID, "reconnect")
	fmt.Fprintln(out, "Waiting for the agent to restart and reconnect.")
	log := "journalctl -u wemanageit-agent-upgrade-*"
	if strings.HasPrefix(name, "windows-") {
		log = `C:\ProgramData\WeManageIt Agent\upgrade\helper.log`
	}
	deadline := time.Now().Add(nativeTimeout + time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(agentPoll):
		}
		var current, note string
		if m.DB.QueryRow(ctx, `SELECT version,upgrade_note FROM agents WHERE id=$1`, u.Target).Scan(&current, &note) != nil {
			continue
		}
		switch note {
		case u.ID + ":rolled-back":
			return &rolledBack{"The new agent did not reach Core in time; the previous version runs again (see " + log + " on the server)"}
		case u.ID + ":failed":
			return errors.New("The upgrade helper failed on the server; see " + log + " there")
		}
		if current == newVersion {
			fmt.Fprintf(out, "The agent reconnected with %s.\n", current)
			m.finish(u.ID, "succeeded", "Upgraded to "+current)
			return nil
		}
	}
	return errors.New("The agent did not reconnect with the new version in time; check the server")
}
