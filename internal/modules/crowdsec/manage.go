package crowdsec

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sharedvalues"
)

// Hub and configuration management (CS4). Every change is a plan: Core
// reads CrowdSec's state through the agent, works out what the change
// does and records the plan bound to a hash of itself and of that state.
// Applying it needs an administrator (never one raised by delegation), a
// recent browser sign-in, the Change Calendar and, when the settings ask,
// a second administrator's approval; when it runs, Core keeps a backup
// first and the agent refuses if the state moved, tests CrowdSec's
// configuration before reloading and puts everything back when the test
// or the health check after fails.

const schemaManage = `
CREATE TABLE crowdsec_plans(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('hub','template','restore')), body jsonb NOT NULL, summary jsonb NOT NULL,
 plan_hash text NOT NULL, state_hash text NOT NULL,
 state text NOT NULL DEFAULT 'open' CHECK(state IN ('open','applied','stale','cancelled')), request_id uuid,
 created_by text NOT NULL DEFAULT '', created_by_name text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL);
CREATE INDEX crowdsec_plans_env ON crowdsec_plans(environment_id, created_at DESC);
CREATE TABLE crowdsec_backups(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 reason text NOT NULL CHECK(reason IN ('scheduled','manual','before-change')), files integer NOT NULL DEFAULT 0, size bigint NOT NULL DEFAULT 0,
 includes jsonb NOT NULL DEFAULT '{}', manifest jsonb NOT NULL DEFAULT '[]', sealed text NOT NULL, sealed_tenant text NOT NULL DEFAULT '',
 digest text NOT NULL, engine text NOT NULL DEFAULT '', note text NOT NULL DEFAULT '', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL);
CREATE INDEX crowdsec_backups_env ON crowdsec_backups(environment_id, created_at DESC);
CREATE TABLE crowdsec_hub_holds(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, kind text NOT NULL, name text NOT NULL,
 reason text NOT NULL DEFAULT '', held_by text NOT NULL DEFAULT '', held_at timestamptz NOT NULL, expires_at timestamptz NOT NULL, PRIMARY KEY(environment_id, kind, name));
CREATE TABLE crowdsec_seen(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, kind text NOT NULL CHECK(kind IN ('bouncer','machine')),
 name text NOT NULL, last_seen timestamptz NOT NULL, PRIMARY KEY(environment_id, kind, name));
ALTER TABLE crowdsec_servers ADD COLUMN backup_attempt_at timestamptz, ADD COLUMN backup_failures integer NOT NULL DEFAULT 0,
 ADD COLUMN backup_error text NOT NULL DEFAULT '', ADD COLUMN backup_old_agent boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('crowdsec',2);`

// schemaExternal records a backup's copy in a Backup Repository; a backup
// kept only there has an empty sealed.
const schemaExternal = `
ALTER TABLE crowdsec_backups ADD COLUMN external_repository text NOT NULL DEFAULT '', ADD COLUMN external_key text NOT NULL DEFAULT '',
 ADD COLUMN external_error text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('crowdsec',3);`

// schemaCopies records when a copy was last found in its repository, and
// that it was not.
const schemaCopies = `
ALTER TABLE crowdsec_backups ADD COLUMN external_checked_at timestamptz, ADD COLUMN external_missing boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('crowdsec',4);`

// Time limits of a plan's run: the backup kept first, then the agent's
// apply (which puts everything back itself when it fails, with its own
// time limit past the task's), within planRunTimeout.
const (
	planBackupTimeout = 10 * time.Minute
	planApplyTimeout  = 15 * time.Minute
	planRunTimeout    = 30 * time.Minute
)

// strictAdmin lets only an administrator who is one in their own right
// through: a role raised by delegation never changes CrowdSec's hub or
// configuration.
func strictAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !platform.RequireRole(w, r, "admin") {
		return false
	}
	if d, ok := platform.DelegationFrom(r.Context()); (ok && d.Role != "admin") || platform.RaisedWithoutGrant(r.Context()) {
		platform.Error(w, 403, "Changing CrowdSec's configuration needs an administrator in their own right")
		return false
	}
	return true
}

// browserOnly lets only a person in a browser session through: API keys
// (an Authorization header), AI clients and requests without a session
// cookie are refused, where a person must look or confirm with a recent
// sign-in.
func browserOnly(w http.ResponseWriter, r *http.Request) bool {
	_, ai := platform.AIPrincipalFrom(r.Context())
	if r.Header.Get("Authorization") != "" || ai || !platform.HasSessionCookie(r) {
		platform.Error(w, 403, "Do this from a browser session: API keys and AI clients cannot")
		return false
	}
	return true
}

// serverTenant is ctx acting for the tenant a Server belongs to, for work
// Core starts itself (scheduled and before-change backups).
func (m *Module) serverTenant(ctx context.Context, env string) context.Context {
	var tid int64
	if err := m.DB.QueryRow(ctx, `SELECT tenant_id FROM environments WHERE id::text=$1`, env).Scan(&tid); err != nil {
		return ctx
	}
	return tenant.With(ctx, tenant.ID(tid))
}

// managedServer is a Server where CrowdSec runs, with its agent.
func (m *Module) managedServer(ctx context.Context, env string) (name, agent string, lapi bool, err error) {
	var state string
	if err = m.DB.QueryRow(ctx, `SELECT e.name,s.state,s.lapi FROM crowdsec_servers s JOIN environments e ON e.id=s.environment_id WHERE e.id::text=$1`, env).Scan(&name, &state, &lapi); err != nil || state != "ok" {
		return "", "", false, refuse(409, "CrowdSec is not running on this Server")
	}
	if agent, err = m.agentOf(ctx, env); err != nil {
		return "", "", false, refuse(409, "CrowdSec needs an agent-managed Server")
	}
	return name, agent, lapi, nil
}

// readConfig reads a Server's CrowdSec configuration through its agent.
// The agent puts back a change it finds interrupted first; once it says
// no change is running, a plan run whose end Core never heard of stops
// holding the Server's one-plan lock.
func (m *Module) readConfig(ctx context.Context, env, agent string, inspect []agentprotocol.CrowdSecHubOp) (agentprotocol.CrowdSecConfig, error) {
	if m.Config == nil {
		return agentprotocol.CrowdSecConfig{}, refuse(409, "This edition does not manage CrowdSec's configuration")
	}
	rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cfg, err := m.Config(rctx, agent, agentprotocol.CrowdSecConfigRequest{Inspect: inspect})
	if err != nil {
		return cfg, refuse(502, err.Error())
	}
	if cfg.Recovered != "" {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "WeManageIt", Action: "crowdsec.plan.recovered", Resource: env, Outcome: "success", Category: "execution",
			Details: map[string]any{"server": env, "message": clip(cfg.Recovered, 1000)}})
	}
	if !cfg.Applying {
		if tag, err := m.DB.Exec(ctx, `UPDATE crowdsec_requests SET params=params - 'unsettled' WHERE op='plan-apply' AND params->>'server'=$1 AND params->>'unsettled'='true'`, env); err == nil && tag.RowsAffected() > 0 {
			_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
		}
	}
	if cfg.State != agentprotocol.CrowdSecOK {
		return cfg, refuse(409, firstNonEmpty(cfg.Message, "CrowdSec did not answer"))
	}
	return cfg, nil
}

