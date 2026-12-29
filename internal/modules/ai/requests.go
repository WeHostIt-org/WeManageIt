package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	// Pin is what the request was asked against (an item's ID, workspace
	// and version, or a definition's digest); the approved request runs
	// only if it still matches.
	Pin map[string]any
	// WorkspaceID is the workspace the change belongs to; the default
	// workspace when it belongs to none.
	WorkspaceID string
	// Asks says whether YOLO Mode may run it without a person's answer:
	// AsksNever, AsksScripts, AsksProduction, or in words why it always
	// waits. Empty always waits.
	Asks string
}

// RequestView is a request as tools and pages show it.
type RequestView struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Tool     string `json:"tool"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Client   string `json:"client"`
	Username string `json:"username,omitempty"`
	State    string `json:"state"`
	// Unasked says YOLO Mode ran it without asking.
	Unasked bool `json:"unasked,omitempty"`
	// Why says why it waits even though YOLO Mode was on.
	Why         string     `json:"why,omitempty"`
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

// MaxShown is the longest description an approver is shown, in bytes. A
// request whose arguments would not fit is refused, never cut: the approver
// always sees everything that runs.
const MaxShown = 32000

// Visible makes text safe to show an approver: control, format (zero-width
// and bidirectional), private-use and unusual space characters become
// [U+XXXX], so nothing in a request is invisible or reordered on screen.
func Visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t' || r == ' ':
			b.WriteRune(r)
		case r == utf8.RuneError, unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Co, r),
			unicode.Is(unicode.Zs, r), unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r),
			unicode.Is(unicode.Variation_Selector, r), unicode.Is(unicode.Noncharacter_Code_Point, r),
			r == 0x115F, r == 0x1160, r == 0x3164, r == 0xFFA0, r == 0x2800:
			fmt.Fprintf(&b, "[U+%04X]", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ShownArguments are a request's arguments as the approver reads them: all
// of them, indented, with invisible characters made visible.
func ShownArguments(args map[string]any) string {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(args)
	return Visible(strings.TrimRight(buf.String(), "\n"))
}

// plain is client text for a code block: visible, and with no line that
// could close the block early.
func plain(s string) string {
	lines := strings.Split(Visible(s), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "`") || strings.HasPrefix(l, "~") {
			lines[i] = " " + l
		}
	}
	return strings.Join(lines, "\n")
}

// fenced puts text in a Markdown code block no backtick run inside it can
// close.
func fenced(lang, text string) string {
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	return fence + lang + "\n" + text + "\n" + fence
}

// describe is the Approval's description: who asks, what for, the client's
// summary and every argument the request runs with. ErrTooLarge names the
// limit when it would not fit.
func describe(p platform.AIPrincipal, username string, in RequestInput) (string, error) {
	verb := map[string]string{"propose": "proposes something", "act": "asks to act"}[in.Kind]
	// What the client wrote sits in code blocks, so no Markdown in it can
	// hide or restyle anything.
	desc := fmt.Sprintf("An AI client %s for %s (%s tier) with the tool %s. Everything in the boxes below comes from the client.\n\n**Client:**\n\n%s\n\n**What it says:**\n\n%s\n\n**It runs with exactly these arguments:**\n\n%s",
		verb, username, p.Tier, in.Tool, fenced("text", plain(p.Client)), fenced("text", plain(in.Summary)), fenced("json", ShownArguments(in.Arguments)))
	if len(in.Pin) > 0 {
		desc += "\n\n**Only against this, unchanged:**\n\n" + fenced("json", ShownArguments(in.Pin))
	}
	desc += fmt.Sprintf("\n\nIt runs as %s, with their rights, only once someone approves it here. Only %s or an administrator may approve it.", username, username)
	if len(desc) > MaxShown {
		return "", fmt.Errorf("the request is too large to show its approver in full (%d bytes; the limit is %d bytes): send a smaller change", len(desc), MaxShown)
	}
	return desc, nil
}

