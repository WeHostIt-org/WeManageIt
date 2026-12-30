package tenancy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Mode is how a tenant-owned table's row-level security applies.
type Mode string

const (
	// Off: the table has tenant_id but no policies; row-level security is
	// disabled.
	Off Mode = "off"
	// Audit: policies are in place and row-level security is enabled but
	// not forced. The table's owner (Core's own database role) is never
	// filtered, and neither is a session that has no tenant set, so
	// nothing changes for Core or for other tools reading the database. A
	// session that sets a tenant and is not the owner, such as the
	// application role in the isolation tests, sees only that tenant's
	// rows. TN1 puts every table in this mode.
	Audit Mode = "audit"
	// Enforce: the policy has no exception for a session without a tenant,
	// so the application role sees and writes nothing until a tenant is
	// set (deny by default), and only that tenant's rows once it is.
	// Row-level security is enabled but not forced: the owner (Core's own
	// role, which runs migrations, maintenance, database snapshots and the
	// platform's work) is not filtered, as the plan's maintenance role is
	// not. Work inside a tenant is confined to the application role
	// (tenant.Confine), which is (docs/TENANCY.md, "Confined work").
	Enforce Mode = "enforce"
)

// Column is the tenant column every tenant-owned table gets.
const Column = "tenant_id"

// columnDefault is the tenant column's default: the session's tenant, or
// the platform when none is set. A row written without naming its tenant
// belongs to the tenant of the work that wrote it, so confined work never
// has to name it (and cannot name another: the policies refuse that). For
// Core's own role, the platform's work, connections with no setting and
// every installation with one tenant it is 1, as the constant it replaces.
const columnDefault = `COALESCE(NULLIF(current_setting('` + tenant.Setting + `',true),'')::bigint,1)`

// defaultMark is in the catalog's text of columnDefault.
const defaultMark = `current_setting('` + tenant.Setting + `'`

// current is the session's tenant, NULL when none is set; unset is true
// when the session has no tenant. Both are sub-selects so PostgreSQL
// reads the setting once per query, not once per row (docs/TENANCY.md,
// "Performance").
const (
	current = `(SELECT NULLIF(current_setting('` + tenant.Setting + `',true),'')::bigint)`
	unset   = `(SELECT COALESCE(current_setting('` + tenant.Setting + `',true),'')='')`
)

// policyNames are the policies a table has in a mode.
func policyNames(class Class, mode Mode) []string {
	switch mode {
	case Audit, Enforce:
		names := []string{"tenant_" + string(mode)}
		if class == Shared {
			names = append(names, "tenant_shared_"+string(mode))
		}
		sort.Strings(names)
		return names
	}
	return nil
}

// policySQL creates one policy.
func policySQL(table, name string) string {
	t := pgx.Identifier{table}.Sanitize()
	own := Column + `=` + current
	switch name {
	case "tenant_audit":
		return `CREATE POLICY tenant_audit ON ` + t + ` USING (` + unset + ` OR ` + own + `) WITH CHECK (` + unset + ` OR ` + own + `)`
	case "tenant_enforce":
		return `CREATE POLICY tenant_enforce ON ` + t + ` USING (` + own + `) WITH CHECK (` + own + `)`
	case "tenant_shared_audit":
		return `CREATE POLICY tenant_shared_audit ON ` + t + ` FOR SELECT USING (` + unset + ` OR ` + own + ` OR ` + Column + `=` + tenant.Platform.String() + `)`
	case "tenant_shared_enforce":
		return `CREATE POLICY tenant_shared_enforce ON ` + t + ` FOR SELECT USING (` + own + ` OR ` + Column + `=` + tenant.Platform.String() + `)`
	}
	return ""
}

// tableState is what the catalog says about a table.
type tableState struct {
	exists      bool
	columnType  string // "" when the table has no tenant_id
	columnDef   string // the column's default as the catalog prints it
	rls, forced bool
	policies    []string
}