// Hold keeps a hub item from upgrades made through WeManageIt until it
// expires (renewed by holding it again).
type Hold struct {
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	Reason    string    `json:"reason"`
	HeldBy    string    `json:"heldBy"`
	HeldAt    time.Time `json:"heldAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Finding is a health finding about remediation, AppSec or connectivity.
type Finding struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// ConfigView is a Server's hub catalog, masked configuration and health.
type ConfigView struct {
	Config   agentprotocol.CrowdSecConfig `json:"config"`
	Holds    []Hold                       `json:"holds"`
	Findings []Finding                    `json:"findings"`
}

// holds is a Server's held items by kind:name (expired holds left out).
func (m *Module) holds(ctx context.Context, env string) map[string]bool {
	out := map[string]bool{}
	rows, err := m.DB.Query(ctx, `SELECT kind,name FROM crowdsec_hub_holds WHERE environment_id::text=$1 AND expires_at > $2`, env, m.now())
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, n string
		if rows.Scan(&k, &n) == nil {
			out[k+":"+n] = true
		}
	}
	return out
}

func (m *Module) holdList(ctx context.Context, env string) ([]Hold, error) {
	rows, err := m.DB.Query(ctx, `SELECT kind,name,reason,held_by,held_at,expires_at FROM crowdsec_hub_holds WHERE environment_id::text=$1 AND expires_at > $2 ORDER BY kind,name`, env, m.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hold{}
	for rows.Next() {
		var h Hold
		if err := rows.Scan(&h.Kind, &h.Name, &h.Reason, &h.HeldBy, &h.HeldAt, &h.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// findings turns what the agent read into health findings: captcha
// support, AppSec and connectivity. They are reported, never acted on.
func findings(cfg agentprotocol.CrowdSecConfig) []Finding {
	out := []Finding{}
	captcha, appsec := 0, 0
	for _, b := range cfg.Remediation.Bouncers {
		if b.Captcha == "yes" {
			captcha++
		}
		if b.AppSec {
			appsec++
		}
	}
	switch {
	case cfg.Remediation.ProfilesCaptcha && len(cfg.Remediation.Bouncers) > 0 && captcha == 0:
		out = append(out, Finding{"warning", "A profile gives captcha decisions, but no bouncer here can present a captcha: those addresses are not stopped"})
	case cfg.Remediation.ProfilesCaptcha:
		out = append(out, Finding{"info", fmt.Sprintf("Profiles give captcha decisions; %d bouncers can present a captcha", captcha)})
	case captcha > 0:
		out = append(out, Finding{"info", fmt.Sprintf("%d bouncers can present a captcha, but no profile gives captcha decisions", captcha)})
	}
	if len(cfg.AppSec.Listening) > 0 && appsec == 0 && len(cfg.Remediation.Bouncers) > 0 {
		out = append(out, Finding{"warning", "AppSec listens on " + strings.Join(cfg.AppSec.Listening, ", ") + ", but no bouncer here sends requests to it"})
	}
	if cfg.AppSec.Rules > 0 && len(cfg.AppSec.Listening) == 0 {
		out = append(out, Finding{"warning", "AppSec rules are installed, but no acquisition runs the AppSec component"})
	}
	if cfg.Health.LAPI == "failed" {
		out = append(out, Finding{"critical", "CrowdSec cannot reach its Local API"})
	}
	if cfg.Health.CAPI == "failed" {
		out = append(out, Finding{"warning", "CrowdSec cannot reach the online API: community blocklists are not updated"})
	}
	return out
}

// config shows a Server's hub catalog, masked configuration and health:
// administrators in their own right, in a browser session (never an API
// key, an AI client or a role raised by delegation). The hashes of
// credentials files and the main configuration stay in Core. It is read
// live and not kept.
func (m *Module) config(w http.ResponseWriter, r *http.Request) {
	if !strictAdmin(w, r) || !browserOnly(w, r) {
		return
	}
	ctx, env := r.Context(), r.PathValue("id")
	_, agent, _, err := m.managedServer(ctx, env)
	if err != nil {
		answer(w, err)
		return
	}
	cfg, err := m.readConfig(ctx, env, agent, nil)
	if err != nil {
		answer(w, err)
		return
	}
	for p := range cfg.FileHashes {
		if class, _ := crowdsecconf.Class(p); crowdsecconf.Sensitive(class) {
			delete(cfg.FileHashes, p)
		}
	}
	holds, err := m.holdList(ctx, env)
	if err != nil {
		platform.Error(w, 500, "Could not read the held hub items")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, ConfigView{Config: cfg, Holds: holds, Findings: findings(cfg)})
}

// holdItem holds a hub item against upgrades for the settings' hold days
// (holding it again renews the hold), or lets it go: administrators in a
// browser session, audited.
func (m *Module) holdItem(w http.ResponseWriter, r *http.Request) {
	if !strictAdmin(w, r) || !browserOnly(w, r) {
		return
	}
	var in struct {
		Kind   string `json:"kind"`
		Name   string `json:"name"`
		Hold   bool   `json:"hold"`
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil || !crowdsecconf.ValidKind(in.Kind) || !crowdsecconf.ValidItem(in.Name) {
		platform.Error(w, 400, "Name a hub item")
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if len(in.Reason) > 200 || strings.ContainsAny(in.Reason, "\r\n\t") {
		platform.Error(w, 400, "The reason is one line of up to 200 characters")
		return
	}
	ctx, env, u := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	if _, _, _, err := m.managedServer(ctx, env); err != nil {
		answer(w, err)
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the CrowdSec settings")
		return
	}
	if in.Hold {
		_, err = m.DB.Exec(ctx, `INSERT INTO crowdsec_hub_holds(environment_id,kind,name,reason,held_by,held_at,expires_at) VALUES($1::uuid,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(environment_id,kind,name) DO UPDATE SET reason=EXCLUDED.reason,held_by=EXCLUDED.held_by,held_at=EXCLUDED.held_at,expires_at=EXCLUDED.expires_at`,
			env, in.Kind, in.Name, in.Reason, u.Username, m.now(), m.now().Add(time.Duration(s.HoldDays)*24*time.Hour))
	} else {
		_, err = m.DB.Exec(ctx, `DELETE FROM crowdsec_hub_holds WHERE environment_id::text=$1 AND kind=$2 AND name=$3`, env, in.Kind, in.Name)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the hold")
		return
	}
	action := "crowdsec.hub.hold"
	if !in.Hold {
		action = "crowdsec.hub.release"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, action, in.Kind+":"+in.Name, "success", map[string]any{"server": env, "reason": in.Reason}))
	_ = live.Publish(ctx, m.DB, "/environments/"+env+"/crowdsec")
	holds, _ := m.holdList(ctx, env)
	platform.JSON(w, 200, holds)
}

// PlanInput asks for a plan: kind hub (Hub actions, HubUpdate to refresh
// the index first), template (one acquisition template) or restore
// (BackupID; Database also replaces the Local API database).
type PlanInput struct {
	Kind      string                        `json:"kind"`
	Hub       []agentprotocol.CrowdSecHubOp `json:"hub"`
	HubUpdate bool                          `json:"hubUpdate"`
	Template  *crowdsecconf.Template        `json:"template"`
	BackupID  string                        `json:"backupId"`
	Database  bool                          `json:"database"`
	// RemoveReturning removes again, right after a database restore, the
	// bouncers and machines the restore brings back with their old keys.
	RemoveReturning bool `json:"removeReturning"`
	// AllowSuperuser confirms restoring a PostgreSQL dump even when
	// CrowdSec's database role is a superuser.
	AllowSuperuser bool `json:"allowSuperuser"`
}

// PlanItem is one hub item a plan touches; Dependency marks items cscli
// installs or removes with an item asked for.
type PlanItem struct {
	Action      string `json:"action"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	Tainted     bool   `json:"tainted,omitempty"`
	Dependency  bool   `json:"dependency,omitempty"`
	Note        string `json:"note,omitempty"`
}

// PlanFile is one file a plan writes, removes or keeps. Sensitive files
// (credentials and the main configuration) show no content, ever.
type PlanFile struct {
	Path      string             `json:"path"`
	Change    string             `json:"change"`
	Sensitive bool               `json:"sensitive,omitempty"`
	Diff      []fwrules.DiffLine `json:"diff,omitempty"`
}

// Plan is a reviewed change, bound to Hash (of itself and StateHash).
type Plan struct {
	ID         string     `json:"id"`
	ServerID   string     `json:"serverId"`
	ServerName string     `json:"serverName"`
	Kind       string     `json:"kind"`
	Label      string     `json:"label"`
	Hash       string     `json:"hash"`
	StateHash  string     `json:"stateHash"`
	Items      []PlanItem `json:"items"`
	Files      []PlanFile `json:"files"`
	Effects    []string   `json:"effects"`
	Warnings   []string   `json:"warnings"`
	Tainted    []string   `json:"tainted"`
	Reload     string     `json:"reload"`
	Database   bool       `json:"database"`
	// Returning are the bouncers and machines a database restore brings
	// back with their old keys (removed since the backup), as "bouncer
	// name" or "machine name"; RemoveReturning says the plan removes them
	// again.
	Returning       []string `json:"returning"`
	RemoveReturning bool     `json:"removeReturning"`
	// BackupID is the backup a restore plan puts back.
	BackupID string `json:"backupId,omitempty"`
	// DatabaseTarget is the PostgreSQL database a restore writes into
	// (user@host:port/database), the one the backup was taken from.
	DatabaseTarget string `json:"databaseTarget,omitempty"`
	AllowSuperuser bool   `json:"allowSuperuser,omitempty"`
	// Engine is where CrowdSec ran when the plan was made.
	Engine     string    `json:"engine"`
	State      string    `json:"state"`
	RequestID  string    `json:"requestId,omitempty"`
	CreatedBy  string    `json:"createdBy"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	Approval   bool      `json:"approval"`
	ChangeKind string    `json:"changeKind"`
}

// planBody is what a plan applies, as stored.
type planBody struct {
	Hub       []agentprotocol.CrowdSecHubOp      `json:"hub,omitempty"`
	HubUpdate bool                               `json:"hubUpdate,omitempty"`
	Files     []agentprotocol.CrowdSecFileChange `json:"files,omitempty"`
	BackupID  string                             `json:"backupId,omitempty"`
	Digest    string                             `json:"digest,omitempty"`
	Database  bool                               `json:"database,omitempty"`
	// ForceItems are the tainted items (kind:name) the reviewer must
	// acknowledge; --force goes to these only.
	ForceItems []string `json:"forceItems,omitempty"`
	// Engine is where CrowdSec ran; a restore from a backup of another
	// engine leaves the sensitive files out (SkipSensitive).
	Engine         string   `json:"engine"`
	SkipSensitive  bool     `json:"skipSensitive,omitempty"`
	DeleteBouncers []string `json:"deleteBouncers,omitempty"`
	DeleteMachines []string `json:"deleteMachines,omitempty"`
	// Notify is a notification template: its file is rendered only when
	// the plan runs, with the Shared Values it names, so no secret is ever
	// part of a plan.
	Notify *crowdsecconf.Template `json:"notify,omitempty"`
	// NotifyValues binds the plan to the Shared Values it reviewed: a keyed
	// hash of each value, by name. A value changed since makes the run
	// refuse.
	NotifyValues map[string]string `json:"notifyValues,omitempty"`
	// DatabaseTarget and AllowSuperuser bind a PostgreSQL restore to the
	// database it was reviewed for and to the superuser confirmation.
	DatabaseTarget string `json:"databaseTarget,omitempty"`
	AllowSuperuser bool   `json:"allowSuperuser,omitempty"`
}

// changeKind is the Change Calendar kind of a plan: plain hub upgrades
// are updates; installing, removing, configuration and restores are not.
func changeKind(kind string, body planBody) string {
	switch kind {
	case "hub":
		for _, op := range body.Hub {
			if op.Action != crowdsecconf.Upgrade {
				return "crowdsec.hub.change"
			}
		}
		return "crowdsec.hub.upgrade"
	case "restore":
		return "crowdsec.restore"
	}
	return "crowdsec.config.change"
}

// planHash binds a plan to what it applies, where and to which state.
func planHash(env, kind string, body []byte, state string) string {
	h := sha256.New()
	for _, s := range []string{"wmi.crowdsec.plan.v1", env, kind, state} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

func (m *Module) createPlan(w http.ResponseWriter, r *http.Request) {
	if !strictAdmin(w, r) {
		return
	}
	var in PlanInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid plan")
		return
	}
	ctx, env, u := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	name, agent, _, err := m.managedServer(ctx, env)
	if err != nil {
		answer(w, err)
		return
	}
	var p Plan
	var body planBody
	switch in.Kind {
	case "hub":
		p, body, err = m.hubPlan(ctx, env, agent, in)
	case "template":
		p, body, err = m.templatePlan(ctx, env, agent, in)
	case "restore":
		p, body, err = m.restorePlan(ctx, r, env, agent, in)
	default:
		err = refuse(400, "The plan is a hub change, a template or a restore")
	}
	if err != nil {
		answer(w, err)
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the CrowdSec settings")
		return
	}
	body.Engine = p.Engine
	raw, _ := json.Marshal(body)
	p.ID, p.ServerID, p.ServerName, p.Kind, p.State = platform.ID(), env, name, in.Kind, "open"
	p.Hash = planHash(env, in.Kind, raw, p.StateHash)
	p.CreatedBy, p.CreatedAt, p.ExpiresAt = u.Username, m.now(), m.now().Add(time.Duration(s.PlanHours)*time.Hour)
	p.Approval, p.ChangeKind = s.ConfigApproval, changeKind(in.Kind, body)
	if p.Returning == nil {
		p.Returning = []string{}
	}
	summary, _ := json.Marshal(p)
	if _, err = m.DB.Exec(ctx, `INSERT INTO crowdsec_plans(id,environment_id,kind,body,summary,plan_hash,state_hash,created_by,created_by_name,created_at,expires_at)
 VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, p.ID, env, in.Kind, raw, summary, p.Hash, p.StateHash, u.ID, u.Username, p.CreatedAt, p.ExpiresAt); err != nil {
		platform.Error(w, 500, "Could not record the plan")
		return
	}
	details := map[string]any{"server": env, "kind": in.Kind, "label": p.Label, "hash": p.Hash}
	if body.Notify != nil {
		details["webhookSharedValue"], details["headerSharedValue"] = body.Notify.SecretValue, body.Notify.HeaderValue
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "crowdsec.plan.create", p.ID, "success", details))
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, p)
}

