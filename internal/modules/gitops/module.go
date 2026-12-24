// Package gitops implements Resource Sync: declarative TOML resource definitions stored in Git,
// compared against current configuration and applied as reviewed, queued executions.
package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Tree is a fetched commit; *git.Tree in production.
type Tree interface {
	Commit() string
	List(dir string) ([]string, error)
	Read(file string) (string, error)
	Close()
}
type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Jobs         *jobs.Module
	Environments *environments.Module
	Git          *gitmodule.Module
	Stacks       *stacks.Module
	Containers   *containers.Module
	// Plugins plans and applies the tables installed plugins add.
	Plugins PluginSyncs
	// Rules shows and checks the deploy policies; nil leaves them out.
	Rules       DeployRules
	open        func(context.Context, gitmodule.Source, string) (Tree, error)
	deployStack func(context.Context, string, string, environments.Environment, *environments.TLSCredentials, io.Writer) error
	converge    func(context.Context, environments.Environment, *environments.TLSCredentials, containers.CreateInput, io.Writer) error
}

// Sync is a resource sync: the repository path holding TOML definitions, plus review state.
type Sync struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	RepositoryID  string         `json:"repositoryId"`
	Path          string         `json:"path"`
	Prune         bool           `json:"prune"`
	Version       int            `json:"version"`
	PlanCommit    string         `json:"planCommit"`
	PlanDigest    string         `json:"planDigest"`
	PlannedAt     string         `json:"plannedAt"`
	Summary       map[string]int `json:"summary"`
	AppliedCommit string         `json:"appliedCommit"`
	AppliedDigest string         `json:"appliedDigest"`
	AppliedAt     string         `json:"appliedAt"`
}

const syncColumns = `id,name,repository_id,path,prune,version,plan_commit,plan_digest,COALESCE(planned_at::text,''),summary,applied_commit,applied_digest,COALESCE(applied_at::text,'')`
const schema = `CREATE TABLE gitops_syncs(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,repository_id uuid NOT NULL REFERENCES git_repositories(id) ON DELETE RESTRICT,path text NOT NULL,prune boolean NOT NULL DEFAULT false,owner_id uuid NOT NULL REFERENCES users(id),version int NOT NULL DEFAULT 1,
 plan text NOT NULL DEFAULT '',plan_commit text NOT NULL DEFAULT '',plan_digest text NOT NULL DEFAULT '',summary jsonb NOT NULL DEFAULT '{}',planned_at timestamptz,
 applied_commit text NOT NULL DEFAULT '',applied_digest text NOT NULL DEFAULT '',applied_at timestamptz);
CREATE TABLE gitops_resources(kind text NOT NULL,key text NOT NULL,sync_id uuid NOT NULL REFERENCES gitops_syncs(id) ON DELETE CASCADE,name text NOT NULL,digest text NOT NULL,state text NOT NULL DEFAULT '',applied_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(kind,key));`

// New applies the module's versioned migration. It requires the Git module's tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, q *jobs.Module, e *environments.Module, g *gitmodule.Module, s *stacks.Module, c *containers.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.gitops.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='gitops' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('gitops',1)`); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Jobs: q, Environments: e, Git: g, Stacks: s, Containers: c}, nil
}
func scanSync(row pgx.Row) (Sync, error) {
	var s Sync
	var summary []byte
	err := row.Scan(&s.ID, &s.Name, &s.RepositoryID, &s.Path, &s.Prune, &s.Version, &s.PlanCommit, &s.PlanDigest, &s.PlannedAt, &summary, &s.AppliedCommit, &s.AppliedDigest, &s.AppliedAt)
	if err == nil {
		_ = json.Unmarshal(summary, &s.Summary)
	}
	return s, err
}
func (m *Module) getSync(ctx context.Context, id string) (Sync, error) {
	return scanSync(m.DB.QueryRow(ctx, `SELECT `+syncColumns+` FROM gitops_syncs WHERE id=$1`, id))
}

// owned is a resource's ownership record. State is the decrypted canonical text last applied.
type owned struct {
	Sync   string
	Name   string
	Digest string
	State  string
}

func (m *Module) ownership(ctx context.Context) (map[string]owned, error) {
	rows, err := m.DB.Query(ctx, `SELECT kind,key,sync_id,name,digest,state FROM gitops_resources`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]owned{}
	for rows.Next() {
		var kind, key, state string
		var o owned
		if err = rows.Scan(&kind, &key, &o.Sync, &o.Name, &o.Digest, &state); err != nil {
			return nil, err
		}
		if state != "" {
			if o.State, err = m.Vault.Open(state); err != nil {
				return nil, errors.New("Could not decrypt managed resource state")
			}
		}
		out[kind+"|"+key] = o
	}
	return out, rows.Err()
}

// claim records that a sync applied a resource. It never takes over another sync's resource.
func (m *Module) claim(ctx context.Context, syncID, kind, key, name, digest, state string) error {
	sealed := ""
	if state != "" {
		sealed = m.Vault.Seal(state)
	}
	tag, err := m.DB.Exec(ctx, `INSERT INTO gitops_resources(kind,key,sync_id,name,digest,state) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(kind,key) DO UPDATE SET name=EXCLUDED.name,digest=EXCLUDED.digest,state=EXCLUDED.state,applied_at=now() WHERE gitops_resources.sync_id=EXCLUDED.sync_id`, kind, key, syncID, name, digest, sealed)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New(kind + " " + name + " is now managed by another resource sync")
	}
	return nil
}
func (m *Module) disown(ctx context.Context, syncID, kind, key string) error {
	_, err := m.DB.Exec(ctx, `DELETE FROM gitops_resources WHERE kind=$1 AND key=$2 AND sync_id=$3`, kind, key, syncID)
	return err
}
