// A tenant's Metrics page: what its own containers use, from the metrics the
// provider's servers already collect (GET /api/tenant/metrics).
import { ExportLink } from "./telemetry";
import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import LineChart from "../../components/LineChart";
import { Empty, ErrorBox, Field } from "../../components/ui";
import { busiest, metricCharts, type TenantSeries } from "./metricsModel";
import type { TenantServer } from "./workloads";

const hours = [
  [1, "Last Hour"],
  [6, "Last 6 Hours"],
  [24, "Last 24 Hours"],
  [168, "Last 7 Days"],
] as const;

type Loaded = { from: number; to: number; charts: TenantSeries[][] };

export function MetricsPanel({ tenantId }: { tenantId: number }) {
  const [servers, setServers] = useState<TenantServer[]>([]),
    [server, setServer] = useState(""),
    [range, setRange] = useState(6),
    [data, setData] = useState<Loaded | null>(null),
    [error, setError] = useState(""),
    [round, setRound] = useState(0),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    // The page works without the names; the servers may be hidden from a
    // role that sees metrics.
    api<TenantServer[]>("/tenant/servers")
      .then(setServers)
      .catch(() => undefined);
  }, []);
  useEffect(() => {
    let live = true;
    const to = Date.now(),
      from = to - range * 3_600_000;
    setBusy(true);
    Promise.all(
      metricCharts.map((c) =>
        api<{ series: TenantSeries[] }>(
          "/tenant/metrics?" +
            new URLSearchParams({ query: c.query, from: `now-${range}h` }),
        ),
      ),
    )
      .then((all) => {
        if (!live) return;
        setData({ from, to, charts: all.map((a) => a.series) });
        setError("");
      })
      .catch((e) => live && setError(message(e)))
      .finally(() => live && setBusy(false));
    return () => {
      live = false;
    };
  }, [range, round]);
  const nameOf = (id: string) =>
    servers.find((s) => s.id === id)?.name ?? "another server";
  const empty = data?.charts.every((c) => c.length === 0);
  return (
    <>
      <div className="tenancy-metrics-bar">
        <p className="help-text">
          Your own containers only. The five busiest are drawn.
        </p>
        <Field label="Server">
          <select value={server} onChange={(e) => setServer(e.target.value)}>
            <option value="">All Servers</option>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Range">
          <select
            value={range}
            onChange={(e) => setRange(Number(e.target.value))}
          >
            {hours.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        </Field>
        <button
          type="button"
          disabled={busy}
          onClick={() => setRound(round + 1)}
        >
          <RefreshCw size={16} aria-hidden="true" /> Refresh
        </button>
        <ExportLink signal="metrics" from={`now-${range}h`} server={server} />
      </div>
      <ErrorBox error={error} />
      {!data ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : empty ? (
        <section className="panel tenancy-panel">
          <Empty title="No Metrics">
            None of your containers ran in this range, or your provider has not
            turned on metric collection.
          </Empty>
        </section>
      ) : (
        <div className="tenancy-metrics">
          {metricCharts.map((c, i) => {
            const got = busiest(data.charts[i], tenantId, server, nameOf);
            return (
              <section
                key={c.id}
                className="panel tenancy-panel"
                aria-labelledby={"metric-" + c.id}
              >
                <h2 id={"metric-" + c.id}>{c.title}</h2>
                {/* Always shown: the unit is part of the reading, and so is
                    what the chart leaves out. */}
                <p className="muted">
                  {c.detail}
                  {got.left > 0 &&
                    `. ${got.left.toLocaleString()} quieter ${got.left === 1 ? "container is" : "containers are"} not drawn.`}
                </p>
                {got.series.length ? (
                  <LineChart
                    series={got.series}
                    unit={c.unit}
                    max={0}
                    label={c.title}
                    from={data.from}
                    to={data.to}
                  />
                ) : (
                  <p className="muted">Nothing on this server in this range.</p>
                )}
              </section>
            );
          })}
        </div>
      )}
    </>
  );
}
