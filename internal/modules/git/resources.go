package git

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"strings"
	"wemanageit/internal/platform"
)

// Exported operations used by declarative resource syncs. Repository rows remain owned by this module.

// Source is a repository configuration with its resolved, scope-checked credential.
type Source struct {
	Repo       Repo
	Credential Credential
}

type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// Normalize validates a repository configuration and returns its canonical stored form.
func Normalize(r Repo) (Repo, error) {
	if err := validateRepo(r); err != nil {
		return r, err
	}
	u, _ := httpsAddress(r.URL)
	r.URL = u.String()
	r.Commit = strings.ToLower(r.Commit)
	return r, nil
}

// Resolve returns a fetchable source for a saved or proposed repository configuration.
func (m *Module) Resolve(ctx context.Context, r Repo) (Source, error) {
	r, err := Normalize(r)
	if err != nil {
		return Source{}, err
	}
	c, err := m.credential(ctx, r)
	return Source{r, c}, err
}

// Repository loads a saved repository by ID.
func (m *Module) Repository(ctx context.Context, id string) (Repo, error) {
	return m.getRepo(ctx, id)
}

// RepositoriesByName lists saved repositories keyed by their unique name.
func (m *Module) RepositoriesByName(ctx context.Context) (map[string]Repo, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+repoColumns+` FROM git_repositories`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Repo{}
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		out[r.Name] = r
	}
	return out, rows.Err()
}

// AccountIDs maps unique account names to IDs. Credentials are not loaded.
func (m *Module) AccountIDs(ctx context.Context) (map[string]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT name,id FROM git_accounts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, id string
		if err = rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		out[name] = id
	}
	return out, rows.Err()
}

// writeRepo inserts a repository, or updates one at the expected version and clears its snapshot.
func writeRepo(ctx context.Context, q execer, id string, in Repo, owner string, insert bool) (int64, error) {
	if insert {
		tag, err := q.Exec(ctx, `INSERT INTO git_repositories(id,name,url,provider,account_id,branch,commit_pin,compose_path,environment_id,project,webhook,auto_deploy,owner_id,repository_files) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,NULLIF($9,'')::uuid,$10,$11,$12,$13,$14)`, id, in.Name, in.URL, in.Provider, in.AccountID, in.Branch, in.Commit, in.ComposePath, in.EnvironmentID, in.Project, in.Webhook, in.AutoDeploy, owner, in.RepositoryFiles)
		return tag.RowsAffected(), err
	}
	tag, err := q.Exec(ctx, `UPDATE git_repositories SET name=$2,url=$3,provider=$4,account_id=NULLIF($5,'')::uuid,branch=$6,commit_pin=$7,compose_path=$8,environment_id=NULLIF($9,'')::uuid,project=$10,webhook=$11,auto_deploy=$12,version=version+1,last_commit='',snapshot='',synced_at=NULL,owner_id=$13,repository_files=$15 WHERE id=$1 AND version=$14`, id, in.Name, in.URL, in.Provider, in.AccountID, in.Branch, in.Commit, in.ComposePath, in.EnvironmentID, in.Project, in.Webhook, in.AutoDeploy, owner, in.Version, in.RepositoryFiles)
	return tag.RowsAffected(), err
}

// ApplyRepository creates or updates the repository with r.Name, owned by the applying administrator.
// An update succeeds only at expectedVersion, so concurrent browser edits are not overwritten.
func (m *Module) ApplyRepository(ctx context.Context, r Repo, expectedVersion int, owner platform.User) (string, error) {
	r, err := Normalize(r)
	if err != nil {
		return "", err
	}
	if _, err = m.credential(ctx, r); err != nil {
		return "", err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `SELECT id FROM git_repositories WHERE name=$1 FOR UPDATE`, r.Name).Scan(&id)
	insert := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !insert {
		return "", err
	}
	if insert {
		id = platform.ID()
	}
	r.Version = expectedVersion
	count, err := writeRepo(ctx, tx, id, r, owner.ID, insert)
	if err != nil || count == 0 {
		return "", errors.New("Repository " + r.Name + " changed or could not be saved; refresh the plan")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'git.repository.save',$2,'success')`, owner.Username, id); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

// DeleteRepository forgets a repository configuration. Deployed workloads are unaffected.
func (m *Module) DeleteRepository(ctx context.Context, id string, actor platform.User) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM git_repositories WHERE id=$1`, id); err != nil {
		pg, ok := foreignKeyViolation(err)
		if !ok {
			return err
		}
		// A sync applies with administrator rights, so it names everything.
		u, uerr := m.RepositoryUsages(ctx, id, func(string, string) bool { return true })
		if uerr != nil || !u.Blocked() {
			return errors.New("Repository is still referenced by " + pg.TableName)
		}
		return errors.New("Repository is used by " + u.Summary() + "; remove or reassign them first")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'git.repository.delete',$2,'success')`, actor.Username, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RecordSync saves a fetched commit and Compose snapshot if the configuration is still at version.
func (m *Module) RecordSync(ctx context.Context, id string, version int, sha, content string) error {
	encrypted := ""
	if content != "" {
		encrypted = m.Vault.Seal(content)
	}
	tag, err := m.DB.Exec(ctx, `UPDATE git_repositories SET last_commit=$3,snapshot=$4,synced_at=now() WHERE id=$1 AND version=$2`, id, version, sha, encrypted)
	if err != nil {
		return errors.New("Could not persist Git snapshot")
	}
	if tag.RowsAffected() == 0 {
		return errors.New("Repository changed during fetch; fetched data discarded")
	}
	return nil
}
