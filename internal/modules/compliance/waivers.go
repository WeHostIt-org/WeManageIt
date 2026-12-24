package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// WaiverScope says what a waiver covers: findings (as check, asset and
// key), checks or policies on selected assets, or changes at admission.
type WaiverScope struct {
	Items     []WaiverItem    `json:"items,omitempty"`
	Checks    []string        `json:"checks,omitempty"`
	Selector  Selector        `json:"selector"`
	Keys      []string        `json:"keys,omitempty"`
	Admission *AdmissionScope `json:"admission,omitempty"`
}

// WaiverItem is one finding a waiver covers.
type WaiverItem struct {
	Check string `json:"checkId"`
	Asset string `json:"asset"`
	Key   string `json:"key,omitempty"`
}

// AdmissionScope lets matching changes through enforce and approve
// policies.
type AdmissionScope struct {
	Policies     []string `json:"policies"`
	Environments []string `json:"environments,omitempty"`
	Subjects     []string `json:"subjects,omitempty"`
	Digest       string   `json:"digest,omitempty"`
}

// Waiver is accepted risk with an owner and an expiry date.
type Waiver struct {
	ID          string      `json:"id"`
	Scope       WaiverScope `json:"scope"`
	Reason      string      `json:"reason"`
	Kind        string      `json:"kind"`
	Severity    string      `json:"severity"`
	Owner       string      `json:"ownerId"`
	OwnerName   string      `json:"ownerName"`
	OwnerActive bool        `json:"ownerActive"`
	ExpiresAt   time.Time   `json:"expiresAt"`
	Status      string      `json:"status"`
	Approval    string      `json:"approvalId,omitempty"`
	Admission   string      `json:"admissionId,omitempty"`
	Renews      string      `json:"renews,omitempty"`
	Workspace   string      `json:"workspaceId,omitempty"`
	CreatedBy   string      `json:"createdBy"`
	CreatedAt   time.Time   `json:"createdAt"`
	DecidedBy   string      `json:"decidedBy,omitempty"`
	DecidedAt   *time.Time  `json:"decidedAt,omitempty"`
	Covered     int         `json:"covered"`
	Source      string      `json:"source"`
}

// WaiverInput requests a waiver.
type WaiverInput struct {
	Findings  []string    `json:"findings,omitempty"`
	Scope     WaiverScope `json:"scope"`
	Reason    string      `json:"reason"`
	Kind      string      `json:"kind"`
	Owner     string      `json:"ownerId"`
	ExpiresAt time.Time   `json:"expiresAt"`
	Workspace string      `json:"workspaceId,omitempty"`
}

// WaiverDecision approves or rejects a pending waiver.
type WaiverDecision struct {
	Approve bool   `json:"approve"`
	Note    string `json:"note"`
}

const waiverColumns = `w.id::text,w.scope,w.reason,w.kind,w.severity,w.owner_id::text,COALESCE(u.username,''),COALESCE(u.status='active',false),w.expires_at,
 CASE WHEN w.status='active' AND w.expires_at<now() THEN 'expired' ELSE w.status END,COALESCE(w.approval_id::text,''),COALESCE(w.admission_id::text,''),
 COALESCE(w.renews::text,''),COALESCE(w.workspace_id::text,''),w.created_by,w.created_at,w.decided_by,w.decided_at,
 (SELECT count(*) FROM compliance_findings f WHERE f.waiver_id=w.id)`

func scanWaiver(row pgx.Row) (Waiver, error) {
	var w Waiver
	var scope []byte
	err := row.Scan(&w.ID, &scope, &w.Reason, &w.Kind, &w.Severity, &w.Owner, &w.OwnerName, &w.OwnerActive, &w.ExpiresAt, &w.Status, &w.Approval, &w.Admission,
		&w.Renews, &w.Workspace, &w.CreatedBy, &w.CreatedAt, &w.DecidedBy, &w.DecidedAt, &w.Covered)
	if err == nil {
		_ = json.Unmarshal(scope, &w.Scope)
		w.Source = "compliance"
	}
	return w, err
}

