package docs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Cache at the Edge and Protect (WMI-1769, docs/DOCS-WORKSPACE.md#route-through):
// the connection that routes a site's own host name may also hold its
// pages and files in the provider's shared cache, and check for bots and
// limit requests in front of it. Browsers still ask each time; only the
// provider keeps copies, for at most edgeLife, and the background work
// clears them once anything readers see changes.

// RouteOptions are what the provider does in front of a site.
type RouteOptions struct{ Cache, Protect bool }

// String is what route_made_options holds, as wantOptions writes it.
func (o RouteOptions) String() string {
	s := ""
	if o.Cache {
		s += "cache "
	}
	if o.Protect {
		s += "protect "
	}
	return s
}

const wantOptions = `(CASE WHEN s.route_cache THEN 'cache ' ELSE '' END||CASE WHEN s.route_protect THEN 'protect ' ELSE '' END)`

const (
	// edgeLife is how long a shared cache may keep a copy when clearing it
	// fails.
	edgeLife = 10 * time.Minute
	// purgeRetry is how long a failed clearing waits, and purgeSites how
	// many sites one pass looks at.
	purgeRetry = time.Minute
	purgeSites = 50
)

// schemaV13 keeps a site's options in front of it: chosen (route_cache,
// route_protect), made (route_made_options), and what the cache held when
// it was last cleared (route_purge_key).
const schemaV13 = `ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_cache boolean NOT NULL DEFAULT false;
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_protect boolean NOT NULL DEFAULT false;
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_made_options text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_purge_key text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_purge_error text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_purge_tried timestamptz;
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_purged_at timestamptz;
INSERT INTO module_migrations VALUES('docs',13) ON CONFLICT DO NOTHING;`

// migrateRouteOptions applies schemaV13 once.
func migrateRouteOptions(ctx context.Context, tx pgx.Tx) error {
	var applied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=13)`).Scan(&applied); err != nil || applied {
		return err
	}
	_, err := tx.Exec(ctx, schemaV13)
	return err
}

// edge lets the provider's cache keep an answer of a cached site on its
// own host name (RFC 9213), and never one behind a password or sign-in.
func edge(w http.ResponseWriter, s siteRow, base string) {
	if s.cached && base == "/" && s.Gate != "password" && s.Gate != "signin" {
		w.Header().Set("CDN-Cache-Control", fmt.Sprintf("public, max-age=%d", int(edgeLife.Seconds())))
	}
}

// siteState sums up everything a site's readers see: its settings, the
// pages served and the files on them.
func (m *Module) siteState(ctx context.Context, s siteRow) (string, error) {
	wd, err := m.loadWorld(ctx, Viewer{UserID: "\x00anyone", Groups: map[string]bool{}}, s.space, false)
	if err != nil {
		return "", err
	}
	pub, err := m.publishedPages(ctx, m.DB, s.t, s.space)
	if err != nil {
		return "", err
	}
	served, paths := servedPages(wd, pub)
	list := make([]servedPage, 0, len(served))
	live := map[string]published{}
	for _, p := range served {
		list = append(list, p)
	}
	sort.Slice(list, func(a, b int) bool { return list[a].path < list[b].path })
	for _, p := range list {
		live[p.page] = p.published
	}
	h := sha256.New()
	fmt.Fprintf(h, "%d%s|%s|%s|%v|%v", s.Version, s.look(), s.homePageID, s.visibility, s.Enabled, siteSum(list, paths, m.publicFiles(ctx, s.t, s.space, live)))
	for _, p := range list {
		fmt.Fprintf(h, "|%s %d %d", p.page, p.revision, p.at.UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// purgeBatch clears the provider's cache of each cached site whose readers
// would now see something else. A failure is tried again after purgeRetry;
// until then a copy lasts edgeLife at most.
func (m *Module) purgeBatch(ctx context.Context) (int, error) {
	if m.RoutePurge == nil {
		return 0, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT hostname,route_made_via,route_id,route_purge_key FROM docs_public_sites
 WHERE route_state='made' AND route_host=hostname AND host_state='verified' AND route_made_options LIKE '%cache%'
 AND (route_purge_error='' OR route_purge_tried IS NULL OR route_purge_tried<now()-make_interval(secs=>$1)) ORDER BY route_purge_tried NULLS FIRST LIMIT $2`, purgeRetry.Seconds(), purgeSites)
	if err != nil {
		return 0, err
	}
	type due struct{ host, via, id, key string }
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (due, error) {
		var d due
		return d, r.Scan(&d.host, &d.via, &d.id, &d.key)
	})
	if err != nil {
		return 0, err
	}
	end := time.Now().Add(routeBudget)
	for _, d := range list {
		if ctx.Err() != nil || time.Now().After(end) {
			break
		}
		s, err := m.loadSite(ctx, true, d.host)
		if err != nil {
			continue
		}
		c := tenant.With(ctx, tenant.ID(s.t))
		key, err := m.siteState(c, s)
		if err != nil {
			continue
		}
		if key == d.key {
			_, _ = m.DB.Exec(c, `UPDATE docs_public_sites SET route_purge_tried=now() WHERE tenant_id=$1 AND space_id=$2`, s.t, s.space)
			continue
		}
		call, cancel := context.WithTimeout(c, routeCall)
		err = m.RoutePurge(call, d.via, routeKey(s.space, d.host), d.host, d.id)
		cancel()
		details := map[string]string{"host": d.host, "connection": d.via}
		outcome, text := "success", ""
		if err != nil {
			outcome, text = "failure", clipRoute(err.Error())
			details["error"] = text
			key = d.key
		}
		_, _ = m.DB.Exec(c, `UPDATE docs_public_sites SET route_purge_key=$3,route_purge_error=$4,route_purge_tried=now(),route_purged_at=CASE WHEN $4='' THEN now() ELSE route_purged_at END WHERE tenant_id=$1 AND space_id=$2`,
			s.t, s.space, key, text)
		_ = platform.WriteAudit(c, m.DB, platform.AuditEntry{Actor: "system via Docs routes", Action: "docs.site.route.purge", Resource: s.space, Outcome: outcome, Details: details})
	}
	return 0, nil
}
