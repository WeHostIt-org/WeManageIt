// A read-only dashboard drawn from a public link (or a render job). It has
// no queries of its own: the server runs the dashboard's saved queries and
// returns frames per panel. The visitor may choose only the ranges and
// variable values the link offers.
import { useCallback, useEffect, useMemo, useState } from "react";
import { Viz } from "../modules/observe/pages/common";
import type { Frame } from "../modules/observe/pages/api";
import { formatDateTime } from "../lib/datetime";

type PublicPanel = {
  id: string;
  type: string;
  title: string;
  description?: string;
  options?: unknown;
  fieldConfig?: unknown;
  hidden?: string;
  x: number;
  y: number;
  w: number;
  h: number;
};
type PublicVariable = {
  name: string;
  label: string;
  values: string[];
  current: string;
};
type Config = {
  title: string;
  columns: number;
  panels: PublicPanel[];
  variables: PublicVariable[];
  ranges: number[];
  defaultRange: number;
  refreshSeconds: number;
};
type RefResult = { frames: Frame[]; error?: string; status: number };
type Data = {
  from: number;
  to: number;
  panels: Record<string, Record<string, RefResult>>;
};

class NotFound extends Error {}

async function read<T>(url: string): Promise<T> {
  // No credentials: the link alone decides what is shown.
  const r = await fetch(url, { credentials: "omit", cache: "no-store" });
  if (r.status === 404) throw new NotFound("Not found");
  const body = await r.json().catch(() => ({}));
  if (!r.ok)
    throw new Error(
      (body as { error?: string }).error ?? `Request failed (${r.status})`,
    );
  return body as T;
}

// rangeLabel names a range in seconds: "Last 6 hours".
export function rangeLabel(s: number): string {
  const units: [number, string][] = [
    [86400, "day"],
    [3600, "hour"],
    [60, "minute"],
  ];
  for (const [n, name] of units)
    if (s % n === 0 && s >= n) {
      const v = s / n;
      return `Last ${v === 1 ? "" : v + " "}${name}${v === 1 ? "" : "s"}`;
    }
  return `Last ${s} seconds`;
}

