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
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Host firewall management (FW5), the first phase that changes a host.
//
// Rule sets are WeManageIt's declared rules (fwrules.Ruleset), bound to
// Servers; a Server has at most one. Applying one to a Server is a change:
// previewed (the exact diff of WeManageIt's table, the management paths
// checked against the resulting ruleset, and a digest), then requested with
// that digest and the Server's and rule set's names typed back, after a
// recent sign-in, the Change Calendar and, when the policy asks, Approvals.
// The agent checks it all again, saves the table it replaces, loads the new
// one atomically and restores the saved one by itself unless Core confirms
// within the window (fwmanage.go on the agent). One change at a time per
// Server. Everything is off until an administrator turns Rule Changes on.
//
// Only WeManageIt's own nftables table, or its own part of another engine's
// rules (fwrules/native.go), is ever written; bans and unbans
// stay with the Fail2ban and CrowdSec modules and their own guards.

// schemaRules is FW5's tables.
const schemaRules = `
CREATE TABLE fw_rulesets(
 id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '',
 rules jsonb NOT NULL, digest text NOT NULL, template text NOT NULL DEFAULT '', version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL,
 archived_at timestamptz);
CREATE UNIQUE INDEX fw_rulesets_name ON fw_rulesets(lower(name)) WHERE archived_at IS NULL;
CREATE TABLE fw_ruleset_servers(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 ruleset_id uuid NOT NULL REFERENCES fw_rulesets(id),
 applied_digest text NOT NULL DEFAULT '', applied_version integer NOT NULL DEFAULT 0, applied_at timestamptz,
 drift text NOT NULL DEFAULT '', drift_since timestamptz, bound_by text NOT NULL DEFAULT '', bound_at timestamptz NOT NULL);
CREATE INDEX fw_ruleset_servers_set ON fw_ruleset_servers(ruleset_id);
CREATE TABLE fw_rule_applications(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, server_name text NOT NULL DEFAULT '',
 ruleset_id uuid REFERENCES fw_rulesets(id), ruleset_name text NOT NULL DEFAULT '', ruleset_version integer NOT NULL DEFAULT 0,
 kind text NOT NULL CHECK(kind IN ('apply','remove')),
 state text NOT NULL CHECK(state IN ('approval','queued','applying','confirming','confirmed','unchanged','rolled_back','failed','rejected','cancelled')),
 previous jsonb, next jsonb, previous_digest text NOT NULL, next_digest text NOT NULL, script_digest text NOT NULL,
 diff jsonb NOT NULL DEFAULT '[]', checks jsonb NOT NULL DEFAULT '[]', probes jsonb NOT NULL DEFAULT '[]', digest text NOT NULL,
 window_seconds integer NOT NULL, confirm_mode text NOT NULL CHECK(confirm_mode IN ('auto','manual')),
 broad boolean NOT NULL DEFAULT false, approval_id text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '',
 requested_by text NOT NULL DEFAULT '', requested_by_name text NOT NULL DEFAULT '', answered_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, applied_at timestamptz, until timestamptz, finished_at timestamptz);
CREATE UNIQUE INDEX fw_rule_applications_one ON fw_rule_applications(environment_id) WHERE state IN ('approval','queued','applying','confirming');
CREATE INDEX fw_rule_applications_env ON fw_rule_applications(environment_id, created_at DESC);
ALTER TABLE fw_hosts ADD COLUMN managed jsonb;
INSERT INTO module_migrations VALUES('firewall',5);`

// RulesRight lets its holder manage rule sets and change the host firewall
// of the Servers they may run things on (the right's Applies To).
const RulesRight = "firewall.rules"

// RulesApprovalKind is the kind of approvals rule changes wait for.
const RulesApprovalKind = "firewall_rules"

// broadLines is how many changed lines make a change broad.
const broadLines = 20

// openStates are a change still under way; one at a time per Server.
var openStates = []string{"approval", "queued", "applying", "confirming"}

// RuleSet is a declared rule set and the Servers it is bound to (those the
// caller may read).
type RuleSet struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Ruleset     fwrules.Ruleset `json:"ruleset"`
	Digest      string          `json:"digest"`
	Template    string          `json:"template"`
	Version     int             `json:"version"`
	Servers     []RuleSetServer `json:"servers"`
	Groups      []RuleSetGroup  `json:"groups"`
	// Devices are the firewall devices it is for (administrators only).
	Devices   []RuleSetDevice  `json:"devices"`
	Rules     []RuleSetRuleRow `json:"rules"`
	CreatedBy string           `json:"createdBy"`
	UpdatedBy string           `json:"updatedBy"`
	UpdatedAt time.Time        `json:"updatedAt"`
	Archived  bool             `json:"archived"`
}

// RuleSetRuleRow is a rule in words.
type RuleSetRuleRow struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// RuleSetServer is a Server a rule set is bound to.
type RuleSetServer struct {
	EnvironmentID  string `json:"environmentId"`
	Name           string `json:"name"`
	Drift          string `json:"drift"`
	AppliedVersion int    `json:"appliedVersion"`
	// GroupID is the group the Server has the rule set through.
	GroupID string `json:"groupId,omitempty"`
}

// RuleSetInput creates or changes a rule set.
type RuleSetInput struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Ruleset     fwrules.Ruleset `json:"ruleset"`
	Template    string          `json:"template"`
	// Servers are those bound by hand, Groups the groups whose Servers all
	// have the rule set. Leaving Groups out keeps the ones it has.
	Servers []string  `json:"servers"`
	Groups  *[]string `json:"groups"`
	Version int       `json:"version"`
}

// ChangeInput previews or requests a change to one Server.
type ChangeInput struct {
	// Kind is apply (the bound rule set), remove (WeManageIt's table),
	// isolate (cut the Server off) or release (end that).
	Kind string `json:"kind"`
	// ConfirmMode is auto (Core confirms once the agent reaches it after
	// the change) or manual (a person presses Keep Rules in the window).
	ConfirmMode   string `json:"confirmMode"`
	WindowSeconds int    `json:"windowSeconds"`
	// Digest, ConfirmServer and ConfirmRuleSet request a previewed change:
	// the preview's digest and the Server's and rule set's names typed back
	// ("remove" for a removal).
	Digest         string `json:"digest"`
	ConfirmServer  string `json:"confirmServer"`
	ConfirmRuleSet string `json:"confirmRuleSet"`
}

// ProbeCheck is a management path and whether the change keeps it open.
type ProbeCheck struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Rule string `json:"rule,omitempty"`
}

// ChangePreview is what a change would do.
type ChangePreview struct {
	EnvironmentID  string             `json:"environmentId"`
	Server         string             `json:"server"`
	Kind           string             `json:"kind"`
	Engine         string             `json:"engine"`
	RuleSetID      string             `json:"ruleSetId"`
	RuleSetName    string             `json:"ruleSetName"`
	RuleSetVersion int                `json:"ruleSetVersion"`
	PreviousDigest string             `json:"previousDigest"`
	NextDigest     string             `json:"nextDigest"`
	ScriptDigest   string             `json:"scriptDigest"`
	Script         string             `json:"script"`
	Diff           []fwrules.DiffLine `json:"diff"`
	Added          int                `json:"added"`
	Removed        int                `json:"removed"`
	Checks         []ProbeCheck       `json:"checks"`
	Blocked        bool               `json:"blocked"`
	Warnings       []string           `json:"warnings"`
	Broad          bool               `json:"broad"`
	NeedsApproval  bool               `json:"needsApproval"`
	WindowSeconds  int                `json:"windowSeconds"`
	ConfirmMode    string             `json:"confirmMode"`
	Unchanged      bool               `json:"unchanged"`
	Digest         string             `json:"digest"`
	// Confirm are the names to type back.
	ConfirmServer  string `json:"confirmServer"`
	ConfirmRuleSet string `json:"confirmRuleSet"`

	probes   []fwrules.Probe
	previous *fwrules.Ruleset
	next     *fwrules.Ruleset
	agent    string
}

// Change is a change to one Server, as listed.
type Change struct {
	ID              string             `json:"id"`
	EnvironmentID   string             `json:"environmentId"`
	Server          string             `json:"server"`
	RuleSetID       string             `json:"ruleSetId"`
	RuleSetName     string             `json:"ruleSetName"`
	RuleSetVersion  int                `json:"ruleSetVersion"`
	Kind            string             `json:"kind"`
	State           string             `json:"state"`
	PreviousDigest  string             `json:"previousDigest"`
	NextDigest      string             `json:"nextDigest"`
	Diff            []fwrules.DiffLine `json:"diff"`
	Checks          []ProbeCheck       `json:"checks"`
	WindowSeconds   int                `json:"windowSeconds"`
	ConfirmMode     string             `json:"confirmMode"`
	Broad           bool               `json:"broad"`
	ApprovalID      string             `json:"approvalId"`
	Message         string             `json:"message"`
	RequestedBy     string             `json:"requestedBy"`
	RequestedByName string             `json:"requestedByName"`
	AnsweredBy      string             `json:"answeredBy"`
	CreatedAt       time.Time          `json:"createdAt"`
	AppliedAt       *time.Time         `json:"appliedAt"`
	Until           *time.Time         `json:"until"`
	FinishedAt      *time.Time         `json:"finishedAt"`
	// Batch ties the changes of one apply to several Servers together.
	Batch string `json:"batch,omitempty"`
}

const changeColumns = `id::text,environment_id::text,server_name,COALESCE(ruleset_id::text,''),ruleset_name,ruleset_version,kind,state,previous_digest,next_digest,diff,checks,
 window_seconds,confirm_mode,broad,approval_id,message,requested_by,requested_by_name,answered_by,created_at,applied_at,until,finished_at,COALESCE(batch::text,'')`

func scanChange(row pgx.Row) (Change, error) {
	var c Change
	var diff, checks []byte
	err := row.Scan(&c.ID, &c.EnvironmentID, &c.Server, &c.RuleSetID, &c.RuleSetName, &c.RuleSetVersion, &c.Kind, &c.State, &c.PreviousDigest, &c.NextDigest, &diff, &checks,
		&c.WindowSeconds, &c.ConfirmMode, &c.Broad, &c.ApprovalID, &c.Message, &c.RequestedBy, &c.RequestedByName, &c.AnsweredBy, &c.CreatedAt, &c.AppliedAt, &c.Until, &c.FinishedAt, &c.Batch)
	_ = json.Unmarshal(diff, &c.Diff)
	_ = json.Unmarshal(checks, &c.Checks)
	if c.Diff == nil {
		c.Diff = []fwrules.DiffLine{}
	}
	if c.Checks == nil {
		c.Checks = []ProbeCheck{}
	}
	return c, err
}

