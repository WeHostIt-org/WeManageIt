package firewall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/idsrules"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Intrusion detection rule changes (FW7), on FW5's guarded path. A rule set
// is WeManageIt's typed Suricata rule set (idsrules.Ruleset: ET Open groups
// and signatures to turn off, suppressions, thresholds, and alert-only
// custom signatures), bound to Servers; a Server has at most one. Applying
// it is a change: previewed (the exact diff of the three files, what is
// broad, and a digest), then requested with that digest and the Server's
// and rule set's names typed back, after a recent sign-in, the Change
// Calendar and, when the policy asks, Approvals. The agent renders and
// checks it all again, refuses when Suricata runs inline, saves what it
// replaces, and restores it unless Core confirms within the window. One
// change at a time per Server; everything is off until an administrator
// turns IDS Rule Changes on, and turning it off cancels and rolls back.

// IDSApprovalKind is the kind of approvals IDS rule changes wait for.
const IDSApprovalKind = "firewall_ids"

// IDSRuleSet is a declared Suricata rule set and the Servers it is bound to
// (those the caller may read).
type IDSRuleSet struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Ruleset     idsrules.Ruleset `json:"ruleset"`
	Digest      string           `json:"digest"`
	Version     int              `json:"version"`
	Summary     []string         `json:"summary"`
	Servers     []RuleSetServer  `json:"servers"`
	UpdatedBy   string           `json:"updatedBy"`
	UpdatedAt   time.Time        `json:"updatedAt"`
	Archived    bool             `json:"archived"`
}

// IDSRuleSetInput creates or changes a rule set.
type IDSRuleSetInput struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Ruleset     idsrules.Ruleset `json:"ruleset"`
	Servers     []string         `json:"servers"`
	Version     int              `json:"version"`
}

// IDSChangeInput previews or requests a change to one Server.
type IDSChangeInput struct {
	ConfirmMode   string `json:"confirmMode"`
	WindowSeconds int    `json:"windowSeconds"`
	// UpdateSources downloads ET Open again during the change.
	UpdateSources  bool   `json:"updateSources"`
	Digest         string `json:"digest"`
	ConfirmServer  string `json:"confirmServer"`
	ConfirmRuleSet string `json:"confirmRuleSet"`
}

// IDSChangePreview is what a change would do.
type IDSChangePreview struct {
	EnvironmentID  string             `json:"environmentId"`
	Server         string             `json:"server"`
	RuleSetID      string             `json:"ruleSetId"`
	RuleSetName    string             `json:"ruleSetName"`
	RuleSetVersion int                `json:"ruleSetVersion"`
	PreviousDigest string             `json:"previousDigest"`
	NextDigest     string             `json:"nextDigest"`
	Diff           []fwrules.DiffLine `json:"diff"`
	Added          int                `json:"added"`
	Removed        int                `json:"removed"`
	Summary        []string           `json:"summary"`
	Broad          bool               `json:"broad"`
	BroadReasons   []string           `json:"broadReasons"`
	NeedsApproval  bool               `json:"needsApproval"`
	WindowSeconds  int                `json:"windowSeconds"`
	ConfirmMode    string             `json:"confirmMode"`
	UpdateSources  bool               `json:"updateSources"`
	Unchanged      bool               `json:"unchanged"`
	Warnings       []string           `json:"warnings"`
	Digest         string             `json:"digest"`
	ConfirmServer  string             `json:"confirmServer"`
	ConfirmRuleSet string             `json:"confirmRuleSet"`

	previous *idsrules.Ruleset
	next     idsrules.Ruleset
}

// IDSChange is a change to one Server, as listed.
type IDSChange struct {
	ID              string             `json:"id"`
	EnvironmentID   string             `json:"environmentId"`
	Server          string             `json:"server"`
	RuleSetID       string             `json:"ruleSetId"`
	RuleSetName     string             `json:"ruleSetName"`
	RuleSetVersion  int                `json:"ruleSetVersion"`
	State           string             `json:"state"`
	PreviousDigest  string             `json:"previousDigest"`
	NextDigest      string             `json:"nextDigest"`
	UpdateSources   bool               `json:"updateSources"`
	Diff            []fwrules.DiffLine `json:"diff"`
	WindowSeconds   int                `json:"windowSeconds"`
	ConfirmMode     string             `json:"confirmMode"`
	Broad           bool               `json:"broad"`
	BroadReasons    []string           `json:"broadReasons"`
	ApprovalID      string             `json:"approvalId"`
	Message         string             `json:"message"`
	RulesLoaded     int                `json:"rulesLoaded"`
	RulesFailed     int                `json:"rulesFailed"`
	RequestedBy     string             `json:"requestedBy"`
	RequestedByName string             `json:"requestedByName"`
	AnsweredBy      string             `json:"answeredBy"`
	CreatedAt       time.Time          `json:"createdAt"`
	AppliedAt       *time.Time         `json:"appliedAt"`
	Until           *time.Time         `json:"until"`
	FinishedAt      *time.Time         `json:"finishedAt"`
}

const idsChangeColumns = `id::text,environment_id::text,server_name,COALESCE(ruleset_id::text,''),ruleset_name,ruleset_version,state,previous_digest,next_digest,update_sources,diff,
 window_seconds,confirm_mode,broad,reasons,approval_id,message,rules_loaded,rules_failed,requested_by,requested_by_name,answered_by,created_at,applied_at,until,finished_at`

func scanIDSChange(row pgx.Row) (IDSChange, error) {
	var c IDSChange
	var diff, reasons []byte
	err := row.Scan(&c.ID, &c.EnvironmentID, &c.Server, &c.RuleSetID, &c.RuleSetName, &c.RuleSetVersion, &c.State, &c.PreviousDigest, &c.NextDigest, &c.UpdateSources, &diff,
		&c.WindowSeconds, &c.ConfirmMode, &c.Broad, &reasons, &c.ApprovalID, &c.Message, &c.RulesLoaded, &c.RulesFailed, &c.RequestedBy, &c.RequestedByName, &c.AnsweredBy,
		&c.CreatedAt, &c.AppliedAt, &c.Until, &c.FinishedAt)
	_ = json.Unmarshal(diff, &c.Diff)
	_ = json.Unmarshal(reasons, &c.BroadReasons)
	if c.Diff == nil {
		c.Diff = []fwrules.DiffLine{}
	}
	if c.BroadReasons == nil {
		c.BroadReasons = []string{}
	}
	return c, err
}

