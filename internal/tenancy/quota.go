package tenancy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
)

// Quotas, plans and metering (phase TN4, docs/TENANCY.md "What TN4 puts in
// place"). A plan is a named set of limits; a tenant has at most one plan
// and its own overrides. Each limit has a soft value (a warning) and a hard
// value (a refusal). The platform tenant never has limits, and a tenant
// with no plan and no overrides has none either, so nothing changes for an
// installation that does not set any.
//
// Hard limits on things that are created are enforced by the database: a
// trigger on each metered table (Kind.Table) refuses a row that would take
// its tenant past the limit, after taking a per-tenant, per-kind advisory
// lock, so two creations at once cannot both pass. It fires for inserts
// from any module, route, import, restore or clone, for API keys and for
// rows moved between tenants (an update of tenant_id), and also when a row
// starts counting again (a removed member restored). Usage is always
// counted from the rows themselves, never from a counter.

// Kind is one metered quantity.
type Kind struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Noun is the lower-case plural the refusal names ("servers").
	Noun string `json:"-"`
	// Unit is count, bytes, tokens, days, millicpus or requests.
	Unit string `json:"unit"`
	// Period is "" for what exists now, "month" for the calendar month
	// (UTC), "day" for the UTC day, "now" for what runs at this moment and
	// "minute" for a rate.
	Period string `json:"period"`
	// Enforced kinds have a hard limit the database enforces on Table.
	// Others are metered: the code that makes them refuses at a hard limit
	// where Refuses says what happens then, and otherwise a hard limit only
	// warns.
	Enforced bool `json:"enforced"`
	// Refuses is what a hard limit of a kind no trigger guards does, as a
	// sentence for the tenant's Owners.
	Refuses string `json:"-"`
	// Table is the table a trigger guards, for enforced kinds; Live is the
	// predicate (over the row {r}) of rows that count; Watch are the
	// columns whose change can make a row count again.
	Table string   `json:"-"`
	Live  string   `json:"-"`
	Watch []string `json:"-"`
	// Used is the tenant's usage as an SQL expression of $T, the tenant.
	Used string `json:"-"`
	// Group is every tenant's usage but the platform's, as rows of
	// (tenant_id, value), one scan of the table; "" for none.
	Group string `json:"-"`
	// Needs are the tables Used reads; a kind whose tables this Core does
	// not have is left out.
	Needs []string `json:"-"`
	// PerServer kinds cap what a tenant's containers reserve on each server
	// offered to it (TN5): they are counted from what the server's agent
	// reports when the tenant creates or deploys there (workloads.go), not
	// from rows, so usage pages do not show them.
	PerServer bool `json:"perServer,omitempty"`
	// LimitOnly kinds are a setting's upper bound (how long logs are kept),
	// not something a tenant uses up, so there is nothing to count.
	LimitOnly bool `json:"limitOnly,omitempty"`
}

// refuses reports whether a hard limit of this kind stops anything.
func (k Kind) refuses() bool { return k.Enforced || k.Refuses != "" || k.unmetered() }

// unmetered kinds are not counted from rows.
func (k Kind) unmetered() bool { return k.PerServer || k.LimitOnly }

// monthStart is the first instant of the current calendar month in UTC.
const monthStart = `(date_trunc('month', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC')`

// monthDay is the first day of the current calendar month in UTC.
const monthDay = `date_trunc('month', now() AT TIME ZONE 'UTC')::date`

