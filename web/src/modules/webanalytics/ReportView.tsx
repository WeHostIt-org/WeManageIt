// A site's report: the same for the page, a tenant's tab and a shared link.
import { useState, type ReactNode } from "react";
import { X } from "lucide-react";
import LineChart from "../../components/LineChart";
import { Empty, TableWrap } from "../../components/ui";
import { MetricStrip, Panel } from "../../components/workspace";
import { formatDate } from "../../lib/datetime";
import {
  count,
  filterLabels,
  isFilter,
  items,
  panels,
  percent,
  periods,
  valueLabel,
  type Choice,
  type Report,
  type Row,
} from "./model";
import "./webanalytics.css";

const dayAgo = (ago: number) => {
  const d = new Date();
  d.setDate(d.getDate() - ago);
  return [d.getFullYear(), d.getMonth() + 1, d.getDate()]
    .map((n) => String(n).padStart(2, "0"))
    .join("-");
};

/** ChoiceBar picks the period and shows the filters. */
export function ChoiceBar({
  choice,
  onChange,
  children,
}: {
  choice: Choice;
  onChange: (c: Choice) => void;
  children?: ReactNode;
}) {
  const custom = !!(choice.from && choice.to);
  return (
    <>
      <div className="wa-bar" role="group" aria-label="What to show">
        <label>
          <span>Period</span>
          <select
            value={custom ? "custom" : choice.days}
            onChange={(e) =>
              onChange(
                e.target.value === "custom"
                  ? { ...choice, from: dayAgo(29), to: dayAgo(0) }
                  : { ...choice, days: e.target.value, from: "", to: "" },
              )
            }
          >
            {periods.map(([v, name]) => (
              <option key={v} value={v}>
                {name}
              </option>
            ))}
            <option value="custom">Custom Dates</option>
          </select>
        </label>
        {custom && (
          <>
            <label>
              <span>From</span>
              <input
                type="date"
                value={choice.from}
                max={choice.to}
                onChange={(e) =>
                  e.target.value &&
                  onChange({ ...choice, from: e.target.value })
                }
              />
            </label>
            <label>
              <span>Through</span>
              <input
                type="date"
                value={choice.to}
                min={choice.from}
                onChange={(e) =>
                  e.target.value && onChange({ ...choice, to: e.target.value })
                }
              />
            </label>
          </>
        )}
        {children}
      </div>
      {Object.keys(choice.filters).length > 0 && (
        <ul className="wa-filters" aria-label="Filters">
          {Object.entries(choice.filters).map(([k, v]) => (
            <li key={k}>
              <button
                type="button"
                aria-label={`Remove filter ${filterLabels[k]}: ${valueLabel(k, v)}`}
                onClick={() => {
                  const filters = { ...choice.filters };
                  delete filters[k];
                  onChange({ ...choice, filters });
                }}
              >
                {filterLabels[k]}: {valueLabel(k, v)}
                <X size={14} aria-hidden="true" />
              </button>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

export function ReportView({
  report: r,
  onFilter,
  empty,
}: {
  report: Report;
  onFilter: (dimension: string, value: string) => void;
  empty?: ReactNode;
}) {
  if (!r.totals.visits && !r.totals.visitors && !r.totals.views)
    return (
      <>
        {empty ?? (
          <Empty title="No Visits in This Period">
            Choose a longer period or remove a filter.
          </Empty>
        )}
      </>
    );
  const day = (at: string | Date) => formatDate(at, { timeZone: r.timezone });
  const unit = r.unit[0].toUpperCase() + r.unit.slice(1);
  return (
    <>
      <MetricStrip label="Visits" items={items(r)} />
      <p className="muted small">
        {day(r.from)} to {day(new Date(new Date(r.to).getTime() - 1000))},{" "}
        {r.timezone}, against the same length before it. Someone who comes back
        another day counts as a new visitor, because nothing links the days.
        {r.imported && " Imported numbers are included."}
      </p>
      <Panel title={`Visitors and Page Views by ${unit}`}>
        <LineChart
          label={`Visitors and page views by ${r.unit}`}
          unit=""
          max={0}
          series={[
            {
              label: "Visitors",
              points: r.series.map((p) => ({ at: p.at, value: p.visitors })),
            },
            {
              label: "Page Views",
              points: r.series.map((p) => ({ at: p.at, value: p.views })),
            },
          ]}
        />
      </Panel>
      <div className="wa-panels">
        {panels.map((p) => (
          <Breakdown key={p.title} panel={p} report={r} onFilter={onFilter} />
        ))}
        {r.goals.length > 0 && (
          <Panel title="Goals" flush>
            <TableWrap label="Goals">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Goal</th>
                    <th scope="col">Visits</th>
                    <th scope="col">Share</th>
                  </tr>
                </thead>
                <tbody>
                  {r.goals.map((g) => (
                    <tr key={g.name}>
                      <th scope="row">
                        {g.name}
                        <small>
                          {g.kind === "page" ? "Page" : "Event"} {g.match}
                        </small>
                      </th>
                      <td>{count(g.visits)}</td>
                      <td>{percent(g.rate)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
        )}
        {r.funnels.map((f) => (
          <Panel key={f.name} title={f.name} meta="Funnel" flush>
            <TableWrap label={`Funnel ${f.name}`}>
              <table className="wa-rows">
                <thead>
                  <tr>
                    <th scope="col">Step</th>
                    <th scope="col">Visits</th>
                    <th scope="col">Share</th>
                    <th scope="col">Went On</th>
                  </tr>
                </thead>
                <tbody>
                  {f.steps.map((s, i) => (
                    <tr key={i}>
                      <th scope="row">
                        {i + 1}. {s.name}
                        <small>
                          {s.kind === "page" ? "Page" : "Event"} {s.match}
                        </small>
                        <span
                          className="wa-share"
                          style={{ inlineSize: `${(s.rate ?? 0) * 100}%` }}
                          aria-hidden="true"
                        />
                      </th>
                      <td>{count(s.visits)}</td>
                      <td>{percent(s.rate)}</td>
                      <td>{i ? percent(s.kept) : ""}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
        ))}
      </div>
    </>
  );
}

function Breakdown({
  panel,
  report,
  onFilter,
}: {
  panel: (typeof panels)[number];
  report: Report;
  onFilter: (dimension: string, value: string) => void;
}) {
  const [dimension, setDimension] = useState(panel.dimensions[0][0]);
  const rows = report.breakdowns[dimension] ?? [];
  return (
    <Panel
      title={panel.title}
      flush
      action={
        panel.dimensions.length > 1 && (
          <select
            aria-label={`Show in ${panel.title}`}
            value={dimension}
            onChange={(e) => setDimension(e.target.value)}
          >
            {panel.dimensions.map(([v, name]) => (
              <option key={v} value={v}>
                {name}
              </option>
            ))}
          </select>
        )
      }
    >
      {rows.length ? (
        <Rows
          rows={rows}
          dimension={dimension}
          label={panel.dimensions.find(([v]) => v === dimension)![1]}
          heading={panel.count}
          onFilter={onFilter}
        />
      ) : (
        <p className="chart-empty">Nothing in this period.</p>
      )}
    </Panel>
  );
}

export function Rows({
  rows,
  dimension,
  label,
  heading,
  onFilter,
}: {
  rows: Row[];
  dimension: string;
  label: string;
  heading: string;
  onFilter?: (dimension: string, value: string) => void;
}) {
  const most = Math.max(1, ...rows.map((r) => r.visitors));
  return (
    <TableWrap label={label}>
      <table className="wa-rows">
        <thead>
          <tr>
            <th scope="col">{label}</th>
            <th scope="col">Visitors</th>
            <th scope="col">{heading}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.value}>
              <th scope="row">
                {onFilter && isFilter(dimension) ? (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => onFilter(dimension, r.value)}
                  >
                    {valueLabel(dimension, r.value)}
                  </button>
                ) : (
                  valueLabel(dimension, r.value)
                )}
                <span
                  className="wa-share"
                  aria-hidden="true"
                  style={{ inlineSize: `${(100 * r.visitors) / most}%` }}
                />
              </th>
              <td>{count(r.visitors)}</td>
              <td>{count(r.count)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}
