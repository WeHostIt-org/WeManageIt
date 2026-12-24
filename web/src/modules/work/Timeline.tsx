// The Work timeline (WK7): issues with a start or due date as bars over
// days, their progress, the links that block them and the releases of
// their projects. A bar is dragged, or moved with the arrow keys, to
// reschedule its issue; Enter (or a click) opens the Reschedule dialog.
import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  addDays,
  dayLabel,
  daysBetween,
  isoDate,
  issueHash,
  planApi,
  workApi,
  type Project,
  type Timeline,
  type TimelineItem,
  type TimelineRelease,
} from "./model";
import { dependencyLines } from "./dependencies";
import { TabHead } from "./ui";
import "./work.css";

const dayWidth = 28;

/** span is an item's first and last day on the chart. */
function span(i: TimelineItem): [string, string] {
  const start = i.startDate || i.dueDate;
  const end = i.dueDate || i.startDate;
  return start <= end ? [start, end] : [end, start];
}

// Work dates are between 1970 and 2200; a timeline reads at most 732 days.
const minDay = "1970-01-01";
const maxDay = "2200-12-31";
const maxChartDays = 732;

/** TimelineChart draws items over the days from..to. onMove reschedules
 * an item (omit it for a read-only chart). */
export function TimelineChart({
  items,
  releases,
  from,
  to,
  onMove,
  onOpen,
}: {
  items: TimelineItem[];
  releases: TimelineRelease[];
  from: string;
  to: string;
  onMove?: (item: TimelineItem, start: string, due: string) => void;
  onOpen?: (item: TimelineItem) => void;
}) {
  // The chart draws at most two years from its start, as the server reads.
  if (from < minDay) from = minDay;
  if (daysBetween(from, to) > maxChartDays - 1)
    to = addDays(from, maxChartDays - 1);
  if (to > maxDay) to = maxDay;
  const days = Math.max(1, daysBetween(from, to) + 1);
  const today = isoDate(new Date());
  const [drag, setDrag] = useState<{ id: string; x: number; d: number } | null>(
    null,
  );
  const moved = useRef(false);
  // Rows are all as high as each other; their height follows the text size.
  const headRef = useRef<HTMLDivElement>(null);
  const [heights, setHeights] = useState({ head: 36, row: 36 });
  useLayoutEffect(() => {
    const measure = () => {
      const head = headRef.current;
      const row = head?.nextElementSibling;
      if (!head || !row) return;
      const next = {
        head: head.getBoundingClientRect().height,
        row: row.getBoundingClientRect().height,
      };
      setHeights((h) =>
        h.head === next.head && h.row === next.row ? h : next,
      );
    };
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, [items]);
  const arrow = useId();
  const lines = useMemo(
    () => dependencyLines(items, from, to, dayWidth, heights.row),
    [items, from, to, heights.row],
  );
  const months = useMemo(() => {
    const out: { label: string; left: number; width: number }[] = [];
    for (let i = 0; i < days;) {
      const day = addDays(from, i);
      const [y, m] = day.split("-").map(Number);
      const next = isoDate(new Date(y, m, 1));
      const n = Math.min(days - i, Math.max(1, daysBetween(day, next)));
      out.push({
        label: dayLabel(`${y}-${String(m).padStart(2, "0")}-01`, {
          month: "short",
          year: "numeric",
        }),
        left: i * dayWidth,
        width: n * dayWidth,
      });
      i += n;
    }
    return out;
  }, [from, days]);
  const x = (day: string) => daysBetween(from, day) * dayWidth;
  const keys = useMemo(() => new Map(items.map((i) => [i.id, i.key])), [items]);
  function key(e: React.KeyboardEvent, i: TimelineItem) {
    if (e.key === "Enter") {
      e.preventDefault();
      onOpen?.(i);
      return;
    }
    if (!onMove || !i.canEdit) return;
    const step = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
    if (!step) return;
    e.preventDefault();
    const [s, d] = span(i);
    // Shift changes the due date only; otherwise the whole bar moves.
    if (e.shiftKey) {
      const due = addDays(d, step);
      if (due >= s) onMove(i, i.startDate ? s : "", due);
    } else
      onMove(
        i,
        i.startDate ? addDays(s, step) : "",
        i.dueDate ? addDays(d, step) : "",
      );
  }
  return (
    <div className="work-tl">
      <div
        className="work-tl-scroll"
        role="region"
        aria-label="Timeline"
        tabIndex={0}
      >
        <div
          className="work-tl-grid"
          style={{ width: `calc(var(--work-tl-label) + ${days * dayWidth}px)` }}
        >
          <div className="work-tl-head" ref={headRef}>
            <span className="work-tl-label">Issue</span>
            <div className="work-tl-track">
              {months.map((m) => (
                <span
                  key={m.left}
                  className="work-tl-month"
                  style={{ left: m.left, width: m.width }}
                >
                  {m.label}
                </span>
              ))}
              {today >= from && today <= to && (
                <span
                  className="work-tl-today"
                  style={{ left: x(today) }}
                  title="Today"
                />
              )}
              {releases
                .filter((r) => r.date >= from && r.date <= to)
                .map((r) => (
                  <span
                    key={r.id}
                    className="work-tl-release"
                    style={{ left: x(r.date) }}
                    title={`${r.projectKey} ${r.name} ${r.date}${r.released ? " (released)" : ""}`}
                  >
                    {r.name}
                  </span>
                ))}
            </div>
          </div>
          {items.map((i) => {
            const [s, d] = span(i);
            const offset = drag?.id === i.id ? drag.d : 0;
            const left = x(s) + offset * dayWidth;
            const width = (daysBetween(s, d) + 1) * dayWidth;
            const blocked = i.blockedBy.map((b) => keys.get(b) ?? b).join(", ");
            const label = `${i.key} ${i.summary}, ${s === d ? d : s + " to " + d}, ${i.progress}% done${i.late ? ", late" : ""}${blocked ? ", blocked by " + blocked : ""}`;
            return (
              <div key={i.id} className="work-tl-row">
                <span
                  className="work-tl-label"
                  style={{
                    paddingLeft: `calc(${2 - Math.max(0, Math.min(2, i.level))} * 0.75rem + 0.5rem)`,
                  }}
                >
                  <a href={issueHash(i.key)}>{i.key}</a>{" "}
                  <span className="work-muted">{i.summary}</span>
                </span>
                <div className="work-tl-track">
                  {releases
                    .filter((r) => r.date >= from && r.date <= to)
                    .map((r) => (
                      <span
                        key={r.id}
                        className="work-tl-release-line"
                        style={{ left: x(r.date) }}
                      />
                    ))}
                  <button
                    type="button"
                    className={
                      "work-tl-bar" +
                      (i.late ? " late" : "") +
                      (i.statusCategory === "done" ? " done" : "") +
                      (i.changed ? " changed" : "") +
                      (blocked ? " blocked" : "")
                    }
                    style={{ left, width }}
                    aria-label={label}
                    title={label}
                    aria-keyshortcuts={
                      onMove && i.canEdit
                        ? "ArrowLeft ArrowRight Shift+ArrowLeft Shift+ArrowRight Enter"
                        : "Enter"
                    }
                    onKeyDown={(e) => key(e, i)}
                    onPointerDown={(e) => {
                      if (!onMove || !i.canEdit || e.button !== 0) return;
                      moved.current = false;
                      (e.target as HTMLElement).setPointerCapture?.(
                        e.pointerId,
                      );
                      setDrag({ id: i.id, x: e.clientX, d: 0 });
                    }}
                    onPointerMove={(e) => {
                      if (drag?.id !== i.id) return;
                      const d = Math.round((e.clientX - drag.x) / dayWidth);
                      if (d !== drag.d) {
                        moved.current = true;
                        setDrag({ ...drag, d });
                      }
                    }}
                    onPointerUp={() => {
                      if (drag?.id !== i.id) return;
                      const n = drag.d;
                      setDrag(null);
                      if (n && onMove)
                        onMove(
                          i,
                          i.startDate ? addDays(i.startDate, n) : "",
                          i.dueDate ? addDays(i.dueDate, n) : "",
                        );
                    }}
                    onPointerCancel={() => setDrag(null)}
                    onClick={() => {
                      if (moved.current) {
                        moved.current = false;
                        return;
                      }
                      onOpen?.(i);
                    }}
                  >
                    <span
                      className="work-tl-progress"
                      style={{ width: `${i.progress}%` }}
                    />
                    {/* The row names the issue; the bar repeats its key
                        only where all of it fits. */}
                    {width >= i.key.length * 9 + 12 && (
                      <span className="work-tl-text">{i.key}</span>
                    )}
                  </button>
                </div>
              </div>
            );
          })}
          {lines.length > 0 && (
            // Each blocked bar's name says what blocks it.
            <svg
              className="work-tl-lines"
              aria-hidden="true"
              style={{ top: heights.head }}
              width={days * dayWidth}
              height={items.length * heights.row}
            >
              <defs>
                {["", "late"].map((k) => (
                  <marker
                    key={k}
                    id={arrow + k}
                    className={k}
                    viewBox="0 0 8 8"
                    refX="8"
                    refY="4"
                    markerWidth="7"
                    markerHeight="7"
                    orient="auto"
                  >
                    <path d="M0 0L8 4L0 8Z" />
                  </marker>
                ))}
              </defs>
              {lines.map((l) => (
                <path
                  key={l.id}
                  d={l.path}
                  className={l.late ? "late" : undefined}
                  markerEnd={`url(#${arrow}${l.late ? "late" : ""})`}
                />
              ))}
            </svg>
          )}
        </div>
      </div>
    </div>
  );
}

/** RescheduleDialog sets an issue's start and due dates. */
export function RescheduleDialog({
  item,
  onSave,
  onClose,
}: {
  item: TimelineItem;
  onSave: (start: string, due: string) => Promise<void>;
  onClose: () => void;
}) {
  const [start, setStart] = useState(item.startDate);
  const [due, setDue] = useState(item.dueDate);
  const [error, setError] = useState("");
  return (
    <Modal title={`Reschedule ${item.key}`} onClose={onClose}>
      <p className="help-text">{item.summary}</p>
      <div className="work-filters">
        <Field label="Start Date">
          <input
            type="date"
            value={start}
            max={due || undefined}
            disabled={!item.canEdit}
            onChange={(e) => setStart(e.target.value)}
          />
        </Field>
        <Field label="Due Date">
          <input
            type="date"
            value={due}
            min={start || undefined}
            disabled={!item.canEdit}
            onChange={(e) => setDue(e.target.value)}
          />
        </Field>
      </div>
      {!item.canEdit && (
        <p className="work-note">You may not edit this issue.</p>
      )}
      <ErrorBox error={error} />
      <div className="work-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        {item.canEdit && (
          <Button
            className="primary"
            onClick={async () => {
              setError("");
              try {
                await onSave(start, due);
                onClose();
              } catch (e) {
                setError(message(e));
              }
            }}
          >
            Save Dates
          </Button>
        )}
      </div>
    </Modal>
  );
}