// Kinds are the metered quantities, in the order pages show them.
var Kinds = []Kind{
	{Key: "members", Label: "Members", Noun: "members", Unit: "count", Enforced: true, Table: "tenant_members", Live: "{r}.removed_at IS NULL", Watch: []string{"removed_at"},
		Used:  `(SELECT count(*) FROM tenant_members r WHERE r.tenant_id=$T AND r.removed_at IS NULL)`,
		Group: `SELECT r.tenant_id,count(*) FROM tenant_members r WHERE r.tenant_id<>1 AND r.removed_at IS NULL GROUP BY 1`, Needs: []string{"tenant_members"}},
	// Servers dedicated to the tenant; the trigger guards rows of its own,
	// and nodes.go and enrol.go check a dedication (serverRoom).
	{Key: "servers", Label: "Servers", Noun: "servers", Unit: "count", Enforced: true, Table: "environments", Live: "true",
		Used:  `((SELECT count(*) FROM environments r WHERE r.tenant_id=$T)+(SELECT count(*) FROM tenant_nodes r WHERE r.tenant_id=$T))`,
		Group: `SELECT x.t,sum(x.n)::bigint FROM (SELECT r.tenant_id AS t,count(*) AS n FROM environments r WHERE r.tenant_id<>1 GROUP BY 1 UNION ALL SELECT r.tenant_id,count(*) FROM tenant_nodes r WHERE r.tenant_id IS NOT NULL GROUP BY 1) x GROUP BY 1`, Needs: []string{"environments", "tenant_nodes"}},
	{Key: "stacks", Label: "Stacks", Noun: "stacks", Unit: "count", Enforced: true, Table: "stacks", Live: "true",
		Used:  `(SELECT count(*) FROM stacks r WHERE r.tenant_id=$T)`,
		Group: `SELECT r.tenant_id,count(*) FROM stacks r WHERE r.tenant_id<>1 GROUP BY 1`, Needs: []string{"stacks"}},
	{Key: "flows", Label: "Flows", Noun: "Flows", Unit: "count", Enforced: true, Table: "flows", Live: "true",
		Used:  `(SELECT count(*) FROM flows r WHERE r.tenant_id=$T)`,
		Group: `SELECT r.tenant_id,count(*) FROM flows r WHERE r.tenant_id<>1 GROUP BY 1`, Needs: []string{"flows"}},
	// Flow runs are executions of kind flow.run. Execution retention may
	// delete some before the month ends, so the month's figure is the larger
	// of the runs still kept and the daily counts recorded while they were
	// (meter.go).
	{Key: "flow_runs", Label: "Flow Runs per Month", Noun: "Flow runs this month", Unit: "count", Period: "month", Enforced: true, Table: "jobs", Live: "{r}.kind='flow.run'",
		Used: `GREATEST((SELECT count(*) FROM jobs r WHERE r.tenant_id=$T AND r.kind='flow.run' AND r.created_at>=` + monthStart + `),
 (SELECT COALESCE(sum(u.value),0) FROM tenant_usage_daily u WHERE u.tenant_id=$T AND u.kind='flow_runs' AND u.day>=` + monthDay + `))`,
		Group: `SELECT r.tenant_id,count(*) FROM jobs r WHERE r.kind='flow.run' AND r.tenant_id<>1 AND r.created_at>=` + monthStart + ` GROUP BY 1`, Needs: []string{"jobs"}},
	// Runs at once are held back by the queue, never refused
	// (internal/modules/jobs): they wait their turn.
	{Key: "flow_runs_at_once", Label: "Flow Runs at Once", Noun: "Flow runs at once", Unit: "count", Period: "now", Refuses: "More runs wait in the queue.",
		Used:  `(SELECT count(*) FROM jobs r WHERE r.tenant_id=$T AND r.kind='flow.run' AND r.state='running')`,
		Group: `SELECT r.tenant_id,count(*) FROM jobs r WHERE r.kind='flow.run' AND r.state='running' AND r.tenant_id<>1 GROUP BY 1`, Needs: []string{"jobs"}},
	{Key: "plugin_connections", Label: "Plugin Connections", Noun: "plugin connections", Unit: "count", Enforced: true, Table: "plugin_tenant_connections", Live: "true",
		Used:  `(SELECT count(*) FROM plugin_tenant_connections r WHERE r.tenant_id=$T)`,
		Group: `SELECT r.tenant_id,count(*) FROM plugin_tenant_connections r WHERE r.tenant_id<>1 GROUP BY 1`, Needs: []string{"plugin_tenant_connections"}},
	{Key: "status_services", Label: "Status Page Services", Noun: "services on the status page", Unit: "count", Enforced: true, Table: "uptime_monitors", Live: "true",
		Used:  `(SELECT count(*) FROM uptime_monitors r WHERE r.tenant_id=$T)`,
		Group: `SELECT r.tenant_id,count(*) FROM uptime_monitors r WHERE r.tenant_id<>1 GROUP BY 1`, Needs: []string{"uptime_monitors"}},
	{Key: "api_keys", Label: "API Keys", Noun: "API keys", Unit: "count", Enforced: true, Table: "auth_api_keys", Live: "{r}.expires_at>now()", Watch: []string{"expires_at"},
		Used:  `(SELECT count(*) FROM auth_api_keys r WHERE r.tenant_id=$T AND r.expires_at>now())`,
		Group: `SELECT r.tenant_id,count(*) FROM auth_api_keys r WHERE r.tenant_id<>1 AND r.expires_at>now() GROUP BY 1`, Needs: []string{"auth_api_keys"}},
	{Key: "backup_storage", Label: "Backup Storage", Noun: "bytes of backups", Unit: "bytes",
		Used:  `(SELECT COALESCE(sum(r.bytes),0) FROM backup_snapshots r WHERE r.tenant_id=$T)`,
		Group: `SELECT r.tenant_id,sum(r.bytes) FROM backup_snapshots r WHERE r.tenant_id<>1 GROUP BY 1`, Needs: []string{"backup_snapshots"}},
	// A Flow's AI step past the hard limit is refused (internal/modules/flows).
	{Key: "ai_tokens", Label: "AI Tokens per Month", Noun: "AI tokens this month", Unit: "tokens", Period: "month", Refuses: "AI steps of Flows are refused until next month or until the limit is raised.",
		Used:  `(SELECT COALESCE(sum(r.input_tokens+r.output_tokens),0) FROM ai_usage r WHERE r.tenant_id=$T AND r.month=` + monthDay + `)`,
		Group: `SELECT r.tenant_id,sum(r.input_tokens+r.output_tokens) FROM ai_usage r WHERE r.tenant_id<>1 AND r.month=` + monthDay + ` GROUP BY 1`, Needs: []string{"ai_usage"}},
	// Web Analytics refuses events past the hard limit itself, for each
	// Core within a minute (internal/modules/webanalytics).
	{Key: "web_events", Label: "Web Analytics Events per Month", Noun: "Web Analytics events this month", Unit: "count", Period: "month", Refuses: "More visits are not counted until next month or until the limit is raised.",
		Used:  `(SELECT COALESCE(sum(r.events),0) FROM web_analytics_usage r WHERE r.tenant_id=$T AND r.month=` + monthDay + `)`,
		Group: `SELECT r.tenant_id,sum(r.events) FROM web_analytics_usage r WHERE r.tenant_id<>1 AND r.month=` + monthDay + ` GROUP BY 1`, Needs: []string{"web_analytics_usage"}},
	// Errors refuses events past the hard limit itself, for each Core within
	// a minute (internal/modules/errortracking).
	{Key: "error_events", Label: "Error Events per Month", Noun: "error events this month", Unit: "count", Period: "month", Refuses: "More error events are not kept until next month or until the limit is raised.",
		Used:  `(SELECT COALESCE(sum(r.events),0) FROM error_usage r WHERE r.tenant_id=$T AND r.month=` + monthDay + `)`,
		Group: `SELECT r.tenant_id,sum(r.events) FROM error_usage r WHERE r.tenant_id<>1 AND r.month=` + monthDay + ` GROUP BY 1`, Needs: []string{"error_usage"}},
	// What stays until somebody removes it: the modules refuse an import or
	// an upload that would pass the hard limit, or without one the default of
	// their settings.
	{Key: "web_imported_rows", Label: "Imported Web Analytics Rows", Noun: "imported Web Analytics rows", Unit: "count", Refuses: "More imports are refused until some are removed or the limit is raised.",
		Used:  `(SELECT count(*) FROM web_analytics_imported r WHERE r.tenant_id=$T)`,
		Group: `SELECT r.tenant_id,count(*) FROM web_analytics_imported r WHERE r.tenant_id<>1 GROUP BY 1`, Needs: []string{"web_analytics_imported"}},
	{Key: "error_source_maps", Label: "Source Map Storage", Noun: "bytes of source maps", Unit: "bytes", Refuses: "More source maps are refused until some are removed or the limit is raised.",
		Used:  `(SELECT COALESCE(sum(octet_length(r.body)),0) FROM error_sourcemaps r WHERE r.tenant_id=$T)`,
		Group: `SELECT r.tenant_id,sum(octet_length(r.body)) FROM error_sourcemaps r WHERE r.tenant_id<>1 GROUP BY 1`, Needs: []string{"error_sourcemaps"}},
	{Key: "docs_files", Label: "Docs File Storage", Noun: "bytes of files in Docs", Unit: "bytes", Refuses: "More files are refused until some are removed or the limit is raised.",
		Used:  `(SELECT COALESCE(sum(r.size),0) FROM docs_attachments r WHERE r.tenant_id=$T)`,
		Group: `SELECT r.tenant_id,sum(r.size) FROM docs_attachments r WHERE r.tenant_id<>1 GROUP BY 1`, Needs: []string{"docs_attachments"}},
	// A sign-in past the hard limit ends the person's own oldest session, or
	// is refused (sessions.go).
	{Key: "sessions", Label: "Signed-In Sessions", Noun: "signed-in sessions", Unit: "count", Refuses: "A sign-in now ends the same person's oldest session; someone who has none is refused until another person signs out. Owners can always sign in.",
		Used:  `(SELECT count(*) FROM sessions z JOIN tenant_members r ON r.user_id=z.user_id WHERE r.tenant_id=$T AND r.removed_at IS NULL AND z.expires_at>now())`,
		Group: `SELECT r.tenant_id,count(*) FROM sessions z JOIN tenant_members r ON r.user_id=z.user_id WHERE r.tenant_id<>1 AND r.removed_at IS NULL AND z.expires_at>now() GROUP BY 1`, Needs: []string{"sessions", "tenant_members"}},
	// Logs and metrics of the tenant's containers: Observe drops lines past
	// the day's limit and refuses new series past theirs (telemetry.go).
	{Key: "log_ingest", Label: "Logs per Day", Noun: "bytes of logs today", Unit: "bytes", Period: "day", Refuses: "Lines past the limit are not kept until tomorrow (UTC) or until the limit is raised.",
		Used:  `COALESCE((SELECT r.log_bytes FROM tenant_telemetry_usage r WHERE r.tenant_id=$T AND r.day=` + today + `),0)`,
		Group: `SELECT r.tenant_id,r.log_bytes FROM tenant_telemetry_usage r WHERE r.day=` + today, Needs: []string{"tenant_telemetry_usage"}},
	{Key: "metric_series", Label: "Active Metric Series", Noun: "metric series", Unit: "count", Refuses: "New series are not kept until some have been quiet for an hour or the limit is raised. Series already kept go on.",
		Used:  `COALESCE((SELECT r.series FROM tenant_telemetry_usage r WHERE r.tenant_id=$T AND r.day=` + today + `),0)`,
		Group: `SELECT r.tenant_id,r.series FROM tenant_telemetry_usage r WHERE r.day=` + today, Needs: []string{"tenant_telemetry_usage"}},
	{Key: "log_retention", Label: "Days Logs Are Kept", Noun: "days of logs", Unit: "days", LimitOnly: true},
	{Key: "metric_retention", Label: "Days Metrics Are Kept", Noun: "days of metrics", Unit: "days", LimitOnly: true},
	// The API rate is enforced by the gate, per Core, per minute.
	{Key: "api_requests", Label: "API Requests per Minute", Noun: "API requests a minute", Unit: "requests", Period: "minute", Refuses: "More requests are refused until the next minute."},
	// Caps on a tenant's containers on each offered server (TN5), enforced
	// by Core when the tenant creates a container or deploys a Stack.
	{Key: "containers", Label: "Containers per Server", Noun: "containers on this server", Unit: "count", PerServer: true},
	{Key: "container_memory", Label: "Container Memory per Server", Noun: "bytes of container memory on this server", Unit: "bytes", PerServer: true},
	{Key: "container_cpus", Label: "Container CPUs per Server", Noun: "thousandths of a CPU on this server", Unit: "millicpus", PerServer: true},
	// Disk a tenant's containers (writable layers) and volumes take on a
	// server (stage 8), measured by the server's Docker when the tenant
	// creates a container or deploys a Stack there.
	{Key: "container_disk", Label: "Container Disk per Server", Noun: "bytes of container and volume disk on this server", Unit: "bytes", PerServer: true},
}

