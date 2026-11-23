import { LoadingPlaceholder } from "../../../components/Skeleton";
// Metrics browser (#observe/metrics): search metric names, read what is
// known about one, and see it broken down by its labels as small
// multiples. Administrators also see cardinality.
import { useEffect, useMemo, useState } from "react";
import { Telescope } from "lucide-react";
import { api, message, type User } from "../../../lib/api";
import { ErrorBox } from "../../../components/ui";
import { Panel, ResourceHeader, Status } from "../../../components/workspace";
import {
  framesOf,
  loadSources,
  metadata,
  openExplore,
  runQuery,
  type QueryResponse,
  type Range,
} from "./api";
import { TimePicker, useLoad, Viz } from "./common";

type Cardinality = {
  metrics: { name: string; series: number }[] | null;
  labels: { name: string; values: number }[] | null;
};

const counterLike = (m: string) => /_(total|count|sum|bucket)$/.test(m);

export default function MetricsBrowser({ user }: { user: User }) {
  const admin = user.role === "admin";
  const sources = useLoad(loadSources, [], {
    keys: ["api:/observe/datasources", "api:/observe/storage"],
  });
  const metricSources = (sources.data ?? []).filter(
    (s) => s.queryLanguage === "promql",
  );
  const [uid, setUid] = useState("wmi-metrics");
  const [search, setSearch] = useState("");
  const [names, setNames] = useState<string[] | null>(null);
  const [error, setError] = useState("");
  const [metric, setMetric] = useState("");
  const [range, setRange] = useState<Range>({ from: "now-1h", to: "now" });
  useEffect(() => {
    if (metricSources.length && !metricSources.some((s) => s.uid === uid))
      setUid(metricSources[0].uid);
  }, [sources.data]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    setNames(null);
    metadata(uid, "metrics")
      .then(setNames)
      .catch((e) => setError(message(e)));
  }, [uid]);
  const shown = useMemo(
    () =>
      (names ?? []).filter(
        (n) => !search || n.toLowerCase().includes(search.toLowerCase()),
      ),
    [names, search],
  );
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Metrics Browser" }]}
        title="Metrics Browser"
        meta="Find a metric, see its labels and how it breaks down"
        actions={<TimePicker value={range} onChange={setRange} />}
      />
      <ErrorBox error={error || sources.error} />
      <div className="ox-two">
        <Panel
          title="Metrics"
          meta={names ? `${shown.length} of ${names.length}` : undefined}
          action={
            metricSources.length > 1 ? (
              <select
                aria-label="Data source"
                value={uid}
                onChange={(e) => setUid(e.target.value)}
              >
                {metricSources.map((s) => (
                  <option key={s.uid} value={s.uid}>
                    {s.name}
                  </option>
                ))}
              </select>
            ) : undefined
          }
        >
          <label className="ox-search">
            <span>Search metrics</span>
            <input
              type="search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="node_cpu"
            />
          </label>
          {!names && <LoadingPlaceholder label="Loading metric names…" />}
          {names && shown.length === 0 && (
            <p className="muted">No metric matches.</p>
          )}
          <ul className="ox-namelist">
            {shown.slice(0, 500).map((n) => (
              <li key={n}>
                <button
                  type="button"
                  aria-current={n === metric ? "true" : undefined}
                  onClick={() => setMetric(n)}
                >
                  {n}
                </button>
              </li>
            ))}
          </ul>
          {shown.length > 500 && (
            <p className="muted ox-small">
              The first 500 are listed; search to narrow.
            </p>
          )}
        </Panel>
        <div className="ox-stack">
          {metric ? (
            <MetricDetail
              uid={uid}
              metric={metric}
              range={range}
              onRange={setRange}
            />
          ) : (
            <Panel title="Choose a Metric">
              <p className="muted">
                Pick a metric on the left to see its labels and breakdowns.
              </p>
            </Panel>
          )}
          {admin && <CardinalityPanel metric={metric} onPick={setMetric} />}
        </div>
      </div>
    </div>
  );
}

