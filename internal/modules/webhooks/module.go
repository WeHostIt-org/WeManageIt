package webhooks

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"regexp"
	"strings"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

type Trigger struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	RepositoryID string `json:"repositoryId"`
	Action       string `json:"action"`
	TargetID     string `json:"targetId"`
	PlanDigest   string `json:"planDigest"`
	Enabled      bool   `json:"enabled"`
	Version      int    `json:"version"`
	HasSecret    bool   `json:"hasSecret"`
}
type Guard struct {
	Table, ID, Digest string
	Version           int
}

// Push is what an Action a push starts can learn about it.
type Push struct {
	Repository, Branch, Commit string
}

// Start queues a prepared run in the delivery's own transaction and returns
// its execution.
type Start func(ctx context.Context, tx pgx.Tx, u platform.User) (job string, err error)
type Prepare func(context.Context, Trigger, string, platform.User) (jobs.Prepared, []Guard, error)
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// Limits counts deliveries per trigger for every Core and answers
	// repeated ones (docs/PERFORMANCE.md); nil counts nothing.
	Limits  *perfcache.Limiter
	Git     *gitmodule.Module
	Prepare Prepare
	// Defer returns a reason to hold an automatic deployment outside its change window.
	Defer func(ctx context.Context, action, repositoryID, targetID string) (string, error)
	// BuildTarget reports whether a build reads from the repository.
	BuildTarget func(ctx context.Context, buildID, repositoryID string) bool
	// CheckoutTarget reports whether a checkout reads from the repository.
	CheckoutTarget func(ctx context.Context, checkoutID, repositoryID string) bool
	// PrepareAction prepares a run of an Action for a push.
	PrepareAction func(ctx context.Context, actionID string, p Push) (Start, []Guard, error)
	slots         chan struct{}
}

const columns = `id,name,repository_id,action,target_id,plan_digest,enabled,version,secret<>''`
const schemaSQL = `CREATE TABLE webhook_triggers(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,repository_id uuid NOT NULL REFERENCES git_repositories(id) ON DELETE RESTRICT,action text NOT NULL,target_id text NOT NULL DEFAULT '',plan_digest text NOT NULL DEFAULT '',enabled boolean NOT NULL DEFAULT false,version int NOT NULL DEFAULT 1,secret text NOT NULL DEFAULT '',owner_id uuid NOT NULL REFERENCES users(id));
CREATE TABLE webhook_deliveries(sequence bigserial PRIMARY KEY,trigger_id uuid NOT NULL REFERENCES webhook_triggers(id) ON DELETE CASCADE,digest text NOT NULL,delivery text NOT NULL,ref text NOT NULL,commit_sha text NOT NULL,outcome text NOT NULL,detail text NOT NULL,job_id uuid REFERENCES jobs(id),received_at timestamptz NOT NULL DEFAULT now(),UNIQUE(trigger_id,digest),UNIQUE(trigger_id,delivery));
CREATE INDEX webhook_delivery_history ON webhook_deliveries(trigger_id,sequence DESC);`