// KindOf finds a kind by key.
func KindOf(key string) (Kind, bool) {
	for _, k := range Kinds {
		if k.Key == key {
			return k, true
		}
	}
	return Kind{}, false
}

// Limit is one kind's limits; nil is no limit. Soft warns, hard refuses.
type Limit struct {
	Soft *int64 `json:"soft"`
	Hard *int64 `json:"hard"`
}

// Limits are limits by kind.
type Limits map[string]Limit

// maxLimit keeps limits within what every unit can hold.
const maxLimit = int64(1) << 53

// clean checks limits: known kinds, values from 0 to 2^53, a soft limit
// no higher than the hard one, and no soft limit on the API rate.
func (l Limits) clean() (Limits, string) {
	out := Limits{}
	for key, v := range l {
		k, ok := KindOf(key)
		if !ok {
			return nil, "Unknown limit: " + key
		}
		for _, p := range []*int64{v.Soft, v.Hard} {
			if p != nil && (*p < 0 || *p > maxLimit) {
				return nil, "Limits are whole numbers from 0 to 9007199254740992"
			}
		}
		if v.Soft != nil && v.Hard != nil && *v.Soft > *v.Hard {
			return nil, k.Label + ": the warning level cannot be above the limit"
		}
		if (k.Period == "minute" || k.Period == "now" || k.unmetered()) && v.Soft != nil {
			return nil, k.Label + " has a limit only, no warning level"
		}
		out[key] = v
	}
	return out, ""
}