/** WorkTimeline is a project's Timeline tab; Project widens it to every
 * project the person may browse. */
export default function WorkTimeline({ project: own }: { project: Project }) {
  const [from, setFrom] = useState(() => addDays(isoDate(new Date()), -14));
  const [to, setTo] = useState(() => addDays(isoDate(new Date()), 90));
  const [project, setProject] = useState(own.key);
  const [level, setLevel] = useState("1");
  const [projects, setProjects] = useState<Project[]>([]);
  const [data, setData] = useState<Timeline | null>(null);
  const [open, setOpen] = useState<TimelineItem | null>(null);
  const [said, setSaid] = useState("");
  const [error, setError] = useState("");
  // Only the newest answer counts: a slow earlier one must not replace it.
  const asked = useRef(0);
  const load = () => {
    const mine = ++asked.current;
    setError("");
    planApi
      .timeline({ from, to, projects: project, level })
      .then((t) => mine === asked.current && setData(t))
      .catch((e) => mine === asked.current && setError(message(e)));
  };
  useEffect(() => {
    workApi
      .projects()
      .then(setProjects)
      .catch(() => {});
  }, []);
  useEffect(load, [from, to, project, level]);
  async function move(i: TimelineItem, start: string, due: string) {
    setError("");
    try {
      await workApi.schedule(i.key, start, due);
      setSaid(
        `Moved ${i.key} to ${start && due && start !== due ? start + " to " + due : due || start}.`,
      );
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="work-page">
      <TabHead title="Timeline" />
      <div className="work-filters">
        <Field label="From">
          <input
            type="date"
            value={from}
            min={minDay}
            max={to}
            onChange={(e) => {
              const v = e.target.value;
              if (!v || v < minDay || v > maxDay) return;
              setFrom(v);
              if (daysBetween(v, to) > maxChartDays - 1)
                setTo(addDays(v, maxChartDays - 1));
            }}
          />
        </Field>
        <Field label="To">
          <input
            type="date"
            value={to}
            min={from}
            max={maxDay}
            onChange={(e) => {
              const v = e.target.value;
              if (!v || v < minDay || v > maxDay) return;
              setTo(v);
              if (daysBetween(from, v) > maxChartDays - 1)
                setFrom(addDays(v, -(maxChartDays - 1)));
            }}
          />
        </Field>
        <Field label="Project">
          <select value={project} onChange={(e) => setProject(e.target.value)}>
            <option value="">All Projects</option>
            {projects.map((p) => (
              <option key={p.key} value={p.key}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Level">
          <select value={level} onChange={(e) => setLevel(e.target.value)}>
            <option value="-1">Every Issue</option>
            <option value="0">Stories, Tasks and Above</option>
            <option value="1">Epics and Above</option>
            <option value="2">Initiatives</option>
          </select>
        </Field>
      </div>
      <p className="help-text">
        Drag a bar, or focus it and press the left and right arrow keys, to move
        its dates by a day; Shift with an arrow changes only the due date. Press
        Enter or click a bar to set its dates. Late bars are past their due date
        and not done.
      </p>
      <ErrorBox error={error} />
      {said && <p role="status">{said}</p>}
      {!data ? (
        !error && <LoadingPlaceholder label="Loading the timeline" />
      ) : data.items.length === 0 ? (
        <p className="work-note">
          No issue you may browse has a start or due date between these days.
          Set them in an issue&apos;s Edit dialog.
        </p>
      ) : (
        <>
          {data.note && <p className="work-note">{data.note}</p>}
          <TimelineChart
            items={data.items}
            releases={data.releases}
            from={from}
            to={to}
            onMove={move}
            onOpen={setOpen}
          />
        </>
      )}
      {open && (
        <RescheduleDialog
          item={open}
          onClose={() => setOpen(null)}
          onSave={async (s, d) => {
            await workApi.schedule(open.key, s, d);
            setSaid(`Saved the dates of ${open.key}.`);
            load();
          }}
        />
      )}
    </div>
  );
}
