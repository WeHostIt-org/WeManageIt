package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/advertising"
	"wemanageit/internal/modules/killswitches"
	"wemanageit/internal/modules/webanalytics"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// monitorOf says what Status knows of a landing page: down when any of the
// monitors that watch it is, up when one is, else nothing.
func monitorOf(db *pgxpool.Pool) func(context.Context, string) string {
	return func(ctx context.Context, link string) string {
		want := pageKey(link)
		if want == "" {
			return ""
		}
		u, _ := url.Parse(link)
		rows, err := db.Query(tenant.AsPlatform(ctx), `SELECT m.spec->>'url',s.status FROM uptime_monitors m JOIN uptime_state s ON s.monitor_id=m.id
 WHERE m.active AND strpos(lower(COALESCE(m.spec->>'url','')),lower($1))>0 LIMIT 200`, u.Host)
		if err != nil {
			return ""
		}
		var at, status string
		out := ""
		if _, err = pgx.ForEachRow(rows, []any{&at, &status}, func() error {
			if pageKey(at) == want && (status == "down" || status == "up" && out == "") {
				out = status
			}
			return nil
		}); err != nil {
			return ""
		}
		return out
	}
}

// pageKey is an address without what does not change the page: the scheme,
// tracking codes and a slash at the end.
func pageKey(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Host), "www.") + "/" + strings.Trim(u.Path, "/")
}

// adSites are the goals of Web Analytics that Advertising may count.
func adSites(w *webanalytics.Module) func(context.Context, *http.Request) ([]advertising.SiteGoals, error) {
	return func(_ context.Context, r *http.Request) ([]advertising.SiteGoals, error) {
		list, err := w.AdSites(r)
		out := []advertising.SiteGoals{}
		for _, s := range list {
			g := advertising.SiteGoals{ID: s.ID, Name: s.Name, Goals: []string{}, Clicks: s.AdClicks}
			for _, x := range s.Goals {
				g.Goals = append(g.Goals, x.Name)
			}
			out = append(out, g)
		}
		return out, err
	}
}

// adClients are the tenants that may be given an ad account.
func adClients(db *pgxpool.Pool) func(context.Context) ([]advertising.Client, error) {
	return func(ctx context.Context) ([]advertising.Client, error) {
		rows, err := db.Query(tenant.AsPlatform(ctx), `SELECT id,name FROM tenants WHERE id<>$1 AND status='active' ORDER BY lower(name),id LIMIT 2000`, int64(tenant.Platform))
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (c advertising.Client, err error) {
			return c, r.Scan(&c.ID, &c.Name)
		})
	}
}

func adClient(db *pgxpool.Pool) func(context.Context, int64) (string, bool) {
	return func(ctx context.Context, id int64) (string, bool) {
		var name string
		err := db.QueryRow(tenant.AsPlatform(ctx), `SELECT name FROM tenants WHERE id=$1 AND id<>$2 AND status='active'`, id, int64(tenant.Platform)).Scan(&name)
		return name, err == nil
	}
}

// adSwitch is Pause All Ads on the Kill Switches page. Kill All leaves it:
// that is about what WeManageIt runs, and ads run elsewhere.
func adSwitch(m *advertising.Module) killswitches.Switch {
	return killswitches.Switch{ID: "advertising", Title: "Advertising", Description: "Every running ad campaign, the publishing queue and the rules", Page: "Advertising rules",
		Stopped: m.IsStopped, Running: m.Running, Set: m.SetStoppedTx, Explain: m.ExplainStoppedTx}
}

func adSwitchRecorded(k *killswitches.Module) func(context.Context, pgx.Tx, *http.Request, bool, string) error {
	return func(ctx context.Context, tx pgx.Tx, r *http.Request, stop bool, reason string) error {
		return k.Record(ctx, tx, platform.CurrentUser(r), "advertising", stop, reason)
	}
}