// effective is a tenant's limits: an override for a kind replaces the
// plan's limits for that kind entirely (a null hard limit there removes
// the plan's).
func effective(plan, overrides Limits) Limits {
	out := Limits{}
	for _, k := range Kinds {
		if v, ok := overrides[k.Key]; ok {
			out[k.Key] = v
		} else if v, ok := plan[k.Key]; ok {
			out[k.Key] = v
		}
	}
	return out
}

// schemaV4 is phase TN4: plans, each tenant's plan and overrides, the
// daily usage record and the notice state. All platform-global: only the
// tenancy module reads and writes them, always naming the tenant. Nothing
// here holds prices, invoices or payment data.
const schemaV4 = `
CREATE TABLE tenant_plans(
 id bigserial PRIMARY KEY,
 name text NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 100),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 limits jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(limits)='object'),
 archived boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE tenant_quotas(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE CHECK(tenant_id<>1),
 plan_id bigint REFERENCES tenant_plans(id) ON DELETE RESTRICT,
 overrides jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(overrides)='object'),
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX tenant_quotas_plan ON tenant_quotas(plan_id) WHERE plan_id IS NOT NULL;
CREATE TABLE tenant_usage_daily(
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 day date NOT NULL,
 kind text NOT NULL CHECK(kind ~ '^[a-z_]{1,40}$'),
 value bigint NOT NULL CHECK(value>=0),
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,day,kind));
CREATE INDEX tenant_usage_daily_day ON tenant_usage_daily(day);
CREATE TABLE tenant_quota_states(
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind ~ '^[a-z_]{1,40}$'),
 level text NOT NULL CHECK(level IN ('ok','near','at')),
 changed_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,kind));
INSERT INTO module_migrations VALUES('tenancy',4);`