func (m *Module) openIDSChange(ctx context.Context, env string) *IDSChange {
	c, err := scanIDSChange(m.DB.QueryRow(ctx, `SELECT `+idsChangeColumns+` FROM fw_ids_changes WHERE environment_id::text=$1 AND state = ANY($2)`, env, openStates))
	if err != nil {
		return nil
	}
	return &c
}

// idsDrift compares declared, applied and observed rule files.
func idsDrift(bound bool, declared, applied string, st *agentprotocol.IDSManaged, busy bool) string {
	switch {
	case st == nil || st.Digest == "":
		return DriftUnknown
	case busy || st.Pending != nil:
		return DriftChanging
	case !bound && st.Digest != idsrules.DigestAbsent:
		return DriftUnmanaged
	case !bound:
		return DriftNone
	case applied == "":
		return DriftNotApplied
	case st.Digest != applied:
		return DriftDrifted
	case declared != applied:
		return DriftNotApplied
	}
	return DriftInSync
}

func (in *IDSRuleSetInput) clean() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || !nameRE.MatchString(in.Name):
		return errors.New("The name is 1 to 80 letters, digits, spaces and simple punctuation")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("The description is at most 500 characters")
	}
	in.Description = printable(in.Description, 2000)
	rs, err := idsrules.Normalize(in.Ruleset)
	if err != nil {
		return err
	}
	in.Ruleset = rs
	in.Servers = uniq(in.Servers)
	if len(in.Servers) > 500 {
		return errors.New("A rule set is bound to at most 500 Servers")
	}
	for _, s := range in.Servers {
		if !uuidLike(s) {
			return errors.New("Unknown Server")
		}
	}
	return nil
}

func (m *Module) idsRuleSets(ctx context.Context, u platform.User, id string, archived bool) ([]IDSRuleSet, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,rules,digest,version,updated_by,updated_at,archived_at IS NOT NULL FROM fw_ids_rulesets
 WHERE ($1='' OR id::text=$1) AND ($2 OR archived_at IS NULL) ORDER BY lower(name)`, id, archived)
	if err != nil {
		return nil, err
	}
	out := []IDSRuleSet{}
	byID := map[string]int{}
	for rows.Next() {
		var s IDSRuleSet
		var raw []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.Description, &raw, &s.Digest, &s.Version, &s.UpdatedBy, &s.UpdatedAt, &s.Archived); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(raw, &s.Ruleset)
		s.Ruleset, _ = idsrules.Normalize(s.Ruleset)
		s.Summary = idsrules.Describe(s.Ruleset)
		s.Servers = []RuleSetServer{}
		byID[s.ID] = len(out)
		out = append(out, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	all, envs := m.idsScope(ctx, u)
	brows, err := m.DB.Query(ctx, `SELECT b.ruleset_id::text,b.environment_id::text,e.name,b.applied_version,b.applied_digest FROM fw_ids_servers b JOIN environments e ON e.id=b.environment_id
 WHERE `+envFilter("b.environment_id", 1)+` ORDER BY e.name`, all, envs)
	if err != nil {
		return nil, err
	}
	type bound struct {
		set, applied string
		s            RuleSetServer
	}
	var list []bound
	for brows.Next() {
		var b bound
		if brows.Scan(&b.set, &b.s.EnvironmentID, &b.s.Name, &b.s.AppliedVersion, &b.applied) == nil {
			list = append(list, b)
		}
	}
	brows.Close()
	if err := brows.Err(); err != nil {
		return nil, err
	}
	for _, b := range list {
		i, ok := byID[b.set]
		if !ok {
			continue
		}
		st, _ := m.idsManagedOf(ctx, b.s.EnvironmentID)
		b.s.Drift = idsDrift(true, out[i].Digest, b.applied, st, m.openIDSChange(ctx, b.s.EnvironmentID) != nil)
		out[i].Servers = append(out[i].Servers, b.s)
	}
	return out, nil
}

func (m *Module) listIDSRuleSets(w http.ResponseWriter, r *http.Request) {
	list, err := m.idsRuleSets(r.Context(), platform.CurrentUser(r), "", r.URL.Query().Get("archived") == "1")
	if err != nil {
		platform.Error(w, 500, "Could not list rule sets")
		return
	}
	platform.JSON(w, 200, list)
}

// checkIDSServers refuses Servers that are not eligible or that the caller
// may not run things on.
func (m *Module) checkIDSServers(ctx context.Context, u platform.User, servers []string) (int, error) {
	for _, env := range servers {
		if _, err := m.targetOf(ctx, env); err != nil {
			return 400, errors.New("Only agent-managed Servers with host management on can have an intrusion detection rule set")
		}
		if !m.canExecute(ctx, u, env) {
			return 403, errors.New("Changing a rule set needs execute access to every Server it is or will be bound to")
		}
	}
	return 0, nil
}

func (m *Module) createIDSRuleSet(w http.ResponseWriter, r *http.Request) {
	m.writeIDSRuleSetRequest(w, r, "")
}
func (m *Module) saveIDSRuleSet(w http.ResponseWriter, r *http.Request) {
	m.writeIDSRuleSetRequest(w, r, r.PathValue("id"))
}

func (m *Module) writeIDSRuleSetRequest(w http.ResponseWriter, r *http.Request, id string) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayIDS(ctx, u) {
		platform.Error(w, 403, "Intrusion detection rule sets need the Intrusion Detection Rules right")
		return
	}
	var in IDSRuleSetInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid rule set")
		return
	}
	if err := in.clean(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var before *IDSRuleSet
	all := append([]string{}, in.Servers...)
	if id != "" {
		list, err := m.idsRuleSets(ctx, platform.User{Role: "admin"}, id, false)
		if err != nil || len(list) != 1 || !uuidLike(id) {
			platform.Error(w, 404, "Rule set not found")
			return
		}
		before = &list[0]
		for _, s := range before.Servers {
			all = append(all, s.EnvironmentID)
		}
	}
	if code, err := m.checkIDSServers(ctx, u, uniq(all)); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	code := 200
	if id == "" {
		id, code = platform.ID(), 201
	}
	if c, err := m.writeIDSRuleSet(ctx, r, u, id, in, before); err != nil {
		platform.Error(w, c, err.Error())
		return
	}
	list, _ := m.idsRuleSets(ctx, u, id, false)
	if len(list) == 1 {
		platform.JSON(w, code, list[0])
		return
	}
	platform.Error(w, 500, "Could not read the rule set")
}

// writeIDSRuleSet creates (before nil) or changes a rule set and its
// Servers, in one transaction, audited. It changes nothing on any Server.
func (m *Module) writeIDSRuleSet(ctx context.Context, r *http.Request, u platform.User, id string, in IDSRuleSetInput, before *IDSRuleSet) (int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 500, errors.New("Could not save the rule set")
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.idsrulesets'))`); err != nil {
		return 500, errors.New("Could not save the rule set")
	}
	var taken bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fw_ids_rulesets WHERE lower(name)=lower($1) AND archived_at IS NULL AND id::text<>$2)`, in.Name, id).Scan(&taken)
	if taken {
		return 409, errors.New("Another rule set has this name")
	}
	raw, _ := json.Marshal(in.Ruleset)
	digest := idsrules.Digest(in.Ruleset)
	now := m.now().UTC()
	action := "firewall.ids.ruleset.create"
	if before == nil {
		if _, err = tx.Exec(ctx, `INSERT INTO fw_ids_rulesets(id,name,description,rules,digest,version,created_by,created_at,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,1,$6,$7,$6,$7)`,
			id, in.Name, in.Description, raw, digest, u.Username, now); err != nil {
			return 500, errors.New("Could not save the rule set")
		}
	} else {
		action = "firewall.ids.ruleset.update"
		tag, err := tx.Exec(ctx, `UPDATE fw_ids_rulesets SET name=$2,description=$3,rules=$4,digest=$5,version=version+1,updated_by=$6,updated_at=$7 WHERE id::text=$1 AND version=$8 AND archived_at IS NULL`,
			id, in.Name, in.Description, raw, digest, u.Username, now, in.Version)
		if err != nil {
			return 500, errors.New("Could not save the rule set")
		}
		if tag.RowsAffected() == 0 {
			return 409, errors.New("The rule set changed since you opened it; reload and try again")
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM fw_ids_servers WHERE ruleset_id::text=$1 AND NOT (environment_id::text = ANY($2))`, id, in.Servers); err != nil {
		return 500, errors.New("Could not save the rule set")
	}
	for _, env := range in.Servers {
		if _, err = tx.Exec(ctx, `INSERT INTO fw_ids_servers(environment_id,ruleset_id,bound_by,bound_at) VALUES($1::uuid,$2::uuid,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET ruleset_id=EXCLUDED.ruleset_id,bound_by=EXCLUDED.bound_by,bound_at=EXCLUDED.bound_at WHERE fw_ids_servers.ruleset_id<>EXCLUDED.ruleset_id`,
			env, id, u.Username, now); err != nil {
			return 500, errors.New("Could not save the rule set")
		}
	}
	after := map[string]any{"name": in.Name, "rules": idsrules.Describe(in.Ruleset), "digest": digest, "servers": in.Servers}
	var prev any
	if before != nil {
		servers := []string{}
		for _, s := range before.Servers {
			servers = append(servers, s.EnvironmentID)
		}
		prev = map[string]any{"name": before.Name, "rules": before.Summary, "digest": before.Digest, "servers": servers}
	}
	if err = platform.AuditTx(ctx, tx, r, action, id, "success", prev, after); err != nil {
		return 500, errors.New("Could not save the rule set")
	}
	if err = live.Publish(ctx, tx, "/firewall/ids"); err != nil || tx.Commit(ctx) != nil {
		return 500, errors.New("Could not save the rule set")
	}
	return 0, nil
}

