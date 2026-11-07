// Package routes serves HTTP routes that run Actions and Flows or serve
// static files, webhook endpoints for each Action and Flow, scoped webhook
// tokens, and server-sent event streams of runs.
package routes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE http_routes(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id),name text NOT NULL,description text NOT NULL DEFAULT '',
 method text NOT NULL CHECK(method IN ('GET','POST','PUT','PATCH','DELETE','ANY')),path text NOT NULL,kind text NOT NULL CHECK(kind IN ('run','static')),
 action_id uuid REFERENCES actions(id),flow_id uuid REFERENCES flows(id),mode text NOT NULL DEFAULT 'async' CHECK(mode IN ('async','sync','stream')),
 auth text NOT NULL DEFAULT 'token' CHECK(auth IN ('none','token','signature','user')),secret text NOT NULL DEFAULT '',
 preprocessor_id uuid REFERENCES actions(id),request_arg text NOT NULL DEFAULT '',raw_response boolean NOT NULL DEFAULT false,
 timeout_seconds integer NOT NULL DEFAULT 60 CHECK(timeout_seconds BETWEEN 1 AND 300),enabled boolean NOT NULL DEFAULT true,
 version integer NOT NULL DEFAULT 1,owner_id uuid NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK(kind='static' OR num_nonnulls(action_id,flow_id)=1));
CREATE UNIQUE INDEX http_routes_path ON http_routes(method,lower(path));
CREATE INDEX http_routes_workspace ON http_routes(workspace_id);
CREATE TABLE http_route_files(route_id uuid NOT NULL REFERENCES http_routes(id) ON DELETE CASCADE,path text NOT NULL,content_type text NOT NULL,
 data bytea NOT NULL,PRIMARY KEY(route_id,path));
