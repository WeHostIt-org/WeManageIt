package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Graph Flows' Webhook and Form nodes are served on routes the Flow owns:
// saving the Flow syncs one route per node (SyncManaged), a request starts
// the run at that node, and a sync route answers with what a Respond to
// Webhook node of the run sends, or with the run's result. Forms are
// served below /form: the page is the web app's, its definition comes
// from GET /hooks/forms/<path> and it posts to /form/<path>.

// FlowTriggers is what the flows module does for routes its nodes own.
type FlowTriggers interface {
	// PrepareTrigger prepares a run of a Flow that starts at a trigger
	// node with the request (see request).
	PrepareTrigger(ctx context.Context, flowID, nodeID string, req map[string]any) (Starter, error)
	// TriggerItem is the item a request gives a trigger node, for test
	// events.
	TriggerItem(ctx context.Context, flowID, nodeID string, req map[string]any) (map[string]any, error)
	// Response is what a Respond to Webhook node of a run sent, if one did.
	Response(ctx context.Context, job string) (*Response, bool)
	// Form describes a Form node's form for its page.
	Form(ctx context.Context, flowID, nodeID string) (map[string]any, error)
	// Chat describes a Chat node's chat for its page and widget.
	Chat(ctx context.Context, flowID, nodeID string) (map[string]any, error)
}