// loadPlan reads a plan of a Server.
func (m *Module) loadPlan(ctx context.Context, env, id string) (Plan, planBody, error) {
	var p Plan
	var body planBody
	var rawSummary, rawBody []byte
	var kind, state, requestID, stored, stateHash string
	err := m.DB.QueryRow(ctx, `SELECT kind,summary,body,state,COALESCE(request_id::text,''),plan_hash,state_hash FROM crowdsec_plans WHERE id::text=$1 AND environment_id::text=$2`, id, env).
		Scan(&kind, &rawSummary, &rawBody, &state, &requestID, &stored, &stateHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, body, refuse(404, "No such plan")
	}
	if err != nil {
		return p, body, err
	}
	if json.Unmarshal(rawSummary, &p) != nil || json.Unmarshal(rawBody, &body) != nil {
		return p, body, refuse(500, "The plan cannot be read")
	}
	// The plan is what was reviewed: its hash is worked out again from
	// what is stored (encoded again the way it was when made, as the
	// database keeps JSON in its own form), so a body changed in the
	// database is refused.
	again, _ := json.Marshal(body)
	if planHash(env, kind, again, stateHash) != stored || stored != p.Hash || stateHash != p.StateHash || kind != p.Kind {
		return p, body, refuse(409, "This plan changed after it was made; make a new plan")
	}
	p.State, p.RequestID = state, requestID
	if p.State == "open" && m.now().After(p.ExpiresAt) {
		p.State = "expired"
	}
	return p, body, nil
}