// archiveIDSRuleSet retires a rule set no Server is bound to; it is kept.
func (m *Module) archiveIDSRuleSet(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayIDS(ctx, u) {
		platform.Error(w, 403, "Intrusion detection rule sets need the Intrusion Detection Rules right")
		return
	}
	if !uuidLike(id) {
		platform.Error(w, 404, "Rule set not found")
		return
	}
	var bound int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_ids_servers WHERE ruleset_id::text=$1`, id).Scan(&bound)
	if bound > 0 {
		platform.Error(w, 409, "Unbind this rule set from its Servers first")
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_ids_rulesets SET archived_at=$2,updated_by=$3,updated_at=$2 WHERE id::text=$1 AND archived_at IS NULL`, id, m.now().UTC(), u.Username)
	if err != nil {
		platform.Error(w, 500, "Could not archive the rule set")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Rule set not found")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.ids.ruleset.archive", id, "success", nil))
	_ = live.Publish(ctx, m.DB, "/firewall/ids")
	w.WriteHeader(204)
}

func (m *Module) idsBusy(ctx context.Context, env string) bool {
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_ids_changes WHERE environment_id::text=$1 AND state = ANY($2)`, env, openStates).Scan(&n)
	return n > 0
}

// prepareIDS works out a change from a fresh read of the Server.
func (m *Module) prepareIDS(ctx context.Context, u platform.User, env string, in IDSChangeInput) (IDSChangePreview, error) {
	p := IDSChangePreview{EnvironmentID: env, Diff: []fwrules.DiffLine{}, Summary: []string{}, BroadReasons: []string{}, Warnings: []string{}, UpdateSources: in.UpdateSources}
	m.forgetSettings()
	s, err := m.Settings(ctx)
	if err != nil {
		return p, refuse(500, "Could not read the firewall settings")
	}
	if !s.IDSChanges {
		return p, refuse(409, "Intrusion detection rule changes are off; an administrator turns them on in the firewall settings")
	}
	if !m.mayIDS(ctx, u) {
		return p, refuse(403, "Changing intrusion detection rules needs the Intrusion Detection Rules right")
	}
	if !uuidLike(env) || !m.visibleTo(ctx, u)(env) {
		return p, refuse(404, "Server not found")
	}
	if !m.canExecute(ctx, u, env) {
		return p, refuse(403, "Changing intrusion detection rules needs execute access to the Server")
	}
	p.ConfirmMode = firstNonEmpty(in.ConfirmMode, "auto")
	if p.ConfirmMode != "auto" && p.ConfirmMode != "manual" {
		return p, refuse(400, "Confirmation is automatic or by hand")
	}
	p.WindowSeconds = in.WindowSeconds
	if p.WindowSeconds == 0 {
		p.WindowSeconds = s.RuleWindowSeconds
	}
	if p.WindowSeconds < agentprotocol.MinConfirmSeconds || p.WindowSeconds > agentprotocol.MaxConfirmSeconds {
		return p, refuse(400, "The confirmation window is 30 to 600 seconds")
	}
	t, err := m.targetOf(ctx, env)
	if err != nil {
		return p, refuse(400, errNoServer.Error())
	}
	p.Server = t.Name
	if m.AgentApproved != nil && !m.AgentApproved(ctx, t.Agent) {
		return p, refuse(409, "This Server is waiting for approval: an administrator approves it under Infrastructure → Servers before its rules can be changed")
	}
	if m.idsBusy(ctx, env) {
		return p, refuse(409, "Another intrusion detection change to this Server is waiting or under way; one runs at a time")
	}
	start := m.now().UTC()
	if m.IDSRead != nil {
		_ = m.readIDS(ctx, t)
	}
	st, at := m.idsManagedOf(ctx, env)
	switch {
	case st == nil:
		return p, refuse(409, ErrAgentPredatesIDSChanges.Error())
	case at == nil || at.Before(start.Add(-10*time.Second)):
		return p, refuse(409, "The Server's intrusion detection could not be read just now; try again")
	case !st.Writable:
		return p, refuse(409, firstNonEmpty(st.Message, "This Server's agent may not change intrusion detection rules"))
	case st.Pending != nil:
		return p, refuse(409, "A change waits for confirmation on this Server")
	case st.Digest == "":
		return p, refuse(409, "WeManageIt's rule files could not be read on this Server; try again")
	}
	// The engine must run in IDS mode: the agent checks again.
	var engines []byte
	_ = m.DB.QueryRow(ctx, `SELECT engines FROM fw_ids_hosts WHERE environment_id::text=$1`, env).Scan(&engines)
	var list []agentprotocol.IDSEngine
	_ = json.Unmarshal(engines, &list)
	running := false
	for _, e := range list {
		if e.Engine == agentprotocol.IDSSuricata && e.State == agentprotocol.IDSRunning {
			if e.Mode == agentprotocol.IDSModeInline {
				return p, refuse(409, "Suricata runs inline on this Server, where a rule could drop traffic and cut off SSH or the agent; WeManageIt changes rules only in IDS mode")
			}
			running = true
		}
	}
	if !running {
		return p, refuse(409, "Suricata is not running on this Server; install or start the Suricata add-on first")
	}
	p.PreviousDigest = st.Digest
	p.previous = st.Ruleset
	var raw []byte
	err = m.DB.QueryRow(ctx, `SELECT s.id::text,s.name,s.version,s.rules FROM fw_ids_servers b JOIN fw_ids_rulesets s ON s.id=b.ruleset_id WHERE b.environment_id::text=$1`, env).
		Scan(&p.RuleSetID, &p.RuleSetName, &p.RuleSetVersion, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, refuse(409, "No intrusion detection rule set is bound to this Server")
	}
	if err != nil {
		return p, refuse(500, "Could not read the rule set")
	}
	var rs idsrules.Ruleset
	_ = json.Unmarshal(raw, &rs)
	if p.next, err = idsrules.Normalize(rs); err != nil {
		return p, refuse(409, "The rule set is not valid: "+err.Error())
	}
	p.ConfirmServer, p.ConfirmRuleSet = t.Name, p.RuleSetName
	p.NextDigest = idsrules.Digest(p.next)
	before := ""
	switch {
	case st.Digest == idsrules.DigestForeign:
		before = "# WeManageIt's rule files were changed outside WeManageIt; they are replaced whole"
		p.Warnings = append(p.Warnings, "WeManageIt's rule files on this Server were changed outside WeManageIt. The change replaces them whole; a rollback puts those files back.")
	case p.previous != nil:
		before = idsrules.Listing(idsrules.Render(*p.previous))
	}
	p.Diff = fwrules.Diff(before, idsrules.Listing(idsrules.Render(p.next)))
	p.Added, p.Removed = fwrules.Changed(p.Diff)
	p.Summary = idsrules.Describe(p.next)
	p.Unchanged = p.PreviousDigest == p.NextDigest && !in.UpdateSources
	p.BroadReasons = idsrules.Broad(p.previous, p.next)
	if st.Digest == idsrules.DigestForeign {
		p.BroadReasons = append(p.BroadReasons, "The files were changed outside WeManageIt")
	}
	if p.Added+p.Removed > broadLines {
		p.BroadReasons = append(p.BroadReasons, fmt.Sprintf("%d changed lines", p.Added+p.Removed))
	}
	p.Broad = len(p.BroadReasons) > 0
	switch s.IDSApproval {
	case "always":
		p.NeedsApproval = true
	case "never":
		p.NeedsApproval = false
	default:
		p.NeedsApproval = p.Broad
	}
	p.Warnings = append(p.Warnings, idsCoverage)
	if len(p.next.DisabledGroups) > 0 || len(p.next.Disabled) > 0 || len(p.next.Suppress) > 0 {
		p.Warnings = append(p.Warnings, "Turning signatures off or suppressing them hides what they would have caught.")
	}
	if in.UpdateSources {
		p.Warnings = append(p.Warnings, "ET Open is downloaded again inside the Suricata container, so signatures may change beyond this diff.")
	}
	p.Digest = idsPreviewDigest(p)
	return p, nil
}

// ErrAgentPredatesIDSChanges is shown for an agent that reports nothing
// about WeManageIt's rule files.
var ErrAgentPredatesIDSChanges = errors.New("This Server's agent predates intrusion detection rule changes, or has no Suricata add-on to read; upgrade it or install the add-on")

func idsPreviewDigest(p IDSChangePreview) string {
	type canon struct {
		Env, Prev, Next, Mode, Set string
		Version, Window            int
		Sources                    bool
	}
	b, _ := json.Marshal(canon{p.EnvironmentID, p.PreviousDigest, p.NextDigest, p.ConfirmMode, p.RuleSetID, p.RuleSetVersion, p.WindowSeconds, p.UpdateSources})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func idsChangeRequest(w http.ResponseWriter, r *http.Request) (IDSChangeInput, bool) {
	var in IDSChangeInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid change")
		return in, false
	}
	in.ConfirmMode = strings.TrimSpace(in.ConfirmMode)
	return in, true
}

func (m *Module) previewIDSChange(w http.ResponseWriter, r *http.Request) {
	in, ok := idsChangeRequest(w, r)
	if !ok {
		return
	}
	p, err := m.prepareIDS(r.Context(), platform.CurrentUser(r), r.PathValue("id"), in)
	if err != nil {
		writeChangeError(w, err)
		return
	}
	platform.JSON(w, 200, p)
}

// requestIDSChange starts a previewed change once its digest and the typed
// names match, after a recent sign-in, the Change Calendar and, when the
// policy asks, Approvals.
func (m *Module) requestIDSChange(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	in, ok := idsChangeRequest(w, r)
	if !ok {
		return
	}
	deny := func(code int, msg string, details map[string]any) {
		details["reason"] = msg
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.ids.change.request", env, "denied", details))
		platform.Error(w, code, msg)
	}
	p, err := m.prepareIDS(ctx, u, env, in)
	if err != nil {
		var ce changeError
		if errors.As(err, &ce) && (ce.code == 403 || ce.code == 409) {
			deny(ce.code, ce.msg, map[string]any{"server": env})
			return
		}
		writeChangeError(w, err)
		return
	}
	details := map[string]any{"server": p.Server, "ruleSet": p.RuleSetName, "version": p.RuleSetVersion, "previous": p.PreviousDigest, "next": p.NextDigest,
		"diff": auditDiff(p.Diff), "window": p.WindowSeconds, "confirmMode": p.ConfirmMode, "updateSources": p.UpdateSources}
	if in.Digest == "" || in.Digest != p.Digest {
		platform.Error(w, 409, "The Server's rule files, the rule set or the options changed since the preview; preview it again")
		return
	}
	if strings.TrimSpace(in.ConfirmServer) != p.ConfirmServer || strings.TrimSpace(in.ConfirmRuleSet) != p.ConfirmRuleSet {
		platform.Error(w, 400, "Type the Server's name and the rule set's name to confirm")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "firewall.ids.apply", "Intrusion detection rules "+p.RuleSetName+" on "+p.Server, []string{env}); err != nil {
			deny(409, err.Error(), details)
			return
		}
	}
	s, _ := m.Settings(ctx)
	id := platform.ID()
	state := "queued"
	if p.NeedsApproval {
		state = "approval"
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.idschange:' || $1))`, env); err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	var open int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM fw_ids_changes WHERE environment_id::text=$1 AND state = ANY($2)`, env, openStates).Scan(&open); err != nil || open > 0 {
		platform.Error(w, 409, "Another intrusion detection change to this Server is waiting or under way; one runs at a time")
		return
	}
	prev, _ := json.Marshal(p.previous)
	next, _ := json.Marshal(p.next)
	diff, _ := json.Marshal(p.Diff)
	reasons, _ := json.Marshal(p.BroadReasons)
	if _, err = tx.Exec(ctx, `INSERT INTO fw_ids_changes(id,environment_id,server_name,ruleset_id,ruleset_name,ruleset_version,state,previous,next,previous_digest,next_digest,update_sources,
 diff,digest,window_seconds,confirm_mode,broad,reasons,requested_by,requested_by_name,created_at)
 VALUES($1,$2::uuid,$3,$4::uuid,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
		id, env, p.Server, p.RuleSetID, p.RuleSetName, p.RuleSetVersion, state, nullJSON(prev), next, p.PreviousDigest, p.NextDigest, p.UpdateSources,
		diff, p.Digest, p.WindowSeconds, p.ConfirmMode, p.Broad, reasons, u.ID, u.Username, m.now().UTC()); err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	details["change"], details["approval"] = id, p.NeedsApproval
	if p.NeedsApproval {
		if m.OpenApproval == nil {
			platform.Error(w, 409, "This change needs approval, and Approvals are not available in this edition")
			return
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: IDSApprovalKind, RunID: id, Key: "change", SourceID: id, SourceName: "Intrusion Detection",
			Title:       "Intrusion detection rule change on " + p.Server,
			Description: fmt.Sprintf("%s asks to apply the rule set %s (version %d) on %s: %d lines added, %d removed. %s The agent restores the previous rules unless the change is confirmed within %d seconds.", u.Username, p.RuleSetName, p.RuleSetVersion, p.Server, p.Added, p.Removed, strings.Join(p.BroadReasons, "; "), p.WindowSeconds),
			RequireAuth: true, DisallowSelf: !s.IDSSelfApproval, Groups: s.IDSApprovalGroups, Roles: []string{"admin", "operator"}, Timeout: 24 * time.Hour, StartedBy: u})
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE fw_ids_changes SET approval_id=$2 WHERE id::text=$1`, id, a.ID); err != nil {
			platform.Error(w, 500, "Could not start the change")
			return
		}
		details["approvalId"] = a.ID
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "firewall.ids.change.request", id, "success", details)); err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall/ids"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	if !p.NeedsApproval {
		m.launchIDSChange(id)
	}
	c, _ := scanIDSChange(m.DB.QueryRow(ctx, `SELECT `+idsChangeColumns+` FROM fw_ids_changes WHERE id::text=$1`, id))
	platform.JSON(w, 202, c)
}

// IDSApprovalPermit: only someone who may change this Server's IDS rules
// answers its approval.
func (m *Module) IDSApprovalPermit(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	c, err := scanIDSChange(m.DB.QueryRow(ctx, `SELECT `+idsChangeColumns+` FROM fw_ids_changes WHERE id::text=$1`, a.RunID))
	if err != nil {
		return false, "The change is not found"
	}
	if !m.mayIDS(ctx, u) || !m.canExecute(ctx, u, c.EnvironmentID) {
		return false, "Answering needs the Intrusion Detection Rules right and execute access to the Server"
	}
	return true, ""
}

// IDSApprovalResolved runs an approved change, or closes a rejected one.
func (m *Module) IDSApprovalResolved(ctx context.Context, a approvals.Approval) {
	if a.State != "approved" {
		tag, err := m.DB.Exec(ctx, `UPDATE fw_ids_changes SET state='rejected',message=$2,answered_by=$3,finished_at=$4 WHERE id::text=$1 AND state='approval'`, a.RunID, a.Failure(), a.Responder, m.now().UTC())
		if err == nil && tag.RowsAffected() > 0 {
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, Action: "firewall.ids.change.rejected", Resource: a.RunID, Outcome: "success", Details: map[string]any{"approval": a.ID, "state": a.State}})
			_ = live.Publish(ctx, m.DB, "/firewall/ids")
		}
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_ids_changes SET state='queued',answered_by=$2 WHERE id::text=$1 AND state='approval'`, a.RunID, a.Responder)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, Action: "firewall.ids.change.approved", Resource: a.RunID, Outcome: "success", Details: map[string]any{"approval": a.ID}})
	_ = live.Publish(ctx, m.DB, "/firewall/ids")
	m.launchIDSChange(a.RunID)
}