function MetricDetail({
  uid,
  metric,
  range,
  onRange,
}: {
  uid: string;
  metric: string;
  range: Range;
  onRange: (r: Range) => void;
}) {
  const [labels, setLabels] = useState<string[]>([]);
  const [counts, setCounts] = useState<Record<string, number>>({});
  const [overall, setOverall] = useState<QueryResponse | null>(null);
  const [breakdowns, setBreakdowns] = useState<QueryResponse | null>(null);
  const [error, setError] = useState("");
  const rate = counterLike(metric);
  const base = rate ? `rate(${metric}[5m])` : metric;
  useEffect(() => {
    setLabels([]);
    setCounts({});
    setOverall(null);
    setBreakdowns(null);
    setError("");
    metadata(uid, "labels", { match: metric })
      .then(async (ls) => {
        const useful = ls.filter((l) => l !== "__name__");
        const values = await Promise.all(
          useful.map((l) =>
            metadata(uid, "values", { label: l, match: metric }).then(
              (v) => [l, v.length] as const,
            ),
          ),
        );
        const c = Object.fromEntries(values);
        setCounts(c);
        // The labels with a few values break the metric down best.
        setLabels(
          useful
            .filter((l) => c[l] > 1 && c[l] <= 50)
            .sort((a, b) => c[a] - c[b])
            .slice(0, 6),
        );
      })
      .catch((e) => setError(message(e)));
  }, [uid, metric]);
  useEffect(() => {
    runQuery({
      from: range.from,
      to: range.to,
      queries: [
        {
          refId: "A",
          datasource: { uid },
          expr: `sum(${base})`,
          legendFormat: metric,
        },
      ],
    })
      .then(setOverall)
      .catch((e) => setError(message(e)));
  }, [uid, metric, range.from, range.to]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!labels.length) return;
    runQuery({
      from: range.from,
      to: range.to,
      panels: labels.map((l) => ({
        id: l,
        maxDataPoints: 200,
        queries: [
          {
            refId: "A",
            datasource: { uid },
            expr: `topk(8, sum by (${l}) (${base}))`,
            legendFormat: `{{${l}}}`,
          },
        ],
      })),
    })
      .then(setBreakdowns)
      .catch((e) => setError(message(e)));
  }, [labels, range.from, range.to]); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <Panel
      title={metric}
      meta={
        rate ? "Counter: shown as a per-second rate" : "Shown as the raw value"
      }
      action={
        <button
          type="button"
          onClick={() =>
            openExplore({
              ds: uid,
              queries: [{ refId: "A", datasource: { uid }, expr: base }],
              range,
            })
          }
        >
          <Telescope size={16} aria-hidden="true" /> Open in Explore
        </button>
      }
    >
      <ErrorBox error={error} />
      <dl className="facts">
        <div>
          <dt>Type</dt>
          <dd>
            {/_bucket$/.test(metric)
              ? "Histogram bucket"
              : /_total$/.test(metric)
                ? "Counter"
                : /_(count|sum)$/.test(metric)
                  ? "Summary or histogram part"
                  : "Unknown (likely a gauge)"}
          </dd>
        </div>
        <div>
          <dt>Labels</dt>
          <dd>
            {Object.keys(counts).length
              ? Object.entries(counts)
                  .map(([k, v]) => `${k} (${v})`)
                  .join(", ")
              : "Unknown"}
          </dd>
        </div>
      </dl>
      <Viz
        type="timeseries"
        title={`${metric} Overall`}
        frames={framesOf(overall)}
        range={range}
        height={220}
        onRange={onRange}
      />
      {labels.length > 0 && <h3 className="ox-sub">By Label</h3>}
      <div className="ox-multiples">
        {labels.map((l) => {
          const p = breakdowns?.panels?.[l];
          const frames = p
            ? Object.values(p.results).flatMap((r) => r.frames)
            : [];
          const err = p
            ? Object.values(p.results).find((r) => r.error)?.error
            : undefined;
          return (
            <figure key={l} className="ox-multiple">
              <figcaption>
                By {l} <span className="muted">({counts[l]} values)</span>
              </figcaption>
              <Viz
                type="timeseries"
                title={`${metric} by ${l}`}
                frames={frames}
                range={range}
                height={160}
                loading={!breakdowns}
                error={err}
                options={{
                  legend: { displayMode: "list", placement: "bottom" },
                }}
              />
            </figure>
          );
        })}
      </div>
      {labels.length === 0 && Object.keys(counts).length > 0 && (
        <p className="muted">
          No label has between 2 and 50 values to break down by.
        </p>
      )}
    </Panel>
  );
}

function CardinalityPanel({
  metric,
  onPick,
}: {
  metric: string;
  onPick: (m: string) => void;
}) {
  const c = useLoad(
    () =>
      api<Cardinality>(
        "/observe/cardinality" +
          (metric ? "?metric=" + encodeURIComponent(metric) : ""),
      ),
    [metric],
  );
  return (
    <Panel title="Cardinality" meta="Administrators" flush>
      <ErrorBox error={c.error} />
      {c.loading && !c.data && (
        <p role="status" className="ox-pad">
          Measuring…
        </p>
      )}
      {c.data && (
        <div className="ox-two-tables">
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Series per metric"
          >
            <table className="ox-table">
              <caption className="ox-caption">
                Metrics with the most series
              </caption>
              <thead>
                <tr>
                  <th scope="col">Metric</th>
                  <th scope="col" className="num">
                    Series
                  </th>
                </tr>
              </thead>
              <tbody>
                {(c.data.metrics ?? []).slice(0, 20).map((m) => (
                  <tr key={m.name}>
                    <th scope="row">
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => onPick(m.name)}
                      >
                        {m.name}
                      </button>
                    </th>
                    <td className="num">
                      {(m.series ?? 0).toLocaleString()}{" "}
                      {m.series > 10000 && <Status tone="warn">High</Status>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Values per label"
          >
            <table className="ox-table">
              <caption className="ox-caption">
                Labels {metric ? `of ${metric}` : ""} with the most values
              </caption>
              <thead>
                <tr>
                  <th scope="col">Label</th>
                  <th scope="col" className="num">
                    Values
                  </th>
                </tr>
              </thead>
              <tbody>
                {(c.data.labels ?? []).slice(0, 20).map((l) => (
                  <tr key={l.name}>
                    <th scope="row">{l.name}</th>
                    <td className="num">{(l.values ?? 0).toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </Panel>
  );
}
