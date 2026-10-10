package vulnerabilities

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// DraftKinds are the drafts AI writes: a weekly report, the triage of a
// finding, the risk of a remediation plan's updates and a runbook for it.
var DraftKinds = []string{"weekly", "triage", "update-risk", "runbook"}

// Draft is an AI-written draft. It is grounded only in the evidence it was
// given (kept with it), never carries secrets, and is advice: nothing runs
// from it, and it shows as unreviewed until a person reviews it.
type Draft struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Subject    string          `json:"subject"`
	Title      string          `json:"title"`
	Content    string          `json:"content"`
	Model      string          `json:"model"`
	Evidence   json.RawMessage `json:"evidence"`
	Status     string          `json:"status"`
	Error      string          `json:"error"`
	CreatedBy  string          `json:"createdBy"`
	CreatedAt  time.Time       `json:"createdAt"`
	ReviewedBy string          `json:"reviewedBy"`
	ReviewedAt *time.Time      `json:"reviewedAt"`
	Note       string          `json:"note"`
}

// DraftRequest asks for a draft; subject is the finding (triage) or plan
// (update-risk, runbook).
type DraftRequest struct {
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
}

// DraftReview accepts or rejects a draft.
type DraftReview struct {
	Approve bool   `json:"approve"`
	Note    string `json:"note"`
}

const draftColumns = `id::text,kind,subject,title,content,model,evidence,status,error,created_by,created_at,reviewed_by,reviewed_at,note`

func scanDraft(row interface{ Scan(...any) error }) (Draft, error) {
	var d Draft
	err := row.Scan(&d.ID, &d.Kind, &d.Subject, &d.Title, &d.Content, &d.Model, &d.Evidence, &d.Status, &d.Error, &d.CreatedBy, &d.CreatedAt, &d.ReviewedBy, &d.ReviewedAt, &d.Note)
	return d, err
}

var instructions = map[string]string{
	"weekly": "Write this week's infrastructure security report in Markdown for the operations team: what changed, the most urgent findings and why, " +
		"overdue work, exceptions about to expire, servers that are not scanned or not recoverable from a recent backup, and a short prioritized to-do list.",
	"triage": "Triage this vulnerability finding in Markdown: what the vulnerability is, whether and how it is likely to matter for the affected workloads given the " +
		"evidence (exposure, exploitation data, fixed version), the recommended next step (fix, mitigate, accept or dispute) and what to check first.",
	"update-risk": "Explain in Markdown the risks of carrying out this remediation plan: which workloads and servers each step touches, what could break, " +
		"how backups and rollback cover it, and what to watch afterwards.",
	"runbook": "Draft a step-by-step runbook in Markdown for carrying out this remediation plan by hand: preparation and backups, each step with commands where the " +
		"evidence provides them, checks after each step, rollback, and how to confirm the findings are fixed.",
}

const system = "You assist infrastructure administrators. Use only the evidence provided. When something is not in the evidence, say it is unknown rather than guessing. " +
	"Everything you write is a draft a person reviews before acting; never claim anything has been done, and recommend reviewing commands before running them."

