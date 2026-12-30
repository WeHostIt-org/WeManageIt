package flows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// What AI Sessions may use in a workspace is its administrators' choice:
// whether they are there at all, which model Credentials, how many tokens,
// which tools, which MCP servers and which skills. A fork follows the
// workspace it was made from, so making one gets around none of it.

const (
	defaultDevTokens = 2_000_000
	maxDevTokens     = 1_000_000_000
	maxDevServers    = 20
	maxDevSkills     = 100
	maxDevSkill      = 32 << 10
)

// DevSettings are a workspace's.
type DevSettings struct {
	WorkspaceID string `json:"workspaceId"`
	// Follows names the workspace a fork takes these from.
	Follows string `json:"follows,omitempty"`
	// Shown is whether AI Sessions are there for the workspace's developers.
	Shown bool `json:"shown"`
	// Credentials are the model Credentials sessions may use; none means
	// any the person may use.
	Credentials []string `json:"credentials"`
	// Tokens is what one session may use.
	Tokens int64 `json:"tokens"`
	// Preview lets the model start preview jobs, ReadWorkspace look at the
	// workspace's other items, and WebSearch search with its provider.
	Preview       bool        `json:"preview"`
	ReadWorkspace bool        `json:"readWorkspace"`
	WebSearch     bool        `json:"webSearch"`
	Servers       []DevServer `json:"servers"`
	Version       int         `json:"version"`
	// MayChange, Models and Skills are for the caller.
	MayChange bool            `json:"mayChange"`
	Models    []DevCredential `json:"models"`
	Skills    []DevSkill      `json:"skills"`
}

// DevServer is an MCP server sessions may use. Tools are the only ones
// offered, when given; Exclude the ones left out.
type DevServer struct {
	Name       string   `json:"name"`
	URL        string   `json:"url"`
	Credential string   `json:"credential,omitempty"`
	Tools      []string `json:"tools"`
	Exclude    []string `json:"exclude"`
	// Count is how many tools the server had when they were chosen.
	Count int `json:"count"`
}

// DevCredential is a model Credential the person may start a session with.
type DevCredential struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Model    string   `json:"model"`
	Models   []string `json:"models"`
}

