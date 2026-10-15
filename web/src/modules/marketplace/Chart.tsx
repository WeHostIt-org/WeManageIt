// PluginChart draws the rows a plugin's handler returned (API 4) with the
// app's own charts: a line chart when x is a time (an ISO date or
// milliseconds), a bar chart when x is a category.
import LineChart from "../../components/LineChart";
import BarChart from "../../components/BarChart";
import { text, type Row } from "./parts";
import type { Series } from "./types";

// maxRows bounds what one chart draws.
const maxRows = 500;

const value = (v: unknown) => {
  if (v === null || v === undefined || v === "") return null;
  const n = Number(v);
  return Number.isFinite(n) ? n : null;
};

const time = (v: unknown) => {
  if (typeof v === "number") return v;
  const t = Date.parse(String(v ?? ""));
  return Number.isNaN(t) ? null : t;
};

export function PluginChart({
  chart,
  x,
  series,
  unit,
  rows,
  label,
}: {
  chart: "line" | "bar";
  x: string;
  series: Series[];
  unit?: string;
  rows: unknown;
  label: string;
}) {
  const list = (Array.isArray(rows) ? (rows as Row[]) : []).slice(0, maxRows);
  const shown = series.slice(0, 2);
  if (chart === "bar")
    return (
      <BarChart
        label={label}
        unit={unit}
        categories={list.map((r) => text(r[x]))}
        series={shown.map((s) => ({
          label: s.label,
          values: list.map((r) => value(r[s.key])),
        }))}
      />
    );
  // Dates without a time of day (2026-05-01, or midnight UTC) are labelled
  // in UTC, so they do not shift a day in other time zones.
  const utc = list.every((r) => {
    const v = r[x];
    if (typeof v === "string" && /^\d{4}-\d{2}(-\d{2})?$/.test(v)) return true;
    const t = time(v);
    return t !== null && t % 86_400_000 === 0;
  });
  const timed = list
    .map((r) => ({ at: time(r[x]), r }))
    .filter((p): p is { at: number; r: Row } => p.at !== null)
    .sort((a, b) => a.at - b.at);
  return (
    <LineChart
      label={label}
      unit={unit ? " " + unit : ""}
      max={0}
      utc={utc}
      series={shown.map((s) => ({
        label: s.label,
        points: timed.map((p) => ({ at: p.at, value: value(p.r[s.key]) })),
      }))}
    />
  );
}
