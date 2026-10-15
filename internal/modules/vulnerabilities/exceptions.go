package vulnerabilities

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// Snapshot is what an exception was approved for. When a covered finding
// no longer matches it (another installed or fixed version, a higher
// severity, or newly known exploitation) the exception stops applying and
// is flagged for review.
type Snapshot struct {
	Severity  string   `json:"severity"`
	KEV       bool     `json:"kev"`
	Installed []string `json:"installed"`
	Fixed     []string `json:"fixed"`
	Findings  int      `json:"findings"`
}

// Exception is a risk acceptance (accept), a suppression (suppress, such as
// a false positive), a compensating mitigation (mitigate: the finding stays
// unfixed, with its mitigation and residual risk) or a gate exception (gate)
// letting deployments of an image or to a server through the gate.
type Exception struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"`
	Advisory      string     `json:"advisory"`
	Package       string     `json:"package"`
	Scope         string     `json:"scope"`
	ScopeID       string     `json:"scopeId"`
	ScopeName     string     `json:"scopeName"`
	Justification string     `json:"justification"`
	Requester     string     `json:"requester"`
	RequestedAt   time.Time  `json:"requestedAt"`
	Status        string     `json:"status"`
	DecidedBy     string     `json:"decidedBy"`
	DecidedAt     *time.Time `json:"decidedAt"`
	DecisionNote  string     `json:"decisionNote"`
	ExpiresAt     time.Time  `json:"expiresAt"`
	Snapshot      Snapshot   `json:"snapshot"`
	Review        string     `json:"review"`
	Findings      int        `json:"findings"`
	Mitigation    string     `json:"mitigation"`
	ResidualRisk  string     `json:"residualRisk"`
	// Containment restricts ingress while the mitigation lasts;
	// RestoreWhen is expiry (when it ends or is revoked) or fixed (as soon
	// as rescans resolve its findings).
	Containment json.RawMessage `json:"containment,omitempty"`
	RestoreWhen string          `json:"restoreWhen"`
}

// Containment restricts ingress to a workload while a mitigation lasts,
// restoring the previous policy afterwards.
type Containment interface {
	Validate(ctx context.Context, spec json.RawMessage) error
	Apply(ctx context.Context, exceptionID string, spec json.RawMessage, until time.Time) error
	Release(ctx context.Context, exceptionID, reason string) error
}

// ExceptionRequest asks for an exception. Accept and suppress need an
// advisory; package narrows them, and scope is all, environment or
// artifact (with scopeId). Gate exceptions are scoped to an environment or
// an artifact.
type ExceptionRequest struct {
	Kind          string    `json:"kind"`
	Advisory      string    `json:"advisory"`
	Package       string    `json:"package"`
	Scope         string    `json:"scope"`
	ScopeID       string    `json:"scopeId"`
	Justification string    `json:"justification"`
	ExpiresAt     time.Time `json:"expiresAt"`
	// Mitigation (disable-feature, restrict-network, configuration or
	// other) and ResidualRisk (low, medium or high) are for kind mitigate.
	Mitigation   string `json:"mitigation"`
	ResidualRisk string `json:"residualRisk"`
	// Containment, for a restrict-network mitigation, restricts access
	// through a plugin (such as Pangolin) when approved: {plugin,
	// connection, values}. RestoreWhen is expiry (default) or fixed.
	Containment json.RawMessage `json:"containment,omitempty"`
	RestoreWhen string          `json:"restoreWhen"`
}

// Decision approves or rejects a pending exception.
type Decision struct {
	Approve bool   `json:"approve"`
	Note    string `json:"note"`
}

const exceptionColumns = `x.id::text,x.kind,x.advisory,x.package,x.scope,x.scope_id,COALESCE(e.name,a.name,''),x.justification,x.requester,x.requested_at,x.status,x.decided_by,x.decided_at,
 x.decision_note,x.expires_at,x.snapshot,x.review,(SELECT count(*) FROM vuln_findings f WHERE f.exception_id=x.id AND f.resolved_at IS NULL),x.mitigation,x.residual_risk,x.containment,x.restore_when
 FROM vuln_exceptions x LEFT JOIN environments e ON x.scope='environment' AND e.id::text=x.scope_id LEFT JOIN vuln_artifacts a ON x.scope='artifact' AND a.id::text=x.scope_id`

