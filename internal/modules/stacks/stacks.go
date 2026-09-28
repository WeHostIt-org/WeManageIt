package stacks

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Environments *environments.Module
	active       sync.Map
}
type Stack struct {
	ID            string `json:"id"`
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Definition    string `json:"definition"`
	Updated       string `json:"updated"`
}

func (m *Module) Register(mux *http.ServeMux) {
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
	if _, loaded := m.active.LoadOrStore(id, true); loaded {
		platform.Error(w, 409, "An operation is already running for this stack")
		return
	}
	defer m.active.Delete(id)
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

type cappedOutput struct{ b []byte }

func (o *cappedOutput) Write(p []byte) (int, error) {
	n := len(p)
	remaining := (1 << 20) - len(o.b)
	if remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		o.b = append(o.b, p...)
	}
	return n, nil
}
func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	action := r.PathValue("action")
	args := []string{}
	switch action {
	case "validate":
		args = []string{"config", "--quiet"}
	case "deploy":
		args = []string{"up", "-d", "--remove-orphans"}
	case "stop":
		args = []string{"stop"}
	case "start":
		args = []string{"start"}
	case "down":
		args = []string{"down"}
	default:
		platform.Error(w, 400, "Unsupported stack operation")
		return
	}
	id := r.PathValue("id")
	if _, loaded := m.active.LoadOrStore(id, true); loaded {
		platform.Error(w, 409, "An operation is already running for this stack")
		return
	}
	defer m.active.Delete(id)
	var s Stack
	if err := m.DB.QueryRow(r.Context(), "SELECT id,environment_id,name,definition FROM stacks WHERE id=$1", id).Scan(&s.ID, &s.EnvironmentID, &s.Name, &s.Definition); err != nil {
		platform.Error(w, 404, "Stack not found")
		return
	}
	definition, err := m.Vault.Open(s.Definition)
	if err != nil {
		platform.Error(w, 500, "Could not decrypt stack")
		return
	}
	e, c, err := m.Environments.Get(r.Context(), s.EnvironmentID)
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	dir, err := os.MkdirTemp("", "wmi-compose-")
	if err != nil {
		platform.Error(w, 500, "Could not prepare stack")
		return
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "compose.yaml")
	if err = os.WriteFile(file, []byte(definition), 0600); err != nil {
		platform.Error(w, 500, "Could not write stack")
		return
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DOCKER_CONFIG=" + dir, "DOCKER_HOST=" + e.Endpoint, "COMPOSE_DISABLE_ENV_FILE=1"}
	if strings.HasPrefix(e.Endpoint, "https://") {
		env[3] = "DOCKER_HOST=tcp://" + strings.TrimPrefix(e.Endpoint, "https://")
	}
	if c != nil {
		for name, value := range map[string]string{"ca.pem": c.CA, "cert.pem": c.Certificate, "key.pem": c.Key} {
			if err = os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
				platform.Error(w, 500, "Could not prepare TLS credentials")
				return
			}
		}
		env = append(env, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+dir)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	base := []string{"compose", "--ansi", "never", "--project-name", s.Name, "--file", file}
	cmd := exec.CommandContext(ctx, "docker", append(base, args...)...)
	cmd.Dir = dir
	cmd.Env = env
	var output cappedOutput
	cmd.Stdout = &output
	cmd.Stderr = &output
	err = cmd.Run()
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "stack."+action, id, outcome)
	if err != nil {
		message := fmt.Sprintf("Compose %s failed: %s", action, string(output.b))
		if len(output.b) == 0 {
			message = "Compose could not run. Ensure the Docker CLI and Compose plugin are installed in the server image."
		}
		if ctx.Err() != nil {
			message = "Compose timed out or was cancelled. Check the engine before retrying; some resources may have changed."
		}
		platform.Error(w, 502, message)
		return
	}
	platform.JSON(w, 200, map[string]string{"output": string(output.b), "status": "success"})
}