// idsChangeHook replaces running a change in tests.
var idsChangeHook func(m *Module, id string)

func (m *Module) launchIDSChange(id string) {
	if idsChangeHook != nil {
		idsChangeHook(m, id)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(agentprotocol.MaxConfirmSeconds+480)*time.Second)
		defer cancel()
		if err := m.runIDSChange(ctx, id); err != nil {
			slog.WarnContext(ctx, "Firewall: intrusion detection change failed", "change", id, "error", err)
		}
	}()
}

type idsChangeRow struct {
	IDSChange
	next idsrules.Ruleset
}

func (m *Module) loadIDSChange(ctx context.Context, id string) (idsChangeRow, error) {
	var c idsChangeRow
	var next []byte
	var err error
	c.IDSChange, err = scanIDSChange(m.DB.QueryRow(ctx, `SELECT `+idsChangeColumns+` FROM fw_ids_changes WHERE id::text=$1`, id))
	if err != nil {
		return c, err
	}
	if err = m.DB.QueryRow(ctx, `SELECT next FROM fw_ids_changes WHERE id::text=$1`, id).Scan(&next); err != nil {
		return c, err
	}
	err = json.Unmarshal(next, &c.next)
	return c, err
}

func (m *Module) idsAudit(ctx context.Context, c idsChangeRow, action, outcome string, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["server"], details["ruleSet"], details["version"], details["diff"] = c.Server, c.RuleSetName, c.RuleSetVersion, auditDiff(c.Diff)
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: c.RequestedByName, ActorID: c.RequestedBy, Action: action, Resource: c.ID, Outcome: outcome, Details: details})
}

