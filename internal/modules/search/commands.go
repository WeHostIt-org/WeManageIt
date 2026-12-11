package search

import (
	"net/http"
	"strings"

	"wemanageit/internal/platform"
)

// Command is something the palette can do. A command with a Method calls
// that endpoint (with its own checks, step-up and approvals); one with a
// Page navigates.
type Command struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Target is the hit a contextual command acts on.
	Target *Ref   `json:"target,omitempty"`
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
	Body   any    `json:"body,omitempty"`
	Page   string `json:"page,omitempty"`
	// Confirm is none, confirm or step-up.
	Confirm  string   `json:"confirm"`
	Keywords []string `json:"keywords,omitempty"`
}

// SearchCommands lists the commands the caller may run.
type SearchCommands struct {
	Commands []Command `json:"commands"`
}

// globalCommands go somewhere or do something without a target.
var globalCommands = []Command{
	{ID: "server.add", Title: "Add a server", Page: "Environments", Confirm: "none", Keywords: []string{"new", "agent", "enrol"}},
	{ID: "stack.new", Title: "New Compose stack", Page: "Compose stacks", Confirm: "none", Keywords: []string{"create", "compose"}},
	{ID: "action.new", Title: "New Action", Page: "Actions", Confirm: "none", Keywords: []string{"script", "create"}},
	{ID: "monitor.new", Title: "New uptime monitor", Page: "Monitors", Confirm: "none", Keywords: []string{"uptime", "check"}},
	{ID: "search.page", Title: "Open the search page", Page: "Search", Confirm: "none", Keywords: []string{"find", "query"}},
	{ID: "audit.open", Title: "Open the audit trail", Page: "Audit", Confirm: "none", Keywords: []string{"history", "log"}},
	{ID: "search.rebuild", Title: "Rebuild the search index", Method: "POST", Path: "/api/search/rebuild", Confirm: "confirm", Keywords: []string{"reindex"}},
}

// contextual are commands on a hit of a type; {id}, {env} and {container}
// are filled in from the hit.
var contextual = map[string][]Command{
	"container": {
		{ID: "container.restart", Title: "Restart {name}", Method: "POST", Path: "/api/environments/{env}/containers/{container}/restart", Confirm: "confirm"},
		{ID: "container.stop", Title: "Stop {name}", Method: "POST", Path: "/api/environments/{env}/containers/{container}/stop", Confirm: "confirm"},
		{ID: "container.start", Title: "Start {name}", Method: "POST", Path: "/api/environments/{env}/containers/{container}/start", Confirm: "none"},
		{ID: "container.logs", Title: "Logs of {name}", Page: "logs", Confirm: "none"},
	},
	"stack": {
		{ID: "stack.deploy", Title: "Redeploy {name}", Method: "POST", Path: "/api/stacks/{id}/deploy", Body: map[string]any{}, Confirm: "step-up"},
		{ID: "stack.logs", Title: "Logs of {name}", Page: "logs", Confirm: "none"},
	},
	"server": {
		{ID: "server.terminal", Title: "Open a terminal on {name}", Page: "terminal", Confirm: "none"},
		{ID: "server.logs", Title: "Logs on {name}", Page: "logs", Confirm: "none"},
	},
	"action": {{ID: "action.run", Title: "Run {name}…", Page: "run", Confirm: "none"}},
	"flow":   {{ID: "flow.run", Title: "Run {name}…", Page: "run", Confirm: "none"}},
}

// may reports whether a command's endpoint is open to the caller; a
// navigation command is.
func (m *Module) may(r *http.Request, c Command) bool {
	if c.Method == "" {
		return true
	}
	if m.CanRun == nil {
		return false
	}
	return m.CanRun(r, c.Method, c.Path)
}

func fill(c Command, h Hit) Command {
	rep := strings.NewReplacer("{id}", h.ID, "{name}", h.Name, "{env}", h.Nav.EnvironmentID, "{container}", h.Nav.Container)
	c.Title = rep.Replace(c.Title)
	c.Path = rep.Replace(c.Path)
	c.Target = &Ref{Type: h.Type, ID: h.ID, Name: h.Name}
	return c
}

// matchCommands returns the commands matching a palette query: global
// ones by title, and contextual ones on the top hits (which are already in
// the caller's scope, so a command never names a hidden resource).
func (m *Module) matchCommands(r *http.Request, s *Scope, raw string, hits []Hit) []Command {
	words := strings.Fields(strings.ToLower(strings.TrimPrefix(raw, ">")))
	out := []Command{}
	for _, c := range globalCommands {
		hay := strings.ToLower(c.Title + " " + strings.Join(c.Keywords, " "))
		ok := len(words) > 0
		for _, w := range words {
			if !strings.Contains(hay, w) {
				ok = false
			}
		}
		if ok && m.may(r, c) {
			out = append(out, c)
		}
	}
	for i, h := range hits {
		if i >= 3 {
			break
		}
		for _, c := range contextual[h.Type] {
			c = fill(c, h)
			if m.may(r, c) {
				out = append(out, c)
			}
		}
	}
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

// commandsHTTP lists the global commands open to the caller, and those on
// one target (type and id) when given.
func (m *Module) commandsHTTP(w http.ResponseWriter, r *http.Request) {
	out := SearchCommands{Commands: []Command{}}
	for _, c := range globalCommands {
		if m.may(r, c) {
			out.Commands = append(out.Commands, c)
		}
	}
	q := r.URL.Query()
	if typ, id := q.Get("type"), q.Get("id"); typ != "" && id != "" {
		s, err := m.scope(r)
		if err != nil {
			platform.Error(w, 500, "Could not list commands")
			return
		}
		row := m.read.QueryRow(r.Context(), `SELECT `+hitColumns+` FROM search_docs d WHERE d.type=$1 AND d.id=$2 AND ($3::bigint=0 OR d.tenant_id=$3)`, typ, id, s.Tenant())
		if h, err := scanHit(row); err == nil && s.Sees(h.acl[0], h.acl[1], h.minRole, h.grantable) {
			for _, c := range contextual[typ] {
				if c = fill(c, h); m.may(r, c) {
					out.Commands = append(out.Commands, c)
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}
