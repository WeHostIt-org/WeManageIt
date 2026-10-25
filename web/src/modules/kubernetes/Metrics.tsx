// Metrics: CPU and memory over time for the cluster, a node or a
// namespace, node resources (allocatable, requested, used) and the
// cluster's Prometheus server.
import { useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  bytes,
} from "../../components/workspace";
import LineChart, { type Series } from "../../components/LineChart";
import { Loading, useKube } from "./Dashboard";
import { can, type Me } from "./Access";

type Node = {
  name: string;
  ready: boolean;
  unschedulable: boolean;
  roles: string[];
  conditions: string[];
  taints: string[];
  cpu: number;
  memory: number;
  pods: number;
  podLimit: number;
  requestCpu: number;
  requestMemory: number;
  limitCpu: number;
  limitMemory: number;
  usageCpu: number | null;
  usageMemory: number | null;
};
type Resources = {
  nodes: Node[];
  metrics: string;
  namespaces: {
    name: string;
    pods: number;
    requestCpu: number;
    requestMemory: number;
    usageCpu: number | null;
    usageMemory: number | null;
  }[];
  prometheus: { url: string; hasToken: boolean; hasCA: boolean } | null;
  readAt: string;
};
type MetricSeries = {
  source: string;
  cpu: { at: string; value: number | null }[];
  memory: { at: string; value: number | null }[];
  cpuMax: number;
  memoryMax: number;
  problems: string[];
};

const pct = (part: number | null | undefined, whole: number) =>
  part == null || !whole ? "Unknown" : `${Math.round((part / whole) * 100)}%`;
const cores = (v: number) => `${Math.round(v * 100) / 100}`;

function Charts({
  base,
  scope,
  name,
  range,
  label,
}: {
  base: string;
  scope: string;
  name: string;
  range: string;
  label: string;
}) {
  const s = useKube<MetricSeries>(
    `${base}/metrics?scope=${scope}${name ? "&name=" + encodeURIComponent(name) : ""}&range=${range}`,
    [range],
  );
  if (s.error)
    return (
      <p className="inline-error" role="alert">
        {s.error}
      </p>
    );
  if (!s.data) return <p className="panel-note">Reading {label}…</p>;
  const d = s.data;
  // Every chart spans the chosen range, ending now.
  const span = {
    to: Date.now(),
    from:
      Date.now() -
      ({ "1h": 1, "6h": 6, "24h": 24, "7d": 168 }[range] ?? 1) * 3600_000,
  };
  const asPct = (points: MetricSeries["cpu"], max: number) =>
    points.map((p) => ({
      at: p.at,
      value: p.value == null ? null : max ? (p.value / max) * 100 : p.value,
    }));
  const series: Series[] =
    d.cpuMax && d.memoryMax
      ? [
          { label: "CPU", points: asPct(d.cpu, d.cpuMax) },
          { label: "Memory", points: asPct(d.memory, d.memoryMax) },
        ]
      : [];
  return (
    <>
      {d.problems.map((p) => (
        <p className="notice" role="note" key={p}>
          {p}
        </p>
      ))}
      {series.length > 0 ? (
        <LineChart
          {...span}
          series={series}
          unit="%"
          max={100}
          label={`${label}: CPU and memory as a share of ${scope === "namespace" ? "its quota" : "allocatable resources"}`}
        />
      ) : (
        <div className="workspace-columns">
          <LineChart
            {...span}
            series={[{ label: "CPU", points: d.cpu }]}
            unit=" cores"
            max={Math.max(0.1, ...d.cpu.map((p) => p.value ?? 0))}
            label={`${label}: CPU in cores`}
          />
          <LineChart
            {...span}
            series={[
              {
                label: "Memory",
                points: d.memory.map((p) => ({
                  at: p.at,
                  value: p.value == null ? null : p.value / 2 ** 20,
                })),
              },
            ]}
            unit=" MiB"
            max={Math.max(1, ...d.memory.map((p) => (p.value ?? 0) / 2 ** 20))}
            label={`${label}: memory in MiB`}
          />
        </div>
      )}
      <p className="panel-note">
        {d.source === "prometheus"
          ? "From Prometheus."
          : d.source
            ? "From WeManageIt's minute samples of the Kubernetes Metrics API, kept for 7 days."
            : "No source of usage figures."}
        {series.length > 0 &&
          ` 100% is ${cores(d.cpuMax)} CPUs and ${bytes(d.memoryMax)}.`}
      </p>
    </>
  );
}