CREATE TABLE webhook_tokens(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,name text NOT NULL,
 digest text NOT NULL UNIQUE,scopes text[] NOT NULL,expires_at timestamptz,last_used timestamptz,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
INSERT INTO module_migrations VALUES('routes',1);`

// schemaHardening (version 2) adds timestamped signatures with delivery
// IDs (existing signed routes keep the legacy body signature, flagged
// insecure), per-route rate and concurrency limits, and binds webhook
// tokens to their creator's account. A token is bound only to an account
// that already existed when it was made, so one whose username was since
// given to someone else stops working instead of running as them.
const schemaHardening = `
ALTER TABLE http_routes ADD COLUMN legacy_signature boolean NOT NULL DEFAULT false;
UPDATE http_routes SET legacy_signature=true WHERE auth='signature';
ALTER TABLE http_routes ADD COLUMN rate_limit integer NOT NULL DEFAULT 120 CHECK(rate_limit BETWEEN 0 AND 100000);
ALTER TABLE http_routes ADD COLUMN max_concurrent integer NOT NULL DEFAULT 10 CHECK(max_concurrent BETWEEN 0 AND 1000);
CREATE TABLE http_route_deliveries(route_id uuid NOT NULL REFERENCES http_routes(id) ON DELETE CASCADE,delivery text NOT NULL,
 received_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(route_id,delivery));
ALTER TABLE webhook_tokens ADD COLUMN created_by_id uuid REFERENCES users(id) ON DELETE CASCADE;
UPDATE webhook_tokens t SET created_by_id=u.id FROM users u WHERE u.username=t.created_by AND u.created_at<=t.created_at;
INSERT INTO module_migrations VALUES('routes',2);`

// schemaFlowNodes (version 3) lets a graph Flow's Webhook and Form nodes
// own routes: node_id is the trigger a request starts the run at, surface
// whether it is served below /r or /form, reply the answer a route that
// does not wait gives, and http_route_listens the test events the Builder
// listens for.
const schemaFlowNodes = `
ALTER TABLE http_routes ADD COLUMN node_id text NOT NULL DEFAULT '';
ALTER TABLE http_routes ADD COLUMN surface text NOT NULL DEFAULT 'r' CHECK(surface IN ('r','form'));
ALTER TABLE http_routes ADD COLUMN reply jsonb;
DROP INDEX http_routes_path;
CREATE UNIQUE INDEX http_routes_path ON http_routes(surface,method,lower(path));
CREATE UNIQUE INDEX http_routes_node ON http_routes(flow_id,node_id) WHERE node_id<>'';
CREATE TABLE http_route_listens(route_id uuid PRIMARY KEY REFERENCES http_routes(id) ON DELETE CASCADE,expires_at timestamptz NOT NULL,
 item jsonb,received_at timestamptz);
INSERT INTO module_migrations VALUES('routes',3);`

// schemaChat (version 4) lets Chat nodes own routes, served below /chat,
// and keeps a public chat's token as its SHA-256 digest.
const schemaChat = `
ALTER TABLE http_routes DROP CONSTRAINT IF EXISTS http_routes_surface_check;
ALTER TABLE http_routes ADD CONSTRAINT http_routes_surface_check CHECK(surface IN ('r','form','chat'));
ALTER TABLE http_routes ADD COLUMN chat_token text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('routes',4);`

// Route is an HTTP route: a method and path under /r that runs an Action
// or Flow, or serves static files.
type Route struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Method is GET, POST, PUT, PATCH, DELETE or ANY.
	Method string `json:"method"`
	// Path is matched below /r; segments starting with a colon are
	// parameters (/orders/:id). Static routes serve files below it.
	Path string `json:"path"`
	// Kind is run or static.
	Kind     string `json:"kind"`
	ActionID string `json:"actionId"`
	FlowID   string `json:"flowId"`
	// Mode is async (202 with the run), sync (the result) or stream
	// (server-sent events of the run's output and result).
	Mode string `json:"mode"`
	// Auth is none, token (a webhook token scoped to the route), signature
	// (an HMAC-SHA256 of the body) or user (a signed-in user or API key).
	Auth      string `json:"auth"`
	HasSecret bool   `json:"hasSecret"`
	// PreprocessorID is an Action that receives the request and returns
	// the arguments.
	PreprocessorID string `json:"preprocessorId"`
	// RequestArg passes the whole request as this argument instead of
	// merging its query, path parameters and body into the arguments.
	RequestArg string `json:"requestArg"`
	// RawResponse lets a sync route's result set the response: {status,
	// headers, body}.
	RawResponse    bool `json:"rawResponse"`
	TimeoutSeconds int  `json:"timeoutSeconds"`
	// LegacySignature (insecure) accepts an HMAC of the body alone, which
	// can be replayed and leaves the query and path unsigned.
	LegacySignature bool `json:"legacySignature"`
	// RateLimit is the requests a minute the route accepts, and
	// MaxConcurrent the requests it serves at once, per Core replica; 0
	// is no limit.
	RateLimit     int       `json:"rateLimit"`
	MaxConcurrent int       `json:"maxConcurrent"`
	Enabled       bool      `json:"enabled"`
	Version       int       `json:"version"`
	Owner         string    `json:"owner"`
	Files         int       `json:"files"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	// NodeID is the Webhook or Form node of FlowID that owns the route;
	// such routes change with their Flow, not here. Surface is r (below
	// /r) or form (below /form).
	NodeID  string `json:"nodeId,omitempty"`
	Surface string `json:"surface"`
	// reply is a managed route's answer when it does not wait.
	reply json.RawMessage
}

type RouteInput struct {
	WorkspaceID    string `json:"workspaceId"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Method         string `json:"method"`
	Path           string `json:"path"`
	Kind           string `json:"kind"`
	ActionID       string `json:"actionId"`
	FlowID         string `json:"flowId"`
	Mode           string `json:"mode"`
	Auth           string `json:"auth"`
	PreprocessorID string `json:"preprocessorId"`
	RequestArg     string `json:"requestArg"`
	RawResponse    bool   `json:"rawResponse"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
	// LegacySignature, RateLimit and MaxConcurrent keep their saved
	// values when absent (new routes: false, 120 and 10).
	LegacySignature *bool `json:"legacySignature,omitempty"`
	RateLimit       *int  `json:"rateLimit,omitempty"`
	MaxConcurrent   *int  `json:"maxConcurrent,omitempty"`
	Enabled         bool  `json:"enabled"`
	Version         int   `json:"version"`
}

// Starter starts a run; see actions.Starter.
type Starter = actions.Starter

