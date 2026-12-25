// Package software is the software inventory: an index of the packages in
// every SBOM the vulnerabilities module keeps (images once per image ID,
// and each Server's own operating system packages), so they can be listed
// per Server and Stack, searched across the fleet and exported as
// CycloneDX or SPDX. Where software runs comes from vuln_links, which each
// scan rewrites, so the inventory follows what the Server runs now.
package software

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Module keeps the index.
type Module struct {
	DB *pgxpool.Pool
	// Scope reports the Servers u may see in vulnerability data: every
	// one (all) or those in envs (vulnerabilities.Module.ServerScope).
	Scope func(ctx context.Context, u platform.User) (all bool, envs []string, err error)

	wake chan struct{}
}

const schema = `CREATE TABLE software_artifacts(artifact_id uuid PRIMARY KEY REFERENCES vuln_artifacts(id) ON DELETE CASCADE,
 os text NOT NULL DEFAULT '',components integer NOT NULL DEFAULT 0,digest text NOT NULL,error text NOT NULL DEFAULT '',indexed_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE software_components(artifact_id uuid NOT NULL REFERENCES vuln_artifacts(id) ON DELETE CASCADE,ref text NOT NULL,
 name text NOT NULL,version text NOT NULL,version_key text NOT NULL,ecosystem text NOT NULL DEFAULT '',purl text NOT NULL DEFAULT '',
 licenses text[] NOT NULL DEFAULT '{}',source text NOT NULL DEFAULT '',layer text NOT NULL DEFAULT '',PRIMARY KEY(artifact_id,ref));
CREATE INDEX software_components_name ON software_components(lower(name) text_pattern_ops,version_key);
CREATE INDEX software_components_source ON software_components(lower(source) text_pattern_ops,version_key) WHERE source<>'';
CREATE INDEX software_components_purl ON software_components(purl text_pattern_ops) WHERE purl<>'';`

// New applies the schema. Call it after the vulnerabilities module's.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.software.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='software' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('software',1);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, wake: make(chan struct{}, 1)}, tx.Commit(ctx)
}

// Saved indexes an artifact the vulnerabilities module just stored; it
// is vulnerabilities.Module.ArtifactSaved. A failure is logged, never the
// scan's.
func (m *Module) Saved(ctx context.Context, id string) {
	if err := m.Index(ctx, id); err != nil && ctx.Err() == nil {
		slog.ErrorContext(ctx, "Software inventory: could not index SBOM", "sbom_id", id, "error", err)
	}
}

type parsedKey struct{}

type alreadyParsed struct {
	Parsed
	sum [sha256.Size]byte
}

// WithParsed hands an SBOM that was just parsed to the index, so that a
// large one is not parsed again when it is stored.
func WithParsed(ctx context.Context, content []byte, p Parsed) context.Context {
	return context.WithValue(ctx, parsedKey{}, alreadyParsed{p, sha256.Sum256(content)})
}