func New(ctx context.Context, db *pgxpool.Pool, v *platform.Vault, q *jobs.Module, g *gitmodule.Module, p Prepare) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.webhooks.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='webhooks' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaSQL); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('webhooks',1)`); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: v, Jobs: q, Git: g, Prepare: p, slots: make(chan struct{}, 16)}, nil
}
func scan(row pgx.Row) (Trigger, error) {
	var t Trigger
	err := row.Scan(&t.ID, &t.Name, &t.RepositoryID, &t.Action, &t.TargetID, &t.PlanDigest, &t.Enabled, &t.Version, &t.HasSecret)
	return t, err
}
func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/webhooks", m.list)
	private.HandleFunc("POST /api/webhooks", m.save)
	private.HandleFunc("PUT /api/webhooks/{id}", m.save)
	private.HandleFunc("DELETE /api/webhooks/{id}", m.remove)
	private.HandleFunc("POST /api/webhooks/{id}/secret", m.rotate)
	private.HandleFunc("GET /api/webhooks/{id}/deliveries", m.history)
	public.HandleFunc("POST /hooks/automation/{id}", m.receive)
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` FROM webhook_triggers ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load triggers")
		return
	}
	defer rows.Close()
	out := []Trigger{}
	for rows.Next() {
		t, err := scan(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read trigger")
			return
		}
		out = append(out, t)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not read triggers")
		return
	}
	platform.JSON(w, 200, out)
}
func supported(provider string) bool {
	return provider == "github" || provider == "gitlab" || provider == "gitea" || provider == "forgejo"
}
func (m *Module) validate(ctx context.Context, t Trigger) error {
	if strings.TrimSpace(t.Name) == "" || len(t.Name) > 80 {
		return errors.New("Use a trigger name up to 80 characters")
	}
	r, err := m.Git.Repository(ctx, t.RepositoryID)
	if err != nil {
		return errors.New("Choose a saved source repository")
	}
	if !supported(r.Provider) || r.Commit != "" {
		return errors.New("Choose an unpinned GitHub, GitLab, Gitea or Forgejo repository")
	}
	if t.Action != "gitops.apply" && t.PlanDigest != "" {
		return errors.New("Only reviewed Resource Sync apply uses a plan digest")
	}
	switch t.Action {
	case "git.sync", "git.deploy":
		if t.TargetID != "" {
			return errors.New("Repository actions target their source repository")
		}
		if t.Action == "git.deploy" && (r.ComposePath == "" || r.EnvironmentID == "" || r.Project == "") {
			return errors.New("Configure the source repository's Compose file, environment and project first")
		}
	case "stack.deploy":
		s, err := m.Git.Stacks.WebhookTarget(ctx, t.TargetID)
		if err != nil || s.Configuration.Source != "git" || s.Configuration.Git == nil || s.Configuration.Git.RepositoryID != r.ID {
			return errors.New("Select a Git Stack deploying from this repository")
		}
	case "stack.refresh":
		s, err := m.Git.Stacks.WebhookTarget(ctx, t.TargetID)
		if err != nil || s.Configuration.Source == "host" || r.ComposePath == "" || r.EnvironmentID != s.EnvironmentID || r.Project != s.Name {
			return errors.New("Select an editor stack matching the repository's Compose environment and project")
		}
	case "procedure.run":
		var exists bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procedures WHERE id=$1)`, t.TargetID).Scan(&exists) != nil || !exists {
			return errors.New("Choose an existing Procedure")
		}
	case "flow.run":
		var exists bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM flows WHERE id::text=$1)`, t.TargetID).Scan(&exists) != nil || !exists {
			return errors.New("Choose an existing Flow")
		}
	case "action.run":
		var exists bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM actions WHERE id::text=$1)`, t.TargetID).Scan(&exists) != nil || !exists {
			return errors.New("Choose an existing Action")
		}
	case "build.run":
		if m.BuildTarget == nil || !m.BuildTarget(ctx, t.TargetID, r.ID) {
			return errors.New("Choose a build of this repository")
		}
	case "checkout.pull":
		if m.CheckoutTarget == nil || !m.CheckoutTarget(ctx, t.TargetID, r.ID) {
			return errors.New("Choose a checkout of this repository")
		}
	case "gitops.refresh", "gitops.apply":
		var repo, digest string
		if m.DB.QueryRow(ctx, `SELECT repository_id,plan_digest FROM gitops_syncs WHERE id=$1`, t.TargetID).Scan(&repo, &digest) != nil || repo != r.ID {
			return errors.New("Choose a Resource Sync using this repository")
		}
		if t.Action == "gitops.apply" && (!regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(t.PlanDigest) || digest != t.PlanDigest) {
			return errors.New("Review the current Resource Sync plan and use its exact digest")
		}
	default:
		return errors.New("Choose a supported action")
	}
	return nil
}
func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var t Trigger
	if !platform.Decode(w, r, &t) {
		return
	}
	t.Name = strings.TrimSpace(t.Name)
	if err := m.validate(r.Context(), t); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Trigger storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	u := platform.CurrentUser(r)
	id := r.PathValue("id")
	if id == "" {
		id = platform.ID()
		t, err = scan(tx.QueryRow(r.Context(), `INSERT INTO webhook_triggers(id,name,repository_id,action,target_id,plan_digest,enabled,owner_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+columns, id, t.Name, t.RepositoryID, t.Action, t.TargetID, t.PlanDigest, t.Enabled, u.ID))
	} else {
		t, err = scan(tx.QueryRow(r.Context(), `UPDATE webhook_triggers SET name=$2,repository_id=$3,action=$4,target_id=$5,plan_digest=$6,enabled=$7,owner_id=$8,version=version+1 WHERE id=$1 AND version=$9 RETURNING `+columns, id, t.Name, t.RepositoryID, t.Action, t.TargetID, t.PlanDigest, t.Enabled, u.ID, t.Version))
	}
	if err != nil {
		platform.Error(w, 409, "Trigger changed or name is in use; reload before saving")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'webhook.save',$2,'success')`, u.Username, id); err != nil {
		platform.Error(w, 500, "Could not audit trigger")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save trigger")
		return
	}
	platform.JSON(w, 200, t)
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
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Trigger storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), `DELETE FROM webhook_triggers WHERE id=$1 AND version=$2`, r.PathValue("id"), in.Version)
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 409, "Trigger changed or was deleted; reload first")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'webhook.delete',$2,'success')`, platform.CurrentUser(r).Username, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not audit deletion")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not delete trigger")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) rotate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	secret := strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Trigger storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var version int
	if tx.QueryRow(r.Context(), `UPDATE webhook_triggers SET secret=$3,version=version+1 WHERE id=$1 AND version=$2 RETURNING version`, r.PathValue("id"), in.Version, m.Vault.Seal(secret)).Scan(&version) != nil {
		platform.Error(w, 409, "Trigger changed; reload before rotating its secret")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'webhook.secret.rotate',$2,'success')`, platform.CurrentUser(r).Username, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not audit rotation")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not rotate secret")
		return
	}
	platform.JSON(w, 200, map[string]any{"secret": secret, "path": "/hooks/automation/" + r.PathValue("id"), "version": version})
}
