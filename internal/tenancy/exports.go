package tenancy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Copies of a tenant's data (docs/TENANTS.md "A Tenant's Data"): platform
// staff make them of any tenant, a Tenant Owner of its own, and its Tenant
// Admins of its Activity. A copy is made in the background, kept in the
// database for exportDays and then deleted.

const (
	exportDays = 7
	// maxExports is how many copies a tenant keeps at a time, maxRunning
	// how many are made at a time in the whole install.
	maxExports, maxRunning = 5, 4
	exportPart             = 2 << 20
	// maxExport is the largest copy; a tenant with more is moved by backup.
	maxExport    = 20 << 30
	exportBudget = 2 * time.Hour
	// exportStale is how long a copy may show no progress before it counts
	// as abandoned: its Core stopped.
	exportStale = 10 * time.Minute
)

// TenantCopy is a copy of a tenant's data.
type TenantCopy struct {
	ID string `json:"id"`
	// Kind is full or activity.
	Kind string `json:"kind"`
	// Status is running, ready or failed, and Problem says why it failed.
	Status  string `json:"status"`
	Problem string `json:"problem"`
	// From and To are the days of an activity copy.
	From      string    `json:"from"`
	To        string    `json:"to"`
	Tables    int       `json:"tables"`
	Records   int64     `json:"records"`
	Files     int       `json:"files"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

const copyColumns = `id::text,kind,status,problem,COALESCE(to_char(from_day,'YYYY-MM-DD'),''),COALESCE(to_char(to_day,'YYYY-MM-DD'),''),tables,records,files,size,sha256,created_by,created_at,expires_at`

func scanCopy(row pgx.Row, c *TenantCopy) error {
	return row.Scan(&c.ID, &c.Kind, &c.Status, &c.Problem, &c.From, &c.To, &c.Tables, &c.Records, &c.Files, &c.Size, &c.SHA256, &c.CreatedBy, &c.CreatedAt, &c.ExpiresAt)
}

// partsWriter keeps what is written to it as parts of export id.
type partsWriter struct {
	m    *Module
	ctx  context.Context
	id   string
	buf  []byte
	n    int
	size int64
	sum  hash.Hash
}

func (m *Module) newParts(ctx context.Context, id string) *partsWriter {
	return &partsWriter{m: m, ctx: ctx, id: id, buf: make([]byte, 0, exportPart), sum: sha256.New()}
}

var errTooLarge = errors.New("larger than 20 GiB")

func (p *partsWriter) Write(b []byte) (int, error) {
	whole := len(b)
	for len(b) > 0 {
		n := min(cap(p.buf)-len(p.buf), len(b))
		p.buf, b = append(p.buf, b[:n]...), b[n:]
		if len(p.buf) == cap(p.buf) {
			if err := p.flush(); err != nil {
				return 0, err
			}
		}
	}
	return whole, nil
}

func (p *partsWriter) flush() error {
	if len(p.buf) == 0 {
		return nil
	}
	if p.size += int64(len(p.buf)); p.size > maxExport {
		return errTooLarge
	}
	p.sum.Write(p.buf)
	// The part goes in only while the copy is still wanted.
	tag, err := p.m.DB.Exec(p.ctx, `WITH x AS (UPDATE tenant_exports SET updated_at=now(),size=$4 WHERE id=$1 AND status='running' RETURNING id) INSERT INTO tenant_export_parts(export_id,part,data) SELECT id,$2,$3 FROM x`, p.id, p.n, p.buf, p.size)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("the copy was deleted meanwhile")
	}
	p.n++
	p.buf = p.buf[:0]
	return nil
}

func (p *partsWriter) digest() string { return hex.EncodeToString(p.sum.Sum(nil)) }

// partsReader reads a kept copy from any place, a part at a time.
type partsReader struct {
	m    *Module
	ctx  context.Context
	id   string
	size int64
	part int64
	data []byte
}

func (p *partsReader) ReadAt(b []byte, at int64) (int, error) {
	n := 0
	for n < len(b) {
		if at >= p.size {
			return n, io.EOF
		}
		if want := at / exportPart; p.data == nil || want != p.part {
			var data []byte
			if err := p.m.DB.QueryRow(p.ctx, `SELECT data FROM tenant_export_parts WHERE export_id=$1 AND part=$2`, p.id, want).Scan(&data); err != nil {
				return n, err
			}
			p.part, p.data = want, data
		}
		off := at - p.part*exportPart
		if off >= int64(len(p.data)) {
			return n, io.ErrUnexpectedEOF
		}
		k := copy(b[n:], p.data[off:])
		n, at = n+k, at+int64(k)
	}
	return n, nil
}

// CopyInput asks for a copy.
type CopyInput struct {
	// Kind is full (everything but secret values) or activity.
	Kind string `json:"kind"`
	// From and To are the days of an activity copy (YYYY-MM-DD, UTC).
	From string `json:"from"`
	To   string `json:"to"`
}

func (m *Module) copies(w http.ResponseWriter, r *http.Request, id tenant.ID, owner bool) {
	rows, err := m.DB.Query(tenant.AsPlatform(r.Context()), `SELECT `+copyColumns+` FROM tenant_exports WHERE tenant_id=$1 AND (kind='activity' OR $2) AND expires_at>now() ORDER BY created_at DESC,id`, int64(id), owner)
	if err != nil {
		platform.Error(w, 500, "Could not load the copies")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c TenantCopy, err error) { return c, scanCopy(row, &c) })
	if err != nil {
		platform.Error(w, 500, "Could not load the copies")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) makeCopy(w http.ResponseWriter, r *http.Request, id tenant.ID, owner, staff bool) {
	var in CopyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var from, to time.Time
	switch in.Kind {
	case "full":
		if !owner {
			platform.Error(w, 403, "Only a Tenant Owner can copy everything of the tenant")
			return
		}
		if in.From != "" || in.To != "" {
			platform.Error(w, 400, "A full copy has no period")
			return
		}
	case "activity":
		var err, err2 error
		from, err = time.Parse(time.DateOnly, in.From)
		to, err2 = time.Parse(time.DateOnly, in.To)
		if err != nil || err2 != nil || to.Before(from) || to.Sub(from) > 3660*24*time.Hour {
			platform.Error(w, 400, "Choose the first and the last day, at most ten years apart")
			return
		}
	default:
		platform.Error(w, 400, "Copy everything (full) or the Activity (activity)")
		return
	}
	by := platform.CurrentUser(r)
	c := TenantCopy{}
	if !m.change(w, r, "Could not start the copy", func(ctx context.Context, tx pgx.Tx) error {
		// One at a time for each tenant, and few in the whole install.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema()||':wmi.tenant.exports'))`); err != nil {
			return err
		}
		if err := sweepExports(ctx, tx); err != nil {
			return err
		}
		var erased bool
		if err := tx.QueryRow(ctx, `SELECT erased_at IS NOT NULL OR EXISTS(SELECT 1 FROM tenant_erasures e WHERE e.tenant_id=t.id) FROM tenants t WHERE id=$1 AND id<>1 FOR SHARE`, int64(id)).Scan(&erased); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return refusal{404, "Tenant not found"}
			}
			return err
		}
		if erased {
			return refusal{409, "This tenant was erased; nothing of it is left to copy"}
		}
		var running, kept, all int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE tenant_id=$1 AND status='running'),count(*) FILTER (WHERE tenant_id=$1),count(*) FILTER (WHERE status='running') FROM tenant_exports`, int64(id)).Scan(&running, &kept, &all); err != nil {
			return err
		}
		switch {
		case running > 0:
			return refusal{409, "A copy of this tenant is being made already"}
		case kept >= maxExports:
			return refusal{409, "This tenant has " + strconv.Itoa(kept) + " copies. Delete one first"}
		case all >= maxRunning:
			return refusal{429, "Several copies are being made already. Try again in a few minutes"}
		}
		var f, t any
		resource, details := "full", map[string]any{"kind": in.Kind}
		if in.Kind == "activity" {
			f, t = in.From, in.To
			resource = "activity"
			details["from"], details["to"] = in.From, in.To
		}
		if err := scanCopy(tx.QueryRow(ctx, `INSERT INTO tenant_exports(id,tenant_id,kind,from_day,to_day,by_platform,created_by,expires_at) VALUES($1,$2,$3,$4::date,$5::date,$6,$7,now()+make_interval(days=>$8)) RETURNING `+copyColumns,
			platform.ID(), int64(id), in.Kind, f, t, staff, by.Username, exportDays), &c); err != nil {
			return err
		}
		return m.record(ctx, tx, id, by, "tenancy.data.copy", resource, details)
	}) {
		return
	}
	go m.runCopy(context.WithoutCancel(tenant.AsPlatform(r.Context())), id, c, from, to)
	platform.JSON(w, 202, c)
}

// runCopy makes a copy, apart from the request that asked for it.
func (m *Module) runCopy(ctx context.Context, id tenant.ID, c TenantCopy, from, to time.Time) {
	ctx, cancel := context.WithTimeout(ctx, exportBudget)
	defer cancel()
	p := m.newParts(ctx, c.ID)
	var man Manifest
	err := func() error {
		// Everything is read as it stood at one moment.
		tx, err := m.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout=0`); err != nil {
			return err
		}
		if c.Kind == "activity" {
			man, err = m.writeActivity(ctx, tx, p, id, c.CreatedBy, from, to)
		} else {
			man, err = m.writeCopy(ctx, tx, p, id, c.CreatedBy)
		}
		if err != nil {
			return err
		}
		return p.flush()
	}()
	if err == nil {
		files := 0
		for _, f := range man.Files {
			if len(f.Path) > 6 && f.Path[:6] == "files/" {
				files++
			}
		}
		_, err = m.DB.Exec(ctx, `UPDATE tenant_exports SET status='ready',tables=$2,records=$3,files=$4,size=$5,sha256=$6,updated_at=now() WHERE id=$1 AND status='running'`, c.ID, len(man.Tables), man.Records, files, p.size, p.digest())
	}
	if err == nil {
		return
	}
	slog.WarnContext(ctx, "Tenancy: a copy of a tenant's data failed", "tenant", int64(id), "error", err)
	problem := "It could not be made. Core's log says why."
	if errors.Is(err, errTooLarge) {
		problem = "The tenant has more than 20 GiB, which is the most one copy holds."
	}
	ctx, end := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer end()
	m.dropCopy(ctx, c.ID, problem)
}

