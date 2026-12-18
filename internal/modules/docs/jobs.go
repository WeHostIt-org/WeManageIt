package docs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Background work. What DW2 needs on rows written before it, and what a
// change of settings asks of every page, is done here in small batches,
// each its own short transaction, after Core has started, never in a
// migration or a settings request:
//
//   - links: pages whose links are not recorded yet (written before DW2);
//   - search: pages whose search vector is in another language than the
//     tenant's (written before DW2, or before the language changed); a
//     page written meanwhile is read in the current language as it is
//     written, so it is never left behind;
//   - files: attachments whose bytes still sit in the attachment row (moved
//     to docs_blobs) and images whose metadata has not been taken out of
//     the copy pages show;
//   - rescans: files the malware scanner has not checked, tried again
//     hourly while a scanner is set, or at once when an administrator asks.
//
// Every batch picks rows with FOR UPDATE SKIP LOCKED, so several Core
// nodes share the work and a stop loses nothing: what is done is marked
// done in the same transaction. Progress is counted per tenant from the
// rows still pending (JobProgress, in the settings).

const (
	jobPages     = 25
	jobSearch    = 200
	jobFiles     = 10
	jobRescans   = 5
	jobInterval  = time.Minute
	rescanPeriod = time.Hour
)

// JobProgress is the background work still to do for a tenant.
type JobProgress struct {
	// Links is how many pages' links are still to be recorded.
	Links int `json:"links"`
	// Search is how many pages are still to be read in the search
	// language.
	Search int `json:"search"`
	// Files is how many attachments are still to be moved or cleaned of
	// metadata.
	Files int `json:"files"`
	// Unscanned is how many files the malware scanner has not checked.
	Unscanned int `json:"unscanned"`
}

