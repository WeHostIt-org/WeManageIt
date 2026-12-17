package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Propose and act requests (AI2): an AI client never changes anything by
// itself. A propose tool (a plan, a draft alert rule, a draft dashboard, a
// draft Flow or Action) and an act tool (restart a container, run a
// backup, run an Action or Flow) open an Approval instead. Only a signed-in
// person may answer it: the person the client acts for, or an
// administrator. AI keys and grants reach the MCP endpoint only, so they
// can never answer one themselves. Once approved, the request runs as the
// person, after the kill switch, the permission engine and the client's
// own state are checked again.

// ApprovalKind is the kind of Approval AI requests open.
const ApprovalKind = "ai"

// RequestInput is what a propose or act tool asks for.
type RequestInput struct {
	// Kind is propose or act.
	Kind string
	// Tool is the MCP tool, Node the permission node it is decided at.
	Tool, Node string
	// Title and Summary are what the approver reads: what runs, on what,
	// and as whom.
	Title, Summary string
	Arguments      map[string]any
	// WorkspaceID is the workspace the change belongs to; the default
	// workspace when it belongs to none.
	WorkspaceID string
}

// RequestView is a request as tools and pages show it.
type RequestView struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Tool        string     `json:"tool"`
	Title       string     `json:"title"`
	Summary     string     `json:"summary"`
	Client      string     `json:"client"`
	Username    string     `json:"username,omitempty"`
	State       string     `json:"state"`
	ApprovalID  string     `json:"approvalId"`
	ApprovalURL string     `json:"approvalUrl,omitempty"`
	Result      any        `json:"result,omitempty"`
	Error       string     `json:"error,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

// Approver is what requests need of the Approvals module.
type Approver interface {
	Open(ctx context.Context, q approvals.Request) (approvals.Approval, error)
}

// OpenRequest records a propose or act request and opens its Approval.
func (m *Module) OpenRequest(ctx context.Context, p platform.AIPrincipal, u platform.User, in RequestInput) (RequestView, error) {
	if m.Approvals == nil || m.Execute == nil {
		return RequestView{}, errors.New("approvals are not available in this edition")
	}
	if in.Kind != "propose" && in.Kind != "act" {
		return RequestView{}, errors.New("unknown request kind")
	}
	// Once started, a request is opened whole, its Approval with it: a turn
	// stopped meanwhile finds it by its turn and cancels it.
	ctx = context.WithoutCancel(ctx)
	turn := assistantTurn(ctx)
	args, _ := json.Marshal(in.Arguments)
	if len(args) > 64<<10 {
		return RequestView{}, errors.New("the request is too large")
	}
	id := newID()
	ws := in.WorkspaceID
	if ws == "" {
		ws = workspaces.DefaultID
	}
	title := clip(in.Title, 180)
	verb := map[string]string{"propose": "proposes", "act": "asks to act"}[in.Kind]
	desc := fmt.Sprintf("The AI client %q %s for %s (%s tier):\n\n%s\n\nTool: %s\n\nIt runs as %s, with their rights, only once someone approves it here. "+
		"Only %s or an administrator may approve it.", p.Client, verb, u.Username, p.Tier, clip(in.Summary, 6000), in.Tool, u.Username, u.Username)
	if _, err := m.DB.Exec(ctx, `INSERT INTO ai_requests(id,tenant_id,user_id,kind,principal_kind,principal_id,client,tool,node,title,summary,arguments,turn_id) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		id, tid(ctx), u.ID, in.Kind, p.Kind, p.ID, clip(p.Client, 120), in.Tool, in.Node, title, clip(in.Summary, 6000), args, turn); err != nil {
		return RequestView{}, err
	}
	a, err := m.Approvals.Open(ctx, approvals.Request{WorkspaceID: ws, Kind: ApprovalKind, RunID: id, Key: "ai", SourceID: in.Tool, SourceName: "AI client " + clip(p.Client, 80),
		Title: "AI: " + title, Description: desc, RequireAuth: true, Timeout: 24 * time.Hour, StartedBy: u})
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE ai_requests SET state='failed',error=$2,finished_at=now() WHERE id=$1::uuid`, id, clip(err.Error(), 500))
		return RequestView{}, err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE ai_requests SET approval_id=$2 WHERE id=$1::uuid`, id, a.ID)
	return m.Request(ctx, u.ID, id)
}

// Request reads one of a person's requests.
func (m *Module) Request(ctx context.Context, userID, id string) (RequestView, error) {
	list, err := m.requests(ctx, userID, id, 1)
	if err != nil {
		return RequestView{}, err
	}
	if len(list) == 0 {
		return RequestView{}, errors.New("no such request of yours")
	}
	return list[0], nil
}