// mayRules: administrators and holders of RulesRight. Each Server also
// needs execute access.
func (m *Module) mayRules(ctx context.Context, u platform.User) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, RulesRight))
}

var nameRE = regexp.MustCompile(`^[\pL\pN][\pL\pN _.,:()+&/-]*$`)

func (in *RuleSetInput) clean() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Template = strings.TrimSpace(in.Template)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || !nameRE.MatchString(in.Name):
		return errors.New("The name is 1 to 80 letters, digits, spaces and simple punctuation")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("The description is at most 500 characters")
	case len(in.Template) > 40:
		return errors.New("Unknown template")
	}
	in.Description = printable(in.Description, 2000)
	rs, err := fwrules.Normalize(in.Ruleset)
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
	if in.Groups != nil {
		*in.Groups = uniq(*in.Groups)
		if len(*in.Groups) > 50 {
			return errors.New("A rule set is bound to at most 50 groups")
		}
		for _, g := range *in.Groups {
			if !uuidLike(g) {
				return errors.New("Unknown group")
			}
		}
	}
	return nil
}

func describeRules(rs fwrules.Ruleset) []RuleSetRuleRow {
	out := []RuleSetRuleRow{}
	for _, r := range rs.Rules {
		t := fwrules.DescribeFor(rs.Engine, r)
		if r.Comment != "" {
			t += " (" + r.Comment + ")"
		}
		out = append(out, RuleSetRuleRow{ID: r.ID, Text: t})
	}
	return out
}

// listRuleSets lists rule sets with the Servers the caller may read.
func (m *Module) listRuleSets(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	list, err := m.ruleSets(ctx, u, "", r.URL.Query().Get("archived") == "1")
	if err != nil {
		platform.Error(w, 500, "Could not list rule sets")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) ruleSets(ctx context.Context, u platform.User, id string, archived bool) ([]RuleSet, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,rules,digest,template,version,created_by,updated_by,updated_at,archived_at IS NOT NULL FROM fw_rulesets
 WHERE ($1='' OR id::text=$1) AND ($2 OR archived_at IS NULL) ORDER BY lower(name)`, id, archived)
	if err != nil {
		return nil, err
	}
	out := []RuleSet{}
	byID := map[string]int{}
	for rows.Next() {
		var s RuleSet
		var raw []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.Description, &raw, &s.Digest, &s.Template, &s.Version, &s.CreatedBy, &s.UpdatedBy, &s.UpdatedAt, &s.Archived); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(raw, &s.Ruleset)
		if s.Ruleset.Rules == nil {
			s.Ruleset.Rules = []fwrules.Rule{}
		}
		s.Servers, s.Groups, s.Devices = []RuleSetServer{}, []RuleSetGroup{}, []RuleSetDevice{}
		s.Rules = describeRules(s.Ruleset)
		byID[s.ID] = len(out)
		out = append(out, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Bound Servers, only those the caller may read: filtered here, before
	// anything is returned.
	visible := m.visibleTo(ctx, u)
	brows, err := m.DB.Query(ctx, `SELECT b.ruleset_id::text,b.environment_id::text,e.name,b.drift,b.applied_version,COALESCE(b.group_id::text,'') FROM fw_ruleset_servers b JOIN environments e ON e.id=b.environment_id ORDER BY e.name`)
	if err != nil {
		return nil, err
	}
	defer brows.Close()
	for brows.Next() {
		var set string
		var s RuleSetServer
		if brows.Scan(&set, &s.EnvironmentID, &s.Name, &s.Drift, &s.AppliedVersion, &s.GroupID) != nil {
			continue
		}
		if i, ok := byID[set]; ok && visible(s.EnvironmentID) {
			out[i].Servers = append(out[i].Servers, s)
		}
	}
	brows.Close()
	if err := brows.Err(); err != nil {
		return nil, err
	}
	if u.Role == "admin" {
		if err := m.addDevices(ctx, out, byID); err != nil {
			return nil, err
		}
	}
	return out, m.addGroups(ctx, u, out, byID)
}

// checkServers refuses Servers that are not eligible or that the caller may
// not run things on.
func (m *Module) checkServers(ctx context.Context, u platform.User, servers []string) (int, error) {
	for _, env := range servers {
		if _, err := m.targetOf(ctx, env); err != nil {
			return 400, errors.New("Only agent-managed Servers with host management on can have a rule set")
		}
		if !m.canExecute(ctx, u, env) {
			return 403, errors.New("Changing a rule set needs execute access to every Server it is or will be bound to")
		}
	}
	return 0, nil
}

func (m *Module) createRuleSet(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayRules(ctx, u) {
		platform.Error(w, 403, "Rule sets need the Firewall Rule Changes right")
		return
	}
	var in RuleSetInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid rule set")
		return
	}
	if err := in.clean(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if code, err := m.checkServers(ctx, u, in.Servers); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	if in.Groups != nil {
		if code, err := m.checkGroups(ctx, u, *in.Groups); err != nil {
			platform.Error(w, code, err.Error())
			return
		}
	}
	id := platform.ID()
	if code, err := m.writeRuleSet(ctx, r, u, id, in, nil); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	list, _ := m.ruleSets(ctx, u, id, false)
	if len(list) == 1 {
		platform.JSON(w, 201, list[0])
		return
	}
	platform.Error(w, 500, "Could not read the rule set")
}

func (m *Module) saveRuleSet(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayRules(ctx, u) {
		platform.Error(w, 403, "Rule sets need the Firewall Rule Changes right")
		return
	}
	var in RuleSetInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid rule set")
		return
	}
	if err := in.clean(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	before, err := m.ruleSets(ctx, platform.User{Role: "admin"}, id, false)
	if err != nil || len(before) != 1 || !uuidLike(id) {
		platform.Error(w, 404, "Rule set not found")
		return
	}
	// Every Server bound before or after: the declared rules of each change.
	all := append([]string{}, in.Servers...)
	for _, s := range before[0].Servers {
		all = append(all, s.EnvironmentID)
	}
	if in.Groups != nil {
		// Those it leaves too: their Servers lose the rule set.
		groups := append([]string{}, *in.Groups...)
		for _, g := range before[0].Groups {
			groups = append(groups, g.ID)
		}
		if code, err := m.checkGroups(ctx, u, uniq(groups)); err != nil {
			platform.Error(w, code, err.Error())
			return
		}
	}
	if code, err := m.checkServers(ctx, u, uniq(all)); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	if code, err := m.writeRuleSet(ctx, r, u, id, in, &before[0]); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	list, _ := m.ruleSets(ctx, u, id, false)
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
		return
	}
	platform.Error(w, 500, "Could not read the rule set")
}

// writeRuleSet creates (before nil) or changes a rule set and its Servers,
// in one transaction, audited. It changes nothing on any Server.
func (m *Module) writeRuleSet(ctx context.Context, r *http.Request, u platform.User, id string, in RuleSetInput, before *RuleSet) (int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 500, errors.New("Could not save the rule set")
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.rulesets'))`); err != nil {
		return 500, errors.New("Could not save the rule set")
	}
	var taken bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fw_rulesets WHERE lower(name)=lower($1) AND archived_at IS NULL AND id::text<>$2)`, in.Name, id).Scan(&taken)
	if taken {
		return 409, errors.New("Another rule set has this name")
	}
	raw, _ := json.Marshal(in.Ruleset)
	digest := fwrules.Digest(&in.Ruleset)
	now := m.now().UTC()
	action := "firewall.rules.ruleset.create"
	if before == nil {
		if _, err = tx.Exec(ctx, `INSERT INTO fw_rulesets(id,name,description,rules,digest,template,version,created_by,created_at,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,1,$7,$8,$7,$8)`,
			id, in.Name, in.Description, raw, digest, in.Template, u.Username, now); err != nil {
			return 500, errors.New("Could not save the rule set")
		}
	} else {
		action = "firewall.rules.ruleset.update"
		tag, err := tx.Exec(ctx, `UPDATE fw_rulesets SET name=$2,description=$3,rules=$4,digest=$5,version=version+1,updated_by=$6,updated_at=$7 WHERE id::text=$1 AND version=$8 AND archived_at IS NULL`,
			id, in.Name, in.Description, raw, digest, u.Username, now, in.Version)
		if err != nil {
			return 500, errors.New("Could not save the rule set")
		}
		if tag.RowsAffected() == 0 {
			return 409, errors.New("The rule set changed since you opened it; reload and try again")
		}
	}
	if fwrules.DeviceName(in.Ruleset.Engine) != "" && (len(in.Servers) > 0 || in.Groups != nil && len(*in.Groups) > 0) {
		return 400, errors.New("A rule set for " + fwrules.EngineName(in.Ruleset.Engine) + " is chosen on the firewall's connection, not bound to Servers")
	}
	if before != nil {
		if err = devicesTake(ctx, tx, id, in.Ruleset); err != nil {
			return 409, err
		}
	}
	// Bindings: a Server has one rule set; binding it here moves it.
	if _, err = tx.Exec(ctx, `DELETE FROM fw_ruleset_servers WHERE ruleset_id::text=$1 AND group_id IS NULL AND NOT (environment_id::text = ANY($2))`, id, in.Servers); err != nil {
		return 500, errors.New("Could not save the rule set")
	}
	for _, env := range in.Servers {
		if _, err = tx.Exec(ctx, `INSERT INTO fw_ruleset_servers(environment_id,ruleset_id,bound_by,bound_at) VALUES($1::uuid,$2::uuid,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET ruleset_id=EXCLUDED.ruleset_id,group_id=NULL,bound_by=EXCLUDED.bound_by,bound_at=EXCLUDED.bound_at WHERE fw_ruleset_servers.ruleset_id<>EXCLUDED.ruleset_id OR fw_ruleset_servers.group_id IS NOT NULL`,
			env, id, u.Username, now); err != nil {
			return 500, errors.New("Could not save the rule set")
		}
	}
	if in.Groups != nil {
		if _, err = tx.Exec(ctx, `DELETE FROM fw_ruleset_groups WHERE ruleset_id::text=$1 AND NOT (group_id::text = ANY($2))`, id, *in.Groups); err != nil {
			return 500, errors.New("Could not save the rule set")
		}
		for _, g := range *in.Groups {
			if _, err = tx.Exec(ctx, `INSERT INTO fw_ruleset_groups(group_id,ruleset_id,bound_by,bound_at) VALUES($1::uuid,$2::uuid,$3,$4)
 ON CONFLICT(group_id) DO UPDATE SET ruleset_id=EXCLUDED.ruleset_id,bound_by=EXCLUDED.bound_by,bound_at=EXCLUDED.bound_at WHERE fw_ruleset_groups.ruleset_id<>EXCLUDED.ruleset_id`, g, id, u.Username, now); err != nil {
				return 500, errors.New("Could not save the rule set")
			}
		}
	}
	after := map[string]any{"engine": in.Ruleset.Engine, "groups": in.Groups, "name": in.Name, "rules": describeRules(in.Ruleset), "inputPolicy": in.Ruleset.InputPolicy, "digest": digest, "servers": in.Servers}
	var prev any
	if before != nil {
		servers := []string{}
		for _, s := range before.Servers {
			servers = append(servers, s.EnvironmentID)
		}
		prev = map[string]any{"name": before.Name, "rules": before.Rules, "inputPolicy": before.Ruleset.InputPolicy, "digest": before.Digest, "servers": servers}
	}
	if err = platform.AuditTx(ctx, tx, r, action, id, "success", prev, after); err != nil {
		return 500, errors.New("Could not save the rule set")
	}
	if err = live.Publish(ctx, tx, "/firewall/rules"); err != nil || tx.Commit(ctx) != nil {
		return 500, errors.New("Could not save the rule set")
	}
	if err := m.syncGroups(context.WithoutCancel(ctx)); err != nil {
		slog.WarnContext(ctx, "Firewall: could not follow the groups; trying again within a minute", "error", err)
	}
	for _, env := range in.Servers {
		m.evaluateDrift(context.WithoutCancel(ctx), env)
	}
	return 0, nil
}

// archiveRuleSet retires a rule set no Server is bound to; it is kept, not
// deleted.
func (m *Module) archiveRuleSet(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayRules(ctx, u) {
		platform.Error(w, 403, "Rule sets need the Firewall Rule Changes right")
		return
	}
	if !uuidLike(id) {
		platform.Error(w, 404, "Rule set not found")
		return
	}
	var bound int
	_ = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM fw_ruleset_servers WHERE ruleset_id::text=$1)+(SELECT count(*) FROM fw_ruleset_groups WHERE ruleset_id::text=$1)+(SELECT count(*) FROM fw_devices WHERE ruleset_id::text=$1)`, id).Scan(&bound)
	if bound > 0 {
		platform.Error(w, 409, "Unbind this rule set from its Servers, groups and firewall devices first")
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_rulesets SET archived_at=$2,updated_by=$3,updated_at=$2 WHERE id::text=$1 AND archived_at IS NULL`, id, m.now().UTC(), u.Username)
	if err != nil {
		platform.Error(w, 500, "Could not archive the rule set")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Rule set not found")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.rules.ruleset.archive", id, "success", nil))
	_ = live.Publish(ctx, m.DB, "/firewall/rules")
	w.WriteHeader(204)
}

// TemplateView is a rule template with its rules built from the settings.
type TemplateView struct {
	fwrules.TemplateInfo
	Ruleset *fwrules.Ruleset `json:"ruleset"`
	// Windows is the same template written for Windows Firewall.
	Windows *fwrules.Ruleset `json:"windows"`
	Problem string           `json:"problem,omitempty"`
}

func (m *Module) templates(w http.ResponseWriter, r *http.Request) {
	s, _ := m.Settings(r.Context())
	from, _ := strconv.Atoi(r.URL.Query().Get("from"))
	to, _ := strconv.Atoi(r.URL.Query().Get("to"))
	if from == 0 {
		from, to = 27015, 27030
	}
	out := []TemplateView{}
	for _, t := range fwrules.Templates {
		v := TemplateView{TemplateInfo: t}
		rs, err := fwrules.Template(t.ID, s.ManagementSources, fwrules.PortRange{From: from, To: to})
		if err != nil {
			v.Problem = err.Error()
		} else {
			v.Ruleset = &rs
			if win, err := fwrules.ForWindows(rs); err == nil {
				v.Windows = &win
			}
		}
		out = append(out, v)
	}
	platform.JSON(w, 200, out)
}

// binding is a Server's rule set.
type binding struct {
	RuleSetID, Name, Digest string
	Version                 int
	Ruleset                 fwrules.Ruleset
	AppliedDigest, Drift    string
	AppliedVersion          int
}

func (m *Module) bindingOf(ctx context.Context, env string) (*binding, error) {
	var b binding
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT s.id::text,s.name,s.digest,s.version,s.rules,b.applied_digest,b.drift,b.applied_version FROM fw_ruleset_servers b JOIN fw_rulesets s ON s.id=b.ruleset_id
 WHERE b.environment_id::text=$1`, env).Scan(&b.RuleSetID, &b.Name, &b.Digest, &b.Version, &raw, &b.AppliedDigest, &b.Drift, &b.AppliedVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(raw, &b.Ruleset)
	return &b, nil
}

