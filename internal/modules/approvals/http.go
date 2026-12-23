package approvals

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/approvals", m.list)
	private.HandleFunc("GET /api/approvals/settings", m.getSettings)
	private.HandleFunc("PUT /api/approvals/settings", m.saveSettings)
	private.HandleFunc("GET /api/approvals/{id}", m.get)
	private.HandleFunc("POST /api/approvals/{id}/approve", m.approve)
	private.HandleFunc("POST /api/approvals/{id}/reject", m.reject)
	public.HandleFunc("GET /hooks/approvals/{kind}/{run}/{key}", m.publicGet)
	public.HandleFunc("POST /hooks/approvals/{kind}/{run}/{key}/resume", m.publicResume)
	public.HandleFunc("POST /hooks/approvals/{kind}/{run}/{key}/cancel", m.publicCancel)
}

// list returns approvals in the workspaces the caller can see: waiting
// ones by default, or all recent ones with state=all; run filters by run.
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ctx := context.WithValue(r.Context(), authorizationKey{}, notBrowser(r))
	out, err := m.Visible(ctx, workspaces.Caller(ctx), q.Get("workspace"), q.Get("state"), q.Get("run"))
	if err != nil {
		platform.Error(w, 500, "Could not load approvals")
		return
	}
	platform.JSON(w, 200, out)
}

// Visible returns the approvals u can see, newest first, with whether u may
// answer each: waiting ones unless state is "all"; workspace and run filter
// when set.
func (m *Module) Visible(ctx context.Context, u platform.User, workspace, state, run string) ([]Approval, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM approvals a
 WHERE (CASE WHEN a.kind='ai' THEN ($1='admin' OR a.started_by::text=$2)
 ELSE ($1='admin' OR EXISTS(SELECT 1 FROM workspace_members wm WHERE wm.workspace_id=a.workspace_id AND wm.user_id::text=$2) OR (a.kind='incident' AND $1='operator')) END)
 AND ($3='' OR a.workspace_id::text=$3) AND ($4='all' OR (a.state='waiting' AND a.expires_at>=now())) AND ($5='' OR a.run_id=$5)
 ORDER BY a.created_at DESC LIMIT 200`, u.Role, u.ID, workspace, state, run)
	if err != nil {
		return nil, err
	}
	out := []Approval{}
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, a)
	}
	rows.Close()
	kept := out[:0]
	person := m.isPerson(ctx, ctx.Value(authorizationKey{}) == true)
	for _, a := range out {
		if m.hidden(ctx, a, u) {
			continue
		}
		a.CanRespond, a.Why = m.permit(ctx, a, u)
		if why := m.machineRefusal(ctx, a, person); a.CanRespond && why != "" {
			a.CanRespond, a.Why = false, why
		}
		a.SoleAdmin = a.byStarter(u)
		kept = append(kept, a)
	}
	return kept, nil
}

// authorizationKey marks a request that notBrowser reports, for isPerson.
type authorizationKey struct{}

// notBrowser reports a request that is not a person's own from a browser
// or the desktop client: one with an Authorization header (an API key or a
// token), or one Core makes in process for a Flow, a Docs block, a plugin,
// MCP or the like (addressed to http://core). Such requests answer only
// what the approval's kind lets them.
func notBrowser(r *http.Request) bool {
	return r.Header.Get("Authorization") != "" || r.Host == "core"
}

// hidden reports an approval of a run whose item (a Flow, or a workflow's
// or host script's Action) u may not read, such as one in a restricted
// folder (L-18).
func (m *Module) hidden(ctx context.Context, a Approval, u platform.User) bool {
	if k, ok := m.kinds[a.Kind]; ok && k.Hidden != nil {
		return k.Hidden(ctx, a, u)
	}
	kind := map[string]string{"flow": "flow", "workflow": "action", "hostscript": "action"}[a.Kind]
	if u.Role == "admin" || kind == "" || a.SourceID == "" {
		return false
	}
	level, found := workspaces.ItemLevel(ctx, m.DB, u, kind, a.SourceID)
	if !found && kind == "action" {
		// A Flow's inline script names the Flow.
		level, found = workspaces.ItemLevel(ctx, m.DB, u, "flow", a.SourceID)
	}
	return found && level < 1
}

// load reads an approval the caller can see.
func (m *Module) load(w http.ResponseWriter, r *http.Request) (Approval, bool) {
	a, err := m.ByID(r.Context(), r.PathValue("id"))
	// Who may see and answer it goes by the caller's own role, never one
	// raised for this request.
	u := workspaces.Caller(r.Context())
	// Incident proposals are answered by operators and administrators,
	// whatever their workspaces (their roles are on the approval).
	// An AI client's request is answered by the person it acts for (or an
	// administrator), whatever their workspaces.
	// An AI client's request is seen only by the person it acts for and
	// administrators: never by other members of its workspace.
	if err == nil && a.Kind == "ai" && u.Role != "admin" && a.startedID != u.ID {
		err = pgx.ErrNoRows
	}
	if err == nil && u.Role != "admin" && !(a.Kind == "incident" && u.Role == "operator") && !(a.Kind == "ai" && a.startedID == u.ID) {
		var member bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2)`, a.WorkspaceID, u.ID).Scan(&member)
		if !member || m.hidden(r.Context(), a, u) {
			err = pgx.ErrNoRows
		}
	} else if err == nil && m.kinds[a.Kind].Hidden != nil && m.hidden(r.Context(), a, u) {
		// A kind's own check holds for administrators too.
		err = pgx.ErrNoRows
	}
	if err != nil {
		platform.Error(w, 404, "Approval not found")
		return a, false
	}
	a.CanRespond, a.Why = m.permit(r.Context(), a, u)
	if why := m.machineRefusal(r.Context(), a, m.isPerson(r.Context(), notBrowser(r))); a.CanRespond && why != "" {
		a.CanRespond, a.Why = false, why
	}
	a.SoleAdmin = a.byStarter(u)
	return a, true
}

