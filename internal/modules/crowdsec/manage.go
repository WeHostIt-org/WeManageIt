package crowdsec

import (
	"context"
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
 state text NOT NULL DEFAULT 'open' CHECK(state IN ('open','applied','stale')), request_id uuid,
 created_by text NOT NULL DEFAULT '', created_by_name text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL);
CREATE INDEX crowdsec_plans_env ON crowdsec_plans(environment_id, created_at DESC);
CREATE TABLE crowdsec_backups(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 reason text NOT NULL CHECK(reason IN ('scheduled','manual','before-change')), files integer NOT NULL DEFAULT 0, size bigint NOT NULL DEFAULT 0,
 includes jsonb NOT NULL DEFAULT '{}', manifest jsonb NOT NULL DEFAULT '[]', sealed text NOT NULL, sealed_tenant text NOT NULL DEFAULT '',
 digest text NOT NULL, note text NOT NULL DEFAULT '', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL);
CREATE INDEX crowdsec_backups_env ON crowdsec_backups(environment_id, created_at DESC);
CREATE TABLE crowdsec_hub_holds(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, kind text NOT NULL, name text NOT NULL,
 reason text NOT NULL DEFAULT '', held_by text NOT NULL DEFAULT '', held_at timestamptz NOT NULL, PRIMARY KEY(environment_id, kind, name));
CREATE TABLE crowdsec_seen(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, kind text NOT NULL CHECK(kind IN ('bouncer','machine')),
 name text NOT NULL, last_seen timestamptz NOT NULL, PRIMARY KEY(environment_id, kind, name));
INSERT INTO module_migrations VALUES('crowdsec',2);`

// planTTL is how long a plan may be applied.
const planTTL = 30 * time.Minute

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

// browserOnly refuses API keys and AI clients where a person must confirm
// with a recent sign-in.
func browserOnly(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") != "" {
		platform.Error(w, 403, "Apply CrowdSec plans from a browser session")
		return false
	}
	return true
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
func (m *Module) readConfig(ctx context.Context, agent string, inspect []agentprotocol.CrowdSecHubOp) (agentprotocol.CrowdSecConfig, error) {
	if m.Config == nil {
		return agentprotocol.CrowdSecConfig{}, refuse(409, "This edition does not manage CrowdSec's configuration")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cfg, err := m.Config(ctx, agent, agentprotocol.CrowdSecConfigRequest{Inspect: inspect})
	if err != nil {
		return cfg, refuse(502, err.Error())
	}
	if cfg.State != agentprotocol.CrowdSecOK {
		return cfg, refuse(409, firstNonEmpty(cfg.Message, "CrowdSec did not answer"))
	}
	return cfg, nil
}

// Hold keeps a hub item from upgrades made through WeManageIt.
type Hold struct {
	Kind   string    `json:"kind"`
	Name   string    `json:"name"`
	Reason string    `json:"reason"`
	HeldBy string    `json:"heldBy"`
	HeldAt time.Time `json:"heldAt"`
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

// holds is a Server's held items by kind:name.
func (m *Module) holds(ctx context.Context, env string) map[string]bool {
	out := map[string]bool{}
	rows, err := m.DB.Query(ctx, `SELECT kind,name FROM crowdsec_hub_holds WHERE environment_id::text=$1`, env)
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
	rows, err := m.DB.Query(ctx, `SELECT kind,name,reason,held_by,held_at FROM crowdsec_hub_holds WHERE environment_id::text=$1 ORDER BY kind,name`, env)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hold{}
	for rows.Next() {
		var h Hold
		if err := rows.Scan(&h.Kind, &h.Name, &h.Reason, &h.HeldBy, &h.HeldAt); err != nil {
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

// config shows a Server's hub catalog, masked configuration and health
// (administrators). It is read live and not kept.
func (m *Module) config(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, env := r.Context(), r.PathValue("id")
	_, agent, _, err := m.managedServer(ctx, env)
	if err != nil {
		answer(w, err)
		return
	}
	cfg, err := m.readConfig(ctx, agent, nil)
	if err != nil {
		answer(w, err)
		return
	}
	holds, err := m.holdList(ctx, env)
	if err != nil {
		platform.Error(w, 500, "Could not read the held hub items")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, ConfigView{Config: cfg, Holds: holds, Findings: findings(cfg)})
}

// holdItem holds a hub item against upgrades, or lets it go (audited).
func (m *Module) holdItem(w http.ResponseWriter, r *http.Request) {
	if !strictAdmin(w, r) {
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
	var err error
	if in.Hold {
		_, err = m.DB.Exec(ctx, `INSERT INTO crowdsec_hub_holds(environment_id,kind,name,reason,held_by,held_at) VALUES($1::uuid,$2,$3,$4,$5,$6)
 ON CONFLICT(environment_id,kind,name) DO UPDATE SET reason=EXCLUDED.reason,held_by=EXCLUDED.held_by,held_at=EXCLUDED.held_at`, env, in.Kind, in.Name, in.Reason, u.Username, m.now())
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
	State      string     `json:"state"`
	RequestID  string     `json:"requestId,omitempty"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	Approval   bool       `json:"approval"`
	ChangeKind string     `json:"changeKind"`
}

