package server

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/business"
	"wemanageit/internal/modules/costs"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// staffAccounts are the accounts of people who work here: no customers,
// guests or service accounts, and nobody who only belongs to other tenants.
func staffAccounts(db *pgxpool.Pool) func(context.Context) ([]business.Account, error) {
	return func(ctx context.Context) ([]business.Account, error) {
		rows, err := db.Query(tenant.AsPlatform(ctx), `SELECT u.id::text,u.username,u.display_name,u.email FROM users u WHERE u.kind='person' AND u.status='active'
 AND NOT EXISTS(SELECT 1 FROM tenant_members t WHERE t.user_id=u.id AND t.tenant_id<>$1 AND t.removed_at IS NULL) ORDER BY lower(u.username) LIMIT 5000`, int64(tenant.Platform))
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowToStructByPos[business.Account])
	}
}

// businessAssets reads a company's servers and monitors from the inventory,
// as far as the person may see them.
func businessAssets(inv *inventory.Module) func(*http.Request, []string) ([]business.Asset, error) {
	return func(r *http.Request, ids []string) ([]business.Asset, error) {
		list, err := inv.Seen(r, ids)
		if err != nil {
			return nil, err
		}
		out := make([]business.Asset, 0, len(list))
		for _, a := range list {
			out = append(out, business.Asset{ID: a.ID, Key: a.Key, Kind: a.Kind, Name: a.Name, Health: a.Health, Location: a.Location})
		}
		return out, nil
	}
}

