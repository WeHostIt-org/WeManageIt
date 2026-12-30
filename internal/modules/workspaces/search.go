package workspaces

import (
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

type Match struct {
	// Field is name, description, tag, folder, script, arguments,
	// definition or schedule.
	Field   string `json:"field"`
	Line    int    `json:"line,omitempty"`
	Snippet string `json:"snippet"`
}

type SearchResult struct {
	WorkspaceID string   `json:"workspaceId"`
	Workspace   string   `json:"workspace"`
	Kind        string   `json:"kind"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Folder      string   `json:"folder"`
	Tags        []string `json:"tags"`
	Matches     []Match  `json:"matches"`
}

const (
	searchLimit   = 200
	matchesPerHit = 5
	snippetWidth  = 160
)

// snippet returns the part of a line around the match.
func snippet(line string, at, length int) string {
	line = strings.TrimRight(line, "\r")
	start, end := at, at+length
	for start > 0 && end-start < snippetWidth/2 {
		start--
	}
	for end < len(line) && end-start < snippetWidth {
		end++
	}
	for start > 0 && !utf8.RuneStart(line[start]) {
		start--
	}
	for end < len(line) && !utf8.RuneStart(line[end]) {
		end++
	}
	out := strings.TrimSpace(line[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(line) {
		out += "…"
	}
	return out
}

// find returns up to limit matches of q (lower case) in text, with line
// numbers for multi-line content such as scripts.
func find(field, text, q string, limit int) []Match {
	var out []Match
	numbered := field == "script" || field == "arguments" || field == "definition"
	for i, line := range strings.Split(text, "\n") {
		lower := strings.ToLower(line)
		at := strings.Index(lower, q)
		if at < 0 {
			continue
		}
		length := len(q)
		if len(lower) != len(line) {
			// Lower-casing changed byte offsets; show the line from its start.
			at, length = 0, 0
		}
		m := Match{Field: field, Snippet: snippet(line, at, length)}
		if numbered {
			m.Line = i + 1
		}
		if out = append(out, m); len(out) >= limit {
			break
		}
	}
	return out
}

// search looks through the content of the workspaces the caller can see:
// names, descriptions, tags, folders, Action scripts and arguments,
// Procedure definitions and Schedule timing. workspace narrows it to one.
func (m *Module) search(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if utf8.RuneCountInString(q) < 2 || len(q) > 200 {
		platform.Error(w, 400, "Search for 2–200 characters")
		return
	}
	scope := r.URL.Query().Get("workspace")
	kind := r.URL.Query().Get("kind")
	if kind != "" {
		if _, ok := kinds[kind]; !ok {
			platform.Error(w, 400, "Unknown item kind")
			return
		}
	}
	rows, err := m.DB.Query(r.Context(), `SELECT w.id::text,w.name FROM workspaces w
 WHERE ($1='admin' OR EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id=w.id AND user_id::text=$2)) AND ($3 IN ('','all') OR w.id::text=$3)`, u.Role, u.ID, scope)
	if err != nil {
		platform.Error(w, 500, "Could not search")
		return
	}
	names := map[string]string{}
	ids := []string{}
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			names[id] = name
			ids = append(ids, id)
		}
	}
	rows.Close()
	if scope != "" && scope != "all" && len(ids) == 0 {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	out := []SearchResult{}
	type source struct {
		kind, query string
	}
	sources := []source{
		{"action", `SELECT a.workspace_id::text,a.id::text,a.name,a.description,COALESCE(f.name,''),COALESCE(md.tags,'{}'),a.script,a.arguments::text,''
 FROM actions a LEFT JOIN workspace_folders f ON f.id=a.folder_id LEFT JOIN resource_metadata md ON md.kind='action' AND md.id=a.id::text WHERE a.workspace_id::text=ANY($1) ORDER BY a.name`},
		{"flow", `SELECT fl.workspace_id::text,fl.id::text,fl.name,fl.description,COALESCE(f.name,''),COALESCE(md.tags,'{}'),fl.definition,'',''
 FROM flows fl LEFT JOIN workspace_folders f ON f.id=fl.folder_id LEFT JOIN resource_metadata md ON md.kind='flow' AND md.id=fl.id::text WHERE fl.workspace_id::text=ANY($1) ORDER BY fl.name`},
		{"app", `SELECT ap.workspace_id::text,ap.id::text,ap.name,ap.description,COALESCE(f.name,''),COALESCE(md.tags,'{}'),ap.source,'',''
 FROM apps ap LEFT JOIN workspace_folders f ON f.id=ap.folder_id LEFT JOIN resource_metadata md ON md.kind='app' AND md.id=ap.id::text WHERE ap.workspace_id::text=ANY($1) AND NOT ap.draft ORDER BY ap.name`},
		{"procedure", `SELECT p.workspace_id::text,p.id::text,p.name,p.description,COALESCE(f.name,''),COALESCE(md.tags,'{}'),'',jsonb_pretty(p.definition),''
 FROM procedures p LEFT JOIN workspace_folders f ON f.id=p.folder_id LEFT JOIN resource_metadata md ON md.kind='procedure' AND md.id=p.id::text WHERE p.workspace_id::text=ANY($1) ORDER BY p.name`},
		{"schedule", `SELECT s.workspace_id::text,s.id::text,s.name,'',COALESCE(f.name,''),COALESCE(md.tags,'{}'),'','',s.expression||' '||s.timezone||' · runs '||COALESCE(p.name,fl.name)
 FROM schedules s LEFT JOIN procedures p ON p.id=s.procedure_id LEFT JOIN flows fl ON fl.id=s.flow_id LEFT JOIN workspace_folders f ON f.id=s.folder_id LEFT JOIN resource_metadata md ON md.kind='schedule' AND md.id=s.id::text WHERE s.workspace_id::text=ANY($1) ORDER BY s.name`},
	}
	for _, src := range sources {
		if kind != "" && kind != src.kind {
			continue
		}
		rows, err := m.DB.Query(r.Context(), src.query, ids)
		if err != nil {
			platform.Error(w, 500, "Could not search")
			return
		}
		for rows.Next() && len(out) < searchLimit {
			var res SearchResult
			var description, script, arguments, timing string
			if err = rows.Scan(&res.WorkspaceID, &res.ID, &res.Name, &description, &res.Folder, &res.Tags, &script, &arguments, &timing); err != nil {
				rows.Close()
				platform.Error(w, 500, "Could not search")
				return
			}
			res.Kind, res.Workspace = src.kind, names[res.WorkspaceID]
			if script != "" {
				if script, err = m.Vault.Open(script); err != nil {
					script = ""
				}
			}
			field, scriptField := "definition", "script"
			if src.kind == "action" {
				field = "arguments"
			}
			// A Flow's encrypted definition holds its inline scripts.
			if src.kind == "flow" {
				scriptField = "definition"
			}
			// An app's encrypted source holds every file.
			if src.kind == "app" {
				scriptField = "source"
			}
			var matches []Match
			for _, part := range []struct{ field, text string }{
				{"name", res.Name}, {"description", description}, {"tag", strings.Join(res.Tags, "\n")}, {"folder", res.Folder},
				{scriptField, script}, {field, arguments}, {"schedule", timing},
			} {
				if part.text != "" && len(matches) < matchesPerHit {
					matches = append(matches, find(part.field, part.text, q, matchesPerHit-len(matches))...)
				}
			}
			if len(matches) > 0 && (u.Role == "admin" || m.levelOf(r, src.kind, res.ID) > 0) {
				res.Matches = matches
				out = append(out, res)
			}
		}
		rows.Close()
	}
	slices.SortStableFunc(out, func(a, b SearchResult) int {
		// Name matches first, then by workspace and name.
		an, bn := a.Matches[0].Field == "name", b.Matches[0].Field == "name"
		switch {
		case an && !bn:
			return -1
		case bn && !an:
			return 1
		}
		return strings.Compare(strings.ToLower(a.Workspace+"\x00"+a.Name), strings.ToLower(b.Workspace+"\x00"+b.Name))
	})
	platform.JSON(w, 200, out)
}