// planBody is what a plan applies, as stored.
type planBody struct {
	Hub       []agentprotocol.CrowdSecHubOp      `json:"hub,omitempty"`
	HubUpdate bool                               `json:"hubUpdate,omitempty"`
	Files     []agentprotocol.CrowdSecFileChange `json:"files,omitempty"`
	BackupID  string                             `json:"backupId,omitempty"`
	Digest    string                             `json:"digest,omitempty"`
	Database  bool                               `json:"database,omitempty"`
}

// changeKind is the Change Calendar kind of a plan.
func changeKind(kind string) string {
	switch kind {
	case "hub":
		return "crowdsec.hub.change"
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
		p, body, err = m.templatePlan(ctx, agent, in)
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
	raw, _ := json.Marshal(body)
	p.ID, p.ServerID, p.ServerName, p.Kind, p.State = platform.ID(), env, name, in.Kind, "open"
	p.Hash = planHash(env, in.Kind, raw, p.StateHash)
	p.CreatedBy, p.CreatedAt, p.ExpiresAt = u.Username, m.now(), m.now().Add(planTTL)
	p.Approval, p.ChangeKind = s.ConfigApproval, changeKind(in.Kind)
	summary, _ := json.Marshal(p)
	if _, err = m.DB.Exec(ctx, `INSERT INTO crowdsec_plans(id,environment_id,kind,body,summary,plan_hash,state_hash,created_by,created_by_name,created_at,expires_at)
 VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, p.ID, env, in.Kind, raw, summary, p.Hash, p.StateHash, u.ID, u.Username, p.CreatedAt, p.ExpiresAt); err != nil {
		platform.Error(w, 500, "Could not record the plan")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "crowdsec.plan.create", p.ID, "success", map[string]any{"server": env, "kind": in.Kind, "label": p.Label, "hash": p.Hash}))
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, p)
}

// loadPlan reads a plan of a Server.
func (m *Module) loadPlan(ctx context.Context, env, id string) (Plan, planBody, error) {
	var p Plan
	var body planBody
	var rawSummary, rawBody []byte
	var state, requestID string
	err := m.DB.QueryRow(ctx, `SELECT summary,body,state,COALESCE(request_id::text,'') FROM crowdsec_plans WHERE id::text=$1 AND environment_id::text=$2`, id, env).Scan(&rawSummary, &rawBody, &state, &requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, body, refuse(404, "No such plan")
	}
	if err != nil {
		return p, body, err
	}
	if json.Unmarshal(rawSummary, &p) != nil || json.Unmarshal(rawBody, &body) != nil {
		return p, body, refuse(500, "The plan cannot be read")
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
	cfg, err := m.readConfig(ctx, agent, inspect)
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
			it.Note = "Changed locally on this Server: " + map[string]string{crowdsecconf.Upgrade: "upgrading overwrites the local changes", crowdsecconf.Remove: "removing deletes the local changes"}[op.Action]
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
	p.Reload, p.StateHash = "reload", cfg.StateHash
	p.Label = hubLabel(in.Hub)
	return p, planBody{Hub: in.Hub, HubUpdate: in.HubUpdate}, nil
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
func (m *Module) templatePlan(ctx context.Context, agent string, in PlanInput) (Plan, planBody, error) {
	var p Plan
	if in.Template == nil {
		return p, planBody{}, refuse(400, "Choose a template")
	}
	rel, content, err := crowdsecconf.Render(*in.Template)
	if err != nil {
		return p, planBody{}, refuse(400, err.Error())
	}
	cfg, err := m.readConfig(ctx, agent, nil)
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
		masked, _, err := crowdsecconf.MaskYAML(content)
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
	p.Reload, p.StateHash = "reload", cfg.StateHash
	return p, body, nil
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
	cfg, err := m.readConfig(ctx, agent, nil)
	if err != nil {
		answer(w, err)
		return
	}
	if cfg.StateHash != p.StateHash {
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
		plan: true, label: p.Label, params: map[string]any{"plan": p.ID, "server": env, "kind": p.Kind, "label": p.Label, "force": in.ForceTainted, "hash": p.Hash}}
	req, err := m.record(ctx, r, sub)
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_plans SET state='open' WHERE id::text=$1 AND state='applied' AND request_id IS NULL`, p.ID)
		answer(w, err)
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_plans SET request_id=$2::uuid WHERE id::text=$1`, p.ID, req.ID)
	platform.JSON(w, 202, req)
}

// executePlan runs an approved plan: a backup first, then the agent
// applies it against the plan's state, tests, reloads and checks health,
// putting everything back when that fails.
func (m *Module) executePlan(ctx context.Context, id, planID string, rawSteps, rawParams []byte, actor, name string) error {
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
	_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
	srv, agent, _, err := m.managedServer(ctx, env)
	if err != nil || m.Apply == nil {
		return finish("failed", "CrowdSec is not running on this Server; nothing was changed", nil)
	}
	in := agentprotocol.CrowdSecApply{ExpectState: p.StateHash, HubUpdate: body.HubUpdate, Hub: body.Hub, Force: force && len(p.Tainted) > 0, Files: body.Files}
	if p.Kind == "restore" {
		a, err := m.openBackup(ctx, env, body.BackupID)
		if err != nil || a.digest != body.Digest {
			return finish("failed", "The backup cannot be opened for this Server; nothing was changed", nil)
		}
		in.Files = restoreFiles(a)
		if body.Database {
			in.Database = a.Database
		}
	}
	// Keep what is there now first: a change is never made without a way
	// back.
	if _, err := m.takeBackup(ctx, env, srv, agent, "before-change", name, "Before: "+p.Label); err != nil {
		return finish("failed", "Could not keep a backup before the change, so nothing was changed: "+err.Error(), nil)
	}
	actx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	res, err := m.Apply(actx, agent, in)
	if err != nil {
		return finish("failed", "The agent did not apply the plan: "+err.Error(), nil)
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
// this once.
type NewMachine struct {
	Name        string `json:"name"`
	Credentials string `json:"credentials"`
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
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || !objectName.MatchString(strings.TrimSpace(in.Name)) {
		platform.Error(w, 400, "Name the machine in letters, digits, dots, dashes and underscores")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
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
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "crowdsec.machine.create", in.Name, outcome, map[string]any{"server": env, "message": msg}))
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
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, NewMachine{Name: in.Name, Credentials: res.Secret})
}