func (m *Module) getPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, _, err := m.loadPlan(r.Context(), r.PathValue("id"), r.PathValue("plan"))
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, p)
}

// hubPlan works out a hub change: each item asked for, what cscli installs
// or removes with it, its effect on detection and whether it overwrites a
// tainted item.
func (m *Module) hubPlan(ctx context.Context, env, agent string, in PlanInput) (Plan, planBody, error) {
	var p Plan
	if len(in.Hub) == 0 || len(in.Hub) > 50 {
		return p, planBody{}, refuse(400, "Choose 1 to 50 hub items")
	}
	seen := map[string]bool{}
	var inspect []agentprotocol.CrowdSecHubOp
	for _, op := range in.Hub {
		if !crowdsecconf.ValidAction(op.Action) || !crowdsecconf.ValidKind(op.Kind) || !crowdsecconf.ValidItem(op.Name) {
			return p, planBody{}, refuse(400, "Hub items are named author/name, with install, upgrade or remove")
		}
		key := op.Kind + ":" + op.Name
		if seen[key] {
			return p, planBody{}, refuse(400, op.Name+" is listed twice")
		}
		seen[key] = true
		if op.Kind == "collections" && len(inspect) < 20 {
			inspect = append(inspect, op)
		}
	}
	cfg, err := m.readConfig(ctx, env, agent, inspect)
	if err != nil {
		return p, planBody{}, err
	}
	catalog := map[string]agentprotocol.CrowdSecHubEntry{}
	for _, x := range cfg.Catalog {
		catalog[x.Kind+":"+x.Name] = x
	}
	held := m.holds(ctx, env)
	p.Items, p.Files, p.Effects, p.Warnings, p.Tainted = []PlanItem{}, []PlanFile{}, []string{}, []string{}, []string{}
	added, removed := map[string]int{}, map[string]int{}
	force := map[string]bool{}
	for _, op := range in.Hub {
		key := op.Kind + ":" + op.Name
		x, known := catalog[key]
		switch {
		case !known:
			return p, planBody{}, refuse(400, op.Name+" is not in this Server's hub; refresh the hub index first")
		case x.Local:
			return p, planBody{}, refuse(400, op.Name+" is a local item; WeManageIt does not change local items")
		case op.Action == crowdsecconf.Install && x.Installed:
			return p, planBody{}, refuse(400, op.Name+" is already installed")
		case op.Action != crowdsecconf.Install && !x.Installed:
			return p, planBody{}, refuse(400, op.Name+" is not installed")
		case op.Action == crowdsecconf.Upgrade && held[key]:
			return p, planBody{}, refuse(409, op.Name+" is held against upgrades; let it go first")
		case op.Action == crowdsecconf.Upgrade && x.UpToDate:
			return p, planBody{}, refuse(400, op.Name+" is up to date")
		}
		it := PlanItem{Action: op.Action, Kind: op.Kind, Name: op.Name, Description: x.Description, Version: x.LatestVersion, Tainted: x.Tainted && op.Action != crowdsecconf.Install}
		if it.Tainted {
			p.Tainted = append(p.Tainted, op.Name)
			force[key] = true
			it.Note = "Changed locally on this Server: " + map[string]string{crowdsecconf.Upgrade: "upgrading overwrites the local changes", crowdsecconf.Remove: "removing deletes the local changes"}[op.Action]
		}
		// A hold covers an item whichever way it would be upgraded: as
		// asked for, or with a collection that includes it.
		if op.Action == crowdsecconf.Upgrade {
			for _, dep := range cfg.Dependencies[key] {
				if d := catalog[dep]; held[dep] && d.Installed && !d.UpToDate {
					_, dname, _ := strings.Cut(dep, ":")
					return p, planBody{}, refuse(409, "Upgrading "+op.Name+" would also upgrade "+dname+", which is held against upgrades; let it go first")
				}
			}
		}
		p.Items = append(p.Items, it)
		count := added
		if op.Action == crowdsecconf.Remove {
			count = removed
		}
		if op.Action != crowdsecconf.Upgrade {
			count[op.Kind]++
		}
		for _, dep := range cfg.Dependencies[key] {
			kind, dname, _ := strings.Cut(dep, ":")
			d := catalog[dep]
			// A dependency changed locally is overwritten or removed with
			// the collection: the reviewer acknowledges it too, and --force
			// goes to the collection only then.
			if op.Action != crowdsecconf.Install && d.Installed && d.Tainted && !d.Local && (op.Action == crowdsecconf.Remove || !d.UpToDate) {
				p.Tainted = append(p.Tainted, dname)
				force[key], force[dep] = true, true
				p.Items = append(p.Items, PlanItem{Action: op.Action, Kind: kind, Name: dname, Description: d.Description, Version: d.LatestVersion, Tainted: true, Dependency: true,
					Note: "Changed locally on this Server, and " + map[string]string{crowdsecconf.Upgrade: "upgraded", crowdsecconf.Remove: "removed"}[op.Action] + " with " + op.Name})
				continue
			}
			switch {
			case op.Action == crowdsecconf.Install && !d.Installed:
				p.Items = append(p.Items, PlanItem{Action: crowdsecconf.Install, Kind: kind, Name: dname, Description: d.Description, Version: d.LatestVersion, Dependency: true, Note: "Installed with " + op.Name})
				count[kind]++
			case op.Action == crowdsecconf.Remove && d.Installed:
				p.Items = append(p.Items, PlanItem{Action: crowdsecconf.Remove, Kind: kind, Name: dname, Description: d.Description, Dependency: true, Note: "Removed with " + op.Name + " unless another collection needs it"})
				count[kind]++
			case op.Action == crowdsecconf.Upgrade && d.Installed && !d.UpToDate:
				p.Items = append(p.Items, PlanItem{Action: crowdsecconf.Upgrade, Kind: kind, Name: dname, Version: d.LatestVersion, Dependency: true, Note: "Upgraded with " + op.Name})
			}
		}
	}
	for _, kind := range crowdsecconf.Kinds {
		word := strings.TrimSuffix(kind, "s")
		if n := added[kind]; n > 0 {
			p.Effects = append(p.Effects, fmt.Sprintf("Adds %d %s", n, plural(n, word)))
		}
		if n := removed[kind]; n > 0 {
			p.Effects = append(p.Effects, fmt.Sprintf("Removes %d %s", n, plural(n, word)))
		}
	}
	if removed["scenarios"] > 0 || removed["collections"] > 0 {
		p.Warnings = append(p.Warnings, "Removing scenarios or collections stops CrowdSec detecting what they cover")
	}
	if added["appsec-rules"]+removed["appsec-rules"]+added["appsec-configs"]+removed["appsec-configs"] > 0 {
		p.Effects = append(p.Effects, "Changes what AppSec checks requests for")
	}
	if len(p.Tainted) > 0 {
		p.Warnings = append(p.Warnings, "Some items were changed locally; applying needs your explicit confirmation to overwrite them")
	}
	if in.HubUpdate {
		p.Effects = append([]string{"Refreshes the hub index first"}, p.Effects...)
	}
	p.Reload, p.StateHash, p.Engine = "reload", cfg.StateHash, cfg.Engine
	p.Label = hubLabel(in.Hub)
	body := planBody{Hub: in.Hub, HubUpdate: in.HubUpdate}
	for k := range force {
		body.ForceItems = append(body.ForceItems, k)
	}
	sort.Strings(body.ForceItems)
	return p, body, nil
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func hubLabel(ops []agentprotocol.CrowdSecHubOp) string {
	if len(ops) == 1 {
		return map[string]string{crowdsecconf.Install: "Install", crowdsecconf.Upgrade: "Upgrade", crowdsecconf.Remove: "Remove"}[ops[0].Action] + " " + ops[0].Name
	}
	return fmt.Sprintf("Change %d hub items", len(ops))
}

// templatePlan works out one acquisition template: the file it writes or
// removes, with a masked diff.
func (m *Module) templatePlan(ctx context.Context, env, agent string, in PlanInput) (Plan, planBody, error) {
	var p Plan
	if in.Template == nil {
		return p, planBody{}, refuse(400, "Choose a template")
	}
	if crowdsecconf.IsNotification(in.Template.Kind) {
		return m.notifyPlan(ctx, env, agent, *in.Template)
	}
	rel, content, err := crowdsecconf.Render(*in.Template)
	if err != nil {
		return p, planBody{}, refuse(400, err.Error())
	}
	cfg, err := m.readConfig(ctx, env, agent, nil)
	if err != nil {
		return p, planBody{}, err
	}
	_, exists := cfg.FileHashes[rel]
	current := ""
	for _, f := range cfg.Files {
		if f.Path == rel {
			current = f.Content
		}
	}
	p.Items, p.Effects, p.Warnings, p.Tainted = []PlanItem{}, []string{}, []string{}, []string{}
	body := planBody{}
	if in.Template.Kind == crowdsecconf.TemplateRemove {
		if !exists {
			return p, planBody{}, refuse(400, "There is no "+rel+" to remove")
		}
		p.Files = []PlanFile{{Path: rel, Change: "remove", Diff: fwrules.Diff(current, "")}}
		p.Effects = []string{"CrowdSec stops reading the logs this source named"}
		p.Label = "Remove acquisition " + in.Template.Name
		body.Files = []agentprotocol.CrowdSecFileChange{{Path: rel, Remove: true}}
	} else {
		class, _ := crowdsecconf.Class(rel)
		masked, _, err := crowdsecconf.MaskFile(class, content)
		if err != nil {
			return p, planBody{}, refuse(400, err.Error())
		}
		change := "add"
		if exists {
			change = "change"
		}
		p.Files = []PlanFile{{Path: rel, Change: change, Diff: fwrules.Diff(current, masked)}}
		p.Effects = []string{"CrowdSec reads the logs this source names, as " + in.Template.Type}
		p.Label = "Acquisition " + in.Template.Name
		body.Files = []agentprotocol.CrowdSecFileChange{{Path: rel, Content: content}}
	}
	p.Reload, p.StateHash, p.Engine = "reload", cfg.StateHash, cfg.Engine
	return p, body, nil
}

// notifyPlan works out a notification template: the notification file it
// writes or removes, shown as its keys only. The webhook address and the
// header come from secret Shared Values, read only when the plan runs.
func (m *Module) notifyPlan(ctx context.Context, env, agent string, t crowdsecconf.Template) (Plan, planBody, error) {
	var p Plan
	rel, view, err := crowdsecconf.RenderNotification(t, crowdsecconf.SecretValues{}, true)
	if err != nil {
		return p, planBody{}, refuse(400, err.Error())
	}
	var bound map[string]string
	if t.Kind != crowdsecconf.TemplateNotifyRemove {
		if bound, err = m.notifyValues(ctx, env, t, nil); err != nil {
			return p, planBody{}, refuse(400, err.Error())
		}
	}
	cfg, err := m.readConfig(ctx, env, agent, nil)
	if err != nil {
		return p, planBody{}, err
	}
	_, exists := cfg.FileHashes[rel]
	current := ""
	for _, f := range cfg.Files {
		if f.Path == rel {
			current = f.Content
		}
	}
	p.Items, p.Effects, p.Warnings, p.Tainted = []PlanItem{}, []string{}, []string{}, []string{}
	body := planBody{}
	plugin := crowdsecconf.PluginName(t.Name)
	if t.Kind == crowdsecconf.TemplateNotifyRemove {
		if !exists {
			return p, planBody{}, refuse(400, "There is no "+rel+" to remove")
		}
		p.Files = []PlanFile{{Path: rel, Change: "remove", Diff: fwrules.Diff(current, "")}}
		p.Effects = []string{"CrowdSec stops sending alerts through " + plugin}
		p.Warnings = []string{"A profile that still names " + plugin + " makes CrowdSec's configuration test fail, and nothing is changed: take it out of profiles.yaml first"}
		p.Label = "Remove notification " + t.Name
		body.Files = []agentprotocol.CrowdSecFileChange{{Path: rel, Remove: true}}
	} else {
		masked, _, err := crowdsecconf.MaskFile(crowdsecconf.ClassNotification, view)
		if err != nil {
			return p, planBody{}, refuse(400, err.Error())
		}
		change := "add"
		if exists {
			change = "change"
		}
		p.Files = []PlanFile{{Path: rel, Change: change, Diff: fwrules.Diff(current, masked)}}
		p.Effects = []string{"Adds the notification " + plugin + ", sending alerts to the webhook address in Shared Value " + t.SecretValue}
		p.Label = "Notification " + t.Name + ": address from Shared Value " + t.SecretValue
		if t.HeaderValue != "" {
			p.Effects = append(p.Effects, "Sends the Authorization header in Shared Value "+t.HeaderValue+" with every alert")
			p.Label += ", Authorization header from Shared Value " + t.HeaderValue
		}
		p.Effects = append(p.Effects, "The values are the ones they hold now: if either changes before the plan runs, the run is refused")
		p.Warnings = []string{"CrowdSec sends alerts through it once a profile in profiles.yaml names " + plugin + " under notifications"}
		n := t
		body.Notify, body.NotifyValues = &n, bound
	}
	p.Reload, p.StateHash, p.Engine = "reload", cfg.StateHash, cfg.Engine
	return p, body, nil
}

// notifyFile renders a notification plan's file with its Shared Values,
// in the Server's tenant. The content holds the secret: it goes only into
// the agent's task.
func (m *Module) notifyFile(ctx context.Context, env string, t crowdsecconf.Template, bound map[string]string) (agentprotocol.CrowdSecFileChange, error) {
	var sec crowdsecconf.SecretValues
	if _, err := m.notifyValues(ctx, env, t, func(name string, v string) {
		if name == t.SecretValue {
			sec.URL = v
		}
		if name == t.HeaderValue {
			sec.Header = v
		}
	}, bound); err != nil {
		return agentprotocol.CrowdSecFileChange{}, err
	}
	rel, content, err := crowdsecconf.RenderNotification(t, sec, false)
	if err != nil {
		return agentprotocol.CrowdSecFileChange{}, err
	}
	return agentprotocol.CrowdSecFileChange{Path: rel, Content: content}, nil
}

// notifyValuePurpose keys the hashes binding a plan to its Shared Values.
const notifyValuePurpose = "wmi.crowdsec.notify-value.v1"

// notifyValues checks the Shared Values a notification names, in the
// Server's tenant: each must exist, be a secret and be one an
// administrator allowed for CrowdSec notifications (the settings'
// Notification Shared Values). It returns a keyed hash of each value; with
// bound given, a value whose hash differs is refused, and use receives
// each value.
func (m *Module) notifyValues(ctx context.Context, env string, t crowdsecconf.Template, use func(name, value string), bound ...map[string]string) (map[string]string, error) {
	s, err := m.Settings(ctx)
	if err != nil {
		return nil, errors.New("Could not read the CrowdSec settings")
	}
	allowed := map[string]bool{}
	for _, n := range s.NotifyValues {
		allowed[n] = true
	}
	names := []string{t.SecretValue}
	if t.HeaderValue != "" {
		names = append(names, t.HeaderValue)
	}
	for _, n := range names {
		if !allowed[n] {
			return nil, errors.New("Shared Value " + n + " is not allowed for CrowdSec notifications: an administrator turns it on under Notification Shared Values in the CrowdSec settings")
		}
	}
	ctx = sharedvalues.WithConsumer(ctx, sharedvalues.Consumer{Kind: "notification", ID: env + "/" + t.Name, Name: t.Name, Print: sharedvalues.Print(env, t)})
	vals, err := sharedvalues.Lookup(m.serverTenant(ctx, env), m.DB, m.Vault, names)
	if err != nil {
		return nil, errors.New("The Shared Values could not be read: " + err.Error())
	}
	key := m.Vault.Derive(notifyValuePurpose)
	out := map[string]string{}
	for _, n := range names {
		v, ok := vals[n]
		if !ok {
			return nil, errors.New("There is no Shared Value " + n)
		}
		if !v.Secret {
			return nil, errors.New("Shared Value " + n + " is a visible variable; a webhook address or header belongs in a secret")
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(env + "\x00" + n + "\x00" + v.Value))
		out[n] = hex.EncodeToString(mac.Sum(nil))
		if len(bound) > 0 && bound[0] != nil && !hmac.Equal([]byte(bound[0][n]), []byte(out[n])) {
			return nil, errors.New("Shared Value " + n + " changed since the plan was made; make a new plan")
		}
		if use != nil {
			use(n, v.Value)
		}
	}
	return out, nil
}

// applyPlan asks to apply a plan: a recent browser sign-in, the plan
// unchanged and CrowdSec's state still the plan's, the Change Calendar,
// and an approval when the settings ask for a second person.
func (m *Module) applyPlan(w http.ResponseWriter, r *http.Request) {
	if !strictAdmin(w, r) || !browserOnly(w, r) {
		return
	}
	var in struct {
		Hash         string `json:"hash"`
		Confirm      string `json:"confirm"`
		ForceTainted bool   `json:"forceTainted"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request")
		return
	}
	ctx, env, u := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	p, _, err := m.loadPlan(ctx, env, r.PathValue("plan"))
	if err != nil {
		answer(w, err)
		return
	}
	switch {
	case p.State == "expired":
		platform.Error(w, 409, "This plan has expired; make a new plan")
		return
	case p.State != "open":
		platform.Error(w, 409, "This plan was already used or is out of date; make a new plan")
		return
	case in.Hash != p.Hash:
		platform.Error(w, 409, "This is not the plan you reviewed; make a new plan")
		return
	case strings.TrimSpace(in.Confirm) != p.ServerName:
		platform.Error(w, 400, "Confirm the change by naming "+p.ServerName)
		return
	case len(p.Tainted) > 0 && !in.ForceTainted:
		platform.Error(w, 400, "Confirm overwriting the items changed locally: "+strings.Join(p.Tainted, ", "))
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	name, agent, _, err := m.managedServer(ctx, env)
	if err != nil {
		answer(w, err)
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, p.ChangeKind, "CrowdSec: "+p.Label+" on "+name, []string{env}); err != nil {
			_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "crowdsec.plan.apply", p.ID, "denied", map[string]any{"reason": err.Error()}))
			platform.Error(w, 409, err.Error())
			return
		}
	}
	cfg, err := m.readConfig(ctx, env, agent, nil)
	if err != nil {
		answer(w, err)
		return
	}
	if cfg.StateHash != p.StateHash || cfg.Engine != p.Engine {
		_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_plans SET state='stale' WHERE id::text=$1 AND state='open'`, p.ID)
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "crowdsec.plan.apply", p.ID, "denied", map[string]any{"reason": "stale"}))
		platform.Error(w, 409, "CrowdSec changed since this plan was made; make a new plan")
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the CrowdSec settings")
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE crowdsec_plans SET state='applied' WHERE id::text=$1 AND state='open' AND plan_hash=$2`, p.ID, p.Hash)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This plan was already used; make a new plan")
		return
	}
	sub := &submission{user: u, client: platform.ClientAddress(r), op: "plan-apply", in: ActionInput{Value: p.ID}, steps: []Step{{Kind: "server", ID: env, Name: name, State: "pending"}}, sources: 1, s: s,
		plan: true, label: p.Label, params: map[string]any{"plan": p.ID, "server": env, "kind": p.Kind, "label": p.Label, "force": in.ForceTainted, "hash": p.Hash},
		expires: p.ExpiresAt}
	req, err := m.record(ctx, r, sub)
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_plans SET state='open' WHERE id::text=$1 AND state='applied' AND request_id IS NULL`, p.ID)
		answer(w, err)
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_plans SET request_id=$2::uuid WHERE id::text=$1`, p.ID, req.ID)
	platform.JSON(w, 202, req)
}

// cancelPlan cancels a plan not yet running: an open plan, or one whose
// apply waits for an approval or in the queue. Its requester or an
// administrator may; it is audited.
func (m *Module) cancelPlan(w http.ResponseWriter, r *http.Request) {
	ctx, env, u := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	var createdBy, state, requestID string
	err := m.DB.QueryRow(ctx, `SELECT created_by,state,COALESCE(request_id::text,'') FROM crowdsec_plans WHERE id::text=$1 AND environment_id::text=$2`, r.PathValue("plan"), env).Scan(&createdBy, &state, &requestID)
	if err != nil {
		platform.Error(w, 404, "No such plan")
		return
	}
	var requester string
	if requestID != "" {
		_ = m.DB.QueryRow(ctx, `SELECT requested_by FROM crowdsec_requests WHERE id::text=$1`, requestID).Scan(&requester)
	}
	mine := u.ID != "" && (u.ID == createdBy || u.ID == requester)
	if !mine && !strictAdminOK(r) {
		platform.Error(w, 403, "Only the person who asked for the plan or an administrator can cancel it")
		return
	}
	if state != "open" && state != "applied" {
		platform.Error(w, 409, "This plan cannot be cancelled now")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not cancel the plan")
		return
	}
	defer tx.Rollback(ctx)
	if requestID != "" {
		tag, err := tx.Exec(ctx, `UPDATE crowdsec_requests SET state='rejected',message=$2,finished_at=$3 WHERE id::text=$1 AND state IN ('approval','queued')`, requestID, "Cancelled by "+u.Username, m.now())
		if err != nil || tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The plan is already running or finished; it cannot be cancelled")
			return
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE crowdsec_plans SET state='cancelled' WHERE id::text=$1`, r.PathValue("plan")); err != nil {
		platform.Error(w, 500, "Could not cancel the plan")
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "crowdsec.plan.cancel", r.PathValue("plan"), "success", map[string]any{"server": env, "request": requestID})); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not cancel the plan")
		return
	}
	_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
	w.WriteHeader(204)
}