// wakeUp starts the background work at once.
func (m *Module) wakeUp() {
	if m.wake == nil {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Run does the background work until ctx ends: at start, every minute and
// whenever wakeUp is called.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(jobInterval)
	defer t.Stop()
	for {
		if err := m.Drain(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("docs background work", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.wake:
		}
	}
}

// Drain does batches until nothing is left (rescans: those due).
func (m *Module) Drain(ctx context.Context) error {
	for _, step := range []func(context.Context) (int, error){m.linkBatch, m.searchBatch, m.fileBatch, m.rescanBatch, m.importBatch, m.gitBatch} {
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			n, err := step(ctx)
			if err != nil {
				return err
			}
			if n == 0 {
				break
			}
		}
	}
	return nil
}

// linkRetry is how long a page whose links could not be recorded waits
// before it is tried again.
var linkRetry = time.Hour

// linkBatch records the links of a few pages, reading their bodies one at
// a time. A page that fails is marked and skipped (each page has its own
// savepoint), and tried again after linkRetry, so one page never stops the
// work for the others.
func (m *Module) linkBatch(ctx context.Context) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT tenant_id,id::text,space_id::text FROM docs_pages WHERE NOT links_indexed AND (links_retry_at IS NULL OR links_retry_at<now()) LIMIT $1 FOR UPDATE SKIP LOCKED`, jobPages)
		if err != nil {
			return err
		}
		type pg struct {
			t         int64
			id, space string
		}
		var batch []pg
		for rows.Next() {
			var p pg
			if err := rows.Scan(&p.t, &p.id, &p.space); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, p := range batch {
			// Pages in the trash too, so their links are there when they
			// are restored.
			err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
				var body string
				if err := sp.QueryRow(ctx, `SELECT body FROM docs_pages WHERE tenant_id=$1 AND id=$2`, p.t, p.id).Scan(&body); err != nil {
					return err
				}
				if err := refreshLinks(ctx, sp, p.t, p.space, p.id, body); err != nil {
					return err
				}
				_, err := sp.Exec(ctx, `UPDATE docs_pages SET links_indexed=true,links_retry_at=NULL WHERE tenant_id=$1 AND id=$2`, p.t, p.id)
				return err
			})
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				slog.Warn("docs: could not record a page's links; trying it again later", "page", p.id, "error", err)
				if _, err := tx.Exec(ctx, `UPDATE docs_pages SET links_retry_at=now()+make_interval(secs=>$3) WHERE tenant_id=$1 AND id=$2`, p.t, p.id, linkRetry.Seconds()); err != nil {
					return err
				}
			}
		}
		n = len(batch)
		return nil
	})
	return n, err
}

// searchBatch reads a few pages again in their tenant's search language
// (setting search_lang runs the search trigger, which sets it to the
// current language).
func (m *Module) searchBatch(ctx context.Context) (int, error) {
	tag, err := m.DB.Exec(ctx, `WITH b AS (SELECT p.tenant_id,p.id FROM docs_pages p LEFT JOIN docs_settings s ON s.tenant_id=p.tenant_id
 WHERE p.search_lang<>COALESCE(s.search_language,'simple') LIMIT $1 FOR UPDATE OF p SKIP LOCKED)
 UPDATE docs_pages p SET search_lang=search_lang FROM b WHERE p.tenant_id=b.tenant_id AND p.id=b.id`, jobSearch)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// fileBatch moves a few attachments' bytes to docs_blobs (one row at a
// time, without sorting) and gives images written before metadata was
// taken out a copy without it.
func (m *Module) fileBatch(ctx context.Context) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT tenant_id,id::text,sha256,content_type,kind,display_sha256,data IS NOT NULL,meta_checked FROM docs_attachments
 WHERE data IS NOT NULL OR NOT meta_checked LIMIT $1 FOR UPDATE SKIP LOCKED`, jobFiles)
		if err != nil {
			return err
		}
		type att struct {
			t                       int64
			id, sha, ct, kind, disp string
			inRow, checked          bool
		}
		var batch []att
		for rows.Next() {
			var a att
			if err := rows.Scan(&a.t, &a.id, &a.sha, &a.ct, &a.kind, &a.disp, &a.inRow, &a.checked); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, a := range batch {
			if a.inRow {
				if _, err := tx.Exec(ctx, `INSERT INTO docs_blobs(tenant_id,sha256,size,data) SELECT tenant_id,sha256,length(data),data FROM docs_attachments WHERE tenant_id=$1 AND id=$2 ON CONFLICT DO NOTHING`, a.t, a.id); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE docs_attachments SET data=NULL WHERE tenant_id=$1 AND id=$2`, a.t, a.id); err != nil {
					return err
				}
			}
			if !a.checked && a.disp == "" && a.kind == "image" && (a.ct == "image/png" || a.ct == "image/jpeg") {
				var data []byte
				if err := tx.QueryRow(ctx, `SELECT data FROM docs_blobs WHERE tenant_id=$1 AND sha256=$2`, a.t, a.sha).Scan(&data); err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				if clean := stripMetadata(a.ct, data); len(data) > 0 && len(clean) != len(data) {
					sum := sha256.Sum256(clean)
					disp := hex.EncodeToString(sum[:])
					if err := putBlob(ctx, tx, a.t, disp, clean); err != nil {
						return err
					}
					if _, err := tx.Exec(ctx, `UPDATE docs_attachments SET display_sha256=$3 WHERE tenant_id=$1 AND id=$2`, a.t, a.id, disp); err != nil {
						return err
					}
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE docs_attachments SET meta_checked=true WHERE tenant_id=$1 AND id=$2`, a.t, a.id); err != nil {
				return err
			}
		}
		n = len(batch)
		return nil
	})
	return n, err
}

// rescanBytes is the most file bytes one cycle of background work sends
// to the scanner (at least one file is sent).
var rescanBytes = 64 << 20