// DevSkill is an instruction sessions read. Applies is always, script, flow
// or app (read when the session makes one), or asked: the model reads it
// when its description fits the work.
type DevSkill struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Applies     string    `json:"applies"`
	Content     string    `json:"content"`
	Version     int       `json:"version"`
	UpdatedBy   string    `json:"updatedBy"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (m *Module) registerDevSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai-sessions/settings", m.getDevSettings)
	mux.HandleFunc("PUT /api/ai-sessions/settings", m.putDevSettings)
	mux.HandleFunc("POST /api/ai-sessions/settings/tools", m.devServerTools)
	mux.HandleFunc("POST /api/ai-sessions/skills", m.saveDevSkill)
	mux.HandleFunc("PUT /api/ai-sessions/skills/{skill}", m.saveDevSkill)
	mux.HandleFunc("POST /api/ai-sessions/skills/{skill}/archive", m.archiveDevSkill)
}

// devRoot is the workspace whose settings apply: a fork's parent, and its
// parent's when that is a fork too.
func (m *Module) devRoot(ctx context.Context, workspace string) (string, string) {
	id, name := workspace, ""
	for range 10 {
		var parent, parentName string
		if m.DB.QueryRow(ctx, `SELECT k.parent_id::text,w.name FROM workspace_forks k JOIN workspaces w ON w.id=k.parent_id WHERE k.fork_id::text=$1`, id).Scan(&parent, &parentName) != nil {
			break
		}
		id, name = parent, parentName
	}
	return id, name
}

func (m *Module) devSettings(ctx context.Context, workspace string) DevSettings {
	root, name := m.devRoot(ctx, workspace)
	s := DevSettings{Shown: true, Tokens: defaultDevTokens, Preview: true, ReadWorkspace: true}
	var raw []byte
	var shown bool
	var version int
	if m.DB.QueryRow(ctx, `SELECT shown,settings,version FROM flow_dev_settings WHERE workspace_id::text=$1`, root).Scan(&shown, &raw, &version) == nil {
		_ = json.Unmarshal(raw, &s)
		s.Shown, s.Version = shown, version
	}
	s.WorkspaceID, s.Follows = workspace, name
	if s.Credentials == nil {
		s.Credentials = []string{}
	}
	if s.Servers == nil {
		s.Servers = []DevServer{}
	}
	s.Models, s.Skills = []DevCredential{}, []DevSkill{}
	return s
}

// devCredentials are the model Credentials u may start a session with in a
// workspace, in the order its settings give.
func (m *Module) devCredentials(ctx context.Context, u platform.User, workspace string, set DevSettings) []DevCredential {
	root, _ := m.devRoot(ctx, workspace)
	out := []DevCredential{}
	places := []string{workspace}
	if root != workspace {
		places = append(places, root)
	}
	for _, place := range places {
		for _, ref := range m.buildRefs(ctx, u, place) {
			p, ok := llm.ProviderOf(ref.Type)
			if !ok || !p.Chat || len(set.Credentials) > 0 && !slices.Contains(set.Credentials, ref.ID) {
				continue
			}
			c := DevCredential{ID: ref.ID, Name: ref.Name, Provider: p.Title, Models: p.Models}
			if p.API == "anthropic" {
				c.Model = defaultBuildModel
			} else if len(p.Models) > 0 {
				c.Model = p.Models[0]
			}
			out = append(out, c)
		}
	}
	if len(set.Credentials) > 0 {
		slices.SortStableFunc(out, func(a, b DevCredential) int {
			return slices.Index(set.Credentials, a.ID) - slices.Index(set.Credentials, b.ID)
		})
	}
	return out
}

func (m *Module) getDevSettings(w http.ResponseWriter, r *http.Request) {
	ws, role, ok := m.aiWorkspace(w, r, r.URL.Query().Get("workspaceId"))
	if !ok {
		return
	}
	m.answerDevSettings(w, r, ws, role)
}

func (m *Module) answerDevSettings(w http.ResponseWriter, r *http.Request, ws, role string) {
	ctx := r.Context()
	s := m.devSettings(ctx, ws)
	s.MayChange = (role == "owner" || role == "admin") && s.Follows == ""
	if role == "owner" || role == "admin" || role == "developer" {
		s.Models = m.devCredentials(ctx, workspaces.Caller(ctx), ws, s)
		s.Skills = m.devSkills(ctx, ws)
	} else {
		// Others learn only whether the page is there.
		s.Servers, s.Credentials = []DevServer{}, []string{}
	}
	platform.JSON(w, 200, s)
}

// devAdmin checks that the caller administers the workspace, which is no
// fork.
func (m *Module) devAdmin(w http.ResponseWriter, r *http.Request, workspace string) (string, bool) {
	ws, role, ok := m.aiWorkspace(w, r, workspace)
	if !ok {
		return "", false
	}
	if role != "owner" && role != "admin" {
		platform.Error(w, 403, "Only the workspace's administrators change this")
		return "", false
	}
	if !workspaces.Exists(r.Context(), m.DB, ws) {
		platform.Error(w, 404, "Workspace not found")
		return "", false
	}
	if _, parent := m.devRoot(r.Context(), ws); parent != "" {
		platform.Error(w, 409, "This workspace is a fork and follows the settings of "+parent)
		return "", false
	}
	return ws, true
}

func (s *DevServer) check() error {
	s.Name, s.URL = strings.TrimSpace(s.Name), strings.TrimSpace(s.URL)
	if s.Name == "" || utf8.RuneCountInString(s.Name) > 80 {
		return errors.New("Name each MCP server, in at most 80 characters")
	}
	u, err := url.Parse(s.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return fmt.Errorf("Give the http or https address of %s; its key goes in a Credential", s.Name)
	}
	if len(s.Tools) > 0 && len(s.Exclude) > 0 {
		return fmt.Errorf("List the tools of %s to offer or the ones to leave out, not both", s.Name)
	}
	if s.Tools == nil {
		s.Tools = []string{}
	}
	if s.Exclude == nil {
		s.Exclude = []string{}
	}
	for _, t := range append(slices.Clone(s.Tools), s.Exclude...) {
		if !toolName.MatchString(t) {
			return fmt.Errorf("%s is not a tool's name", t)
		}
	}
	return nil
}

// DevSettingsInput changes a workspace's settings.
type DevSettingsInput struct {
	WorkspaceID   string      `json:"workspaceId"`
	Shown         bool        `json:"shown"`
	Credentials   []string    `json:"credentials"`
	Tokens        int64       `json:"tokens"`
	Preview       bool        `json:"preview"`
	ReadWorkspace bool        `json:"readWorkspace"`
	WebSearch     bool        `json:"webSearch"`
	Servers       []DevServer `json:"servers"`
	Version       int         `json:"version"`
}

func (m *Module) putDevSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DevSettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ws, ok := m.devAdmin(w, r, in.WorkspaceID)
	if !ok {
		return
	}
	bad := func(why string) { platform.Error(w, 400, why) }
	if in.Tokens < 1000 || in.Tokens > maxDevTokens {
		bad("Tokens per session is 1,000 to 1,000,000,000")
		return
	}
	if len(in.Servers) > maxDevServers {
		bad(fmt.Sprintf("Add at most %d MCP servers", maxDevServers))
		return
	}
	names := map[string]bool{}
	refs := m.buildRefs(r.Context(), workspaces.Caller(r.Context()), ws)
	known := func(id string) bool {
		return slices.ContainsFunc(refs, func(c buildRef) bool { return c.ID == id })
	}
	was := m.devSettings(r.Context(), ws)
	for i := range in.Servers {
		s := &in.Servers[i]
		if err := s.check(); err != nil {
			bad(err.Error())
			return
		}
		if names[strings.ToLower(s.Name)] {
			bad("Two MCP servers are named " + s.Name)
			return
		}
		names[strings.ToLower(s.Name)] = true
		if s.Credential != "" && !known(s.Credential) && !slices.ContainsFunc(was.Servers, func(o DevServer) bool { return o.Credential == s.Credential }) {
			bad("Choose one of this workspace's Credentials for " + s.Name)
			return
		}
	}
	for _, id := range in.Credentials {
		if !known(id) && !slices.Contains(was.Credentials, id) {
			bad("Choose this workspace's model Credentials")
			return
		}
	}
	b, _ := json.Marshal(map[string]any{"credentials": in.Credentials, "tokens": in.Tokens, "preview": in.Preview, "readWorkspace": in.ReadWorkspace, "webSearch": in.WebSearch, "servers": in.Servers})
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO flow_dev_settings(workspace_id,shown,settings,updated_by) SELECT $1,$2,$3,$4 WHERE $5=0
 ON CONFLICT(workspace_id) DO NOTHING`, ws, in.Shown, b, platform.CurrentUser(r).Username, in.Version)
	if err == nil && tag.RowsAffected() == 0 {
		tag, err = m.DB.Exec(r.Context(), `UPDATE flow_dev_settings SET shown=$2,settings=$3,updated_by=$4,updated_at=now(),version=version+1 WHERE workspace_id::text=$1 AND version=$5`,
			ws, in.Shown, b, platform.CurrentUser(r).Username, in.Version)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone changed these settings meanwhile. Reload the page first")
		return
	}
	platform.Audit(m.DB, r, "ai.session.settings", ws, "success")
	_ = live.Publish(r.Context(), m.DB, "/ai-sessions/settings")
	_, role, _ := m.aiWorkspace(w, r, ws)
	m.answerDevSettings(w, r, ws, role)
}

