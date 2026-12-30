package flows

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// AI Sessions (docs/AI-SESSIONS.md) build and change a Script, a Flow or an
// app by conversation. A session belongs to one person and one workspace,
// works on its own draft, and tries it in preview jobs; nothing of the
// workspace changes until the person saves the draft, which goes through
// the item's own API as them. Turns run on Core after the request that
// started them, so several sessions can work at once.

const schemaDevSessions = `
CREATE TABLE IF NOT EXISTS flow_dev_sessions (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL, origin_workspace uuid NOT NULL, user_id uuid NOT NULL, title text NOT NULL,
 kind text NOT NULL, item_id uuid, base_version integer NOT NULL DEFAULT 0, draft text NOT NULL, base text NOT NULL, seen text NOT NULL DEFAULT '',
 thread text NOT NULL DEFAULT '', state text NOT NULL DEFAULT 'ready', doing text NOT NULL DEFAULT '', error text NOT NULL DEFAULT '',
 credential uuid NOT NULL, model text NOT NULL, skills jsonb NOT NULL DEFAULT '[]', tokens bigint NOT NULL DEFAULT 0,
 app_id uuid, preview_build text NOT NULL DEFAULT '', heartbeat timestamptz NOT NULL DEFAULT now(),
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz
);
CREATE INDEX IF NOT EXISTS flow_dev_sessions_user ON flow_dev_sessions(user_id, updated_at DESC) WHERE archived_at IS NULL;
CREATE TABLE IF NOT EXISTS flow_dev_messages (
 id bigserial PRIMARY KEY, session_id uuid NOT NULL REFERENCES flow_dev_sessions(id) ON DELETE CASCADE, role text NOT NULL,
 body text NOT NULL, at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS flow_dev_messages_session ON flow_dev_messages(session_id, id);
CREATE TABLE IF NOT EXISTS flow_dev_attachments (
 id uuid PRIMARY KEY, session_id uuid NOT NULL REFERENCES flow_dev_sessions(id) ON DELETE CASCADE, name text NOT NULL,
 media_type text NOT NULL, size integer NOT NULL, data text NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS flow_dev_attachments_session ON flow_dev_attachments(session_id);
CREATE TABLE IF NOT EXISTS flow_dev_runs (
 job_id uuid PRIMARY KEY, session_id uuid NOT NULL REFERENCES flow_dev_sessions(id) ON DELETE CASCADE, what text NOT NULL,
 label text NOT NULL, by_ai boolean NOT NULL DEFAULT false, arguments text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS flow_dev_runs_session ON flow_dev_runs(session_id, created_at DESC);
CREATE TABLE IF NOT EXISTS flow_dev_settings (
 workspace_id uuid PRIMARY KEY, shown boolean NOT NULL DEFAULT true, settings jsonb NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS flow_dev_skills (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL, name text NOT NULL, description text NOT NULL DEFAULT '', applies text NOT NULL,
 content text NOT NULL, version integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
 archived_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS flow_dev_skills_name ON flow_dev_skills(workspace_id, lower(name)) WHERE archived_at IS NULL;`

const (
	devWorking = "working"
	devReady   = "ready"
	devAsks    = "asks"
	devSaved   = "saved"
	devFailed  = "failed"
)

const (
	// devTurnLimit is how long one turn may take, and devPreviewLimit one
	// preview job.
	devTurnLimit    = 30 * time.Minute
	devPreviewLimit = 5 * time.Minute
	// devStale is when a working session whose Core stopped is given up.
	devStale = 2 * time.Minute

	maxDevPrompt      = 20000
	maxDevDraft       = 4 << 20
	maxDevFiles       = 200
	maxDevAttachments = 10
	maxDevImage       = 5 << 20
	maxDevText        = 256 << 10
	maxDevSessions    = 200
)

// devKinds are what a session works on, with their API and permission kind.
var devKinds = map[string]struct{ api, item, name string }{
	"script": {"/api/actions", "action", "Script"},
	"flow":   {"/api/flows", "flow", "Flow"},
	"app":    {"/api/apps", "app", "App"},
}

// DevDraft is a session's own copy of what it works on. Files are an app's
// source files, or a Script's one file; a Flow has its Graph.
type DevDraft struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Files       map[string]string `json:"files,omitempty"`
	// Runtime, Settings and Arguments are a Script's.
	Runtime   string         `json:"runtime,omitempty"`
	Settings  map[string]any `json:"settings,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
	// Framework and Path are an app's.
	Framework string `json:"framework,omitempty"`
	Path      string `json:"path,omitempty"`
	Graph     *Graph `json:"graph,omitempty"`
}

// DevSession is a session as the page lists it.
type DevSession struct {
	ID            string `json:"id"`
	WorkspaceID   string `json:"workspaceId"`
	WorkspaceName string `json:"workspaceName"`
	// ForkOf names the workspace the session's one is a fork of.
	ForkOf string `json:"forkOf,omitempty"`
	Title  string `json:"title"`
	// Kind is script, flow or app; ItemID the saved item, empty for a new
	// one.
	Kind        string `json:"kind"`
	ItemID      string `json:"itemId,omitempty"`
	BaseVersion int    `json:"baseVersion"`
	// State is working, ready, asks (it asked the person something), saved
	// or failed.
	State      string    `json:"state"`
	Doing      string    `json:"doing,omitempty"`
	Error      string    `json:"error,omitempty"`
	Credential string    `json:"credential"`
	Model      string    `json:"model"`
	Skills     []string  `json:"skills"`
	Tokens     int64     `json:"tokens"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`

	userID, origin, appID, build string
	draft, base, seen, thread    string
}

// DevSessionDetail is an open session.
type DevSessionDetail struct {
	DevSession
	Draft    DevDraft     `json:"draft"`
	Base     DevDraft     `json:"base"`
	Changed  bool         `json:"changed"`
	Changes  []DevChange  `json:"changes"`
	Messages []DevMessage `json:"messages"`
	Runs     []DevRun     `json:"runs"`
	// Typing is the reply being written.
	Typing string `json:"typing,omitempty"`
	// Preview is an app's built preview: the page to show.
	Preview     string `json:"preview,omitempty"`
	TokenLimit  int64  `json:"tokenLimit"`
	MayPreview  bool   `json:"mayPreview"`
	SavedChange string `json:"savedChange,omitempty"`
}

// DevChange is a file the draft adds, changes or removes, or a Flow's node.
type DevChange struct {
	Kind   string   `json:"kind"`
	Path   string   `json:"path"`
	Before string   `json:"before"`
	After  string   `json:"after"`
	Fields []string `json:"fields,omitempty"`
}

// DevMessage is an entry of the conversation: a person's or the model's
// text, or a step it took.
type DevMessage struct {
	ID          int64           `json:"id"`
	Role        string          `json:"role"`
	Text        string          `json:"text"`
	Attachments []DevAttachment `json:"attachments,omitempty"`
	// Tool, Failed and Ms describe a step.
	Tool    string      `json:"tool,omitempty"`
	Failed  bool        `json:"failed,omitempty"`
	Ms      int64       `json:"ms,omitempty"`
	Options []string    `json:"options,omitempty"`
	Sources []DevSource `json:"sources,omitempty"`
	At      time.Time   `json:"at"`
}

// DevSource is a web page an answer cites.
type DevSource struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// DevAttachment is an image or text file given to the session.
type DevAttachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Size      int    `json:"size"`
}

// DevRun is a preview job of the session.
type DevRun struct {
	JobID string `json:"jobId"`
	// What is script, flow, build or backend.
	What       string          `json:"what"`
	Label      string          `json:"label"`
	ByAI       bool            `json:"byAi"`
	State      string          `json:"state"`
	Arguments  map[string]any  `json:"arguments"`
	Result     json.RawMessage `json:"result,omitempty"`
	Output     string          `json:"output"`
	CreatedAt  time.Time       `json:"createdAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
}

