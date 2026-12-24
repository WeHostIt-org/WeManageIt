package compliance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Breach is a policy a change breaks.
type Breach struct {
	Policy   string `json:"policyId"`
	Name     string `json:"name"`
	Version  int    `json:"version"`
	Mode     string `json:"mode"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	// Error is set when the policy could not be evaluated; enforce
	// policies then fail closed.
	Error string `json:"error,omitempty"`
	// Rule, Item and Fix are set for a deploy policy's rule: which one,
	// the service or container that breaks it, and what to change.
	Rule string `json:"rule,omitempty"`
	Item string `json:"item,omitempty"`
	Fix  string `json:"fix,omitempty"`
}

// covers names what a waiver may list to let a breach through: its policy,
// or one rule of a deploy policy.
func (b Breach) coveredBy(policies []string) bool {
	return slices.Contains(policies, b.Policy) || b.Rule != "" && slices.Contains(policies, b.Policy+"/"+b.Rule)
}

// Admission is a recorded admission decision.
type Admission struct {
	ID            string     `json:"id"`
	At            time.Time  `json:"at"`
	Hook          string     `json:"hook"`
	Environment   string     `json:"environmentId,omitempty"`
	Subject       string     `json:"subject"`
	Digest        string     `json:"subjectDigest"`
	Job           string     `json:"jobId,omitempty"`
	Actor         string     `json:"actor"`
	Outcome       string     `json:"outcome"`
	Breaches      []Breach   `json:"breaches"`
	Waivers       []string   `json:"waivers"`
	Approval      string     `json:"approvalId,omitempty"`
	ApprovedUntil *time.Time `json:"approvedUntil,omitempty"`
	// Reason is why an administrator overrode the decision.
	Reason string `json:"reason,omitempty"`
}

// approvalValidity is how long an approved change may be applied, on its
// environment only (decision Q3).
const approvalValidity = 24 * time.Hour

func digest(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s\n", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// admit evaluates the admission policies of one subject. It returns nil
// to let the change through (with warnings written to out) or an error
// that refuses it.
func (m *Module) admit(ctx context.Context, hook, subject, envID, label, contentDigest string, input map[string]any, assetKeys []string, out io.Writer) error {
	policies, err := m.loadPolicies(ctx, true)
	if err != nil {
		return errors.New("Could not read compliance policies")
	}
	asset := m.describe(ctx, ServerKey(envID))
	asset.Key, asset.Name = firstNonEmpty(first(assetKeys), asset.Key), label
	env := m.envVar(ctx, envID)
	user := platform.ContextUser(ctx)
	actor := map[string]any{"id": user.ID, "username": user.Username, "role": user.Role}
	breaches := []Breach{}
	for _, p := range policies {
		if p.Admission == "off" || !slices.Contains(p.Subjects, subject) || !p.Selector.matches(asset) {
			continue
		}
		vars := Vars{Input: input, Params: p.Params, Env: env, Actor: actor, Asset: asset, Now: m.now()}
		ok, err := m.EvalBool(ctx, p.Expr, vars)
		if err == nil && ok {
			continue
		}
		b := Breach{Policy: p.ID, Name: p.Name, Version: p.Version, Mode: p.Admission, Severity: p.Severity}
		if err != nil {
			b.Error = err.Error()
			b.Message = "could not be evaluated: " + err.Error()
		} else {
			b.Message = m.EvalString(ctx, p.Message, vars)
		}
		breaches = append(breaches, b)
	}
	return m.settle(ctx, hook, envID, label, contentDigest, breaches, env, out)
}

// settle decides about a change from what it breaks: waivers, approvals,
// warnings and refusals, each recorded.
func (m *Module) settle(ctx context.Context, hook, envID, label, contentDigest string, breaches []Breach, env map[string]any, out io.Writer) error {
	user := platform.ContextUser(ctx)
	kind := "compliance policy"
	if hook == "deploy" {
		kind = "deploy policy"
	}
	s, _ := m.Settings(ctx)
	if len(breaches) == 0 {
		if s.Admission.LogPasses {
			m.recordAdmission(ctx, hook, envID, label, contentDigest, "passed", breaches, nil, "", nil)
		}
		return nil
	}
	// Enforce breaches need an admission waiver; approve breaches need an
	// approval of this exact content on this environment.
	waivers, _ := m.activeWaivers(ctx)
	used := []string{}
	blocking, approving, warnings := []Breach{}, []Breach{}, []Breach{}
	for _, b := range breaches {
		if w := admissionWaiver(waivers, b, envID, label, contentDigest); w != "" && b.Error == "" {
			if !slices.Contains(used, w) {
				used = append(used, w)
			}
			continue
		}
		switch {
		case b.Mode == "enforce" && b.Error != "":
			blocking = append(blocking, b)
		case b.Error != "":
			warnings = append(warnings, b)
		case b.Mode == "enforce":
			blocking = append(blocking, b)
		case b.Mode == "approve":
			approving = append(approving, b)
		case b.Mode == "warn":
			warnings = append(warnings, b)
		}
	}
	for _, b := range warnings {
		fmt.Fprintf(out, "%s %q: %s\n", strings.ToUpper(kind[:1])+kind[1:], b.Name, b.Message)
	}
	if hook == "deploy" && len(blocking)+len(approving) > 0 {
		// An administrator let exactly this through (overrideDecision).
		var until time.Time
		if m.DB.QueryRow(ctx, `SELECT approved_until FROM compliance_admissions WHERE hook='deploy' AND subject_digest=$1 AND environment_id::text=$2 AND outcome='overridden' AND approved_until>now()
 ORDER BY at DESC LIMIT 1`, contentDigest, envID).Scan(&until) == nil {
			fmt.Fprintf(out, "An administrator overrode the deploy policies for this change until %s.\n", until.Format(time.RFC3339))
			m.recordAdmission(ctx, hook, envID, label, contentDigest, "overridden", breaches, used, "", nil)
			return nil
		}
	}
	if len(blocking) > 0 {
		m.recordAdmission(ctx, hook, envID, label, contentDigest, "blocked", breaches, used, "", nil)
		msg := describeBreaches(blocking)
		m.alertBlocked(ctx, envID, label, msg)
		return &refusal{"Blocked by " + kind + ": " + msg, blocking, false}
	}
	if len(approving) > 0 {
		// Approved already (this content, this environment, still valid)?
		var id string
		var until time.Time
		err := m.DB.QueryRow(ctx, `SELECT id::text,approved_until FROM compliance_admissions WHERE subject_digest=$1 AND environment_id::text=$2 AND outcome='approved' AND approved_until>now()
 ORDER BY at DESC LIMIT 1`, contentDigest, envID).Scan(&id, &until)
		if err == nil {
			fmt.Fprintf(out, "Compliance: this change was approved (valid until %s).\n", until.Format(time.RFC3339))
			m.recordAdmission(ctx, hook, envID, label, contentDigest, "approved", breaches, used, "", &until)
			return nil
		}
		// Waiting already?
		var approvalID string
		if m.DB.QueryRow(ctx, `SELECT COALESCE(approval_id::text,'') FROM compliance_admissions WHERE subject_digest=$1 AND environment_id::text=$2 AND outcome='approval' AND at>now()-interval '24 hours'
 ORDER BY at DESC LIMIT 1`, contentDigest, envID).Scan(&approvalID) == nil && approvalID != "" {
			return &refusal{fmt.Sprintf("Waiting for approval of this change (compliance: %s); deploy again once it is approved", describeBreaches(approving)), approving, true}
		}
		if m.OpenApproval == nil {
			m.recordAdmission(ctx, hook, envID, label, contentDigest, "blocked", breaches, used, "", nil)
			return &refusal{"Blocked: this change needs an approval, and Approvals are unavailable (" + describeBreaches(approving) + ")", approving, false}
		}
		id = platform.ID()
		m.recordAdmission(ctx, hook, envID, label, contentDigest, "approval", breaches, used, id, nil)
		p, _ := m.loadPolicy(ctx, approving[0].Policy)
		roles := p.Approval.Roles
		if len(roles) == 0 {
			roles = []string{"admin"}
		}
		disallowSelf := p.Approval.DisallowSelf == nil || *p.Approval.DisallowSelf
		workspace := firstNonEmpty(p.Approval.Workspace, p.Workspace, s.Admission.ApprovalWorkspace, workspaces.DefaultID)
		envName, _ := env["name"].(string)
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspace, Kind: "compliance", RunID: id, Key: "admission", SourceID: envID, SourceName: envName,
			Title: "Approve a change held by " + kind + ": " + truncate(label, 120), Description: admissionText(label, envName, approving, contentDigest),
			RequireAuth: true, DisallowSelf: disallowSelf, Groups: p.Approval.Groups, Roles: roles, Timeout: approvalValidity, StartedBy: user})
		if err != nil {
			_, _ = m.DB.Exec(ctx, `UPDATE compliance_admissions SET outcome='blocked' WHERE id=$1`, id)
			return fmt.Errorf("Blocked: this change needs an approval, which could not be opened: %v", err)
		}
		_, _ = m.DB.Exec(ctx, `UPDATE compliance_admissions SET approval_id=$2 WHERE id=$1`, id, a.ID)
		return &refusal{fmt.Sprintf("Waiting for approval (compliance: %s). An approval was requested; deploy again once it is approved", describeBreaches(approving)), approving, true}
	}
	outcome := "warned"
	if len(warnings) == 0 {
		outcome = "passed"
	}
	if outcome == "warned" || s.Admission.LogPasses || len(used) > 0 || len(breaches) > 0 {
		m.recordAdmission(ctx, hook, envID, label, contentDigest, outcome, breaches, used, "", nil)
	}
	return nil
}

// refusal is a change held back, with what holds it.
type refusal struct {
	text     string
	breaches []Breach
	waiting  bool
}

func (r *refusal) Error() string { return r.text }

func first(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func describeBreaches(list []Breach) string {
	parts := []string{}
	for i, b := range list {
		if i == 5 {
			parts = append(parts, fmt.Sprintf("and %d more", len(list)-5))
			break
		}
		parts = append(parts, b.Name+": "+b.Message)
	}
	return strings.Join(parts, "; ")
}

func admissionText(label, env string, list []Breach, digest string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Change: %s on %s.\nContent digest: %s. Approving lets exactly this content through on this server for 24 hours.\n\n", label, env, digest[:16])
	for _, br := range shown(list) {
		fmt.Fprintf(&b, "- %s (%s): %s\n", br.Name, br.Severity, br.Message)
	}
	if n := len(list) - maxBreaches; n > 0 {
		fmt.Fprintf(&b, "- and %d more\n", n)
	}
	return b.String()
}

// admissionWaiver finds an active admission waiver for a breach, server
// and subject.
func admissionWaiver(ws waiverSet, b Breach, envID, subject, digest string) string {
	for _, w := range ws {
		a := w.Scope.Admission
		if w.Kind != "admission" || a == nil || !b.coveredBy(a.Policies) {
			continue
		}
		if len(a.Environments) > 0 && !slices.Contains(a.Environments, envID) {
			continue
		}
		if len(a.Subjects) > 0 && !slices.ContainsFunc(a.Subjects, func(s string) bool { return strings.EqualFold(s, subject) }) {
			continue
		}
		if a.Digest != "" && a.Digest != digest {
			continue
		}
		return w.ID
	}
	return ""
}

func (m *Module) recordAdmission(ctx context.Context, hook, envID, subject, digest, outcome string, breaches []Breach, waivers []string, id string, until *time.Time) {
	if id == "" {
		id = platform.ID()
	}
	if waivers == nil {
		waivers = []string{}
	}
	user := platform.ContextUser(ctx)
	actor := firstNonEmpty(user.Username, "system")
	if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_admissions(id,hook,environment_id,subject,subject_digest,job_id,actor,outcome,breaches,waivers,approved_until)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::uuid[],$11)`, id, hook, nullable(envID), truncate(subject, 300), digest, nullable(jobsCurrent(ctx)), actor, outcome, jsonb(shown(breaches)), waivers, until); err != nil {
		return
	}
	if outcome != "passed" {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, ActorID: user.ID, Action: "compliance.admission." + outcome, Resource: subject, Outcome: "success",
			Details: map[string]any{"hook": hook, "environment": envID, "breaches": len(breaches), "digest": digest}})
	}
}

