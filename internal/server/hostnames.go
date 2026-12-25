package server

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform/tenant"
)

// hostnameTables are where Core keeps host names something answers to:
// each query gives what uses the name $1, in words, and takes $2, a server
// whose containers the caller has read itself.
var hostnameTables = []struct{ table, query string }{
	{"tenant_domains", `SELECT 'a tenant''s domain' FROM tenant_domains WHERE domain=$1 AND status='verified' AND $2::text IS NOT NULL`},
	{"uptime_domains", `SELECT 'the status page '||p.name FROM uptime_domains d JOIN uptime_pages p ON p.id=d.page_id WHERE d.hostname=$1 AND $2::text IS NOT NULL`},
	{"file_page_settings", `SELECT 'File Sharing' FROM file_page_settings WHERE hostname=$1 AND $2::text IS NOT NULL`},
	{"website_settings", `SELECT 'website previews' FROM website_settings WHERE preview_domain<>'' AND ($1=preview_domain OR $1 LIKE '%.'||preview_domain) AND $2::text IS NOT NULL`},
	{"website_sites", `SELECT 'the website '||name FROM website_sites WHERE $1=ANY(domains) AND $2::text IS NOT NULL`},
	{"docs_public_sites", `SELECT 'a public Docs site' FROM docs_public_sites WHERE hostname=$1 AND (host_state='verified' OR tenant_id=1) AND $2::text IS NOT NULL`},
	{"proxmox_exposures", `SELECT 'the guest '||guest FROM proxmox_exposures WHERE lower(hostname)=$1 AND state<>'removed' AND $2::text IS NOT NULL`},
	{"fw_exposure_hosts", `SELECT (r->>'container')||' on '||e.name FROM fw_exposure_hosts x JOIN environments e ON e.id=x.environment_id, jsonb_array_elements(x.routers) r
 WHERE jsonb_typeof(r->'hosts')='array' AND r->'hosts' @> to_jsonb($1::text) AND x.environment_id::text<>$2::text`},
}

// hostnameUser says what already answers to a host name, or "": the one
// lookup over every module's names, for whoever is about to give one out.
func hostnameUser(db *pgxpool.Pool, coreNames func() []string, coreURL func(context.Context) string) func(ctx context.Context, host, fresh string) (string, error) {
	return func(ctx context.Context, host, fresh string) (string, error) {
		ctx = tenant.AsPlatform(ctx)
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		own := []string{}
		for _, n := range coreNames() {
			own = append(own, strings.ToLower(strings.TrimSuffix(n, ".")))
		}
		if u, err := url.Parse(coreURL(ctx)); err == nil {
			own = append(own, strings.ToLower(u.Hostname()))
		}
		if slices.Contains(own, host) {
			return "WeManageIt itself", nil
		}
		for _, t := range hostnameTables {
			var there bool
			if err := db.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, t.table).Scan(&there); err != nil {
				return "", err
			}
			if !there {
				continue
			}
			rows, err := db.Query(ctx, t.query, host, fresh)
			if err != nil {
				return "", err
			}
			by, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return "", err
			}
			if len(by) > 0 {
				return by[0], nil
			}
		}
		return "", nil
	}
}
