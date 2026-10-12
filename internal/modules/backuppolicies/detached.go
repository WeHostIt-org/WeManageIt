package backuppolicies

import (
	"context"
)

// schemaDetached (version 10) keeps each snapshot's repository location, so
// the history of a deleted repository record reattaches when the
// repository is added again.
const schemaDetached = `ALTER TABLE backup_snapshots ADD COLUMN repository_url text NOT NULL DEFAULT '';
UPDATE backup_snapshots s SET repository_url=r.url FROM backup_repositories r WHERE r.id=s.repository_id;
INSERT INTO module_migrations VALUES('backuppolicies',10);`

// Detached is a deleted repository record whose snapshots the catalog
// keeps: adding a repository at URL again, with its password and
// credentials, reattaches them.
type Detached struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Snapshots int    `json:"snapshots"`
}

// reattach links the catalog records of deleted repository records at the
// repository's location to it, and returns how many.
func (m *Module) reattach(ctx context.Context, id string) (int64, error) {
	tag, err := m.DB.Exec(ctx, `UPDATE backup_snapshots s SET repository_id=r.id,repository_key=r.id::text,repository_name=r.name
 FROM backup_repositories r WHERE r.id::text=$1 AND s.repository_id IS NULL AND s.repository_url<>'' AND rtrim(s.repository_url,'/')=rtrim(r.url,'/')
 AND NOT EXISTS(SELECT 1 FROM backup_snapshots o WHERE o.repository_key=r.id::text AND o.snapshot=s.snapshot)`, id)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// detached lists the deleted repository records the catalog keeps
// snapshots of.
func (m *Module) detached(ctx context.Context) ([]Detached, error) {
	rows, err := m.DB.Query(ctx, `SELECT repository_key,max(repository_name),max(repository_url),count(*) FROM backup_snapshots
 WHERE repository_id IS NULL GROUP BY repository_key ORDER BY max(repository_name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Detached{}
	for rows.Next() {
		var d Detached
		if err := rows.Scan(&d.Key, &d.Name, &d.URL, &d.Snapshots); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
