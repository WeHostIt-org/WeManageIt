package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/version"
)

// Erasing an archived tenant (docs/TENANTS.md "Erase a Tenant"): once its
// retention ended, every row of it is deleted in one transaction, then its
// logs and metrics, its data key and the words of its Activity. The tables
// come from the catalog and are counted again afterwards, and a signed
// report of both counts stays with the tenant's empty row, whose slug is
// never given to another tenant.

// keptAtErasure are tables an erasure treats apart: the Activity's entries are links
// of a sealed chain and keep their place without their words, and stored
// files of Flows are deleted by Flows, once no row names them.
var keptAtErasure = map[string]bool{"audit": true, "flow_binary_blobs": true, "tenant_erasures": true}

// Erased is the report of an erasure, as it was signed.
type Erased struct {
	Format string `json:"format"`
	Tenant struct {
		ID         int64      `json:"id"`
		Slug       string     `json:"slug"`
		Name       string     `json:"name"`
		ArchivedAt *time.Time `json:"archivedAt"`
		KeptUntil  *time.Time `json:"keptUntil"`
	} `json:"tenant"`
	ErasedAt time.Time `json:"erasedAt"`
	ErasedBy string    `json:"erasedBy"`
	Version  string    `json:"version"`
	// Tables are the tables that held records of the tenant.
	Tables  []Copied `json:"tables"`
	Records int64    `json:"records"`
	// LogLines are the log lines deleted.
	LogLines int64 `json:"logLines"`
	// Activity is how many entries of its Activity lost their words.
	Activity int64 `json:"activity"`
	// KeyDestroyed: the key its secrets were sealed with is gone, so copies
	// of them in older backups cannot be opened.
	KeyDestroyed bool `json:"keyDestroyed"`
	// LeftAfter is how many records a second count found: none.
	LeftAfter int64     `json:"leftAfter"`
	CheckedAt time.Time `json:"checkedAt"`
	// Remains says what an erasure does not reach.
	Remains []string `json:"remains"`
}

// Erasure is what erasing a tenant would do, does, or did.
type Erasure struct {
	// Allowed says whether it can start now, and Problem why not.
	Allowed bool   `json:"allowed"`
	Problem string `json:"problem"`
	// Status is "" before, then running, failed or done.
	Status string `json:"status"`
	// Tables and Records are what the tenant has now.
	Tables   int   `json:"tables"`
	Records  int64 `json:"records"`
	Activity int64 `json:"activity"`
	Key      bool  `json:"key"`
	// Telemetry says whether its logs and metrics are kept where they can
	// be told apart and deleted.
	Telemetry bool       `json:"telemetry"`
	StartedBy string     `json:"startedBy"`
	StartedAt *time.Time `json:"startedAt"`
	Report    *Erased    `json:"report"`
}