// strictAdminOK is strictAdmin without answering the request.
func strictAdminOK(r *http.Request) bool {
	u := platform.CurrentUser(r)
	if u.Role != "admin" {
		return false
	}
	if d, ok := platform.DelegationFrom(r.Context()); (ok && d.Role != "admin") || platform.RaisedWithoutGrant(r.Context()) {
		return false
	}
	return true
}

// executePlan runs an approved plan: a backup first, then the agent
// applies it against the plan's state, tests, reloads and checks health,
// putting everything back when that fails.
func (m *Module) executePlan(ctx context.Context, id, planID string, rawSteps, rawParams []byte, actor, name, role string) error {
	var steps []Step
	var params map[string]any
	_ = json.Unmarshal(rawSteps, &steps)
	_ = json.Unmarshal(rawParams, &params)
	finish := func(state, msg string, result *agentprotocol.CrowdSecApplyResult) error {
		if len(steps) == 1 {
			steps[0].State, steps[0].Message = map[bool]string{true: "done", false: "failed"}[state == "done"], clip(msg, 500)
		}
		if result != nil {
			params["result"] = map[string]any{"steps": result.Steps, "validated": result.Validated, "reloaded": result.Reloaded, "rolledBack": result.RolledBack, "health": result.Health}
		}
		raw, _ := json.Marshal(steps)
		rp, _ := json.Marshal(params)
		// Written even when the run's own time is up.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_requests SET state=$2,targets=$3,params=$4,message=$5,finished_at=$6 WHERE id::text=$1`, id, state, raw, rp, clip(msg, 500), m.now())
		outcome := "success"
		if state != "done" {
			outcome = "failed"
		}
		details := map[string]any{"request": id, "plan": planID, "message": clip(msg, 500)}
		if result != nil {
			details["validated"], details["reloaded"], details["rolledBack"] = result.Validated, result.Reloaded, result.RolledBack
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: name, ActorID: actor, Action: "crowdsec.plan-apply.run", Resource: planID, Outcome: outcome, Category: "execution", Details: details})
		_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
		if state != "done" {
			return errors.New(msg)
		}
		return nil
	}
	env, _ := params["server"].(string)
	force, _ := params["force"].(bool)
	hash, _ := params["hash"].(string)
	p, body, err := m.loadPlan(ctx, env, planID)
	if err != nil || p.Hash != hash {
		return finish("failed", "The plan is gone or changed; nothing was changed", nil)
	}
	// What was true when the plan was asked for is checked again when it
	// runs: an approval can come much later.
	if m.now().After(p.ExpiresAt) {
		return finish("failed", "The plan expired before it ran; nothing was changed. Make a new plan", nil)
	}
	_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
	srv, agent, _, err := m.managedServer(ctx, env)
	if err != nil || m.Apply == nil {
		return finish("failed", "CrowdSec is not running on this Server; nothing was changed", nil)
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.User{ID: actor, Username: name, Role: role}, p.ChangeKind, "CrowdSec: "+p.Label+" on "+srv, []string{env}); err != nil {
			return finish("failed", "The Change Calendar does not allow this change now, so nothing was changed: "+err.Error(), nil)
		}
	}
	in := agentprotocol.CrowdSecApply{ExpectState: p.StateHash, ExpectEngine: body.Engine, HubUpdate: body.HubUpdate, Hub: body.Hub, Files: body.Files,
		DeleteBouncers: body.DeleteBouncers, DeleteMachines: body.DeleteMachines}
	if force && len(p.Tainted) > 0 {
		in.ForceItems = body.ForceItems
	}
	if body.Notify != nil {
		if body.NotifyValues == nil {
			return finish("failed", "This plan was made before notifications were bound to their Shared Values; make a new plan", nil)
		}
		f, err := m.notifyFile(ctx, env, *body.Notify, body.NotifyValues)
		if err != nil {
			return finish("failed", "The notification's Shared Values were refused, so nothing was changed: "+err.Error(), nil)
		}
		in.Files = []agentprotocol.CrowdSecFileChange{f}
	}
	if p.Kind == "restore" {
		a, err := m.openBackup(ctx, env, body.BackupID)
		if err != nil || a.digest != body.Digest {
			return finish("failed", "The backup cannot be opened for this Server; nothing was changed", nil)
		}
		in.Files = restoreFiles(a, body.SkipSensitive)
		if body.Database {
			in.Database, in.DatabaseWAL = a.Database, a.DatabaseWAL
			in.DatabaseTarget, in.AllowSuperuser = body.DatabaseTarget, body.AllowSuperuser
		}
	}
	// Keep what is there now first: a change is never made without a way
	// back. The backup belongs to the Server's tenant.
	bctx, bcancel := context.WithTimeout(m.serverTenant(ctx, env), planBackupTimeout)
	_, err = m.takeBackup(bctx, env, srv, agent, "before-change", name, "Before: "+p.Label)
	bcancel()
	if err != nil {
		return finish("failed", "Could not keep a backup before the change, so nothing was changed: "+err.Error(), nil)
	}
	actx, cancel := context.WithTimeout(ctx, planApplyTimeout)
	defer cancel()
	res, err := m.Apply(actx, agent, in)
	in = agentprotocol.CrowdSecApply{}
	if err != nil {
		// Core did not hear how it ended: the agent may still be applying
		// or putting back. The Server's one-plan lock holds until the
		// agent says no change runs there any more (readConfig).
		params["unsettled"] = true
		return finish("failed", "Core did not hear back from the agent: "+err.Error()+". The agent puts back an unfinished change itself; new plans on this Server wait until it reports that it has finished", nil)
	}
	if res.Busy {
		return finish("failed", firstNonEmpty(res.Message, "Another CrowdSec change is running on this Server; nothing was changed"), &res)
	}
	if t, err := m.target(ctx, env); err == nil && m.Status != nil {
		_ = m.poll(ctx, t)
	}
	if !res.OK {
		if res.Stale {
			_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_plans SET state='stale' WHERE id::text=$1`, planID)
		}
		return finish("failed", firstNonEmpty(res.Message, "CrowdSec refused the change"), &res)
	}
	return finish("done", firstNonEmpty(res.Message, "Applied"), &res)
}

// Registration is a bouncer or machine the Local API had, and whether it
// still has it.
type Registration struct {
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	LastSeen time.Time `json:"lastSeen"`
	Present  bool      `json:"present"`
}

// markSeen remembers the bouncers and machines a Server's Local API has,
// for re-registering them when it loses its database.
func markSeen(ctx context.Context, tx pgx.Tx, env string, st agentprotocol.CrowdSecStatus, now time.Time) error {
	if !st.LAPI {
		return nil
	}
	for _, b := range st.Bouncers {
		if _, err := tx.Exec(ctx, `INSERT INTO crowdsec_seen(environment_id,kind,name,last_seen) VALUES($1::uuid,'bouncer',$2,$3)
 ON CONFLICT(environment_id,kind,name) DO UPDATE SET last_seen=EXCLUDED.last_seen`, env, clip(b.Name, 128), now); err != nil {
			return err
		}
	}
	for _, x := range st.Machines {
		if _, err := tx.Exec(ctx, `INSERT INTO crowdsec_seen(environment_id,kind,name,last_seen) VALUES($1::uuid,'machine',$2,$3)
 ON CONFLICT(environment_id,kind,name) DO UPDATE SET last_seen=EXCLUDED.last_seen`, env, clip(x.MachineID, 128), now); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM crowdsec_seen WHERE environment_id::text=$1 AND last_seen < $2`, env, now.Add(-90*24*time.Hour))
	return err
}

