package search

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5"
)

// foreignIndex is an index search adds to another module's table. They
// change no row (the audit chain's digests included), and are built
// CONCURRENTLY by the active Core after start, so large tables keep taking
// writes; until one is ready, that search scans.
type foreignIndex struct {
	name, table, using string
	trigram            bool
}

func (m *Module) foreignIndexList() []foreignIndex {
	list := []foreignIndex{
		{"audit_search_text", "audit", "gin((" + auditTSV + "))", false},
		{"audit_created_brin", "audit", "brin(created_at)", false},
		{"alerts_search_text", "alerts", "gin((" + alertTSV + "))", false},
	}
	if m.trgm != "" {
		// Ends in _wmi_trgm: snapshots skip it, as it names the extension's
		// schema (see internal/backup).
		list = append(list, foreignIndex{"service_logs_message_wmi_trgm", "service_logs", "gin(message " + pgx.Identifier{m.trgm, "gin_trgm_ops"}.Sanitize() + ")", true})
	}
	return list
}

func (m *Module) foreignIndexes(ctx context.Context) {
	// Builds hold the schema's migration lock, so a Core starting meanwhile
	// waits for them instead of altering these tables mid-build (which
	// deadlocks). When a migration holds it, try again at the next
	// reconcile.
	conn, err := m.DB.Acquire(ctx)
	if err != nil {
		return
	}
	defer conn.Release()
	var locked bool
	if conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext(current_schema() || ':wmi.migrations'))`).Scan(&locked) != nil || !locked {
		return
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext(current_schema() || ':wmi.migrations'))`)
	for _, ix := range m.foreignIndexList() {
		if !hasTable(ctx, m.DB, ix.table) {
			continue
		}
		// An interrupted concurrent build leaves an invalid index behind.
		var invalid bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid WHERE c.relname=$1 AND c.relnamespace=current_schema()::regnamespace AND NOT i.indisvalid)`, ix.name).Scan(&invalid)
		if invalid {
			_, _ = m.DB.Exec(ctx, `DROP INDEX CONCURRENTLY IF EXISTS `+pgx.Identifier{ix.name}.Sanitize())
		}
		if _, err := m.DB.Exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS `+pgx.Identifier{ix.name}.Sanitize()+` ON `+pgx.Identifier{ix.table}.Sanitize()+` USING `+ix.using); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Search: creating index failed", "index", ix.name, "error", err)
		}
	}
}

func (m *Module) indexStates(ctx context.Context) []IndexState {
	out := []IndexState{}
	for _, ix := range m.foreignIndexList() {
		var ready bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid WHERE c.relname=$1 AND c.relnamespace=current_schema()::regnamespace AND i.indisvalid)`, ix.name).Scan(&ready)
		out = append(out, IndexState{Name: ix.name, Table: ix.table, Ready: ready})
	}
	return out
}
