// An investigation's timeline: everything about an address or a Server in
// one list, newest first (docs/FIREWALL.md#investigate).
import { useCallback, useEffect, useRef, useState } from "react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { api, message } from "../../lib/api";
import {
  browserZone,
  dayKeyIn,
  formatDate,
  formatTime,
  preferredZone,
} from "../../lib/datetime";
import { ErrorBox } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { titleCase } from "../../lib/workspaces";
import {
  byDay,
  mergeTimeline,
  timelineBadge,
  timelineFilters,
  timelineLink,
  timelineText,
  type LinkedCase,
  type LinkedDetection,
  type LinkedFileChange,
  type TimelineView,
} from "./insight";

export function TimelinePanel({
  about,
  value,
  version,
}: {
  about: "address" | "server";
  value: string;
  /** version reads the list again when the page around it did. */
  version: string;
}) {
  const [hours, setHours] = useState(24),
    [filter, setFilter] = useState(""),
    [view, setView] = useState<TimelineView | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const run = useRef(0);
  const read = useCallback(
    (before = "") => {
      const q = new URLSearchParams({ [about]: value, hours: String(hours) });
      if (filter)
        q.set(
          "kinds",
          timelineFilters.find((f) => f.id === filter)!.kinds.join(","),
        );
      if (before) q.set("before", before);
      return api<TimelineView>("/firewall/investigate/timeline?" + q);
    },
    [about, value, hours, filter],
  );
  useEffect(() => {
    const mine = ++run.current;
    read()
      .then((v) => {
        if (mine !== run.current) return;
        setView(v);
        setError("");
      })
      .catch((e) => mine === run.current && setError(message(e)));
  }, [read, version]);
  async function older() {
    if (!view?.before) return;
    const mine = run.current;
    setBusy(true);
    try {
      const v = await read(view.before);
      if (mine === run.current)
        setView({ ...v, entries: mergeTimeline(view.entries, v.entries) });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const day = dayKeyIn(preferredZone() ?? browserZone());
  return (
    <Panel
      title="Timeline"
      detail="Newest first. The same kind of firewall event within ten minutes is one line."
      action={
        <label>
          <span className="sr-only">Timeline period</span>
          <select
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          >
            <option value={1}>Last Hour</option>
            <option value={24}>Last 24 Hours</option>
            <option value={168}>Last 7 Days</option>
          </select>
        </label>
      }
    >
      <div className="toolbar" role="group" aria-label="Show in the timeline">
        {timelineFilters
          .filter((f) => !f.only || f.only === about)
          .map((f) => (
            <button
              type="button"
              key={f.id}
              className="fw-chip"
              aria-pressed={filter === f.id}
              onClick={() => setFilter(f.id)}
            >
              {f.label}
            </button>
          ))}
      </div>
      <ErrorBox error={error} />
      {!view ? (
        !error && <LoadingPlaceholder label="Loading the timeline…" />
      ) : view.entries.length === 0 ? (
        <p className="panel-note">Nothing in this period.</p>
      ) : (
        <>
          {byDay(view.entries, day).map((d) => (
            <section key={d.day}>
              <h3 className="fw-day">{formatDate(d.entries[0].at)}</h3>
              <ol className="fw-timeline">
                {d.entries.map((e, i) => {
                  const b = timelineBadge(e),
                    t = timelineText(e, about),
                    link = timelineLink(e);
                  return (
                    <li key={e.kind + e.at + (e.ref ?? "") + i}>
                      <time dateTime={e.at}>{formatTime(e.at)}</time>
                      <span>
                        <Status tone={b.tone}>{b.text}</Status>
                      </span>
                      <div>
                        {link ? <a href={link}>{t.title}</a> : t.title}
                        {t.detail && <div className="muted">{t.detail}</div>}
                      </div>
                    </li>
                  );
                })}
              </ol>
            </section>
          ))}
          {view.more && (
            <button type="button" disabled={busy} onClick={() => void older()}>
              {busy ? "Loading…" : "Show Older"}
            </button>
          )}
        </>
      )}
    </Panel>
  );
}

const severityStatus = (s: string) => (
  <Status
    tone={
      s === "critical" || s === "high"
        ? "bad"
        : s === "medium"
          ? "warn"
          : "neutral"
    }
  >
    {titleCase(s)}
  </Status>
);

/** LinkedPanels list the Cases, detections and file changes that belong to
 * an address or a Server. */
export function LinkedPanels({
  cases,
  detections,
  files,
  detectionDays,
}: {
  cases: LinkedCase[];
  detections: LinkedDetection[];
  files?: LinkedFileChange[];
  detectionDays: number;
}) {
  return (
    <>
      {cases.length > 0 && (
        <Panel title="Linked Cases" flush>
          <div className="table-scroll">
            <table aria-label="Linked cases">
              <thead>
                <tr>
                  <th>Case</th>
                  <th>Severity</th>
                  <th>Status</th>
                  <th>Last Change</th>
                </tr>
              </thead>
              <tbody>
                {cases.map((c) => (
                  <tr key={c.number}>
                    <td>
                      <a href={`#Cases?case=${c.number}`}>
                        {c.number}: {c.title}
                      </a>
                    </td>
                    <td>{severityStatus(c.severity)}</td>
                    <td>{titleCase(c.status)}</td>
                    <td>
                      <Ago at={c.updatedAt} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {detections.length > 0 && (
        <Panel
          title="Detections"
          meta={`Last ${detectionDays} days`}
          action={
            <a className="button" href="#Detections?tab=hits">
              Open Detections
            </a>
          }
          flush
        >
          <div className="table-scroll">
            <table aria-label="Detections">
              <thead>
                <tr>
                  <th>Rule</th>
                  <th>Severity</th>
                  <th>Server</th>
                  <th>Matches</th>
                  <th>State</th>
                  <th>Last</th>
                </tr>
              </thead>
              <tbody>
                {detections.map((d) => (
                  <tr key={d.id}>
                    <td>{d.rule}</td>
                    <td>{severityStatus(d.severity)}</td>
                    <td>{d.server || "-"}</td>
                    <td>{d.count.toLocaleString()}</td>
                    <td>
                      {d.falsePositive
                        ? "False Positive"
                        : d.open
                          ? "Open"
                          : "Closed"}
                    </td>
                    <td>
                      <Ago at={d.lastAt} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {files && files.length > 0 && (
        <Panel
          title="File Changes"
          meta="Last 7 days"
          action={
            <a className="button" href="#File Integrity">
              Open File Integrity
            </a>
          }
          flush
        >
          <div className="table-scroll">
            <table aria-label="File changes">
              <thead>
                <tr>
                  <th>Path</th>
                  <th>Change</th>
                  <th>Found</th>
                </tr>
              </thead>
              <tbody>
                {files.map((f) => (
                  <tr key={f.id}>
                    <td className="wrap-anywhere">
                      <code>{f.path}</code>
                    </td>
                    <td>
                      {titleCase(f.change)}
                      {f.duringUpdate && (
                        <div className="muted">During a package update</div>
                      )}
                    </td>
                    <td>
                      <Ago at={f.detectedAt} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </>
  );
}