// dropCopy marks a copy failed and deletes what was written of it.
func (m *Module) dropCopy(ctx context.Context, id, problem string) {
	_, err := m.DB.Exec(ctx, `WITH x AS (UPDATE tenant_exports SET status='failed',problem=$2,size=0,updated_at=now() WHERE id=$1 RETURNING id) DELETE FROM tenant_export_parts p USING x WHERE p.export_id=x.id`, id, problem)
	if err != nil {
		slog.WarnContext(ctx, "Tenancy: a failed copy was not cleaned up", "export", id, "error", err)
	}
}

// sweepExports deletes expired copies and gives up abandoned ones.
func sweepExports(ctx context.Context, q platform.Execer) error {
	if _, err := q.Exec(ctx, `DELETE FROM tenant_exports WHERE expires_at<=now()`); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `UPDATE tenant_exports SET status='failed',problem='Core stopped while it was made. Make it again.',updated_at=now() WHERE status='running' AND updated_at<now()-make_interval(secs=>$1)`, exportStale.Seconds())
	return err
}

func (m *Module) copyFile(w http.ResponseWriter, r *http.Request, id tenant.ID, owner bool) {
	ctx, export := tenant.AsPlatform(r.Context()), r.PathValue("copy")
	var c TenantCopy
	var slug string
	if !uuidPattern.MatchString(export) || scanCopy(m.DB.QueryRow(ctx, `SELECT `+copyColumns+` FROM tenant_exports WHERE id=$1 AND tenant_id=$2 AND (kind='activity' OR $3) AND expires_at>now()`, export, int64(id), owner), &c) != nil ||
		m.DB.QueryRow(ctx, `SELECT slug FROM tenants WHERE id=$1`, int64(id)).Scan(&slug) != nil {
		platform.Error(w, 404, "Copy not found")
		return
	}
	if c.Status != "ready" {
		platform.Error(w, 409, "This copy is not ready")
		return
	}
	if err := m.record(ctx, m.DB, id, platform.CurrentUser(r), "tenancy.data.download", c.Kind, map[string]any{"kind": c.Kind, "sha256": c.SHA256}); err != nil {
		platform.Error(w, 503, "The download could not be recorded, so it was not started")
		return
	}
	name := slug + "-export"
	if c.Kind == "activity" {
		name = slug + "-activity-" + c.From + "-" + c.To
	}
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Length", strconv.FormatInt(c.Size, 10))
	h.Set("Content-Disposition", `attachment; filename="`+name+`.zip"`)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	rc := http.NewResponseController(w)
	for part := 0; int64(part)*exportPart < c.Size; part++ {
		var b []byte
		if err := m.DB.QueryRow(ctx, `SELECT data FROM tenant_export_parts WHERE export_id=$1 AND part=$2`, c.ID, part).Scan(&b); err != nil {
			slog.WarnContext(ctx, "Tenancy: a copy's download stopped", "export", c.ID, "error", err)
			panic(http.ErrAbortHandler)
		}
		_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Minute))
		if _, err := w.Write(b); err != nil {
			return
		}
	}
}