// PrepareRun prepares a run of an Action or Flow with arguments.
type PrepareRun func(ctx context.Context, id string, args map[string]any, loose bool) (Starter, int, error)

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// PrepareAction and PrepareFlow prepare runs.
	PrepareAction, PrepareFlow PrepareRun
	// Outcome reports how a run ended ("" while it runs) and its result.
	Outcome func(ctx context.Context, ref string) (state, message string, result json.RawMessage)
	// Steps reads a Flow run's step records as JSON, for streams.
	Steps func(ctx context.Context, job string) (json.RawMessage, error)
	// Protect authenticates a signed-in user or API key.
	Protect func(http.Handler) http.Handler
	// Flows serves routes owned by graph Flows' Webhook and Form nodes;
	// nil serves none of them.
	Flows FlowTriggers

	limits limiter
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.routes.schema'))`); err != nil {
		return nil, err
	}
	for i, step := range []string{schema, schemaHardening, schemaFlowNodes, schemaChat} {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='routes' AND version=$1)`, i+1).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			if _, err = tx.Exec(ctx, step); err != nil {
				return nil, err
			}
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Jobs: queue}, nil
}

func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/http-routes", m.list)
	private.HandleFunc("POST /api/http-routes", m.save)
	private.HandleFunc("GET /api/http-routes/{id}", m.get)
	private.HandleFunc("PUT /api/http-routes/{id}", m.save)
	private.HandleFunc("DELETE /api/http-routes/{id}", m.remove)
	private.HandleFunc("POST /api/http-routes/{id}/secret", m.rotate)
	private.HandleFunc("GET /api/http-routes/{id}/files", m.files)
	private.HandleFunc("PUT /api/http-routes/{id}/files", m.upload)
	private.HandleFunc("GET /api/webhook-tokens", m.tokens)
	private.HandleFunc("POST /api/webhook-tokens", m.createToken)
	private.HandleFunc("DELETE /api/webhook-tokens/{id}", m.revokeToken)
	private.HandleFunc("GET /api/jobs/{id}/events", m.jobEvents)
	private.HandleFunc("GET /api/flow-runs/{job}/events", m.flowEvents)
	private.HandleFunc("GET /api/flows/{id}/nodes/{node}/listen", m.listen)
	private.HandleFunc("POST /api/flows/{id}/nodes/{node}/listen", m.listen)
	public.HandleFunc("/r/", m.serve)
	public.HandleFunc("GET /hooks/forms/{path...}", m.formInfo)
	public.HandleFunc("POST /form/{path...}", m.formSubmit)
	private.HandleFunc("GET /api/flows/{id}/nodes/{node}/chat", m.chatSettings)
	private.HandleFunc("POST /api/flows/{id}/nodes/{node}/chat-token", m.rotateChatToken)
	private.HandleFunc("POST /api/flows/{id}/nodes/{node}/test-chat", m.testChat)
	public.HandleFunc("GET /hooks/chat/{path...}", m.chatInfo)
	public.HandleFunc("OPTIONS /hooks/chat/{path...}", m.chatPreflight)
	public.HandleFunc("POST /chat/{path...}", m.chatMessage)
	public.HandleFunc("OPTIONS /chat/{path...}", m.chatPreflight)
	public.HandleFunc("GET /chat/widget.js", chatWidget)
	public.HandleFunc("POST /hooks/actions/{id}", m.hook("action", false))
	public.HandleFunc("POST /hooks/actions/{id}/wait", m.hook("action", true))
	public.HandleFunc("POST /hooks/flows/{id}", m.hook("flow", false))
	public.HandleFunc("POST /hooks/flows/{id}/wait", m.hook("flow", true))
}

const routeColumns = `r.id,r.workspace_id,r.name,r.description,r.method,r.path,r.kind,COALESCE(r.action_id::text,''),COALESCE(r.flow_id::text,''),r.mode,r.auth,r.secret<>'',
 COALESCE(r.preprocessor_id::text,''),r.request_arg,r.raw_response,r.timeout_seconds,r.legacy_signature,r.rate_limit,r.max_concurrent,r.enabled,r.version,u.username,
 (SELECT count(*) FROM http_route_files f WHERE f.route_id=r.id),r.created_at,r.updated_at,r.node_id,r.surface,COALESCE(r.reply,'null')`

func scanRoute(row pgx.Row) (Route, error) {
	var r Route
	err := row.Scan(&r.ID, &r.WorkspaceID, &r.Name, &r.Description, &r.Method, &r.Path, &r.Kind, &r.ActionID, &r.FlowID, &r.Mode, &r.Auth, &r.HasSecret,
		&r.PreprocessorID, &r.RequestArg, &r.RawResponse, &r.TimeoutSeconds, &r.LegacySignature, &r.RateLimit, &r.MaxConcurrent, &r.Enabled, &r.Version, &r.Owner, &r.Files, &r.CreatedAt, &r.UpdatedAt, &r.NodeID, &r.Surface, &r.reply)
	return r, err
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+routeColumns+` FROM http_routes r JOIN users u ON u.id=r.owner_id WHERE $1='' OR r.workspace_id::text=$1 ORDER BY r.path,r.method`, r.URL.Query().Get("workspace"))
	if err != nil {
		platform.Error(w, 500, "Could not load routes")
		return
	}
	defer rows.Close()
	out := []Route{}
	for rows.Next() {
		route, err := scanRoute(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read routes")
			return
		}
		out = append(out, route)
	}
	rows.Close()
	kept := out[:0]
	for _, route := range out {
		if m.memberOf(r, route.WorkspaceID) {
			kept = append(kept, route)
		}
	}
	platform.JSON(w, 200, kept)
}

// Workspace members reach routes through the workspace layer, raised as
// administrators (auth's workspaceAccess): members read their workspace's
// routes, and its Developers and admins create and change routes that run
// what they can edit. Static routes stay with administrators. A route runs
// as whoever last saved it (runner).

// memberOf reports whether the caller belongs to a workspace.
func (m *Module) memberOf(r *http.Request, workspace string) bool {
	return !workspaces.Delegated(r.Context()) || workspaces.CallerRole(r.Context(), m.DB, workspace) != ""
}

// mayChange checks the caller may save a route with these settings, in a
// workspace they develop in.
func (m *Module) mayChange(w http.ResponseWriter, r *http.Request, in RouteInput) bool {
	ctx := r.Context()
	if !workspaces.Delegated(ctx) {
		return true
	}
	if !workspaces.RequireDeveloper(w, r, m.DB, in.WorkspaceID) {
		return false
	}
	if in.Kind == "static" {
		platform.Error(w, 403, "Only administrators serve static files")
		return false
	}
	kind, id := "action", in.ActionID
	if in.FlowID != "" {
		kind, id = "flow", in.FlowID
	}
	if level, _ := workspaces.CallerItemLevel(ctx, m.DB, kind, id); level < 3 {
		platform.Error(w, 403, "You need edit access to what the route runs")
		return false
	}
	if level, _ := workspaces.CallerItemLevel(ctx, m.DB, "action", in.PreprocessorID); in.PreprocessorID != "" && level < 2 {
		platform.Error(w, 403, "You need run access to the preprocessor")
		return false
	}
	return true
}

// mayEdit checks the caller develops in a saved route's workspace, and
// that it is not static unless they are an administrator.
func (m *Module) mayEdit(w http.ResponseWriter, r *http.Request, id string) bool {
	if !workspaces.Delegated(r.Context()) {
		return true
	}
	route, err := m.load(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, "Route not found")
		return false
	}
	if !workspaces.RequireDeveloper(w, r, m.DB, route.WorkspaceID) {
		return false
	}
	if route.Kind == "static" {
		platform.Error(w, 403, "Only administrators serve static files")
		return false
	}
	return true
}

func (m *Module) load(ctx context.Context, id string) (Route, error) {
	return scanRoute(m.DB.QueryRow(ctx, `SELECT `+routeColumns+` FROM http_routes r JOIN users u ON u.id=r.owner_id WHERE r.id::text=$1`, id))
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	route, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil || !m.memberOf(r, route.WorkspaceID) {
		platform.Error(w, 404, "Route not found")
		return
	}
	platform.JSON(w, 200, route)
}

var (
	segment  = regexp.MustCompile(`^(:[A-Za-z_][A-Za-z0-9_]{0,63}|[A-Za-z0-9._~-]{1,100})$`)
	argument = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]{0,63}$`)
)