func scanException(row pgx.Row) (Exception, error) {
	var x Exception
	var snapshot []byte
	err := row.Scan(&x.ID, &x.Kind, &x.Advisory, &x.Package, &x.Scope, &x.ScopeID, &x.ScopeName, &x.Justification, &x.Requester, &x.RequestedAt, &x.Status, &x.DecidedBy, &x.DecidedAt,
		&x.DecisionNote, &x.ExpiresAt, &snapshot, &x.Review, &x.Findings, &x.Mitigation, &x.ResidualRisk, &x.Containment, &x.RestoreWhen)
	_ = json.Unmarshal(snapshot, &x.Snapshot)
	return x, err
}

func (m *Module) exceptions(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+exceptionColumns+` WHERE $1 OR x.scope='all' OR (x.scope='environment' AND x.scope_id=ANY($2))
 OR (x.scope='artifact' AND EXISTS(SELECT 1 FROM vuln_links sl WHERE sl.artifact_id::text=x.scope_id AND sl.environment_id::text=ANY($2)))
 ORDER BY CASE x.status WHEN 'pending' THEN 0 WHEN 'approved' THEN 1 ELSE 2 END,x.requested_at DESC LIMIT 500`, sc.all, sc.envs)
	if err != nil {
		platform.Error(w, 500, "Could not load exceptions")
		return
	}
	defer rows.Close()
	out := []Exception{}
	for rows.Next() {
		x, err := scanException(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load exceptions")
			return
		}
		out = append(out, x)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) requestException(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	var in ExceptionRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Advisory, in.Package, in.Justification = strings.TrimSpace(in.Advisory), strings.TrimSpace(in.Package), strings.TrimSpace(in.Justification)
	if in.Justification == "" || len(in.Justification) > 2000 {
		platform.Error(w, 400, "Justify the exception in up to 2000 characters")
		return
	}
	now := m.now()
	if !in.ExpiresAt.After(now.Add(time.Hour)) || in.ExpiresAt.After(now.AddDate(1, 0, 1)) {
		platform.Error(w, 400, "Exceptions expire between an hour and a year from now")
		return
	}
	mitigation := strings.TrimSpace(in.Mitigation)
	in.ResidualRisk = strings.TrimSpace(in.ResidualRisk)
	switch in.Kind {
	case "accept", "suppress", "mitigate":
		if in.Advisory == "" || len(in.Advisory) > 128 || len(in.Package) > 256 {
			platform.Error(w, 400, "Name the advisory, and optionally the package, the exception is for")
			return
		}
		if in.Scope != "all" && in.Scope != "environment" && in.Scope != "artifact" {
			platform.Error(w, 400, "Scope it to all, a server (environment) or an SBOM (artifact)")
			return
		}
	case "gate":
		if in.Scope != "environment" && in.Scope != "artifact" {
			platform.Error(w, 400, "Gate exceptions are for a server (environment) or an image (artifact)")
			return
		}
		in.Advisory, in.Package = "", ""
	default:
		platform.Error(w, 400, "kind is accept, suppress, mitigate or gate")
		return
	}
	if in.Kind == "mitigate" {
		if !slices.Contains(Mitigations, mitigation) || !slices.Contains([]string{"low", "medium", "high"}, in.ResidualRisk) {
			platform.Error(w, 400, "A mitigation needs its kind (disable-feature, restrict-network, configuration or other) and the residual risk (low, medium or high); describe it in the justification")
			return
		}
		in.Mitigation = mitigation
	} else {
		in.ResidualRisk = ""
	}
	if in.RestoreWhen == "" {
		in.RestoreWhen = "expiry"
	}
	var containment any
	if len(in.Containment) > 0 && string(in.Containment) != "null" {
		switch {
		case in.Kind != "mitigate" || in.Mitigation != "restrict-network":
			platform.Error(w, 400, "Only restrict-network mitigations restrict access")
			return
		case m.Containment == nil:
			platform.Error(w, 503, "Restricting access needs a plugin that can, such as Pangolin")
			return
		case in.RestoreWhen != "expiry" && in.RestoreWhen != "fixed":
			platform.Error(w, 400, "Restore access when the mitigation ends (expiry) or when rescans resolve its findings (fixed)")
			return
		}
		if err := m.Containment.Validate(r.Context(), in.Containment); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		containment = in.Containment
	}
	if in.Scope == "all" {
		in.ScopeID = ""
	} else {
		table := "environments"
		if in.Scope == "artifact" {
			table = "vuln_artifacts"
		}
		var ok bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM `+table+` WHERE id::text=$1)`, in.ScopeID).Scan(&ok) != nil || !ok {
			platform.Error(w, 400, "Choose an existing server or SBOM for the scope")
			return
		}
	}
	u := platform.CurrentUser(r)
	id := platform.ID()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO vuln_exceptions(id,kind,advisory,package,scope,scope_id,justification,requested_by,requester,expires_at,mitigation,residual_risk,containment,restore_when) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		id, in.Kind, in.Advisory, in.Package, in.Scope, in.ScopeID, in.Justification, u.ID, u.Username, in.ExpiresAt, in.Mitigation, in.ResidualRisk, containment, in.RestoreWhen); err != nil {
		platform.Error(w, 500, "Could not save the exception")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.exception.request", id, "success")
	platform.JSON(w, 200, map[string]string{"id": id})
}

// releaseContainments restores ingress whose mitigation ended: expired,
// revoked or rejected, or approved to last until fixed and now with no
// unresolved findings. Releasing is idempotent.
func (m *Module) releaseContainments(ctx context.Context, out io.Writer) {
	if m.Containment == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT x.id::text,x.status,x.restore_when,(SELECT count(*) FROM vuln_findings f WHERE f.exception_id=x.id AND f.resolved_at IS NULL)
 FROM vuln_exceptions x WHERE x.containment IS NOT NULL`)
	if err != nil {
		return
	}
	type ending struct{ id, reason string }
	ends := []ending{}
	for rows.Next() {
		var id, status, when string
		var open int
		if rows.Scan(&id, &status, &when, &open) != nil {
			continue
		}
		switch {
		case status == "expired" || status == "revoked" || status == "rejected":
			ends = append(ends, ending{id, "the mitigation was " + status})
		case status == "approved" && when == "fixed" && open == 0:
			ends = append(ends, ending{id, "rescans resolved its findings"})
		}
	}
	rows.Close()
	for _, e := range ends {
		if err := m.Containment.Release(ctx, e.id, e.reason); err != nil {
			fmt.Fprintf(out, "Could not restore access for mitigation %s: %v\n", e.id, err)
		}
	}
}