func (m *Module) erasure(ctx context.Context, id tenant.ID) (Erasure, error) {
	var out Erasure
	var report string
	err := m.DB.QueryRow(ctx, `SELECT status,problem,started_by,started_at,report FROM tenant_erasures WHERE tenant_id=$1`, int64(id)).Scan(&out.Status, &out.Problem, &out.StartedBy, &out.StartedAt, &report)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if out.Status == "done" {
		out.Report = &Erased{}
		return out, json.Unmarshal([]byte(report), out.Report)
	}
	var status string
	var until *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT status,retain_until FROM tenants WHERE id=$1 AND id<>1`, int64(id)).Scan(&status, &until); err != nil {
		return out, err
	}
	switch {
	case out.Status == "running":
	case status != "archived":
		out.Problem = "Archive the tenant first. Erasing also waits until its retention ends."
	case until == nil || until.After(time.Now()):
		out.Problem = "Its data is kept until its retention ends."
	default:
		out.Allowed = true
	}
	tables, err := ownedTables(ctx, m.DB)
	if err != nil {
		return out, err
	}
	counts, err := countOwned(ctx, m.DB, tables, id)
	if err != nil {
		return out, err
	}
	out.Activity = counts["audit"]
	for name, n := range counts {
		if !keptAtErasure[name] {
			out.Tables, out.Records = out.Tables+1, out.Records+n
		}
	}
	out.Key = counts["tenant_data_keys"] > 0
	if m.Telemetry != nil {
		out.Telemetry, _, _, _, _ = m.Telemetry.Describe(ctx, id)
	}
	return out, nil
}

func (m *Module) TenantErasure(w http.ResponseWriter, r *http.Request) {
	id, ok := m.staffData(w, r)
	if !ok {
		return
	}
	out, err := m.erasure(tenant.AsPlatform(r.Context()), id)
	if err != nil {
		platform.Error(w, 500, "Could not count the tenant's data")
		return
	}
	platform.JSON(w, 200, out)
}

// EraseInput confirms an erasure.
type EraseInput struct {
	// Confirm is the tenant's slug.
	Confirm string `json:"confirm"`
}

func (m *Module) EraseTenant(w http.ResponseWriter, r *http.Request) {
	id, ok := m.staffData(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	var in EraseInput
	if !platform.Decode(w, r, &in) {
		return
	}
	by := platform.CurrentUser(r)
	if !m.change(w, r, "Could not start erasing the tenant", func(ctx context.Context, tx pgx.Tx) error {
		var slug, status string
		var due, busy bool
		if err := tx.QueryRow(ctx, `SELECT slug,status,COALESCE(retain_until<=now(),false),EXISTS(SELECT 1 FROM tenant_erasures e WHERE e.tenant_id=t.id AND e.status<>'failed') FROM tenants t WHERE id=$1 AND id<>1 FOR UPDATE`, int64(id)).Scan(&slug, &status, &due, &busy); err != nil {
			return err
		}
		switch {
		case busy:
			return refusal{409, "This tenant is being erased, or was already"}
		case status != "archived":
			return refusal{409, "Archive the tenant first. Erasing also waits until its retention ends"}
		case !due:
			return refusal{409, "Its data is kept until its retention ends"}
		case in.Confirm != slug:
			return refusal{400, "Type the tenant's slug to confirm"}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_erasures(tenant_id,started_by) VALUES($1,$2) ON CONFLICT(tenant_id) DO UPDATE SET status='running',problem='',started_by=$2,started_at=now(),updated_at=now()`, int64(id), by.Username); err != nil {
			return err
		}
		e := platform.Entry(r, "tenancy.tenant.erase", slug, "started", nil)
		e.Outcome = "success: started"
		return entry(ctx, tx, tenant.Platform, e)
	}) {
		return
	}
	go m.runErasure(context.WithoutCancel(tenant.AsPlatform(r.Context())), id)
	out, err := m.erasure(tenant.AsPlatform(r.Context()), id)
	if err != nil {
		out = Erasure{Status: "running"}
	}
	platform.JSON(w, 202, out)
}

// ErasureReport is the signed report as a file.
type ErasureReport struct {
	// Report is the report as the text that was signed.
	Report    string    `json:"report"`
	Signature Signature `json:"signature"`
}

func (m *Module) TenantErasureReport(w http.ResponseWriter, r *http.Request) {
	id, ok := m.staffData(w, r)
	if !ok {
		return
	}
	var out ErasureReport
	var slug string
	out.Signature.Algorithm, out.Signature.Covers = "Ed25519", "report"
	if err := m.DB.QueryRow(tenant.AsPlatform(r.Context()), `SELECT e.report,e.signature,e.public_key,t.slug FROM tenant_erasures e JOIN tenants t ON t.id=e.tenant_id WHERE e.tenant_id=$1 AND e.status='done'`, int64(id)).
		Scan(&out.Report, &out.Signature.Signature, &out.Signature.PublicKey, &slug); err != nil {
		platform.Error(w, 404, "This tenant was not erased")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+slug+`-erased.json"`)
	platform.JSON(w, 200, out)
}

// runErasure erases a tenant, apart from the request that asked for it.
// Every step may run again, so one that was cut short is simply repeated.
func (m *Module) runErasure(ctx context.Context, id tenant.ID) {
	ctx, cancel := context.WithTimeout(ctx, exportBudget)
	defer cancel()
	// The sweep takes an erasure over once nobody works on it.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				_, _ = m.DB.Exec(ctx, `UPDATE tenant_erasures SET updated_at=now() WHERE tenant_id=$1 AND status='running'`, int64(id))
			}
		}
	}()
	err := m.erase(ctx, id)
	if err == nil {
		return
	}
	slog.ErrorContext(ctx, "Tenancy: a tenant was not erased", "tenant", int64(id), "error", err)
	ctx, end := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer end()
	if _, err = m.DB.Exec(ctx, `UPDATE tenant_erasures SET status='failed',problem='Not everything could be deleted. Core''s log says why. Erase it again to go on.',updated_at=now() WHERE tenant_id=$1 AND status='running'`, int64(id)); err != nil {
		slog.ErrorContext(ctx, "Tenancy: a failed erasure was not marked", "tenant", int64(id), "error", err)
	}
}