// businessSignals reads what is measured about companies: totals only, so a
// score shows nothing of a request or a server its reader may not open.
func businessSignals(db *pgxpool.Pool, work, uptime bool) func(context.Context, []string) (map[string]business.Signals, error) {
	return func(ctx context.Context, ids []string) (map[string]business.Signals, error) {
		out := map[string]business.Signals{}
		t := int64(tenant.Of(ctx))
		if work {
			rows, err := db.Query(ctx, `WITH c AS (SELECT id,org_id FROM business_companies WHERE tenant_id=$1 AND id::text=ANY($2) AND org_id IS NOT NULL),
 i AS (SELECT c.id company,i.id,i.created_at,i.resolved_at FROM c JOIN work_issues i ON i.tenant_id=$1 AND i.org_id=c.org_id AND i.request_type_id IS NOT NULL AND i.deleted_at IS NULL)
 SELECT c.id::text,
 (SELECT count(*) FROM i WHERE i.company=c.id AND i.resolved_at IS NULL)::int,
 (SELECT count(*) FROM i WHERE i.company=c.id AND i.resolved_at IS NULL AND i.created_at<now()-interval '7 days')::int,
 (SELECT count(*) FROM i JOIN work_sla_timers x ON x.tenant_id=$1 AND x.issue_id=i.id WHERE i.company=c.id AND x.breached_at IS NULL AND x.stopped_at>now()-interval '30 days')::int,
 (SELECT count(*) FROM i JOIN work_sla_timers x ON x.tenant_id=$1 AND x.issue_id=i.id WHERE i.company=c.id AND x.breached_at>now()-interval '30 days')::int,
 (SELECT count(*) FROM i JOIN work_csat r ON r.tenant_id=$1 AND r.issue_id=i.id WHERE i.company=c.id AND r.created_at>now()-interval '90 days')::int,
 (SELECT COALESCE(avg(r.rating),0) FROM i JOIN work_csat r ON r.tenant_id=$1 AND r.issue_id=i.id WHERE i.company=c.id AND r.created_at>now()-interval '90 days')::float8 FROM c`, t, ids)
			if err != nil {
				return nil, err
			}
			var id string
			var s business.Signals
			if _, err = pgx.ForEachRow(rows, []any{&id, &s.Open, &s.Waiting, &s.Met, &s.Missed, &s.Ratings, &s.Rating}, func() error {
				s.Requests = true
				out[id] = s
				return nil
			}); err != nil {
				return nil, err
			}
		}
		if uptime {
			// A company's monitors, and those that watch its servers. Each
			// counts once, and maintenance counts for neither side.
			rows, err := db.Query(ctx, `WITH a AS (SELECT l.company_id,COALESCE(x.merged_into,x.id) id FROM business_links l JOIN inventory_assets x ON x.id=l.asset_id WHERE l.tenant_id=$1 AND l.company_id::text=ANY($2)),
 w AS (SELECT company_id,id FROM a UNION SELECT a.company_id,COALESCE(y.merged_into,y.id) FROM a JOIN inventory_assets f ON COALESCE(f.merged_into,f.id)=a.id
  JOIN inventory_edges e ON e.from_id=f.id AND e.type='monitored-by' AND e.state='active' JOIN inventory_assets y ON y.id=e.to_id)
 SELECT w.company_id::text,sum(s.up)::bigint,sum(s.down)::bigint FROM w JOIN inventory_assets m ON m.id=w.id AND m.kind='uptime-monitor'
 JOIN uptime_stats s ON 'uptime-monitor:'||s.monitor_id::text=m.key AND s.period='h' AND s.bucket>now()-interval '30 days' GROUP BY 1`, t, ids)
			if err != nil {
				return nil, err
			}
			var id string
			var up, down int64
			if _, err = pgx.ForEachRow(rows, []any{&id, &up, &down}, func() error {
				s := out[id]
				s.Up, s.Down = up, down
				out[id] = s
				return nil
			}); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
}

// businessSupport counts companies' requests for the reports: how many were
// raised in each period, and how the goals and ratings went in all of them.
// nil is every company.
func businessSupport(db *pgxpool.Pool) func(context.Context, []string, []business.Period) (business.SupportNumbers, error) {
	return func(ctx context.Context, companies []string, periods []business.Period) (business.SupportNumbers, error) {
		var out business.SupportNumbers
		if len(periods) == 0 {
			return out, nil
		}
		t := int64(tenant.Of(ctx))
		var since, until []string
		for _, p := range periods {
			since, until = append(since, p.Since), append(until, p.Until)
		}
		const requests = `SELECT i.id,(i.created_at AT TIME ZONE 'UTC')::date AS day FROM business_companies c JOIN work_issues i ON i.tenant_id=$1 AND i.org_id=c.org_id AND i.request_type_id IS NOT NULL AND i.deleted_at IS NULL
 WHERE c.tenant_id=$1 AND ($2::text[] IS NULL OR c.id::text=ANY($2))`
		rows, err := db.Query(ctx, `WITH i AS (`+requests+`) SELECT (SELECT count(*) FROM i WHERE i.day BETWEEN p.since AND p.until)::int FROM unnest($3::text[]::date[],$4::text[]::date[]) WITH ORDINALITY AS p(since,until,n) ORDER BY n`, t, companies, since, until)
		if err != nil {
			return out, err
		}
		if out.Raised, err = pgx.CollectRows(rows, pgx.RowTo[int]); err != nil {
			return out, err
		}
		// A goal counts on the day it was met or missed.
		return out, db.QueryRow(ctx, `WITH i AS (`+requests+`), g AS (SELECT s.metric,x.breached_at IS NULL met FROM i JOIN work_sla_timers x ON x.tenant_id=$1 AND x.issue_id=i.id JOIN work_slas s ON s.id=x.sla_id
  WHERE (COALESCE(x.breached_at,x.stopped_at) AT TIME ZONE 'UTC')::date BETWEEN $3::text::date AND $4::text::date),
 r AS (SELECT r.rating FROM i JOIN work_csat r ON r.tenant_id=$1 AND r.issue_id=i.id WHERE (r.created_at AT TIME ZONE 'UTC')::date BETWEEN $3::text::date AND $4::text::date)
 SELECT (SELECT count(*) FROM g WHERE metric='first_response' AND met),(SELECT count(*) FROM g WHERE metric='first_response' AND NOT met),(SELECT count(*) FROM g WHERE metric='resolution' AND met),(SELECT count(*) FROM g WHERE metric='resolution' AND NOT met),
 (SELECT count(*) FROM r),(SELECT COALESCE(avg(rating),0)::float8 FROM r)`, t, companies, since[0], until[len(until)-1]).Scan(&out.ReplyMet, &out.ReplyMissed, &out.SolveMet, &out.SolveMissed, &out.Ratings, &out.Rating)
	}
}

// wirePlaybooks lists the Flows that start on Business's events, and passes
// the events on. Whoever saved a Flow must be able to read customers.
func wirePlaybooks(b *business.Module, f *flows.Module) {
	b.Playbooks = func(ctx context.Context) ([]business.Playbook, error) {
		list, err := f.Listeners(ctx, "business.")
		out := make([]business.Playbook, len(list))
		for i, l := range list {
			out[i] = business.Playbook{ID: l.ID, Name: l.Name, Description: l.Description, Events: l.Events, Disabled: l.Disabled, ByHand: slices.Contains(l.Events, business.EventStarted)}
		}
		return out, err
	}
	b.Event = func(ctx context.Context, event, company, flow string, data map[string]any) int {
		return f.Fire(ctx, flows.Event{Type: event, Kind: "business_company", ID: company, FlowID: flow, Data: data})
	}
}

// businessAccounts lets a checklist switch accounts on and off, as an
// administrator who may still do so at that moment.
func businessAccounts(a *auth.Module, db *pgxpool.Pool) *business.Accounts {
	actor := func(ctx context.Context, id string) (u platform.User, err error) {
		return u, db.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, id).Scan(&u.ID, &u.Username, &u.Role)
	}
	return &business.Accounts{
		May: func(ctx context.Context, id, account string) bool {
			return a.MayChangeAccount(ctx, platform.User{ID: id}, account)
		},
		Recent: a.Recent,
		On: func(ctx context.Context, id, account string) error {
			u, err := actor(ctx, id)
			if err != nil {
				return err
			}
			if _, err = a.SetUserStatus(ctx, id, account, "active", "First day", false); err != nil {
				return err
			}
			return platform.WriteAudit(ctx, db, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "user.active", Resource: account, Outcome: "First day, by a checklist"})
		},
		Off: func(ctx context.Context, id, account, heir, reason string) error {
			u, err := actor(ctx, id)
			if err != nil {
				return err
			}
			_, _, _, err = a.EndAccounts(ctx, u, auth.OffboardInput{UserIDs: []string{account}, TransferTo: heir, Reason: reason})
			return err
		},
	}
}

