// Presentational list panels: alert list, dashboard list, annotations list
// and news. The page fetches the data and passes it in options.items; the
// panels only render it, with states written as words beside icons.
import {
  AlertTriangle,
  BellOff,
  CheckCircle2,
  CircleHelp,
  Clock,
  Star,
  XCircle,
} from "lucide-react";
import { safeLinkUrl } from "../lib/sanitize";
import { dateTimeIso, fromNow } from "../lib/units";
import { PanelFigure } from "./common";
import type { PanelProps } from "./types";
import { formatDate } from "../../../lib/datetime";

export type AlertItem = {
  name: string;
  state: string;
  labels?: Record<string, string>;
  since?: number;
  url?: string;
  folder?: string;
  value?: string;
  silenced?: boolean;
};
export type DashItem = {
  title: string;
  url: string;
  folder?: string;
  starred?: boolean;
  tags?: string[];
  recent?: boolean;
};
export type AnnoItem = {
  time: number;
  timeEnd?: number;
  text: string;
  title?: string;
  tags?: string[];
  user?: string;
  url?: string;
};
export type NewsItem = {
  title: string;
  link?: string;
  date?: number | string;
  summary?: string;
};

const href = (u?: string) => (u && safeLinkUrl(u) ? u : undefined);

const alertStates: Record<
  string,
  { word: string; tone: string; Icon: typeof CheckCircle2 }
> = {
  firing: { word: "Firing", tone: "bad", Icon: XCircle },
  alerting: { word: "Firing", tone: "bad", Icon: XCircle },
  pending: { word: "Pending", tone: "warn", Icon: Clock },
  normal: { word: "Normal", tone: "good", Icon: CheckCircle2 },
  ok: { word: "Normal", tone: "good", Icon: CheckCircle2 },
  inactive: { word: "Normal", tone: "good", Icon: CheckCircle2 },
  nodata: { word: "No data", tone: "warn", Icon: CircleHelp },
  error: { word: "Error", tone: "bad", Icon: AlertTriangle },
  recovering: { word: "Recovering", tone: "warn", Icon: Clock },
  paused: { word: "Paused", tone: "neutral", Icon: BellOff },
};

export function AlertListView(props: PanelProps) {
  const { options = {}, title, height, timeZone } = props;
  const items: AlertItem[] = Array.isArray(options.items) ? options.items : [];
  const max = options.maxItems ?? 50;
  const shown = items.slice(0, max);
  const counts = items.reduce<Record<string, number>>((m, i) => {
    const w = alertStates[i.state?.toLowerCase()]?.word ?? i.state ?? "Unknown";
    m[w] = (m[w] ?? 0) + 1;
    return m;
  }, {});
  const summary = items.length
    ? `${title}: ${items.length} alert rule${items.length === 1 ? "" : "s"}. ` +
      Object.entries(counts)
        .map(([k, v]) => `${k}: ${v}`)
        .join(", ") +
      "."
    : `${title}: no alert rules.`;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={[]}
      className="obs-list obs-alertlist"
      extraData={
        <ListTable
          rows={items.map((i) => [
            i.name,
            alertStates[i.state?.toLowerCase()]?.word ?? i.state,
            i.since ? dateTimeIso(i.since, timeZone) : "",
            i.value ?? "",
          ])}
          head={["Rule", "State", "Since", "Value"]}
          label={title}
        />
      }
    >
      <ul className="obs-list-items" style={{ maxHeight: height }}>
        {shown.map((a, k) => {
          const s = alertStates[a.state?.toLowerCase()] ?? {
            word: a.state || "Unknown",
            tone: "unknown",
            Icon: CircleHelp,
          };
          const link = href(a.url);
          return (
            <li key={k}>
              <span className={"status-text " + s.tone}>
                <s.Icon size={16} aria-hidden="true" />
                {s.word}
              </span>
              <span className="obs-list-main">
                {link ? <a href={link}>{a.name}</a> : a.name}
                {a.silenced && <span className="obs-note"> · Silenced</span>}
                {a.labels && Object.keys(a.labels).length > 0 && (
                  <span className="obs-list-labels">
                    {Object.entries(a.labels)
                      .slice(0, 6)
                      .map(([k2, v]) => (
                        <span key={k2} className="obs-label-pill">
                          {k2}={v}
                        </span>
                      ))}
                  </span>
                )}
              </span>
              <span className="obs-list-meta">
                {a.value && <span>{a.value}</span>}
                {a.since && (
                  <time dateTime={new Date(a.since).toISOString()}>
                    {fromNow(a.since)}
                  </time>
                )}
                {a.folder && <span>{a.folder}</span>}
              </span>
            </li>
          );
        })}
      </ul>
      {!items.length && (
        <p className="obs-empty">
          {options.noItemsText ?? "No alert rules match."}
        </p>
      )}
      {items.length > max && (
        <p className="obs-note">
          Showing {max.toLocaleString()} of {items.length.toLocaleString()}.
        </p>
      )}
    </PanelFigure>
  );
}