function PrometheusPanel({
  base,
  current,
  onSaved,
}: {
  base: string;
  current: Resources["prometheus"];
  onSaved: () => void;
}) {
  const [url, setUrl] = useState(current?.url ?? ""),
    [token, setToken] = useState(""),
    [ca, setCa] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`${base}/prometheus`, "PUT", { url, token, ca });
      setError("");
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title="Prometheus" meta={current ? "Connected" : "Not connected"}>
      <p className="panel-text">
        With Prometheus, charts come from its cAdvisor metrics
        (container_cpu_usage_seconds_total, container_memory_working_set_bytes),
        including pods and longer history. Without it, WeManageIt samples the
        Kubernetes Metrics API every minute.
      </p>
      <form onSubmit={save}>
        <div className="form-grid">
          <Field
            label="Address"
            hint="Such as http://prometheus.monitoring:9090. Empty disconnects it."
          >
            <input
              value={url}
              onChange={(e) => setUrl(e.target.value.trim())}
            />
          </Field>
          <Field
            label="Bearer token"
            hint={
              current?.hasToken ? "Empty keeps the stored token." : "Optional."
            }
          >
            <input
              type="password"
              autoComplete="new-password"
              value={token}
              onChange={(e) => setToken(e.target.value)}
            />
          </Field>
        </div>
        <Field
          label="CA certificate"
          hint="Optional PEM, for a private certificate authority."
        >
          <textarea
            rows={2}
            value={ca}
            spellCheck={false}
            onChange={(e) => setCa(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="submit" disabled={busy}>
            {url ? "Check and Save" : "Disconnect"}
          </button>
        </div>
      </form>
    </Panel>
  );
}

