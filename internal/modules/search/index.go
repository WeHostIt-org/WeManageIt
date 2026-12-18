package search

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Touch queues documents to be re-read: a type and an id, or a whole type
// with id "". Pass the caller's transaction so the queue entry commits (or
// rolls back) with the change; tx may be nil.
func (m *Module) Touch(ctx context.Context, tx pgx.Tx, typ, id string) {
	var err error
	if tx != nil {
		_, err = tx.Exec(ctx, `INSERT INTO search_outbox(type,id) VALUES($1,$2)`, typ, id)
	} else {
		_, err = m.DB.Exec(ctx, `INSERT INTO search_outbox(type,id) VALUES($1,$2)`, typ, id)
	}
	if err != nil {
		slog.ErrorContext(ctx, "Search: could not queue", "type", typ, "id", id, "error", err)
	}
	m.nudge()
}

// Sync re-reads a document now, inside the caller's transaction, for
// changes to who may see it (moving an item to another workspace or a
// restricted folder, deleting it): visibility never waits for the indexer.
func (m *Module) Sync(ctx context.Context, tx pgx.Tx, typ, id string) error {
	t := m.types.get(typ)
	if t == nil {
		return nil
	}
	docs, err := t.Load(ctx, []string{id})
	if err != nil {
		return err
	}
	m.annotate(ctx, docs)

	exec := func(sql string, args ...any) error {
		var err error
		if tx != nil {
			_, err = tx.Exec(ctx, sql, args...)
		} else {
			_, err = m.DB.Exec(ctx, sql, args...)
		}
		return err
	}
	if len(docs) == 0 {
		return exec(`DELETE FROM search_docs WHERE type=$1 AND id=$2`, typ, id)
	}
	for _, d := range docs {
		d = normalize(d)
		if err := exec(upsertSQL, m.docArgs(d)...); err != nil {
			return err
		}
	}
	return nil
}

// changed_at moves only when the content does (not on a rebuild), so it is
// when search last saw the item change.
const upsertSQL = `INSERT INTO search_docs(type,id,name,keywords,body,facets,acl_any,acl_all,min_role,grantable,refs,link,source,hash,generation,words,tenant_id,updated_at,changed_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,now(),now())
 ON CONFLICT(type,id) DO UPDATE SET name=$3,keywords=$4,body=$5,facets=$6,acl_any=$7,acl_all=$8,min_role=$9,grantable=$10,refs=$11,link=$12,source=$13,hash=$14,generation=$15,words=$16,tenant_id=$17,updated_at=now(),
 changed_at=CASE WHEN search_docs.hash<>$14 THEN now() ELSE search_docs.changed_at END
 WHERE search_docs.hash<>$14 OR search_docs.generation<>$15`

func (m *Module) docArgs(d Doc) []any {
	facets, _ := json.Marshal(d.Facets)
	// words is lower case and starts with a space, so " web" finds a word
	// that starts with web, through the trigram index.
	words := " " + strings.ToLower(d.Name+" "+strings.Join(d.Keywords, " ")+" "+d.Body)
	return []any{d.Type, d.ID, d.Name, d.Keywords, d.Body, facets, d.ACLAny, d.ACLAll, d.MinRole, d.Grantable, d.Refs, d.Link, d.Source, d.hash(), m.generation(), words, d.Tenant}
}

func (m *Module) generation() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gen
}

// write upserts documents in batches and, for a full load of a type,
// deletes the type's documents that are gone. since is when the load
// started (database time); zero deletes regardless.
func (m *Module) write(ctx context.Context, typ string, docs []Doc, full bool, ids []string, since time.Time) error {
	batch := &pgx.Batch{}
	seen := make([]string, 0, len(docs))
	for _, d := range docs {
		d = normalize(d)
		d.Type = typ
		seen = append(seen, d.ID)
		batch.Queue(upsertSQL, m.docArgs(d)...)
		if batch.Len() >= 500 {
			if err := m.DB.SendBatch(ctx, batch).Close(); err != nil {
				return err
			}
			batch = &pgx.Batch{}
		}
	}
	if batch.Len() > 0 {
		if err := m.DB.SendBatch(ctx, batch).Close(); err != nil {
			return err
		}
	}
	switch {
	case full:
		// Only rows older than the load: a document another writer (Sync,
		// in a request's transaction) added after the load read its type
		// is not gone.
		if !since.IsZero() {
			_, err := m.DB.Exec(ctx, `DELETE FROM search_docs WHERE type=$1 AND NOT id=ANY($2) AND updated_at<$3`, typ, seen, since)
			return err
		}
		_, err := m.DB.Exec(ctx, `DELETE FROM search_docs WHERE type=$1 AND NOT id=ANY($2)`, typ, seen)
		return err
	case len(ids) > 0:
		// Ids asked for and not loaded are gone.
		var gone []string
		for _, id := range ids {
			found := false
			for _, s := range seen {
				if s == id {
					found = true
					break
				}
			}
			if !found {
				gone = append(gone, id)
			}
		}
		if len(gone) > 0 {
			_, err := m.DB.Exec(ctx, `DELETE FROM search_docs WHERE type=$1 AND id=ANY($2)`, typ, gone)
			return err
		}
	}
	return nil
}

