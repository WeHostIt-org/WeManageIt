package firewall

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
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Rule sets for groups of Servers. A rule set may be bound to a group
// (Infrastructure's Fleet groups: Servers chosen by hand or by tag), and
// then every Server in the group has it, those that join later included. A
// Server bound by hand keeps its own rule set; one in several bound groups
// has the rule set of the group bound first. Binding changes nothing on any
// Server: a person applies the rule set, to one Server or to several at
// once.
//
// Applied to several, the changes are previewed for every Server and run
// one after the other: the next starts only when the last one was
// confirmed, and any other end cancels those still waiting.

const schemaRuleGroups = `
CREATE TABLE fw_ruleset_groups(group_id uuid PRIMARY KEY, ruleset_id uuid NOT NULL REFERENCES fw_rulesets(id),
 bound_by text NOT NULL DEFAULT '', bound_at timestamptz NOT NULL);
CREATE INDEX fw_ruleset_groups_set ON fw_ruleset_groups(ruleset_id);
ALTER TABLE fw_ruleset_servers ADD COLUMN group_id uuid;
ALTER TABLE fw_rule_applications ADD COLUMN batch uuid, ADD COLUMN batch_pos integer NOT NULL DEFAULT 0;
CREATE INDEX fw_rule_applications_batch ON fw_rule_applications(batch, batch_pos) WHERE batch IS NOT NULL;
INSERT INTO module_migrations VALUES('firewall',18);`

// MaxBatch is how many Servers one apply covers.
const MaxBatch = 100

// HostGroup is a group of Servers a rule set can be bound to.
type HostGroup struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Servers []string `json:"servers"`
}

// RuleSetGroup is a group a rule set is bound to. Elsewhere counts its
// Servers that have another rule set, by hand or through another group.
type RuleSetGroup struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Servers   int    `json:"servers"`
	Elsewhere int    `json:"elsewhere"`
}