// registrations lists the bouncers and machines seen in the last 90 days,
// those the Local API no longer has first (administrators).
func (m *Module) registrations(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, env := r.Context(), r.PathValue("id")
	rows, err := m.DB.Query(ctx, `SELECT s.kind,s.name,s.last_seen,
 CASE WHEN s.kind='bouncer' THEN EXISTS(SELECT 1 FROM crowdsec_bouncers b WHERE b.environment_id=s.environment_id AND b.name=s.name)
 ELSE EXISTS(SELECT 1 FROM crowdsec_machines x WHERE x.environment_id=s.environment_id AND x.machine_id=s.name) END
 FROM crowdsec_seen s WHERE s.environment_id::text=$1 ORDER BY 4,1,2 LIMIT 1000`, env)
	if err != nil {
		platform.Error(w, 500, "Could not read the registrations")
		return
	}
	defer rows.Close()
	out := []Registration{}
	for rows.Next() {
		var x Registration
		if rows.Scan(&x.Kind, &x.Name, &x.LastSeen, &x.Present) == nil {
			out = append(out, x)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Present && out[j].Present })
	platform.JSON(w, 200, out)
}

// NewMachine is a machine just registered, with its credentials file shown
// this once, or handed to a secret Shared Value and not shown.
type NewMachine struct {
	Name        string `json:"name"`
	Credentials string `json:"credentials,omitempty"`
	SharedValue string `json:"sharedValue,omitempty"`
	Stored      bool   `json:"stored"`
	Note        string `json:"note,omitempty"`
}