// pinnedPath is the search path every quota function runs with: Core's
// schema, then the session's temporary schema last, so a temporary table
// of the caller's (which PostgreSQL otherwise searches first) never stands
// in for a table the function reads.
func pinnedPath(schema string) string {
	return `SET search_path = ` + pgx.Identifier{schema}.Sanitize() + `, pg_temp`
}

// limitFunction is a tenant's effective limit of one kind ('soft' or
// 'hard'), NULL for none; a reseller's customer has at most its reseller's
// (resellers.go). The triggers and the gate call it as Core's
// role; nobody else may (the application role could not read the tables
// anyway). It runs with schema whoever calls it.
func limitFunction(schema string) string {
	return `CREATE OR REPLACE FUNCTION wmi_quota_limit(t bigint, k text, which text) RETURNS bigint
 LANGUAGE sql STABLE ` + pinnedPath(schema) + ` AS $f$
 SELECT min(CASE WHEN q.overrides ? k THEN (q.overrides->k->>which)::bigint ELSE (p.limits->k->>which)::bigint END)
 FROM tenant_quotas q LEFT JOIN tenant_plans p ON p.id=q.plan_id
 WHERE q.tenant_id=t OR (which='hard' AND q.tenant_id=(SELECT x.parent_tenant_id FROM tenants x WHERE x.id=t)) $f$;
REVOKE EXECUTE ON FUNCTION wmi_quota_limit(bigint,text,text) FROM PUBLIC`
}

