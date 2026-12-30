import { useEffect, useRef, useState, type FormEvent } from "react";
import { RefreshCw, SlidersHorizontal, Table2 } from "lucide-react";
import {
  api,
  message,
  type MetricHistory,
  type MonitoredServer,
  type MonitoringSettings,
  type Thresholds,
} from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { bytes } from "../hosts/Hosts";
import { useTheme, readingFontSize } from "../../lib/theme";
import { poll } from "../../lib/poll";
import { formatDateTime, formatTime } from "../../lib/datetime";
import { SettingScope } from "../../components/SettingsSection";

// Categorical slots in fixed order (validated for adjacent CVD separation on
// white, and the dark steps on the dark card surface). Colors follow the
// server, never its rank in a filtered view.
const palette = [
  "#2a78d6",
  "#eb6834",
  "#1baf7a",
  "#eda100",
  "#e87ba4",
  "#008300",
  "#4a3aa7",
  "#e34948",
];
const darkPalette = [
  "#3987e5",
  "#d95926",
  "#199e70",
  "#c98500",
  "#d55181",
  "#008300",
  "#9085e9",
  "#e66767",
];
const ranges = ["1h", "6h", "24h", "7d", "30d"] as const;
type Range = (typeof ranges)[number];
type Metric = "cpu" | "memory" | "disk";
const metrics: [Metric, string][] = [
  ["cpu", "CPU"],
  ["memory", "Memory"],
  ["disk", "Disk"],
];
export const pct = (n: number) => n.toFixed(n < 10 ? 1 : 0) + "%";
export const ratio = (used: number, total: number) =>
  total > 0 ? (used / total) * 100 : 0;
function useWidth() {
  const ref = useRef<HTMLDivElement>(null),
    [width, setWidth] = useState(600);
  useEffect(() => {
    if (!ref.current) return;
    const observer = new ResizeObserver(([entry]) =>
      setWidth(Math.max(260, entry.contentRect.width)),
    );
    observer.observe(ref.current);
    return () => observer.disconnect();
  }, []);
  return [ref, width] as const;
}
type Line = {
  id: string;
  name: string;
  color: string;
  points: { at: number; value: number }[];
};
function time(at: number, range: Range) {
  return formatDateTime(
    at,
    range === "7d" || range === "30d"
      ? { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }
      : { hour: "2-digit", minute: "2-digit" },
  );
}