// byStarter reports that u may answer a although they asked for it, which
// only the only administrator may (soleMay).
func (a Approval) byStarter(u platform.User) bool {
	return a.CanRespond && a.DisallowSelf && a.startedID != "" && a.startedID == u.ID
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if a, ok := m.load(w, r); ok {
		// Links carry the run's token; an approval that needs a signed-in
		// answer does not hand them out.
		if a.tokenAnswers() {
			if u, err := m.URLs(r.Context(), a.Kind, a.RunID, a.Key); err == nil {
				a.URLs = &u
			}
		}
		platform.JSON(w, 200, a)
	}
}

type ApproveInput struct {
	Payload map[string]any `json:"payload"`
	// Reason is why the only administrator approves their own request
	// (soleAdmin on the approval); it is kept and audited.
	Reason string `json:"reason,omitempty"`
}

type RejectInput struct {
	Message string `json:"message"`
}

func (m *Module) approve(w http.ResponseWriter, r *http.Request) {
	a, ok := m.load(w, r)
	if !ok {
		return
	}
	var in ApproveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// Only a person in a browser session approves, unless the kind (or an
	// open workflow or Flow approval) allows API keys and tokens.
	if ok, why := m.permit(r.Context(), a, workspaces.Caller(r.Context())); !ok {
		status := 403
		if a.State != "waiting" {
			status = 409
		}
		platform.Error(w, status, why)
		return
	}
	if why := m.machineRefusal(r.Context(), a, m.isPerson(r.Context(), notBrowser(r))); why != "" {
		platform.Error(w, 403, why)
		return
	}
	// The only administrator answers their own request in person, with a
	// reason and a recent sign-in, whatever the kind allows otherwise.
	reason := ""
	if a.SoleAdmin {
		if !m.isPerson(r.Context(), notBrowser(r)) {
			platform.Error(w, 403, "Approve in the app, signed in as yourself: API keys and tokens cannot approve this")
			return
		}
		var ok bool
		if reason, ok = goodReason(in.Reason); !ok {
			platform.Error(w, 400, reasonNeeded)
			return
		}
	}
	// Every kind but workflow and Flow approvals needs a recent sign-in to
	// approve, unless it says why not.
	if m.needsStepUp(a) || a.SoleAdmin {
		if m.StepUp == nil {
			platform.Error(w, 503, "Step-up is unavailable, so this approval cannot be given")
			return
		}
		if !m.StepUp(w, r) {
			return
		}
	}
	if a.SoleAdmin {
		m.answer(w, r, a, true, in.Payload, "Approved by the only administrator, who asked for it: "+reason)
		return
	}
	m.answer(w, r, a, true, in.Payload, "")
}

func (m *Module) reject(w http.ResponseWriter, r *http.Request) {
	a, ok := m.load(w, r)
	if !ok {
		return
	}
	var in RejectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// Rejecting needs a person too, as approving does (an API key, a run
	// or plugin token or an AI client is refused wherever it could not
	// approve), but no recent sign-in: saying no starts nothing.
	if ok, why := m.permit(r.Context(), a, workspaces.Caller(r.Context())); !ok {
		status := 403
		if a.State != "waiting" {
			status = 409
		}
		platform.Error(w, status, why)
		return
	}
	if why := m.machineRefusal(r.Context(), a, m.isPerson(r.Context(), notBrowser(r))); why != "" {
		platform.Error(w, 403, strings.Replace(why, "cannot approve this", "cannot answer this", 1))
		return
	}
	m.answer(w, r, a, false, nil, in.Message)
}