// managedOf is what the agent last said about WeManageIt's table, and when
// it was read (nil when the last read failed, so what is kept may be
// stale); nil when the agent predates FW5.
func (m *Module) managedOf(ctx context.Context, env string) (*agentprotocol.ManagedState, *time.Time, string) {
	var raw []byte
	var at *time.Time
	var controlling string
	if m.DB.QueryRow(ctx, `SELECT managed,CASE WHEN state<>'error' THEN checked_at END,controlling FROM fw_hosts WHERE environment_id::text=$1`, env).Scan(&raw, &at, &controlling) != nil || raw == nil {
		return nil, at, controlling
	}
	var st agentprotocol.ManagedState
	if json.Unmarshal(raw, &st) != nil {
		return nil, at, controlling
	}
	return &st, at, controlling
}

var digestRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

// cleanManaged bounds and checks what an agent says about WeManageIt's
// table before it is stored: messages printable, IDs and digests in their
// form, the rule set validated (an agent that sends one that is not valid
// is taken as reporting a table changed outside WeManageIt).
func cleanManaged(st *agentprotocol.ManagedState) *agentprotocol.ManagedState {
	if st == nil {
		return nil
	}
	out := &agentprotocol.ManagedState{Writable: st.Writable, Message: printable(st.Message, 300), Present: st.Present, Readable: st.Readable}
	if fwrules.KnownEngine(st.Engine) {
		out.Engine = st.Engine
	}
	for _, e := range st.Engines {
		if fwrules.KnownEngine(e) && !contains(out.Engines, e) {
			out.Engines = append(out.Engines, e)
		}
	}
	switch {
	case st.Digest == fwrules.DigestAbsent:
		out.Digest, out.Present, out.Readable = fwrules.DigestAbsent, false, true
	case st.Digest == fwrules.DigestForeign:
		out.Digest, out.Present, out.Readable = fwrules.DigestForeign, true, false
	case digestRE.MatchString(st.Digest) && st.Ruleset != nil:
		if rs, err := fwrules.Normalize(*st.Ruleset); err == nil && fwrules.Digest(&rs) == st.Digest {
			out.Digest, out.Ruleset, out.Present, out.Readable = st.Digest, &rs, true, true
		} else {
			out.Digest, out.Present, out.Readable = fwrules.DigestForeign, true, false
		}
	default:
		out.Digest, out.Present, out.Readable = "", false, false
	}
	if st.Pending != nil && uuidLike(st.Pending.ChangeID) {
		out.Pending = &agentprotocol.ManagedPending{ChangeID: st.Pending.ChangeID, Until: st.Pending.Until.UTC()}
	}
	if uuidLike(st.Confirmed) {
		out.Confirmed = st.Confirmed
	}
	if fwrules.ValidateProbes(st.Keep) == nil {
		for _, p := range st.Keep {
			p.Name = printable(p.Name, 120)
			out.Keep = append(out.Keep, p)
		}
	}
	if rb := st.LastRollback; rb != nil && (uuidLike(rb.ChangeID) || rb.ChangeID == "") {
		out.LastRollback = &agentprotocol.ManagedRollback{ChangeID: rb.ChangeID, At: rb.At.UTC(), Reason: printable(rb.Reason, 300), OK: rb.OK}
	}
	return out
}

// Drift states of a Server's declared rule set.
const (
	DriftInSync     = "in_sync"     // the host has what was last applied, and that is the rule set
	DriftNotApplied = "not_applied" // the rule set changed (or was never applied) since the last apply
	DriftDrifted    = "drifted"     // WeManageIt's table differs from what was applied
	DriftMissing    = "missing"     // WeManageIt's table is gone
	DriftUnmanaged  = "unmanaged"   // no rule set, but WeManageIt's table is there
	DriftNone       = "none"        // no rule set and no table
	DriftUnknown    = "unknown"     // the agent cannot say (old agent, read failed)
	DriftChanging   = "changing"    // a change is under way
	DriftIsolated   = "isolated"    // cut off on purpose (isolate.go)
)

// driftOf compares declared, applied and observed.
// An isolated Server is compared with its isolation (isolate.go) instead.
func driftOf(b *binding, st *agentprotocol.ManagedState, busy bool) string {
	switch {
	case st == nil || st.Digest == "":
		return DriftUnknown
	case busy || st.Pending != nil:
		return DriftChanging
	case b == nil && st.Present:
		return DriftUnmanaged
	case b == nil:
		return DriftNone
	case b.AppliedDigest == "":
		return DriftNotApplied
	case !st.Present && b.AppliedDigest != fwrules.DigestAbsent:
		return DriftMissing
	case st.Digest != b.AppliedDigest:
		return DriftDrifted
	case b.Digest != b.AppliedDigest:
		return DriftNotApplied
	}
	return DriftInSync
}