// hostGroups lists the groups, each with only the Servers that can have a
// rule set.
func (m *Module) hostGroups(ctx context.Context) ([]HostGroup, error) {
	if m.HostGroups == nil {
		return []HostGroup{}, nil
	}
	list, err := m.HostGroups(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id FROM (`+eligible+`) t(id,name,agent)`)
	if err != nil {
		return nil, err
	}
	can := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		can[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []HostGroup{}
	for _, g := range list {
		servers := []string{}
		for _, id := range g.Servers {
			if can[id] {
				servers = append(servers, id)
			}
		}
		g.Servers = servers
		out = append(out, g)
	}
	return out, nil
}

// groupsFor are the groups whose every Server the caller may run things
// on: those they may bind a rule set to.
func (m *Module) groupsFor(ctx context.Context, u platform.User) ([]HostGroup, error) {
	list, err := m.hostGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := []HostGroup{}
	for _, g := range list {
		all := len(g.Servers) > 0 || u.Role == "admin"
		for _, env := range g.Servers {
			all = all && m.canExecute(ctx, u, env)
		}
		if all {
			out = append(out, g)
		}
	}
	return out, nil
}

func (m *Module) listHostGroups(w http.ResponseWriter, r *http.Request) {
	out, err := m.groupsFor(r.Context(), platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not list the groups")
		return
	}
	platform.JSON(w, 200, out)
}

// checkGroups refuses groups the caller may not bind a rule set to.
func (m *Module) checkGroups(ctx context.Context, u platform.User, groups []string) (int, error) {
	if len(groups) == 0 {
		return 0, nil
	}
	may, err := m.groupsFor(ctx, u)
	if err != nil {
		return 500, errors.New("Could not read the groups")
	}
	for _, id := range groups {
		found := false
		for _, g := range may {
			found = found || g.ID == id
		}
		if !found {
			return 403, errors.New("Binding a rule set to a group needs execute access to every Server in it")
		}
	}
	return 0, nil
}

// syncGroups makes the bindings that come from groups follow who is in
// them. It changes nothing on any Server.
func (m *Module) syncGroups(ctx context.Context) error {
	var bound int
	if err := m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM fw_ruleset_groups)+(SELECT count(*) FROM fw_ruleset_servers WHERE group_id IS NOT NULL)`).Scan(&bound); err != nil || bound == 0 {
		return err
	}
	groups, err := m.hostGroups(ctx)
	if err != nil {
		return err
	}
	byID := map[string]HostGroup{}
	ids := []string{}
	for _, g := range groups {
		byID[g.ID] = g
		ids = append(ids, g.ID)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.rulesets'))`); err != nil {
		return err
	}
	// A group that was deleted takes its binding along.
	if _, err = tx.Exec(ctx, `DELETE FROM fw_ruleset_groups WHERE NOT (group_id::text = ANY($1))`, ids); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT group_id::text,ruleset_id::text,bound_by FROM fw_ruleset_groups ORDER BY bound_at,group_id`)
	if err != nil {
		return err
	}
	type want struct{ group, set, by string }
	wanted := map[string]want{}
	for rows.Next() {
		var b want
		if err = rows.Scan(&b.group, &b.set, &b.by); err != nil {
			rows.Close()
			return err
		}
		for _, env := range byID[b.group].Servers {
			if _, taken := wanted[env]; !taken {
				wanted[env] = b
			}
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	envs, groupIDs, sets, by := []string{}, []string{}, []string{}, []string{}
	for env, b := range wanted {
		envs, groupIDs, sets, by = append(envs, env), append(groupIDs, b.group), append(sets, b.set), append(by, b.by)
	}
	changed := []string{}
	note := func(rows pgx.Rows, err error) error {
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var env string
			if err := rows.Scan(&env); err != nil {
				return err
			}
			changed = append(changed, env)
		}
		return rows.Err()
	}
	if err = note(tx.Query(ctx, `DELETE FROM fw_ruleset_servers WHERE group_id IS NOT NULL AND NOT (environment_id::text = ANY($1)) RETURNING environment_id::text`, envs)); err != nil {
		return err
	}
	if err = note(tx.Query(ctx, `INSERT INTO fw_ruleset_servers(environment_id,ruleset_id,group_id,bound_by,bound_at)
 SELECT e::uuid,s::uuid,g::uuid,b,$5 FROM unnest($1::text[],$2::text[],$3::text[],$4::text[]) AS t(e,s,g,b)
 ON CONFLICT(environment_id) DO UPDATE SET ruleset_id=EXCLUDED.ruleset_id,group_id=EXCLUDED.group_id,bound_by=EXCLUDED.bound_by,bound_at=EXCLUDED.bound_at
 WHERE fw_ruleset_servers.group_id IS NOT NULL AND (fw_ruleset_servers.ruleset_id<>EXCLUDED.ruleset_id OR fw_ruleset_servers.group_id<>EXCLUDED.group_id) RETURNING environment_id::text`,
		envs, sets, groupIDs, by, m.now().UTC())); err != nil {
		return err
	}
	if len(changed) > 0 {
		if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "Core", Action: "firewall.rules.groups.sync", Resource: "firewall", Outcome: "success", Details: map[string]any{"servers": changed}}); err != nil {
			return err
		}
		if err = live.Publish(ctx, tx, "/firewall/rules"); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	for _, env := range changed {
		m.evaluateDrift(ctx, env)
	}
	return nil
}

// addGroups fills in the groups rule sets are bound to: for those the
// caller may read a Server of (or administers).
func (m *Module) addGroups(ctx context.Context, u platform.User, sets []RuleSet, byID map[string]int) error {
	rows, err := m.DB.Query(ctx, `SELECT g.group_id::text,g.ruleset_id::text FROM fw_ruleset_groups g ORDER BY g.bound_at,g.group_id`)
	if err != nil {
		return err
	}
	type pair struct{ group, set string }
	var bound []pair
	for rows.Next() {
		var p pair
		if rows.Scan(&p.group, &p.set) == nil {
			bound = append(bound, p)
		}
	}
	rows.Close()
	if rows.Err() != nil || len(bound) == 0 {
		return rows.Err()
	}
	groups, err := m.hostGroups(ctx)
	if err != nil {
		return err
	}
	through := map[string]string{}
	rows, err = m.DB.Query(ctx, `SELECT environment_id::text,group_id::text FROM fw_ruleset_servers WHERE group_id IS NOT NULL`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var env, group string
		if rows.Scan(&env, &group) == nil {
			through[env] = group
		}
	}
	rows.Close()
	visible := m.visibleTo(ctx, u)
	for _, p := range bound {
		i, ok := byID[p.set]
		if !ok {
			continue
		}
		for _, g := range groups {
			if g.ID != p.group {
				continue
			}
			out := RuleSetGroup{ID: g.ID, Name: g.Name}
			for _, env := range g.Servers {
				if visible(env) {
					out.Servers++
					if through[env] != g.ID {
						out.Elsewhere++
					}
				}
			}
			if out.Servers > 0 || u.Role == "admin" {
				sets[i].Groups = append(sets[i].Groups, out)
			}
		}
	}
	return rows.Err()
}

// BatchInput previews or requests applying a rule set to several of the
// Servers it is bound to.
type BatchInput struct {
	// Servers to apply to; empty in a preview is every bound Server that
	// does not have the rule set yet.
	Servers       []string `json:"servers"`
	ConfirmMode   string   `json:"confirmMode"`
	WindowSeconds int      `json:"windowSeconds"`
	// Digest is the preview's, ConfirmRuleSet the rule set's name typed
	// back.
	Digest         string `json:"digest"`
	ConfirmRuleSet string `json:"confirmRuleSet"`
}

// BatchItem is one Server in a preview: its change, or why there is none.
type BatchItem struct {
	EnvironmentID string         `json:"environmentId"`
	Server        string         `json:"server"`
	Problem       string         `json:"problem"`
	Preview       *ChangePreview `json:"preview"`
}

// BatchPreview is what applying a rule set to several Servers would do.
type BatchPreview struct {
	RuleSetID      string      `json:"ruleSetId"`
	ConfirmRuleSet string      `json:"confirmRuleSet"`
	Items          []BatchItem `json:"items"`
	// Ready counts the Servers that would change; the others already have
	// the rules or cannot take them.
	Ready         int    `json:"ready"`
	NeedsApproval bool   `json:"needsApproval"`
	Digest        string `json:"digest"`
}

// ready are the previews that would run, in order.
func (p BatchPreview) ready() []ChangePreview {
	out := []ChangePreview{}
	for _, i := range p.Items {
		if i.Problem == "" && i.Preview != nil && !i.Preview.Unchanged {
			out = append(out, *i.Preview)
		}
	}
	return out
}

func (m *Module) prepareBatch(ctx context.Context, r *http.Request, u platform.User, id string, in BatchInput) (BatchPreview, error) {
	p := BatchPreview{RuleSetID: id, Items: []BatchItem{}}
	if !uuidLike(id) {
		return p, refuse(404, "Rule set not found")
	}
	sets, err := m.ruleSets(ctx, u, id, false)
	if err != nil {
		return p, err
	}
	if len(sets) != 1 {
		return p, refuse(404, "Rule set not found")
	}
	set := sets[0]
	p.ConfirmRuleSet = set.Name
	names := map[string]string{}
	for _, s := range set.Servers {
		names[s.EnvironmentID] = s.Name
	}
	servers := uniq(in.Servers)
	if len(servers) == 0 {
		for _, s := range set.Servers {
			if s.Drift != DriftInSync {
				servers = append(servers, s.EnvironmentID)
			}
		}
	}
	if len(servers) > MaxBatch {
		return p, refuse(400, fmt.Sprintf("At most %d Servers at a time", MaxBatch))
	}
	for _, env := range servers {
		if names[env] == "" {
			return p, refuse(409, "Choose Servers this rule set is bound to")
		}
	}
	sort.SliceStable(servers, func(i, j int) bool { return names[servers[i]] < names[servers[j]] })
	p.Items = make([]BatchItem, len(servers))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, env := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			item := BatchItem{EnvironmentID: env, Server: names[env]}
			one, err := m.prepare(ctx, r, u, env, ChangeInput{Kind: "apply", ConfirmMode: in.ConfirmMode, WindowSeconds: in.WindowSeconds})
			var ce changeError
			switch {
			case errors.As(err, &ce):
				item.Problem = ce.msg
			case err != nil:
				item.Problem = "Could not prepare the change"
			case one.RuleSetID != id:
				item.Problem = "This Server was bound to another rule set meanwhile"
			default:
				item.Preview = &one
				if one.Blocked {
					item.Problem = "The change would block a management path"
				}
			}
			p.Items[i] = item
		}()
	}
	wg.Wait()
	sum := sha256.New()
	for _, one := range p.ready() {
		p.Ready++
		p.NeedsApproval = p.NeedsApproval || one.NeedsApproval
		sum.Write([]byte(one.Digest))
	}
	p.Digest = hex.EncodeToString(sum.Sum(nil)[:16])
	return p, nil
}

func batchRequest(w http.ResponseWriter, r *http.Request) (BatchInput, bool) {
	var in BatchInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid change")
		return in, false
	}
	return in, true
}

func (m *Module) previewBatch(w http.ResponseWriter, r *http.Request) {
	in, ok := batchRequest(w, r)
	if !ok {
		return
	}
	p, err := m.prepareBatch(r.Context(), r, platform.CurrentUser(r), r.PathValue("id"), in)
	if err != nil {
		writeChangeError(w, err)
		return
	}
	platform.JSON(w, 200, p)
}

// requestBatch starts a previewed change to several Servers.
func (m *Module) requestBatch(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	in, ok := batchRequest(w, r)
	if !ok {
		return
	}
	if len(in.Servers) == 0 {
		platform.Error(w, 400, "Choose the Servers to change")
		return
	}
	p, err := m.prepareBatch(ctx, r, u, r.PathValue("id"), in)
	if err != nil {
		writeChangeError(w, err)
		return
	}
	run := p.ready()
	switch {
	case in.Digest == "" || in.Digest != p.Digest:
		platform.Error(w, 409, "A Server's firewall, the rule set or the checks changed since the preview; preview it again")
		return
	case len(run) == 0:
		platform.Error(w, 409, "No chosen Server would change")
		return
	case strings.TrimSpace(in.ConfirmRuleSet) != p.ConfirmRuleSet:
		platform.Error(w, 400, "Type the rule set's name to confirm")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	names, envs := []string{}, []string{}
	for _, one := range run {
		names, envs = append(names, one.Server), append(envs, one.EnvironmentID)
	}
	batch := platform.ID()
	details := map[string]any{"ruleSet": p.ConfirmRuleSet, "servers": names, "batch": batch, "approval": p.NeedsApproval}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "firewall.rules.apply", fmt.Sprintf("Firewall rules %s on %d Servers", p.ConfirmRuleSet, len(run)), envs); err != nil {
			details["reason"] = err.Error()
			_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.rules.change.request", batch, "denied", details))
			platform.Error(w, 409, err.Error())
			return
		}
	}
	if p.NeedsApproval && m.OpenApproval == nil {
		platform.Error(w, 409, "This change needs approval, and Approvals are not available in this edition")
		return
	}
	s, _ := m.Settings(ctx)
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
	// Always in the same order, so two requests cannot wait for each other.
	locked := append([]string{}, envs...)
	sort.Strings(locked)
	for _, env := range locked {
		if err = lockChange(ctx, tx, env); err != nil {
			writeChangeError(w, err)
			return
		}
	}
	ids := []string{}
	for i, one := range run {
		id := platform.ID()
		ids = append(ids, id)
		if err = m.insertChange(ctx, tx, id, one, u, state, batch, i); err != nil {
			platform.Error(w, 500, "Could not start the change")
			return
		}
	}
	if p.NeedsApproval {
		shown := names
		if len(shown) > 10 {
			shown = append(append([]string{}, names[:10]...), fmt.Sprintf("%d more", len(names)-10))
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: RulesApprovalKind, RunID: ids[0], Key: "change", SourceID: ids[0], SourceName: "Firewall Rules",
			Title:       fmt.Sprintf("Firewall change on %d Servers", len(run)),
			Description: fmt.Sprintf("%s asks to apply the rule set %s (version %d) to %s, one after the other. It stops at the first Server where the change is not confirmed, and that Server's previous rules are restored.", u.Username, p.ConfirmRuleSet, run[0].RuleSetVersion, strings.Join(shown, ", ")),
			RequireAuth: true, DisallowSelf: !s.RuleSelfApproval, Groups: s.RuleApprovalGroups, Roles: []string{"admin", "operator"}, Timeout: 24 * time.Hour, StartedBy: u})
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE fw_rule_applications SET approval_id=$2 WHERE batch::text=$1`, batch, a.ID); err != nil {
			platform.Error(w, 500, "Could not start the change")
			return
		}
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "firewall.rules.change.request", batch, "success", details)); err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall/rules"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	if !p.NeedsApproval {
		m.advanceBatch(ctx, batch)
	}
	rows, err := m.DB.Query(ctx, `SELECT `+changeColumns+` FROM fw_rule_applications WHERE batch::text=$1 ORDER BY batch_pos`, batch)
	out := []Change{}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			if c, err := scanChange(rows); err == nil {
				out = append(out, c)
			}
		}
	}
	platform.JSON(w, 202, out)
}

