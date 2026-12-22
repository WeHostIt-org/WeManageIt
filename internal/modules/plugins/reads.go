package plugins

import (
	"context"
	"time"
	"unicode/utf8"

	"wemanageit/internal/pluginkit"
)

// What a connection's reads last did, apart from its explicit test: a
// plugin whose pages show live data is not "not tested". Each read handler
// keeps when it last succeeded and last failed for the connection's
// current settings (its revision), so the page can say which parts of the
// service work. Tests are not counted: they have their own result.
const readsSchema = `CREATE TABLE IF NOT EXISTS plugin_reads(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL DEFAULT '',handler text NOT NULL,
 revision integer NOT NULL,ok_at timestamptz,failed_at timestamptz,error text NOT NULL DEFAULT '',PRIMARY KEY(plugin,connection,handler));`

// readsEvery is how often a read with the same outcome is written.
const readsEvery = 15 * time.Second

// HandlerRead is what one read handler last did with a connection's
// current settings.
type HandlerRead struct {
	Handler  string     `json:"handler"`
	OKAt     *time.Time `json:"okAt"`
	FailedAt *time.Time `json:"failedAt"`
	// Error is the last failure's, kept until the next one.
	Error string `json:"error"`
}

// revision is the revision of the settings a run uses, read before the
// settings themselves, so an outcome is never kept for newer ones.
func (m *Module) revision(ctx context.Context, plugin, conn string) int {
	var n int
	q, args := `SELECT revision FROM plugins WHERE id=$1`, []any{plugin}
	if conn != "" {
		q, args = `SELECT revision FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, []any{plugin, conn}
	}
	if m.DB.QueryRow(ctx, q, args...).Scan(&n) != nil {
		return 0
	}
	return n
}

// recordRead keeps a read handler's outcome. problem is "" when it
// succeeded.
func (m *Module) recordRead(ctx context.Context, plugin, conn, handler string, revision int, problem string) {
	if revision == 0 {
		return
	}
	if len(problem) > 300 {
		problem = problem[:300]
		for !utf8.ValidString(problem) {
			problem = problem[:len(problem)-1]
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	// Nothing is written while the outcome stays the same for a moment, so
	// a page that reads often does not write often.
	_, _ = m.DB.Exec(ctx, `INSERT INTO plugin_reads AS r(plugin,connection,handler,revision,ok_at,failed_at,error)
 VALUES($1,$2,$3,$4,CASE WHEN $5='' THEN now() END,CASE WHEN $5<>'' THEN now() END,$5)
 ON CONFLICT(plugin,connection,handler) DO UPDATE SET revision=EXCLUDED.revision,
  ok_at=CASE WHEN r.revision=EXCLUDED.revision THEN COALESCE(EXCLUDED.ok_at,r.ok_at) ELSE EXCLUDED.ok_at END,
  failed_at=CASE WHEN r.revision=EXCLUDED.revision THEN COALESCE(EXCLUDED.failed_at,r.failed_at) ELSE EXCLUDED.failed_at END,
  error=CASE WHEN EXCLUDED.error<>'' OR r.revision<>EXCLUDED.revision THEN EXCLUDED.error ELSE r.error END
 WHERE r.revision<EXCLUDED.revision OR r.revision=EXCLUDED.revision AND (
  ($5='' AND (r.ok_at IS NULL OR r.failed_at>r.ok_at OR r.ok_at<now()-make_interval(secs=>$6)))
  OR ($5<>'' AND (r.failed_at IS NULL OR r.ok_at>r.failed_at OR r.error<>$5 OR r.failed_at<now()-make_interval(secs=>$6))))`,
		plugin, conn, handler, revision, problem, readsEvery.Seconds())
}

type readKey struct {
	conn     string
	revision int
}

// reads lists a plugin's kept outcomes by connection and revision, with
// only the handlers its manifest still has.
func (m *Module) reads(ctx context.Context, p *Installed) map[readKey][]HandlerRead {
	out := map[readKey][]HandlerRead{}
	rows, err := m.DB.Query(ctx, `SELECT connection,revision,handler,ok_at,failed_at,error FROM plugin_reads WHERE plugin=$1 ORDER BY handler`, p.ID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k readKey
		var r HandlerRead
		if rows.Scan(&k.conn, &k.revision, &r.Handler, &r.OKAt, &r.FailedAt, &r.Error) != nil {
			continue
		}
		if h, ok := p.Manifest.Handlers[r.Handler]; ok && h.Mode == "read" {
			out[k] = append(out[k], r)
		}
	}
	return out
}

// lastRead is the newest success among reads.
func lastRead(reads []HandlerRead) *time.Time {
	var at *time.Time
	for _, r := range reads {
		if r.OKAt != nil && (at == nil || r.OKAt.After(*at)) {
			at = r.OKAt
		}
	}
	return at
}

// withReads fills in a plugin's reads for its only connection.
func (m *Module) withReads(ctx context.Context, p *Installed) {
	p.Reads = m.reads(ctx, p)[readKey{"", p.Revision}]
	if p.Reads == nil {
		p.Reads = []HandlerRead{}
	}
	p.LastReadAt = lastRead(p.Reads)
}

// withConnectionReads fills in the reads of a plugin's named connections.
func (m *Module) withConnectionReads(ctx context.Context, p *Installed, list []NamedConnection) {
	all := m.reads(ctx, p)
	for i := range list {
		c := &list[i]
		c.Reads = all[readKey{c.ID, c.Revision}]
		if c.Reads == nil {
			c.Reads = []HandlerRead{}
		}
		c.LastReadAt = lastRead(c.Reads)
	}
}

// counts says whether a run's outcome is kept: a read of the service with
// the connection's own settings.
func (inv invocation) counts(h pluginkit.Handler) bool {
	return h.Mode == "read" && !inv.Uncounted && !inv.Install && inv.Hook == nil
}