func (m *Module) busy(ctx context.Context, env string) bool {
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_rule_applications WHERE environment_id::text=$1 AND state = ANY($2)`, env, openStates).Scan(&n)
	return n > 0
}

// evaluateDrift notes a Server's drift and raises or resolves its alert.
func (m *Module) evaluateDrift(ctx context.Context, env string) {
	b, err := m.bindingOf(ctx, env)
	if err != nil {
		return
	}
	st, _, _ := m.managedOf(ctx, env)
	if m.evaluateIsolation(ctx, env, st) {
		return
	}
	d := driftOf(b, st, m.busy(ctx, env))
	if b != nil && d != b.Drift {
		_, _ = m.DB.Exec(ctx, `UPDATE fw_ruleset_servers SET drift=$2,drift_since=$3 WHERE environment_id::text=$1`, env, d, m.now().UTC())
		_ = live.Publish(ctx, m.DB, "/firewall/rules")
	}
	key := "firewall-drift:" + env
	switch d {
	case DriftDrifted, DriftMissing:
		if m.Raise != nil && (b == nil || b.Drift != d) {
			var server string
			_ = m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, env).Scan(&server)
			msg := "WeManageIt's firewall rules on " + server + " differ from what was last applied. Adopt what is there, or apply the rule set again."
			if d == DriftMissing {
				msg = "WeManageIt's firewall rules are gone from " + server + " (a restart, or another tool flushed the ruleset). Apply the rule set again."
			}
			_ = m.Raise(ctx, alerts.Event{Key: key, Type: alerts.FirewallDrift, Level: "warning", EnvironmentID: env, ResourceKind: "environment", ResourceID: env, ResourceName: server,
				Title: "Firewall rules drifted on " + server, Message: msg, Details: map[string]string{"drift": d}})
		}
	case DriftInSync, DriftNotApplied, DriftNone:
		if m.Resolve != nil && b != nil && (b.Drift == DriftDrifted || b.Drift == DriftMissing) {
			_ = m.Resolve(ctx, key, "WeManageIt's firewall rules match what was applied")
		}
	}
}

// ManagedView is a Server's declared and observed WeManageIt rules.
type ManagedView struct {
	EnvironmentID string                      `json:"environmentId"`
	Server        string                      `json:"server"`
	Enabled       bool                        `json:"enabled"`
	AgentKnown    bool                        `json:"agentKnown"`
	Writable      bool                        `json:"writable"`
	Message       string                      `json:"message"`
	Controlling   string                      `json:"controlling"`
	RuleSetID     string                      `json:"ruleSetId"`
	RuleSetName   string                      `json:"ruleSetName"`
	Version       int                         `json:"version"`
	Declared      *fwrules.Ruleset            `json:"declared"`
	Observed      *agentprotocol.ManagedState `json:"observed"`
	ObservedRules []RuleSetRuleRow            `json:"observedRules"`
	Drift         string                      `json:"drift"`
	CheckedAt     *time.Time                  `json:"checkedAt"`
	Open          *Change                     `json:"open"`
	History       []Change                    `json:"history"`
	// Isolation is set while the Server is cut off on purpose.
	Isolation *Isolation `json:"isolation"`
	MayChange bool       `json:"mayChange"`
}

func (m *Module) managedView(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !uuidLike(env) || !m.visibleTo(ctx, u)(env) {
		platform.Error(w, 404, "Server not found")
		return
	}
	t, err := m.targetOf(ctx, env)
	if err != nil {
		platform.Error(w, 400, errNoServer.Error())
		return
	}
	s, _ := m.Settings(ctx)
	v := ManagedView{EnvironmentID: env, Server: t.Name, Enabled: s.RuleChanges, History: []Change{}, ObservedRules: []RuleSetRuleRow{}}
	b, err := m.bindingOf(ctx, env)
	if err != nil {
		platform.Error(w, 500, "Could not read the rule set")
		return
	}
	if b != nil {
		v.RuleSetID, v.RuleSetName, v.Version = b.RuleSetID, b.Name, b.Version
		rs := b.Ruleset
		v.Declared = &rs
	}
	st, at, controlling := m.managedOf(ctx, env)
	v.CheckedAt, v.Controlling = at, controlling
	if st != nil {
		v.AgentKnown, v.Writable, v.Message, v.Observed = true, st.Writable, st.Message, st
		if st.Ruleset != nil {
			v.ObservedRules = describeRules(*st.Ruleset)
		}
	} else {
		v.Message = ErrAgentPredatesChanges.Error()
	}
	v.Drift = driftOf(b, st, m.busy(ctx, env))
	if v.Isolation = m.isolationOf(ctx, env); v.Isolation != nil {
		v.Drift = v.Isolation.drift(st, m.busy(ctx, env))
	}
	rows, err := m.DB.Query(ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE environment_id::text=$1 ORDER BY created_at DESC LIMIT 20`, env)
	if err == nil {
		for rows.Next() {
			if c, err := scanChange(rows); err == nil {
				if contains(openStates, c.State) && v.Open == nil {
					cc := c
					v.Open = &cc
				}
				v.History = append(v.History, c)
			}
		}
		rows.Close()
	}
	v.MayChange = s.RuleChanges && m.mayRules(ctx, u) && m.canExecute(ctx, u, env)
	platform.JSON(w, 200, v)
}

// ErrAgentPredatesChanges is shown for an agent that reports nothing
// about WeManageIt's table.
var ErrAgentPredatesChanges = errors.New("This Server's agent predates firewall changes; upgrade it")

// onWindows reports whether a Server's agent is the Windows one.
func (m *Module) onWindows(ctx context.Context, env string) bool {
	var is bool
	return env != "" && m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments e JOIN agents a ON a.id::text=substr(e.endpoint,9) WHERE e.id::text=$1 AND e.endpoint LIKE 'agent://%' AND a.install=$2)`, env, agentprotocol.InstallWindows).Scan(&is) == nil && is
}

// managementProbes are the paths Core asks to keep open: SSH (the ports
// in the settings and those sshd listens on) from the management addresses
// and from the address of the person asking, or from everywhere when
// neither is known; loopback; IPv6 neighbour discovery. The agent adds its
// own (its connection to Core, DNS) and checks them all again.
func (m *Module) managementProbes(ctx context.Context, r *http.Request, env string, s Settings) []fwrules.Probe {
	ports := map[int]bool{}
	windows := m.onWindows(ctx, env)
	for _, p := range s.SSHPorts {
		ports[p] = !windows
	}
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT sockets FROM fw_exposure_hosts WHERE environment_id::text=$1`, env).Scan(&raw) == nil {
		var socks []agentprotocol.ListeningSocket
		_ = json.Unmarshal(raw, &socks)
		for _, k := range socks {
			if k.Proto == "tcp" && k.Process == "sshd" && k.Port > 0 && k.Port <= 65535 {
				ports[k.Port] = true
			}
		}
	}
	// Windows is reached by Remote Desktop, and by SSH only where its
	// server listens. The agent knows a Remote Desktop port that was moved.
	const rdp = 3389
	desktop := windows && !ports[rdp]
	if desktop {
		ports[rdp] = true
	}
	var sorted []int
	for p, on := range ports {
		if on {
			sorted = append(sorted, p)
		}
	}
	sort.Ints(sorted)
	var from []string
	for _, src := range s.ManagementSources {
		if p, err := fwrules.ParsePrefix(src); err == nil {
			from = append(from, fwrules.PrefixString(p))
		}
	}
	if r != nil {
		if a, err := netip.ParseAddr(platform.ClientIP(r)); err == nil && !a.IsLoopback() && !a.IsUnspecified() {
			from = append(from, a.Unmap().WithZone("").String())
		}
	}
	if len(from) == 0 {
		from = []string{"0.0.0.0/0", "::/0"}
	}
	from = uniq(from)
	probes := []fwrules.Probe{
		{Name: "Loopback", Direction: fwrules.In, Proto: fwrules.TCP, Remote: "127.0.0.1", Interface: "lo"},
		{Name: "Replies on established connections", Direction: fwrules.In, Proto: fwrules.TCP, Remote: "0.0.0.0/0", Established: true},
		{Name: "IPv6 neighbour discovery", Direction: fwrules.In, Proto: fwrules.ICMPv6, Remote: "fe80::/10"},
	}
	for _, port := range sorted {
		way := "SSH"
		if desktop && port == rdp {
			way = "Remote Desktop"
		}
		for _, src := range from {
			probes = append(probes, fwrules.Probe{Name: fmt.Sprintf("%s on port %d from %s", way, port, src), Direction: fwrules.In, Proto: fwrules.TCP, Remote: src, Port: port})
		}
	}
	return probes
}

// errTooManyPaths refuses a change whose management paths would not all be
// checked: cutting the list short would leave SSH ports or networks out.
var errTooManyPaths = fmt.Errorf("There are more management paths than the %d one change checks (management networks times SSH ports); remove management networks or SSH ports in the firewall settings", fwrules.MaxProbes)

// changeError is a refusal with its status.
type changeError struct {
	code int
	msg  string
}

func (e changeError) Error() string { return e.msg }

func refuse(code int, msg string) error { return changeError{code, msg} }

