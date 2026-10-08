// Package checkouts keeps Git repositories checked out on agent-managed
// servers. Core fetches each commit with the repository's own credentials and
// sends the agent a tar archive, so servers need neither Git nor credentials.
// The agent runs an on-clone or on-pull script after each sync, and saved or
// ad-hoc commands in the checkout on request.
package checkouts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/procedures"
	"wemanageit/internal/platform"
)

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	Git   *git.Module
	// Agent runs a checkout task on a server (agents.Module.Checkout).
	Agent func(ctx context.Context, id, action string, spec agentprotocol.Checkout, archive string, out io.Writer) error
}

// Checkout is a repository checked out on a server.
type Checkout struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	RepositoryID  string            `json:"repositoryId"`
	Repository    string            `json:"repository"`
	EnvironmentID string            `json:"environmentId"`
	Server        string            `json:"server"`
	OnClone       string            `json:"onClone"`
	OnPull        string            `json:"onPull"`
	Command       string            `json:"command"`
	Env           map[string]string `json:"env"`
	Version       int               `json:"version"`
	LastCommit    string            `json:"lastCommit"`
	SyncedAt      *time.Time        `json:"syncedAt"`
}

// MaxArchive bounds the archive Core sends for one commit.
const MaxArchive = 1 << 30

const maxScript = 64 << 10

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	envKey      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

const schema = `CREATE TABLE checkouts(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,
 repository_id uuid NOT NULL REFERENCES git_repositories(id) ON DELETE RESTRICT,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 on_clone text NOT NULL DEFAULT '',on_pull text NOT NULL DEFAULT '',command text NOT NULL DEFAULT '',env text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,owner_id uuid NOT NULL REFERENCES users(id),last_commit text NOT NULL DEFAULT '',synced_at timestamptz);`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, g *git.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.checkouts.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='checkouts' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('checkouts',1);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault, Jobs: queue, Git: g}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	for _, action := range []string{"pull", "run", "remove"} {
		m.Jobs.Handle("checkout."+action, m.execute)
	}
	mux.HandleFunc("GET /api/checkouts", m.list)
	mux.HandleFunc("POST /api/checkouts", m.save)
	mux.HandleFunc("PUT /api/checkouts/{id}", m.save)
	mux.HandleFunc("DELETE /api/checkouts/{id}", m.remove)
	mux.HandleFunc("POST /api/checkouts/{id}/{action}", m.run)
}

const columns = `c.id,c.name,c.repository_id,r.name,c.environment_id,e.name,c.on_clone,c.on_pull,c.command,c.env,c.version,c.last_commit,c.synced_at
 FROM checkouts c JOIN git_repositories r ON r.id=c.repository_id JOIN environments e ON e.id=c.environment_id`

func (m *Module) scan(row pgx.Row) (Checkout, error) {
	var c Checkout
	var env string
	if err := row.Scan(&c.ID, &c.Name, &c.RepositoryID, &c.Repository, &c.EnvironmentID, &c.Server, &c.OnClone, &c.OnPull, &c.Command, &env, &c.Version, &c.LastCommit, &c.SyncedAt); err != nil {
		return c, err
	}
	c.Env = map[string]string{}
	if env != "" {
		raw, err := m.Vault.Open(env)
		if err != nil || json.Unmarshal([]byte(raw), &c.Env) != nil {
			return c, errors.New("Could not decrypt checkout variables")
		}
	}
	return c, nil
}