// Response is an HTTP response a Flow run sends its caller.
type Response struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"body"`
}

// ManagedRoute is a route a graph Flow's Webhook or Form node owns.
type ManagedRoute struct {
	NodeID string
	// Name is the node's name, shown with the Flow's.
	Name string
	// Surface is r, form or chat.
	Surface string
	Method  string
	Path    string
	// Auth is none, token, signature or user.
	Auth string
	// Mode is async (answer with Reply at once) or sync (wait for a
	// Respond to Webhook node or the result, up to TimeoutSeconds).
	Mode           string
	TimeoutSeconds int
	// Reply is the async answer: {status} for a webhook, {message} or
	// {redirect} for a form.
	Reply   map[string]any
	Enabled bool
}

// CleanPath checks a route path as saving a route does.
func CleanPath(p string) (string, error) { return cleanPath(p, false) }

// ErrPathTaken says another route answers a managed route's method and
// path.
type ErrPathTaken struct{ Node, Method, Path, Route string }

func (e *ErrPathTaken) Error() string {
	return fmt.Sprintf("%s: the route %s already answers %s %s", e.Node, e.Route, e.Method, e.Path)
}

// SyncManaged makes a Flow's managed routes the ones it wants, in the
// Flow's save transaction: new nodes get routes, changed ones are updated
// (keeping their IDs, tokens and secrets) and removed nodes' routes go.
func (m *Module) SyncManaged(ctx context.Context, tx pgx.Tx, flowID, workspaceID, flowName, ownerID string, want []ManagedRoute) error {
	keep := []string{}
	for _, mr := range want {
		path, err := cleanPath(mr.Path, false)
		if err != nil {
			return fmt.Errorf("%s: %w", mr.Name, err)
		}
		if mr.Surface == "" {
			mr.Surface = "r"
		}
		if mr.TimeoutSeconds < 1 || mr.TimeoutSeconds > 300 {
			mr.TimeoutSeconds = 60
		}
		var clash string
		err = tx.QueryRow(ctx, `SELECT name FROM http_routes WHERE surface=$1 AND regexp_replace(lower(path),':[a-z0-9_]+',':','g')=regexp_replace(lower($2),':[a-z0-9_]+',':','g') AND (method=$3 OR method='ANY' OR $3='ANY')
 AND NOT (flow_id::text=$4 AND node_id=$5) LIMIT 1`, mr.Surface, path, mr.Method, flowID, mr.NodeID).Scan(&clash)
		if err == nil {
			return &ErrPathTaken{Node: mr.Name, Method: mr.Method, Path: map[string]string{"r": "/r", "form": "/form", "chat": "/chat"}[mr.Surface] + path, Route: clash}
		}
		name := flowName + ": " + mr.Name
		if utf8.RuneCountInString(name) > 80 {
			name = string([]rune(name)[:79]) + "…"
		}
		reply, _ := json.Marshal(mr.Reply)
		_, err = tx.Exec(ctx, `INSERT INTO http_routes(id,workspace_id,name,description,method,path,kind,flow_id,mode,auth,timeout_seconds,enabled,owner_id,node_id,surface,reply)
 VALUES($1,$2,$3,'Served for a node of this Flow; change it in the Flow.',$4,$5,'run',$6,$7,$8,$9,$10,$11,$12,$13,$14)
 ON CONFLICT (flow_id,node_id) WHERE node_id<>'' DO UPDATE SET workspace_id=EXCLUDED.workspace_id,name=EXCLUDED.name,method=EXCLUDED.method,path=EXCLUDED.path,
 mode=EXCLUDED.mode,auth=EXCLUDED.auth,timeout_seconds=EXCLUDED.timeout_seconds,enabled=EXCLUDED.enabled,owner_id=EXCLUDED.owner_id,surface=EXCLUDED.surface,
 reply=EXCLUDED.reply,version=http_routes.version+1,updated_at=now()`,
			platform.ID(), workspaceID, name, mr.Method, path, flowID, mr.Mode, mr.Auth, mr.TimeoutSeconds, mr.Enabled, ownerID, mr.NodeID, mr.Surface, reply)
		if err != nil {
			return fmt.Errorf("%s: could not save its route: %w", mr.Name, err)
		}
		keep = append(keep, mr.NodeID)
	}
	_, err := tx.Exec(ctx, `DELETE FROM http_routes WHERE flow_id::text=$1 AND node_id<>'' AND NOT node_id=ANY($2)`, flowID, keep)
	return err
}

// RemoveManaged removes a Flow's managed routes, when the Flow is deleted.
func (m *Module) RemoveManaged(ctx context.Context, tx pgx.Tx, flowID string) error {
	_, err := tx.Exec(ctx, `DELETE FROM http_routes WHERE flow_id::text=$1 AND node_id<>''`, flowID)
	return err
}

// Managed is the address of a Flow node's route below Core's own, and
// whether requests to it can be signed.
func (m *Module) Managed(ctx context.Context, flowID, nodeID string) (path string, secret bool, err error) {
	err = m.DB.QueryRow(ctx, `SELECT '/'||surface||path,secret<>'' FROM http_routes WHERE flow_id::text=$1 AND node_id=$2 AND node_id<>''`, flowID, nodeID).Scan(&path, &secret)
	return
}

// RotateManaged replaces the signing secret of a Flow node's route and
// returns it once.
func (m *Module) RotateManaged(ctx context.Context, flowID, nodeID string) (string, error) {
	s := secret("whsec_")
	tag, err := m.DB.Exec(ctx, `UPDATE http_routes SET secret=$3,updated_at=now() WHERE flow_id::text=$1 AND node_id=$2 AND node_id<>''`, flowID, nodeID, m.Vault.Seal(s))
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	return s, err
}

// managed refuses changes to a route a Flow owns.
func (m *Module) managed(w http.ResponseWriter, r *http.Request, id string) bool {
	var node, flow string
	if m.DB.QueryRow(r.Context(), `SELECT r.node_id,COALESCE(f.name,'') FROM http_routes r LEFT JOIN flows f ON f.id=r.flow_id WHERE r.id::text=$1`, id).Scan(&node, &flow) == nil && node != "" {
		platform.Error(w, 409, "This route belongs to a node of the Flow "+flow+"; change it in the Flow")
		return true
	}
	return false
}

// runTrigger starts a managed route's run at its node and answers.
func (m *Module) runTrigger(w http.ResponseWriter, r *http.Request, route Route, params map[string]string, body []byte) {
	if m.Flows == nil {
		platform.Error(w, 503, "Flows are unavailable")
		return
	}
	u, err := m.owner(r.Context(), route)
	if err != nil {
		platform.Error(w, 503, err.Error())
		return
	}
	req := request(r, params, body, true)
	if tooManyFiles(req) {
		platform.Error(w, 413, fmt.Sprintf("Send at most %d files", maxUploadFiles))
		return
	}
	starter, err := m.Flows.PrepareTrigger(r.Context(), route.FlowID, route.NodeID, req)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Could not start the run")
		return
	}
	defer tx.Rollback(r.Context())
	job, ref, err := starter(r.Context(), tx, u, true)
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		m.failed(w, err)
		return
	}
	if route.Mode != "sync" {
		reply := map[string]any{}
		_ = json.Unmarshal(route.reply, &reply)
		status := 202
		if s, ok := reply["status"].(float64); ok && s >= 200 && s <= 299 {
			status = int(s)
		}
		delete(reply, "status")
		reply["flowRunId"], reply["jobId"] = strings.TrimPrefix(ref, "flow:"), job
		platform.JSON(w, status, reply)
		return
	}
	m.respondTrigger(w, r, route, job, ref)
}

// respondTrigger waits for a sync managed route's run: what a Respond to
// Webhook node sends as soon as it sends it, else the run's result.
func (m *Module) respondTrigger(w http.ResponseWriter, r *http.Request, route Route, job, ref string) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(route.TimeoutSeconds)*time.Second)
	defer cancel()
	for {
		if resp, ok := m.Flows.Response(ctx, job); ok {
			writeResponse(w, resp)
			return
		}
		if state, _, _ := m.Outcome(ctx, ref); state != "" {
			// A response sent just before the end wins.
			if resp, ok := m.Flows.Response(ctx, job); ok {
				writeResponse(w, resp)
				return
			}
			m.respond(w, r, route, job, ref)
			return
		}
		select {
		case <-ctx.Done():
			accepted(w, job, ref)
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// writeResponse sends a run's response, with only the headers routes
// allow and the sandbox always on.
func writeResponse(w http.ResponseWriter, resp *Response) {
	status := resp.Status
	if status < 100 || status > 599 {
		status = 200
	}
	for k, v := range resp.Headers {
		if rawHeader(k) && !strings.ContainsAny(v, "\r\n") {
			w.Header().Set(k, v)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	sandbox(w.Header(), rawPolicy)
	w.WriteHeader(status)
	_, _ = w.Write(resp.Body)
}

// Forms.

// formRoute finds the enabled form route for a path below /form.
func (m *Module) formRoute(w http.ResponseWriter, r *http.Request) (Route, map[string]string, bool) {
	route, params, _, ok := m.match(r.Context(), "form", "POST", "/"+r.PathValue("path"))
	if !ok || m.Flows == nil {
		platform.Error(w, 404, "This form is not available")
		return Route{}, nil, false
	}
	return route, params, true
}

// formInfo answers GET /hooks/forms/<path>: the form, for its page.
func (m *Module) formInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	route, _, ok := m.formRoute(w, r)
	if !ok {
		return
	}
	info, err := m.Flows.Form(r.Context(), route.FlowID, route.NodeID)
	if err != nil {
		platform.Error(w, 404, "This form is not available")
		return
	}
	info["signIn"] = route.Auth == "user"
	platform.JSON(w, 200, info)
}

// formSubmit answers POST /form/<path>: the run starts with the fields.
func (m *Module) formSubmit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	sandbox(w.Header(), rawPolicy)
	route, params, ok := m.formRoute(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("test") == "1" {
		m.testSubmission(w, r, route, params)
		return
	}
	release, _, ok := m.limits.acquire(route.ID, route.RateLimit, route.MaxConcurrent, time.Now())
	if !ok {
		platform.Error(w, 429, "Too many submissions; try again shortly")
		return
	}
	defer release()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit(route, r)))
	if err != nil {
		platform.Error(w, 413, "Send a form of up to 1 MiB, or files of up to 32 MiB in all")
		return
	}
	m.gate(w, r, route, body, func(w http.ResponseWriter, r *http.Request) {
		m.runTrigger(w, r, route, params, body)
	})
}

// Test events: the Builder listens on a Webhook node for two minutes, and
// the first request to /r/test/<path> is kept for it to pin.

const listenFor = 2 * time.Minute

// nodeRoute finds the route a node of a Flow owns.
func (m *Module) nodeRoute(ctx context.Context, flowID, nodeID string) (Route, error) {
	return scanRoute(m.DB.QueryRow(ctx, `SELECT `+routeColumns+` FROM http_routes r JOIN users u ON u.id=r.owner_id WHERE r.flow_id::text=$1 AND r.node_id=$2`, flowID, nodeID))
}

// Listen is a node's test listening.
type Listen struct {
	Listening bool           `json:"listening"`
	ExpiresAt *time.Time     `json:"expiresAt"`
	TestURL   string         `json:"testUrl"`
	Item      map[string]any `json:"item"`
}

func (m *Module) listen(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	route, err := m.nodeRoute(r.Context(), r.PathValue("id"), r.PathValue("node"))
	if err != nil {
		platform.Error(w, 404, "Save the Flow first: the node has no route yet")
		return
	}
	if route.Surface != "r" && route.Surface != "form" {
		platform.Error(w, 400, "Test events are for Webhook and Form nodes; test a Chat node with Test Chat")
		return
	}
	if r.Method == "POST" {
		if _, err := m.DB.Exec(r.Context(), `INSERT INTO http_route_listens(route_id,expires_at) VALUES($1,now()+$2::interval)
 ON CONFLICT (route_id) DO UPDATE SET expires_at=EXCLUDED.expires_at,item=NULL,received_at=NULL`, route.ID, fmt.Sprintf("%d seconds", int(listenFor.Seconds()))); err != nil {
			platform.Error(w, 500, "Could not listen for a test event")
			return
		}
		platform.Audit(m.DB, r, "route.listen", route.ID, "success")
		platform.Audit(m.DB, r, "flow.node.listen", route.FlowID+"/"+route.NodeID, "success")
	}
	out := Listen{TestURL: "/r/test" + route.Path}
	if route.Surface == "form" {
		out.TestURL = "/form" + route.Path + "?test=1"
	}
	var item []byte
	if m.DB.QueryRow(r.Context(), `SELECT expires_at,item FROM http_route_listens WHERE route_id=$1`, route.ID).Scan(&out.ExpiresAt, &item) == nil {
		out.Listening = item == nil && out.ExpiresAt.After(time.Now())
		_ = json.Unmarshal(item, &out.Item)
	}
	platform.JSON(w, 200, out)
}

// testEvent keeps a request to /r/test/<path> for a listening node; false
// when no node listens there.
func (m *Module) testEvent(w http.ResponseWriter, r *http.Request) bool {
	if m.Flows == nil {
		return false
	}
	path := strings.TrimPrefix(r.URL.EscapedPath(), "/r/test")
	route, params, _, ok := m.match(r.Context(), "r", r.Method, path)
	if !ok || route.NodeID == "" {
		return false
	}
	var listening bool
	if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM http_route_listens WHERE route_id=$1 AND item IS NULL AND expires_at>now())`, route.ID).Scan(&listening) != nil || !listening {
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		platform.Error(w, 413, "Send a body of up to 1 MiB")
		return true
	}
	m.keepTestEvent(w, r, route, params, body, "Test event received; it is pinned in the Builder, and no run started")
	return true
}