export function DashListView(props: PanelProps) {
  const { options = {}, title, height } = props;
  const items: DashItem[] = Array.isArray(options.items) ? options.items : [];
  const summary = items.length
    ? `${title}: ${items.length} dashboard${items.length === 1 ? "" : "s"}: ${items
        .slice(0, 10)
        .map((i) => i.title)
        .join(", ")}.`
    : `${title}: no dashboards.`;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={[]}
      className="obs-list obs-dashlist"
      extraData={
        <ListTable
          rows={items.map((i) => [
            i.title,
            i.folder ?? "",
            i.starred ? "Starred" : "",
            (i.tags ?? []).join(", "),
          ])}
          head={["Dashboard", "Folder", "Starred", "Tags"]}
          label={title}
        />
      }
    >
      <ul className="obs-list-items" style={{ maxHeight: height }}>
        {items.map((d, k) => (
          <li key={k}>
            <span className="obs-list-main">
              {href(d.url) ? <a href={href(d.url)}>{d.title}</a> : d.title}
              {d.folder && <span className="obs-note"> · {d.folder}</span>}
            </span>
            <span className="obs-list-meta">
              {d.starred && (
                <span>
                  <Star size={14} aria-hidden="true" /> Starred
                </span>
              )}
              {(d.tags ?? []).map((t) => (
                <span key={t} className="obs-label-pill">
                  {t}
                </span>
              ))}
            </span>
          </li>
        ))}
      </ul>
      {!items.length && <p className="obs-empty">No dashboards.</p>}
    </PanelFigure>
  );
}

export function AnnoListView(props: PanelProps) {
  const { options = {}, title, height, timeZone, onChangeTimeRange } = props;
  const items: AnnoItem[] = Array.isArray(options.items) ? options.items : [];
  const summary = items.length
    ? `${title}: ${items.length} annotation${items.length === 1 ? "" : "s"}. Latest: ${items[0].title ?? items[0].text}.`
    : `${title}: no annotations.`;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={[]}
      className="obs-list obs-annolist"
      extraData={
        <ListTable
          rows={items.map((i) => [
            dateTimeIso(i.time, timeZone),
            i.title ? `${i.title}: ${i.text}` : i.text,
            (i.tags ?? []).join(", "),
            i.user ?? "",
          ])}
          head={["Time", "Annotation", "Tags", "By"]}
          label={title}
        />
      }
    >
      <ul className="obs-list-items" style={{ maxHeight: height }}>
        {items.map((a, k) => (
          <li key={k}>
            <time
              dateTime={new Date(a.time).toISOString()}
              className="obs-list-time"
            >
              {dateTimeIso(a.time, timeZone)}
            </time>
            <span className="obs-list-main">
              {a.title && <strong>{a.title}: </strong>}
              {href(a.url) ? <a href={href(a.url)}>{a.text}</a> : a.text}
              {a.user && <span className="obs-note"> · {a.user}</span>}
            </span>
            <span className="obs-list-meta">
              {(a.tags ?? []).map((t) => (
                <span key={t} className="obs-label-pill">
                  {t}
                </span>
              ))}
              {onChangeTimeRange && options.navigateToPanel !== false && (
                <button
                  type="button"
                  className="link"
                  onClick={() =>
                    onChangeTimeRange({
                      from: a.time - (options.navigateBefore ?? 600000),
                      to:
                        (a.timeEnd ?? a.time) +
                        (options.navigateAfter ?? 600000),
                    })
                  }
                >
                  Go to Time
                </button>
              )}
            </span>
          </li>
        ))}
      </ul>
      {!items.length && <p className="obs-empty">No annotations.</p>}
    </PanelFigure>
  );
}

export function NewsView(props: PanelProps) {
  const { options = {}, title, height } = props;
  const items: NewsItem[] = Array.isArray(options.items) ? options.items : [];
  const summary = items.length
    ? `${title}: ${items.length} stories. Latest: ${items[0].title}.`
    : `${title}: no stories.`;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={[]}
      className="obs-list obs-news"
      extraData={
        <ListTable
          rows={items.map((i) => [
            i.title,
            i.date ? String(i.date) : "",
            i.summary ?? "",
          ])}
          head={["Story", "Date", "Summary"]}
          label={title}
        />
      }
    >
      <ul className="obs-list-items news" style={{ maxHeight: height }}>
        {items.map((n, k) => {
          const date =
            typeof n.date === "number"
              ? n.date
              : n.date
                ? Date.parse(n.date)
                : NaN;
          return (
            <li key={k}>
              <span className="obs-list-main">
                {href(n.link) ? (
                  <a
                    href={href(n.link)}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    {n.title}
                  </a>
                ) : (
                  n.title
                )}
                {options.showImage !== false && n.summary && (
                  <span className="obs-news-summary">{n.summary}</span>
                )}
              </span>
              {Number.isFinite(date) && (
                <time dateTime={new Date(date).toISOString()}>
                  {formatDate(date)}
                </time>
              )}
            </li>
          );
        })}
      </ul>
      {!items.length && <p className="obs-empty">No stories.</p>}
    </PanelFigure>
  );
}

function ListTable({
  rows,
  head,
  label,
}: {
  rows: string[][];
  head: string[];
  label: string;
}) {
  if (!rows.length) return null;
  return (
    <div className="table-scroll" tabIndex={0} role="region" aria-label={label}>
      <table>
        <caption className="sr-only">{label}</caption>
        <thead>
          <tr>
            {head.map((h) => (
              <th scope="col" key={h}>
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={i}>
              {r.map((c, j) =>
                j === 0 ? (
                  <th scope="row" key={j}>
                    {c}
                  </th>
                ) : (
                  <td key={j}>{c}</td>
                ),
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
