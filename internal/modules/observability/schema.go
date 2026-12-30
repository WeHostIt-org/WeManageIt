package observability

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// migrations are applied in order, each once (module observability).
var migrations = []string{
	// 1: settings, data sources, ingestion, rules, silences, SLOs,
	// correlations, annotations, history, snapshots, reports, migrations.
	`CREATE TABLE obs_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), value jsonb NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1);
INSERT INTO obs_settings(singleton) VALUES (true);
CREATE TABLE obs_datasources(
 id uuid PRIMARY KEY, uid text NOT NULL UNIQUE, kind text NOT NULL, name text NOT NULL UNIQUE, url text NOT NULL DEFAULT '',
 settings jsonb NOT NULL DEFAULT '{}', sealed jsonb NOT NULL DEFAULT '{}', allow_private boolean NOT NULL DEFAULT false,
 via_agent uuid, is_default boolean NOT NULL DEFAULT false, workspace_id uuid,
 plugin_id text NOT NULL DEFAULT '', plugin_connection text NOT NULL DEFAULT '',
 health_ok boolean, health_error text NOT NULL DEFAULT '', health_at timestamptz, health_failures integer NOT NULL DEFAULT 0,
 provisioned_from text NOT NULL DEFAULT '', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1);
CREATE TABLE obs_datasource_access(datasource_id uuid NOT NULL REFERENCES obs_datasources(id) ON DELETE CASCADE,
 principal_kind text NOT NULL CHECK(principal_kind IN ('group','user')), principal_id uuid NOT NULL, PRIMARY KEY(datasource_id, principal_kind, principal_id));
CREATE TABLE obs_ingest_tokens(id uuid PRIMARY KEY, name text NOT NULL, digest bytea NOT NULL UNIQUE, prefix text NOT NULL,
 signals text[] NOT NULL, environment_id uuid, workspace_id uuid, fixed_labels jsonb NOT NULL DEFAULT '{}',
 series_limit integer NOT NULL DEFAULT 0, bytes_per_s integer NOT NULL DEFAULT 0,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), last_used_at timestamptz, expires_at timestamptz, revoked_at timestamptz);
CREATE TABLE obs_scrape_jobs(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, scraper text NOT NULL CHECK(scraper IN ('core','agent')),
 agent_environment uuid, targets jsonb NOT NULL DEFAULT '[]', discovery jsonb NOT NULL DEFAULT '{}', interval_s integer NOT NULL DEFAULT 30,
 timeout_s integer NOT NULL DEFAULT 10, metrics_path text NOT NULL DEFAULT '/metrics', scheme text NOT NULL DEFAULT 'http',
 honor_labels boolean NOT NULL DEFAULT false, relabel jsonb NOT NULL DEFAULT '[]', metric_relabel jsonb NOT NULL DEFAULT '[]',
 sealed jsonb NOT NULL DEFAULT '{}', allow_private boolean NOT NULL DEFAULT false, sample_limit integer NOT NULL DEFAULT 50000,
 environment_id uuid, enabled boolean NOT NULL DEFAULT true, version integer NOT NULL DEFAULT 1,
 last_scrape timestamptz, last_error text NOT NULL DEFAULT '', targets_up integer NOT NULL DEFAULT 0, targets_down integer NOT NULL DEFAULT 0);
CREATE TABLE obs_agent_logs(environment_id uuid PRIMARY KEY, mode text NOT NULL DEFAULT 'errors' CHECK(mode IN ('all','errors','off')),
 sources jsonb NOT NULL DEFAULT '[]', allow_paths text[] NOT NULL DEFAULT '{}', redact boolean NOT NULL DEFAULT true,
 metrics_interval_s integer NOT NULL DEFAULT 15, version integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE obs_rule_groups(id uuid PRIMARY KEY, folder_id uuid, name text NOT NULL, interval_s integer NOT NULL DEFAULT 60, UNIQUE(folder_id, name));
CREATE TABLE obs_rules(id uuid PRIMARY KEY, uid text NOT NULL UNIQUE, group_id uuid NOT NULL REFERENCES obs_rule_groups(id) ON DELETE CASCADE,
 title text NOT NULL, kind text NOT NULL CHECK(kind IN ('alert','record')), queries jsonb NOT NULL, condition text NOT NULL DEFAULT '',
 for_s integer NOT NULL DEFAULT 0, keep_firing_s integer NOT NULL DEFAULT 0, no_data text NOT NULL DEFAULT 'NoData', exec_err text NOT NULL DEFAULT 'Error',
 labels jsonb NOT NULL DEFAULT '{}', annotations jsonb NOT NULL DEFAULT '{}', record jsonb, paused boolean NOT NULL DEFAULT false,
 mute_windows uuid[] NOT NULL DEFAULT '{}', scope jsonb NOT NULL DEFAULT '{}', dashboard_uid text NOT NULL DEFAULT '', panel_id text NOT NULL DEFAULT '',
 slo_id uuid, provisioned_from text NOT NULL DEFAULT '', updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
 version integer NOT NULL DEFAULT 1, last_eval timestamptz, last_error text NOT NULL DEFAULT '', last_duration_ms integer NOT NULL DEFAULT 0);
CREATE TABLE obs_rule_state(rule_id uuid NOT NULL REFERENCES obs_rules(id) ON DELETE CASCADE, fingerprint text NOT NULL, state text NOT NULL,
 labels jsonb NOT NULL, value double precision, started_at timestamptz NOT NULL DEFAULT now(), firing_at timestamptz, last_eval timestamptz NOT NULL DEFAULT now(),
 silenced boolean NOT NULL DEFAULT false, raised boolean NOT NULL DEFAULT false, PRIMARY KEY(rule_id, fingerprint));
CREATE TABLE obs_rule_history(id bigserial PRIMARY KEY, rule_id uuid NOT NULL REFERENCES obs_rules(id) ON DELETE CASCADE, fingerprint text NOT NULL,
 labels jsonb NOT NULL, from_state text NOT NULL, to_state text NOT NULL, value double precision, at timestamptz NOT NULL DEFAULT now());
CREATE INDEX obs_rule_history_at ON obs_rule_history(rule_id, at DESC);
CREATE TABLE obs_silences(id uuid PRIMARY KEY, matchers jsonb NOT NULL, starts_at timestamptz NOT NULL, ends_at timestamptz NOT NULL,
 comment text NOT NULL DEFAULT '', folder_id uuid, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), expired_at timestamptz);
CREATE TABLE obs_slos(id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '', folder_id uuid, sli jsonb NOT NULL,
 target double precision NOT NULL, window_days integer NOT NULL DEFAULT 28, alerting jsonb NOT NULL DEFAULT '{}', labels jsonb NOT NULL DEFAULT '{}',
 created_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1);
CREATE TABLE obs_correlations(id uuid PRIMARY KEY, source_uid text NOT NULL, label text NOT NULL, description text NOT NULL DEFAULT '',
 target jsonb NOT NULL, transform jsonb NOT NULL DEFAULT '[]', field text NOT NULL DEFAULT '', version integer NOT NULL DEFAULT 1);
CREATE TABLE obs_annotations(id bigserial PRIMARY KEY, dashboard_id uuid, panel_id text NOT NULL DEFAULT '', time_ms bigint NOT NULL, time_end_ms bigint,
 tags text[] NOT NULL DEFAULT '{}', text text NOT NULL DEFAULT '', environment_id uuid, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX obs_annotations_time ON obs_annotations(time_ms DESC);
CREATE TABLE obs_query_history(id bigserial PRIMARY KEY, user_id text NOT NULL, datasource_uid text NOT NULL, queries jsonb NOT NULL,
 starred boolean NOT NULL DEFAULT false, comment text NOT NULL DEFAULT '', at timestamptz NOT NULL DEFAULT now());
CREATE INDEX obs_query_history_user ON obs_query_history(user_id, at DESC);
CREATE TABLE obs_snapshots(id uuid PRIMARY KEY, key_digest bytea NOT NULL UNIQUE, name text NOT NULL, dashboard jsonb NOT NULL, frames bytea NOT NULL,
 created_by text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL);
CREATE TABLE obs_reports(id uuid PRIMARY KEY, dashboard_id uuid NOT NULL, name text NOT NULL, schedule text NOT NULL, recipients jsonb NOT NULL,
 panels_csv text[] NOT NULL DEFAULT '{}', range text NOT NULL DEFAULT '24h', enabled boolean NOT NULL DEFAULT true, created_by text NOT NULL,
 last_run timestamptz, last_error text NOT NULL DEFAULT '', version integer NOT NULL DEFAULT 1);
CREATE TABLE obs_migrations(id uuid PRIMARY KEY, source_url text NOT NULL, sealed text NOT NULL DEFAULT '', allow_private boolean NOT NULL DEFAULT false,
 state text NOT NULL DEFAULT 'planned', plan jsonb NOT NULL DEFAULT '{}', report jsonb NOT NULL DEFAULT '{}', created_by text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());`,
	// Tokens WeManageIt issues itself, such as a collector add-on's
	// ("addon:<deployment>"; "addon:" while it is being installed).
	`ALTER TABLE obs_ingest_tokens ADD COLUMN managed_by text NOT NULL DEFAULT ''`,
	// Profile Targets: Go pprof endpoints the Alloy Gateway scrapes.
	`CREATE TABLE obs_profile_targets(id uuid PRIMARY KEY, service text NOT NULL, url text NOT NULL, environment_id uuid,
 enabled boolean NOT NULL DEFAULT true, created_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1)`,
	// Ingest sources: push protocols beyond OTLP and remote write (Loki,
	// InfluxDB, bulk, HTTP endpoints) and the gateway's StatsD and Graphite
	// listener definitions, each bound to an ingest token.
	`CREATE TABLE obs_ingest_sources(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, protocol text NOT NULL, slug text UNIQUE,
 token_id uuid NOT NULL REFERENCES obs_ingest_tokens(id), enabled boolean NOT NULL DEFAULT true, config jsonb NOT NULL DEFAULT '{}',
 relabel jsonb NOT NULL DEFAULT '[]', max_body_bytes integer NOT NULL DEFAULT 0, bytes_per_s integer NOT NULL DEFAULT 0,
 signing_secret text NOT NULL DEFAULT '', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1);
CREATE UNIQUE INDEX obs_ingest_sources_token ON obs_ingest_sources(token_id, protocol) WHERE protocol <> 'http';`,
	// O18: the query library.
	`CREATE TABLE obs_saved_queries(id uuid PRIMARY KEY, owner_id text NOT NULL, title text NOT NULL, description text NOT NULL DEFAULT '',
 datasource_uid text NOT NULL, datasource_type text NOT NULL DEFAULT '', queries jsonb NOT NULL, tags text[] NOT NULL DEFAULT '{}',
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1);
CREATE INDEX obs_saved_queries_owner ON obs_saved_queries(owner_id);
CREATE TABLE obs_saved_query_shares(query_id uuid NOT NULL REFERENCES obs_saved_queries(id) ON DELETE CASCADE, principal text NOT NULL,
 can_edit boolean NOT NULL DEFAULT false, PRIMARY KEY(query_id, principal));
CREATE INDEX obs_saved_query_shares_principal ON obs_saved_query_shares(principal);`,
	// O20: public dashboard links. The key is kept only as a digest; scope
	// is the sharer's reach when the link was made.
	`CREATE TABLE obs_public_dashboards(id uuid PRIMARY KEY, key_digest bytea NOT NULL UNIQUE, dashboard_id uuid NOT NULL,
 created_by text NOT NULL, created_by_name text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz,
 revoked_at timestamptz, revoked_by text NOT NULL DEFAULT '', scope jsonb NOT NULL, variables jsonb NOT NULL DEFAULT '{}',
 max_range_s integer NOT NULL, default_range_s integer NOT NULL, refresh_s integer NOT NULL DEFAULT 0,
 views bigint NOT NULL DEFAULT 0, last_view_at timestamptz);
CREATE INDEX obs_public_dashboards_dashboard ON obs_public_dashboards(dashboard_id);`,
	// O20: notification policies (one tree) and time intervals.
	`CREATE TABLE obs_time_intervals(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, intervals jsonb NOT NULL DEFAULT '[]',
 provisioned_from text NOT NULL DEFAULT '', version integer NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE obs_notification_policies(id integer PRIMARY KEY CHECK(id = 1), tree jsonb NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '', provisioned_from text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());`,
	// Host collectors: which ones a server's agent runs (hostcollect.go).
	`CREATE TABLE obs_host_collectors(environment_id uuid PRIMARY KEY, collectors jsonb NOT NULL DEFAULT '[]', cpu_percent integer NOT NULL DEFAULT 5,
 certificate_paths text[] NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());`,
	// Error budgets: what an SLO is about (spec), the reach its editor had
	// (scope), its events in buckets, what is left out of them, and the
	// times its budget was spent.
	`ALTER TABLE obs_slos ADD COLUMN spec jsonb NOT NULL DEFAULT '{}',ADD COLUMN scope jsonb,ADD COLUMN collected_to timestamptz,
 ADD COLUMN standing jsonb,ADD COLUMN collect_error text NOT NULL DEFAULT '';
CREATE TABLE obs_slo_buckets(slo_id uuid NOT NULL REFERENCES obs_slos(id) ON DELETE CASCADE, at timestamptz NOT NULL,
 good double precision NOT NULL DEFAULT 0, total double precision NOT NULL DEFAULT 0, x_good double precision NOT NULL DEFAULT 0, x_total double precision NOT NULL DEFAULT 0,
 merged boolean NOT NULL DEFAULT false, PRIMARY KEY(slo_id, at));
CREATE INDEX obs_slo_buckets_at ON obs_slo_buckets USING brin(at);
CREATE TABLE obs_slo_exclusions(id uuid PRIMARY KEY, slo_id uuid NOT NULL REFERENCES obs_slos(id) ON DELETE CASCADE, incident_id uuid,
 title text NOT NULL DEFAULT '', reason text NOT NULL, starts_at timestamptz NOT NULL, ends_at timestamptz,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX obs_slo_exclusions_slo ON obs_slo_exclusions(slo_id, starts_at);
CREATE UNIQUE INDEX obs_slo_exclusions_incident ON obs_slo_exclusions(slo_id, incident_id) WHERE incident_id IS NOT NULL;
CREATE TABLE obs_slo_breaches(id bigserial PRIMARY KEY, slo_id uuid NOT NULL REFERENCES obs_slos(id) ON DELETE CASCADE,
 started_at timestamptz NOT NULL, ended_at timestamptz, worst double precision NOT NULL);
CREATE UNIQUE INDEX obs_slo_breaches_open ON obs_slo_breaches(slo_id) WHERE ended_at IS NULL;
CREATE INDEX obs_slo_breaches_slo ON obs_slo_breaches(slo_id, started_at DESC);`,
	// Subscriptions to message brokers (subscriptions.go).
	`CREATE TABLE obs_subscriptions(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, kind text NOT NULL CHECK(kind IN ('mqtt','kafka','nats')),
 broker jsonb NOT NULL DEFAULT '{}', sealed jsonb NOT NULL DEFAULT '{}', run_as text NOT NULL DEFAULT '', topics jsonb NOT NULL DEFAULT '[]',
 config jsonb NOT NULL DEFAULT '{}', relabel jsonb NOT NULL DEFAULT '[]', environment_id uuid, enabled boolean NOT NULL DEFAULT true,
 status jsonb NOT NULL DEFAULT '{}', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1);`,
	`CREATE TABLE obs_snmp_devices(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, address text NOT NULL, reader text NOT NULL CHECK(reader IN ('core','agent')),
 agent_server uuid, sign_in jsonb NOT NULL DEFAULT '{}', sealed jsonb NOT NULL DEFAULT '{}', groups text[] NOT NULL DEFAULT '{}', oids jsonb NOT NULL DEFAULT '[]',
 interval_s integer NOT NULL DEFAULT 60, allow_private boolean NOT NULL DEFAULT false, environment_id uuid, enabled boolean NOT NULL DEFAULT true,
 status jsonb NOT NULL DEFAULT '{}', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1);
CREATE INDEX obs_snmp_devices_agent ON obs_snmp_devices(agent_server) WHERE agent_server IS NOT NULL;`,
}

// migrate applies the module's migrations.
func migrate(ctx context.Context, db *pgxpool.Pool) error {
	for i, sql := range migrations {
		version := i + 1
		tx, err := db.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.observability.schema'))`); err != nil {
			tx.Rollback(ctx)
			return err
		}
		var applied bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='observability' AND version=$1)`, version).Scan(&applied); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if !applied {
			if _, err := tx.Exec(ctx, sql); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("observability migration %d: %w", version, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO module_migrations VALUES('observability',$1)`, version); err != nil {
				tx.Rollback(ctx)
				return err
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}