func (m *Module) deleteCopy(w http.ResponseWriter, r *http.Request, id tenant.ID, owner bool) {
	export := r.PathValue("copy")
	if !uuidPattern.MatchString(export) {
		platform.Error(w, 404, "Copy not found")
		return
	}
	if m.change(w, r, "Could not delete the copy", func(ctx context.Context, tx pgx.Tx) error {
		var kind string
		err := tx.QueryRow(ctx, `DELETE FROM tenant_exports WHERE id=$1 AND tenant_id=$2 AND (kind='activity' OR $3) RETURNING kind`, export, int64(id), owner).Scan(&kind)
		if errors.Is(err, pgx.ErrNoRows) {
			return refusal{404, "Copy not found"}
		}
		if err != nil {
			return err
		}
		return m.record(ctx, tx, id, platform.CurrentUser(r), "tenancy.data.delete", kind, map[string]any{"kind": kind})
	}) {
		w.WriteHeader(204)
	}
}

// ownData is a request about the tenant's own copies: its Owners and
// Admins, never someone with support access, who only looks around.
func ownData(w http.ResponseWriter, r *http.Request) (a Access, owner, ok bool) {
	if a, ok = managing(w, r); !ok {
		return a, false, false
	}
	if a.Support != nil {
		platform.Error(w, 403, "Support access cannot take a tenant's data")
		return a, false, false
	}
	return a, a.Role == "owner", true
}

