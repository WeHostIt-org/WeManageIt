package incidents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// Proposals are how an automated responder (or anyone) asks for something
// with effects outside the incident record: an approval of kind
// "incident" that a person answers, never the proposer. Approving runs it
// as the approver, under the approver's own permissions (§9.3).

// Proposal is one proposed action.
type Proposal struct {
	ID         string          `json:"id"`
	IncidentID string          `json:"incidentId"`
	Kind       string          `json:"kind"`
	Target     json.RawMessage `json:"target"`
	Arguments  json.RawMessage `json:"arguments"`
	Rationale  string          `json:"rationale"`
	State      string          `json:"state"`
	ApprovalID string          `json:"approvalId,omitempty"`
	ProposedBy string          `json:"proposedBy"`
	DecidedBy  string          `json:"decidedBy,omitempty"`
	Result     string          `json:"result,omitempty"`
	JobID      string          `json:"jobId,omitempty"`
	ExpiresAt  time.Time       `json:"expiresAt"`
	CreatedAt  time.Time       `json:"createdAt"`
	DecidedAt  *time.Time      `json:"decidedAt"`
}

// ProposalInput proposes an action.
type ProposalInput struct {
	Kind           string          `json:"kind"`
	Target         json.RawMessage `json:"target"`
	Arguments      map[string]any  `json:"arguments"`
	Rationale      string          `json:"rationale"`
	ExpiresMinutes int             `json:"expiresMinutes"`
}

// ProposalTarget names what a proposal acts on.
type ProposalTarget struct {
	Kind     string `json:"kind"` // action, flow (run); state (transition); severity; into (merge)
	ID       string `json:"id"`
	State    string `json:"state"`
	Severity int    `json:"severity"`
}

// Starter queues a run as a person inside a transaction.
type Starter func(ctx context.Context, tx pgx.Tx, u platform.User) (string, error)

func (m *Module) registerProposals(private *http.ServeMux) {
	private.HandleFunc("GET /api/incidents/{id}/proposals", m.listProposals)
	private.HandleFunc("POST /api/incidents/{id}/proposals", m.propose)
	private.HandleFunc("POST /api/incidents/{id}/proposals/{proposal}/withdraw", m.withdraw)
	private.HandleFunc("GET /api/incidents/{id}/context", m.contextBundle)
}

const proposalColumns = `id::text,incident_id::text,kind,target,arguments,rationale,CASE WHEN state='waiting' AND expires_at<now() THEN 'expired' ELSE state END,
 COALESCE(approval_id::text,''),proposed_by_name,decided_by,result,job_id,expires_at,created_at,decided_at`

func scanProposal(row interface{ Scan(...any) error }) (Proposal, error) {
	var p Proposal
	err := row.Scan(&p.ID, &p.IncidentID, &p.Kind, &p.Target, &p.Arguments, &p.Rationale, &p.State, &p.ApprovalID, &p.ProposedBy, &p.DecidedBy, &p.Result, &p.JobID, &p.ExpiresAt, &p.CreatedAt, &p.DecidedAt)
	return p, err
}