func (k Kind) live(row string) string {
	if k.Live == "" {
		return "true"
	}
	return strings.ReplaceAll(k.Live, "{r}", row)
}

// usedSQL is Used for tenant expression t.
func (k Kind) usedSQL(t string) string { return strings.ReplaceAll(k.Used, "$T", t) }

// triggerFunction is the SQL of an enforced kind's trigger function in
// schema. It runs as its owner (Core's role), so confined work, which runs
// as the application role, is counted against every row of its tenant, and
// with pinnedPath, so nothing of the caller's session changes what it
// reads. Counting after the lock sees the creations committed meanwhile only
// in a read committed transaction (each statement takes a new snapshot), so
// a limited tenant's row is refused in any other: Core writes in read
// committed only.
//
// What a reseller and its customers use together is then held to the
// reseller's limit, under the reseller's own lock, always taken second.
func (k Kind) triggerFunction(schema string) string {
	name := "wmi_quota_" + k.Key
	return `CREATE OR REPLACE FUNCTION ` + name + `() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER ` + pinnedPath(schema) + ` AS $f$
DECLARE lim bigint; used bigint; head bigint;
BEGIN
 IF NOT (` + k.live("NEW") + `) THEN RETURN NEW; END IF;
 IF TG_OP='UPDATE' THEN
  IF OLD.tenant_id=NEW.tenant_id AND (` + k.live("OLD") + `) THEN RETURN NEW; END IF;
 END IF;
 lim := wmi_quota_limit(NEW.tenant_id,'` + k.Key + `','hard');
 SELECT COALESCE(x.parent_tenant_id,x.id) INTO head FROM tenants x WHERE x.id=NEW.tenant_id AND (x.parent_tenant_id IS NOT NULL OR EXISTS(SELECT 1 FROM tenants c WHERE c.parent_tenant_id=x.id));
 IF lim IS NULL AND wmi_quota_limit(head,'` + k.Key + `','hard') IS NULL THEN RETURN NEW; END IF;
 IF current_setting('transaction_isolation')<>'read committed' THEN
  RAISE EXCEPTION 'Rows that count against a tenant quota are written in read committed transactions only.' USING ERRCODE='0A000';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(current_schema()||':wmi.quota:` + k.Key + `:'||NEW.tenant_id::text,0));
 used := ` + k.usedSQL("NEW.tenant_id") + `;
 IF used+1>lim THEN
  RAISE EXCEPTION 'This tenant has reached its limit of % ` + k.Noun + `.', lim USING ERRCODE='` + platform.QuotaCode + `', CONSTRAINT='` + name + `', DETAIL=lim::text;
 END IF;
 lim := wmi_quota_limit(head,'` + k.Key + `','hard');
 IF lim IS NULL THEN RETURN NEW; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(current_schema()||':wmi.quota:` + k.Key + `:'||head::text,0));
 SELECT COALESCE(sum(` + k.usedSQL("wmi_g.id") + `),0) INTO used FROM tenants wmi_g WHERE wmi_g.id=head OR wmi_g.parent_tenant_id=head;
 IF used+1>lim THEN
  IF head=NEW.tenant_id THEN
   RAISE EXCEPTION 'This tenant and its customers have reached its limit of % ` + k.Noun + `.', lim USING ERRCODE='` + platform.QuotaCode + `', CONSTRAINT='` + name + `', DETAIL=lim::text;
  END IF;
  RAISE EXCEPTION 'Your provider has no room for more ` + k.Noun + ` right now.' USING ERRCODE='` + platform.QuotaCode + `', CONSTRAINT='` + name + `', DETAIL='0';
 END IF;
 RETURN NEW;
END $f$`
}

