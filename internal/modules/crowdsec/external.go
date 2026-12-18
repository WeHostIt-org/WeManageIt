package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/alerts"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/s3"
)

// External copies: a scheduled or manual backup is also copied to an S3
// Backup Repository (Settings.BackupRepository), the same repositories
// Backups and Flows use, with their saved keys. The copy is the backup as
// it is kept in Core, still sealed by the vault for its ID, Server, tenant
// and CrowdSec, with the metadata to list it: nothing in the bucket can be
// opened without this Core's vault, and a copy is only ever opened for the
// Server it was taken from. When a Server's local backups pass Backup Keep,
// the oldest with an external copy keep only that copy (up to External
// Keep), and a restore fetches it.

// ExternalRepository is an S3 Backup Repository a copy can go to.
type ExternalRepository struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Bucket   string `json:"bucket"`
}

// externalMax bounds a copy read back: a sealed archive of the largest
// database a backup takes, with room for its envelope.
const externalMax = 200 << 20

// externalCopy is the object written to the bucket.
type externalCopy struct {
	Version     int             `json:"version"`
	ID          string          `json:"id"`
	Environment string          `json:"environment"`
	Tenant      string          `json:"tenant"`
	Engine      string          `json:"engine"`
	Digest      string          `json:"digest"`
	Reason      string          `json:"reason"`
	CreatedAt   time.Time       `json:"createdAt"`
	Manifest    []ManifestEntry `json:"manifest"`
	Sealed      string          `json:"sealed"`
}

// externalKey is where a backup's copy is kept, under the repository's own
// prefix: fixed parts and IDs only.
func externalKey(prefix, tid, env, id string) string {
	key := "crowdsec-backups/" + tid + "/" + env + "/" + id + ".json"
	if prefix = strings.Trim(prefix, "/"); prefix != "" {
		key = prefix + "/" + key
	}
	return key
}

// checkRepository says whether id is an S3 Backup Repository ("" is none).
func (m *Module) checkRepository(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	if m.ExternalRepositories == nil {
		return errors.New("This edition has no Backup Repositories to copy to")
	}
	list, err := m.ExternalRepositories(ctx)
	if err != nil {
		return errors.New("Could not read the Backup Repositories")
	}
	for _, r := range list {
		if r.ID == id {
			return nil
		}
	}
	return errors.New("Choose an S3 Backup Repository for the copies")
}