func (m *Module) listProposals(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.load(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+proposalColumns+` FROM incident_proposals WHERE incident_id::text=$1 ORDER BY created_at DESC LIMIT 100`, i.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load proposals")
		return
	}
	defer rows.Close()
	out := []Proposal{}
	for rows.Next() {
		if p, err := scanProposal(rows); err == nil {
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) propose(w http.ResponseWriter, r *http.Request) {
	i, v, ok := m.loadFor(w, r, "note")
	if !ok {
		return
	}
	if m.OpenApproval == nil {
		platform.Error(w, 503, "Approvals are not available")
		return
	}
	var in ProposalInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Rationale = strings.TrimSpace(in.Rationale)
	if !slices.Contains([]string{"run", "transition", "merge", "severity"}, in.Kind) || in.Rationale == "" || len(in.Rationale) > 4000 {
		platform.Error(w, 400, "kind is run, transition, merge or severity, with a rationale of up to 4,000 characters")
		return
	}
	var t ProposalTarget
	if err := json.Unmarshal(in.Target, &t); err != nil {
		platform.Error(w, 400, "target must be an object")
		return
	}
	title := ""
	switch in.Kind {
	case "run":
		if (t.Kind != "action" && t.Kind != "flow") || t.ID == "" {
			platform.Error(w, 400, "A run names an Action or Flow: target {kind, id}")
			return
		}
		var name string
		if err := m.DB.QueryRow(r.Context(), `SELECT name FROM `+map[string]string{"action": "actions", "flow": "flows"}[t.Kind]+` WHERE id::text=$1`, t.ID).Scan(&name); err != nil {
			platform.Error(w, 404, "That "+t.Kind+" does not exist")
			return
		}
		title = "Run " + t.Kind + " " + name
	case "transition":
		if !slices.Contains([]string{"mitigated", "resolved"}, t.State) {
			platform.Error(w, 400, "A transition proposes mitigated or resolved: target {state}")
			return
		}
		title = "Mark it " + t.State
	case "severity":
		if t.Severity < 1 || t.Severity > 4 {
			platform.Error(w, 400, "A severity proposal names severity 1–4")
			return
		}
		title = "Change severity to SEV" + itoa(int64(t.Severity))
	case "merge":
		if t.ID == "" {
			platform.Error(w, 400, "A merge proposal names the incident to merge into: target {id}")
			return
		}
		title = "Merge into another incident"
	}
	if in.ExpiresMinutes == 0 {
		in.ExpiresMinutes = 30
	}
	if in.ExpiresMinutes < 5 || in.ExpiresMinutes > 120 {
		platform.Error(w, 400, "expiresMinutes is 5–120")
		return
	}
	ctx := r.Context()
	var open int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM incident_proposals WHERE incident_id::text=$1 AND state='waiting' AND expires_at>now()`, i.ID).Scan(&open)
	if open >= 10 {
		platform.Error(w, 429, "At most 10 open proposals per incident")
		return
	}
	id := newID()
	workspace := i.WorkspaceID
	if workspace == "" {
		workspace = DefaultWorkspace
	}
	args, _ := json.Marshal(orEmpty(in.Arguments))
	a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspace, Kind: "incident", RunID: i.ID, Key: id, SourceID: i.ID, SourceName: "INC-" + itoa(i.Number),
		Title: "INC-" + itoa(i.Number) + ": " + title, Description: "Proposed by " + v.user.Username + ".\n\n" + in.Rationale,
		RequireAuth: true, DisallowSelf: true, Roles: []string{"admin", "operator"}, Timeout: time.Duration(in.ExpiresMinutes) * time.Minute, StartedBy: v.user})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO incident_proposals(id,incident_id,kind,target,arguments,rationale,approval_id,proposed_by,proposed_by_name,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			id, i.ID, in.Kind, in.Target, args, in.Rationale, a.ID, v.user.ID, v.user.Username, a.ExpiresAt); err != nil {
			return err
		}
		actor := actorOf(v.user)
		if m.serviceAccount(ctx, v.user.ID) {
			actor.Kind = "service_account"
		}
		if _, err := addEvent(ctx, tx, i.ID, "proposal", actor, in.Rationale, map[string]any{"proposal": id, "title": title}); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.proposal", i.ID, "success", nil, map[string]any{"proposal": id, "kind": in.Kind, "target": in.Target})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	p, _ := scanProposal(m.DB.QueryRow(ctx, `SELECT `+proposalColumns+` FROM incident_proposals WHERE id::text=$1`, id))
	platform.JSON(w, 201, p)
}

// DefaultWorkspace is where approvals of incidents outside a workspace
// wait (workspaces.DefaultID).
var DefaultWorkspace = "00000000-0000-4000-8000-000000000001"

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func (m *Module) withdraw(w http.ResponseWriter, r *http.Request) {
	i, v, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := scanProposal(m.DB.QueryRow(ctx, `SELECT `+proposalColumns+` FROM incident_proposals WHERE id::text=$1 AND incident_id::text=$2`, r.PathValue("proposal"), i.ID))
	if err != nil {
		platform.Error(w, 404, "Proposal not found")
		return
	}
	var proposer string
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(proposed_by::text,'') FROM incident_proposals WHERE id::text=$1`, p.ID).Scan(&proposer)
	if proposer != v.user.ID {
		platform.Error(w, 403, "Only the proposer withdraws a proposal")
		return
	}
	if p.State != "waiting" {
		platform.Error(w, 409, "The proposal was already decided")
		return
	}
	if m.CloseApproval != nil {
		m.CloseApproval(ctx, "incident", i.ID)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE incident_proposals SET state='withdrawn',decided_at=now() WHERE id::text=$1`, p.ID)
	platform.Audit(m.DB, r, "incident.proposal.withdraw", i.ID, "success")
	p.State = "withdrawn"
	platform.JSON(w, 200, p)
}

// ApprovalResolved carries out an approved proposal as its approver, or
// records the rejection.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	p, err := scanProposal(m.DB.QueryRow(ctx, `SELECT `+proposalColumns+` FROM incident_proposals WHERE id::text=$1 AND approval_id::text=$2`, a.Key, a.ID))
	if err != nil || p.State != "waiting" {
		return
	}
	if a.State != "approved" {
		_, _ = m.DB.Exec(ctx, `UPDATE incident_proposals SET state=$2,decided_by=$3,decided_at=now() WHERE id::text=$1`, p.ID, map[string]string{"rejected": "rejected", "expired": "expired"}[a.State]+"", a.Responder)
		return
	}
	var u platform.User
	if err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE username=$1 AND status='active'`, a.Responder).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		m.proposalDone(ctx, p, "failed", "The approver is no longer active", "", a.Responder)
		return
	}
	var t ProposalTarget
	_ = json.Unmarshal(p.Target, &t)
	actor := actorOf(u)
	pctx, pend := withPending(ctx)
	job := ""
	err = m.tx(pctx, func(tx pgx.Tx) error {
		switch p.Kind {
		case "transition":
			return m.transition(pctx, tx, p.IncidentID, t.State, actor, "Approved proposal: "+p.Rationale, "agent")
		case "severity":
			return m.raiseOrSet(pctx, tx, p.IncidentID, t.Severity, actor)
		case "merge":
			into, err := m.byRef(pctx, tx, t.ID)
			if err != nil {
				return err
			}
			return m.merge(pctx, tx, p.IncidentID, into.ID, actor)
		case "run":
			if m.PrepareRun == nil || m.CanRun == nil || !m.CanRun(pctx, u, t.Kind, t.ID) {
				return errors.New(u.Username + " may not run that " + t.Kind)
			}
			args := map[string]any{}
			_ = json.Unmarshal(p.Arguments, &args)
			args["incident"], args["proposal"] = p.IncidentID, p.ID
			start, err := m.PrepareRun(pctx, t.Kind, t.ID, args)
			if err != nil {
				return err
			}
			job, err = start(platform.WithDelegation(pctx, platform.Delegation{Grant: "incident-proposal:" + p.ID, Role: u.Role}), tx, u)
			return err
		}
		return nil
	})
	if err != nil {
		pend.reset()
		m.proposalDone(ctx, p, "failed", err.Error(), "", u.Username)
		return
	}
	m.fire(ctx, pend)
	m.proposalDone(ctx, p, "done", "Carried out", job, u.Username)
}

