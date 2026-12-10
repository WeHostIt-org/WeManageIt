// History: a database's recorded samples from Observe's metrics store
// (wmi_postgres_* and wmi_valkey_*), with each chart opening in Explore.
// Reads through Observe's query API and draws with its panels; nothing
// here changes Observe (docs/DATABASES.md#history).
import { useEffect, useState } from "react";
import { ExternalLink } from "lucide-react";
import { Empty, ErrorBox } from "../../components/ui";
import { Panel } from "../../components/workspace";
import {
  UID,
  exploreHash,
  runQuery,
  type Range,
  type Target,
} from "../observe/pages/api";
import { TimePicker, Viz } from "../observe/pages/common";
import type { Frame } from "../observe/lib/frames";
import type { Engine } from "./model";

type Chart = {
  id: string;
  title: string;
  unit: string;
  exprs: [string, string][];
};

/** historyCharts are the charts of an engine for one database. */
export function historyCharts(engine: Engine, id: string): Chart[] {
  const sel = `{database_id="${id}"}`;
  if (engine === "postgres") {
    const m = (n: string) => `wmi_postgres_${n}${sel}`;
    return [
      {
        id: "connections",
        title: "Connections",
        unit: "short",
        exprs: [
          ["Active", m("active")],
          ["Idle", m("idle")],
          ["Idle In Transaction", m("idle_in_transaction")],
          ["max_connections", m("max_connections")],
        ],
      },
      {
        id: "tps",
        title: "Transactions Per Second",
        unit: "short",
        exprs: [["Transactions", m("transactions_per_second")]],
      },
      {
        id: "rows",
        title: "Rows Per Second",
        unit: "short",
        exprs: [
          ["Inserted", m("tup_inserted_per_second")],
          ["Updated", m("tup_updated_per_second")],
          ["Deleted", m("tup_deleted_per_second")],
        ],
      },
      {
        id: "cache",
        title: "Cache Hit Ratio",
        unit: "percentunit",
        exprs: [["Cache hits", m("cache_hit_ratio")]],
      },
      {
        id: "waits",
        title: "Idle Transactions And Lock Waits",
        unit: "s",
        exprs: [
          [
            "Oldest idle in transaction",
            m("oldest_idle_in_transaction_seconds"),
          ],
          ["Oldest lock wait", m("oldest_lock_wait_seconds")],
        ],
      },
      {
        id: "replication",
        title: "Replication Lag",
        unit: "bytes",
        exprs: [["Furthest standby", m("replication_lag_bytes")]],
      },
      {
        id: "size",
        title: "Database Size",
        unit: "bytes",
        exprs: [["Size", m("database_size_bytes")]],
      },
    ];
  }
  const m = (n: string) => `wmi_valkey_${n}${sel}`;
  return [
    {
      id: "memory",
      title: "Memory",
      unit: "bytes",
      exprs: [
        ["Used", m("used_memory")],
        ["maxmemory", `${m("maxmemory")} > 0`],
      ],
    },
    {
      id: "ops",
      title: "Operations Per Second",
      unit: "short",
      exprs: [["Commands", m("total_commands_processed_per_second")]],
    },
    {
      id: "network",
      title: "Network In And Out",
      unit: "Bps",
      exprs: [
        ["In", m("total_net_input_bytes_per_second")],
        ["Out", m("total_net_output_bytes_per_second")],
      ],
    },
    {
      id: "hits",
      title: "Hit Ratio",
      unit: "percentunit",
      exprs: [["Hits", m("hit_ratio")]],
    },
    {
      id: "evictions",
      title: "Evictions And Rejected Writes",
      unit: "short",
      exprs: [
        ["Evicted keys", m("evicted_keys_per_second")],
        ["Rejected writes", m("oom_rejections_per_second")],
      ],
    },
    {
      id: "clients",
      title: "Clients",
      unit: "short",
      exprs: [
        ["Connected", m("connected_clients")],
        ["Blocked", m("blocked_clients")],
      ],
    },
  ];
}

const targets = (c: Chart): Target[] =>
  c.exprs.map(([legend, expr], n) => ({
    refId: String.fromCharCode(65 + n),
    datasource: { uid: UID.metrics, type: "prometheus" },
    expr,
    legendFormat: legend,
  }));

export function DatabaseHistory({
  id,
  engine,
}: {
  id: string;
  engine: Engine;
}) {
  const charts = historyCharts(engine, id);
  const [range, setRange] = useState<Range>({ from: "now-24h", to: "now" }),
    [frames, setFrames] = useState<Record<string, Frame[]> | null>(null),
    [errors, setErrors] = useState<Record<string, string>>({}),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [tick, setTick] = useState(0);
  useEffect(() => {
    const ctl = new AbortController();
    setBusy(true);
    setError("");
    runQuery(
      {
        from: range.from,
        to: range.to,
        panels: charts.map((c) => ({
          id: c.id,
          queries: targets(c),
          maxDataPoints: 400,
        })),
      },
      ctl.signal,
    )
      .then((res) => {
        const f: Record<string, Frame[]> = {},
          e: Record<string, string> = {};
        for (const c of charts) {
          const results = res.panels?.[c.id]?.results ?? {};
          f[c.id] = Object.values(results).flatMap((r) => r.frames ?? []);
          const failed = Object.values(results).find((r) => r.error);
          if (failed?.error) e[c.id] = failed.error;
        }
        setFrames(f);
        setErrors(e);
      })
      .catch((err: unknown) => {
        if (!ctl.signal.aborted)
          setError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (!ctl.signal.aborted) setBusy(false);
      });
    return () => ctl.abort();
    // charts derive from id and engine.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id, engine, range.from, range.to, tick]);

  const empty =
    frames !== null &&
    Object.values(errors).length === 0 &&
    charts.every((c) =>
      (frames[c.id] ?? []).every(
        (fr) => (fr.fields[0]?.values.length ?? 0) === 0,
      ),
    );
  return (
    <>
      <div className="db-history-bar">
        <TimePicker
          value={range}
          onChange={setRange}
          onRefresh={() => setTick(tick + 1)}
          busy={busy}
        />
        <p className="help-text">
          Recorded at the background interval from the Core that samples this
          database, and kept as long as Observe keeps metrics (Telemetry
          Storage). Charts also show on the PostgreSQL and Valkey starter
          dashboards.
        </p>
      </div>
      <ErrorBox error={error} />
      {empty ? (
        <Empty title="No History Yet">
          Samples are recorded while this database is monitored in the
          background. The first appear within one background interval.
        </Empty>
      ) : (
        <div className="db-history">
          {charts.map((c) => (
            <Panel
              key={c.id}
              title={c.title}
              action={
                <a
                  className="button"
                  href={exploreHash({
                    ds: UID.metrics,
                    queries: targets(c),
                    range,
                  })}
                >
                  <ExternalLink size={16} aria-hidden="true" />
                  Open In Explore
                  <span className="sr-only">: {c.title}</span>
                </a>
              }
            >
              <Viz
                type="timeseries"
                title={c.title}
                frames={frames?.[c.id] ?? []}
                range={range}
                height={220}
                loading={busy && frames === null}
                error={errors[c.id]}
                onRange={setRange}
                fieldConfig={{ defaults: { unit: c.unit }, overrides: [] }}
                options={{
                  legend: { displayMode: "list", placement: "bottom" },
                  tooltip: { mode: "multi" },
                }}
              />
            </Panel>
          ))}
        </div>
      )}
    </>
  );
}