func (m *Module) registerDev(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai-sessions", m.listDev)
	mux.HandleFunc("POST /api/ai-sessions", m.createDev)
	mux.HandleFunc("GET /api/ai-sessions/{id}", m.getDev)
	mux.HandleFunc("PUT /api/ai-sessions/{id}", m.updateDev)
	mux.HandleFunc("DELETE /api/ai-sessions/{id}", m.archiveDev)
	mux.HandleFunc("POST /api/ai-sessions/{id}/messages", m.sendDev)
	mux.HandleFunc("POST /api/ai-sessions/{id}/stop", m.stopDev)
	mux.HandleFunc("POST /api/ai-sessions/{id}/runs", m.runDev)
	mux.HandleFunc("POST /api/ai-sessions/{id}/discard", m.discardDev)
	mux.HandleFunc("POST /api/ai-sessions/{id}/save", m.saveDev)
	mux.HandleFunc("GET /api/ai-sessions/{id}/attachments/{attachment}", m.devAttachment)
	m.registerDevSettings(mux)
}

func devPath(id string) string { return "/ai-sessions/" + id }

func (m *Module) publishDev(ctx context.Context, id string) {
	ctx = context.WithoutCancel(ctx)
	_ = live.Publish(ctx, m.DB, devPath(id))
}

const devColumns = `s.id::text,s.workspace_id::text,COALESCE(w.name,''),COALESCE(p.name,''),s.title,s.kind,COALESCE(s.item_id::text,''),s.base_version,
 CASE WHEN s.state='working' AND s.heartbeat<now()-interval '2 minutes' THEN 'failed' ELSE s.state END,s.doing,
 CASE WHEN s.state='working' AND s.heartbeat<now()-interval '2 minutes' THEN 'WeManageIt restarted while the session was working. Send your message again.' ELSE s.error END,
 s.credential::text,s.model,s.skills,s.tokens,s.created_at,s.updated_at,s.user_id::text,s.origin_workspace::text,COALESCE(s.app_id::text,''),s.preview_build,s.draft,s.base,s.seen,s.thread`

const devFrom = ` FROM flow_dev_sessions s LEFT JOIN workspaces w ON w.id=s.workspace_id LEFT JOIN workspace_forks k ON k.fork_id=s.workspace_id LEFT JOIN workspaces p ON p.id=k.parent_id`

func scanDev(row pgx.Row) (DevSession, error) {
	var s DevSession
	err := row.Scan(&s.ID, &s.WorkspaceID, &s.WorkspaceName, &s.ForkOf, &s.Title, &s.Kind, &s.ItemID, &s.BaseVersion, &s.State, &s.Doing, &s.Error,
		&s.Credential, &s.Model, &s.Skills, &s.Tokens, &s.CreatedAt, &s.UpdatedAt, &s.userID, &s.origin, &s.appID, &s.build, &s.draft, &s.base, &s.seen, &s.thread)
	return s, err
}

func (m *Module) readDev(ctx context.Context, id string) (DevSession, error) {
	return scanDev(m.DB.QueryRow(ctx, `SELECT `+devColumns+devFrom+` WHERE s.id::text=$1 AND s.archived_at IS NULL`, id))
}

func (m *Module) openDraft(sealed string) DevDraft {
	var d DevDraft
	if raw, err := m.Vault.Open(sealed); err == nil {
		_ = json.Unmarshal([]byte(raw), &d)
	}
	return d
}

func (m *Module) sealDraft(d DevDraft) string {
	b, _ := json.Marshal(d)
	return m.Vault.Seal(string(b))
}

// devOf loads the caller's own session, while they may still develop in its
// workspace and AI Sessions are shown there.
func (m *Module) devOf(w http.ResponseWriter, r *http.Request) (DevSession, DevSettings, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return DevSession{}, DevSettings{}, false
	}
	s, err := m.readDev(r.Context(), r.PathValue("id"))
	if err != nil || s.userID != platform.CurrentUser(r).ID {
		platform.Error(w, 404, "Session not found")
		return s, DevSettings{}, false
	}
	set, ok := m.devAllowed(w, r, s.WorkspaceID)
	return s, set, ok
}

