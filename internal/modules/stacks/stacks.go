package stacks

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"os/exec"
	"regexp"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Environments *environments.Module
	Jobs         *jobs.Module
	command      func(context.Context, string, ...string) *exec.Cmd
}
type Stack struct {
	ID            string `json:"id"`
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Definition    string `json:"definition"`
	Updated       string `json:"updated"`
}

func (m *Module) Register(mux *http.ServeMux) {
	for _, action := range []string{"validate", "deploy", "start", "stop", "down"} {
		m.Jobs.Handle("compose."+action, m.execute)
	}
	mux.HandleFunc("GET /api/stacks", m.list)
	mux.HandleFunc("POST /api/stacks", m.save)
	mux.HandleFunc("PUT /api/stacks/{id}", m.save)
	mux.HandleFunc("DELETE /api/stacks/{id}", m.remove)
	mux.HandleFunc("POST /api/stacks/{id}/{action}", m.run)
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), "SELECT id,environment_id,name,definition,updated_at::text FROM stacks ORDER BY name")
	if err != nil {
		platform.Error(w, 500, "Could not load stacks")
		return
	}
	defer rows.Close()
	out := []Stack{}
	for rows.Next() {
		var s Stack
		if rows.Scan(&s.ID, &s.EnvironmentID, &s.Name, &s.Definition, &s.Updated) != nil {
			platform.Error(w, 500, "Could not read stack")
			return
		}
		s.Definition, err = m.Vault.Open(s.Definition)
		if err != nil {
			platform.Error(w, 500, "Could not decrypt stack")
			return
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

var projectName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		EnvironmentID string `json:"environmentId"`
		Name          string `json:"name"`
		Definition    string `json:"definition"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if !projectName.MatchString(in.Name) || len(in.Definition) == 0 || len(in.Definition) > 256*1024 {
		platform.Error(w, 400, "Use a lowercase project name and a Compose definition up to 256 KiB")
		return
	}
	id := r.PathValue("id")
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), "INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,$3,$4)", id, in.EnvironmentID, in.Name, m.Vault.Seal(in.Definition))
	} else {
		var count int
		err = m.DB.QueryRow(r.Context(), "WITH changed AS (UPDATE stacks SET definition=$1,updated_at=now() WHERE id=$2 AND environment_id=$3 AND name=$4 RETURNING 1) SELECT count(*) FROM changed", m.Vault.Seal(in.Definition), id, in.EnvironmentID, in.Name).Scan(&count)
		if err == nil && count == 0 {
			platform.Error(w, 404, "Stack not found; project name and environment cannot be changed")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save stack. Check the environment and unique project name.")
		return
	}
	platform.Audit(m.DB, r, "stack.save", id, "success")
	platform.JSON(w, 200, map[string]string{"id": id})
}
func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), "DELETE FROM stacks WHERE id=$1", id)
	if err != nil {
		platform.Error(w, 500, "Could not remove saved definition")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Stack not found")
		return
	}
	platform.Audit(m.DB, r, "stack.forget", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