func (m *Module) finishIDSChange(ctx context.Context, id, from, state, msg string) bool {
	tag, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_ids_changes SET state=$3,message=$4,finished_at=$5 WHERE id::text=$1 AND state=$2`, id, from, state, clip(msg, 500), m.now().UTC())
	ok := err == nil && tag.RowsAffected() > 0
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall/ids")
	return ok
}

func (m *Module) noteIDSApplied(ctx context.Context, c idsChangeRow) {
	ctx = context.WithoutCancel(ctx)
	_, _ = m.DB.Exec(ctx, `UPDATE fw_ids_servers SET applied_digest=$2,applied_version=$3,applied_at=$4 WHERE environment_id::text=$1 AND ruleset_id::text=$5`,
		c.EnvironmentID, c.NextDigest, c.RuleSetVersion, m.now().UTC(), c.RuleSetID)
	if t, err := m.targetOf(ctx, c.EnvironmentID); err == nil && m.IDSRead != nil {
		_ = m.readIDS(ctx, t)
	}
}

// runIDSChange applies a queued change through the agent.
func (m *Module) runIDSChange(ctx context.Context, id string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE fw_ids_changes SET state='applying',applied_at=$2 WHERE id::text=$1 AND state='queued'`, id, m.now().UTC())
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("The change is not waiting to run")
	}
	c, err := m.loadIDSChange(ctx, id)
	if err != nil {
		return err
	}
	fail := func(msg string) error {
		m.finishIDSChange(ctx, id, "applying", "failed", msg)
		m.idsAudit(ctx, c, "firewall.ids.change.apply", "failure", map[string]any{"reason": msg})
		return errors.New(msg)
	}
	m.forgetSettings()
	if s, err := m.Settings(ctx); err != nil || !s.IDSChanges {
		return fail("Intrusion detection rule changes were turned off")
	}
	t, err := m.targetOf(ctx, c.EnvironmentID)
	if err != nil || m.IDSApply == nil {
		return fail("The Server no longer has host management on")
	}
	if m.AgentApproved != nil && !m.AgentApproved(ctx, t.Agent) {
		return fail("This Server is waiting for approval")
	}
	if m.IDSRead != nil {
		_ = m.readIDS(ctx, t)
	}
	if st, _ := m.idsManagedOf(ctx, c.EnvironmentID); st == nil || st.Digest != c.PreviousDigest {
		return fail("WeManageIt's rule files on this Server changed since the preview; preview the change again")
	}
	files := idsrules.FilesDigest(idsrules.Render(c.next))
	res, err := m.IDSApply(ctx, t.Agent, agentprotocol.IDSApplyRequest{ChangeID: id, Ruleset: c.next, FilesDigest: files, PreviousDigest: c.PreviousDigest, UpdateSources: c.UpdateSources, WindowSeconds: c.WindowSeconds})
	if err != nil {
		return fail("The agent did not answer (" + printable(err.Error(), 200) + "). If it applied the change, it restores the previous rules by itself when the window ends.")
	}
	res.Message = printable(res.Message, 500)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_ids_changes SET rules_loaded=$2,rules_failed=$3 WHERE id::text=$1`, id, max(res.RulesLoaded, 0), max(res.RulesFailed, 0))
	switch res.State {
	case agentprotocol.ApplyUnchanged:
		m.finishIDSChange(ctx, id, "applying", "unchanged", "The Server already had these rules")
		m.idsAudit(ctx, c, "firewall.ids.change.apply", "success", map[string]any{"result": "unchanged"})
		m.noteIDSApplied(ctx, c)
		return nil
	case agentprotocol.ApplyApplied:
	default:
		return fail(firstNonEmpty(res.Message, "The agent refused the change"))
	}
	until := m.now().UTC().Add(time.Duration(c.WindowSeconds) * time.Second)
	if res.Until != nil && res.Until.Before(until.Add(time.Minute)) {
		until = res.Until.UTC()
	}
	if _, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_ids_changes SET state='confirming',applied_at=$2,until=$3 WHERE id::text=$1 AND state='applying'`, id, m.now().UTC(), until); err != nil {
		return err
	}
	m.idsAudit(ctx, c, "firewall.ids.change.apply", "success", map[string]any{"result": "applied", "until": until, "rulesLoaded": res.RulesLoaded, "rulesFailed": res.RulesFailed})
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall/ids")
	if c.ConfirmMode == "auto" {
		wait := confirmDelay
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(wait):
			}
			if m.now().After(until.Add(-2 * time.Second)) {
				return nil
			}
			if done, err := m.confirmIDSChange(ctx, id, ""); done || err == nil {
				return nil
			}
			wait = 5 * time.Second
		}
	}
	return nil
}