func (m *Module) staffData(w http.ResponseWriter, r *http.Request) (tenant.ID, bool) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return 0, false
	}
	id, ok := pathTenant(w, r)
	return id, ok && m.exists(w, r, id)
}

func (m *Module) TenantCopies(w http.ResponseWriter, r *http.Request) {
	if id, ok := m.staffData(w, r); ok {
		m.copies(w, r, id, true)
	}
}

func (m *Module) MakeTenantCopy(w http.ResponseWriter, r *http.Request) {
	if id, ok := m.staffData(w, r); ok && m.stepUp(w, r, true) {
		m.makeCopy(w, r, id, true, true)
	}
}

func (m *Module) TenantCopyFile(w http.ResponseWriter, r *http.Request) {
	if id, ok := m.staffData(w, r); ok {
		m.copyFile(w, r, id, true)
	}
}

func (m *Module) DeleteTenantCopy(w http.ResponseWriter, r *http.Request) {
	if id, ok := m.staffData(w, r); ok {
		m.deleteCopy(w, r, id, true)
	}
}

func (m *Module) OwnCopies(w http.ResponseWriter, r *http.Request) {
	if a, owner, ok := ownData(w, r); ok {
		m.copies(w, r, a.Tenant, owner)
	}
}

func (m *Module) MakeOwnCopy(w http.ResponseWriter, r *http.Request) {
	if a, owner, ok := ownData(w, r); ok && m.stepUp(w, r, true) {
		m.makeCopy(w, r, a.Tenant, owner, false)
	}
}

func (m *Module) OwnCopyFile(w http.ResponseWriter, r *http.Request) {
	if a, owner, ok := ownData(w, r); ok {
		m.copyFile(w, r, a.Tenant, owner)
	}
}

func (m *Module) DeleteOwnCopy(w http.ResponseWriter, r *http.Request) {
	if a, owner, ok := ownData(w, r); ok {
		m.deleteCopy(w, r, a.Tenant, owner)
	}
}