// Mitigations are the kinds of compensating mitigation.
var Mitigations = []string{"disable-feature", "restrict-network", "configuration", "other"}

// matches reports whether an exception's scope and advisory cover a finding.
func (x Exception) matches(f openFinding) bool {
	if x.Advisory != f.advisory && !slices.Contains(f.aliases, x.Advisory) {
		return false
	}
	if x.Package != "" && x.Package != f.pkg {
		return false
	}
	switch x.Scope {
	case "environment":
		return slices.Contains(f.environments, x.ScopeID)
	case "artifact":
		return f.artifact == x.ScopeID
	}
	return true
}

// drift explains how a finding differs from what was approved, or "".
func (x Exception) drift(f openFinding) string {
	s := x.Snapshot
	switch {
	case !slices.Contains(s.Installed, f.installed):
		return fmt.Sprintf("%s %s is a version the exception was not approved for", f.pkg, f.installed)
	case rankOf(f.severity) > rankOf(s.Severity):
		return fmt.Sprintf("severity rose from %s to %s", strings.ToLower(s.Severity), strings.ToLower(f.severity))
	case f.kev && !s.KEV:
		return "it is now known to be exploited"
	case !slices.Contains(s.Fixed, f.fixed):
		return fmt.Sprintf("the advisory now gives fixed version %q", f.fixed)
	}
	return ""
}

func rankOf(severity string) int {
	i := slices.Index(vulnscan.Severities, severity)
	if i < 0 || severity == "UNKNOWN" {
		return 0
	}
	return len(vulnscan.Severities) - i
}

type openFinding struct {
	id, artifact, advisory, pkg, installed, fixed, severity, workflow, exception string
	aliases, environments                                                        []string
	kev                                                                          bool
}