// admissionResolved applies an approval's answer to a held change.
func (m *Module) admissionResolved(ctx context.Context, id string, approved bool, actor string) {
	if !approved {
		_, _ = m.DB.Exec(ctx, `UPDATE compliance_admissions SET outcome='blocked' WHERE id::text=$1 AND outcome='approval'`, id)
		return
	}
	var envID, subject, dig string
	var raw []byte
	var startedBy string
	err := m.DB.QueryRow(ctx, `UPDATE compliance_admissions SET outcome='approved',approved_until=now()+make_interval(secs => $2) WHERE id::text=$1 AND outcome='approval'
 RETURNING COALESCE(environment_id::text,''),subject,subject_digest,breaches,actor`, id, approvalValidity.Seconds()).Scan(&envID, &subject, &dig, &raw, &startedBy)
	if err != nil {
		return
	}
	var breaches []Breach
	_ = jsonUnmarshal(raw, &breaches)
	// The approval is also a waiver of the finding the change will cause,
	// owned by whoever asked, for the policy's waiver days.
	var owner string
	if m.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1 AND status='active'`, startedBy).Scan(&owner) != nil {
		_ = m.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1`, actor).Scan(&owner)
	}
	if owner == "" {
		return
	}
	for _, b := range breaches {
		if b.Mode != "approve" {
			continue
		}
		p, err := m.loadPolicy(ctx, b.Policy)
		if err != nil {
			continue
		}
		days := p.Approval.WaiverDays
		if days == 0 {
			days = 30
		}
		in := WaiverInput{Scope: WaiverScope{Checks: []string{p.checkID()}, Selector: Selector{Environments: []string{envID}}}, Kind: "accept",
			Reason: "Approved change: " + subject + " (approved by " + actor + ")", Owner: owner, ExpiresAt: m.now().Add(time.Duration(days) * 24 * time.Hour)}
		if keys := m.assetsOfSubject(ctx, envID, subject); len(keys) > 0 {
			in.Scope.Selector.Assets = keys
		}
		_, _ = m.createApprovedWaiver(ctx, in, p.Severity, actor, id)
	}
}