// trigger is the SQL of an enforced kind's trigger. The platform's rows
// never call it (WHEN), so an installation without tenants pays nothing.
func (k Kind) trigger() string {
	cols := append([]string{Column}, k.Watch...)
	return `CREATE OR REPLACE TRIGGER wmi_quota_` + k.Key + ` BEFORE INSERT OR UPDATE OF ` + strings.Join(cols, ",") + ` ON ` + pgx.Identifier{k.Table}.Sanitize() +
		` FOR EACH ROW WHEN (NEW.` + Column + `<>1 AND (` + k.live("NEW") + `)) EXECUTE FUNCTION wmi_quota_` + k.Key + `()`
}

// fingerprint identifies a trigger's definition, kept in its comment, so
// a start that changes nothing takes no lock on the table.
func (k Kind) fingerprint(schema string) string {
	h := sha256.Sum256([]byte(k.triggerFunction(schema) + "\n" + k.trigger() + "\n" + k.revoke()))
	return "wmi:" + hex.EncodeToString(h[:8])
}

// revoke closes an enforced kind's trigger function to everyone but its
// owner. A trigger runs it whoever writes the row.
func (k Kind) revoke() string {
	return `REVOKE EXECUTE ON FUNCTION wmi_quota_` + k.Key + `() FROM PUBLIC`
}

// available reports the kinds whose tables exist here.
func available(ctx context.Context, q querier) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT c.relname::text FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind IN ('r','p')
 AND EXISTS(SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='`+Column+`' AND NOT a.attisdropped AND a.attnum>0)`)
	if err != nil {
		return nil, err
	}
	have, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, t := range have {
		set[t] = true
	}
	out := map[string]bool{}
	for _, k := range Kinds {
		ok := true
		for _, t := range k.Needs {
			// sessions is platform-global and has no tenant_id.
			if t == "sessions" {
				continue
			}
			ok = ok && set[t]
		}
		out[k.Key] = ok
	}
	return out, nil
}

// installQuotas creates the trigger function and the trigger of every
// enforced kind whose table exists, and the index the monthly Flow run
// count uses. Unchanged triggers are left alone (their fingerprint is in
// their comment); a table too busy to lock within a few seconds is skipped
// and tried again on the next start, logged.
func installQuotas(ctx context.Context, db *pgxpool.Pool) map[string]bool {
	have, err := available(ctx, db)
	if err != nil {
		slog.WarnContext(ctx, "Tenancy: quotas were not installed; Core tries again on its next start", "error", err)
		return map[string]bool{}
	}
	var schema string
	if err := db.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		slog.WarnContext(ctx, "Tenancy: quotas were not installed; Core tries again on its next start", "error", err)
		return map[string]bool{}
	}
	current := map[string]string{}
	if rows, err := db.Query(ctx, `SELECT t.tgname::text,COALESCE(d.description,'')||CASE WHEN t.tgenabled='D' THEN ':disabled' ELSE '' END
 FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid LEFT JOIN pg_description d ON d.objoid=t.oid AND d.classoid='pg_trigger'::regclass
 WHERE c.relnamespace=current_schema()::regnamespace AND t.tgname LIKE 'wmi\_quota\_%'`); err == nil {
		for rows.Next() {
			var name, note string
			if rows.Scan(&name, &note) == nil {
				current[name] = note
			}
		}
		rows.Close()
	}
	for _, k := range Kinds {
		if !k.Enforced || !have[k.Key] {
			continue
		}
		fp := k.fingerprint(schema)
		if current["wmi_quota_"+k.Key] == fp {
			continue
		}
		if err := installTrigger(ctx, db, k, schema, fp); err != nil {
			slog.WarnContext(ctx, "Tenancy: a quota trigger was not installed; Core tries again on its next start", "kind", k.Key, "table", k.Table, "error", err)
		}
	}
	if have["flow_runs"] {
		if _, err := db.Exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS jobs_tenant_flow_runs ON jobs(tenant_id,created_at) WHERE kind='flow.run' AND tenant_id<>1`); err != nil {
			slog.WarnContext(ctx, "Tenancy: the Flow run usage index was not built; Core tries again on its next start", "error", err)
		}
	}
	return have
}