// answer resolves an approval for a signed-in user.
func (m *Module) answer(w http.ResponseWriter, r *http.Request, a Approval, approve bool, payload map[string]any, message string) {
	u := platform.CurrentUser(r)
	if ok, why := m.permit(r.Context(), a, workspaces.Caller(r.Context())); !ok {
		status := 403
		if a.State != "waiting" {
			status = 409
		}
		platform.Error(w, status, why)
		return
	}
	out, err := m.respond(r.Context(), a, approve, payload, message, u.Username)
	if !m.written(w, err) {
		return
	}
	if a.SoleAdmin && approve {
		_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "approval.approved", out.ID, "success; approved their own request as the only administrator",
			map[string]any{"onlyAdministrator": true, "message": message, "title": out.Title, "kind": out.Kind}))
		m.announce(r.Context(), "approvals.sole:"+out.ID, "An administrator approved their own request",
			u.Username+" is the only administrator and approved what they asked for: "+out.Title+". "+message, map[string]string{"user": u.Username, "approval": out.ID})
	} else {
		platform.Audit(m.DB, r, "approval."+out.State, out.ID, "success")
	}
	out.CanRespond = false
	platform.JSON(w, 200, out)
}

func (m *Module) written(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, errChanged):
		platform.Error(w, 409, err.Error())
	case errors.Is(err, errForbidden):
		platform.Error(w, 403, "You may not respond to this approval")
	case err != nil:
		platform.Error(w, 400, err.Error())
	default:
		return true
	}
	return false
}

// PublicApproval is what a resume link shows before anyone signs in.
type PublicApproval struct {
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	SourceName  string          `json:"sourceName"`
	Form        json.RawMessage `json:"form,omitempty"`
	State       string          `json:"state"`
	StartedBy   string          `json:"startedBy"`
	ExpiresAt   time.Time       `json:"expiresAt"`
	// SignIn reports that only signed-in members may respond.
	SignIn    bool   `json:"signIn"`
	Responder string `json:"responder,omitempty"`
}

// tokenLoad reads the approval a resume link names, checking its token.
func (m *Module) tokenLoad(w http.ResponseWriter, r *http.Request) (Approval, bool) {
	w.Header().Set("Cache-Control", "no-store")
	a, err := m.Get(r.Context(), r.PathValue("kind"), r.PathValue("run"), r.PathValue("key"))
	if err != nil || !m.tokenValid(r.Context(), a, r.URL.Query().Get("token")) {
		platform.Error(w, 404, "This approval link is not valid, or the run is not waiting for it yet")
		return a, false
	}
	return a, true
}

func (m *Module) publicGet(w http.ResponseWriter, r *http.Request) {
	a, ok := m.tokenLoad(w, r)
	if !ok {
		return
	}
	platform.JSON(w, 200, PublicApproval{ID: a.ID, Title: a.Title, Description: a.Description, SourceName: a.SourceName, Form: a.Form, State: a.State,
		StartedBy: a.StartedBy, ExpiresAt: a.ExpiresAt, SignIn: a.RequireAuth || a.DisallowSelf || len(a.Groups) > 0, Responder: a.Responder})
}

// publicResume approves through a resume link: the body (a JSON object,
// or empty) is the response.
func (m *Module) publicResume(w http.ResponseWriter, r *http.Request) {
	m.publicAnswer(w, r, true)
}

func (m *Module) publicCancel(w http.ResponseWriter, r *http.Request) {
	m.publicAnswer(w, r, false)
}

func (m *Module) publicAnswer(w http.ResponseWriter, r *http.Request, approve bool) {
	a, ok := m.tokenLoad(w, r)
	if !ok {
		return
	}
	if ok, why := m.permit(r.Context(), a, platform.User{}); !ok {
		status := 403
		if a.State != "waiting" {
			status = 409
		}
		platform.Error(w, status, why)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		platform.Error(w, 413, "Send a body of up to 1 MiB")
		return
	}
	payload := map[string]any{}
	message := ""
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &payload); err != nil {
			platform.Error(w, 400, "Send a JSON object, or no body")
			return
		}
	}
	if !approve {
		message, _ = payload["message"].(string)
	}
	out, err := m.respond(r.Context(), a, approve, payload, message, "")
	if !m.written(w, err) {
		return
	}
	audit(m, "approval."+out.State, out.ID)
	platform.JSON(w, 200, map[string]string{"state": out.State})
}

func audit(m *Module, action, resource string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('resume link',$1,$2,'success')`, action, resource)
}