// cleanPath checks a route path and returns it with one leading slash and
// no trailing one.
func cleanPath(p string, static bool) (string, error) {
	p = "/" + strings.Trim(strings.TrimSpace(p), "/")
	if len(p) > 200 {
		return "", errors.New("Use a path of up to 200 characters")
	}
	if p == "/" {
		if static {
			return "", errors.New("A static route serves files below a path such as /site")
		}
		return p, nil
	}
	for _, s := range strings.Split(p[1:], "/") {
		if !segment.MatchString(s) || s == "." || s == ".." {
			return "", errors.New("Use path segments of letters, digits, . _ ~ and -, or :parameters")
		}
		if static && strings.HasPrefix(s, ":") {
			return "", errors.New("Static routes have no path parameters")
		}
	}
	return p, nil
}

func (in *RouteInput) validate() error {
	in.Name, in.Description, in.Method = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), strings.ToUpper(strings.TrimSpace(in.Method))
	if in.Kind == "" {
		in.Kind = "run"
	}
	if in.Mode == "" {
		in.Mode = "async"
	}
	if in.Auth == "" {
		in.Auth = "token"
	}
	if in.TimeoutSeconds == 0 {
		in.TimeoutSeconds = 60
	}
	var err error
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		return errors.New("Use a name of 1–80 characters")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("Use a description of up to 500 characters")
	case !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE", "ANY"}, in.Method):
		return errors.New("Choose GET, POST, PUT, PATCH, DELETE or ANY")
	case in.Kind != "run" && in.Kind != "static":
		return errors.New("A route runs an Action or Flow, or serves static files")
	case !slices.Contains([]string{"async", "sync", "stream"}, in.Mode):
		return errors.New("Choose async, sync or stream")
	case !slices.Contains([]string{"none", "token", "signature", "user"}, in.Auth):
		return errors.New("Choose no authentication, a webhook token, a signature or a signed-in user")
	case in.TimeoutSeconds < 1 || in.TimeoutSeconds > 300:
		return errors.New("Wait 1–300 seconds for a result")
	case in.RequestArg != "" && !argument.MatchString(in.RequestArg):
		return errors.New("Name the request argument like a script parameter")
	case in.RequestArg != "" && in.PreprocessorID != "":
		return errors.New("Use a preprocessor or a request argument, not both")
	case in.RateLimit != nil && (*in.RateLimit < 0 || *in.RateLimit > 100000):
		return errors.New("Accept 0–100000 requests a minute (0 is no limit)")
	case in.MaxConcurrent != nil && (*in.MaxConcurrent < 0 || *in.MaxConcurrent > 1000):
		return errors.New("Serve 0–1000 requests at once (0 is no limit)")
	}
	if in.Kind == "static" {
		if in.Method != "GET" {
			return errors.New("Static routes answer GET")
		}
		in.ActionID, in.FlowID, in.PreprocessorID, in.RequestArg, in.Mode = "", "", "", "", "sync"
		if in.Auth == "signature" {
			return errors.New("Static routes use no authentication, a webhook token or a signed-in user")
		}
	} else if (in.ActionID == "") == (in.FlowID == "") {
		return errors.New("Choose the Action or the Flow the route runs")
	}
	in.Path, err = cleanPath(in.Path, in.Kind == "static")
	return err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RouteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	if id != "" && m.managed(w, r, id) {
		return
	}
	if in.WorkspaceID == "" && id != "" {
		_ = m.DB.QueryRow(r.Context(), `SELECT workspace_id::text FROM http_routes WHERE id::text=$1`, id).Scan(&in.WorkspaceID)
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	if id != "" && !m.mayEdit(w, r, id) || !m.mayChange(w, r, in) {
		return
	}
	// Targets and preprocessors belong to the route's workspace.
	for _, t := range [][2]string{{"actions", in.ActionID}, {"flows", in.FlowID}, {"actions", in.PreprocessorID}} {
		var ok bool
		if t[1] != "" && (m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM `+t[0]+` WHERE id::text=$1 AND workspace_id::text=$2)`, t[1], in.WorkspaceID).Scan(&ok) != nil || !ok) {
			platform.Error(w, 400, "Routes run Actions and Flows of their own workspace")
			return
		}
	}
	u := platform.CurrentUser(r)
	values := []any{in.WorkspaceID, in.Name, in.Description, in.Method, in.Path, in.Kind, nullable(in.ActionID), nullable(in.FlowID), in.Mode, in.Auth,
		nullable(in.PreprocessorID), in.RequestArg, in.RawResponse, in.TimeoutSeconds, in.Enabled, u.ID, in.LegacySignature, in.RateLimit, in.MaxConcurrent}
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO http_routes(workspace_id,name,description,method,path,kind,action_id,flow_id,mode,auth,preprocessor_id,request_arg,raw_response,
 timeout_seconds,enabled,owner_id,legacy_signature,rate_limit,max_concurrent,id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,COALESCE($17::boolean,false),
 COALESCE($18::integer,120),COALESCE($19::integer,10),$20)`, append(values, id)...)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE http_routes SET workspace_id=$1,name=$2,description=$3,method=$4,path=$5,kind=$6,action_id=$7,flow_id=$8,mode=$9,auth=$10,
 preprocessor_id=$11,request_arg=$12,raw_response=$13,timeout_seconds=$14,enabled=$15,owner_id=$16,legacy_signature=COALESCE($17::boolean,legacy_signature),
 rate_limit=COALESCE($18::integer,rate_limit),max_concurrent=COALESCE($19::integer,max_concurrent),version=version+1,updated_at=now() WHERE id::text=$20 AND version=$21`,
			append(values, id, in.Version)...)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The route is missing or changed since you opened it")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Another route already answers this method and path")
		return
	}
	platform.Audit(m.DB, r, "route.save", id, "success")
	route, err := m.load(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the route")
		return
	}
	platform.JSON(w, 200, route)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if m.managed(w, r, r.PathValue("id")) || !m.mayEdit(w, r, r.PathValue("id")) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM http_routes WHERE id::text=$1 AND version=$2`, r.PathValue("id"), in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The route is missing or changed since you opened it")
		return
	}
	platform.Audit(m.DB, r, "route.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func secret(prefix string) string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// rotate replaces a route's signing secret and returns it once.
func (m *Module) rotate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.mayEdit(w, r, r.PathValue("id")) {
		return
	}
	s := secret("whsec_")
	tag, err := m.DB.Exec(r.Context(), `UPDATE http_routes SET secret=$2,updated_at=now() WHERE id::text=$1`, r.PathValue("id"), m.Vault.Seal(s))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Route not found")
		return
	}
	platform.Audit(m.DB, r, "route.secret", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]string{"secret": s})
}