// prepare works out a change from fresh data: it reads the Server's
// firewall again, so the preview and the request see the same table.
func (m *Module) prepare(ctx context.Context, r *http.Request, u platform.User, env string, in ChangeInput) (ChangePreview, error) {
	p := ChangePreview{EnvironmentID: env, Kind: in.Kind, Diff: []fwrules.DiffLine{}, Checks: []ProbeCheck{}, Warnings: []string{}}
	m.forgetSettings()
	s, err := m.Settings(ctx)
	if err != nil {
		return p, refuse(500, "Could not read the firewall settings")
	}
	if !s.RuleChanges {
		return p, refuse(409, "Firewall rule changes are off; an administrator turns them on in the firewall settings")
	}
	if !m.mayRules(ctx, u) {
		return p, refuse(403, "Changing a firewall needs the Firewall Rule Changes right")
	}
	if !uuidLike(env) || !m.visibleTo(ctx, u)(env) {
		return p, refuse(404, "Server not found")
	}
	if !m.canExecute(ctx, u, env) {
		return p, refuse(403, "Changing a firewall needs execute access to the Server")
	}
	if in.Kind == "" {
		in.Kind, p.Kind = "apply", "apply"
	}
	if in.Kind != "apply" && in.Kind != "remove" && in.Kind != "isolate" && in.Kind != "release" {
		return p, refuse(400, "A change applies the rule set, removes WeManageIt's rules, or isolates or releases the Server")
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
	p.Server, p.agent = t.Name, t.Agent
	if m.AgentApproved != nil && !m.AgentApproved(ctx, t.Agent) {
		return p, refuse(409, "This Server is waiting for approval: an administrator approves it under Infrastructure → Servers before its firewall can be changed")
	}
	if m.busy(ctx, env) {
		return p, refuse(409, "Another change to this Server's firewall is waiting or under way; one runs at a time")
	}
	// A fresh read: what the change replaces, and whether the agent can.
	start := m.now().UTC()
	if m.State != nil {
		_ = m.read(ctx, t)
	}
	st, at, controlling := m.managedOf(ctx, env)
	switch {
	case st == nil:
		return p, refuse(409, ErrAgentPredatesChanges.Error())
	case at == nil || at.Before(start.Add(-10*time.Second)):
		return p, refuse(409, "The Server's firewall could not be read just now; try again")
	case !st.Writable:
		return p, refuse(409, firstNonEmpty(st.Message, "This Server's agent may not change its firewall"))
	case st.Pending != nil:
		return p, refuse(409, "A change waits for confirmation on this Server")
	case st.Digest == "":
		return p, refuse(409, "WeManageIt's rules could not be read on this Server; try again")
	}
	p.PreviousDigest = st.Digest
	if st.Readable && st.Ruleset != nil {
		p.previous = st.Ruleset
	}
	b, err := m.bindingOf(ctx, env)
	if err != nil {
		return p, refuse(500, "Could not read the rule set")
	}
	isolated := m.isolationOf(ctx, env)
	switch {
	case isolated != nil && in.Kind != "release":
		return p, refuse(409, "This Server is isolated; release it first")
	case isolated == nil && in.Kind == "release":
		return p, refuse(409, "This Server is not isolated")
	}
	p.probes = m.managementProbes(ctx, r, env, s)
	switch in.Kind {
	case "isolate":
		if err := m.prepareIsolation(ctx, &p, st, env); err != nil {
			return p, err
		}
	case "release":
		p.next, p.RuleSetName, p.ConfirmRuleSet = isolated.previous, "Isolation", "release"
	case "apply":
		if b == nil {
			return p, refuse(409, "No rule set is bound to this Server")
		}
		rs, err := fwrules.Normalize(b.Ruleset)
		if err != nil {
			return p, refuse(409, "The rule set is not valid: "+err.Error())
		}
		p.next = &rs
		if engines := writableEngines(st); !contains(engines, rs.Engine) {
			return p, refuse(409, fwrules.EngineName(rs.Engine)+" is not in use on this Server, or its agent cannot change it. It can write to "+engineNames(engines)+".")
		}
		if st.Present && st.Engine != rs.Engine {
			return p, refuse(409, "WeManageIt's rules on this Server are in "+fwrules.EngineName(st.Engine)+". Remove them first, then apply this rule set to "+fwrules.EngineName(rs.Engine)+".")
		}
		p.RuleSetID, p.RuleSetName, p.RuleSetVersion = b.RuleSetID, b.Name, b.Version
		p.ConfirmRuleSet = b.Name
	default:
		if !st.Present {
			return p, refuse(409, "WeManageIt has no rules on this Server")
		}
		p.ConfirmRuleSet = "remove"
		if b != nil {
			p.RuleSetID, p.RuleSetName, p.RuleSetVersion = b.RuleSetID, b.Name, b.Version
		}
	}
	p.ConfirmServer = t.Name
	p.NextDigest = fwrules.Digest(p.next)
	script := fwrules.RenderTarget(p.next)
	p.Script, p.ScriptDigest = script, fwrules.ScriptDigest(script)
	p.Engine = st.Engine
	if p.next != nil {
		p.Engine = p.next.Engine
	} else if p.Engine != "" {
		p.Script = removalText(p.Engine)
	}
	before := fwrules.Listing(p.previous)
	if st.Digest == fwrules.DigestForeign {
		before = "# WeManageIt's rules were changed outside WeManageIt; they are replaced whole, and a rollback removes them"
		p.Warnings = append(p.Warnings, "WeManageIt's rules on this Server were changed outside WeManageIt. The change replaces them whole, and a rollback removes them rather than restore those changes.")
	}
	p.Diff = fwrules.Diff(before, fwrules.Listing(p.next))
	p.Added, p.Removed = fwrules.Changed(p.Diff)
	p.Unchanged = p.PreviousDigest == p.NextDigest
	if len(p.probes) > fwrules.MaxProbes {
		return p, refuse(409, errTooManyPaths.Error())
	}
	if p.next != nil {
		blocked := map[int]string{}
		for i, pr := range p.probes {
			if v, why := fwrules.Evaluate(*p.next, pr); v != fwrules.Accept {
				blocked[i] = why
			}
		}
		for i, pr := range p.probes {
			why, bad := blocked[i]
			p.Checks = append(p.Checks, ProbeCheck{Name: pr.Name, OK: !bad, Rule: why})
			p.Blocked = p.Blocked || bad
		}
	}
	// A management path that only one of the replaced rules kept open: what
	// decides now is the engine's own rules, which the checks above do not
	// read. A person who still gets in confirms such a change.
	if p.previous != nil && p.previous.Engine != "" {
		var closing []string
		for _, pr := range p.probes {
			if fwrules.Opened(p.previous, pr) != "" && fwrules.Opened(p.next, pr) == "" {
				closing = append(closing, pr.Name)
			}
		}
		if len(closing) > 0 {
			p.ConfirmMode, p.Broad = "manual", true
			p.Warnings = append(p.Warnings, "The rule that allowed "+strings.Join(closing, ", ")+" goes away. "+fwrules.EngineName(p.previous.Engine)+"'s own rules then decide, so check that you can still sign in before you keep the change.")
		}
	}
	// Broad: removing the table, a new default for incoming traffic, a drop
	// or reject of incoming traffic from every address, or many lines.
	prevPolicy := fwrules.Accept
	if p.previous != nil {
		prevPolicy = p.previous.InputPolicy
	}
	nextPolicy := fwrules.Accept
	if p.next != nil {
		nextPolicy = p.next.InputPolicy
		old := map[string]bool{}
		if p.previous != nil {
			for _, r := range p.previous.Rules {
				raw, _ := json.Marshal(r)
				old[string(raw)] = true
			}
		}
		for _, r := range p.next.Rules {
			raw, _ := json.Marshal(r)
			if fwrules.Broad(r) && !old[string(raw)] {
				p.Broad = true
			}
		}
	}
	p.Broad = p.Broad || in.Kind != "apply" || prevPolicy != nextPolicy || p.Added+p.Removed > broadLines || st.Digest == fwrules.DigestForeign
	switch s.RuleApproval {
	case "always":
		p.NeedsApproval = true
	case "never":
		p.NeedsApproval = false
	default:
		p.NeedsApproval = p.Broad
	}
	// Warnings that always show.
	docker := containerHost(ctx, m, env)
	if in.Kind == "isolate" {
		p.Warnings = append(p.Warnings, isolationWarnings(*p.next, docker)...)
	} else if p.next != nil && p.next.InputPolicy == fwrules.Drop {
		if docker && !allowsContainers(*p.next) {
			p.Warnings = append(p.Warnings, "Docker runs on this Server: with incoming traffic dropped by default, containers cannot reach services on the host unless a rule allows docker0 and br-* (the templates do).")
		}
		p.Warnings = append(p.Warnings, "Incoming traffic no rule allows is dropped.")
	}
	if p.next != nil && docker && in.Kind != "isolate" && !filtersContainers(*p.next) {
		// Published ports are DNAT-ed in prerouting and forwarded to the
		// container: they never pass the input chain, so neither a default
		// drop nor an incoming rule here filters them.
		p.Warnings = append(p.Warnings, "Docker runs on this Server: ports it publishes are forwarded to containers and do not pass the incoming rules, so they stay reachable. "+containerAdvice(p.next.Engine))
	}
	if p.next != nil && in.Kind != "isolate" && p.next.Engine == "" && fwrules.KnownEngine(controlling) && controlling != "" {
		p.Warnings = append(p.Warnings, "This table works beside "+fwrules.EngineName(controlling)+": it can only narrow what "+fwrules.EngineName(controlling)+" allows. To open ports too, write the rule set for "+fwrules.EngineName(controlling)+".")
	}
	if p.Engine == fwrules.Firewalld {
		p.Warnings = append(p.Warnings, "firewalld loads its configuration again for this: rules that were only added at run time, without --permanent, are lost.")
	}
	if in.Kind == "remove" {
		if p.Engine == "" {
			p.Warnings = append(p.Warnings, "Removing WeManageIt's table lets through everything it dropped.")
		} else {
			p.Warnings = append(p.Warnings, "Removing WeManageIt's rules leaves "+fwrules.EngineName(p.Engine)+"'s own rules to decide.")
		}
	}
	if in.Kind == "release" && p.next == nil {
		p.Warnings = append(p.Warnings, "WeManageIt had no rules on this Server before, so it goes back to the Server's own firewall.")
	}
	p.Digest = previewDigest(p)
	return p, nil
}

// writableEngines are the engines an agent can write now; one that names
// none knows only WeManageIt's own table.
func writableEngines(st *agentprotocol.ManagedState) []string {
	if st == nil || !st.Writable {
		return []string{}
	}
	if len(st.Engines) == 0 {
		return []string{""}
	}
	return st.Engines
}

func engineNames(ids []string) string {
	names := []string{}
	for _, id := range ids {
		names = append(names, fwrules.EngineName(id))
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// removalText says what removing WeManageIt's rules from an engine does.
func removalText(engine string) string {
	switch {
	case fwrules.UsesChains(engine):
		t := "# Remove the chains " + fwrules.ChainIn + ", " + fwrules.ChainOut + " and " + fwrules.ChainDocker + " and the jumps to them\n"
		if engine != fwrules.IPTables {
			t += "# Remove WeManageIt's lines from " + fwrules.EngineName(engine) + "'s hook, and " + fwrules.ChainRulesDir + "\n"
		}
		return t
	case engine == fwrules.UFW:
		return "# Remove WeManageIt's lines from " + fwrules.UFWBefore + " and " + fwrules.UFWBefore6 + ", and reload UFW\n"
	}
	if engine == fwrules.Windows {
		return "# Remove every rule of the group WeManageIt from Windows Firewall\n"
	}
	return "# Remove " + fwrules.FirewalldIn + " and " + fwrules.FirewalldOut + ", and reload firewalld\n"
}

func filtersContainers(rs fwrules.Ruleset) bool {
	if rs.ForwardPolicy == fwrules.Drop {
		return true
	}
	for _, r := range rs.Rules {
		if r.Direction == fwrules.Container {
			return true
		}
	}
	return false
}

func containerAdvice(engine string) string {
	if engine == "" || fwrules.UsesChains(engine) {
		return "Add a rule for published ports to filter them."
	}
	return "Bind them to 127.0.0.1, or filter them with WeManageIt's own table or iptables."
}

func containerHost(ctx context.Context, m *Module, env string) bool {
	var engines, published []byte
	if m.DB.QueryRow(ctx, `SELECT engines,published FROM fw_hosts WHERE environment_id::text=$1`, env).Scan(&engines, &published) != nil {
		return false
	}
	var list []agentprotocol.FirewallEngine
	_ = json.Unmarshal(engines, &list)
	for _, e := range list {
		if e.ID == agentprotocol.EngineDocker && e.State == agentprotocol.FirewallOK {
			return true
		}
	}
	return len(published) > 2
}

func allowsContainers(rs fwrules.Ruleset) bool {
	for _, r := range rs.Rules {
		if r.Direction == fwrules.In && r.Action == fwrules.Accept && (r.Interface == "docker0" || r.Interface == "docker*") {
			return true
		}
	}
	return false
}

func previewDigest(p ChangePreview) string {
	type canon struct {
		Env, Kind, Prev, Next, Script, Mode, Set string
		Version, Window                          int
		Probes                                   []fwrules.Probe
	}
	b, _ := json.Marshal(canon{p.EnvironmentID, p.Kind, p.PreviousDigest, p.NextDigest, p.ScriptDigest, p.ConfirmMode, p.RuleSetID, p.RuleSetVersion, p.WindowSeconds, p.probes})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func changeRequest(w http.ResponseWriter, r *http.Request) (ChangeInput, bool) {
	var in ChangeInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid change")
		return in, false
	}
	in.Kind, in.ConfirmMode = strings.TrimSpace(in.Kind), strings.TrimSpace(in.ConfirmMode)
	return in, true
}

func writeChangeError(w http.ResponseWriter, err error) {
	var ce changeError
	if errors.As(err, &ce) {
		platform.Error(w, ce.code, ce.msg)
		return
	}
	platform.Error(w, 500, "Could not prepare the change")
}

// previewChange answers what a change would do, without doing it.
func (m *Module) previewChange(w http.ResponseWriter, r *http.Request) {
	in, ok := changeRequest(w, r)
	if !ok {
		return
	}
	p, err := m.prepare(r.Context(), r, platform.CurrentUser(r), r.PathValue("id"), in)
	if err != nil {
		writeChangeError(w, err)
		return
	}
	platform.JSON(w, 200, p)
}

// requestChange starts a previewed change once its digest and the typed
// names match, after a recent sign-in, the Change Calendar and, when the
// policy asks, Approvals.
func (m *Module) requestChange(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	in, ok := changeRequest(w, r)
	if !ok {
		return
	}
	deny := func(code int, msg string, details map[string]any) {
		details["reason"] = msg
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.rules.change.request", env, "denied", details))
		platform.Error(w, code, msg)
	}
	p, err := m.prepare(ctx, r, u, env, in)
	if err != nil {
		var ce changeError
		if errors.As(err, &ce) && (ce.code == 403 || ce.code == 409) {
			deny(ce.code, ce.msg, map[string]any{"server": env, "kind": in.Kind})
			return
		}
		writeChangeError(w, err)
		return
	}
	details := map[string]any{"server": p.Server, "kind": p.Kind, "ruleSet": p.RuleSetName, "version": p.RuleSetVersion, "previous": p.PreviousDigest, "next": p.NextDigest, "diff": auditDiff(p.Diff), "window": p.WindowSeconds, "confirmMode": p.ConfirmMode}
	if p.Blocked {
		deny(409, "The change would block a management path; see the checks in the preview", details)
		return
	}
	if in.Digest == "" || in.Digest != p.Digest {
		platform.Error(w, 409, "The Server's firewall, the rule set or the checks changed since the preview; preview it again")
		return
	}
	if strings.TrimSpace(in.ConfirmServer) != p.ConfirmServer || strings.TrimSpace(in.ConfirmRuleSet) != p.ConfirmRuleSet {
		platform.Error(w, 400, "Type the Server's name and the rule set's name (or remove) to confirm")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	// Containing an attack does not wait for the end of a change freeze.
	if m.ChangeGate != nil && p.Kind != "isolate" && p.Kind != "release" {
		label := "Firewall rules " + p.RuleSetName + " on " + p.Server
		if p.Kind == "remove" {
			label = "Remove WeManageIt's firewall rules on " + p.Server
		}
		if err := m.ChangeGate(ctx, u, "firewall.rules.apply", label, []string{env}); err != nil {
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
	if err = lockChange(ctx, tx, env); err != nil {
		writeChangeError(w, err)
		return
	}
	if err = m.insertChange(ctx, tx, id, p, u, state, "", 0); err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	details["change"], details["approval"] = id, p.NeedsApproval
	if p.NeedsApproval {
		if m.OpenApproval == nil {
			platform.Error(w, 409, "This change needs approval, and Approvals are not available in this edition")
			return
		}
		what := "apply the rule set " + p.RuleSetName + " (version " + strconv.Itoa(p.RuleSetVersion) + ")"
		switch p.Kind {
		case "remove":
			what = "remove WeManageIt's firewall rules"
		case "isolate":
			what = "isolate the Server: only the management addresses, the agent and DNS stay reachable,"
		case "release":
			what = "end the isolation and bring back the rules from before it"
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: RulesApprovalKind, RunID: id, Key: "change", SourceID: id, SourceName: "Firewall Rules",
			Title:       "Firewall change on " + p.Server,
			Description: fmt.Sprintf("%s asks to %s on %s: %d lines added, %d removed. The agent restores the previous rules unless the change is confirmed within %d seconds.", u.Username, what, p.Server, p.Added, p.Removed, p.WindowSeconds),
			RequireAuth: true, DisallowSelf: !s.RuleSelfApproval, Groups: s.RuleApprovalGroups, Roles: []string{"admin", "operator"}, Timeout: 24 * time.Hour, StartedBy: u})
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE fw_rule_applications SET approval_id=$2 WHERE id::text=$1`, id, a.ID); err != nil {
			platform.Error(w, 500, "Could not start the change")
			return
		}
		details["approvalId"] = a.ID
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "firewall.rules.change.request", id, "success", details)); err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall/rules"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	if !p.NeedsApproval {
		m.launchChange(id)
	}
	c, _ := scanChange(m.DB.QueryRow(ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE id::text=$1`, id))
	platform.JSON(w, 202, c)
}

// lockChange lets one request at a time start a change on a Server, and
// refuses when one is open there.
func lockChange(ctx context.Context, tx pgx.Tx, env string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.change:' || $1))`, env); err != nil {
		return refuse(500, "Could not start the change")
	}
	var open int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM fw_rule_applications WHERE environment_id::text=$1 AND state = ANY($2)`, env, openStates).Scan(&open); err != nil || open > 0 {
		return refuse(409, "Another change to this Server's firewall is waiting or under way; one runs at a time")
	}
	return nil
}

// insertChange writes a previewed change down, on its own or as one of a
// batch.
func (m *Module) insertChange(ctx context.Context, tx pgx.Tx, id string, p ChangePreview, u platform.User, state, batch string, pos int) error {
	prev, _ := json.Marshal(p.previous)
	next, _ := json.Marshal(p.next)
	diff, _ := json.Marshal(p.Diff)
	checks, _ := json.Marshal(p.Checks)
	probes, _ := json.Marshal(p.probes)
	var setID, batchID any
	if p.RuleSetID != "" {
		setID = p.RuleSetID
	}
	if batch != "" {
		batchID = batch
	}
	_, err := tx.Exec(ctx, `INSERT INTO fw_rule_applications(id,environment_id,server_name,ruleset_id,ruleset_name,ruleset_version,kind,state,previous,next,previous_digest,next_digest,script_digest,
 diff,checks,probes,digest,window_seconds,confirm_mode,broad,requested_by,requested_by_name,created_at,batch,batch_pos)
 VALUES($1,$2::uuid,$3,$4::uuid,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24::uuid,$25)`,
		id, p.EnvironmentID, p.Server, setID, p.RuleSetName, p.RuleSetVersion, p.Kind, state, nullJSON(prev), nullJSON(next), p.PreviousDigest, p.NextDigest, p.ScriptDigest,
		diff, checks, probes, p.Digest, p.WindowSeconds, p.ConfirmMode, p.Broad, u.ID, u.Username, m.now().UTC(), batchID, pos)
	return err
}

func nullJSON(b []byte) any {
	if string(b) == "null" {
		return nil
	}
	return b
}

// ChangeApprovalPermit: only someone who may change this Server's firewall
// answers its approval, as starting it needs.
func (m *Module) ChangeApprovalPermit(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	c, err := scanChange(m.DB.QueryRow(ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE id::text=$1`, a.RunID))
	if err != nil {
		return false, "The change is not found"
	}
	envs := []string{c.EnvironmentID}
	if c.Batch != "" {
		if err := m.DB.QueryRow(ctx, `SELECT array_agg(environment_id::text) FROM fw_rule_applications WHERE batch::text=$1`, c.Batch).Scan(&envs); err != nil {
			return false, "The change is not found"
		}
	}
	for _, env := range envs {
		if !m.mayRules(ctx, u) || !m.canExecute(ctx, u, env) {
			return false, "Answering needs the Firewall Rule Changes right and execute access to every Server it changes"
		}
	}
	return true, ""
}

// ChangeApprovalResolved runs an approved change, or closes a rejected one.
func (m *Module) ChangeApprovalResolved(ctx context.Context, a approvals.Approval) {
	if a.State != "approved" {
		tag, err := m.DB.Exec(ctx, `UPDATE fw_rule_applications SET state='rejected',message=$2,answered_by=$3,finished_at=$4 WHERE (id::text=$1 OR batch=(SELECT batch FROM fw_rule_applications WHERE id::text=$1)) AND state='approval'`, a.RunID, a.Failure(), a.Responder, m.now().UTC())
		if err == nil && tag.RowsAffected() > 0 {
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, Action: "firewall.rules.change.rejected", Resource: a.RunID, Outcome: "success", Details: map[string]any{"approval": a.ID, "state": a.State}})
			_ = live.Publish(ctx, m.DB, "/firewall/rules")
		}
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_rule_applications SET state='queued',answered_by=$2 WHERE (id::text=$1 OR batch=(SELECT batch FROM fw_rule_applications WHERE id::text=$1)) AND state='approval'`, a.RunID, a.Responder)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, Action: "firewall.rules.change.approved", Resource: a.RunID, Outcome: "success", Details: map[string]any{"approval": a.ID}})
	_ = live.Publish(ctx, m.DB, "/firewall/rules")
	if batch := m.batchOf(ctx, a.RunID); batch != "" {
		m.advanceBatch(ctx, batch)
		return
	}
	m.launchChange(a.RunID)
}

// changeHook replaces running a change in tests.
var changeHook func(m *Module, id string)

func (m *Module) launchChange(id string) {
	if changeHook != nil {
		changeHook(m, id)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(agentprotocol.MaxConfirmSeconds+120)*time.Second)
		defer cancel()
		if err := m.runChange(ctx, id); err != nil {
			slog.WarnContext(ctx, "Firewall: change failed", "change", id, "error", err)
		}
	}()
}

// changeRow is a change with what runs it.
type changeRow struct {
	Change
	previous, next *fwrules.Ruleset
	probes         []fwrules.Probe
	scriptDigest   string
}

func (m *Module) loadChange(ctx context.Context, id string) (changeRow, error) {
	var c changeRow
	var prev, next, probes []byte
	var err error
	c.Change, err = scanChange(m.DB.QueryRow(ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE id::text=$1`, id))
	if err != nil {
		return c, err
	}
	if err = m.DB.QueryRow(ctx, `SELECT previous,next,probes,script_digest FROM fw_rule_applications WHERE id::text=$1`, id).Scan(&prev, &next, &probes, &c.scriptDigest); err != nil {
		return c, err
	}
	if prev != nil {
		_ = json.Unmarshal(prev, &c.previous)
	}
	if next != nil {
		_ = json.Unmarshal(next, &c.next)
	}
	_ = json.Unmarshal(probes, &c.probes)
	return c, nil
}