export function MetricsTab({
  cluster,
  me,
  generation,
}: {
  cluster: string;
  me: Me | undefined;
  generation: number;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const res = useKube<Resources>(`${base}/resources`, [generation]);
  const [range, setRange] = useState("1h"),
    [focus, setFocus] = useState<{
      scope: "cluster" | "node" | "namespace";
      name: string;
    }>({ scope: "cluster", name: "" });
  const wide = can(me, "read");
  const scope =
    !wide && focus.scope === "cluster"
      ? {
          scope: "namespace" as const,
          name: res.data?.namespaces[0]?.name ?? "",
        }
      : focus;
  const totals = res.data?.nodes.reduce(
    (t, n) => ({
      cpu: t.cpu + n.cpu,
      memory: t.memory + n.memory,
      req: t.req + n.requestCpu,
      reqMem: t.reqMem + n.requestMemory,
      use: n.usageCpu == null ? t.use : (t.use ?? 0) + n.usageCpu,
      useMem:
        n.usageMemory == null ? t.useMem : (t.useMem ?? 0) + n.usageMemory,
    }),
    {
      cpu: 0,
      memory: 0,
      req: 0,
      reqMem: 0,
      use: null as number | null,
      useMem: null as number | null,
    },
  );
  return (
    <Loading error={res.error} ready={!!res.data} what="resources">
      {res.data && totals && (
        <>
          {!res.data.metrics && (
            <p className="notice" role="note">
              The Kubernetes Metrics API does not answer, so current usage is
              unknown. Install metrics-server in the cluster, or connect
              Prometheus.
            </p>
          )}
          {wide && (
            <MetricStrip
              label="Cluster resources"
              items={[
                {
                  label: "CPU used",
                  value: pct(totals.use, totals.cpu),
                  detail: `${totals.use == null ? "Unknown" : cores(totals.use)} of ${cores(totals.cpu)} cores`,
                },
                {
                  label: "CPU requested",
                  value: pct(totals.req, totals.cpu),
                  detail: `${cores(totals.req)} cores by running pods`,
                },
                {
                  label: "Memory used",
                  value: pct(totals.useMem, totals.memory),
                  detail: `${totals.useMem == null ? "Unknown" : bytes(totals.useMem)} of ${bytes(totals.memory)}`,
                },
                {
                  label: "Memory requested",
                  value: pct(totals.reqMem, totals.memory),
                  detail: bytes(totals.reqMem),
                },
              ]}
            />
          )}
          <Panel
            title={
              scope.scope === "cluster"
                ? "Cluster Usage"
                : `${scope.scope === "node" ? "Node" : "Namespace"} ${scope.name}`
            }
            action={
              <span className="button-row">
                {scope.scope !== "cluster" && wide && (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => setFocus({ scope: "cluster", name: "" })}
                  >
                    Whole Cluster
                  </button>
                )}
                <select
                  aria-label="Time range"
                  value={range}
                  onChange={(e) => setRange(e.target.value)}
                >
                  <option value="1h">Last hour</option>
                  <option value="6h">Last 6 hours</option>
                  <option value="24h">Last 24 hours</option>
                  <option value="7d">Last 7 days</option>
                </select>
              </span>
            }
          >
            {scope.name || scope.scope === "cluster" ? (
              <Charts
                key={scope.scope + scope.name}
                base={base}
                scope={scope.scope}
                name={scope.name}
                range={range}
                label={scope.name || "Cluster"}
              />
            ) : (
              <p className="panel-note">No namespace to chart.</p>
            )}
          </Panel>
          <Panel
            title="Nodes"
            flush
            meta={<Ago at={res.data.readAt} prefix="read " />}
          >
            <div
              className="table-scroll"
              tabIndex={0}
              aria-label="Node resources"
            >
              <table>
                <thead>
                  <tr>
                    <th scope="col">Node</th>
                    <th scope="col">State</th>
                    <th scope="col">CPU</th>
                    <th scope="col">Memory</th>
                    <th scope="col">Pods</th>
                  </tr>
                </thead>
                <tbody>
                  {res.data.nodes.map((n) => (
                    <tr key={n.name}>
                      <th scope="row">
                        {wide ? (
                          <button
                            type="button"
                            className="row-link"
                            onClick={() =>
                              setFocus({ scope: "node", name: n.name })
                            }
                          >
                            {n.name}
                          </button>
                        ) : (
                          n.name
                        )}
                        <small className="row-detail">
                          {[n.roles.join(", "), ...n.taints]
                            .filter(Boolean)
                            .join(" · ") || "No roles or taints"}
                        </small>
                      </th>
                      <td>
                        <Status
                          tone={
                            !n.ready
                              ? "bad"
                              : n.conditions.length || n.unschedulable
                                ? "warn"
                                : "good"
                          }
                        >
                          {!n.ready
                            ? "Not ready"
                            : n.unschedulable
                              ? "Cordoned"
                              : n.conditions.length
                                ? n.conditions.join(", ")
                                : "Ready"}
                        </Status>
                      </td>
                      <td>
                        {n.usageCpu == null
                          ? "Usage unknown"
                          : `${pct(n.usageCpu, n.cpu)} used`}
                        <small className="row-detail">
                          {cores(n.requestCpu)} requested, {cores(n.limitCpu)}{" "}
                          limit, of {cores(n.cpu)}
                        </small>
                      </td>
                      <td>
                        {n.usageMemory == null
                          ? "Usage unknown"
                          : `${pct(n.usageMemory, n.memory)} used`}
                        <small className="row-detail">
                          {bytes(n.requestMemory)} requested of{" "}
                          {bytes(n.memory)}
                        </small>
                      </td>
                      <td>
                        {n.pods}
                        {n.podLimit > 0 && (
                          <small className="row-detail">of {n.podLimit}</small>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
          <Panel title="Namespaces" flush>
            <div
              className="table-scroll"
              tabIndex={0}
              aria-label="Namespace usage"
            >
              <table>
                <thead>
                  <tr>
                    <th scope="col">Namespace</th>
                    <th scope="col">Pods</th>
                    <th scope="col">CPU</th>
                    <th scope="col">Memory</th>
                  </tr>
                </thead>
                <tbody>
                  {res.data.namespaces.map((n) => (
                    <tr key={n.name}>
                      <th scope="row">
                        <button
                          type="button"
                          className="row-link"
                          onClick={() =>
                            setFocus({ scope: "namespace", name: n.name })
                          }
                        >
                          {n.name}
                        </button>
                      </th>
                      <td>{n.pods}</td>
                      <td>
                        {n.usageCpu == null
                          ? "Unknown"
                          : `${cores(n.usageCpu)} cores used`}
                        <small className="row-detail">
                          {cores(n.requestCpu)} requested
                        </small>
                      </td>
                      <td>
                        {n.usageMemory == null
                          ? "Unknown"
                          : `${bytes(n.usageMemory)} used`}
                        <small className="row-detail">
                          {bytes(n.requestMemory)} requested
                        </small>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
          {can(me, "manage") && (
            <PrometheusPanel
              base={base}
              current={res.data.prometheus}
              onSaved={() => void res.reload()}
            />
          )}
        </>
      )}
    </Loading>
  );
}