function Chart({
  title,
  lines,
  range,
  bucket,
}: {
  title: string;
  lines: Line[];
  range: Range;
  bucket: number;
}) {
  const [ref, width] = useWidth(),
    [hover, setHover] = useState<number | null>(null),
    [table, setTable] = useState(false);
  useTheme(); // Reflow plot labels when reading preferences change.
  const scale = readingFontSize() / 15;
  const height = 220 * scale,
    labels = lines.length <= 4 && width >= 620 * scale,
    pad = {
      top: 12 * scale,
      right: labels ? 120 * scale : 16,
      bottom: 32 * scale,
      left: 56 * scale,
    };
  const end = Date.now(),
    span =
      { "1h": 3600, "6h": 21600, "24h": 86400, "7d": 604800, "30d": 2592000 }[
        range
      ] * 1000,
    start = end - span;
  const x = (at: number) =>
      pad.left + ((at - start) / span) * (width - pad.left - pad.right),
    y = (v: number) =>
      pad.top +
      (1 - Math.min(100, Math.max(0, v)) / 100) *
        (height - pad.top - pad.bottom);
  // Break a line where buckets are missing, rather than bridging the gap.
  const path = (points: Line["points"]) =>
    points
      .map(
        (p, i) =>
          (i === 0 || p.at - points[i - 1].at > bucket * 2500 ? "M" : "L") +
          x(p.at).toFixed(1) +
          " " +
          y(p.value).toFixed(1),
      )
      .join(" ");
  const times = [
    ...new Set(lines.flatMap((l) => l.points.map((p) => p.at))),
  ].sort((a, b) => a - b);
  function move(clientX: number, rect: DOMRect) {
    if (!times.length) return;
    const at =
      start +
      ((clientX - rect.left - pad.left) / (width - pad.left - pad.right)) *
        span;
    let best = times[0];
    for (const t of times) if (Math.abs(t - at) < Math.abs(best - at)) best = t;
    setHover(best);
  }
  const readout =
    hover === null
      ? []
      : lines
          .map((l) => ({
            line: l,
            point: l.points.find((p) => p.at === hover),
          }))
          .filter((r) => r.point);
  const tickCount = width < 520 * scale ? 2 : 4,
    ticks = Array.from(
      { length: tickCount },
      (_, i) => start + (span * (i + 0.5)) / tickCount,
    );
  return (
    <section className="panel monitor-chart" aria-label={title + " usage"}>
      <div className="panel-heading">
        <h2>{title}</h2>
        <button
          className="icon-button"
          aria-pressed={table}
          aria-label={(table ? "Show chart for " : "Show table for ") + title}
          title={table ? "Show chart" : "Show table"}
          onClick={() => setTable(!table)}
        >
          <Table2 size={16} />
        </button>
      </div>
      {lines.length > 1 && (
        <ul className="monitor-legend" aria-label={title + " legend"}>
          {lines.map((l) => (
            <li key={l.id}>
              <i style={{ background: l.color }} />
              {l.name}
            </li>
          ))}
        </ul>
      )}
      {table ? (
        <TableWrap className="monitor-table">
          <table>
            <thead>
              <tr>
                <th>Time</th>
                {lines.map((l) => (
                  <th key={l.id}>{l.name}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {[...times].reverse().map((t) => (
                <tr key={t}>
                  <td>{time(t, range)}</td>
                  {lines.map((l) => {
                    const p = l.points.find((p) => p.at === t);
                    return <td key={l.id}>{p ? pct(p.value) : "—"}</td>;
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      ) : (
        <div className="monitor-plot" ref={ref}>
          <svg
            width={width}
            height={height}
            role="img"
            aria-label={`${title} percentage over the last ${range} for ${lines.map((l) => l.name).join(", ")}`}
            onPointerMove={(e) =>
              move(e.clientX, e.currentTarget.getBoundingClientRect())
            }
            onPointerLeave={() => setHover(null)}
          >
            {[0, 25, 50, 75, 100].map((v) => (
              <g key={v}>
                <line
                  className="grid"
                  x1={pad.left}
                  x2={width - pad.right}
                  y1={y(v)}
                  y2={y(v)}
                />
                <text
                  className="axis"
                  x={pad.left - 8}
                  y={y(v) + 4}
                  textAnchor="end"
                >
                  {v}%
                </text>
              </g>
            ))}
            {ticks.map((t) => (
              <text
                key={t}
                className="axis"
                x={x(t)}
                y={height - 6}
                textAnchor="middle"
              >
                {time(t, range)}
              </text>
            ))}
            {lines.map((l, index) => (
              <path
                key={l.id}
                d={path(l.points)}
                stroke={l.color}
                strokeDasharray={
                  [undefined, "8 4", "2 4", "8 3 2 3"][index % 4]
                }
                className="series"
              />
            ))}
            {labels &&
              lines.map((l) => {
                const last = l.points[l.points.length - 1];
                return (
                  last && (
                    <text
                      key={l.id}
                      className="direct-label"
                      x={x(last.at) + 8}
                      y={y(last.value) + 4}
                    >
                      {l.name.length > 11 ? l.name.slice(0, 10) + "…" : l.name}
                    </text>
                  )
                );
              })}
            {hover !== null && (
              <>
                <line
                  className="crosshair"
                  x1={x(hover)}
                  x2={x(hover)}
                  y1={pad.top}
                  y2={height - pad.bottom}
                />
                {readout.map(({ line, point }) => (
                  <circle
                    key={line.id}
                    cx={x(hover)}
                    cy={y(point!.value)}
                    r={4}
                    fill={line.color}
                    className="marker"
                  />
                ))}
              </>
            )}
          </svg>
          {hover !== null && readout.length > 0 && (
            <div
              className="monitor-tooltip"
              role="status"
              style={{
                left: Math.min(x(hover) + 12, width - 190),
              }}
            >
              <small>{time(hover, range)}</small>
              {readout
                .sort((a, b) => b.point!.value - a.point!.value)
                .map(({ line, point }) => (
                  <div key={line.id}>
                    <i style={{ background: line.color }} />
                    <strong>{pct(point!.value)}</strong>
                    <span>{line.name}</span>
                  </div>
                ))}
            </div>
          )}
          {times.length === 0 && (
            <p className="muted monitor-empty">No samples in this range yet.</p>
          )}
        </div>
      )}
    </section>
  );
}

function status(s: MonitoredServer) {
  if (!s.supported) return { tone: "neutral", label: "Agent required" };
  if (s.alerts.some((a) => a.level === "critical"))
    return { tone: "bad", label: "Critical" };
  if (s.alerts.length) return { tone: "warn", label: "Warning" };
  if (!s.latest) return { tone: "neutral", label: "No data" };
  return { tone: "good", label: "Healthy" };
}
export function Meter({
  label,
  name = label,
  value,
  detail,
  warning,
  critical,
}: {
  label: string;
  /** name says more than the label for a screen reader. */
  name?: string;
  value: number;
  detail?: string;
  warning: number;
  critical: number;
}) {
  const state =
    value >= critical ? "critical" : value >= warning ? "warning" : "ok";
  return (
    <div className="monitor-meter">
      <div>
        <span>{label}</span>
        <strong>{pct(value)}</strong>
      </div>
      <div
        className="meter-track"
        role="meter"
        aria-label={name}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(value)}
      >
        <i className={state} style={{ width: Math.min(100, value) + "%" }} />
        <b style={{ left: warning + "%" }} title={"Warning " + warning + "%"} />
        <b
          style={{ left: critical + "%" }}
          title={"Critical " + critical + "%"}
        />
      </div>
      {detail && <small>{detail}</small>}
    </div>
  );
}

export default function Monitoring({ admin }: { admin: boolean }) {
  const [servers, setServers] = useState<MonitoredServer[]>([]),
    [history, setHistory] = useState<MetricHistory | null>(null),
    [range, setRange] = useState<Range>("24h"),
    [settings, setSettings] = useState<MonitoringSettings | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(true),
    [busy, setBusy] = useState(false),
    [edit, setEdit] = useState<MonitoredServer | null>(null),
    [saved, setSaved] = useState(""),
    [edited, setEdited] = useState(false);
  async function load() {
    try {
      const [s, h, c] = await Promise.all([
        api<MonitoredServer[]>("/monitoring"),
        api<MetricHistory>("/monitoring/history?range=" + range),
        api<MonitoringSettings>("/monitoring/settings"),
      ]);
      setServers(s);
      setHistory(h);
      setSettings(c);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
    return poll(load, 30000);
  }, [range]);
  const { theme } = useTheme();
  const supported = servers.filter((s) => s.supported),
    charted = supported.slice(0, palette.length);
  const lines = (metric: Metric): Line[] =>
    charted.map((s, i) => ({
      id: s.environmentId,
      name: s.name,
      color: (theme === "dark" ? darkPalette : palette)[i],
      points: (
        history?.series.find((x) => x.environmentId === s.environmentId)
          ?.points || []
      )
        .filter((p) => metric !== "disk" || p.disk !== null)
        .map((p) => ({
          at: new Date(p.at).getTime(),
          value: metric === "disk" ? p.disk! : p[metric],
        })),
    }));
  async function saveSettings(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setSaved("");
    try {
      setSettings(
        await api<MonitoringSettings>("/monitoring/settings", "PUT", {
          intervalSeconds: Number(f.get("interval")),
          retentionDays: Number(f.get("retention")),
        }),
      );
      setEdited(false);
      setSaved("Monitoring settings saved.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function saveThresholds(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!edit) return;
    const f = new FormData(e.currentTarget),
      n = (k: string) => Number(f.get(k));
    setBusy(true);
    try {
      await api<Thresholds>(
        "/monitoring/" + edit.environmentId + "/thresholds",
        "PUT",
        {
          cpuWarning: n("cpuWarning"),
          cpuCritical: n("cpuCritical"),
          memoryWarning: n("memoryWarning"),
          memoryCritical: n("memoryCritical"),
          diskWarning: n("diskWarning"),
          diskCritical: n("diskCritical"),
        },
      );
      setEdit(null);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const alerts = servers.flatMap((s) => s.alerts);
  return (
    <>
      <SectionTitle
        eyebrow="HOW THINGS ARE RUNNING"
        title="Monitoring"
        description="CPU, memory and disk across your Servers, with the history to see what changed."
      />
      <ErrorBox error={error} />
      {!loading && supported.length === 0 ? (
        <Empty title="No Agent-Managed Servers Yet">
          Metrics come from Servers enrolled with the WeManageIt agent.
        </Empty>
      ) : (
        <>
          <div className="toolbar monitor-toolbar">
            <div className="segmented" role="group" aria-label="Time range">
              {ranges.map((r) => (
                <button
                  key={r}
                  aria-pressed={range === r}
                  className={range === r ? "active" : ""}
                  onClick={() => setRange(r)}
                >
                  {r}
                </button>
              ))}
            </div>
            <button aria-label="Refresh monitoring" onClick={load}>
              <RefreshCw size={17} />
            </button>
          </div>
          {alerts.length > 0 && (
            <section className="monitor-alerts" aria-label="Active alerts">
              {alerts.map((a) => (
                <div key={a.id} className={"monitor-alert " + a.level}>
                  <Badge tone={a.level === "critical" ? "bad" : "warn"}>
                    {a.level === "critical" ? "Critical" : "Warning"}
                  </Badge>
                  <span>
                    <strong>{a.environment}</strong> {a.resource} at{" "}
                    {pct(a.value)} (threshold {pct(a.threshold)}) since{" "}
                    {formatDateTime(a.startedAt)}
                  </span>
                </div>
              ))}
            </section>
          )}
          {supported.length > charted.length && (
            <p className="notice">
              Charts show the first {charted.length} of {supported.length}{" "}
              Servers by name; every Server is listed below.
            </p>
          )}
          <div className="monitor-charts">
            {metrics.map(([metric, title]) => (
              <Chart
                key={metric}
                title={title}
                lines={lines(metric)}
                range={range}
                bucket={history?.bucketSeconds || 60}
              />
            ))}
          </div>
          <div className="monitor-servers">
            {servers.map((s) => {
              const st = status(s),
                l = s.latest;
              return (
                <article className="panel monitor-server" key={s.environmentId}>
                  <div className="monitor-server-head">
                    <div>
                      <h3>{s.name}</h3>
                      <small>
                        {l
                          ? "Updated " + formatTime(l.at)
                          : s.supported
                            ? "Waiting for the first sample"
                            : "Direct connection"}
                      </small>
                    </div>
                    <Badge tone={st.tone}>{st.label}</Badge>
                  </div>
                  {!s.supported ? (
                    <p className="muted">
                      Host metrics require an agent-managed Server.
                    </p>
                  ) : (
                    <>
                      {s.lastError && (
                        <p className="connection-error">{s.lastError}</p>
                      )}
                      {l && (
                        <>
                          <Meter
                            label="CPU"
                            value={l.cpu}
                            detail="Average across all cores"
                            warning={s.thresholds.cpuWarning}
                            critical={s.thresholds.cpuCritical}
                          />
                          <Meter
                            label="Memory"
                            value={ratio(l.memoryUsed, l.memoryTotal)}
                            detail={
                              bytes(l.memoryUsed) +
                              " of " +
                              bytes(l.memoryTotal)
                            }
                            warning={s.thresholds.memoryWarning}
                            critical={s.thresholds.memoryCritical}
                          />
                          {l.diskTotal > 0 && (
                            <Meter
                              label="Disk"
                              value={ratio(l.diskUsed, l.diskTotal)}
                              detail={
                                bytes(l.diskUsed) +
                                " of " +
                                bytes(l.diskTotal) +
                                " · " +
                                l.disks.map((d) => d.mount).join(", ")
                              }
                              warning={s.thresholds.diskWarning}
                              critical={s.thresholds.diskCritical}
                            />
                          )}
                        </>
                      )}
                      {admin && (
                        <button
                          onClick={() => setEdit(s)}
                          aria-label={"Edit thresholds for " + s.name}
                        >
                          <SlidersHorizontal size={14} aria-hidden="true" />
                          Edit Thresholds
                        </button>
                      )}
                    </>
                  )}
                </article>
              );
            })}
          </div>
        </>
      )}
      {admin && settings && (
        <section className="panel monitor-settings">
          <div className="panel-heading">
            <h2>Collection and Retention</h2>
          </div>
          <SettingScope scope="instance" changed={edited} />
          <form
            onSubmit={saveSettings}
            onInput={(e) => {
              const f = new FormData(e.currentTarget);
              setEdited(
                Number(f.get("interval")) !== settings.intervalSeconds ||
                  Number(f.get("retention")) !== settings.retentionDays,
              );
            }}
            className="form-grid"
          >
            <Field label="Collection interval (seconds)" hint="15–3600">
              <input
                name="interval"
                type="number"
                min={15}
                max={3600}
                required
                defaultValue={settings.intervalSeconds}
              />
            </Field>
            <Field
              label="Keep history (days)"
              hint="1–365; older samples are pruned hourly"
            >
              <input
                name="retention"
                type="number"
                min={1}
                max={365}
                required
                defaultValue={settings.retentionDays}
              />
            </Field>
            <div className="form-actions full">
              {saved && (
                <span className="success" role="status">
                  {saved}
                </span>
              )}
              <button className="primary" disabled={busy}>
                Save Settings
              </button>
            </div>
          </form>
        </section>
      )}
      {edit && (
        <Modal
          title={"Alert thresholds · " + edit.name}
          onClose={() => setEdit(null)}
        >
          <form onSubmit={saveThresholds} className="form-grid">
            {(["cpu", "memory", "disk"] as const).flatMap((r) =>
              (["Warning", "Critical"] as const).map((level) => {
                const key = (r + level) as keyof Thresholds;
                return (
                  <Field
                    key={key}
                    label={
                      (r === "cpu" ? "CPU" : r[0].toUpperCase() + r.slice(1)) +
                      " " +
                      level.toLowerCase() +
                      " (%)"
                    }
                  >
                    <input
                      name={key}
                      type="number"
                      min={1}
                      max={100}
                      step="any"
                      required
                      defaultValue={edit.thresholds[key]}
                    />
                  </Field>
                );
              }),
            )}
            <div className="form-actions full">
              <button type="button" onClick={() => setEdit(null)}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                Save Thresholds
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}