export default function PublicDashboard({
  base,
  render = false,
}: {
  base: string;
  render?: boolean;
}) {
  const [config, setConfig] = useState<Config | null>(null);
  const [data, setData] = useState<Data | null>(null);
  const [error, setError] = useState("");
  const [missing, setMissing] = useState(!base);
  const [range, setRange] = useState(0);
  const [vars, setVars] = useState<Record<string, string>>({});
  const [paused, setPaused] = useState(false);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    if (!base) return;
    read<Config>(base)
      .then((c) => {
        setConfig(c);
        setRange(c.defaultRange);
        setVars(
          Object.fromEntries(c.variables.map((v) => [v.name, v.current])),
        );
        if (c.title) document.title = c.title;
      })
      .catch((e) =>
        e instanceof NotFound ? setMissing(true) : setError(String(e.message)),
      );
  }, [base]);

  const query = useMemo(() => {
    const p = new URLSearchParams();
    if (range) p.set("range", String(range));
    for (const [k, v] of Object.entries(vars)) p.set("var-" + k, v);
    return p.toString();
  }, [range, vars]);

  const load = useCallback(() => {
    if (!config) return;
    setLoading(true);
    read<Data>(`${base}/data${query ? "?" + query : ""}`)
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) =>
        e instanceof NotFound ? setMissing(true) : setError(String(e.message)),
      )
      .finally(() => setLoading(false));
  }, [base, config, query]);

  useEffect(load, [load]);

  // The link's refresh interval (at least 30 s); the visitor can pause it.
  const refresh = config?.refreshSeconds ?? 0;
  useEffect(() => {
    if (!refresh || paused || render) return;
    const t = window.setInterval(load, refresh * 1000);
    return () => window.clearInterval(t);
  }, [refresh, paused, render, load]);

  // The renderer waits for this before it takes the picture.
  useEffect(() => {
    if (data || missing || error) document.body.dataset.ready = "true";
  }, [data, missing, error]);

  if (missing)
    return (
      <main className="pd-page pd-missing">
        <h1>Dashboard Not Found</h1>
        <p className="help-text">
          This link does not open a dashboard. It may have been revoked or have
          expired; ask the person who shared it for a new one.
        </p>
      </main>
    );

  const columns = config?.columns || 12;
  const timeRange = data
    ? { from: data.from, to: data.to }
    : { from: Date.now() - range * 1000, to: Date.now() };

  return (
    <main className={"pd-page" + (render ? " pd-render" : "")}>
      <header className="pd-header">
        <div>
          <h1>{config?.title ?? "Dashboard"}</h1>
          {!render && (
            <p className="help-text">
              A read-only dashboard shared with a public link.
            </p>
          )}
        </div>
        {config && !render && (
          <div className="pd-controls" role="group" aria-label="View">
            <label>
              Time Range
              <select
                value={range}
                onChange={(e) => setRange(Number(e.target.value))}
              >
                {config.ranges.map((r) => (
                  <option key={r} value={r}>
                    {rangeLabel(r)}
                  </option>
                ))}
              </select>
            </label>
            {config.variables.map((v) => (
              <label key={v.name}>
                {v.label}
                <select
                  value={vars[v.name] ?? v.current}
                  onChange={(e) =>
                    setVars((cur) => ({ ...cur, [v.name]: e.target.value }))
                  }
                >
                  {v.values.map((x) => (
                    <option key={x} value={x}>
                      {x}
                    </option>
                  ))}
                </select>
              </label>
            ))}
            {refresh > 0 && (
              <button
                type="button"
                aria-pressed={paused}
                onClick={() => setPaused((p) => !p)}
              >
                {paused ? "Resume Updates" : "Pause Updates"}
              </button>
            )}
          </div>
        )}
      </header>
      {!render && (
        <p className="pd-status help-text" role="status" aria-live="polite">
          {loading
            ? "Updating…"
            : data
              ? `Data as of ${formatDateTime(data.to)}` +
                (refresh
                  ? paused
                    ? ". Updates are paused."
                    : `. Updates every ${refresh} seconds.`
                  : ".")
              : ""}
        </p>
      )}
      {error && (
        <p className="pd-error" role="alert">
          <strong>Error:</strong> {error}
        </p>
      )}
      {config && config.panels.length === 0 && (
        <p className="help-text">This dashboard has no panels to show.</p>
      )}
      <div
        className="pd-grid"
        style={{ "--pd-columns": columns } as React.CSSProperties}
      >
        {config?.panels.map((p) => {
          const results = data?.panels[p.id] ?? {};
          const frames = Object.values(results).flatMap((r) => r.frames ?? []);
          const failed = Object.values(results).find((r) => r.error);
          const tall = p.type.includes("logs") || p.type.includes("traces");
          const height = Math.max(160, Math.min(720, (p.h || 4) * 60));
          return (
            <section
              key={p.id}
              className="rpanel pd-panel"
              aria-label={p.title || "Panel"}
              style={
                {
                  "--pd-x": (p.x || 0) + 1,
                  "--pd-w": p.w || columns,
                } as React.CSSProperties
              }
            >
              {p.type !== "obs.row" && (
                <header>
                  <h2>{p.title || "Untitled Panel"}</h2>
                </header>
              )}
              {p.hidden ? (
                <p className="help-text pd-hidden">{p.hidden}</p>
              ) : p.type === "obs.row" ? (
                <h2 className="pd-row">{p.title}</h2>
              ) : (
                <Viz
                  type={p.type}
                  title={p.title}
                  frames={frames}
                  range={timeRange}
                  height={tall ? Math.max(height, 320) : height}
                  options={p.options}
                  fieldConfig={p.fieldConfig}
                  error={failed?.error}
                  status={failed?.status}
                  loading={!data}
                />
              )}
            </section>
          );
        })}
      </div>
    </main>
  );
}