// File is one static file of a route.
type File struct {
	Path        string `json:"path"`
	ContentType string `json:"contentType"`
	Size        int    `json:"size"`
	// Content is base64, when uploading.
	Content string `json:"content,omitempty"`
}

const maxSite = 10 << 20

func (m *Module) files(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if route, err := m.load(r.Context(), r.PathValue("id")); err != nil || !m.memberOf(r, route.WorkspaceID) {
		platform.Error(w, 404, "Route not found")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT path,content_type,length(data) FROM http_route_files WHERE route_id::text=$1 ORDER BY path`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load files")
		return
	}
	defer rows.Close()
	out := []File{}
	for rows.Next() {
		var f File
		if rows.Scan(&f.Path, &f.ContentType, &f.Size) == nil {
			out = append(out, f)
		}
	}
	platform.JSON(w, 200, out)
}

// upload replaces a static route's files.
func (m *Module) upload(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSite*4/3+(1<<20))
	var in struct {
		Files []File `json:"files"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		platform.Error(w, 400, "Send {files: [{path, contentType, content}]} of up to 10 MiB")
		return
	}
	route, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Route not found")
		return
	}
	if route.Kind != "static" {
		platform.Error(w, 400, "Only static routes serve files")
		return
	}
	if len(in.Files) > 500 {
		platform.Error(w, 400, "A route serves up to 500 files")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Route storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `DELETE FROM http_route_files WHERE route_id=$1`, route.ID); err != nil {
		platform.Error(w, 500, "Could not replace files")
		return
	}
	total := 0
	for _, f := range in.Files {
		p := strings.Trim(f.Path, "/")
		data, err := base64.StdEncoding.DecodeString(f.Content)
		if err != nil || p == "" || len(p) > 300 || strings.Contains(p, "..") || strings.Contains(p, "\\") {
			platform.Error(w, 400, "Use relative file paths without .. and base64 content")
			return
		}
		if f.ContentType == "" || len(f.ContentType) > 100 {
			f.ContentType = contentType(p)
		}
		if total += len(data); total > maxSite {
			platform.Error(w, 400, "A route serves up to 10 MiB of files")
			return
		}
		if _, err = tx.Exec(r.Context(), `INSERT INTO http_route_files(route_id,path,content_type,data) VALUES($1,$2,$3,$4) ON CONFLICT (route_id,path) DO UPDATE SET content_type=EXCLUDED.content_type,data=EXCLUDED.data`,
			route.ID, p, f.ContentType, data); err != nil {
			platform.Error(w, 500, "Could not store files")
			return
		}
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not store files")
		return
	}
	platform.Audit(m.DB, r, "route.files", route.ID, "success")
	m.files(w, r)
}