// refresh loads a type (all of it when ids is nil) and writes it.
func (m *Module) refresh(ctx context.Context, t *Type, ids []string) error {
	if t.Load == nil {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var since time.Time
	if ids == nil {
		_ = m.DB.QueryRow(c, `SELECT clock_timestamp()`).Scan(&since)
	}
	docs, err := t.Load(c, ids)
	if err != nil {
		return err
	}
	m.annotate(c, docs)
	return m.write(c, t.Name, docs, ids == nil, ids, since)
}

// drain applies the queued changes, a batch at a time.
func (m *Module) drain(ctx context.Context) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `DELETE FROM search_outbox WHERE seq IN (SELECT seq FROM search_outbox ORDER BY seq LIMIT 500 FOR UPDATE SKIP LOCKED) RETURNING type,id`)
	if err != nil {
		return err
	}
	byType := map[string][]string{}
	whole := map[string]bool{}
	for rows.Next() {
		var typ, id string
		if rows.Scan(&typ, &id) == nil {
			if id == "" {
				whole[typ] = true
			} else {
				byType[typ] = append(byType[typ], id)
			}
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	m.indexing.Lock()
	defer m.indexing.Unlock()
	var first error
	if whole["*rebuild"] {
		delete(whole, "*rebuild")
		if err := m.rebuildLocked(ctx); err != nil {
			first = err
		}
	}
	for typ := range whole {
		if t := m.types.get(typ); t != nil {
			if err := m.refresh(ctx, t, nil); err != nil && first == nil {
				first = fmt.Errorf("%s: %w", typ, err)
			}
		}
		delete(byType, typ)
	}
	for typ, ids := range byType {
		if t := m.types.get(typ); t != nil {
			if err := m.refresh(ctx, t, ids); err != nil && first == nil {
				first = fmt.Errorf("%s: %w", typ, err)
			}
		}
	}
	return first
}

// Rebuild reloads every type under a new generation; search keeps
// answering from the current rows meanwhile.
func (m *Module) Rebuild(ctx context.Context) error {
	m.indexing.Lock()
	defer m.indexing.Unlock()
	return m.rebuildLocked(ctx)
}

// rebuildLocked is Rebuild for a caller that holds m.indexing.
func (m *Module) rebuildLocked(ctx context.Context) error {
	var gen int
	if err := m.DB.QueryRow(ctx, `UPDATE search_state SET generation=generation+1,rebuilding=true,rebuild_started=now(),last_error='',type_errors='{}' RETURNING generation`).Scan(&gen); err != nil {
		return err
	}
	m.mu.Lock()
	m.gen = gen
	m.mu.Unlock()
	failed := m.refreshAll(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.reindexBlind(ctx, true)
	msg, errs := failed.summary()
	_, err := m.DB.Exec(ctx, `UPDATE search_state SET rebuilding=false,rebuild_done=now(),last_reconcile=now(),last_error=$1,type_errors=$2`, msg, errs)
	return err
}

// typeErrors are the types a full load could not read, by name.
type typeErrors map[string]string

func (f typeErrors) summary() (string, []byte) {
	names := make([]string, 0, len(f))
	for name := range f {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = name + ": " + f[name]
	}
	b, _ := json.Marshal(f)
	return strings.Join(parts, "; "), b
}

// refreshAll reloads every type; a type that fails is recorded and the
// others still load, so one broken type leaves the index degraded, not
// stale.
func (m *Module) refreshAll(ctx context.Context) typeErrors {
	failed := typeErrors{}
	for _, t := range m.types.all() {
		if err := m.refresh(ctx, t, nil); err != nil {
			failed[t.Name] = err.Error()
		}
	}
	return failed
}

// Probe loads every query-backed type, all of it and then by ids, and
// returns the types that failed: a query that does not take the id filter
// as $1, say, or whose table is missing.
func (m *Module) Probe(ctx context.Context, ids []string) map[string]error {
	out := map[string]error{}
	for name, table := range m.sqlTables {
		t := m.types.get(name)
		if t == nil {
			continue
		}
		if table != "" && !hasTable(ctx, m.DB, table) {
			out[name] = fmt.Errorf("table %s is missing", table)
			continue
		}
		for _, filter := range [][]string{nil, ids} {
			if _, err := t.Load(ctx, filter); err != nil {
				out[name] = err
				break
			}
		}
	}
	return out
}

// reconcile reloads every type, which repairs anything a missed Touch left
// behind (and covers changes made outside the API).
func (m *Module) reconcile(ctx context.Context) {
	m.syncPlugins(ctx)
	for _, ix := range m.indexStates(ctx) {
		if !ix.Ready {
			m.foreignIndexes(ctx)
			break
		}
	}
	m.indexing.Lock()
	failed := m.refreshAll(ctx)
	m.indexing.Unlock()
	msg, errs := failed.summary()
	_, _ = m.DB.Exec(ctx, `UPDATE search_state SET last_reconcile=now(),last_error=$1,type_errors=$2`, msg, errs)
	_, _ = m.DB.Exec(ctx, `DELETE FROM search_recent r WHERE NOT EXISTS(SELECT 1 FROM search_docs d WHERE d.type=r.type AND d.id=r.id)`)
}

func (m *Module) nudge() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Run keeps the index current on the active Core: it rebuilds when the
// index is new or was restored, applies queued changes as they come, and
// reconciles every ten minutes.
func (m *Module) Run(ctx context.Context) {
	m.trigramIndexes(ctx)
	m.syncPlugins(ctx)
	m.foreignIndexes(ctx)
	m.indexing.Lock()
	var rebuilding bool
	var gen int
	_ = m.DB.QueryRow(ctx, `SELECT rebuilding,generation FROM search_state`).Scan(&rebuilding, &gen)
	m.mu.Lock()
	m.gen = gen
	m.mu.Unlock()
	if rebuilding || gen == 0 {
		if err := m.rebuildLocked(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Search: rebuilding the index failed", "error", err)
		}
	}
	m.indexing.Unlock()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	reconcile := time.NewTicker(10 * time.Minute)
	defer reconcile.Stop()
	live := time.NewTicker(time.Minute)
	defer live.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-tick.C:
		case <-live.C:
			// Types read from live sources (containers) refresh on their own.
			m.indexing.Lock()
			for _, t := range m.types.all() {
				if t.Paths == nil && t.Load != nil && m.liveTypes[t.Name] {
					_ = m.refresh(ctx, t, nil)
				}
			}
			m.reindexBlind(ctx, false)
			m.indexing.Unlock()
			continue
		case <-reconcile.C:
			m.reconcile(ctx)
			continue
		}
		for i := 0; i < 20; i++ {
			var pending bool
			if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM search_outbox)`).Scan(&pending) != nil || !pending {
				break
			}
			if err := m.drain(ctx); err != nil {
				if ctx.Err() == nil {
					slog.ErrorContext(ctx, "Search: indexing failed", "error", err)
				}
				break
			}
			// The batch is committed: searches kept before it may miss it.
			perfcache.Changed(ctx, tenant.Platform, perfcache.SearchArea)
		}
	}
}

// Watch queues the types an API write may have changed, by path, once the
// write has succeeded.
func (m *Module) Watch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || !strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/api/search") {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status >= 400 {
			return
		}
		// The queue is the platform's: a write inside a tenant queues the
		// type as the platform does, and the indexer reads each document's
		// tenant from its row (Doc.Tenant), never from this request.
		ctx := tenant.AsPlatform(context.WithoutCancel(r.Context()))
		// Installing, updating or removing a plugin changes its search types.
		if strings.HasPrefix(r.URL.Path, "/api/plugins") {
			m.syncPlugins(ctx)
		}
		for _, typ := range m.typesFor(r.URL.Path) {
			// Queued after the response, so the change is committed.
			m.Touch(ctx, nil, typ, "")
		}
	})
}

func (m *Module) typesFor(path string) []string {
	var out []string
	for _, t := range m.types.all() {
		for _, p := range t.Paths {
			if strings.HasPrefix(path, p) {
				out = append(out, t.Name)
				break
			}
		}
	}
	return out
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = 200
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
