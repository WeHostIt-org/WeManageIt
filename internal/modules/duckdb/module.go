// Package duckdb connects DuckDB scripts and pipeline models to their
// workspace: its data tables, its storage, its DuckLake tables and its
// libraries of macros.
package duckdb

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/datatables"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE IF NOT EXISTS duckdb_macros (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 name text NOT NULL, description text NOT NULL DEFAULT '', script text NOT NULL,
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '',
 UNIQUE(workspace_id, name)
);
CREATE TABLE IF NOT EXISTS workspace_ducklake (
 workspace_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
 folder text NOT NULL, meta_schema text NOT NULL,
 configured_by text NOT NULL DEFAULT '', configured_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO module_migrations(module,version) VALUES('duckdb',1) ON CONFLICT DO NOTHING;
`

type Module struct {
	DB   *pgxpool.Pool
	Data *datatables.Module
	// HasStorage says whether a workspace has chosen its storage.
	HasStorage func(ctx context.Context, workspace string) bool
}

func New(ctx context.Context, db *pgxpool.Pool, data *datatables.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.duckdb.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='duckdb' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Data: data}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/workspaces/{id}/duckdb-macros", m.listMacros)
	mux.HandleFunc("POST /api/workspaces/{id}/duckdb-macros", m.saveMacros)
	mux.HandleFunc("PUT /api/workspaces/{id}/duckdb-macros/{library}", m.saveMacros)
	mux.HandleFunc("DELETE /api/workspaces/{id}/duckdb-macros/{library}", m.deleteMacros)
	mux.HandleFunc("GET /api/workspaces/{id}/ducklake", m.getLake)
	mux.HandleFunc("PUT /api/workspaces/{id}/ducklake", m.saveLake)
	mux.HandleFunc("DELETE /api/workspaces/{id}/ducklake", m.deleteLake)
}

func rank(role string) int {
	return map[string]int{"viewer": 1, "operator": 2, "developer": 3, "admin": 4, "owner": 5}[role]
}

func (m *Module) caller(w http.ResponseWriter, r *http.Request, need string) bool {
	role := ""
	if workspaces.Exists(r.Context(), m.DB, r.PathValue("id")) {
		role = workspaces.Role(r.Context(), m.DB, r.PathValue("id"), workspaces.Caller(r.Context()))
	}
	switch {
	case role == "":
		platform.Error(w, 404, "Workspace not found")
		return false
	case rank(role) < rank(need):
		platform.Error(w, 403, "You do not have permission for this operation")
		return false
	}
	return true
}

// Library is a set of DuckDB macros scripts and models use by name.
type Library struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Script      string `json:"script"`
	// Macros are the names it defines.
	Macros    []string  `json:"macros"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
}

// LibraryInput saves a library; Version is the one that was edited.
type LibraryInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Script      string `json:"script"`
	Version     int    `json:"version"`
}

var (
	libraryName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	macro       = regexp.MustCompile(`(?is)^create\s+(?:or\s+replace\s+)?(?:macro|function)\s+(?:if\s+not\s+exists\s+)?("[^"]+"|[a-z_][a-z0-9_]*)\s*\(`)
)

// Statements splits SQL at its semicolons, outside texts, quoted names,
// dollar quotes and comments, which are left out.
func Statements(sql string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if s := strings.TrimSpace(b.String()); s != "" {
			out = append(out, s)
		}
		b.Reset()
	}
	for i := 0; i < len(sql); {
		rest := sql[i:]
		end := 1
		switch {
		case strings.HasPrefix(rest, "--"):
			if end = strings.IndexByte(rest, '\n'); end < 0 {
				end = len(rest)
			}
			b.WriteByte(' ')
		case strings.HasPrefix(rest, "/*"):
			if end = strings.Index(rest, "*/") + 2; end < 2 {
				end = len(rest)
			}
			b.WriteByte(' ')
		case rest[0] == '\'' || rest[0] == '"':
			for end = 1; end < len(rest) && rest[end] != rest[0]; end++ {
			}
			end = min(end+1, len(rest))
			b.WriteString(rest[:end])
		case strings.HasPrefix(rest, "$$"):
			if end = strings.Index(rest[2:], "$$") + 4; end < 4 {
				end = len(rest)
			}
			b.WriteString(rest[:end])
		case rest[0] == ';':
			flush()
		default:
			b.WriteByte(rest[0])
		}
		i += end
	}
	flush()
	return out
}