func (m *Module) requests(ctx context.Context, userID, id string, limit int) ([]RequestView, error) {
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.kind,r.tool,r.title,r.summary,r.client,COALESCE(u.username,''),
 CASE WHEN r.state='waiting' AND a.state IS NOT NULL AND a.state<>'waiting' THEN a.state WHEN r.state='waiting' AND a.expires_at<now() THEN 'expired' ELSE r.state END,
 r.approval_id,r.result,r.error,r.created_at,r.finished_at
 FROM ai_requests r LEFT JOIN users u ON u.id::text=r.user_id LEFT JOIN approvals a ON a.id::text=r.approval_id AND r.approval_id<>''
 WHERE r.tenant_id=$1 AND ($2='' OR r.user_id=$2) AND ($3='' OR r.id::text=$3) ORDER BY r.created_at DESC LIMIT $4`, tid(ctx), userID, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RequestView{}
	for rows.Next() {
		var v RequestView
		var result []byte
		if err := rows.Scan(&v.ID, &v.Kind, &v.Tool, &v.Title, &v.Summary, &v.Client, &v.Username, &v.State, &v.ApprovalID, &result, &v.Error, &v.CreatedAt, &v.FinishedAt); err != nil {
			return nil, err
		}
		if v.State == "approved" {
			v.State = "running"
		}
		if len(result) > 0 {
			_ = json.Unmarshal(result, &v.Result)
		}
		if v.ApprovalID != "" {
			v.ApprovalURL = m.Issuer(ctx) + "/#Approvals"
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// PermitApproval decides who may answer an AI request: a signed-in person
// who is the one the client acts for, or an administrator. An AI client
// never may.
func (m *Module) PermitApproval(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		return false, "An AI client cannot answer approvals"
	}
	if u.ID == a.StarterID() || u.Role == "admin" {
		return true, ""
	}
	return false, "Only the person the AI client acts for, or an administrator, may answer this"
}

// ApprovalResolved runs an approved request, or records the answer.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	ctx = context.WithoutCancel(ctx)
	state := map[string]string{"rejected": "rejected", "expired": "expired", "cancelled": "cancelled"}[a.State]
	if a.State != "approved" {
		if state == "" {
			state = "cancelled"
		}
		_, _ = m.DB.Exec(ctx, `UPDATE ai_requests SET state=$2,finished_at=now() WHERE id::text=$1 AND state='waiting'`, a.RunID, state)
		return
	}
	var userID, kind, pkind, pid, client, tool, node string
	var args []byte
	tag, err := m.DB.Exec(ctx, `UPDATE ai_requests SET state='running' WHERE id::text=$1 AND tenant_id=$2 AND state='waiting'`, a.RunID, tid(ctx))
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	if err := m.DB.QueryRow(ctx, `SELECT user_id,kind,principal_kind,principal_id,client,tool,node,arguments FROM ai_requests WHERE id::text=$1`, a.RunID).
		Scan(&userID, &kind, &pkind, &pid, &client, &tool, &node, &args); err != nil {
		return
	}
	go m.run(ctx, a.RunID, userID, kind, platform.AIPrincipal{Kind: pkind, ID: pid, UserID: userID, Client: client}, tool, node, args)
}

// run executes an approved request after checking everything again.
func (m *Module) run(ctx context.Context, id, userID, kind string, p platform.AIPrincipal, tool, node string, raw []byte) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	finish := func(state string, result any, msg string) {
		var out any
		if result != nil {
			b, _ := json.Marshal(result)
			if len(b) > 64<<10 {
				b, _ = json.Marshal(map[string]any{"note": "The result was too large to keep; read it in WeManageIt"})
			}
			out = b
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE ai_requests SET state=$2,result=$3,error=$4,finished_at=now() WHERE id::text=$1`, id, state, out, clip(msg, 2000))
	}
	// The client must still be live, with its tier now.
	switch p.Kind {
	case "key":
		err := m.DB.QueryRow(ctx, `SELECT tier FROM ai_access_keys WHERE id::text=$1 AND revoked_at IS NULL AND expires_at>now()`, p.ID).Scan(&p.Tier)
		if err != nil {
			finish("failed", nil, "The AI key was revoked or has expired")
			return
		}
	case "oauth":
		err := m.DB.QueryRow(ctx, `SELECT tier FROM ai_oauth_grants WHERE id::text=$1 AND revoked_at IS NULL AND expires_at>now()`, p.ID).Scan(&p.Tier)
		if err != nil {
			finish("failed", nil, "The AI client's approval was revoked or has expired")
			return
		}
	case "assistant":
		// The built-in assistant: its conversation must still be the
		// person's. The engine below decides the tier's capability again.
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM ai_conversations WHERE id::text=$1 AND user_id=$2`, p.ID, userID).Scan(&n); err != nil || n == 0 {
			finish("failed", nil, "The assistant conversation was cleared")
			return
		}
		p.Tier = kind
	default:
		finish("failed", nil, "Unknown AI client")
		return
	}
	capability := "propose"
	if kind == "act" {
		capability = "act"
	}
	if d := m.Decide(ctx, Question{UserID: userID, Node: node, Capability: capability, Tier: p.Tier}); !d.Allowed {
		finish("failed", nil, "Refused now: "+d.Reason)
		return
	}
	var args map[string]any
	_ = json.Unmarshal(raw, &args)
	out, err := m.Execute(ctx, userID, p, tool, args)
	if err != nil {
		finish("failed", nil, err.Error())
		return
	}
	finish("done", out, "")
}

func (m *Module) listRequests(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	who := platform.CurrentUser(r).ID
	if r.URL.Query().Get("all") == "1" {
		if !realAdmin(r) {
			platform.Error(w, 403, "Only administrators see everyone's AI requests")
			return
		}
		who = ""
	}
	list, err := m.requests(r.Context(), who, "", 200)
	if err != nil {
		platform.Error(w, 500, "Could not read AI requests")
		return
	}
	for i := range list {
		// Results stay with the request's own page and tool.
		list[i].Result = nil
		list[i].Summary = strings.TrimSpace(clip(list[i].Summary, 300))
	}
	platform.JSON(w, 200, list)
}