// rescanBatch sends a few unscanned files to the installation's scanner.
// A file the scanner cannot check (too large, unreachable) waits an hour.
// The files are claimed in a short transaction (stamped, so other nodes
// skip them) and scanned outside it, each result written on its own; a
// cycle sends at most jobRescans files and rescanBytes bytes. Drain runs
// one batch a cycle: what is left waits for the next.
func (m *Module) rescanBatch(ctx context.Context) (int, error) {
	addr, maxMB, err := m.scanner(ctx)
	if err != nil || addr == "" {
		return 0, err
	}
	type att struct {
		t       int64
		id, sha string
		size    int
	}
	var batch []att
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT a.tenant_id,a.id::text,a.sha256,a.size FROM docs_attachments a
 WHERE a.scan='unscanned' AND (a.scanned_at IS NULL OR a.scanned_at<now()-make_interval(secs=>$2)) ORDER BY a.created_at LIMIT $1 FOR UPDATE SKIP LOCKED`, jobRescans, rescanPeriod.Seconds())
		if err != nil {
			return err
		}
		total := 0
		for rows.Next() {
			var a att
			if err := rows.Scan(&a.t, &a.id, &a.sha, &a.size); err != nil {
				rows.Close()
				return err
			}
			if len(batch) > 0 && total+a.size > rescanBytes {
				continue
			}
			total += a.size
			batch = append(batch, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, a := range batch {
			if _, err := tx.Exec(ctx, `UPDATE docs_attachments SET scanned_at=now() WHERE tenant_id=$1 AND id=$2`, a.t, a.id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, a := range batch {
		result := "unscanned"
		if a.size <= maxMB<<20 {
			var data []byte
			if err := m.DB.QueryRow(ctx, `SELECT data FROM docs_blobs WHERE tenant_id=$1 AND sha256=$2`, a.t, a.sha).Scan(&data); err == nil {
				found, err := scanBytes(ctx, addr, data)
				switch {
				case err != nil:
				case found != "":
					result = "found"
				default:
					result = "clean"
				}
			}
		}
		if _, err := m.DB.Exec(ctx, `UPDATE docs_attachments SET scan=$3,scanned_at=now() WHERE tenant_id=$1 AND id=$2 AND scan='unscanned'`, a.t, a.id, result); err != nil {
			return 0, err
		}
	}
	// One batch a cycle.
	return 0, nil
}

// progress counts a tenant's pending background work.
func (m *Module) progress(ctx context.Context) (JobProgress, error) {
	var p JobProgress
	t := tenantOf(ctx)
	err := m.DB.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM docs_pages WHERE tenant_id=$1 AND NOT links_indexed),
 (SELECT count(*) FROM docs_pages p WHERE p.tenant_id=$1 AND p.search_lang<>COALESCE((SELECT search_language FROM docs_settings WHERE tenant_id=$1),'simple')),
 (SELECT count(*) FROM docs_attachments WHERE tenant_id=$1 AND (data IS NOT NULL OR NOT meta_checked)),
 (SELECT count(*) FROM docs_attachments WHERE tenant_id=$1 AND scan='unscanned')`, t).Scan(&p.Links, &p.Search, &p.Files, &p.Unscanned)
	return p, err
}

// rescan asks for the tenant's unscanned files to be checked again now.
func (m *Module) rescan(w http.ResponseWriter, r *http.Request) {
	if platform.CurrentUser(r).Role != "admin" {
		platform.Error(w, 403, "Only administrators rescan files")
		return
	}
	ctx := r.Context()
	if addr, _, err := m.scanner(ctx); err != nil || addr == "" {
		platform.Error(w, 409, "No malware scanner is set for this installation")
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE docs_attachments SET scanned_at=NULL WHERE tenant_id=$1 AND scan='unscanned'`, tenantOf(ctx)); err != nil {
		fail(w, err, "Rescan")
		return
	}
	m.wakeUp()
	platform.Audit(m.DB, r, "docs.attachment.rescan", "docs", "success")
	p, err := m.progress(ctx)
	if err != nil {
		fail(w, err, "Rescan")
		return
	}
	platform.JSON(w, 202, p)
}