var errIDSOff = errors.New("Intrusion detection rule changes were turned off, so the change is not kept; it is rolled back, by the agent when the window ends if it cannot be reached now")

// confirmIDSChange sends the confirmation; done when the change reached its
// end.
func (m *Module) confirmIDSChange(ctx context.Context, id, by string) (bool, error) {
	c, err := m.loadIDSChange(ctx, id)
	if err != nil {
		return true, err
	}
	if c.State != "confirming" {
		return true, nil
	}
	m.forgetSettings()
	if s, err := m.Settings(ctx); err != nil || !s.IDSChanges {
		if uerr := m.undoIDS(ctx, id, "Stopped: intrusion detection rule changes were turned off", firstNonEmpty(by, "Core")); uerr != nil {
			return false, errIDSOff
		}
		return true, errIDSOff
	}
	t, err := m.targetOf(ctx, c.EnvironmentID)
	if err != nil || m.IDSConfirm == nil {
		return false, errors.New("The Server cannot be reached")
	}
	res, err := m.IDSConfirm(ctx, t.Agent, agentprotocol.FirewallChangeRequest{ChangeID: id})
	if err != nil {
		return false, err
	}
	details := map[string]any{"by": firstNonEmpty(by, "Core, once the agent reached it after the change")}
	switch res.State {
	case agentprotocol.ChangeConfirmed:
		if m.finishIDSChange(ctx, id, "confirming", "confirmed", "") {
			m.idsAudit(ctx, c, "firewall.ids.change.confirm", "success", details)
			m.noteIDSApplied(ctx, c)
		}
		return true, nil
	case agentprotocol.ChangeRolledBack:
		if m.finishIDSChange(ctx, id, "confirming", "rolled_back", firstNonEmpty(printable(res.Message, 300), "The agent restored the previous rules")) {
			details["reason"] = printable(res.Message, 300)
			m.idsAudit(ctx, c, "firewall.ids.change.rollback", "success", details)
		}
		return true, nil
	case agentprotocol.ChangeUnknown:
		m.finishIDSChange(ctx, id, "confirming", "failed", "The agent has no record of this change")
		m.idsAudit(ctx, c, "firewall.ids.change.confirm", "failure", map[string]any{"reason": "unknown to the agent"})
		return true, nil
	}
	return false, errors.New(firstNonEmpty(printable(res.Message, 300), "The agent could not confirm"))
}