func (m *Module) raiseOrSet(ctx context.Context, tx pgx.Tx, id string, severity int, a Actor) error {
	if _, err := tx.Exec(ctx, `UPDATE incidents SET severity=$2,urgency=$3,version=version+1,updated_at=now() WHERE id::text=$1`, id, severity, urgencyOf(severity)); err != nil {
		return err
	}
	_, err := addEvent(ctx, tx, id, "severity", a, "Approved proposal", map[string]any{"to": severity})
	return err
}

func (m *Module) proposalDone(ctx context.Context, p Proposal, state, result, job, by string) {
	_, _ = m.DB.Exec(ctx, `UPDATE incident_proposals SET state=$2,result=$3,job_id=$4,decided_by=$5,decided_at=now() WHERE id::text=$1`, p.ID, state, scrub(result), job, by)
	_ = m.tx(ctx, func(tx pgx.Tx) error {
		_, err := addEvent(ctx, tx, p.IncidentID, "proposal", system, result, map[string]any{"proposal": p.ID, "state": state, "job": job, "by": by})
		return err
	})
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: by, Action: "incident.proposal." + state, Resource: p.IncidentID, Outcome: "success", Details: map[string]any{"proposal": p.ID, "job": job}})
}

// IncidentContext is everything a responder needs in one read, filtered
// as the reader (§9.2). It never holds secrets or contact methods.
type IncidentContext struct {
	Incident  *Incident       `json:"incident"`
	Signals   []SignalSummary `json:"signals"`
	Runbooks  []Runbook       `json:"runbooks"`
	OnCall    []OnCallStep    `json:"onCall"`
	Timeline  []TimelineItem  `json:"timeline"`
	Similar   []SimilarRef    `json:"similar"`
	Proposals []Proposal      `json:"proposals"`
	Impact    any             `json:"impact,omitempty"`
}

// SignalSummary is an attached alert with its details.
type SignalSummary struct {
	AlertID    int64             `json:"alertId,omitempty"`
	Type       string            `json:"type"`
	Level      string            `json:"level"`
	Title      string            `json:"title"`
	Message    string            `json:"message"`
	Details    map[string]string `json:"details"`
	StartedAt  time.Time         `json:"startedAt"`
	ResolvedAt *time.Time        `json:"resolvedAt"`
}

