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
	"wemanageit/internal/modules/builders"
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
	// Builders runs checkouts that name a Builder instead of a server.
	Builders *builders.Module
}

// Checkout is a repository checked out on a server.
type Checkout struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	RepositoryID  string `json:"repositoryId"`
	Repository    string `json:"repository"`
	EnvironmentID string `json:"environmentId"`
	Server        string `json:"server"`
	// BuilderID, instead of EnvironmentID, runs each pull or run on a server
	// the Builder chooses, in a fresh directory that is removed afterwards.
	BuilderID   string            `json:"builderId"`
	BuilderName string            `json:"builderName"`
	OnClone     string            `json:"onClone"`
	OnPull      string            `json:"onPull"`
	Command     string            `json:"command"`
	Env         map[string]string `json:"env"`
	Version     int               `json:"version"`
	LastCommit  string            `json:"lastCommit"`
	SyncedAt    *time.Time        `json:"syncedAt"`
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
	// Version 2: checkouts may run on a Builder instead of one server.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='checkouts' AND version=2)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, `ALTER TABLE checkouts ALTER COLUMN environment_id DROP NOT NULL;
ALTER TABLE checkouts ADD COLUMN builder_id uuid REFERENCES builders(id) ON DELETE RESTRICT;
ALTER TABLE checkouts ADD CONSTRAINT checkouts_target CHECK ((environment_id IS NULL) <> (builder_id IS NULL));
INSERT INTO module_migrations VALUES('checkouts',2);`); err != nil {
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

const columns = `c.id,c.name,c.repository_id,r.name,COALESCE(c.environment_id::text,''),COALESCE(e.name,''),COALESCE(c.builder_id::text,''),COALESCE(b.name,''),c.on_clone,c.on_pull,c.command,c.env,c.version,c.last_commit,c.synced_at
 FROM checkouts c JOIN git_repositories r ON r.id=c.repository_id LEFT JOIN environments e ON e.id=c.environment_id LEFT JOIN builders b ON b.id=c.builder_id`

func (m *Module) scan(row pgx.Row) (Checkout, error) {
	var c Checkout
	var env string
	if err := row.Scan(&c.ID, &c.Name, &c.RepositoryID, &c.Repository, &c.EnvironmentID, &c.Server, &c.BuilderID, &c.BuilderName, &c.OnClone, &c.OnPull, &c.Command, &env, &c.Version, &c.LastCommit, &c.SyncedAt); err != nil {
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
	// A permission on a checkout does not reveal the server it is on.
	servers := platform.Reaching(r, "read")
	out := []Checkout{}
	for rows.Next() {
		c, err := m.scan(rows)
		if err != nil {
			platform.Error(w, 500, err.Error())
			return
		}
		if c.EnvironmentID != "" && !servers("server", c.EnvironmentID) {
			c.EnvironmentID, c.Server = "", ""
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
	if in.BuilderID != "" {
		if in.EnvironmentID != "" {
			platform.Error(w, 400, "Run on a server or a Builder, not both")
			return
		}
		if m.Builders == nil {
			platform.Error(w, 400, "Choose a Builder")
			return
		}
		if err := m.Builders.Exists(r.Context(), in.BuilderID, true); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	} else if m.DB.QueryRow(r.Context(), `SELECT endpoint,kind FROM environments WHERE id::text=$1`, in.EnvironmentID).Scan(&endpoint, &kind) != nil {
		platform.Error(w, 400, "Choose a server")
		return
	} else if !strings.HasPrefix(endpoint, "agent://") || kind != "docker" {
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
	server, builder := any(nil), any(nil)
	if in.EnvironmentID != "" {
		server = in.EnvironmentID
	}
	if in.BuilderID != "" {
		builder = in.BuilderID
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
		_, err = m.DB.Exec(r.Context(), `INSERT INTO checkouts(id,name,repository_id,environment_id,on_clone,on_pull,command,env,owner_id,builder_id) VALUES($1,$2,$3,$4::uuid,$5,$6,$7,$8,$9,$10::uuid)`,
			id, in.Name, in.RepositoryID, server, in.OnClone, in.OnPull, in.Command, sealed, u.ID, builder)
	} else {
		// Moving a checkout leaves the old copy behind, so the name and
		// server change only together with a fresh directory.
		err = m.DB.QueryRow(r.Context(), `UPDATE checkouts SET name=$3,repository_id=$4::uuid,environment_id=$5::uuid,on_clone=$6,on_pull=$7,command=$8,env=$9,owner_id=$10,builder_id=$11::uuid,version=version+1,
 last_commit=CASE WHEN name=$3 AND environment_id IS NOT DISTINCT FROM $5::uuid THEN last_commit ELSE '' END,synced_at=CASE WHEN name=$3 AND environment_id IS NOT DISTINCT FROM $5::uuid THEN synced_at END
 WHERE id::text=$1 AND version=$2 RETURNING version`, id, in.Version, in.Name, in.RepositoryID, server, in.OnClone, in.OnPull, in.Command, sealed, u.ID, builder).Scan(&version)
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
	// Commit pins the commit to fetch (from a webhook).
	Commit string `json:",omitempty"`
}

// Prepare builds a checkout operation for manual runs and Procedures: pull
// (clone if needed), run (the given command, or the saved one) or remove.
func (m *Module) Prepare(ctx context.Context, id, action, command string) (jobs.Prepared, error) {
	c, err := m.Get(ctx, id)
	if err != nil {
		return jobs.Prepared{}, errors.New("Checkout not found")
	}
	if c.BuilderID != "" && action == "remove" {
		return jobs.Prepared{}, errors.New("Checkouts on a Builder leave nothing behind to remove")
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
	return jobs.Prepare("checkout."+action, resource(c), c.Name, execution{ID: c.ID, Version: c.Version, Action: action, Command: command})
}

// resource is a checkout operation's job key. Operations on one server run
// one at a time; on a Builder each has its own, so they spread across it.
func resource(c Checkout) string {
	if c.BuilderID != "" {
		return "checkout:" + c.ID + ":" + platform.ID()
	}
	return "checkout:" + c.ID
}

// PrepareWebhook pulls a pushed commit, for Git webhook triggers. On a
// Builder this is a fresh clone that runs the on-clone script and then the
// saved command, such as a build.
func (m *Module) PrepareWebhook(ctx context.Context, id, repositoryID, commit string) (jobs.Prepared, int, error) {
	c, err := m.Get(ctx, id)
	if err != nil || c.RepositoryID != repositoryID {
		return jobs.Prepared{}, 0, errors.New("Choose a checkout of this repository")
	}
	action := "pull"
	if c.BuilderID != "" && strings.TrimSpace(c.Command) != "" {
		action = "run"
	}
	p, err := jobs.Prepare("checkout."+action, resource(c), c.Name, execution{ID: c.ID, Version: c.Version, Action: action, Command: c.Command, Commit: commit})
	return p, c.Version, err
}

// ValidWebhookTarget reports whether a checkout reads from a repository.
func (m *Module) ValidWebhookTarget(ctx context.Context, id, repositoryID string) bool {
	c, err := m.Get(ctx, id)
	return err == nil && c.RepositoryID == repositoryID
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
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.name || ' · ' || COALESCE(e.name,'Builder ' || b.name),COALESCE(e.tags,'{}') FROM checkouts c
 LEFT JOIN environments e ON e.id=c.environment_id LEFT JOIN builders b ON b.id=c.builder_id ORDER BY c.name`)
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
	if c.BuilderID != "" {
		return m.onBuilder(ctx, c, repo, in, spec, out)
	}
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
	archive, commit, err := m.fetch(ctx, repo, in.Commit, c.Server, out)
	if err != nil {
		return err
	}
	defer os.Remove(archive)
	spec.Commit = commit
	if err = m.Agent(ctx, c.EnvironmentID, "sync", spec, archive, out); err != nil {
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