// Token is a webhook token: it calls the routes and endpoints in its
// scopes (route:<id>, action:<id>, flow:<id>, or * for every one of its
// workspace).
type Token struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspaceId"`
	Name        string     `json:"name"`
	Scopes      []string   `json:"scopes"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	LastUsed    *time.Time `json:"lastUsed"`
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	// Token is shown once, when created.
	Token string `json:"token,omitempty"`
}

type TokenInput struct {
	WorkspaceID string     `json:"workspaceId"`
	Name        string     `json:"name"`
	Scopes      []string   `json:"scopes"`
	ExpiresAt   *time.Time `json:"expiresAt"`
}

var scope = regexp.MustCompile(`^(\*|(route|action|flow):[0-9a-f-]{36})$`)

func (m *Module) tokens(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT t.id,t.workspace_id,t.name,t.scopes,t.expires_at,t.last_used,COALESCE(u.username,t.created_by||' (unbound)'),t.created_at
 FROM webhook_tokens t LEFT JOIN users u ON u.id=t.created_by_id WHERE $1='' OR t.workspace_id::text=$1 ORDER BY t.created_at DESC`,
		r.URL.Query().Get("workspace"))
	if err != nil {
		platform.Error(w, 500, "Could not load tokens")
		return
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		if rows.Scan(&t.ID, &t.WorkspaceID, &t.Name, &t.Scopes, &t.ExpiresAt, &t.LastUsed, &t.CreatedBy, &t.CreatedAt) == nil {
			out = append(out, t)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) createToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in TokenInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || len(in.Scopes) == 0 || len(in.Scopes) > 100 {
		platform.Error(w, 400, "Name the token and give it 1–100 scopes")
		return
	}
	for _, s := range in.Scopes {
		if !scope.MatchString(s) {
			platform.Error(w, 400, "Scopes are *, route:<id>, action:<id> or flow:<id>")
			return
		}
	}
	if in.ExpiresAt != nil && in.ExpiresAt.Before(time.Now()) {
		platform.Error(w, 400, "Choose a future expiry, or none")
		return
	}
	value := secret("wmh_")
	creator := platform.CurrentUser(r)
	t := Token{ID: platform.ID(), WorkspaceID: in.WorkspaceID, Name: in.Name, Scopes: in.Scopes, ExpiresAt: in.ExpiresAt, CreatedBy: creator.Username, Token: value}
	// The token runs as its creator's account, bound by ID.
	if err := m.DB.QueryRow(r.Context(), `INSERT INTO webhook_tokens(id,workspace_id,name,digest,scopes,expires_at,created_by,created_by_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING created_at`,
		t.ID, t.WorkspaceID, t.Name, digest(value), t.Scopes, t.ExpiresAt, t.CreatedBy, creator.ID).Scan(&t.CreatedAt); err != nil {
		platform.Error(w, 400, "Could not create the token; check the workspace")
		return
	}
	platform.Audit(m.DB, r, "webhook.token.create", t.ID, "success")
	platform.JSON(w, 201, t)
}