// createApprovedWaiver stores a waiver an approval already decided.
func (m *Module) createApprovedWaiver(ctx context.Context, in WaiverInput, severity, actor, admission string) (string, error) {
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_waivers(id,scope,reason,kind,severity,owner_id,expires_at,status,admission_id,created_by,decided_by,decided_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,'active',$8,$9,$9,now())`, id, jsonb(in.Scope), in.Reason, in.Kind, severity, in.Owner, in.ExpiresAt, nullable(admission), actor); err != nil {
		return "", err
	}
	return id, m.applyWaiver(ctx, id, actor)
}

// assetsOfSubject maps an admission subject back to asset keys ("stack
// shop" → the saved stack shop on that server).
func (m *Module) assetsOfSubject(ctx context.Context, envID, subject string) []string {
	kind, name, _ := strings.Cut(subject, " ")
	switch kind {
	case "stack":
		var id string
		if m.DB.QueryRow(ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND name=$2`, envID, name).Scan(&id) == nil {
			return []string{StackKey(id)}
		}
	case "container":
		return []string{ContainerKey(envID, name)}
	}
	return nil
}

// ComposeAdmission is the stacks module's deployment hook (chained after
// Fleets' ComposePolicy).
func (m *Module) ComposeAdmission(ctx context.Context, env environments.Environment, project string, files []string, out io.Writer) error {
	input, err := ComposeInput(project, files...)
	if err != nil {
		return nil // Compose itself reports invalid files.
	}
	keys := m.assetsOfSubject(ctx, env.ID, "stack "+project)
	if err := m.admit(ctx, "compose", "compose", env.ID, "stack "+project, digest(append([]string{"compose", project}, files...)...), input, keys, out); err != nil {
		return err
	}
	for _, img := range input["images"].([]any) {
		ref, _ := img.(map[string]any)["reference"].(string)
		if err := m.admit(ctx, "compose", "image", env.ID, "stack "+project, digest("image", ref), ImageInput(ref, nil), keys, out); err != nil {
			return err
		}
	}
	return nil
}