// advanceBatch starts the next change of a batch once the last one was
// confirmed, and cancels those still waiting when one ended any other way.
func (m *Module) advanceBatch(ctx context.Context, batch string) {
	ctx = context.WithoutCancel(ctx)
	var running int
	var next, failed string
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FILTER(WHERE state IN ('applying','confirming')),
 COALESCE((array_agg(id::text ORDER BY batch_pos) FILTER(WHERE state='queued'))[1],''),
 COALESCE((array_agg(server_name ORDER BY batch_pos) FILTER(WHERE state IN ('failed','rolled_back','cancelled','rejected')))[1],'')
 FROM fw_rule_applications WHERE batch::text=$1`, batch).Scan(&running, &next, &failed); err != nil {
		return
	}
	if failed != "" {
		m.cancelBatch(ctx, batch, "Not started: the change to "+failed+" was not kept")
		return
	}
	if running == 0 && next != "" {
		m.launchChange(next)
	}
}

// cancelBatch cancels the changes of a batch that have not started.
func (m *Module) cancelBatch(ctx context.Context, batch, why string) {
	tag, err := m.DB.Exec(ctx, `UPDATE fw_rule_applications SET state='cancelled',message=$2,finished_at=$3 WHERE batch::text=$1 AND state IN ('approval','queued')`, batch, clip(why, 500), m.now().UTC())
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "Core", Action: "firewall.rules.change.cancel", Resource: batch, Outcome: "success", Details: map[string]any{"reason": why, "changes": tag.RowsAffected()}})
	_ = live.Publish(ctx, m.DB, "/firewall/rules")
}

// batchOf is the batch a change belongs to, "" when it is on its own.
func (m *Module) batchOf(ctx context.Context, id string) string {
	var batch string
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(batch::text,'') FROM fw_rule_applications WHERE id::text=$1`, id).Scan(&batch)
	return batch
}

// resumeBatches goes on with batches whose Core stopped between two
// changes.
func (m *Module) resumeBatches(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT batch::text FROM fw_rule_applications WHERE batch IS NOT NULL GROUP BY batch
 HAVING count(*) FILTER(WHERE state='queued')>0 AND count(*) FILTER(WHERE state IN ('applying','confirming','approval'))=0`)
	if err != nil {
		return
	}
	var list []string
	for rows.Next() {
		var b string
		if rows.Scan(&b) == nil {
			list = append(list, b)
		}
	}
	rows.Close()
	for _, b := range list {
		m.advanceBatch(ctx, b)
	}
}