// querier is a pool, connection or transaction.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// states reads the catalog for the tables of Core's schema, or only for
// names when it is not empty.
func states(ctx context.Context, q querier, names []string) (map[string]tableState, error) {
	rows, err := q.Query(ctx, `SELECT c.relname::text,c.relrowsecurity,c.relforcerowsecurity,
 COALESCE((SELECT format_type(a.atttypid,a.atttypmod) FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='`+Column+`' AND a.attnum>0 AND NOT a.attisdropped),''),
 COALESCE((SELECT array_agg(p.polname::text ORDER BY p.polname) FROM pg_policy p WHERE p.polrelid=c.oid AND p.polname LIKE 'tenant\_%'),'{}'),
 COALESCE((SELECT pg_get_expr(d.adbin,d.adrelid) FROM pg_attribute a JOIN pg_attrdef d ON d.adrelid=a.attrelid AND d.adnum=a.attnum
  WHERE a.attrelid=c.oid AND a.attname='`+Column+`' AND a.attnum>0 AND NOT a.attisdropped),'')
 FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind IN ('r','p') AND (COALESCE(cardinality($1::text[]),0)=0 OR c.relname=ANY($1))`, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]tableState{}
	for rows.Next() {
		var name string
		s := tableState{exists: true}
		if err := rows.Scan(&name, &s.rls, &s.forced, &s.columnType, &s.policies, &s.columnDef); err != nil {
			return nil, err
		}
		out[name] = s
	}
	return out, rows.Err()
}

// ErrColumnTaken is returned for a table whose tenant_id column is not
// the tenant column (aci_connections keeps the Azure tenant there).
var ErrColumnTaken = errors.New("the table already has a tenant_id column of another type")

// plan returns the statements that bring a table to a mode.
func plan(table string, class Class, mode Mode, s tableState) ([]string, error) {
	if !s.exists {
		return nil, nil
	}
	t := pgx.Identifier{table}.Sanitize()
	var out []string
	switch s.columnType {
	case "":
		// A constant default is stored in the catalog: existing rows read
		// it without the table being rewritten or backfilled, so this is
		// instant whatever the table's size (PostgreSQL 11 and later).
		out = append(out, `ALTER TABLE `+t+` ADD COLUMN `+Column+` bigint NOT NULL DEFAULT `+tenant.Platform.String())
	case "bigint":
	default:
		return nil, ErrColumnTaken
	}
	// The constant default comes first, so existing rows read 1 from the
	// catalog; the session's tenant is the default for rows written from
	// then on. Neither rewrites the table.
	if !strings.Contains(s.columnDef, defaultMark) {
		out = append(out, `ALTER TABLE `+t+` ALTER COLUMN `+Column+` SET DEFAULT `+columnDefault)
	}
	want := policyNames(class, mode)
	for _, p := range s.policies {
		if !slices.Contains(want, p) {
			out = append(out, `DROP POLICY `+pgx.Identifier{p}.Sanitize()+` ON `+t)
		}
	}
	for _, p := range want {
		if !slices.Contains(s.policies, p) {
			out = append(out, policySQL(table, p))
		}
	}
	// No mode forces row-level security on the owner (see Enforce).
	enable, force := mode != Off, false
	if enable != s.rls {
		out = append(out, `ALTER TABLE `+t+map[bool]string{true: ` ENABLE`, false: ` DISABLE`}[enable]+` ROW LEVEL SECURITY`)
	}
	if force != s.forced {
		out = append(out, `ALTER TABLE `+t+map[bool]string{true: ` FORCE`, false: ` NO FORCE`}[force]+` ROW LEVEL SECURITY`)
	}
	return out, nil
}