// devAllowed checks that the caller develops in the workspace and that its
// administrators show AI Sessions there.
func (m *Module) devAllowed(w http.ResponseWriter, r *http.Request, workspace string) (DevSettings, bool) {
	if !workspaces.RequireDeveloper(w, r, m.DB, workspace) {
		return DevSettings{}, false
	}
	set := m.devSettings(r.Context(), workspace)
	if !set.Shown {
		platform.Error(w, 403, "AI Sessions are turned off in this workspace")
		return set, false
	}
	return set, true
}

func (m *Module) listDev(w http.ResponseWriter, r *http.Request) {
	ws, _, ok := m.aiWorkspace(w, r, r.URL.Query().Get("workspaceId"))
	if !ok {
		return
	}
	if _, ok := m.devAllowed(w, r, ws); !ok {
		return
	}
	item := r.URL.Query().Get("item")
	rows, err := m.DB.Query(r.Context(), `SELECT `+devColumns+devFrom+` WHERE s.user_id::text=$1 AND (s.workspace_id::text=$2 OR s.origin_workspace::text=$2)
 AND ($3='' OR s.item_id::text=$3) AND s.archived_at IS NULL ORDER BY s.updated_at DESC LIMIT 200`, platform.CurrentUser(r).ID, ws, item)
	if err != nil {
		platform.Error(w, 500, "Could not load the sessions")
		return
	}
	defer rows.Close()
	out := []DevSession{}
	for rows.Next() {
		if s, err := scanDev(rows); err == nil {
			out = append(out, s)
		}
	}
	platform.JSON(w, 200, out)
}

// DevAttachmentInput is a file sent with a message, in base64.
type DevAttachmentInput struct {
	Name string `json:"name"`
	Data string `json:"data"`
}

// DevStartInput starts a session. Fork names a new fork of the workspace to
// work in.
type DevStartInput struct {
	WorkspaceID string `json:"workspaceId"`
	Fork        string `json:"fork,omitempty"`
	Kind        string `json:"kind"`
	ItemID      string `json:"itemId,omitempty"`
	// Framework is a new app's: visual (drag and drop), react (the default), svelte or vanilla.
	Framework  string   `json:"framework,omitempty"`
	Credential string   `json:"credential,omitempty"`
	Model      string   `json:"model,omitempty"`
	Skills     []string `json:"skills"`
	DevMessageInput
}

// DevMessageInput is what a person sends. Draft is the item as their editor
// has it, so the session carries on from there.
type DevMessageInput struct {
	Text        string               `json:"text"`
	Attachments []DevAttachmentInput `json:"attachments,omitempty"`
	Draft       *DevDraft            `json:"draft,omitempty"`
}

// devBody reads a request that may carry attachments.
func devBody(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 48<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		platform.Error(w, 400, "Invalid request body")
		return false
	}
	return true
}

// devFile is an attachment, read and checked.
type devFile struct {
	DevAttachment
	data []byte
}

// readFiles checks attachments: images the models take, and text.
func readFiles(in []DevAttachmentInput) ([]devFile, error) {
	if len(in) > maxDevAttachments {
		return nil, fmt.Errorf("Attach at most %d files to a message", maxDevAttachments)
	}
	out := []devFile{}
	for _, a := range in {
		name := strings.TrimSpace(a.Name)
		if name == "" || utf8.RuneCountInString(name) > 200 {
			return nil, errors.New("Name each attachment")
		}
		data, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil {
			return nil, fmt.Errorf("%s could not be read", name)
		}
		// What it is follows from its content, never from its name.
		typ := http.DetectContentType(data)
		switch {
		case slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, typ):
			if len(data) > maxDevImage {
				return nil, fmt.Errorf("%s is larger than 5 MB", name)
			}
		case utf8.Valid(data) && !bytes.ContainsRune(data, 0):
			if len(data) > maxDevText {
				return nil, fmt.Errorf("%s is larger than 256 KB; attach the part that matters", name)
			}
			typ = "text/plain"
		default:
			return nil, fmt.Errorf("%s is neither a PNG, JPEG, GIF or WebP image nor text", name)
		}
		out = append(out, devFile{DevAttachment{ID: platform.ID(), Name: name, MediaType: typ, Size: len(data)}, data})
	}
	return out, nil
}

// checkDraft bounds a draft and makes its shape its kind's.
func checkDraft(kind string, d *DevDraft) error {
	if utf8.RuneCountInString(d.Name) > 100 || utf8.RuneCountInString(d.Description) > 2000 {
		return errors.New("Keep the name to 100 characters and the description to 2000")
	}
	if len(d.Files) > maxDevFiles {
		return fmt.Errorf("A draft has at most %d files", maxDevFiles)
	}
	n := 0
	for p, s := range d.Files {
		n += len(p) + len(s)
	}
	if n > maxDevDraft {
		return errors.New("A draft holds at most 4 MB")
	}
	switch kind {
	case "flow":
		if d.Graph == nil {
			return errors.New("Give the Flow's graph")
		}
		if d.Graph.Nodes == nil {
			d.Graph.Nodes = []Node{}
		}
		if d.Graph.Edges == nil {
			d.Graph.Edges = []Edge{}
		}
	case "script":
		if len(d.Files) != 1 || d.Runtime == "" {
			return errors.New("A Script's draft has a runtime and one file")
		}
		// The file is named after the language.
		for p, s := range d.Files {
			if want := scriptFile(d.Runtime); p != want {
				d.Files = map[string]string{want: s}
			}
		}
	default:
		if len(d.Files) == 0 {
			return errors.New("An app's draft has its files")
		}
	}
	return nil
}

// scriptFile names a Script's one file, which tells the model the language.
func scriptFile(runtime string) string {
	ext := map[string]string{"deno": "ts", "bun": "ts", "node": "ts", "python": "py", "bash": "sh", "shell": "sh", "sql": "sql", "go": "go", "powershell": "ps1", "php": "php", "ruby": "rb", "rust": "rs", "csharp": "cs", "java": "java"}[runtime]
	if ext == "" {
		ext = "txt"
	}
	return "main." + ext
}

func (d DevDraft) script() string {
	for _, s := range d.Files {
		return s
	}
	return ""
}