// ImageAdmission is the containers module's hook for one image (chained
// after Fleets' ImagePolicy and the vulnerability gate).
func (m *Module) ImageAdmission(ctx context.Context, env environments.Environment, container, image string, out io.Writer) error {
	var vulns map[string]any
	if m.ImageVulns != nil {
		vulns, _ = m.ImageVulns(ctx, env.ID, image)
	}
	return m.admit(ctx, "image", "image", env.ID, "container "+container, digest("image", image), ImageInput(image, vulns), []string{ContainerKey(env.ID, container)}, out)
}

// BuildAdmission checks the images a build produced.
func (m *Module) BuildAdmission(ctx context.Context, env environments.Environment, build string, images []string, out io.Writer) error {
	for _, img := range images {
		if err := m.admit(ctx, "build", "image", env.ID, "build "+build, digest("image", img), ImageInput(img, nil), nil, out); err != nil {
			return err
		}
	}
	return nil
}

// ManifestAdmission is the Kubernetes module's hook for objects about to be
// applied; it returns the refusals (empty to allow).
func (m *Module) ManifestAdmission(ctx context.Context, envID string, objects []map[string]any) ([]string, error) {
	out := []string{}
	var warnings strings.Builder
	for _, o := range objects {
		in := ManifestInput(o)
		ns, _ := in["namespace"].(string)
		kind, _ := in["kind"].(string)
		name, _ := in["name"].(string)
		label := kind + " " + ns + "/" + name
		b, _ := jsonMarshal(o)
		if err := m.admit(ctx, "manifest", "manifest", envID, label, digest("manifest", envID, string(b)), in, []string{WorkloadKey(envID, ns, kind, name)}, &warnings); err != nil {
			out = append(out, label+": "+err.Error())
		}
	}
	return out, nil
}