// Get loads a checkout.
func (m *Module) Get(ctx context.Context, id string) (Checkout, error) {
	return m.scan(m.DB.QueryRow(ctx, `SELECT `+columns+` WHERE c.id::text=$1`, id))
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` ORDER BY c.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load checkouts")
		return
	}
	defer rows.Close()
	out := []Checkout{}
	for rows.Next() {
		c, err := m.scan(rows)
		if err != nil {
			platform.Error(w, 500, err.Error())
			return
		}
		out = append(out, c)
	}
	platform.JSON(w, 200, out)
}

func validate(c *Checkout) error {
	c.Name = strings.TrimSpace(c.Name)
	if !namePattern.MatchString(c.Name) {
		return errors.New("Use a lowercase name of letters, digits, - and _ (up to 63); it is also the directory name on the server")
	}
	for _, s := range []string{c.OnClone, c.OnPull, c.Command} {
		if len(s) > maxScript || strings.ContainsRune(s, 0) {
			return errors.New("Scripts are limited to 64 KiB")
		}
	}
	if len(c.Env) > 64 {
		return errors.New("Use at most 64 variables")
	}
	for k, v := range c.Env {
		if !envKey.MatchString(k) || strings.HasPrefix(k, "WMI_") || len(v) > 8192 || strings.ContainsRune(v, 0) {
			return fmt.Errorf("Variable %q needs a name of letters, digits and _ (not starting with WMI_) and a value up to 8 KiB", k)
		}
	}
	return nil
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Checkout
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validate(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var endpoint, kind string
	if m.DB.QueryRow(r.Context(), `SELECT endpoint,kind FROM environments WHERE id::text=$1`, in.EnvironmentID).Scan(&endpoint, &kind) != nil {
		platform.Error(w, 400, "Choose a server")
		return
	}
	if !strings.HasPrefix(endpoint, "agent://") || kind != "docker" {
		platform.Error(w, 400, "Checkouts need a Linux server running the WeManageIt agent")
		return
	}
	if _, err := m.Git.Repository(r.Context(), in.RepositoryID); err != nil {
		platform.Error(w, 400, "Choose a Git repository")
		return
	}
	if in.Env == nil {
		in.Env = map[string]string{}
	}
	env, _ := json.Marshal(in.Env)
	sealed := m.Vault.Seal(string(env))
	u := platform.CurrentUser(r)
	id := r.PathValue("id")
	var err error
	var version int
	if id == "" {
		id = platform.ID()
		version = 1
		_, err = m.DB.Exec(r.Context(), `INSERT INTO checkouts(id,name,repository_id,environment_id,on_clone,on_pull,command,env,owner_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			id, in.Name, in.RepositoryID, in.EnvironmentID, in.OnClone, in.OnPull, in.Command, sealed, u.ID)
	} else {
		// Moving a checkout leaves the old copy behind, so the name and
		// server change only together with a fresh directory.
		err = m.DB.QueryRow(r.Context(), `UPDATE checkouts SET name=$3,repository_id=$4::uuid,environment_id=$5::uuid,on_clone=$6,on_pull=$7,command=$8,env=$9,owner_id=$10,version=version+1,
 last_commit=CASE WHEN name=$3 AND environment_id=$5::uuid THEN last_commit ELSE '' END,synced_at=CASE WHEN name=$3 AND environment_id=$5::uuid THEN synced_at END
 WHERE id::text=$1 AND version=$2 RETURNING version`, id, in.Version, in.Name, in.RepositoryID, in.EnvironmentID, in.OnClone, in.OnPull, in.Command, sealed, u.ID).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This checkout changed or was deleted; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "checkouts_name_key") {
			platform.Error(w, 409, "Another checkout already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the checkout")
		return
	}
	platform.Audit(m.DB, r, "checkout.save", id, "success")
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM checkouts WHERE id::text=$1`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not delete the checkout")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Checkout not found")
		return
	}
	platform.Audit(m.DB, r, "checkout.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// execution is a queued checkout operation.
type execution struct {
	ID      string
	Version int
	Action  string
	// Command overrides the saved command for run.
	Command string
}

// Prepare builds a checkout operation for manual runs and Procedures: pull
// (clone if needed), run (the given command, or the saved one) or remove.
func (m *Module) Prepare(ctx context.Context, id, action, command string) (jobs.Prepared, error) {
	c, err := m.Get(ctx, id)
	if err != nil {
		return jobs.Prepared{}, errors.New("Checkout not found")
	}
	switch action {
	case "pull", "remove":
		command = ""
	case "run":
		if strings.TrimSpace(command) == "" {
			command = c.Command
		}
		if strings.TrimSpace(command) == "" {
			return jobs.Prepared{}, errors.New("Enter a command, or save one with the checkout")
		}
		if len(command) > maxScript {
			return jobs.Prepared{}, errors.New("Scripts are limited to 64 KiB")
		}
	default:
		return jobs.Prepared{}, errors.New("Unsupported checkout operation")
	}
	return jobs.Prepare("checkout."+action, "checkout:"+c.ID, c.Name, execution{ID: c.ID, Version: c.Version, Action: action, Command: command})
}

// PrepareProcedure prepares pull or run (with the saved command) for Procedures.
func (m *Module) PrepareProcedure(ctx context.Context, id, action string) (jobs.Prepared, error) {
	if action != "pull" && action != "run" {
		return jobs.Prepared{}, errors.New("Unsupported checkout operation")
	}
	return m.Prepare(ctx, id, action, "")
}

// Targets lists checkouts for Procedures, with their server's tags.
func (m *Module) Targets(ctx context.Context) ([]procedures.Target, error) {
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.name || ' · ' || e.name,e.tags FROM checkouts c JOIN environments e ON e.id=c.environment_id ORDER BY c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []procedures.Target{}
	for rows.Next() {
		t := procedures.Target{Kind: "checkout"}
		if err = rows.Scan(&t.ID, &t.Name, &t.Tags); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct{ Command string }
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	p, err := m.Prepare(r.Context(), r.PathValue("id"), r.PathValue("action"), in.Command)
	if err != nil {
		status := 400
		if err.Error() == "Checkout not found" {
			status = 404
		}
		platform.Error(w, status, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	jobs.Accepted(w, j, err)
}

func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in execution
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid checkout execution")
	}
	c, err := m.Get(ctx, in.ID)
	if err != nil || c.Version != in.Version {
		return errors.New("The checkout changed or was deleted; submit a new execution")
	}
	if m.Agent == nil {
		return errors.New("Server agents are unavailable")
	}
	repo, err := m.Git.Repository(ctx, c.RepositoryID)
	if err != nil {
		return errors.New("The checkout's repository was deleted")
	}
	spec := agentprotocol.Checkout{Name: c.Name, Repository: repo.Name, OnClone: c.OnClone, OnPull: c.OnPull, Env: c.Env}
	switch in.Action {
	case "run":
		spec.Script = in.Command
		fmt.Fprintf(out, "Running a command in %s on %s.\n", c.Name, c.Server)
		return m.Agent(ctx, c.EnvironmentID, "run", spec, "", out)
	case "remove":
		fmt.Fprintf(out, "Removing %s from %s.\n", c.Name, c.Server)
		if err = m.Agent(ctx, c.EnvironmentID, "remove", spec, "", out); err != nil {
			return err
		}
		_, err = m.DB.Exec(ctx, `UPDATE checkouts SET last_commit='',synced_at=NULL WHERE id=$1`, c.ID)
		return err
	}
	source, err := m.Git.Resolve(ctx, repo)
	if err != nil {
		return err
	}
	ref := repo.Branch
	if repo.Commit != "" {
		ref = "pinned commit " + repo.Commit[:min(12, len(repo.Commit))]
	}
	fmt.Fprintf(out, "Fetching %s (%s).\n", repo.Name, ref)
	tree, err := git.OpenTree(ctx, source.Repo, source.Credential, "")
	if err != nil {
		return err
	}
	defer tree.Close()
	file, err := os.CreateTemp("", "wmi-checkout-*.tar")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = tree.Archive(file, MaxArchive)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	spec.Commit = tree.Commit()
	if info, err := os.Stat(file.Name()); err == nil {
		fmt.Fprintf(out, "Sending %s (%s) to %s.\n", spec.Commit[:12], size(info.Size()), c.Server)
	}
	if err = m.Agent(ctx, c.EnvironmentID, "sync", spec, file.Name(), out); err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `UPDATE checkouts SET last_commit=$2,synced_at=now() WHERE id=$1 AND version=$3`, c.ID, spec.Commit, c.Version)
	return err
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
