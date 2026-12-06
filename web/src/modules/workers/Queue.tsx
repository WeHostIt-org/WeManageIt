import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, TableWrap } from "../../components/ui";
import {
  MetricStrip,
  Panel,
  Status,
  type Metric,
} from "../../components/workspace";
import LineChart, { type Series } from "../../components/LineChart";
import { poll } from "../../lib/poll";

type Pool = {
  name: string;
  kind: "core" | "group";
  tags: string[];
  pending: number;
  oldestSeconds: number;
  running: number;
  slots: number;
  workers: number;
  lost: number;
  paused?: boolean;
  dedicated?: string;
};
type Delay = {
  at: string;
  where: "core" | "workers";
  started: number;
  p50: number;
  p95: number;
  max: number;
};
type Queue = {
  at: string;
  waiting: number;
  waitingSeconds: number;
  pools: Pool[];
  tags: { tag: string; pending: number; oldestSeconds: number }[];
  unserved: string[];
  delay: Delay[];
};
type History = {
  range: string;
  bucketSeconds: number;
  from: string;
  to: string;
  pools: {
    name: string;
    points: {
      at: string;
      pending: number;
      running: number;
      slots: number;
      oldestSeconds: number;
    }[];
  }[];
  delay: Delay[];
};

const ranges = ["1h", "6h", "24h", "7d", "30d"] as const;
type Range = (typeof ranges)[number];
const rangeWords: Record<Range, string> = {
  "1h": "the last hour",
  "6h": "the last 6 hours",
  "24h": "the last 24 hours",
  "7d": "the last 7 days",
  "30d": "the last 30 days",
};

// seconds says a wait in the largest unit that keeps it readable.
export function seconds(s: number) {
  if (!Number.isFinite(s) || s < 0) return "Unknown";
  if (s < 1) return "under 1 s";
  if (s < 90) return Math.round(s) + " s";
  if (s < 5400) return Math.round(s / 60) + " min";
  if (s < 172800) return (s / 3600).toFixed(s < 36000 ? 1 : 0) + " h";
  return Math.round(s / 86400) + " d";
}

const tagName = (t: string) => (t === "" ? "untagged" : t);