// idsChangeFor reads a change on a Server the caller may read.
func (m *Module) idsChangeFor(w http.ResponseWriter, r *http.Request, id string) (IDSChange, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !uuidLike(id) {
		platform.Error(w, 404, "Change not found")
		return IDSChange{}, false
	}
	all, envs := m.idsScope(ctx, u)
	c, err := scanIDSChange(m.DB.QueryRow(ctx, `SELECT `+idsChangeColumns+` FROM fw_ids_changes WHERE id::text=$1 AND `+envFilter("environment_id", 2), id, all, envs))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Change not found")
		return c, false
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the change")
		return c, false
	}
	return c, true
}

func (m *Module) keepIDSChange(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	c, ok := m.idsChangeFor(w, r, id)
	if !ok {
		return
	}
	if !m.mayIDS(ctx, u) || !m.canExecute(ctx, u, c.EnvironmentID) {
		platform.Error(w, 403, "Keeping a change needs the Intrusion Detection Rules right and execute access to the Server")
		return
	}
	if c.State != "confirming" {
		platform.Error(w, 409, "This change is not waiting for confirmation")
		return
	}
	if _, err := m.confirmIDSChange(ctx, id, u.Username); errors.Is(err, errIDSOff) {
		platform.Error(w, 409, err.Error())
		return
	} else if err != nil {
		platform.Error(w, 502, "The agent could not be reached: "+printable(err.Error(), 200)+". Unless it is reached before the window ends, it restores the previous rules.")
		return
	}
	out, _ := scanIDSChange(m.DB.QueryRow(ctx, `SELECT `+idsChangeColumns+` FROM fw_ids_changes WHERE id::text=$1`, id))
	platform.JSON(w, 200, out)
}