// waiverSet is the active waivers, for matching many results at once.
type waiverSet []Waiver

func (m *Module) activeWaivers(ctx context.Context) (waiverSet, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+waiverColumns+` FROM compliance_waivers w LEFT JOIN users u ON u.id=w.owner_id WHERE w.status='active' AND w.expires_at>now()`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := waiverSet{}
	for rows.Next() {
		w, err := scanWaiver(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// covers reports whether a waiver covers a finding.
func (w Waiver) covers(check string, a AssetInfo, key string) bool {
	if w.Kind == "admission" && w.Scope.Admission != nil {
		return false
	}
	for _, it := range w.Scope.Items {
		if it.Check == check && it.Asset == a.Key && it.Key == key {
			return true
		}
	}
	if len(w.Scope.Checks) == 0 || !slices.Contains(w.Scope.Checks, check) {
		return false
	}
	if !w.Scope.Selector.matches(a) {
		return false
	}
	if len(w.Scope.Keys) > 0 {
		for _, pattern := range w.Scope.Keys {
			if prefix, ok := strings.CutSuffix(pattern, "*"); ok && strings.HasPrefix(key, prefix) || pattern == key {
				return true
			}
		}
		return false
	}
	return true
}

// match returns the waiver that covers a finding, or "".
func (s waiverSet) match(check string, a AssetInfo, key, severity string) string {
	for _, w := range s {
		if w.covers(check, a, key) {
			return w.ID
		}
	}
	return ""
}

func (m *Module) waivers(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	state := r.URL.Query().Get("status")
	rows, err := m.DB.Query(ctx, `SELECT `+waiverColumns+` FROM compliance_waivers w LEFT JOIN users u ON u.id=w.owner_id ORDER BY w.expires_at`)
	if err != nil {
		platform.Error(w, 500, "Could not load waivers")
		return
	}
	defer rows.Close()
	reach := reachOf(r)
	out := []Waiver{}
	for rows.Next() {
		wv, err := scanWaiver(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load waivers")
			return
		}
		if state != "" && wv.Status != state {
			continue
		}
		if !waiverVisible(reach, wv) {
			continue
		}
		out = append(out, wv)
	}
	rows.Close()
	// Vulnerability exceptions are accepted risk too; they are listed here
	// read-only so auditors see all of it in one place.
	vrows, err := m.DB.Query(ctx, `SELECT id::text,kind,justification,status,expires_at,requester,requested_at FROM vuln_exceptions WHERE status IN ('approved','pending')`)
	if err == nil {
		for vrows.Next() {
			var v Waiver
			var kind string
			if vrows.Scan(&v.ID, &kind, &v.Reason, &v.Status, &v.ExpiresAt, &v.CreatedBy, &v.CreatedAt) == nil {
				v.Kind, v.Source, v.Severity = kind, "vulnerabilities", "info"
				if v.Status == "approved" {
					v.Status = "active"
				}
				if state == "" || state == v.Status {
					out = append(out, v)
				}
			}
		}
		vrows.Close()
	}
	platform.JSON(w, 200, out)
}

// waiverVisible: a waiver is visible when every asset it names is.
func waiverVisible(reach platform.Reach, w Waiver) bool {
	if platform.Everything(reach) {
		return true
	}
	for _, it := range w.Scope.Items {
		if !visible(reach, it.Asset, "") {
			return false
		}
	}
	for _, a := range w.Scope.Selector.Assets {
		if !visible(reach, a, "") {
			return false
		}
	}
	for _, e := range w.Scope.Selector.Environments {
		if !reach("server", e) {
			return false
		}
	}
	if a := w.Scope.Admission; a != nil {
		// What it names may be on a server the person may not open.
		if len(a.Environments) == 0 && len(a.Subjects) > 0 {
			return false
		}
		for _, e := range a.Environments {
			if !reach("server", e) {
				return false
			}
		}
	}
	return true
}

// validateWaiver checks a request and works out the severity it covers.
func (m *Module) validateWaiver(ctx context.Context, in *WaiverInput, s Settings, reach platform.Reach) (string, error) {
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 4000 {
		return "", errors.New("A waiver needs a reason of up to 4000 characters")
	}
	if !slices.Contains([]string{"accept", "compensating", "false-positive", "admission"}, in.Kind) {
		return "", errors.New("The kind is accept, compensating, false-positive or admission")
	}
	if in.Owner == "" {
		return "", errors.New("A waiver needs an owner")
	}
	var active bool
	if m.DB.QueryRow(ctx, `SELECT status='active' FROM users WHERE id::text=$1`, in.Owner).Scan(&active) != nil || !active {
		return "", errors.New("The owner must be an active user")
	}
	if in.ExpiresAt.IsZero() {
		return "", errors.New("A waiver needs an expiry date; there are no permanent waivers")
	}
	// Findings become explicit items, with the highest severity among them.
	severity := "info"
	raise := func(sev string) {
		if severityRank[sev] > severityRank[severity] {
			severity = sev
		}
	}
	for _, id := range in.Findings {
		f, err := m.loadFinding(ctx, id)
		if err != nil || !visible(reach, f.Asset, f.Environment) {
			return "", errors.New("A finding was not found")
		}
		in.Scope.Items = append(in.Scope.Items, WaiverItem{Check: f.Check, Asset: f.Asset, Key: f.Key})
		raise(f.Severity)
	}
	for _, it := range in.Scope.Items {
		if !validKey(it.Asset) || it.Check == "" {
			return "", errors.New("Each waived finding names a check and an asset")
		}
		if !visible(reach, it.Asset, "") {
			return "", errors.New("A finding was not found")
		}
	}
	for _, c := range in.Scope.Checks {
		var sev string
		if m.DB.QueryRow(ctx, `SELECT severity FROM compliance_checks WHERE id=$1`, c).Scan(&sev) == nil {
			raise(sev)
		} else if p, err := m.loadPolicy(ctx, strings.TrimPrefix(c, "policy.")); err == nil {
			raise(p.Severity)
		} else if strings.HasPrefix(c, "drift.") {
			raise("medium")
		} else {
			return "", fmt.Errorf("Unknown check %s", c)
		}
	}
	if in.Kind == "admission" {
		if in.Scope.Admission == nil || len(in.Scope.Admission.Policies) == 0 {
			return "", errors.New("An admission waiver names the policies it lets changes through")
		}
		for _, id := range in.Scope.Admission.Policies {
			if strings.HasPrefix(id, deployPrefix) {
				sev, err := m.deploySeverity(ctx, id)
				if err != nil {
					return "", err
				}
				raise(sev)
				continue
			}
			p, err := m.loadPolicy(ctx, id)
			if err != nil {
				return "", errors.New("Unknown policy")
			}
			raise(p.Severity)
		}
	} else if len(in.Scope.Items) == 0 && len(in.Scope.Checks) == 0 {
		return "", errors.New("Name the findings, or the checks and assets, the waiver covers")
	}
	if len(in.Scope.Checks) > 0 && in.Scope.Selector.empty() && reach != nil && !platform.Everything(reach) {
		return "", errors.New("Select the assets the waiver covers")
	}
	max := s.Waivers.MaxDays
	if severity == "critical" {
		max = s.Waivers.MaxCriticalDays
	}
	if in.ExpiresAt.Before(m.now()) || in.ExpiresAt.After(m.now().Add(time.Duration(max)*24*time.Hour+time.Hour)) {
		return "", fmt.Errorf("A %s waiver expires within %d days", severity, max)
	}
	return severity, nil
}

// createWaiver stores a waiver: active at once, or pending an approval.
func (m *Module) createWaiver(ctx context.Context, in WaiverInput, severity string, u platform.User, renews, admission string) (Waiver, error) {
	s, err := m.Settings(ctx)
	if err != nil {
		return Waiver{}, err
	}
	id := platform.ID()
	status := "active"
	needs := slices.Contains(s.Waivers.ApprovalFor, severity) && in.Kind != "admission"
	if needs {
		status = "pending"
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO compliance_waivers(id,scope,reason,kind,severity,owner_id,expires_at,status,renews,admission_id,workspace_id,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id, jsonb(in.Scope), in.Reason, in.Kind, severity, in.Owner, in.ExpiresAt, status, nullable(renews), nullable(admission), nullable(in.Workspace), u.Username); err != nil {
		return Waiver{}, err
	}
	if needs {
		if m.OpenApproval == nil {
			// Without Approvals an administrator decides on the Waivers tab.
			return m.loadWaiver(ctx, id)
		}
		workspace := firstNonEmpty(in.Workspace, s.Admission.ApprovalWorkspace, workspaces.DefaultID)
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspace, Kind: "compliance", RunID: id, Key: "waiver", SourceID: id, SourceName: "Waiver",
			Title: "Approve a " + severity + " compliance waiver", Description: waiverText(in, severity), RequireAuth: true, DisallowSelf: s.Waivers.DisallowSelf,
			Roles: s.Waivers.Roles, Timeout: time.Duration(s.Waivers.ApprovalTimeoutH) * time.Hour, StartedBy: u})
		if err != nil {
			return Waiver{}, err
		}
		_, _ = m.DB.Exec(ctx, `UPDATE compliance_waivers SET approval_id=$2 WHERE id=$1`, id, a.ID)
	} else if err = m.applyWaiver(ctx, id, u.Username); err != nil {
		return Waiver{}, err
	}
	if renews != "" && !needs {
		_, _ = m.DB.Exec(ctx, `UPDATE compliance_waivers SET status='revoked',decided_by=$2,decided_at=now() WHERE id::text=$1 AND status='active'`, renews, "renewed by "+u.Username)
	}
	return m.loadWaiver(ctx, id)
}

func waiverText(in WaiverInput, severity string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Kind: %s. Severity: %s. Expires: %s.\n\nReason: %s\n\nCovers:\n", in.Kind, severity, in.ExpiresAt.Format("2006-01-02"), in.Reason)
	for i, it := range in.Scope.Items {
		if i == 20 {
			fmt.Fprintf(&b, "… and %d more\n", len(in.Scope.Items)-20)
			break
		}
		fmt.Fprintf(&b, "- %s on %s %s\n", it.Check, it.Asset, it.Key)
	}
	for _, c := range in.Scope.Checks {
		fmt.Fprintf(&b, "- %s on the selected assets\n", c)
	}
	return b.String()
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func (m *Module) loadWaiver(ctx context.Context, id string) (Waiver, error) {
	return scanWaiver(m.DB.QueryRow(ctx, `SELECT `+waiverColumns+` FROM compliance_waivers w LEFT JOIN users u ON u.id=w.owner_id WHERE w.id::text=$1`, id))
}

// applyWaiver marks the open findings a waiver covers as waived.
func (m *Module) applyWaiver(ctx context.Context, id, actor string) error {
	w, err := m.loadWaiver(ctx, id)
	if err != nil || w.Status != "active" {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT `+findingColumns+` FROM compliance_findings WHERE state='open'`)
	if err != nil {
		return err
	}
	matched := []Finding{}
	for rows.Next() {
		f, err := scanFinding(rows)
		if err != nil {
			rows.Close()
			return err
		}
		matched = append(matched, f)
	}
	rows.Close()
	for _, f := range matched {
		if !w.covers(f.Check, m.describe(ctx, f.Asset), f.Key) {
			continue
		}
		if _, err = m.DB.Exec(ctx, `UPDATE compliance_findings SET state='waived',waiver_id=$2 WHERE id::text=$1 AND state='open'`, f.ID, id); err != nil {
			return err
		}
		_ = event(ctx, m.DB, f.ID, "waived", actor, map[string]any{"waiver": id, "until": w.ExpiresAt})
		m.syncAlert(ctx, f.Asset)
	}
	return nil
}

// unwaive reopens a waiver's findings.
func (m *Module) unwaive(ctx context.Context, id, actor, why string) {
	rows, err := m.DB.Query(ctx, `UPDATE compliance_findings SET state='open',waiver_id=NULL WHERE waiver_id::text=$1 AND state='waived' RETURNING id::text,asset`, id)
	if err != nil {
		return
	}
	type reopened struct{ id, asset string }
	list := []reopened{}
	for rows.Next() {
		var r reopened
		if rows.Scan(&r.id, &r.asset) == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	for _, r := range list {
		_ = event(ctx, m.DB, r.id, "unwaived", actor, map[string]any{"waiver": id, "why": why})
		m.syncAlert(ctx, r.asset)
	}
}

func (m *Module) requestWaiver(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in WaiverInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load compliance settings")
		return
	}
	u := platform.CurrentUser(r)
	if in.Owner == "" {
		in.Owner = u.ID
	}
	severity, err := m.validateWaiver(ctx, &in, s, reachOf(r))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Kind == "admission" && u.Role != "admin" {
		platform.Error(w, 403, "Admission waivers are for administrators")
		return
	}
	wv, err := m.createWaiver(ctx, in, severity, u, "", "")
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "compliance.waiver.request", wv.ID, "success")
	platform.JSON(w, 201, wv)
}

func (m *Module) renewWaiver(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	ctx := r.Context()
	old, err := m.loadWaiver(ctx, r.PathValue("id"))
	if err != nil || !waiverVisible(reachOf(r), old) {
		platform.Error(w, 404, "Waiver not found")
		return
	}
	var in WaiverInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Scope, in.Kind = old.Scope, old.Kind
	if in.Reason == "" {
		in.Reason = old.Reason
	}
	if in.Owner == "" {
		in.Owner = old.Owner
	}
	s, _ := m.Settings(ctx)
	severity, err := m.validateWaiver(ctx, &in, s, reachOf(r))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	wv, err := m.createWaiver(ctx, in, severity, platform.CurrentUser(r), old.ID, "")
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "compliance.waiver.renew", wv.ID, "success")
	platform.JSON(w, 201, wv)
}

// decideWaiver lets an administrator approve or reject a pending waiver
// directly (when Approvals is not used, or for the approval's workspace
// administrators).
func (m *Module) decideWaiver(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in WaiverDecision
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	wv, err := m.loadWaiver(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Waiver not found")
		return
	}
	if wv.Status != "pending" {
		platform.Error(w, 409, "Only pending waivers can be decided")
		return
	}
	u := platform.CurrentUser(r)
	s, _ := m.Settings(ctx)
	if s.Waivers.DisallowSelf && wv.CreatedBy == u.Username {
		platform.Error(w, 403, "You requested this waiver; someone else must approve it")
		return
	}
	if err = m.decide(ctx, wv.ID, in.Approve, u.Username); err != nil {
		platform.Error(w, 500, "Could not decide the waiver")
		return
	}
	action := "compliance.waiver.reject"
	if in.Approve {
		action = "compliance.waiver.approve"
	}
	platform.Audit(m.DB, r, action, wv.ID, "success")
	wv, _ = m.loadWaiver(ctx, wv.ID)
	platform.JSON(w, 200, wv)
}

func (m *Module) decide(ctx context.Context, id string, approve bool, actor string) error {
	status := "rejected"
	if approve {
		status = "active"
	}
	tag, err := m.DB.Exec(ctx, `UPDATE compliance_waivers SET status=$2,decided_by=$3,decided_at=now() WHERE id::text=$1 AND status='pending'`, id, status, actor)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if !approve {
		return nil
	}
	wv, err := m.loadWaiver(ctx, id)
	if err == nil && wv.Renews != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE compliance_waivers SET status='revoked',decided_by=$2,decided_at=now() WHERE id::text=$1 AND status='active'`, wv.Renews, "renewed")
	}
	return m.applyWaiver(ctx, id, actor)
}

func (m *Module) revokeWaiver(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	ctx := r.Context()
	wv, err := m.loadWaiver(ctx, r.PathValue("id"))
	if err != nil || !waiverVisible(reachOf(r), wv) {
		platform.Error(w, 404, "Waiver not found")
		return
	}
	u := platform.CurrentUser(r)
	own := wv.Owner == u.ID || wv.CreatedBy == u.Username
	if u.Role != "admin" && !(own && (wv.Status == "pending" || wv.Owner == u.ID)) {
		platform.Error(w, 403, "Administrators and the owner revoke waivers; you may withdraw your own pending requests")
		return
	}
	if wv.Status != "active" && wv.Status != "pending" {
		platform.Error(w, 409, "This waiver is "+wv.Status)
		return
	}
	if _, err = m.DB.Exec(ctx, `UPDATE compliance_waivers SET status='revoked',decided_by=$2,decided_at=now() WHERE id::text=$1`, wv.ID, u.Username); err != nil {
		platform.Error(w, 500, "Could not revoke the waiver")
		return
	}
	m.unwaive(ctx, wv.ID, u.Username, "revoked")
	platform.Audit(m.DB, r, "compliance.waiver.revoke", wv.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// expireWaivers ends waivers past their date and reminds owners of those
// about to expire; run by the background loop.
func (m *Module) expireWaivers(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `UPDATE compliance_waivers SET status='expired' WHERE status='active' AND expires_at<=now() RETURNING id::text,reason`)
	if err != nil {
		return
	}
	type expired struct{ id, reason string }
	list := []expired{}
	for rows.Next() {
		var e expired
		if rows.Scan(&e.id, &e.reason) == nil {
			list = append(list, e)
		}
	}
	rows.Close()
	for _, e := range list {
		m.unwaive(ctx, e.id, "", "expired")
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "system", Action: "compliance.waiver.expire", Resource: e.id, Outcome: "success"})
		if m.Notify != nil {
			_ = m.Notify(ctx, "compliance-waiver-expired:"+e.id, "A compliance waiver expired", "The waiver ("+e.reason+") expired; its findings are open again.")
		}
	}
	s, err := m.Settings(ctx)
	if err != nil || m.Notify == nil {
		return
	}
	for _, days := range s.Waivers.ReminderDays {
		rows, err := m.DB.Query(ctx, `SELECT w.id::text,w.reason,w.expires_at,COALESCE(u.username,'') FROM compliance_waivers w LEFT JOIN users u ON u.id=w.owner_id
 WHERE w.status='active' AND w.expires_at<=now()+make_interval(days => $1) AND (w.reminded_at IS NULL OR w.reminded_at<w.expires_at-make_interval(days => $1))`, days)
		if err != nil {
			return
		}
		type due struct {
			id, reason, owner string
			at                time.Time
		}
		list := []due{}
		for rows.Next() {
			var d due
			if rows.Scan(&d.id, &d.reason, &d.at, &d.owner) == nil {
				list = append(list, d)
			}
		}
		rows.Close()
		for _, d := range list {
			_ = m.Notify(ctx, "compliance-waiver-expiring:"+d.id, "A compliance waiver expires on "+d.at.Format("2006-01-02"), "Owner: "+d.owner+". Reason: "+d.reason+". Renew it or fix its findings.")
			_, _ = m.DB.Exec(ctx, `UPDATE compliance_waivers SET reminded_at=now() WHERE id::text=$1`, d.id)
		}
	}
}

// ApprovalResolved is told when a compliance approval is answered.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	actor := a.Responder
	approved := a.State == "approved"
	switch {
	case a.Key == "waiver":
		_ = m.decide(ctx, a.RunID, approved, actor)
	case strings.HasPrefix(a.Key, "admission"):
		m.admissionResolved(ctx, a.RunID, approved, actor)
	case strings.HasPrefix(a.Key, "plan"):
		m.planResolved(ctx, a.RunID, approved, actor)
	}
}