// QueuePanel shows the execution queue: what waits, for how long, and how
// much of each pool's concurrency is in use, now and over a range.
export function QueuePanel() {
  const [q, setQ] = useState<Queue | null>(null),
    [h, setH] = useState<History | null>(null),
    [range, setRange] = useState<Range>("24h"),
    [error, setError] = useState("");
  useEffect(() => {
    const load = () =>
      api<Queue>("/queue")
        .then((v) => {
          setQ(v);
          setError("");
        })
        .catch((e) => setError(message(e)));
    void load();
    return poll(load, 5000);
  }, []);
  useEffect(() => {
    setH(null);
    const load = () =>
      api<History>("/queue/history?range=" + range)
        .then(setH)
        .catch((e) => setError(message(e)));
    void load();
    return poll(load, 60000);
  }, [range]);
  if (!q)
    return (
      <Panel title="Queue and Concurrency">
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" />
        )}
      </Panel>
    );
  const core = q.pools.find((p) => p.kind === "core"),
    groups = q.pools.filter((p) => p.kind === "group"),
    workerRunning = groups.reduce((n, p) => n + p.running, 0),
    workerSlots = groups.reduce((n, p) => n + p.slots, 0),
    hour = (where: Delay["where"]) => q.delay.find((d) => d.where === where);
  const delayDetail = (where: Delay["where"]) => {
    const d = hour(where);
    return d
      ? `p95, last hour · p50 ${seconds(d.p50)}`
      : "Nothing started in the last hour";
  };
  const metrics: Metric[] = [
    {
      label: "Waiting now",
      value: q.waiting,
      detail: q.waiting
        ? `Oldest ${seconds(q.waitingSeconds)}`
        : "Nothing waiting",
    },
    {
      label: "Core start delay",
      value: hour("core") ? seconds(hour("core")!.p95) : "None",
      detail: delayDetail("core"),
    },
    {
      label: "Worker start delay",
      value: hour("workers") ? seconds(hour("workers")!.p95) : "None",
      detail: delayDetail("workers"),
    },
    {
      label: "Core slots",
      value: core ? `${core.running} of ${core.slots}` : "Unknown",
      detail: core?.paused ? "Executions are paused" : "Shared slots",
    },
    {
      label: "Worker slots",
      value: groups.length ? `${workerRunning} of ${workerSlots}` : "No groups",
      detail: groups.length
        ? `${groups.reduce((n, p) => n + p.workers, 0)} live workers`
        : undefined,
    },
  ];
  // Charts sum the pools; each pool's own numbers are in the table.
  const sum = (key: "pending" | "running" | "slots"): Series["points"] => {
    if (!h) return [];
    const at = new Map<string, number>();
    for (const p of h.pools)
      for (const pt of p.points) at.set(pt.at, (at.get(pt.at) ?? 0) + pt[key]);
    return [...at.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([t, v]) => ({ at: t, value: v }));
  };
  const delays = (where: Delay["where"]): Series["points"] =>
    (h?.delay ?? [])
      .filter((d) => d.where === where)
      .map((d) => ({ at: d.at, value: d.p95 }));
  return (
    <Panel
      title="Queue and Concurrency"
      className="queue-panel"
      action={
        <div className="st-range" role="group" aria-label="History range">
          {ranges.map((r) => (
            <button
              key={r}
              type="button"
              aria-pressed={r === range}
              onClick={() => setRange(r)}
            >
              {r}
            </button>
          ))}
        </div>
      }
    >
      <ErrorBox error={error} />
      <MetricStrip label="Execution queue now" items={metrics} />
      {q.unserved.length > 0 && (
        <p className="queue-unserved">
          <Status tone="warn">
            No pool runs {q.unserved.map(tagName).join(", ")}: their executions
            wait until a worker group has the tag, or Core runs it (Settings ›
            Executions)
          </Status>
        </p>
      )}
      <TableWrap className="flush">
        <table>
          <thead>
            <tr>
              <th scope="col">Pool</th>
              <th scope="col">Tags</th>
              <th scope="col" className="num">
                Waiting
              </th>
              <th scope="col" className="num">
                Oldest wait
              </th>
              <th scope="col" className="num">
                Running
              </th>
              <th scope="col">Workers</th>
            </tr>
          </thead>
          <tbody>
            {q.pools.map((p) => (
              <tr key={p.kind + p.name}>
                <th scope="row">
                  {p.kind === "core" ? "Core" : p.name}
                  {p.dedicated && <small>Dedicated to one Action</small>}
                </th>
                <td>{p.tags.map(tagName).join(", ") || "—"}</td>
                <td className="num">{p.pending}</td>
                <td className="num">
                  {p.pending ? seconds(p.oldestSeconds) : "—"}
                </td>
                <td className="num">
                  {p.running} of {p.slots}
                  {p.slots > 0 && p.running >= p.slots && (
                    <small>Every slot is in use</small>
                  )}
                </td>
                <td>
                  {p.kind === "core" ? (
                    p.paused ? (
                      <Status tone="warn">Paused</Status>
                    ) : (
                      <Status tone="good">Running</Status>
                    )
                  ) : p.workers === 0 ? (
                    <Status tone="bad">No live workers</Status>
                  ) : (
                    <>
                      {p.workers} live
                      {p.lost > 0 && <small>{p.lost} lost</small>}
                    </>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {h ? (
        <div className="queue-charts">
          <figure>
            <figcaption>Start delay (p95)</figcaption>
            <LineChart
              series={[
                { label: "Core", points: delays("core") },
                { label: "Workers", points: delays("workers") },
              ]}
              unit=" s"
              max={10}
              label={`95th percentile start delay over ${rangeWords[range]}`}
              from={h.from}
              to={h.to}
            />
          </figure>
          <figure>
            <figcaption>Concurrency, all pools</figcaption>
            <LineChart
              series={[
                { label: "Running (peak)", points: sum("running") },
                { label: "Slots", points: sum("slots") },
              ]}
              unit=""
              max={0}
              label={`Executions running and slots over ${rangeWords[range]}`}
              from={h.from}
              to={h.to}
            />
          </figure>
          <figure>
            <figcaption>Waiting, all pools</figcaption>
            <LineChart
              series={[{ label: "Waiting", points: sum("pending") }]}
              unit=""
              max={0}
              label={`Executions waiting over ${rangeWords[range]}`}
              from={h.from}
              to={h.to}
            />
          </figure>
        </div>
      ) : (
        <p className="chart-empty">Loading history…</p>
      )}
    </Panel>
  );
}
