package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A host group is the Servers with a tag and a project what the inventory
// says belongs to it, and more people may change those than may decide who
// gets a secret. So what joins later waits: production files are not
// delivered there and a grant does not count there until an administrator
// approves it, as for a production release.

// targetsSchema is migration 12: what an assignment of config files or a
// grant was approved for. target is server:ID or stack:ID.
const targetsSchema = `
CREATE TABLE secret_targets(
 kind text NOT NULL CHECK(kind IN ('files','grant')), ref uuid NOT NULL, target text NOT NULL,
 approved_by text NOT NULL, approver text NOT NULL DEFAULT '', approved_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(kind,ref,target));
INSERT INTO module_migrations VALUES('secrets',12);`

const targetsKind = "targets"

// PendingTarget is a Server or Stack that joined a host group or a project
// and waits for an approval.
type PendingTarget struct {
	Target string `json:"target"` // server:ID or stack:ID
	Name   string `json:"name"`
}

// joined lists what a host group, a project, a Server or a Stack stands for
// now, as targets.
func (m *Module) joined(ctx context.Context, kind, ref string) ([]string, error) {
	if kind == "project" {
		rows, err := m.DB.Query(ctx, `SELECT DISTINCT i.perm_kind||':'||i.perm_id FROM inventory_attributes a JOIN inventory_assets i ON i.id=a.asset_id WHERE a.project_id::text=$1 AND i.state<>'removed' AND i.perm_kind IN ('server','stack')`, ref)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[string])
	}
	ids, err := m.targetServers(ctx, kind, ref)
	for i := range ids {
		ids[i] = "server:" + ids[i]
	}
	return ids, err
}

// groups says whether what a grant applies to can grow by itself.
func groups(appliesKind string) bool { return appliesKind == "host_group" || appliesKind == "project" }

func recordTargets(ctx context.Context, q querier, kind, ref string, targets []string, by, approver string) error {
	_, err := q.Exec(ctx, `INSERT INTO secret_targets(kind,ref,target,approved_by,approver) SELECT $1,$2::uuid,t,$4,$5 FROM unnest($3::text[]) t ON CONFLICT DO NOTHING`, kind, ref, targets, by, approver)
	return err
}