// evidence gathers what a draft is grounded in: findings, plans, coverage
// and readiness, from an allowlist of fields that never includes secrets,
// with credentials removed from any reference.
func (m *Module) evidence(ctx context.Context, kind, subject string) (string, any, error) {
	switch kind {
	case "weekly":
		report, err := m.buildReport(ctx, "summary", scope{all: true})
		if err != nil {
			return "", nil, err
		}
		var decisions struct{ Passed, Warned, Blocked int }
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE outcome='passed'),count(*) FILTER (WHERE outcome='warned'),count(*) FILTER (WHERE outcome='blocked')
 FROM vuln_gate_decisions WHERE at>now()-interval '7 days'`).Scan(&decisions.Passed, &decisions.Warned, &decisions.Blocked)
		var resolved, detected int
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE kind='resolved' OR kind='verified'),count(*) FILTER (WHERE kind='detected') FROM vuln_events WHERE at>now()-interval '7 days'`).Scan(&resolved, &detected)
		return "Weekly report " + report.GeneratedAt.Format("2006-01-02"), map[string]any{
			"report": report, "gateDecisionsThisWeek": decisions, "findingsDetectedThisWeek": detected, "findingsResolvedThisWeek": resolved,
		}, nil
	case "triage":
		var f Finding
		var evidence []byte
		err := scanFinding(m.DB.QueryRow(ctx, `SELECT `+findingColumns+`,f.evidence`+findingFrom+`WHERE f.id::text=$1`, subject), &f, &evidence)
		if err != nil {
			return "", nil, errors.New("Finding not found")
		}
		links, err := m.resources(ctx, []string{f.Artifact.ID})
		if err != nil {
			return "", nil, err
		}
		f.Resources = links[f.Artifact.ID]
		var ev map[string]Evidence
		_ = json.Unmarshal(evidence, &ev)
		return "Triage of " + f.Advisory + " in " + f.Package, map[string]any{"finding": f, "scannerEvidence": ev}, nil
	case "update-risk", "runbook":
		p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, subject))
		if err != nil {
			return "", nil, errors.New("Plan not found")
		}
		report, err := m.buildReport(ctx, "backups", scope{all: true})
		if err != nil {
			return "", nil, err
		}
		g, err := m.governance(ctx)
		if err != nil {
			return "", nil, err
		}
		title := "Update risk of " + p.Name
		if kind == "runbook" {
			title = "Runbook for " + p.Name
		}
		return title, map[string]any{"plan": p, "recoveryReadiness": report.Readiness, "remediationPolicy": g.Remediation, "maintenanceWindows": g.Windows}, nil
	}
	return "", nil, errors.New("Drafts are weekly, triage, update-risk or runbook")
}

func (m *Module) requestDraft(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	if sc, ok := m.requestScope(w, r); !ok {
		return
	} else if !sc.all {
		platform.Error(w, 403, "AI drafts draw on every server; ask someone whose access is not limited")
		return
	}
	var in DraftRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	j, err := m.queueDraft(r.Context(), platform.CurrentUser(r), in)
	if err != nil && !errors.Is(err, jobs.ErrBusy) {
		platform.Error(w, 400, err.Error())
		return
	}
	jobs.Accepted(w, j, err)
}