// Own makes a table tenant-owned: it adds tenant_id (owned by the
// platform tenant) and the audit-mode policies, unless the table already
// has them. It is the one step a module needs when its own code reads or
// writes tenant_id (jobs and schedules do): call it from the module's
// migration on every start, in the migration's transaction. Every other
// table is adopted from the Registry when Core starts (Adopt); add new
// tables there.
func Own(ctx context.Context, q querier, table string) error {
	st, err := states(ctx, q, []string{table})
	if err != nil {
		return err
	}
	s, ok := st[table]
	if !ok {
		return fmt.Errorf("tenancy: table %s does not exist", table)
	}
	if s.columnType == "bigint" && len(s.policies) > 0 {
		return nil
	}
	mode := Audit
	if len(s.policies) > 0 || s.rls {
		// Policies of another mode stay as Adopt last set them.
		return ownColumn(ctx, q, table, s)
	}
	class := Tenant
	if e, ok := Registry[table]; ok && e.Class == Shared {
		class = Shared
	}
	stmts, err := plan(table, class, mode, s)
	if err != nil {
		return err
	}
	for _, sql := range stmts {
		if _, err := q.Exec(ctx, sql); err != nil {
			return fmt.Errorf("tenancy: %s: %w", table, err)
		}
	}
	return nil
}

func ownColumn(ctx context.Context, q querier, table string, s tableState) error {
	switch s.columnType {
	case "bigint":
		return nil
	case "":
		t := pgx.Identifier{table}.Sanitize()
		if _, err := q.Exec(ctx, `ALTER TABLE `+t+` ADD COLUMN `+Column+` bigint NOT NULL DEFAULT `+tenant.Platform.String()); err != nil {
			return err
		}
		_, err := q.Exec(ctx, `ALTER TABLE `+t+` ALTER COLUMN `+Column+` SET DEFAULT `+columnDefault)
		return err
	}
	return ErrColumnTaken
}

// Report says what Adopt found and did.
type Report struct {
	// Adopted is how many tables have tenant_id and their policies.
	Adopted int
	// Changed are the tables Adopt changed this time.
	Changed []string
	// Skipped are tables Adopt could not change, with the reason; they
	// are tried again on the next start.
	Skipped map[string]string
	// AppRole is the application role, and AppRoleReady whether it exists
	// with its privileges; AppRoleProblem says why not.
	AppRole        string
	AppRoleReady   bool
	AppRoleProblem string
	// ScopedRole is the role scoped work runs as, "" when it is not ready.
	ScopedRole string
	// Indexed are the tenant indexes (TenantIndexes) built this time.
	Indexed []string
	// Took is how long Adopt ran.
	Took time.Duration
}

// chunk is how many tables one transaction changes.
const chunk = 50