// SimilarRef is a past incident with the same key or asset.
type SimilarRef struct {
	Number     int64      `json:"number"`
	Title      string     `json:"title"`
	ResolvedAt *time.Time `json:"resolvedAt"`
	Summary    string     `json:"reviewSummary,omitempty"`
}

func (m *Module) contextBundle(w http.ResponseWriter, r *http.Request) {
	i, v, ok := m.load(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	m.details(r, i)
	out := IncidentContext{Incident: i, Signals: []SignalSummary{}, Runbooks: i.Runbooks, OnCall: []OnCallStep{}, Timeline: []TimelineItem{}, Similar: []SimilarRef{}, Proposals: []Proposal{}}
	rows, err := m.DB.Query(ctx, `SELECT a.id,a.type,a.level,a.title,a.message,a.details,a.started_at,a.resolved_at,COALESCE(a.environment_id::text,''),a.resource_kind,a.resource_id
 FROM incident_signals s JOIN alerts a ON a.id=s.alert_id WHERE s.incident_id::text=$1 ORDER BY a.started_at LIMIT 100`, i.ID)
	if err == nil {
		for rows.Next() {
			var s SignalSummary
			var env, kind, rid string
			if rows.Scan(&s.AlertID, &s.Type, &s.Level, &s.Title, &s.Message, &s.Details, &s.StartedAt, &s.ResolvedAt, &env, &kind, &rid) == nil {
				if probe := (Incident{Resources: alertResources(env, "", kind, rid, "")}); v.readableResources(&probe) {
					out.Signals = append(out.Signals, s)
				}
			}
		}
		rows.Close()
	}
	if i.EscalationPolicyID != "" {
		out.OnCall, _ = m.whoNow(ctx, i.EscalationPolicyID)
		for s := range out.OnCall {
			out.OnCall[s].Problems = nil
		}
	}
	erows, err := m.DB.Query(ctx, `SELECT `+eventColumns+` FROM incident_events WHERE incident_id::text=$1 ORDER BY at DESC LIMIT 100`, i.ID)
	if err == nil {
		for erows.Next() {
			if e, err := scanEvent(erows); err == nil {
				ev := e
				out.Timeline = append(out.Timeline, TimelineItem{At: e.At, Source: "incident", Kind: e.Kind, Title: eventTitle(e), Actor: e.ActorName, Event: &ev})
			}
		}
		erows.Close()
	}
	srows, err := m.DB.Query(ctx, `SELECT `+incidentColumns+` FROM incidents i WHERE i.id::text<>$1 AND i.triggered_at>now()-interval '90 days'
 AND (($2<>'' AND i.dedup_key=$2) OR EXISTS(SELECT 1 FROM incident_resources a JOIN incident_resources b ON b.asset_id=a.asset_id WHERE a.incident_id=i.id AND b.incident_id::text=$1 AND a.asset_id IS NOT NULL))
 ORDER BY i.number DESC LIMIT 10`, i.ID, i.DedupKey)
	if err == nil {
		list := []*Incident{}
		for srows.Next() {
			if x, err := scanIncident(srows); err == nil {
				list = append(list, &x)
			}
		}
		srows.Close()
		_ = m.attach(ctx, m.DB, list)
		for _, x := range m.filter(r, v, list) {
			ref := SimilarRef{Number: x.Number, Title: x.Title, ResolvedAt: x.ResolvedAt}
			var sections map[string]string
			if m.DB.QueryRow(ctx, `SELECT sections FROM incident_reviews WHERE incident_id::text=$1 AND state='published'`, x.ID).Scan(&sections) == nil {
				ref.Summary = clip(sections["summary"], 2000)
			}
			out.Similar = append(out.Similar, ref)
		}
	}
	prows, err := m.DB.Query(ctx, `SELECT `+proposalColumns+` FROM incident_proposals WHERE incident_id::text=$1 ORDER BY created_at DESC LIMIT 20`, i.ID)
	if err == nil {
		for prows.Next() {
			if p, err := scanProposal(prows); err == nil {
				out.Proposals = append(out.Proposals, p)
			}
		}
		prows.Close()
	}
	if m.Impact != nil {
		assets := []string{}
		for _, res := range i.Resources {
			if res.AssetID != "" {
				assets = append(assets, res.AssetID)
			}
		}
		if len(assets) > 0 {
			out.Impact, _ = m.Impact(r, uniq(assets))
		}
	}
	platform.JSON(w, 200, out)
}