// auditDiffLines bounds the diff an audit entry keeps: a change may have
// up to about two thousand lines a side, and each step of it is audited.
const auditDiffLines = 200

// auditDiff is a change's diff for the audit trail: only added and removed
// lines, each clipped, at most auditDiffLines of them and then a count of
// the rest. The change itself keeps the whole diff.
func auditDiff(d []fwrules.DiffLine) []fwrules.DiffLine {
	out := []fwrules.DiffLine{}
	more := 0
	for _, l := range d {
		switch {
		case l.Op != "+" && l.Op != "-":
		case len(out) >= auditDiffLines:
			more++
		default:
			out = append(out, fwrules.DiffLine{Op: l.Op, Text: clip(l.Text, 400)})
		}
	}
	if more > 0 {
		out = append(out, fwrules.DiffLine{Op: "...", Text: fmt.Sprintf("%d more changed lines; the change keeps the whole diff", more)})
	}
	return out
}

func (m *Module) changeAudit(ctx context.Context, c changeRow, action, outcome string, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["server"], details["ruleSet"], details["version"], details["diff"] = c.Server, c.RuleSetName, c.RuleSetVersion, auditDiff(c.Diff)
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: c.RequestedByName, ActorID: c.RequestedBy, Action: action, Resource: c.ID, Outcome: outcome, Details: details})
}