func (m *Module) openFindings(ctx context.Context, q pgx.Tx) ([]openFinding, error) {
	rows, err := q.Query(ctx, `SELECT f.id::text,f.artifact_id::text,f.advisory,f.aliases,f.package,f.installed,f.fixed,f.severity,f.kev,f.workflow,COALESCE(f.exception_id::text,''),
 COALESCE((SELECT array_agg(DISTINCT l.environment_id::text) FROM vuln_links l WHERE l.artifact_id=f.artifact_id),'{}')
 FROM vuln_findings f WHERE f.resolved_at IS NULL ORDER BY f.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []openFinding{}
	for rows.Next() {
		var f openFinding
		if err = rows.Scan(&f.id, &f.artifact, &f.advisory, &f.aliases, &f.pkg, &f.installed, &f.fixed, &f.severity, &f.kev, &f.workflow, &f.exception, &f.environments); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// applyExceptions expires exceptions, then links each unresolved finding to
// the approved acceptance or suppression that covers it, records changes
// in the findings' history, and flags exceptions whose findings drifted.
func (m *Module) applyExceptions(ctx context.Context, out io.Writer) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.vulnerabilities.exceptions'))`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE vuln_exceptions SET status='expired' WHERE status='approved' AND expires_at<=$1`, m.now()); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT `+exceptionColumns+` WHERE x.status='approved' AND x.kind IN ('accept','suppress','mitigate') ORDER BY x.decided_at`)
	if err != nil {
		return err
	}
	active := []Exception{}
	for rows.Next() {
		x, err := scanException(rows)
		if err != nil {
			rows.Close()
			return err
		}
		active = append(active, x)
	}
	rows.Close()
	findings, err := m.openFindings(ctx, tx)
	if err != nil {
		return err
	}
	reviews := map[string][]string{}
	event := func(id, kind, detail string) error {
		_, err := tx.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail) VALUES($1,$2,$3)`, id, kind, detail)
		return err
	}
	changed := 0
	for _, f := range findings {
		cover, reason := "", ""
		var by Exception
		for _, x := range active {
			if !x.matches(f) {
				continue
			}
			if d := x.drift(f); d != "" {
				reviews[x.ID] = append(reviews[x.ID], d)
				if f.exception == x.ID {
					reason = d
				}
				continue
			}
			cover, by = x.ID, x
			break
		}
		if cover == f.exception {
			continue
		}
		changed++
		workflow := f.workflow
		if cover != "" {
			switch by.Kind {
			case "accept":
				workflow = "accepted"
			case "mitigate":
				workflow = "mitigated"
			}
			label := map[string]string{"accept": "Risk accepted", "suppress": "Suppressed", "mitigate": "Mitigated (" + by.Mitigation + ", residual risk " + by.ResidualRisk + "), not fixed,"}[by.Kind]
			if err = event(f.id, "excepted", fmt.Sprintf("%s by %s until %s: %s", label, by.DecidedBy, by.ExpiresAt.Format("2006-01-02"), by.Justification)); err != nil {
				return err
			}
		} else {
			if workflow == "accepted" || workflow == "mitigated" {
				workflow = "investigating"
			}
			if reason == "" {
				reason = "the exception expired or was revoked"
			}
			if err = event(f.id, "reevaluated", "No longer covered by its exception: "+reason); err != nil {
				return err
			}
		}
		var exception any
		if cover != "" {
			exception = cover
		}
		if _, err = tx.Exec(ctx, `UPDATE vuln_findings SET exception_id=$2,workflow=$3 WHERE id=$1`, f.id, exception, workflow); err != nil {
			return err
		}
	}
	for _, x := range active {
		review := strings.Join(unique(reviews[x.ID]), "; ")
		if review != x.Review {
			if _, err = tx.Exec(ctx, `UPDATE vuln_exceptions SET review=$2 WHERE id=$1`, x.ID, review); err != nil {
				return err
			}
		}
	}
	if changed > 0 {
		fmt.Fprintf(out, "Exceptions: %d findings changed coverage.\n", changed)
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	m.releaseContainments(ctx, out)
	return nil
}

func unique(in []string) []string {
	out := []string{}
	for _, s := range in {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// snapshot records the findings an exception is approved for.
func (m *Module) snapshot(ctx context.Context, tx pgx.Tx, x Exception) (Snapshot, error) {
	s := Snapshot{Severity: "UNKNOWN", Installed: []string{}, Fixed: []string{}}
	findings, err := m.openFindings(ctx, tx)
	if err != nil {
		return s, err
	}
	for _, f := range findings {
		if !x.matches(f) {
			continue
		}
		s.Findings++
		if !slices.Contains(s.Installed, f.installed) {
			s.Installed = append(s.Installed, f.installed)
		}
		if !slices.Contains(s.Fixed, f.fixed) {
			s.Fixed = append(s.Fixed, f.fixed)
		}
		if rankOf(f.severity) > rankOf(s.Severity) {
			s.Severity = f.severity
		}
		s.KEV = s.KEV || f.kev
	}
	sort.Strings(s.Installed)
	sort.Strings(s.Fixed)
	return s, nil
}

func (m *Module) decideException(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Decision
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Note) > 2000 {
		platform.Error(w, 400, "Notes are limited to 2000 characters")
		return
	}
	ctx := r.Context()
	g, err := m.governance(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the policy")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Exception storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	x, err := scanException(tx.QueryRow(ctx, `SELECT `+exceptionColumns+` WHERE x.id::text=$1 FOR UPDATE OF x`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Exception not found")
		return
	}
	if x.Status != "pending" {
		platform.Error(w, 409, "This exception was already decided")
		return
	}
	u := platform.CurrentUser(r)
	if in.Approve && g.SecondApprover && x.Requester == u.Username {
		platform.Error(w, 403, "Another administrator must approve an exception you asked for")
		return
	}
	status := "rejected"
	snapshot := Snapshot{Installed: []string{}, Fixed: []string{}}
	if in.Approve {
		status = "approved"
		if x.Kind != "gate" {
			if snapshot, err = m.snapshot(ctx, tx, x); err != nil {
				platform.Error(w, 500, "Could not read the findings")
				return
			}
			if snapshot.Findings == 0 {
				platform.Error(w, 400, "No unresolved finding matches this exception, so there is nothing to approve")
				return
			}
		}
	}
	// The restriction is in place before anything is recorded as mitigated.
	if in.Approve && len(x.Containment) > 0 {
		if m.Containment == nil {
			platform.Error(w, 503, "Restricting access needs a plugin that can, such as Pangolin")
			return
		}
		if err = m.Containment.Apply(ctx, x.ID, x.Containment, x.ExpiresAt); err != nil {
			platform.Error(w, 502, "Could not restrict access, so the mitigation stays pending: "+err.Error())
			return
		}
	}
	raw, _ := json.Marshal(snapshot)
	if _, err = tx.Exec(ctx, `UPDATE vuln_exceptions SET status=$2,decided_by=$3,decided_at=now(),decision_note=$4,snapshot=$5 WHERE id::text=$1`, x.ID, status, u.Username, in.Note, raw); err == nil {
		err = tx.Commit(ctx)
	}
	if err == nil {
		err = m.applyExceptions(ctx, io.Discard)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the decision")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.exception."+status, x.ID, "success")
	platform.JSON(w, 200, map[string]string{"status": status})
}

// revokeException ends an approved exception, or withdraws a pending one
// (also by the person who asked for it).
func (m *Module) revokeException(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	u := platform.CurrentUser(r)
	tag, err := m.DB.Exec(r.Context(), `UPDATE vuln_exceptions SET status='revoked',decided_by=CASE WHEN status='pending' THEN $2 ELSE decided_by END
 WHERE id::text=$1 AND (status='approved' OR status='pending') AND ($3 OR (status='pending' AND requester=$2))`, r.PathValue("id"), u.Username, u.Role == "admin")
	if err != nil {
		platform.Error(w, 500, "Could not revoke the exception")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Only administrators revoke exceptions; you can withdraw your own pending requests")
		return
	}
	if err = m.applyExceptions(r.Context(), io.Discard); err != nil {
		platform.Error(w, 500, "Revoked, but findings could not be updated")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.exception.revoke", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// gateExceptions returns the approved, unexpired gate exceptions for a
// server or image.
func (m *Module) gateExceptions(ctx context.Context, environment, artifact string) ([]Exception, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+exceptionColumns+` WHERE x.kind='gate' AND x.status='approved' AND x.expires_at>$3
 AND ((x.scope='environment' AND x.scope_id=$1) OR (x.scope='artifact' AND x.scope_id=$2))`, environment, artifact, m.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Exception{}
	for rows.Next() {
		x, err := scanException(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