func digestText(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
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
	if in.Arguments == nil {
		in.Arguments = map[string]any{}
	}
	if in.Pin == nil {
		in.Pin = map[string]any{}
	}
	desc, err := describe(p, u.Username, in)
	if err != nil {
		return RequestView{}, err
	}
	args, _ := json.Marshal(in.Arguments)
	pin, _ := json.Marshal(in.Pin)
	id := newID()
	ws := in.WorkspaceID
	if ws == "" {
		ws = workspaces.DefaultID
	}
	title := clip(Visible(in.Title), 180)
	yolo, why := "", ""
	if p.Kind == "assistant" && yoloOf(ctx) != "" {
		var policy YoloPolicy
		if yolo, policy = m.yoloID(ctx, u.ID, p.ID); yolo != "" {
			why = policy.asksWhy(in.Asks)
		}
	}
	if yolo != "" && why == "" {
		// Counted only while it is still on: one that ended this moment asks.
		tag, err := m.DB.Exec(ctx, `UPDATE ai_yolo y SET acted=acted+1 WHERE y.id::text=$1 AND `+yoloLive, yolo)
		if err != nil {
			return RequestView{}, err
		}
		if tag.RowsAffected() > 0 {
			if _, err := m.DB.Exec(ctx, `INSERT INTO ai_requests(id,tenant_id,user_id,kind,principal_kind,principal_id,client,tool,node,title,summary,arguments,pin,shown_hash,turn_id,state,unasked)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,'running',true)`,
				id, tid(ctx), u.ID, in.Kind, p.Kind, p.ID, clip(p.Client, 160), in.Tool, in.Node, title, clip(Visible(in.Summary), 6000), args, pin, digestText(desc), turn); err != nil {
				return RequestView{}, err
			}
			// It passes every check an approved request passes, then runs.
			var again, against map[string]any
			_ = json.Unmarshal(args, &again)
			_ = json.Unmarshal(pin, &against)
			m.run(ctx, id, u.ID, in.Kind, p, in.Tool, in.Node, again, against)
			return m.ClientRequest(ctx, p, id)
		}
	} else if yolo != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE ai_yolo SET asked=asked+1 WHERE id::text=$1`, yolo)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO ai_requests(id,tenant_id,user_id,kind,principal_kind,principal_id,client,tool,node,title,summary,arguments,pin,shown_hash,turn_id,why)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		id, tid(ctx), u.ID, in.Kind, p.Kind, p.ID, clip(p.Client, 160), in.Tool, in.Node, title, clip(Visible(in.Summary), 6000), args, pin, digestText(desc), turn, why); err != nil {
		return RequestView{}, err
	}
	a, err := m.Approvals.Open(ctx, approvals.Request{WorkspaceID: ws, Kind: ApprovalKind, RunID: id, Key: "ai", SourceID: in.Tool, SourceName: "AI client " + clip(Visible(p.Client), 120),
		Title: "AI: " + title, Description: desc, RequireAuth: true, Timeout: 24 * time.Hour, StartedBy: u})
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE ai_requests SET state='failed',error=$2,finished_at=now() WHERE id=$1::uuid`, id, clip(err.Error(), 500))
		return RequestView{}, err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE ai_requests SET approval_id=$2 WHERE id=$1::uuid`, id, a.ID)
	return m.ClientRequest(ctx, p, id)
}

// Request reads one of a person's requests.
func (m *Module) Request(ctx context.Context, userID, id string) (RequestView, error) {
	list, err := m.requests(ctx, userID, platform.AIPrincipal{}, id, 1)
	if err != nil {
		return RequestView{}, err
	}
	if len(list) == 0 {
		return RequestView{}, errors.New("no such request of yours")
	}
	return list[0], nil
}

// ClientRequest reads one request the AI client itself made: never another
// client's, even of the same person.
func (m *Module) ClientRequest(ctx context.Context, p platform.AIPrincipal, id string) (RequestView, error) {
	if p.Kind == "" || p.ID == "" || p.UserID == "" {
		return RequestView{}, errors.New("no such request of this client")
	}
	list, err := m.requests(ctx, p.UserID, p, id, 1)
	if err != nil {
		return RequestView{}, err
	}
	if len(list) == 0 {
		return RequestView{}, errors.New("no such request of this client")
	}
	return list[0], nil
}

func (m *Module) requests(ctx context.Context, userID string, p platform.AIPrincipal, id string, limit int) ([]RequestView, error) {
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.kind,r.tool,r.title,r.summary,r.client,COALESCE(u.username,''),
 CASE WHEN r.state='waiting' AND a.state IS NOT NULL AND a.state<>'waiting' THEN a.state WHEN r.state='waiting' AND a.expires_at<now() THEN 'expired' ELSE r.state END,
 r.approval_id,r.result,r.error,r.created_at,r.finished_at,r.unasked,r.why
 FROM ai_requests r LEFT JOIN users u ON u.id::text=r.user_id LEFT JOIN approvals a ON a.id::text=r.approval_id AND r.approval_id<>''
 WHERE r.tenant_id=$1 AND ($2='' OR r.user_id=$2) AND ($3='' OR r.id::text=$3) AND ($5='' OR (r.principal_kind=$5 AND r.principal_id=$6))
 ORDER BY r.created_at DESC LIMIT $4`, tid(ctx), userID, id, limit, p.Kind, p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RequestView{}
	for rows.Next() {
		var v RequestView
		var result []byte
		if err := rows.Scan(&v.ID, &v.Kind, &v.Tool, &v.Title, &v.Summary, &v.Client, &v.Username, &v.State, &v.ApprovalID, &result, &v.Error, &v.CreatedAt, &v.FinishedAt, &v.Unasked, &v.Why); err != nil {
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

// ShownMatches says an approval's description is exactly what the request
// recorded as shown, and holds the arguments the request runs with.
func ShownMatches(description, shownHash string, args map[string]any) bool {
	if shownHash == "" || digestText(description) != shownHash {
		return false
	}
	return strings.Contains(description, fenced("json", ShownArguments(args)))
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
	var userID, kind, pkind, pid, client, tool, node, shown string
	var rawArgs, rawPin []byte
	tag, err := m.DB.Exec(ctx, `UPDATE ai_requests SET state='running' WHERE id::text=$1 AND tenant_id=$2 AND state='waiting'`, a.RunID, tid(ctx))
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	if err := m.DB.QueryRow(ctx, `SELECT user_id,kind,principal_kind,principal_id,client,tool,node,arguments,pin,shown_hash FROM ai_requests WHERE id::text=$1`, a.RunID).
		Scan(&userID, &kind, &pkind, &pid, &client, &tool, &node, &rawArgs, &rawPin, &shown); err != nil {
		return
	}
	var args, pin map[string]any
	_ = json.Unmarshal(rawArgs, &args)
	_ = json.Unmarshal(rawPin, &pin)
	// The approver approved what they were shown: the request runs only if
	// that is exactly what was recorded, with these arguments.
	if a.Kind != ApprovalKind || !ShownMatches(a.Description, shown, args) {
		_, _ = m.DB.Exec(ctx, `UPDATE ai_requests SET state='failed',error=$2,finished_at=now() WHERE id::text=$1`, a.RunID,
			"Refused: what the approver was shown does not match the request; ask again")
		return
	}
	go m.run(ctx, a.RunID, userID, kind, platform.AIPrincipal{Kind: pkind, ID: pid, UserID: userID, Client: client}, tool, node, args, pin)
}

// run executes an approved request after checking everything again.
func (m *Module) run(ctx context.Context, id, userID, kind string, p platform.AIPrincipal, tool, node string, args, pin map[string]any) {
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
	// The client must still be live, with its tier and scopes now.
	switch p.Kind {
	case "key":
		err := m.DB.QueryRow(ctx, `SELECT tier,workspaces,domains,other_areas FROM ai_access_keys WHERE id::text=$1 AND revoked_at IS NULL AND expires_at>now()`, p.ID).
			Scan(&p.Tier, &p.Workspaces, &p.Domains, &p.OtherAreas)
		if err != nil {
			finish("failed", nil, "The AI key was revoked or has expired")
			return
		}
	case "oauth":
		err := m.DB.QueryRow(ctx, `SELECT tier,workspaces,domains,other_areas FROM ai_oauth_grants WHERE id::text=$1 AND revoked_at IS NULL AND expires_at>now()`, p.ID).
			Scan(&p.Tier, &p.Workspaces, &p.Domains, &p.OtherAreas)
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
	// An AI client's person must still hold the rights to connect clients;
	// the built-in assistant needs Use AI, which the engine decides below.
	if msg := m.connectRights(ctx, userID); msg != "" && p.Kind != "assistant" {
		finish("failed", nil, "Refused now: "+msg)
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
	out, err := m.Execute(ctx, userID, p, tool, args, pin)
	if err != nil {
		finish("failed", nil, err.Error())
		return
	}
	finish("done", out, "")
}

// connectRights says why a person's AI clients may not work now: they no
// longer hold Use AI or Connect AI Clients. Their keys and grants are kept
// and work again once the rights return.
func (m *Module) connectRights(ctx context.Context, userID string) string {
	if m.HasRight == nil {
		return ""
	}
	if !m.HasRight(ctx, userID, RightUse) || !m.HasRight(ctx, userID, RightConnect) {
		return "the person no longer holds the Use AI and Connect AI Clients rights; their AI clients work again once they do"
	}
	return ""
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
	list, err := m.requests(r.Context(), who, platform.AIPrincipal{}, "", 200)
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