func (m *Module) approvedTargets(ctx context.Context, kind, ref string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT target FROM secret_targets WHERE kind=$1 AND ref=$2::uuid`, kind, ref)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// split parts what is there now into what was approved and what waits.
func (m *Module) split(ctx context.Context, kind, ref string, now []string) (approved, waiting []string, err error) {
	known, err := m.approvedTargets(ctx, kind, ref)
	for _, t := range now {
		if slices.Contains(known, t) {
			approved = append(approved, t)
		} else {
			waiting = append(waiting, t)
		}
	}
	return approved, waiting, err
}

func (m *Module) targetNamed(ctx context.Context, targets []string) []PendingTarget {
	out := []PendingTarget{}
	for _, t := range targets {
		kind, id, _ := strings.Cut(t, ":")
		name := id
		if kind == "stack" {
			_ = m.DB.QueryRow(ctx, `SELECT s.name||' on '||e.name FROM stacks s JOIN environments e ON e.id=s.environment_id WHERE s.id::text=$1`, id).Scan(&name)
		} else {
			_ = m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, id).Scan(&name)
		}
		out = append(out, PendingTarget{t, name})
	}
	slices.SortFunc(out, func(a, b PendingTarget) int { return strings.Compare(a.Name+a.Target, b.Name+b.Target) })
	return out
}

func targetNames(list []PendingTarget) string {
	out := make([]string, len(list))
	for i, t := range list {
		out[i] = t.Name
	}
	return strings.Join(out, ", ")
}

// reached words where a tree is delivered now, so that an approval of what
// changes in it is for these Servers and for no others.
func (m *Module) reached(ctx context.Context, all map[string]Tree, tree string) (string, error) {
	ctx = tenant.AsPlatform(ctx)
	list, err := m.assignments(ctx, all, `ended_at IS NULL`)
	if err != nil {
		return "", err
	}
	to := []string{}
	for _, a := range list {
		if !slices.ContainsFunc(chain(all, a.TreeID), func(t Tree) bool { return t.ID == tree }) {
			continue
		}
		now, err := m.joined(ctx, a.TargetKind, a.TargetRef)
		if err != nil {
			return "", err
		}
		for _, t := range m.targetNamed(ctx, now) {
			to = append(to, t.Name)
		}
	}
	slices.Sort(to)
	return strings.Join(slices.Compact(to), ", "), nil
}

// guarded says whether what joins an assignment later has to be approved:
// for production, and when a secret in it needs a second administrator.
func (m *Module) guarded(ctx context.Context, s Settings, all map[string]Tree, a FileAssignment) (guarded, second bool, err error) {
	names := []string{}
	for _, versions := range []map[string]int{nil, a.released} {
		x, err := m.merge(ctx, all, a.TreeID, versions)
		if err != nil {
			return true, true, nil // Nothing is delivered of a broken tree.
		}
		names = append(names, x.secretsIn()...)
	}
	need, err := m.second(ctx, m.DB, s, names)
	if err != nil {
		return true, true, err
	}
	return a.Production || len(need) > 0, a.Production && s.FilesApprover || len(need) > 0, nil
}

// waitingFiles are the Servers an assignment has files for that nobody
// approved yet.
func (m *Module) waitingFiles(ctx context.Context, s Settings, all map[string]Tree, a FileAssignment) (approved, waiting []string, err error) {
	now, err := m.joined(ctx, a.TargetKind, a.TargetRef)
	if err != nil {
		return nil, nil, err
	}
	approved, waiting, err = m.split(ctx, "files", a.ID, now)
	if err != nil || len(waiting) == 0 {
		return approved, waiting, err
	}
	guarded, _, err := m.guarded(ctx, s, all, a)
	if err != nil || guarded {
		return approved, waiting, err
	}
	return now, nil, nil
}

// tendTargets forgets what left a host group or project, so that it waits
// again when it comes back, and what belongs to an ended grant.
func (m *Module) tendTargets(ctx context.Context) error {
	ctx = tenant.AsPlatform(ctx)
	if _, err := m.DB.Exec(ctx, `DELETE FROM secret_targets t WHERE t.kind='grant' AND NOT EXISTS(SELECT 1 FROM secret_access_grants g WHERE g.id=t.ref AND g.state='active')
 OR t.kind='files' AND NOT EXISTS(SELECT 1 FROM config_assignments a WHERE a.id=t.ref AND a.ended_at IS NULL)`); err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT 'grant',id::text,applies_kind,applies_ref FROM secret_access_grants WHERE state='active' AND applies_kind IN ('host_group','project')
 UNION ALL SELECT 'files',id::text,target_kind,target_ref FROM config_assignments WHERE ended_at IS NULL`)
	if err != nil {
		return err
	}
	type row struct{ kind, ref, applies, to string }
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x row, err error) {
		return x, r.Scan(&x.kind, &x.ref, &x.applies, &x.to)
	})
	if err != nil {
		return err
	}
	for _, x := range list {
		now, err := m.joined(ctx, x.applies, x.to)
		if err != nil {
			return err
		}
		if now == nil {
			now = []string{}
		}
		if _, err = m.DB.Exec(ctx, `DELETE FROM secret_targets WHERE kind=$1 AND ref=$2::uuid AND NOT target=ANY($3)`, x.kind, x.ref, now); err != nil {
			return err
		}
	}
	return nil
}

// TargetsInput approves what joined an assignment (files) or a grant.
type TargetsInput struct {
	Kind    string   `json:"kind"`
	ID      string   `json:"id"`
	Targets []string `json:"targets"`
	Reason  string   `json:"reason"`
}

type targetsAsk struct {
	Kind    string   `json:"k"`
	Ref     string   `json:"r"`
	Targets []string `json:"t"`
}

// targetsOf finds what is approved for: words for people, the audit
// resource, what waits, and whether a second administrator has to agree.
func (m *Module) targetsOf(ctx context.Context, kind, id string) (what, resource string, waiting []string, second bool, servers []string, err error) {
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return "", "", nil, false, nil, err
	}
	switch kind {
	case "files":
		all, err := m.trees(ctx)
		if err != nil {
			return "", "", nil, false, nil, err
		}
		list, err := m.assignments(ctx, all, `id::text=$1 AND ended_at IS NULL`, id)
		if err != nil || len(list) == 0 {
			return "", "", nil, false, nil, or2(err, pgx.ErrNoRows)
		}
		a := list[0]
		if _, waiting, err = m.waitingFiles(ctx, s, all, a); err != nil {
			return "", "", nil, false, nil, err
		}
		_, second, err = m.guarded(ctx, s, all, a)
		return "the folder " + a.Folder, "config-assignment/" + a.Folder, waiting, second, frozenServers(a.Production, waiting), err
	case "grant":
		list, err := m.accesses(ctx, `g.id::text=$2`, id)
		if err != nil || len(list) == 0 || list[0].State != "active" {
			return "", "", nil, false, nil, or2(err, pgx.ErrNoRows)
		}
		a := list[0]
		x, err := scanSecret(ctx, m.DB.QueryRow(ctx, `SELECT `+secretColumns+` FROM secret_inventory s WHERE s.id::text=$1`, a.SecretID), s, m.now())
		for _, t := range a.Pending {
			waiting = append(waiting, t.Target)
		}
		return "the access of " + a.PrincipalName + " to the secret " + a.SecretName, x.Source + "/" + x.Name, waiting, s.needsSecond(x), nil, err
	}
	return "", "", nil, false, nil, pgx.ErrNoRows
}

