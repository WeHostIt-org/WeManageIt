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
	raw, err := io.ReadAll(io.LimitReader(body, externalMax+1))
	if err != nil || len(raw) > externalMax {
		return "", refuse(409, "This backup's copy is damaged")
	}
	var c externalCopy
	if json.Unmarshal(raw, &c) != nil || c.ID != id || c.Environment != env || c.Tenant != tid || c.Digest != digest || c.Engine != engine || c.Sealed == "" {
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

// tenantString is ctx's tenant as kept with a backup.
func tenantString(ctx context.Context) string { return tenant.Of(ctx).String() }

// oneLine is an error as one plain line, for a backup's record and logs.
func oneLine(err error) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, err.Error())
}