// businessDevices are what can be handed out: hardware and people's
// devices of the inventory, as far as the person may see them.
func businessDevices(inv *inventory.Module, db *pgxpool.Pool, devices bool) func(*http.Request) ([]business.Device, error) {
	return func(r *http.Request) ([]business.Device, error) {
		ctx, also := r.Context(), ""
		if devices {
			also = ` OR a.kind='server' AND a.source_ref IN (SELECT environment_id::text FROM devices)`
		}
		rows, err := db.Query(ctx, `SELECT a.id::text,a.name,CASE WHEN a.kind='server' THEN 'Computer' ELSE 'Hardware' END,COALESCE(x.asset_tag,''),COALESCE(x.warranty_end::text,'') FROM inventory_assets a LEFT JOIN inventory_attributes x ON x.asset_id=a.id
 WHERE a.state='present' AND a.merged_into IS NULL AND (a.kind='hardware'`+also+`) ORDER BY lower(a.name) LIMIT 2000`)
		if err != nil {
			return nil, err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[business.Device])
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(list))
		for i, d := range list {
			ids[i] = d.ID
		}
		seen, err := inv.Seen(r, ids)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(list, func(d business.Device) bool {
			return !slices.ContainsFunc(seen, func(s inventory.Summary) bool { return s.ID == d.ID })
		}), nil
	}
}

// businessHours are the minutes people logged in Work, by day, customer and
// project. Only names of projects leave Work, not what a task is about.
func businessHours(db *pgxpool.Pool) func(context.Context, []string, string, string) ([]business.Logged, error) {
	return func(ctx context.Context, accounts []string, from, until string) ([]business.Logged, error) {
		rows, err := db.Query(ctx, `SELECT l.user_id,to_char(l.started_at AT TIME ZONE 'UTC','YYYY-MM-DD'),COALESCE(c.name,o.name,''),p.name,sum(l.minutes)::int
 FROM work_worklogs l JOIN work_issues i ON i.id=l.issue_id AND i.tenant_id=l.tenant_id JOIN work_projects p ON p.id=i.project_id AND p.tenant_id=i.tenant_id
 LEFT JOIN work_orgs o ON o.id=i.org_id AND o.tenant_id=i.tenant_id LEFT JOIN business_companies c ON c.org_id=o.id AND c.tenant_id=o.tenant_id
 WHERE l.tenant_id=$1 AND l.deleted_at IS NULL AND l.user_id=ANY($2) AND l.started_at>=$3::date::timestamp AT TIME ZONE 'UTC' AND l.started_at<($4::date+1)::timestamp AT TIME ZONE 'UTC' GROUP BY 1,2,3,4 ORDER BY 3,4,2`, int64(tenant.Of(ctx)), accounts, from, until)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowToStructByPos[business.Logged])
	}
}