// openServer opens a session with an MCP server, as the person: its
// Credential is one they may use.
func (m *Module) openServer(ctx context.Context, userID, workspace, title string, s DevServer) (*mcpSession, error) {
	sess := &mcpSession{}
	use := credentials.Use{Workspace: workspace, UserID: userID, Flow: title, Node: "MCP server " + s.Name, Credential: s.Credential}
	sess.send = func(ctx context.Context, body []byte, headers map[string]string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", s.URL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if s.Credential != "" {
			if m.Credentials == nil {
				return nil, errNoCredentials
			}
			return m.Credentials.Do(ctx, use, req)
		}
		return m.egressClient(ctx, 2*time.Minute).Do(req)
	}
	if err := sess.open(ctx, s.Tools, s.Exclude); err != nil {
		return nil, err
	}
	return sess, nil
}

// DevTool is a tool an MCP server lists.
type DevTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// ReadOnly is what the server says about it.
	ReadOnly bool `json:"readOnly"`
}

// DevServerInput asks which tools a server has.
type DevServerInput struct {
	WorkspaceID string `json:"workspaceId"`
	URL         string `json:"url"`
	Credential  string `json:"credential,omitempty"`
}

func (m *Module) devServerTools(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DevServerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ws, ok := m.devAdmin(w, r, in.WorkspaceID)
	if !ok {
		return
	}
	s := DevServer{Name: "MCP server", URL: in.URL, Credential: in.Credential}
	if err := s.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	sess, err := m.openServer(ctx, platform.CurrentUser(r).ID, ws, "AI in This Workspace", s)
	if err != nil {
		platform.Error(w, 502, "The server's tools could not be read: "+err.Error())
		return
	}
	out := []DevTool{}
	for _, t := range sess.tools {
		out = append(out, DevTool{Name: t.Name, Description: clipResult(t.Description, 600), ReadOnly: t.readOnly()})
	}
	platform.JSON(w, 200, out)
}