func installTrigger(ctx context.Context, db *pgxpool.Pool, k Kind, schema, fp string) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.tenancy.schema'))`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='3s'`); err != nil {
		return err
	}
	for _, sql := range []string{k.triggerFunction(schema), k.revoke(), k.trigger(),
		fmt.Sprintf(`ALTER TABLE %s ENABLE TRIGGER wmi_quota_%s`, pgx.Identifier{k.Table}.Sanitize(), k.Key),
		fmt.Sprintf(`COMMENT ON TRIGGER wmi_quota_%s ON %s IS '%s'`, k.Key, pgx.Identifier{k.Table}.Sanitize(), fp)} {
		if _, err = tx.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// QuotaWarning is the Health warning for limits the database does not
// enforce: while some tenant has a plan or limits, an enforced kind whose
// trigger is missing (it could not be installed at start, for example on a
// busy table) or disabled refuses nothing. ok is false when there is
// nothing to warn about.
func (m *Module) QuotaWarning(ctx context.Context) (detail, action string, ok bool) {
	if m == nil || m.DB == nil {
		return "", "", false
	}
	var limited bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant_quotas q JOIN tenants t ON t.id=q.tenant_id WHERE t.status<>'archived')`).Scan(&limited); err != nil || !limited {
		return "", "", false
	}
	rows, err := m.DB.Query(ctx, `SELECT t.tgname::text FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid
 WHERE c.relnamespace=current_schema()::regnamespace AND t.tgname LIKE 'wmi\_quota\_%' AND t.tgenabled<>'D'`)
	if err != nil {
		return "", "", false
	}
	installed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", "", false
	}
	var missing []string
	for _, k := range Kinds {
		if k.Enforced && m.kinds[k.Key] && !slices.Contains(installed, "wmi_quota_"+k.Key) {
			missing = append(missing, k.Label)
		}
	}
	if len(missing) == 0 {
		return "", "", false
	}
	return "Tenant limits of " + strings.Join(missing, ", ") + " are not enforced: their database triggers are missing or disabled, so new ones past a limit are not refused.",
		"Restart Core when the database is less busy: it installs the triggers when it starts and logs why it could not. Never disable the triggers named wmi_quota_* (docs/TENANCY.md, \"Where quotas are enforced\").", true
}

// refuseQuota answers a quota's refusal on a route the QuotaRefusals
// middleware does not wrap (the public invitation pages).
func refuseQuota(w http.ResponseWriter, err error) bool {
	hit, ok := platform.QuotaError(err)
	if !ok {
		return false
	}
	platform.JSON(w, 409, map[string]any{"error": platform.QuotaMessage(hit), "quota": hit, "request_id": w.Header().Get(platform.RequestIDHeader)})
	return true
}

// QuotaTriggers lists, for tests, the trigger each enforced kind needs:
// its table and name.
func QuotaTriggers() map[string]string {
	out := map[string]string{}
	for _, k := range Kinds {
		if k.Enforced {
			out[k.Table] = "wmi_quota_" + k.Key
		}
	}
	return out
}