// Index replaces an artifact's packages with those of its stored SBOM,
// unless the SBOM is the one already indexed.
func (m *Module) Index(ctx context.Context, id string) error {
	var stored []byte
	if err := m.DB.QueryRow(ctx, `SELECT sbom FROM vuln_artifacts WHERE id::text=$1`, id).Scan(&stored); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	sum := sha256.Sum256(stored)
	digest := hex.EncodeToString(sum[:])
	var known string
	_ = m.DB.QueryRow(ctx, `SELECT digest FROM software_artifacts WHERE artifact_id::text=$1`, id).Scan(&known)
	if known == digest {
		return nil
	}
	sbom, err := decompress(stored)
	var parsed Parsed
	if err == nil {
		if at, ok := ctx.Value(parsedKey{}).(alreadyParsed); ok && at.sum == sha256.Sum256(sbom) {
			parsed = at.Parsed
		} else {
			parsed, err = Parse(sbom)
		}
	}
	tx, txErr := m.DB.Begin(ctx)
	if txErr != nil {
		return txErr
	}
	defer tx.Rollback(ctx)
	if _, txErr = tx.Exec(ctx, `DELETE FROM software_components WHERE artifact_id::text=$1`, id); txErr != nil {
		return txErr
	}
	reason := ""
	if err != nil {
		// Remembered with the digest, so a broken SBOM is not read again
		// until it changes.
		reason = err.Error()
	} else if len(parsed.Components) > 0 {
		var artifact pgtype.UUID
		if txErr = artifact.Scan(id); txErr != nil {
			return txErr
		}
		rows := make([][]any, 0, len(parsed.Components))
		for _, c := range parsed.Components {
			rows = append(rows, []any{artifact, c.Ref, c.Name, c.Version, VersionKey(c.Version), c.Ecosystem, c.PURL, c.Licenses, c.Source, c.Layer})
		}
		if _, txErr = tx.CopyFrom(ctx, pgx.Identifier{"software_components"}, []string{"artifact_id", "ref", "name", "version", "version_key", "ecosystem", "purl", "licenses", "source", "layer"}, pgx.CopyFromRows(rows)); txErr != nil {
			return txErr
		}
	}
	if _, txErr = tx.Exec(ctx, `INSERT INTO software_artifacts(artifact_id,os,components,digest,error,indexed_at) VALUES($1,$2,$3,$4,$5,now())
 ON CONFLICT(artifact_id) DO UPDATE SET os=EXCLUDED.os,components=EXCLUDED.components,digest=EXCLUDED.digest,error=EXCLUDED.error,indexed_at=now()`,
		id, parsed.OS, len(parsed.Components), digest, reason); txErr != nil {
		return txErr
	}
	if txErr = publish(ctx, tx, id); txErr != nil {
		return txErr
	}
	if txErr = tx.Commit(ctx); txErr != nil {
		return txErr
	}
	return err
}

// publish tells open views of the Servers using an artifact, and the
// fleet view, that their software changed.
func publish(ctx context.Context, tx pgx.Tx, artifact string) error {
	if err := live.Publish(ctx, tx, "/vulnerabilities/software/index"); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT environment_id::text FROM vuln_links WHERE artifact_id::text=$1`, artifact)
	if err != nil {
		return err
	}
	envs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, e := range envs {
		if err = live.Publish(ctx, tx, "/vulnerabilities/software/servers/"+e); err != nil {
			return err
		}
	}
	return nil
}

// Backfill indexes artifacts that have no index yet, a batch at a time,
// and reports how many it indexed.
func (m *Module) Backfill(ctx context.Context) (int, error) {
	done := 0
	for {
		rows, err := m.DB.Query(ctx, `SELECT a.id::text FROM vuln_artifacts a LEFT JOIN software_artifacts s ON s.artifact_id=a.id WHERE s.artifact_id IS NULL ORDER BY a.created_at LIMIT 20`)
		if err != nil {
			return done, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(ids) == 0 {
			return done, err
		}
		for _, id := range ids {
			if err = m.Index(ctx, id); err != nil {
				if ctx.Err() != nil {
					return done, ctx.Err()
				}
				// Index records a parse failure; anything else stops the
				// round, to try again later.
				var n int
				if m.DB.QueryRow(ctx, `SELECT count(*) FROM software_artifacts WHERE artifact_id::text=$1`, id).Scan(&n) != nil || n == 0 {
					return done, err
				}
			}
			done++
		}
	}
}

// Wake asks Run to look for unindexed SBOMs now.
func (m *Module) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Run indexes SBOMs saved before the inventory existed, or missed while a
// Core was stopping, at start and every ten minutes.
func (m *Module) Run(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		if n, err := m.Backfill(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Software inventory: backfill failed", "error", err)
		} else if n > 0 {
			slog.InfoContext(ctx, "Software inventory: indexed SBOMs", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		}
	}
}

func decompress(b []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, 256<<20))
}