// businessWorked are the minutes logged for companies in a time: on the
// requests of their organisation in Work, and added by hand in Business.
func businessWorked(db *pgxpool.Pool) func(context.Context, []string, string, string) (map[string]int, error) {
	return func(ctx context.Context, companies []string, from, until string) (map[string]int, error) {
		rows, err := db.Query(ctx, `SELECT id,sum(n)::int FROM (
 SELECT c.id::text id,l.minutes n FROM business_companies c JOIN work_issues i ON i.tenant_id=$1 AND i.org_id=c.org_id JOIN work_worklogs l ON l.tenant_id=$1 AND l.issue_id=i.id AND l.deleted_at IS NULL
  WHERE c.tenant_id=$1 AND c.id::text=ANY($2) AND l.started_at>=$3::date::timestamp AT TIME ZONE 'UTC' AND l.started_at<($4::date+1)::timestamp AT TIME ZONE 'UTC'
 UNION ALL SELECT h.company_id::text,h.minutes FROM business_hours h WHERE h.tenant_id=$1 AND h.company_id::text=ANY($2) AND h.day BETWEEN $3::date AND $4::date) x GROUP BY id`, int64(tenant.Of(ctx)), companies, from, until)
		if err != nil {
			return nil, err
		}
		out := map[string]int{}
		var id string
		var n int
		_, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error { out[id] = n; return nil })
		return out, err
	}
}

// businessEffort is the time logged in Work, by account, company, project
// and day: all of it, or that of some projects.
func businessEffort(db *pgxpool.Pool) func(context.Context, string, string, []string) ([]business.Effort, error) {
	return func(ctx context.Context, from, until string, projects []string) ([]business.Effort, error) {
		rows, err := db.Query(ctx, `SELECT l.user_id,COALESCE(c.id::text,''),i.project_id::text,to_char(l.started_at AT TIME ZONE 'UTC','YYYY-MM-DD'),sum(l.minutes)::int
 FROM work_worklogs l JOIN work_issues i ON i.id=l.issue_id AND i.tenant_id=l.tenant_id LEFT JOIN business_companies c ON c.org_id=i.org_id AND c.tenant_id=i.tenant_id
 WHERE l.tenant_id=$1 AND l.deleted_at IS NULL AND ($2::text[] IS NULL OR i.project_id::text=ANY($2)) AND l.started_at>=$3::date::timestamp AT TIME ZONE 'UTC' AND l.started_at<($4::date+1)::timestamp AT TIME ZONE 'UTC' GROUP BY 1,2,3,4 ORDER BY 4,1,2,3`, int64(tenant.Of(ctx)), projects, from, until)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowToStructByPos[business.Effort])
	}
}

// businessProjects are Work's projects. Only their names leave Work.
func businessProjects(db *pgxpool.Pool) func(context.Context) ([]business.Ref, error) {
	return func(ctx context.Context) ([]business.Ref, error) {
		rows, err := db.Query(ctx, `SELECT id::text,name FROM work_projects WHERE tenant_id=$1 ORDER BY lower(name),id LIMIT 5000`, int64(tenant.Of(ctx)))
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowToStructByPos[business.Ref])
	}
}

// businessServerCosts are a month's costs by the asset a Server is in the
// inventory, with the cost centre named there.
func businessServerCosts(c *costs.Module, db *pgxpool.Pool) func(context.Context, time.Time, string) (business.ServerCosts, error) {
	return func(ctx context.Context, month time.Time, currency string) (business.ServerCosts, error) {
		list, missing, err := c.ByServer(ctx, month, currency)
		out := business.ServerCosts{Missing: missing}
		if err != nil || len(list) == 0 {
			return out, err
		}
		rows, err := db.Query(ctx, `SELECT DISTINCT ON(a.source_ref) a.source_ref,a.id::text,COALESCE(x.cost_centre,'') FROM inventory_assets a LEFT JOIN inventory_attributes x ON x.asset_id=a.id WHERE a.kind='server' AND a.merged_into IS NULL AND a.source_ref<>'' ORDER BY a.source_ref,a.state='present' DESC,a.id`)
		if err != nil {
			return out, err
		}
		type asset struct{ Ref, ID, Centre string }
		assets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[asset])
		if err != nil {
			return out, err
		}
		of := map[string]asset{}
		for _, a := range assets {
			of[a.Ref] = a
		}
		for _, x := range list {
			a := of[x.ServerID]
			if x.ServerID == "" {
				a = asset{}
			}
			out.List = append(out.List, business.ServerCost{Asset: a.ID, Centre: a.Centre, Cost: x.Spend, Expected: x.Forecast})
		}
		return out, nil
	}
}