func (m *Module) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM webhook_tokens WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Token not found")
		return
	}
	platform.Audit(m.DB, r, "webhook.token.revoke", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// allowed reports whether a request's webhook token covers a scope of a
// workspace.
func (m *Module) allowed(ctx context.Context, r *http.Request, workspaceID, want string) bool {
	value := tokenValue(r)
	if !strings.HasPrefix(value, "wmh_") {
		return false
	}
	var id string
	err := m.DB.QueryRow(ctx, `UPDATE webhook_tokens SET last_used=now() WHERE digest=$1 AND workspace_id::text=$2 AND (expires_at IS NULL OR expires_at>now())
 AND ('*'=ANY(scopes) OR $3=ANY(scopes)) RETURNING id`, digest(value), workspaceID, want).Scan(&id)
	return err == nil
}

// contentType guesses a static file's type from its name.
func contentType(p string) string {
	ext := strings.ToLower(p[strings.LastIndex(p, ".")+1:])
	switch ext {
	case "html", "htm":
		return "text/html; charset=utf-8"
	case "css":
		return "text/css; charset=utf-8"
	case "js", "mjs":
		return "text/javascript; charset=utf-8"
	case "json":
		return "application/json"
	case "svg":
		return "image/svg+xml"
	case "png":
		return "image/png"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "ico":
		return "image/x-icon"
	case "txt", "md":
		return "text/plain; charset=utf-8"
	case "woff2":
		return "font/woff2"
	case "pdf":
		return "application/pdf"
	}
	return "application/octet-stream"
}