// resumeErasures goes on with erasures whose Core stopped.
func (m *Module) resumeErasures(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `UPDATE tenant_erasures SET updated_at=now() WHERE status='running' AND updated_at<now()-make_interval(secs=>$1) RETURNING tenant_id`, exportStale.Seconds())
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	for _, id := range ids {
		go m.runErasure(context.WithoutCancel(ctx), tenant.ID(id))
	}
	return err
}

func (m *Module) erase(ctx context.Context, id tenant.ID) error {
	rep := Erased{Format: "wemanageit.tenant-erased/1"}
	if err := m.DB.QueryRow(ctx, `SELECT t.id,t.slug,t.name,t.archived_at,t.retain_until,e.started_by
 FROM tenants t JOIN tenant_erasures e ON e.tenant_id=t.id WHERE t.id=$1 AND t.id<>1 AND t.status='archived' AND t.retain_until<=now() AND e.status='running'`, int64(id)).
		Scan(&rep.Tenant.ID, &rep.Tenant.Slug, &rep.Tenant.Name, &rep.Tenant.ArchivedAt, &rep.Tenant.KeptUntil, &rep.ErasedBy); err != nil {
		return err
	}
	// Its own servers' agents lose their identity before their rows go.
	if m.Enrolment != nil {
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM agents WHERE for_tenant=$1 AND NOT revoked`, int64(id))
		if err != nil {
			return err
		}
		own, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, a := range own {
			if err = m.Enrolment.Revoke(ctx, a); err != nil {
				return fmt.Errorf("revoking a server: %w", err)
			}
		}
	}
	// What it had, from an earlier attempt when that got as far.
	var before string
	if err := m.DB.QueryRow(ctx, `SELECT report FROM tenant_erasures WHERE tenant_id=$1`, int64(id)).Scan(&before); err != nil {
		return err
	}
	if before != "" {
		var had Erased
		if json.Unmarshal([]byte(before), &had) == nil {
			rep.Tables, rep.Records, rep.LogLines, rep.Activity, rep.KeyDestroyed = had.Tables, had.Records, had.LogLines, had.Activity, had.KeyDestroyed
		}
	}
	if err := m.eraseRows(ctx, id, &rep); err != nil {
		return err
	}
	remember := func() error {
		b, err := json.Marshal(rep)
		if err == nil {
			_, err = m.DB.Exec(ctx, `UPDATE tenant_erasures SET report=$2,updated_at=now() WHERE tenant_id=$1`, int64(id), string(b))
		}
		return err
	}
	telemetry := "Its logs and metrics are not kept by this Core, so they were not deleted here."
	if m.Telemetry != nil {
		if own, _, _, _, err := m.Telemetry.Describe(ctx, id); err != nil {
			return err
		} else if own {
			lines, err := m.Telemetry.Delete(ctx, id, TelemetryDelete{Logs: true, Metrics: true, Forget: true})
			rep.LogLines += lines
			if err != nil {
				return fmt.Errorf("logs and metrics: %w", err)
			}
			if err = remember(); err != nil {
				return err
			}
			telemetry = ""
		}
	}
	if m.BlankActivity != nil {
		n, err := m.BlankActivity(ctx, int64(id))
		if err != nil {
			return fmt.Errorf("activity: %w", err)
		}
		rep.Activity += n
	}
	// Counted again, from the catalog as it is now.
	tables, err := ownedTables(ctx, m.DB)
	if err != nil {
		return err
	}
	left, err := countOwned(ctx, m.DB, tables, id)
	if err != nil {
		return err
	}
	found := []string{}
	for name, n := range left {
		if !keptAtErasure[name] {
			rep.LeftAfter += n
			found = append(found, name)
		}
	}
	if rep.LeftAfter > 0 {
		sort.Strings(found)
		return fmt.Errorf("%d records are left in %s", rep.LeftAfter, strings.Join(found, ", "))
	}
	rep.CheckedAt = time.Now().UTC()
	rep.ErasedAt, rep.Version = rep.CheckedAt, version.Version
	rep.Remains = []string{
		"The tenant's slug and name, so that the slug is never given to another tenant.",
		"The platform's own Activity, for as long as the platform keeps it.",
		"Entries of the tenant's Activity without their words: time and action only, as links of the sealed chain.",
		"The accounts of its members, which are their own.",
		"Files its Flows kept: deleted within a day, once nothing names them.",
		"Its stopped containers and its volumes on the servers it ran on, until they are removed there.",
		"Backups of the platform made before, until they expire. Secrets in them cannot be opened without the destroyed key.",
	}
	if telemetry != "" {
		rep.Remains = append(rep.Remains, telemetry)
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	sig, err := m.sign(b, "report")
	if err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE tenant_erasures SET status='done',problem='',report=$2,signature=$3,public_key=$4,finished_at=now(),updated_at=now() WHERE tenant_id=$1`, int64(id), string(b), sig.Signature, sig.PublicKey); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE tenants SET erased_at=now(),owner_contact='',external_ref='',status_reason='',version=version+1,updated_at=now() WHERE id=$1`, int64(id)); err != nil {
		return err
	}
	if err = entry(ctx, tx, tenant.Platform, platform.AuditEntry{Actor: rep.ErasedBy, Action: "tenancy.tenant.erased", Resource: rep.Tenant.Slug, Outcome: "success",
		Details: map[string]any{"records": rep.Records, "tables": len(rep.Tables), "logLines": rep.LogLines, "activity": rep.Activity, "leftAfter": 0}}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// eraseRows deletes every row of a tenant in one transaction.
func (m *Module) eraseRows(ctx context.Context, id tenant.ID, rep *Erased) error {
	// Its people's roles go with it.
	defer perfcache.AccessChanged(ctx)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout=0`); err != nil {
		return err
	}
	tables, err := ownedTables(ctx, tx)
	if err != nil {
		return err
	}
	counts, err := countOwned(ctx, tx, tables, id)
	if err != nil {
		return err
	}
	// The servers it connected itself, which are rows of the platform.
	if _, err = tx.Exec(ctx, `DELETE FROM tenant_nodes WHERE tenant_id=$1 AND environment_id IN (SELECT id FROM agents WHERE for_tenant=$1)`, int64(id)); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM environments WHERE id IN (SELECT id FROM agents WHERE for_tenant=$1) AND endpoint LIKE 'agent://%'`, int64(id))
	if err != nil {
		return err
	}
	servers := tag.RowsAffected()
	if tag, err = tx.Exec(ctx, `DELETE FROM agent_keys WHERE for_tenant=$1`, int64(id)); err != nil {
		return err
	}
	servers += tag.RowsAffected()
	// A server dedicated to it goes back to the platform, as when staff do it.
	if _, err = tx.Exec(ctx, `UPDATE tenant_nodes SET mode='platform',tenant_id=NULL,changed_by='erasure',changed_at=now(),version=version+1 WHERE tenant_id=$1`, int64(id)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE flow_binary_blobs SET tenant_id=1 WHERE tenant_id=$1`, int64(id)); err != nil {
		return err
	}
	// Rows go once nothing refers to them: a table whose rows another one
	// still names waits for the next round.
	todo := []string{}
	for _, t := range tables {
		if n := counts[t.Name]; n > 0 && !keptAtErasure[t.Name] {
			todo = append(todo, t.Name)
			rep.Tables, rep.Records = append(rep.Tables, Copied{Name: t.Name, Records: n}), rep.Records+n
		}
	}
	if servers > 0 {
		rep.Tables, rep.Records = append(rep.Tables, Copied{Name: "own servers and their keys", Records: servers}), rep.Records+servers
	}
	rep.KeyDestroyed = rep.KeyDestroyed || counts["tenant_data_keys"] > 0
	for len(todo) > 0 {
		wait := []string{}
		var last error
		for _, name := range todo {
			err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
				_, err := sp.Exec(ctx, `DELETE FROM `+pgx.Identifier{name}.Sanitize()+` WHERE `+Column+`=$1`, int64(id))
				return err
			})
			// Since PostgreSQL 18 an ON DELETE RESTRICT reference answers
			// 23001 where the others, and older versions, answer 23503.
			var pg *pgconn.PgError
			if errors.As(err, &pg) && (pg.Code == "23503" || pg.Code == "23001") {
				wait, last = append(wait, name), err
				continue
			}
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		if len(wait) == len(todo) {
			return fmt.Errorf("records refer to each other: %w", last)
		}
		todo = wait
	}
	b, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE tenant_erasures SET report=$2,updated_at=now() WHERE tenant_id=$1`, int64(id), string(b)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