func or2(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// frozenServers are the ones the Change Calendar is asked about: those of
// production files.
func frozenServers(production bool, targets []string) (out []string) {
	if production {
		for _, t := range targets {
			out = append(out, strings.TrimPrefix(t, "server:"))
		}
	}
	return out
}

// approveTargets lets what joined later have the files or count for the
// grant. It needs what a production release needs.
func (m *Module) approveTargets(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in TargetsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	what, _, waiting, second, _, err := m.targetsOf(ctx, in.Kind, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "This assignment or access has ended")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not check what waits")
		return
	}
	slices.Sort(in.Targets)
	in.Targets = slices.Compact(in.Targets)
	if len(in.Targets) == 0 || slices.ContainsFunc(in.Targets, func(t string) bool { return !slices.Contains(waiting, t) }) {
		platform.Error(w, 409, "What waits has changed. Reload and look again.")
		return
	}
	ask := targetsAsk{in.Kind, in.ID, in.Targets}
	if second {
		raw, _ := json.Marshal(ask)
		_, err = m.askAdmin(ctx, r, targetsKind, reason, string(raw), "Approve new Servers for "+what, "These joined later and are then included: "+targetNames(m.targetNamed(ctx, in.Targets))+".", "secret.target")
		switch {
		case errors.Is(err, errPending) || errors.Is(err, errNobody):
			platform.Error(w, 409, err.Error())
		case err != nil:
			platform.Error(w, 500, "Could not ask for approval")
		default:
			platform.JSON(w, 202, StoreResult{State: "waiting"})
		}
		return
	}
	if err = m.targetsNow(ctx, ask, u, reason, ""); err != nil {
		platform.Error(w, 409, clipped(err.Error(), 300))
		return
	}
	platform.JSON(w, 200, StoreResult{State: "done"})
}

func (m *Module) targetsNow(ctx context.Context, t targetsAsk, u platform.User, reason, approver string) error {
	what, resource, waiting, _, servers, err := m.targetsOf(ctx, t.Kind, t.Ref)
	if err != nil {
		return errReleased
	}
	// What left meanwhile is not approved for a later return.
	now := slices.DeleteFunc(slices.Clone(t.Targets), func(x string) bool { return !slices.Contains(waiting, x) })
	if len(now) == 0 {
		return errReleased
	}
	names := targetNames(m.targetNamed(ctx, now))
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if m.Frozen != nil && len(servers) > 0 {
			record, err := m.Frozen(ctx, tx, Change{Resource: resource, Label: "Deliver " + what + " to " + names, Servers: frozenServers(true, now), Actor: u})
			if err != nil {
				return err
			}
			if record != nil {
				if err = record(""); err != nil {
					return err
				}
			}
		}
		if err := recordTargets(ctx, tx, t.Kind, t.Ref, now, u.ID, approver); err != nil {
			return err
		}
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, Action: "secret.target.approve", Resource: resource, Outcome: "success", Category: "change",
			Details: map[string]any{"kind": t.Kind, "ref": t.Ref, "targets": now, "names": names, "reason": reason, "approver": approver}})
	})
	if err == nil && t.Kind == "files" {
		m.wakeFiles()
	}
	return err
}

// targetsAnswered approves them once another administrator agreed.
func (m *Module) targetsAnswered(ctx context.Context, a approvals.Approval, userID, reason, target string) {
	_, _ = m.DB.Exec(ctx, `UPDATE secret_admin_requests SET state='done' WHERE id::text=$1`, a.RunID)
	var t targetsAsk
	u, err := m.activeAdmin(ctx, userID)
	if err != nil || json.Unmarshal([]byte(target), &t) != nil {
		return
	}
	if err = m.targetsNow(ctx, t, u, reason, a.Responder); err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, Action: "secret.target.approve", Resource: t.Kind + "/" + t.Ref, Outcome: "failure", Category: "change",
			Details: map[string]any{"reason": reason, "approver": a.Responder, "error": clipped(err.Error(), 300)}})
	}
}