// Macros checks that a library only defines macros, and names them.
func Macros(script string) ([]string, error) {
	names := []string{}
	for _, s := range Statements(script) {
		x := macro.FindStringSubmatch(s)
		if x == nil {
			first, _, _ := strings.Cut(s, "\n")
			if utf8.RuneCountInString(first) > 60 {
				first = string([]rune(first)[:60]) + "…"
			}
			return nil, errors.New("A library holds CREATE MACRO name(…) AS … statements only, not: " + first)
		}
		names = append(names, strings.Trim(x[1], `"`))
	}
	if len(names) == 0 {
		return nil, errors.New("Define at least one macro: CREATE MACRO name(…) AS …")
	}
	if dotCommand.MatchString(script) {
		return nil, errors.New("A library has no commands of DuckDB's shell, such as .read")
	}
	return names, nil
}

func (m *Module) listMacros(w http.ResponseWriter, r *http.Request) {
	if !m.caller(w, r, "viewer") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,description,script,version,updated_at,updated_by FROM duckdb_macros WHERE workspace_id::text=$1 ORDER BY name`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the macro libraries")
		return
	}
	defer rows.Close()
	out := []Library{}
	for rows.Next() {
		var l Library
		if rows.Scan(&l.ID, &l.Name, &l.Description, &l.Script, &l.Version, &l.UpdatedAt, &l.UpdatedBy) == nil {
			l.Macros, _ = Macros(l.Script)
			out = append(out, l)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveMacros(w http.ResponseWriter, r *http.Request) {
	var in LibraryInput
	if !m.caller(w, r, "developer") || !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.Name = strings.TrimSpace(in.Name)
	switch {
	case !libraryName.MatchString(in.Name):
		platform.Error(w, 400, "Name the library with lower-case letters, digits and underscores, such as time_helpers")
		return
	case utf8.RuneCountInString(in.Description) > 500 || len(in.Script) > 256<<10:
		platform.Error(w, 400, "Keep the description to 500 characters and the macros to 256 KiB")
		return
	}
	names, err := Macros(in.Script)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	user := workspaces.Caller(ctx).Username
	id := r.PathValue("library")
	var row pgx.Row
	const back = ` RETURNING id::text,name,description,script,version,updated_at,updated_by`
	if id == "" {
		row = m.DB.QueryRow(ctx, `INSERT INTO duckdb_macros(id,workspace_id,name,description,script,updated_by) VALUES($1,$2,$3,$4,$5,$6)`+back,
			platform.ID(), r.PathValue("id"), in.Name, in.Description, in.Script, user)
	} else {
		row = m.DB.QueryRow(ctx, `UPDATE duckdb_macros SET name=$3,description=$4,script=$5,updated_by=$6,updated_at=now(),version=version+1
 WHERE id::text=$1 AND workspace_id::text=$2 AND version=$7`+back, id, r.PathValue("id"), in.Name, in.Description, in.Script, user, in.Version)
	}
	l := Library{Macros: names}
	err = row.Scan(&l.ID, &l.Name, &l.Description, &l.Script, &l.Version, &l.UpdatedAt, &l.UpdatedBy)
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 409, "This library changed or was deleted; reload it")
		return
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		platform.Error(w, 409, "This workspace already has a macro library named "+in.Name)
		return
	case err != nil:
		platform.Error(w, 500, "Could not save the macro library")
		return
	}
	platform.Audit(m.DB, r, "duckdb.macros.save", l.ID, "success")
	platform.JSON(w, 200, l)
}

func (m *Module) deleteMacros(w http.ResponseWriter, r *http.Request) {
	if !m.caller(w, r, "developer") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM duckdb_macros WHERE id::text=$1 AND workspace_id::text=$2`, r.PathValue("library"), r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Macro library not found")
		return
	}
	platform.Audit(m.DB, r, "duckdb.macros.delete", r.PathValue("library"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