// testSubmission keeps a form's test submission (POST /form/<path>?test=1)
// for its listening node; no run starts.
func (m *Module) testSubmission(w http.ResponseWriter, r *http.Request, route Route, params map[string]string) {
	var listening bool
	if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM http_route_listens WHERE route_id=$1 AND item IS NULL AND expires_at>now())`, route.ID).Scan(&listening) != nil || !listening {
		platform.Error(w, 409, "Nothing is listening for a test submission; choose Open Test Form in the Builder")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		platform.Error(w, 413, "Send a form of up to 1 MiB")
		return
	}
	m.keepTestEvent(w, r, route, params, body, "Test submission received; it is pinned in the Builder, and no run started")
}

// keepTestEvent keeps the item a request gives a listening node, behind
// the route's authentication.
func (m *Module) keepTestEvent(w http.ResponseWriter, r *http.Request, route Route, params map[string]string, body []byte, done string) {
	m.gate(w, r, route, body, func(w http.ResponseWriter, r *http.Request) {
		item, err := m.Flows.TriggerItem(r.Context(), route.FlowID, route.NodeID, request(r, params, body, true))
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		raw, _ := json.Marshal(item)
		tag, err := m.DB.Exec(r.Context(), `UPDATE http_route_listens SET item=$2,received_at=now() WHERE route_id=$1 AND item IS NULL AND expires_at>now()`, route.ID, raw)
		if err != nil || tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The test event was already received")
			return
		}
		platform.JSON(w, 200, map[string]string{"message": done})
	})
}