// finishChange sets a change's final state.
func (m *Module) finishChange(ctx context.Context, id, from, state, msg string) bool {
	tag, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_rule_applications SET state=$3,message=$4,finished_at=$5 WHERE id::text=$1 AND state=$2`, id, from, state, clip(msg, 500), m.now().UTC())
	ok := err == nil && tag.RowsAffected() > 0
	if ok {
		if batch := m.batchOf(context.WithoutCancel(ctx), id); batch != "" {
			m.advanceBatch(ctx, batch)
		}
	}
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall/rules")
	return ok
}

// noteApplied records that a Server now has what a change applied.
func (m *Module) noteApplied(ctx context.Context, c changeRow) {
	ctx = context.WithoutCancel(ctx)
	m.noteIsolation(ctx, c)
	if c.Kind == "remove" {
		_, _ = m.DB.Exec(ctx, `UPDATE fw_ruleset_servers SET applied_digest=$2,applied_version=0,applied_at=$3 WHERE environment_id::text=$1`, c.EnvironmentID, fwrules.DigestAbsent, m.now().UTC())
	} else {
		_, _ = m.DB.Exec(ctx, `UPDATE fw_ruleset_servers SET applied_digest=$2,applied_version=$3,applied_at=$4 WHERE environment_id::text=$1 AND ruleset_id::text=$5`, c.EnvironmentID, c.NextDigest, c.RuleSetVersion, m.now().UTC(), c.RuleSetID)
	}
	// Read the Server again so drift compares with what it now has, not
	// with what it had before the change; reading evaluates drift.
	if t, err := m.targetOf(ctx, c.EnvironmentID); err == nil && m.State != nil && m.read(ctx, t) == nil {
		return
	}
	m.evaluateDrift(ctx, c.EnvironmentID)
}

// runChange applies a queued change through the agent.
func (m *Module) runChange(ctx context.Context, id string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE fw_rule_applications SET state='applying',applied_at=$2 WHERE id::text=$1 AND state='queued'`, id, m.now().UTC())
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("The change is not waiting to run")
	}
	c, err := m.loadChange(ctx, id)
	if err != nil {
		return err
	}
	fail := func(msg string) error {
		m.finishChange(ctx, id, "applying", "failed", msg)
		m.changeAudit(ctx, c, "firewall.rules.change.apply", "failure", map[string]any{"reason": msg})
		m.evaluateDrift(context.WithoutCancel(ctx), c.EnvironmentID)
		return errors.New(msg)
	}
	m.forgetSettings()
	if s, err := m.Settings(ctx); err != nil || !s.RuleChanges {
		return fail("Firewall rule changes were turned off")
	}
	t, err := m.targetOf(ctx, c.EnvironmentID)
	if err != nil || m.Apply == nil {
		return fail("The Server no longer has host management on")
	}
	if m.AgentApproved != nil && !m.AgentApproved(ctx, t.Agent) {
		return fail("This Server is waiting for approval")
	}
	// The table must still be the one the preview replaced.
	if m.State != nil {
		_ = m.read(ctx, t)
	}
	if st, _, _ := m.managedOf(ctx, c.EnvironmentID); st == nil || st.Digest != c.PreviousDigest {
		return fail("WeManageIt's table on this Server changed since the preview; preview the change again")
	}
	res, err := m.Apply(ctx, t.Agent, agentprotocol.FirewallApplyRequest{ChangeID: id, Ruleset: c.next, ScriptDigest: c.scriptDigest, PreviousDigest: c.PreviousDigest, WindowSeconds: c.WindowSeconds, Probes: c.probes,
		Cut: c.Kind == "isolate"})
	if err != nil {
		return fail("The agent did not answer (" + printable(err.Error(), 200) + "). If it applied the change, it restores the previous rules by itself when the window ends.")
	}
	res.Message = printable(res.Message, 500)
	switch res.State {
	case agentprotocol.ApplyUnchanged:
		m.finishChange(ctx, id, "applying", "unchanged", "The Server already had these rules")
		m.changeAudit(ctx, c, "firewall.rules.change.apply", "success", map[string]any{"result": "unchanged"})
		m.noteApplied(ctx, c)
		return nil
	case agentprotocol.ApplyApplied:
	default:
		msg := firstNonEmpty(res.Message, "The agent refused the change")
		var names []string
		for _, b := range res.Blocked {
			if len(names) < 10 {
				names = append(names, printable(b.Probe.Name, 120)+" ("+printable(b.Rule, 120)+")")
			}
		}
		if len(names) > 0 {
			msg += ": " + strings.Join(names, "; ")
		}
		return fail(msg)
	}
	until := m.now().UTC().Add(time.Duration(c.WindowSeconds) * time.Second)
	if res.Until != nil && res.Until.Before(until.Add(time.Minute)) {
		until = res.Until.UTC()
	}
	if _, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_rule_applications SET state='confirming',applied_at=$2,until=$3,message=$4 WHERE id::text=$1 AND state='applying'`, id, m.now().UTC(), until, res.Message); err != nil {
		return err
	}
	m.changeAudit(ctx, c, "firewall.rules.change.apply", "success", map[string]any{"result": "applied", "until": until})
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall/rules")
	if c.ConfirmMode == "auto" {
		m.autoConfirm(ctx, id, until)
	}
	return nil
}

// errRulesOff refuses to keep a change once the kill switch is off.
var errRulesOff = errors.New("Firewall rule changes were turned off, so the change is not kept; it is rolled back, by the agent when the window ends if it cannot be reached now")

// confirmDelay is how long Core waits after a change before confirming it:
// the confirmation then reaches the agent through a task sent after the
// change took effect.
var confirmDelay = 3 * time.Second

// autoConfirm confirms a change once the agent answers a task sent after
// it, trying until shortly before the window ends.
func (m *Module) autoConfirm(ctx context.Context, id string, until time.Time) {
	wait := confirmDelay
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if m.now().After(until.Add(-2 * time.Second)) {
			return
		}
		done, err := m.confirmChange(ctx, id, "")
		if done || err == nil {
			return
		}
		wait = 5 * time.Second
	}
}

// confirmChange sends the confirmation. done is set when the change
// reached its end (confirmed, rolled back, or no longer confirming).
func (m *Module) confirmChange(ctx context.Context, id, by string) (bool, error) {
	c, err := m.loadChange(ctx, id)
	if err != nil {
		return true, err
	}
	if c.State != "confirming" {
		return true, nil
	}
	// The kill switch also stops confirmations: a change whose rollback the
	// switch could not reach, or that was still applying when it went off,
	// must not be kept afterwards by Keep Rules or the automatic mode.
	m.forgetSettings()
	if s, err := m.Settings(ctx); err != nil || !s.RuleChanges {
		if uerr := m.undo(ctx, id, "Stopped: firewall rule changes were turned off", firstNonEmpty(by, "Core")); uerr != nil {
			return false, errRulesOff
		}
		return true, errRulesOff
	}
	t, err := m.targetOf(ctx, c.EnvironmentID)
	if err != nil || m.Confirm == nil {
		return false, errors.New("The Server cannot be reached")
	}
	res, err := m.Confirm(ctx, t.Agent, agentprotocol.FirewallChangeRequest{ChangeID: id})
	if err != nil {
		return false, err
	}
	details := map[string]any{"by": firstNonEmpty(by, "Core, once the agent reached it after the change")}
	switch res.State {
	case agentprotocol.ChangeConfirmed:
		if m.finishChange(ctx, id, "confirming", "confirmed", c.Message) {
			m.changeAudit(ctx, c, "firewall.rules.change.confirm", "success", details)
			m.noteApplied(ctx, c)
		}
		return true, nil
	case agentprotocol.ChangeRolledBack:
		if m.finishChange(ctx, id, "confirming", "rolled_back", firstNonEmpty(printable(res.Message, 300), "The agent restored the previous rules")) {
			details["reason"] = printable(res.Message, 300)
			m.changeAudit(ctx, c, "firewall.rules.change.rollback", "success", details)
			m.evaluateDrift(context.WithoutCancel(ctx), c.EnvironmentID)
		}
		return true, nil
	case agentprotocol.ChangeUnknown:
		m.finishChange(ctx, id, "confirming", "failed", "The agent has no record of this change")
		m.changeAudit(ctx, c, "firewall.rules.change.confirm", "failure", map[string]any{"reason": "unknown to the agent"})
		return true, nil
	}
	return false, errors.New(firstNonEmpty(printable(res.Message, 300), "The agent could not confirm"))
}

// keepChange confirms a change by hand, within its window.
func (m *Module) keepChange(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	c, ok := m.changeFor(w, r, id)
	if !ok {
		return
	}
	if !m.mayRules(ctx, u) || !m.canExecute(ctx, u, c.EnvironmentID) {
		platform.Error(w, 403, "Keeping a change needs the Firewall Rule Changes right and execute access to the Server")
		return
	}
	if c.State != "confirming" {
		platform.Error(w, 409, "This change is not waiting for confirmation")
		return
	}
	if _, err := m.confirmChange(ctx, id, u.Username); errors.Is(err, errRulesOff) {
		platform.Error(w, 409, err.Error())
		return
	} else if err != nil {
		platform.Error(w, 502, "The agent could not be reached: "+printable(err.Error(), 200)+". Unless it is reached before the window ends, it restores the previous rules.")
		return
	}
	out, _ := scanChange(m.DB.QueryRow(ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE id::text=$1`, id))
	platform.JSON(w, 200, out)
}