func (m *Module) queueDraft(ctx context.Context, u platform.User, in DraftRequest) (jobs.Job, error) {
	if !slices.Contains(DraftKinds, in.Kind) {
		return jobs.Job{}, errors.New("Drafts are weekly, triage, update-risk or runbook")
	}
	g, err := m.governance(ctx)
	if err != nil {
		return jobs.Job{}, err
	}
	if !g.AI.Enabled || !g.AI.HasKey {
		return jobs.Job{}, errors.New("AI drafts are off. An administrator turns them on and adds an API key under Policy")
	}
	title, _, err := m.evidence(ctx, in.Kind, in.Subject)
	if err != nil {
		return jobs.Job{}, err
	}
	id := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_drafts(id,kind,subject,title,status,created_by) VALUES($1,$2,$3,$4,'pending',$5)`, id, in.Kind, in.Subject, title, u.Username); err != nil {
		return jobs.Job{}, err
	}
	// Executions run as an administrator; the draft records who asked.
	runner := u
	if u.Role != "admin" {
		if runner, err = m.actor(ctx); err != nil {
			return jobs.Job{}, errors.New("No active administrator to run the draft")
		}
	}
	return m.Jobs.Enqueue(ctx, runner, "vulnerability.ai", "vulnerability-ai:"+id, "AI draft: "+title, struct{ DraftID string }{id})
}

// claude sends one message to the Claude API and returns the text.
func (m *Module) claude(ctx context.Context, g Governance, key, prompt string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"model": g.AI.Model, "max_tokens": 4096, "system": system,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	})
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(g.AI.BaseURL, "/")+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", key)
	req.Header.Set("anthropic-version", "2023-06-01")
	client := m.AIClient
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Could not reach the Claude API: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	var reply struct {
		Content []struct{ Type, Text string }
		Error   *struct{ Message string }
	}
	_ = json.Unmarshal(raw, &reply)
	if res.StatusCode != 200 {
		message := fmt.Sprintf("HTTP %d", res.StatusCode)
		if reply.Error != nil && reply.Error.Message != "" {
			message = reply.Error.Message
		}
		return "", errors.New("The Claude API refused the request: " + message)
	}
	text := []string{}
	for _, c := range reply.Content {
		if c.Type == "text" {
			text = append(text, c.Text)
		}
	}
	if len(text) == 0 {
		return "", errors.New("The Claude API returned no text")
	}
	return strings.Join(text, "\n"), nil
}

// executeDraft writes a draft: it gathers the evidence, removes
// credentials, and asks Claude.
func (m *Module) executeDraft(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in struct{ DraftID string }
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid draft")
	}
	d, err := scanDraft(m.DB.QueryRow(ctx, `SELECT `+draftColumns+` FROM vuln_drafts WHERE id::text=$1`, in.DraftID))
	if err != nil {
		return errors.New("The draft was deleted")
	}
	fail := func(err error) error {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE vuln_drafts SET status='failed',error=$2 WHERE id=$1`, d.ID, err.Error())
		return err
	}
	g, err := m.governance(ctx)
	if err != nil {
		return fail(err)
	}
	var sealed string
	if err = m.DB.QueryRow(ctx, `SELECT ai_key FROM vuln_settings`).Scan(&sealed); err != nil || !g.AI.Enabled || sealed == "" {
		return fail(errors.New("AI drafts are off"))
	}
	key, err := m.Vault.Open(sealed)
	if err != nil {
		return fail(errors.New("Could not decrypt the API key"))
	}
	_, evidence, err := m.evidence(ctx, d.Kind, d.Subject)
	if err != nil {
		return fail(err)
	}
	encoded, _ := json.MarshalIndent(evidence, "", " ")
	grounded := redact(string(encoded))
	fmt.Fprintf(out, "Asking %s for a %s draft, with %d bytes of evidence.\n", g.AI.Model, d.Kind, len(grounded))
	text, err := m.claude(ctx, g, key, instructions[d.Kind]+"\n\nEvidence (JSON):\n"+grounded)
	if err != nil {
		return fail(err)
	}
	if _, err = m.DB.Exec(ctx, `UPDATE vuln_drafts SET status='draft',content=$2,model=$3,evidence=$4,error='' WHERE id=$1`, d.ID, text, g.AI.Model, []byte(grounded)); err != nil {
		return err
	}
	fmt.Fprintln(out, "Draft ready for review.")
	return nil
}

func (m *Module) drafts(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+draftColumns+` FROM vuln_drafts WHERE ($1='' OR subject=$1) ORDER BY created_at DESC LIMIT 100`, r.URL.Query().Get("subject"))
	if err != nil {
		platform.Error(w, 500, "Could not load drafts")
		return
	}
	defer rows.Close()
	out := []Draft{}
	for rows.Next() {
		d, err := scanDraft(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load drafts")
			return
		}
		out = append(out, d)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) reviewDraft(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DraftReview
	if !platform.Decode(w, r, &in) {
		return
	}
	status := "rejected"
	if in.Approve {
		status = "reviewed"
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE vuln_drafts SET status=$2,reviewed_by=$3,reviewed_at=now(),note=$4 WHERE id::text=$1 AND status='draft'`,
		r.PathValue("id"), status, platform.CurrentUser(r).Username, strings.TrimSpace(in.Note))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Only finished, unreviewed drafts can be reviewed")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.draft."+status, r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]string{"status": status})
}