func (m *Module) rollbackIDSChange(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	c, ok := m.idsChangeFor(w, r, id)
	if !ok {
		return
	}
	if !(u.Role == "admin" || c.RequestedBy == u.ID || m.mayIDS(ctx, u)) || !m.canExecute(ctx, u, c.EnvironmentID) {
		platform.Error(w, 403, "Rolling back needs the Intrusion Detection Rules right and execute access to the Server")
		return
	}
	if err := m.undoIDS(ctx, c.ID, "Rolled back by "+u.Username, u.Username); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	out, _ := scanIDSChange(m.DB.QueryRow(ctx, `SELECT `+idsChangeColumns+` FROM fw_ids_changes WHERE id::text=$1`, id))
	platform.JSON(w, 200, out)
}

// undoIDS cancels a waiting change or has the agent restore the previous
// rules of one in its window.
func (m *Module) undoIDS(ctx context.Context, id, why, by string) error {
	c, err := m.loadIDSChange(ctx, id)
	if err != nil {
		return errors.New("Change not found")
	}
	switch c.State {
	case "approval", "queued":
		if !m.finishIDSChange(ctx, id, c.State, "cancelled", why) {
			return errors.New("The change already moved on; reload")
		}
		if m.CloseApproval != nil && c.State == "approval" {
			m.CloseApproval(ctx, IDSApprovalKind, id)
		}
		m.idsAudit(ctx, c, "firewall.ids.change.cancel", "success", map[string]any{"by": by})
		return nil
	case "confirming":
		t, err := m.targetOf(ctx, c.EnvironmentID)
		if err != nil || m.IDSRollback == nil {
			return errors.New("The Server cannot be reached; the agent restores the previous rules by itself when the window ends")
		}
		res, err := m.IDSRollback(ctx, t.Agent, agentprotocol.FirewallChangeRequest{ChangeID: id})
		if err != nil {
			return errors.New("The agent could not be reached (" + printable(err.Error(), 200) + "); it restores the previous rules by itself when the window ends")
		}
		switch res.State {
		case agentprotocol.ChangeRolledBack:
			if m.finishIDSChange(ctx, id, "confirming", "rolled_back", why) {
				m.idsAudit(ctx, c, "firewall.ids.change.rollback", "success", map[string]any{"by": by})
			}
			return nil
		case agentprotocol.ChangeConfirmed:
			return errors.New("The change was already confirmed; apply another rule set to undo it")
		}
		return errors.New(firstNonEmpty(printable(res.Message, 300), "The agent could not roll back"))
	}
	return errors.New("This change already finished")
}

// listIDSChanges lists changes on Servers the caller may read, newest first.
func (m *Module) listIDSChanges(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	server := r.URL.Query().Get("server")
	if server != "" && !uuidLike(server) {
		platform.Error(w, 400, "Unknown Server")
		return
	}
	all, envs := m.idsScope(ctx, u)
	rows, err := m.DB.Query(ctx, `SELECT `+idsChangeColumns+` FROM fw_ids_changes WHERE ($1='' OR environment_id::text=$1) AND `+envFilter("environment_id", 2)+`
 ORDER BY created_at DESC LIMIT 100`, server, all, envs)
	if err != nil {
		platform.Error(w, 500, "Could not list changes")
		return
	}
	defer rows.Close()
	out := []IDSChange{}
	for rows.Next() {
		if c, err := scanIDSChange(rows); err == nil {
			out = append(out, c)
		}
	}
	platform.JSON(w, 200, out)
}

// settleIDSChanges finds out what happened to changes whose window passed
// without Core confirming them.
func (m *Module) settleIDSChanges(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,environment_id::text,until FROM fw_ids_changes WHERE state='confirming' AND until < $1`, m.now().Add(-15*time.Second))
	if err != nil {
		return
	}
	type due struct {
		id, env string
		until   time.Time
	}
	var list []due
	for rows.Next() {
		var d due
		var until *time.Time
		if rows.Scan(&d.id, &d.env, &until) == nil && until != nil {
			d.until = *until
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		c, err := m.loadIDSChange(ctx, d.id)
		if err != nil {
			continue
		}
		if t, err := m.targetOf(ctx, d.env); err == nil && m.IDSRead != nil {
			_ = m.readIDS(ctx, t)
		}
		st, _ := m.idsManagedOf(ctx, d.env)
		switch {
		case st != nil && st.LastRollback != nil && st.LastRollback.ChangeID == d.id:
			if m.finishIDSChange(ctx, d.id, "confirming", "rolled_back", firstNonEmpty(st.LastRollback.Reason, "The agent restored the previous rules")) {
				m.idsAudit(ctx, c, "firewall.ids.change.rollback", "success", map[string]any{"by": "the agent", "reason": st.LastRollback.Reason, "restored": st.LastRollback.OK})
			}
		case st != nil && st.Confirmed == d.id:
			if m.finishIDSChange(ctx, d.id, "confirming", "confirmed", "") {
				m.idsAudit(ctx, c, "firewall.ids.change.confirm", "success", map[string]any{"by": "found confirmed on the agent"})
				m.noteIDSApplied(ctx, c)
			}
		case m.now().After(d.until.Add(10 * time.Minute)):
			if m.finishIDSChange(ctx, d.id, "confirming", "failed", "The agent was not reached after the window; unconfirmed, it restores the previous rules by itself") {
				m.idsAudit(ctx, c, "firewall.ids.change.rollback", "failure", map[string]any{"reason": "agent not reached"})
			}
		}
	}
	if tag, err := m.DB.Exec(ctx, `UPDATE fw_ids_changes SET state='failed',message='Interrupted: Core stopped while applying; the agent restores the previous rules unless confirmed',finished_at=$2
 WHERE state='applying' AND COALESCE(applied_at,created_at) < $1`, m.now().Add(-15*time.Minute), m.now().UTC()); err == nil && tag.RowsAffected() > 0 {
		_ = live.Publish(ctx, m.DB, "/firewall/ids")
	}
}

// stopAllIDSChanges is the kill switch: waiting changes are cancelled and
// changes in their window rolled back.
func (m *Module) stopAllIDSChanges(ctx context.Context, by string) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_ids_changes WHERE state IN ('approval','queued','confirming')`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := m.undoIDS(ctx, id, "Stopped: intrusion detection rule changes were turned off", by); err != nil {
			slog.WarnContext(ctx, "Firewall: stopping an intrusion detection change failed", "change", id, "error", err)
		}
	}
}

var _ = strconv.Itoa