// addMachine registers a machine again with a Server's Local API, after a
// recent browser sign-in, and returns its credentials once. Core keeps no
// copy and never logs or audits them.
func (m *Module) addMachine(w http.ResponseWriter, r *http.Request) {
	if !strictAdmin(w, r) || !browserOnly(w, r) {
		return
	}
	var in struct {
		Name string `json:"name"`
		Handoff
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || !objectName.MatchString(strings.TrimSpace(in.Name)) {
		platform.Error(w, 400, "Name the machine in letters, digits, dots, dashes and underscores")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !m.checkHandoff(w, r, in.Handoff) {
		return
	}
	ctx, env := r.Context(), r.PathValue("id")
	_, agent, lapi, err := m.managedServer(ctx, env)
	if err != nil {
		answer(w, err)
		return
	}
	if !lapi {
		platform.Error(w, 409, "Machines are registered where CrowdSec's Local API runs")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	if m.Act == nil {
		platform.Error(w, 409, "CrowdSec needs an agent-managed Server")
		return
	}
	res, err := m.Act(ctx, agent, agentprotocol.CrowdSecAction{Op: agentprotocol.CrowdSecMachineAdd, Name: in.Name})
	outcome, msg := "success", ""
	switch {
	case err != nil:
		outcome, msg = "failed", err.Error()
	case !res.OK:
		outcome, msg = "failed", res.Message
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "crowdsec.machine.create", in.Name, outcome, map[string]any{"server": env, "message": msg, "sharedValue": in.SharedValue}))
	if outcome != "success" {
		platform.Error(w, 502, firstNonEmpty(msg, "CrowdSec did not register the machine"))
		return
	}
	if t, err := m.target(ctx, env); err == nil && m.Status != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
			defer cancel()
			_ = m.poll(ctx, t)
		}()
	}
	out := NewMachine{Name: in.Name, SharedValue: in.SharedValue}
	out.Stored, out.Note = m.handOff(r, in.Handoff, res.Secret)
	if !out.Stored {
		out.Credentials = res.Secret
	}
	res = agentprotocol.CrowdSecActionResult{}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, out)
}