// devCall calls Core's API as u, answering with its status and body.
func (m *Module) devCall(ctx context.Context, u platform.User, method, path string, body any, header http.Header) (int, []byte, http.Header, error) {
	if m.WMI == nil || m.WMI.API == nil {
		return 0, nil, nil, errors.New("WeManageIt's API is unavailable")
	}
	var reader io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(wmiContext(ctx, u), method, "http://core"+path, reader)
	if err != nil {
		return 0, nil, nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.WMI.API.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes(), rec.Header(), nil
}

// devRead calls Core's API as u and reads the answer into out.
func (m *Module) devRead(ctx context.Context, u platform.User, method, path string, body, out any) error {
	code, raw, _, err := m.devCall(ctx, u, method, path, body, nil)
	if err != nil {
		return err
	}
	if code/100 != 2 {
		return errors.New(answered(code, raw))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// answered is an API error as text, its problems included.
func answered(code int, raw []byte) string {
	var e struct {
		Error    string   `json:"error"`
		Problems []string `json:"problems"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Error == "" {
		return fmt.Sprintf("WeManageIt answered %d", code)
	}
	if len(e.Problems) > 1 {
		return strings.Join(e.Problems, ". ")
	}
	return e.Error
}

// savedItem is a Script, Flow or app as its API gives it.
type savedItem struct {
	ID          string            `json:"id"`
	WorkspaceID string            `json:"workspaceId"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Version     int               `json:"version"`
	UpdatedBy   string            `json:"updatedBy"`
	Runtime     string            `json:"runtime"`
	Settings    map[string]any    `json:"settings"`
	Script      string            `json:"script"`
	Arguments   map[string]any    `json:"arguments"`
	Schema      json.RawMessage   `json:"schema"`
	Codebase    string            `json:"codebase"`
	Framework   string            `json:"framework"`
	Path        string            `json:"path"`
	Files       map[string]string `json:"files"`
	Access      string            `json:"access"`
	RunAs       string            `json:"runAs"`
	Tables      json.RawMessage   `json:"tables"`
	Kind        string            `json:"kind"`
	Graph       *Graph            `json:"graph"`
}

// devItem reads what a session changes, as u.
func (m *Module) devItem(ctx context.Context, u platform.User, kind, id string) (savedItem, DevDraft, error) {
	var it savedItem
	if err := m.devRead(ctx, u, "GET", devKinds[kind].api+"/"+url.PathEscape(id), nil, &it); err != nil {
		return it, DevDraft{}, err
	}
	d := DevDraft{Name: it.Name, Description: it.Description}
	switch kind {
	case "script":
		if it.Codebase != "" {
			return it, d, errors.New("This Script runs an uploaded codebase; change it with wmi actions")
		}
		if it.Settings["host"] != nil {
			return it, d, errors.New("This Script runs on Server hosts; AI Sessions do not change host Scripts")
		}
		d.Runtime, d.Settings, d.Arguments, d.Files = it.Runtime, it.Settings, it.Arguments, map[string]string{scriptFile(it.Runtime): it.Script}
	case "flow":
		if it.Kind != KindGraph || it.Graph == nil {
			return it, d, errors.New("This Flow is an OpenFlow definition. Convert it to the Builder first")
		}
		d.Graph = it.Graph
	case "app":
		d.Framework, d.Path, d.Files = it.Framework, it.Path, it.Files
	}
	return it, d, nil
}

// newDraft is what a session that makes something new begins with.
func (m *Module) newDraft(ctx context.Context, u platform.User, kind, framework, workspace string) (DevDraft, error) {
	switch kind {
	case "script":
		return DevDraft{Runtime: "deno", Settings: map[string]any{}, Arguments: map[string]any{}, Files: map[string]string{"main.ts": "export async function main() {\n}\n"}}, nil
	case "flow":
		return DevDraft{Graph: &Graph{Nodes: []Node{}, Edges: []Edge{}}}, nil
	}
	if framework == "" {
		framework = "react"
	}
	var list map[string]map[string]string
	if err := m.devRead(ctx, u, "GET", "/api/apps/templates?workspace="+url.QueryEscape(workspace), nil, &list); err != nil {
		return DevDraft{}, err
	}
	files := list[framework]
	if files == nil {
		return DevDraft{}, errors.New("Choose Drag and Drop, React, Svelte or TypeScript")
	}
	return DevDraft{Framework: framework, Files: files}, nil
}

// titleOf makes a session's first title of what was asked.
func titleOf(kind, name, text string) string {
	if name != "" {
		return name
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return "New " + devKinds[kind].name
	}
	if r := []rune(text); len(r) > 60 {
		text = strings.TrimSpace(string(r[:59])) + "…"
	}
	return text
}

func (m *Module) createDev(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DevStartInput
	if !devBody(w, r, &in) {
		return
	}
	ctx, u := r.Context(), workspaces.Caller(r.Context())
	bad := func(why string) { platform.Error(w, 400, why) }
	k, ok := devKinds[in.Kind]
	if !ok {
		bad("kind is script, flow or app")
		return
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	if !workspaces.Exists(ctx, m.DB, in.WorkspaceID) {
		bad("Choose an existing workspace")
		return
	}
	set, ok := m.devAllowed(w, r, in.WorkspaceID)
	if !ok {
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if utf8.RuneCountInString(in.Text) > maxDevPrompt {
		bad(fmt.Sprintf("Keep a message to %d characters", maxDevPrompt))
		return
	}
	files, err := readFiles(in.Attachments)
	if err != nil {
		bad(err.Error())
		return
	}
	if in.Text == "" && len(files) > 0 {
		bad("Say what to do with the files")
		return
	}
	if in.Credential, in.Model, err = m.devModel(ctx, u, in.WorkspaceID, set, in.Credential, in.Model); err != nil {
		bad(err.Error())
		return
	}
	if in.Skills, err = m.devSkillsOf(ctx, in.WorkspaceID, in.Kind, in.Skills); err != nil {
		bad(err.Error())
		return
	}
	var open int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM flow_dev_sessions WHERE user_id::text=$1 AND archived_at IS NULL`, u.ID).Scan(&open)
	if open >= maxDevSessions {
		platform.Error(w, 409, fmt.Sprintf("You have %d sessions; delete some first", open))
		return
	}
	workspace, item := in.WorkspaceID, in.ItemID
	if item != "" {
		if level, found := workspaces.CallerItemLevel(ctx, m.DB, k.item, item); !found || level < 3 {
			platform.Error(w, 403, "You need write access to this "+k.name)
			return
		}
	}
	if fork := strings.TrimSpace(in.Fork); fork != "" {
		// Forking keeps its own rules: who may, and whether the workspace
		// allows it.
		var made struct {
			ID string `json:"id"`
		}
		if err := m.devRead(ctx, u, "POST", "/api/workspaces/"+url.PathEscape(workspace)+"/fork", map[string]any{"name": fork}, &made); err != nil {
			bad("Could not make the fork: " + err.Error())
			return
		}
		if item != "" {
			// The fork has its own copy of the item, under the same name.
			_, d, err := m.devItem(ctx, u, in.Kind, item)
			if err == nil {
				item, err = m.namedItem(ctx, u, in.Kind, made.ID, d.Name)
			}
			if err != nil {
				bad("The fork was made, but its copy could not be opened: " + err.Error())
				return
			}
		}
		workspace = made.ID
	}
	var draft DevDraft
	version := 0
	if item != "" {
		it, d, err := m.devItem(ctx, u, in.Kind, item)
		if err != nil {
			bad(err.Error())
			return
		}
		if it.WorkspaceID != workspace {
			bad("The " + k.name + " is in another workspace")
			return
		}
		draft, version = d, it.Version
	} else if draft, err = m.newDraft(ctx, u, in.Kind, in.Framework, workspace); err != nil {
		bad(err.Error())
		return
	}
	base := draft
	if in.Draft != nil {
		if err := checkDraft(in.Kind, in.Draft); err != nil {
			bad(err.Error())
			return
		}
		draft = m.takeDraft(draft, *in.Draft)
	}
	id := platform.ID()
	skills, _ := json.Marshal(in.Skills)
	sealed := m.sealDraft(draft)
	if _, err = m.DB.Exec(ctx, `INSERT INTO flow_dev_sessions(id,workspace_id,origin_workspace,user_id,title,kind,item_id,base_version,draft,base,seen,credential,model,skills)
 VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8,$9,$10,$9,$11,$12,$13)`, id, workspace, in.WorkspaceID, u.ID, titleOf(in.Kind, draft.Name, in.Text), in.Kind, item, version,
		sealed, m.sealDraft(base), in.Credential, in.Model, skills); err != nil {
		platform.Error(w, 500, "Could not start the session")
		return
	}
	platform.Audit(m.DB, r, "ai.session.start", id, "success")
	s, err := m.readDev(ctx, id)
	if err == nil && in.Text != "" {
		err = m.startTurn(ctx, r, &s, in.Text, files)
	}
	if err != nil {
		platform.Error(w, 500, "Could not start the session")
		return
	}
	m.answerDev(w, r, id, 201)
}

// namedItem finds a workspace's item by its name.
func (m *Module) namedItem(ctx context.Context, u platform.User, kind, workspace, name string) (string, error) {
	var list []savedItem
	if err := m.devRead(ctx, u, "GET", devKinds[kind].api+"?workspace="+url.QueryEscape(workspace), nil, &list); err != nil {
		return "", err
	}
	for _, it := range list {
		if it.Name == name && it.WorkspaceID == workspace {
			return it.ID, nil
		}
	}
	return "", fmt.Errorf("it has no %s named %s", devKinds[kind].name, name)
}

// takeDraft is the draft a person sends over the session's: an app keeps
// its framework, and everything its settings' fields they left out.
func (m *Module) takeDraft(was, now DevDraft) DevDraft {
	if now.Name == "" {
		now.Name, now.Description = was.Name, was.Description
	}
	if now.Framework == "" {
		now.Framework = was.Framework
	}
	if now.Path == "" {
		now.Path = was.Path
	}
	if now.Settings == nil {
		now.Settings = was.Settings
	}
	if now.Arguments == nil {
		now.Arguments = was.Arguments
	}
	return now
}

// devModel settles the session's model: one of the Credentials the
// workspace offers, which the person may use.
func (m *Module) devModel(ctx context.Context, u platform.User, workspace string, set DevSettings, credential, model string) (string, string, error) {
	choices := m.devCredentials(ctx, u, workspace, set)
	if len(choices) == 0 {
		return "", "", errors.New("There is no model Credential you may use here. Add one under Resources, or ask a workspace administrator")
	}
	pick := choices[0]
	if credential != "" {
		i := slices.IndexFunc(choices, func(c DevCredential) bool { return c.ID == credential })
		if i < 0 {
			return "", "", errors.New("Choose one of this workspace's model Credentials")
		}
		pick = choices[i]
	}
	if model = strings.TrimSpace(model); model == "" {
		model = pick.Model
	}
	if model == "" || utf8.RuneCountInString(model) > 200 {
		return "", "", errors.New("Name the model to use")
	}
	return pick.ID, model, nil
}

func (m *Module) getDev(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := m.devOf(w, r); ok {
		m.answerDev(w, r, r.PathValue("id"), 200)
	}
}

// answerDev answers with an open session.
func (m *Module) answerDev(w http.ResponseWriter, r *http.Request, id string, status int) {
	ctx := r.Context()
	s, err := m.readDev(ctx, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the session")
		return
	}
	set := m.devSettings(ctx, s.WorkspaceID)
	d := DevSessionDetail{DevSession: s, Draft: m.openDraft(s.draft), Base: m.openDraft(s.base), Messages: []DevMessage{}, TokenLimit: set.Tokens, MayPreview: set.Preview}
	d.Changes = devChanges(s.Kind, d.Base, d.Draft)
	d.Changed = s.ItemID == "" && s.State != devSaved || !reflect.DeepEqual(d.Base, d.Draft)
	rows, err := m.DB.Query(ctx, `SELECT id,role,body,at FROM (SELECT id,role,body,at FROM flow_dev_messages WHERE session_id=$1 ORDER BY id DESC LIMIT 400) x ORDER BY id`, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the conversation")
		return
	}
	for rows.Next() {
		var msg DevMessage
		var sealed string
		if rows.Scan(&msg.ID, &msg.Role, &sealed, &msg.At) != nil {
			continue
		}
		mid, role, at := msg.ID, msg.Role, msg.At
		if raw, err := m.Vault.Open(sealed); err == nil {
			_ = json.Unmarshal([]byte(raw), &msg)
		}
		msg.ID, msg.Role, msg.At = mid, role, at
		d.Messages = append(d.Messages, msg)
	}
	rows.Close()
	d.Runs = m.devRuns(ctx, id, 20)
	if t, ok := m.devTyping.Load(id); ok && s.State == devWorking {
		d.Typing = t.(string)
	}
	if s.Kind == "app" && s.build != "" {
		app := s.ItemID
		if app == "" {
			app = s.appID
		}
		var path string
		if m.DB.QueryRow(ctx, `SELECT path FROM apps WHERE id::text=$1`, app).Scan(&path) == nil {
			d.Preview = "/apps/" + path + "?preview=" + s.build
		}
	}
	if s.ItemID != "" {
		// Someone may have saved the item since the session began.
		var v int
		var by string
		table := map[string]string{"script": "actions", "flow": "flows", "app": "apps"}[s.Kind]
		if m.DB.QueryRow(ctx, `SELECT version,updated_by FROM `+table+` WHERE id::text=$1`, s.ItemID).Scan(&v, &by) == nil && v != s.BaseVersion {
			d.SavedChange = by
		}
	}
	platform.JSON(w, status, d)
}

// devChanges are how a draft differs from what the session began with.
func devChanges(kind string, base, draft DevDraft) []DevChange {
	out := []DevChange{}
	meta := func(d DevDraft) string {
		if d.Name == "" && d.Description == "" && d.Runtime == "" && len(d.Settings) == 0 {
			return ""
		}
		v := map[string]any{"name": d.Name, "description": d.Description}
		if kind == "script" {
			v["runtime"], v["settings"], v["arguments"] = d.Runtime, d.Settings, d.Arguments
		}
		if kind == "app" {
			v["path"] = d.Path
		}
		b, _ := json.MarshalIndent(v, "", "  ")
		return string(b)
	}
	if a, b := meta(base), meta(draft); a != b {
		c := "changed"
		if a == "" {
			c = "added"
		}
		out = append(out, DevChange{Kind: c, Path: "Details", Before: a, After: b})
	}
	if kind == "flow" && base.Graph != nil && draft.Graph != nil {
		text := func(g *Graph, id string) string {
			n := g.node(id)
			if n == nil {
				return ""
			}
			c := *n
			c.Position = [2]float64{}
			b, _ := json.MarshalIndent(c, "", "  ")
			return string(b)
		}
		for _, c := range graphChanges(*base.Graph, *draft.Graph) {
			out = append(out, DevChange{Kind: c.Kind, Path: c.Name, Fields: c.Fields, Before: text(base.Graph, c.Node), After: text(draft.Graph, c.Node)})
		}
		if e, f := edgeText(base.Graph), edgeText(draft.Graph); e != f {
			out = append(out, DevChange{Kind: "changed", Path: "Connections", Before: e, After: f})
		}
		return out
	}
	names := slices.Collect(maps.Keys(base.Files))
	for p := range draft.Files {
		if _, ok := base.Files[p]; !ok {
			names = append(names, p)
		}
	}
	slices.Sort(names)
	for _, p := range names {
		a, was := base.Files[p]
		b, is := draft.Files[p]
		switch {
		case !was:
			out = append(out, DevChange{Kind: "added", Path: p, After: b})
		case !is:
			out = append(out, DevChange{Kind: "removed", Path: p, Before: a})
		case a != b:
			out = append(out, DevChange{Kind: "changed", Path: p, Before: a, After: b})
		}
	}
	return out
}

// edgeText is a graph's connections, one a line.
func edgeText(g *Graph) string {
	name := func(id string) string {
		if n := g.node(id); n != nil {
			return n.Name
		}
		return id
	}
	lines := []string{}
	for _, e := range g.Edges {
		l := name(e.Source)
		if e.SourceHandle != "" {
			l += " (" + e.SourceHandle + ")"
		}
		lines = append(lines, l+" to "+name(e.Target))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// DevUpdateInput changes a session; what is left out stays.
type DevUpdateInput struct {
	Title      *string   `json:"title,omitempty"`
	Credential string    `json:"credential,omitempty"`
	Model      string    `json:"model,omitempty"`
	Skills     []string  `json:"skills,omitempty"`
	Draft      *DevDraft `json:"draft,omitempty"`
}

func (m *Module) updateDev(w http.ResponseWriter, r *http.Request) {
	s, set, ok := m.devOf(w, r)
	if !ok {
		return
	}
	var in DevUpdateInput
	if !devBody(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Title != nil {
		if s.Title = strings.TrimSpace(*in.Title); s.Title == "" || utf8.RuneCountInString(s.Title) > 100 {
			platform.Error(w, 400, "Name the session, in at most 100 characters")
			return
		}
	}
	var err error
	if in.Credential != "" || in.Model != "" {
		if in.Credential == "" {
			in.Credential = s.Credential
		}
		if s.Credential, s.Model, err = m.devModel(ctx, workspaces.Caller(ctx), s.origin, set, in.Credential, in.Model); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	if in.Skills != nil {
		if s.Skills, err = m.devSkillsOf(ctx, s.origin, s.Kind, in.Skills); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	if in.Draft != nil {
		if s.State == devWorking {
			platform.Error(w, 409, "The session is working; stop it before you change its draft")
			return
		}
		if err := checkDraft(s.Kind, in.Draft); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		s.draft = m.sealDraft(m.takeDraft(m.openDraft(s.draft), *in.Draft))
		if s.State == devSaved {
			s.State = devReady
		}
	}
	skills, _ := json.Marshal(s.Skills)
	// A turn that began meanwhile owns the state and the draft.
	tag, err := m.DB.Exec(ctx, `UPDATE flow_dev_sessions SET title=$2,credential=$3,model=$4,skills=$5,draft=CASE WHEN $6 THEN $7 ELSE draft END,state=CASE WHEN $6 THEN $8 ELSE state END,updated_at=now()
 WHERE id=$1 AND (NOT $6 OR state<>'working' OR heartbeat<now()-interval '2 minutes')`, s.ID, s.Title, s.Credential, s.Model, skills, in.Draft != nil, s.draft, s.State)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The session changed; try again")
		return
	}
	m.publishDev(ctx, s.ID)
	m.answerDev(w, r, s.ID, 200)
}

// archiveDev deletes a session from the person's list, with the draft app
// its previews used.
func (m *Module) archiveDev(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	s, err := m.readDev(ctx, r.PathValue("id"))
	if err != nil || s.userID != platform.CurrentUser(r).ID {
		platform.Error(w, 404, "Session not found")
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE flow_dev_sessions SET archived_at=now(),state='ready' WHERE id=$1`, s.ID); err != nil {
		platform.Error(w, 500, "Could not delete the session")
		return
	}
	m.cancelTurn(s.ID)
	if s.appID != "" {
		_, _ = m.DB.Exec(ctx, `DELETE FROM app_builds WHERE app_id IN (SELECT id FROM apps WHERE id::text=$1 AND draft)`, s.appID)
		_, _ = m.DB.Exec(ctx, `DELETE FROM apps WHERE id::text=$1 AND draft`, s.appID)
	}
	platform.Audit(m.DB, r, "ai.session.delete", s.ID, "success")
	m.publishDev(ctx, s.ID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) sendDev(w http.ResponseWriter, r *http.Request) {
	s, _, ok := m.devOf(w, r)
	if !ok {
		return
	}
	var in DevMessageInput
	if !devBody(w, r, &in) {
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" || utf8.RuneCountInString(in.Text) > maxDevPrompt {
		platform.Error(w, 400, fmt.Sprintf("Write what you want, in at most %d characters", maxDevPrompt))
		return
	}
	files, err := readFiles(in.Attachments)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if s.State == devWorking {
		platform.Error(w, 409, "The session is still working. Stop it, or wait for it")
		return
	}
	if in.Draft != nil {
		if err := checkDraft(s.Kind, in.Draft); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		s.draft = m.sealDraft(m.takeDraft(m.openDraft(s.draft), *in.Draft))
	}
	if err := m.startTurn(r.Context(), r, &s, in.Text, files); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	m.answerDev(w, r, s.ID, 202)
}

// startTurn records a person's message and lets the model work on it.
func (m *Module) startTurn(ctx context.Context, r *http.Request, s *DevSession, text string, files []devFile) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return errors.New("Session storage unavailable")
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE flow_dev_sessions SET state='working',doing='Thinking',error='',draft=$2,heartbeat=now(),updated_at=now()
 WHERE id=$1 AND archived_at IS NULL AND (state<>'working' OR heartbeat<now()-interval '2 minutes')`, s.ID, s.draft)
	if err != nil {
		return errors.New("Could not start the turn")
	}
	if tag.RowsAffected() == 0 {
		return errors.New("The session is still working. Stop it, or wait for it")
	}
	msg := DevMessage{Text: text}
	for _, f := range files {
		msg.Attachments = append(msg.Attachments, f.DevAttachment)
		if _, err := tx.Exec(ctx, `INSERT INTO flow_dev_attachments(id,session_id,name,media_type,size,data) VALUES($1,$2,$3,$4,$5,$6)`,
			f.ID, s.ID, f.Name, f.MediaType, f.Size, m.Vault.Seal(base64.StdEncoding.EncodeToString(f.data))); err != nil {
			return errors.New("Could not keep the attachment")
		}
	}
	if err := m.addMessage(ctx, tx, s.ID, "user", msg); err != nil {
		return errors.New("Could not keep the message")
	}
	if err := tx.Commit(ctx); err != nil {
		return errors.New("Could not start the turn")
	}
	platform.Audit(m.DB, r, "ai.session.message", s.ID, "success")
	// The turn outlives the request, keeping its caller and delegation.
	turnCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), devTurnLimit)
	m.devCancels.Store(s.ID, cancel)
	u := workspaces.Caller(ctx)
	go func() {
		defer cancel()
		defer m.devCancels.Delete(s.ID)
		m.devTurn(turnCtx, u, s.ID, text, files)
	}()
	m.publishDev(ctx, s.ID)
	return nil
}

func (m *Module) addMessage(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id, role string, msg DevMessage) error {
	b, _ := json.Marshal(msg)
	var n int64
	return q.QueryRow(ctx, `INSERT INTO flow_dev_messages(session_id,role,body) VALUES($1,$2,$3) RETURNING id`, id, role, m.Vault.Seal(string(b))).Scan(&n)
}

func (m *Module) cancelTurn(id string) {
	if c, ok := m.devCancels.Load(id); ok {
		c.(context.CancelFunc)()
	}
}

func (m *Module) stopDev(w http.ResponseWriter, r *http.Request) {
	s, _, ok := m.devOf(w, r)
	if !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE flow_dev_sessions SET state='ready',doing='',error='Stopped by you',updated_at=now() WHERE id=$1 AND state='working'`, s.ID)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The session is not working")
		return
	}
	m.cancelTurn(s.ID)
	m.publishDev(r.Context(), s.ID)
	m.answerDev(w, r, s.ID, 200)
}

// discardDev puts the draft back to what the session began with, or was
// last saved as.
func (m *Module) discardDev(w http.ResponseWriter, r *http.Request) {
	s, _, ok := m.devOf(w, r)
	if !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE flow_dev_sessions SET draft=base,state='ready',error='',updated_at=now() WHERE id=$1 AND (state<>'working' OR heartbeat<now()-interval '2 minutes')`, s.ID)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The session is still working. Stop it first")
		return
	}
	platform.Audit(m.DB, r, "ai.session.discard", s.ID, "success")
	m.publishDev(r.Context(), s.ID)
	m.answerDev(w, r, s.ID, 200)
}

// DevSaveInput saves the draft. Name and Path are a new item's; Replace
// saves over a version someone else saved since the session began.
type DevSaveInput struct {
	Name    string `json:"name,omitempty"`
	Path    string `json:"path,omitempty"`
	Replace bool   `json:"replace,omitempty"`
}

// saveDev saves the draft through the item's own API, as the person.
func (m *Module) saveDev(w http.ResponseWriter, r *http.Request) {
	s, _, ok := m.devOf(w, r)
	if !ok {
		return
	}
	var in DevSaveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if s.State == devWorking {
		platform.Error(w, 409, "The session is still working. Stop it, or wait for it")
		return
	}
	ctx, u, k := r.Context(), workspaces.Caller(r.Context()), devKinds[s.Kind]
	d := m.openDraft(s.draft)
	if in.Name = strings.TrimSpace(in.Name); in.Name != "" {
		d.Name = in.Name
	}
	if in.Path != "" {
		d.Path = in.Path
	}
	if d.Name == "" {
		platform.Error(w, 400, "Name the "+k.name)
		return
	}
	note := "AI Session: " + s.Title
	version := s.BaseVersion
	target := s.ItemID
	var was savedItem
	if target != "" {
		var err error
		if was, _, err = m.devItem(ctx, u, s.Kind, target); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		if was.Version != version && !in.Replace {
			platform.Error(w, 409, "The "+k.name+" was saved by "+was.UpdatedBy+" since this session began. Look at their version, or save over it")
			return
		}
		version = was.Version
	}
	body := map[string]any{"workspaceId": s.WorkspaceID, "name": d.Name, "description": d.Description}
	switch s.Kind {
	case "script":
		body["runtime"], body["settings"], body["script"], body["arguments"], body["message"] = d.Runtime, d.Settings, d.script(), d.Arguments, clipNote(note)
		if target != "" {
			body["version"], body["schema"] = version, was.Schema
		}
	case "flow":
		body["kind"], body["graph"], body["note"] = KindGraph, d.Graph, clipNote(note)
		if target != "" {
			body["version"] = version
		}
	case "app":
		if d.Path == "" {
			d.Path = slugOf(d.Name)
		}
		body["framework"], body["files"], body["path"] = d.Framework, d.Files, d.Path
		body["access"], body["runAs"], body["settings"], body["tables"] = "members", "publisher", map[string]any{}, []any{}
		if target == "" && s.appID != "" {
			// The app the previews used becomes the app.
			var it savedItem
			if err := m.devRead(ctx, u, "GET", "/api/apps/"+s.appID, nil, &it); err == nil {
				target, version, was = s.appID, it.Version, it
			}
		}
		if target != "" {
			body["version"], body["access"], body["runAs"], body["settings"], body["tables"] = version, was.Access, was.RunAs, was.Settings, was.Tables
		}
	}
	method, path := "POST", k.api
	if target != "" {
		method, path = "PUT", k.api+"/"+target
	}
	// The caller's own headers go along: a Flow that acts unattended asks
	// for a recent sign-in.
	header := http.Header{}
	for _, h := range []string{"Cookie", "Authorization", "X-WMI-Request"} {
		if v := r.Header.Values(h); len(v) > 0 {
			header[h] = v
		}
	}
	code, raw, _, err := m.devCall(ctx, u, method, path, body, header)
	if err != nil {
		platform.Error(w, 503, err.Error())
		return
	}
	if code/100 != 2 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(raw)
		return
	}
	var saved savedItem
	if json.Unmarshal(raw, &saved) != nil || saved.ID == "" {
		platform.Error(w, 500, "The "+k.name+" was saved, but its version could not be read")
		return
	}
	// What was saved is what the next changes are compared with.
	if _, fresh, err := m.devItem(ctx, u, s.Kind, saved.ID); err == nil {
		d = fresh
	}
	sealed := m.sealDraft(d)
	if _, err := m.DB.Exec(ctx, `UPDATE flow_dev_sessions SET item_id=$2,base_version=$3,draft=$4,base=$4,seen=CASE WHEN seen=draft THEN $4 ELSE seen END,state='saved',error='',title=CASE WHEN item_id IS NULL THEN $5 ELSE title END,app_id=NULL,updated_at=now() WHERE id=$1`,
		s.ID, saved.ID, saved.Version, sealed, d.Name); err != nil {
		platform.Error(w, 500, "The "+k.name+" was saved, but the session could not record it")
		return
	}
	platform.Audit(m.DB, r, "ai.session.save", s.ID, "success")
	m.publishDev(ctx, s.ID)
	m.answerDev(w, r, s.ID, 200)
}

// slugOf makes an app's path of its name.
func slugOf(name string) string {
	s := strings.Trim(strings.ReplaceAll(idUnsafe.ReplaceAllString(strings.ToLower(name), "-"), "_", "-"), "-")
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	if s == "" {
		s = "app"
	}
	return s
}

func (m *Module) devAttachment(w http.ResponseWriter, r *http.Request) {
	s, _, ok := m.devOf(w, r)
	if !ok {
		return
	}
	data, a, err := m.readAttachment(r.Context(), s.ID, r.PathValue("attachment"))
	if err != nil {
		platform.Error(w, 404, "Attachment not found")
		return
	}
	w.Header().Set("Content-Type", a.MediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(data)
}

func (m *Module) readAttachment(ctx context.Context, session, id string) ([]byte, DevAttachment, error) {
	a := DevAttachment{ID: id}
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT name,media_type,size,data FROM flow_dev_attachments WHERE id::text=$1 AND session_id::text=$2`, id, session).Scan(&a.Name, &a.MediaType, &a.Size, &sealed); err != nil {
		return nil, a, err
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, a, err
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	return data, a, err
}

// devUse is a session's use of its model Credential. It belongs to the
// workspace the session was started in, whose limits count what it uses.
func devUse(s DevSession) credentials.Use {
	return credentials.Use{Workspace: s.origin, UserID: s.userID, Flow: s.Title, Node: "AI Session", Credential: s.Credential}
}