// PromotionAdmission is a delivery gate: it returns reasons the promotion
// may not apply.
func (m *Module) PromotionAdmission(ctx context.Context, promotion map[string]any) []string {
	target, _ := promotion["target"].(string)
	in := map[string]any{"subject": "promotion"}
	for k, v := range promotion {
		in[k] = v
	}
	b, _ := jsonMarshal(promotion)
	var out strings.Builder
	if err := m.admit(ctx, "promotion", "promotion", "", "promotion to "+target, digest("promotion", string(b)), integers(in).(map[string]any), nil, &out); err != nil {
		return []string{err.Error()}
	}
	return nil
}

const admissionColumns = `id::text,at,hook,COALESCE(environment_id::text,''),subject,subject_digest,COALESCE(job_id::text,''),actor,outcome,breaches,waivers::text[],COALESCE(approval_id::text,''),approved_until,reason`

func scanAdmission(row pgx.Row) (Admission, error) {
	var a Admission
	var breaches []byte
	err := row.Scan(&a.ID, &a.At, &a.Hook, &a.Environment, &a.Subject, &a.Digest, &a.Job, &a.Actor, &a.Outcome, &breaches, &a.Waivers, &a.Approval, &a.ApprovedUntil, &a.Reason)
	if err == nil {
		a.Breaches = []Breach{}
		_ = jsonUnmarshal(breaches, &a.Breaches)
	}
	return a, err
}

func (m *Module) admissions(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 500 {
		limit = 100
	}
	outcome := r.URL.Query().Get("outcome")
	rows, err := m.DB.Query(r.Context(), `SELECT `+admissionColumns+` FROM compliance_admissions WHERE ($1='' OR outcome=$1) ORDER BY at DESC LIMIT 5000`, outcome)
	if err != nil {
		platform.Error(w, 500, "Could not load admission decisions")
		return
	}
	defer rows.Close()
	reach := reachOf(r)
	out := []Admission{}
	for rows.Next() {
		a, err := scanAdmission(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load admission decisions")
			return
		}
		if a.Environment != "" && !reach("server", a.Environment) && !platform.Everything(reach) {
			continue
		}
		out = append(out, a)
		if len(out) >= limit {
			break
		}
	}
	platform.JSON(w, 200, out)
}