// rollbackChange cancels a waiting change or rolls back one in its window.
func (m *Module) rollbackChange(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	c, ok := m.changeFor(w, r, id)
	if !ok {
		return
	}
	if !(u.Role == "admin" || c.RequestedBy == u.ID || m.mayRules(ctx, u)) || !m.canExecute(ctx, u, c.EnvironmentID) {
		platform.Error(w, 403, "Rolling back needs the Firewall Rule Changes right and execute access to the Server")
		return
	}
	if err := m.undo(ctx, c.ID, "Rolled back by "+u.Username, u.Username); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	out, _ := scanChange(m.DB.QueryRow(ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE id::text=$1`, id))
	platform.JSON(w, 200, out)
}

// undo cancels a change waiting for approval or to run, or asks the agent
// to restore the previous table of one in its window.
func (m *Module) undo(ctx context.Context, id, why, by string) error {
	c, err := m.loadChange(ctx, id)
	if err != nil {
		return errors.New("Change not found")
	}
	switch c.State {
	case "approval", "queued":
		if !m.finishChange(ctx, id, c.State, "cancelled", why) {
			return errors.New("The change already moved on; reload")
		}
		if m.CloseApproval != nil && c.State == "approval" {
			// A batch has one approval, on its first change.
			asked := id
			if c.Batch != "" {
				_ = m.DB.QueryRow(ctx, `SELECT id::text FROM fw_rule_applications WHERE batch::text=$1 AND batch_pos=0`, c.Batch).Scan(&asked)
			}
			m.CloseApproval(ctx, RulesApprovalKind, asked)
		}
		m.changeAudit(ctx, c, "firewall.rules.change.cancel", "success", map[string]any{"by": by})
		return nil
	case "confirming":
		t, err := m.targetOf(ctx, c.EnvironmentID)
		if err != nil || m.Rollback == nil {
			return errors.New("The Server cannot be reached; the agent restores the previous rules by itself when the window ends")
		}
		res, err := m.Rollback(ctx, t.Agent, agentprotocol.FirewallChangeRequest{ChangeID: id})
		if err != nil {
			return errors.New("The agent could not be reached (" + printable(err.Error(), 200) + "); it restores the previous rules by itself when the window ends")
		}
		switch res.State {
		case agentprotocol.ChangeRolledBack:
			if m.finishChange(ctx, id, "confirming", "rolled_back", why) {
				m.changeAudit(ctx, c, "firewall.rules.change.rollback", "success", map[string]any{"by": by})
				m.evaluateDrift(context.WithoutCancel(ctx), c.EnvironmentID)
			}
			return nil
		case agentprotocol.ChangeConfirmed:
			return errors.New("The change was already confirmed; apply another rule set to undo it")
		}
		return errors.New(firstNonEmpty(printable(res.Message, 300), "The agent could not roll back"))
	}
	return errors.New("This change already finished")
}

// changeFor reads a change the caller may read: one on a Server they may
// read.
func (m *Module) changeFor(w http.ResponseWriter, r *http.Request, id string) (Change, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !uuidLike(id) {
		platform.Error(w, 404, "Change not found")
		return Change{}, false
	}
	c, err := scanChange(m.DB.QueryRow(ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE id::text=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !m.visibleTo(ctx, u)(c.EnvironmentID)) {
		platform.Error(w, 404, "Change not found")
		return c, false
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the change")
		return c, false
	}
	return c, true
}

func (m *Module) getChange(w http.ResponseWriter, r *http.Request) {
	if c, ok := m.changeFor(w, r, r.PathValue("id")); ok {
		platform.JSON(w, 200, c)
	}
}

// listChanges lists changes on Servers the caller may read, newest first.
func (m *Module) listChanges(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	server := r.URL.Query().Get("server")
	if server != "" && !uuidLike(server) {
		platform.Error(w, 400, "Unknown Server")
		return
	}
	visible := m.visibleTo(ctx, u)
	if server != "" && !visible(server) {
		platform.Error(w, 403, "You may not read this Server")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE ($1='' OR environment_id::text=$1) ORDER BY created_at DESC LIMIT 500`, server)
	if err != nil {
		platform.Error(w, 500, "Could not list changes")
		return
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		c, err := scanChange(rows)
		if err == nil && visible(c.EnvironmentID) && len(out) < 100 {
			out = append(out, c)
		}
	}
	platform.JSON(w, 200, out)
}

// adoptObserved makes what is on the Server the declared rule set: the
// bound rule set when only this Server uses it, otherwise a new one bound
// to it. It changes nothing on the Server.
func (m *Module) adoptObserved(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayRules(ctx, u) {
		platform.Error(w, 403, "Rule sets need the Firewall Rule Changes right")
		return
	}
	if !uuidLike(env) || !m.visibleTo(ctx, u)(env) {
		platform.Error(w, 404, "Server not found")
		return
	}
	if !m.canExecute(ctx, u, env) {
		platform.Error(w, 403, "Adopting needs execute access to the Server")
		return
	}
	t, err := m.targetOf(ctx, env)
	if err != nil {
		platform.Error(w, 400, errNoServer.Error())
		return
	}
	if m.busy(ctx, env) {
		platform.Error(w, 409, "A change to this Server's firewall is under way")
		return
	}
	st, _, _ := m.managedOf(ctx, env)
	if st == nil || !st.Present || !st.Readable || st.Ruleset == nil {
		platform.Error(w, 409, "There is no WeManageIt table on this Server that WeManageIt can read; apply a rule set instead")
		return
	}
	observed := *st.Ruleset
	b, err := m.bindingOf(ctx, env)
	if err != nil {
		platform.Error(w, 500, "Could not read the rule set")
		return
	}
	var shared int
	if b != nil {
		_ = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM fw_ruleset_servers WHERE ruleset_id::text=$1)+(SELECT count(*) FROM fw_ruleset_groups WHERE ruleset_id::text=$1)`, b.RuleSetID).Scan(&shared)
	}
	var in RuleSetInput
	var before *RuleSet
	id := platform.ID()
	if b != nil && shared == 1 {
		list, err := m.ruleSets(ctx, platform.User{Role: "admin"}, b.RuleSetID, false)
		if err != nil || len(list) != 1 {
			platform.Error(w, 500, "Could not read the rule set")
			return
		}
		before, id = &list[0], b.RuleSetID
		in = RuleSetInput{Name: list[0].Name, Description: list[0].Description, Ruleset: observed, Servers: []string{env}, Version: list[0].Version}
	} else {
		in = RuleSetInput{Name: clip(t.Name, 60) + " (Adopted)", Description: "Adopted from what was on " + t.Name, Ruleset: observed, Servers: []string{env}}
	}
	if err := in.clean(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if code, err := m.writeRuleSet(ctx, r, u, id, in, before); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	digest := fwrules.Digest(&observed)
	_, _ = m.DB.Exec(ctx, `UPDATE fw_ruleset_servers SET applied_digest=$2,applied_version=(SELECT version FROM fw_rulesets WHERE id::text=$3),applied_at=$4 WHERE environment_id::text=$1`, env, digest, id, m.now().UTC())
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.rules.adopt", env, "success", map[string]any{"ruleSet": id, "digest": digest, "rules": describeRules(observed)}))
	m.evaluateDrift(context.WithoutCancel(ctx), env)
	list, _ := m.ruleSets(ctx, u, id, false)
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
		return
	}
	platform.Error(w, 500, "Could not read the rule set")
}

// settleChanges finds out what happened to changes whose window passed
// without Core confirming them (the agent was cut off, or Core stopped):
// the agent says whether it restored the previous table.
func (m *Module) settleChanges(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,environment_id::text,until FROM fw_rule_applications WHERE state='confirming' AND until < $1`, m.now().Add(-15*time.Second))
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
		c, err := m.loadChange(ctx, d.id)
		if err != nil {
			continue
		}
		if t, err := m.targetOf(ctx, d.env); err == nil && m.State != nil {
			_ = m.read(ctx, t)
		}
		st, _, _ := m.managedOf(ctx, d.env)
		switch {
		case st != nil && st.LastRollback != nil && st.LastRollback.ChangeID == d.id:
			if m.finishChange(ctx, d.id, "confirming", "rolled_back", firstNonEmpty(st.LastRollback.Reason, "The agent restored the previous rules")) {
				m.changeAudit(ctx, c, "firewall.rules.change.rollback", "success", map[string]any{"by": "the agent", "reason": st.LastRollback.Reason, "restored": st.LastRollback.OK})
			}
		case st != nil && st.Confirmed == d.id:
			if m.finishChange(ctx, d.id, "confirming", "confirmed", c.Message) {
				m.changeAudit(ctx, c, "firewall.rules.change.confirm", "success", map[string]any{"by": "found confirmed on the agent"})
				m.noteApplied(ctx, c)
			}
		case m.now().After(d.until.Add(10 * time.Minute)):
			if m.finishChange(ctx, d.id, "confirming", "failed", "The agent was not reached after the window; unconfirmed, it restores the previous rules by itself") {
				m.changeAudit(ctx, c, "firewall.rules.change.rollback", "failure", map[string]any{"reason": "agent not reached"})
			}
		}
		m.evaluateDrift(ctx, d.env)
	}
	defer m.resumeBatches(ctx)
	// Changes whose Core stopped while applying them. (A queued change left
	// by a stopped Core is cancelled with Roll Back, or by the kill switch.)
	if tag, err := m.DB.Exec(ctx, `UPDATE fw_rule_applications SET state='failed',message='Interrupted: Core stopped while applying; the agent restores the previous rules unless confirmed',finished_at=$2
 WHERE state='applying' AND COALESCE(applied_at,created_at) < $1`, m.now().Add(-15*time.Minute), m.now().UTC()); err == nil && tag.RowsAffected() > 0 {
		_ = live.Publish(ctx, m.DB, "/firewall/rules")
	}
}

// stopAllChanges is the kill switch: waiting changes are cancelled and
// changes in their window rolled back.
func (m *Module) stopAllChanges(ctx context.Context, by string) {
	m.stopDeviceChanges(ctx, by)
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_rule_applications WHERE state IN ('approval','queued','confirming')`)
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
		if err := m.undo(ctx, id, "Stopped: firewall rule changes were turned off", by); err != nil {
			slog.WarnContext(ctx, "Firewall: stopping a change failed", "change", id, "error", err)
		}
	}
}