// copyExternal copies a sealed backup to the repository and records where,
// or why it could not. A failed copy leaves the local backup as it is.
func (m *Module) copyExternal(ctx context.Context, repo string, c externalCopy) {
	if repo == "" || m.ExternalClient == nil {
		return
	}
	msg, key := "", ""
	client, prefix, err := m.ExternalClient(ctx, repo)
	if err == nil {
		raw, _ := json.Marshal(c)
		key = externalKey(prefix, c.Tenant, c.Environment, c.ID)
		err = client.Put(ctx, key, bytes.NewReader(raw), int64(len(raw)), "application/json")
	}
	if err != nil {
		msg, key = clip(oneLine(err), 300), ""
		slog.WarnContext(ctx, "CrowdSec: a backup could not be copied to its Backup Repository", "backup", c.ID, "server_id", c.Environment, "error", msg)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_backups SET external_repository=$2,external_key=$3,external_error=$4 WHERE id::text=$1`, c.ID, repo, key, msg)
}

// fetchExternal reads a backup's copy back for the Server and tenant it
// belongs to, and returns its sealed archive.
func (m *Module) fetchExternal(ctx context.Context, env, id, repo, key, tid, digest, engine string) (string, error) {
	if m.ExternalClient == nil || repo == "" || key == "" {
		return "", refuse(409, "This backup's copy is in a Backup Repository this edition cannot reach")
	}
	var client *s3.Client
	client, prefix, err := m.ExternalClient(ctx, repo)
	if err != nil {
		return "", refuse(502, "The Backup Repository holding this backup cannot be reached: "+clip(oneLine(err), 200))
	}
	if key != externalKey(prefix, tid, env, id) {
		return "", refuse(409, "This backup's copy is not where it was written; it is not used")
	}
	body, err := client.Get(ctx, key)
	if err != nil {
		return "", refuse(502, "Could not read this backup from its Backup Repository: "+clip(oneLine(err), 200))
	}
	defer body.Close()
	// Read as a stream, bounded: a copy larger than any backup is damaged.
	limited := &io.LimitedReader{R: body, N: externalMax + 1}
	var c externalCopy
	dec := json.NewDecoder(limited)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil || limited.N <= 0 {
		return "", refuse(409, "This backup's copy is damaged")
	}
	if c.ID != id || c.Environment != env || c.Tenant != tid || c.Digest != digest || c.Engine != engine || c.Sealed == "" {
		return "", refuse(409, "This backup's copy does not belong to this Server")
	}
	return c.Sealed, nil
}

// backupRepositories lists the S3 Backup Repositories copies can go to
// (administrators).
func (m *Module) backupRepositories(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := []ExternalRepository{}
	if m.ExternalRepositories != nil {
		list, err := m.ExternalRepositories(r.Context())
		if err != nil {
			platform.Error(w, 500, "Could not read the Backup Repositories")
			return
		}
		out = append(out, list...)
	}
	platform.JSON(w, 200, out)
}

// serverTenantString is the tenant a Server belongs to, as kept with a
// backup. Without tenancy's tenant_id column (a schema tenancy has not
// adopted) every Server is the platform tenant's.
func (m *Module) serverTenantString(ctx context.Context, env string) (string, bool) {
	var tid int64
	err := m.DB.QueryRow(ctx, `SELECT tenant_id FROM environments WHERE id::text=$1`, env).Scan(&tid)
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return tenant.ID(tid).String(), true
	case errors.As(err, &pgErr) && pgErr.Code == "42703":
		var one int
		if m.DB.QueryRow(ctx, `SELECT 1 FROM environments WHERE id::text=$1`, env).Scan(&one) != nil {
			return "", false
		}
		return tenant.Platform.String(), true
	}
	return "", false
}

// oneLine is an error as one plain line, for a backup's record and logs.
func oneLine(err error) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, err.Error())
}

// keepOnlyCopies clears the local copy of backups past keep that have a
// copy, each only after its copy was read back from the repository and
// matches the local one exactly.
func (m *Module) keepOnlyCopies(ctx context.Context, env string, keep int) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,sealed,sealed_tenant,digest,engine,external_repository,external_key FROM (
 SELECT *,row_number() OVER (ORDER BY created_at DESC) n FROM crowdsec_backups WHERE environment_id::text=$1 AND reason<>'before-change') x
 WHERE n>$2 AND external_key<>'' AND sealed<>'' AND NOT external_missing LIMIT 20`, env, keep)
	if err != nil {
		return
	}
	type cand struct{ id, sealed, tid, digest, engine, repo, key string }
	var list []cand
	for rows.Next() {
		var c cand
		if rows.Scan(&c.id, &c.sealed, &c.tid, &c.digest, &c.engine, &c.repo, &c.key) == nil {
			list = append(list, c)
		}
	}
	rows.Close()
	for _, c := range list {
		remote, err := m.fetchExternal(ctx, env, c.id, c.repo, c.key, c.tid, c.digest, c.engine)
		if err != nil || remote != c.sealed {
			slog.WarnContext(ctx, "CrowdSec: a backup's copy did not read back as written; its local copy is kept", "backup", c.id, "server_id", env)
			continue
		}
		_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_backups SET sealed='',external_checked_at=$2 WHERE id::text=$1 AND sealed=$3`, c.id, m.now(), c.sealed)
	}
}

// copiesPerRound bounds one round of checking copies.
const copiesPerRound = 50

// checkCopies looks, once a day per backup, whether each copy is still in
// its repository, and alerts for a Server whose copies are gone (a
// lifecycle rule shorter than External Keep, or someone deleting them).
func (m *Module) checkCopies(ctx context.Context) {
	if m.ExternalClient == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT b.id::text,b.environment_id::text,e.name,b.external_repository,b.external_key FROM crowdsec_backups b JOIN environments e ON e.id=b.environment_id
 WHERE b.external_key<>'' AND NOT b.external_missing AND (b.external_checked_at IS NULL OR b.external_checked_at < $1)
 ORDER BY b.external_checked_at NULLS FIRST LIMIT $2`, m.now().Add(-24*time.Hour), copiesPerRound)
	if err != nil {
		return
	}
	type row struct{ id, env, name, repo, key string }
	var list []row
	for rows.Next() {
		var x row
		if rows.Scan(&x.id, &x.env, &x.name, &x.repo, &x.key) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		if ctx.Err() != nil {
			return
		}
		client, _, err := m.ExternalClient(ctx, x.repo)
		if err != nil {
			continue
		}
		ok, err := client.Exists(ctx, x.key)
		if err != nil {
			continue
		}
		_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_backups SET external_checked_at=$2,external_missing=$3 WHERE id::text=$1`, x.id, m.now(), !ok)
		if !ok {
			_ = m.raise(ctx, alerts.Event{Key: "crowdsec:backup-copy:" + x.env, Type: alerts.CrowdSecBackupFailed, Level: "warning", EnvironmentID: x.env, ResourceKind: "environment", ResourceID: x.env, ResourceName: x.name,
				Title:   "CrowdSec backup copies of " + x.name + " are missing",
				Message: "A backup's copy is no longer in its Backup Repository. Check the repository's lifecycle rules: they must keep objects longer than WeManageIt keeps copies."})
		}
	}
}