// Adopt brings every table of the Registry to its classification: it
// creates the tenancy tables, adds tenant_id and the policies of each
// table's mode (tenancy_tables.mode, audit unless changed), and prepares
// the application role. Run it after every module has created its tables.
//
// A Core that finds nothing to change only reads the catalog. Changes are
// made a few dozen tables per transaction, each waiting at most a few
// seconds for a table's lock: a table busy with another Core's work is
// skipped, logged, and adopted on the next start.
func Adopt(ctx context.Context, db *pgxpool.Pool) (r Report, err error) {
	defer perfcache.AccessChanged(ctx)
	r = Report{Skipped: map[string]string{}}
	start := time.Now()
	defer func() { r.Took = time.Since(start) }()
	tx, err := db.Begin(ctx)
	if err != nil {
		return r, err
	}
	if err = migrate(ctx, tx); err != nil {
		tx.Rollback(ctx)
		return r, err
	}
	if err = tx.Commit(ctx); err != nil {
		return r, err
	}
	modes, err := tableModes(ctx, db)
	if err != nil {
		return r, err
	}
	st, err := states(ctx, db, nil)
	if err != nil {
		return r, err
	}
	var todo, adopted []string
	for _, name := range Adopted() {
		s, ok := st[name]
		if !ok {
			continue
		}
		stmts, err := plan(name, Registry[name].Class, modeOf(modes, name), s)
		if err != nil {
			r.Skipped[name] = err.Error()
			continue
		}
		if len(stmts) > 0 {
			todo = append(todo, name)
		}
		if _, recorded := modes[name]; !recorded || len(stmts) > 0 {
			adopted = append(adopted, name)
		}
	}
	for i := 0; i < len(todo); i += chunk {
		part := todo[i:min(i+chunk, len(todo))]
		if err := apply(ctx, db, part, modes); err != nil {
			// One busy table should not hold back the rest: try each alone.
			for _, name := range part {
				if err := apply(ctx, db, []string{name}, modes); err != nil {
					r.Skipped[name] = err.Error()
					continue
				}
				r.Changed = append(r.Changed, name)
			}
			continue
		}
		r.Changed = append(r.Changed, part...)
	}
	if len(adopted) > 0 {
		names, classes := []string{}, []string{}
		for _, n := range adopted {
			if _, skipped := r.Skipped[n]; !skipped {
				names, classes = append(names, n), append(classes, string(Registry[n].Class))
			}
		}
		if _, err := db.Exec(ctx, `INSERT INTO tenancy_tables(name,class) SELECT * FROM unnest($1::text[],$2::text[]) ON CONFLICT DO NOTHING`, names, classes); err != nil {
			return r, err
		}
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM tenancy_tables`).Scan(&r.Adopted); err != nil {
		return r, err
	}
	for name, why := range r.Skipped {
		slog.WarnContext(ctx, "Tenancy: a table was not adopted; Core tries again on its next start", "table", name, "reason", why)
	}
	r.AppRole = AppRoleName()
	r.AppRoleReady, r.AppRoleProblem = ensureAppRole(ctx, db, r.AppRole)
	if ok, why := ensureScopedRole(ctx, db, ScopedRoleName()); ok {
		r.ScopedRole = ScopedRoleName()
	} else if r.AppRoleReady {
		// The two go together: tenants use what the scoped role filters.
		r.AppRoleReady, r.AppRoleProblem = false, "The role "+ScopedRoleName()+" is not ready: "+why
	}
	if _, err := db.Exec(ctx, `UPDATE tenancy_settings SET app_role=$1,app_role_ready=$2,app_role_problem=$3 WHERE app_role IS DISTINCT FROM $1 OR app_role_ready IS DISTINCT FROM $2 OR app_role_problem IS DISTINCT FROM $3`,
		r.AppRole, r.AppRoleReady, r.AppRoleProblem); err != nil {
		return r, err
	}
	r.Indexed = ensureIndexes(ctx, db)
	return r, nil
}

func modeOf(modes map[string]Mode, name string) Mode {
	if m, ok := modes[name]; ok {
		return m
	}
	return Audit
}

func tableModes(ctx context.Context, q querier) (map[string]Mode, error) {
	rows, err := q.Query(ctx, `SELECT name,mode FROM tenancy_tables`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Mode{}
	for rows.Next() {
		var name, mode string
		if err := rows.Scan(&name, &mode); err != nil {
			return nil, err
		}
		out[name] = Mode(mode)
	}
	return out, rows.Err()
}

// apply changes tables in one transaction, planned again under the lock
// so two Cores starting together do not race.
func apply(ctx context.Context, db *pgxpool.Pool, names []string, modes map[string]Mode) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.tenancy.adopt'))`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='3s'`); err != nil {
		return err
	}
	st, err := states(ctx, tx, names)
	if err != nil {
		return err
	}
	var all []string
	for _, name := range names {
		stmts, err := plan(name, Registry[name].Class, modeOf(modes, name), st[name])
		if err != nil {
			return err
		}
		all = append(all, stmts...)
	}
	if len(all) == 0 {
		return nil
	}
	// One round trip for the whole chunk (simple protocol).
	if err := tx.Conn().PgConn().Exec(ctx, strings.Join(all, ";\n")).Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetMode changes a table's row-level security mode and applies it. It is
// the per-table switch from audit to enforcement; TN1 has no API for it.
func SetMode(ctx context.Context, db *pgxpool.Pool, table string, mode Mode) error {
	defer perfcache.AccessChanged(ctx)
	e, ok := Registry[table]
	if !ok || !e.Adopt {
		return fmt.Errorf("tenancy: %s is not an adopted table", table)
	}
	if mode != Off && mode != Audit && mode != Enforce {
		return fmt.Errorf("tenancy: unknown mode %q", mode)
	}
	tag, err := db.Exec(ctx, `UPDATE tenancy_tables SET mode=$2 WHERE name=$1`, table, string(mode))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("tenancy: %s has not been adopted yet", table)
	}
	return apply(ctx, db, []string{table}, map[string]Mode{table: mode})
}