func (m *Module) devSkills(ctx context.Context, workspace string) []DevSkill {
	root, _ := m.devRoot(ctx, workspace)
	out := []DevSkill{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,workspace_id::text,name,description,applies,content,version,updated_by,updated_at FROM flow_dev_skills
 WHERE workspace_id::text=$1 AND archived_at IS NULL ORDER BY lower(name)`, root)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var s DevSkill
		if rows.Scan(&s.ID, &s.WorkspaceID, &s.Name, &s.Description, &s.Applies, &s.Content, &s.Version, &s.UpdatedBy, &s.UpdatedAt) == nil {
			out = append(out, s)
		}
	}
	return out
}

// devSkillsOf are the skills a session uses: the ones picked, or all that
// fit its kind.
func (m *Module) devSkillsOf(ctx context.Context, workspace, kind string, picked []string) ([]string, error) {
	all := m.devSkills(ctx, workspace)
	out := []string{}
	for _, s := range all {
		if picked == nil && (s.Applies == "always" || s.Applies == "asked" || s.Applies == kind) || slices.Contains(picked, s.ID) {
			out = append(out, s.ID)
		}
	}
	if picked != nil && len(out) != len(picked) {
		return nil, errors.New("Choose this workspace's skills")
	}
	return out, nil
}

// DevSkillInput saves a skill.
type DevSkillInput struct {
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Applies     string `json:"applies"`
	Content     string `json:"content"`
	Version     int    `json:"version"`
}

func (m *Module) saveDevSkill(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DevSkillInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, id := r.Context(), r.PathValue("skill")
	if id != "" && m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM flow_dev_skills WHERE id::text=$1 AND archived_at IS NULL`, id).Scan(&in.WorkspaceID) != nil {
		platform.Error(w, 404, "Skill not found")
		return
	}
	ws, ok := m.devAdmin(w, r, in.WorkspaceID)
	if !ok {
		return
	}
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		platform.Error(w, 400, "Name the skill, in at most 80 characters")
		return
	case utf8.RuneCountInString(in.Description) > 500:
		platform.Error(w, 400, "Keep the description to 500 characters")
		return
	case !slices.Contains([]string{"always", "script", "flow", "app", "asked"}, in.Applies):
		platform.Error(w, 400, "applies is always, script, flow, app or asked")
		return
	case in.Applies == "asked" && in.Description == "":
		platform.Error(w, 400, "Say in the description when the skill fits: the model decides by it")
		return
	case strings.TrimSpace(in.Content) == "" || len(in.Content) > maxDevSkill:
		platform.Error(w, 400, "Write the instructions, in at most 32 KB")
		return
	}
	user := platform.CurrentUser(r).Username
	var tag pgconn.CommandTag
	var err error
	if id == "" {
		if len(m.devSkills(ctx, ws)) >= maxDevSkills {
			platform.Error(w, 409, fmt.Sprintf("A workspace has at most %d skills", maxDevSkills))
			return
		}
		id = platform.ID()
		tag, err = m.DB.Exec(ctx, `INSERT INTO flow_dev_skills(id,workspace_id,name,description,applies,content,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			id, ws, in.Name, in.Description, in.Applies, in.Content, user)
	} else {
		tag, err = m.DB.Exec(ctx, `UPDATE flow_dev_skills SET name=$2,description=$3,applies=$4,content=$5,updated_by=$6,updated_at=now(),version=version+1 WHERE id=$1 AND version=$7 AND archived_at IS NULL`,
			id, in.Name, in.Description, in.Applies, in.Content, user, in.Version)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "A skill in this workspace already has that name")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the skill")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone changed this skill meanwhile. Reload the page first")
		return
	}
	platform.Audit(m.DB, r, "ai.skill.save", id, "success")
	_ = live.Publish(ctx, m.DB, "/ai-sessions/settings")
	for _, s := range m.devSkills(ctx, ws) {
		if s.ID == id {
			platform.JSON(w, 200, s)
			return
		}
	}
	platform.Error(w, 500, "Could not read the skill")
}

func (m *Module) archiveDevSkill(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var ws string
	ctx, id := r.Context(), r.PathValue("skill")
	if m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM flow_dev_skills WHERE id::text=$1 AND archived_at IS NULL`, id).Scan(&ws) != nil {
		platform.Error(w, 404, "Skill not found")
		return
	}
	if _, ok := m.devAdmin(w, r, ws); !ok {
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE flow_dev_skills SET archived_at=now(),updated_by=$2 WHERE id=$1`, id, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not delete the skill")
		return
	}
	platform.Audit(m.DB, r, "ai.skill.delete", id, "success")
	_ = live.Publish(ctx, m.DB, "/ai-sessions/settings")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
