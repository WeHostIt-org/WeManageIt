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
import { GripVertical } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  addDays,
  boardApi,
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
import { InlineCreate } from "./InlineCreate";
import { TabHead, useCatalog } from "./ui";
import "./work.css";

/** scales are how wide a day is drawn, and the days shown at first. */
export const scales = {
  days: { label: "Days", day: 28, before: 14, after: 90 },
  weeks: { label: "Weeks", day: 10, before: 28, after: 180 },
  months: { label: "Months", day: 4, before: 60, after: 365 },
  quarters: { label: "Quarters", day: 2, before: 90, after: 640 },
};
export type Scale = keyof typeof scales;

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
  scale = "days",
  sprints = [],
  onMove,
  onOpen,
  onLink,
  onRank,
}: {
  items: TimelineItem[];
  releases: TimelineRelease[];
  from: string;
  to: string;
  scale?: Scale;
  /** sprints stand in a row of their own above the issues. */
  sprints?: { id: string; title: string; start: string; end: string }[];
  onMove?: (item: TimelineItem, start: string, due: string) => void;
  onOpen?: (item: TimelineItem) => void;
  /** onLink says that the first item blocks the second. */
  onLink?: (blocking: TimelineItem, blocked: TimelineItem) => void;
  /** onRank puts an item before or after another one. */
  onRank?: (
    item: TimelineItem,
    where: { before?: string; after?: string },
  ) => void;
}) {
  const dayWidth = scales[scale].day;
  // The chart draws at most two years from its start, as the server reads.
  if (from < minDay) from = minDay;
  if (daysBetween(from, to) > maxChartDays - 1)
    to = addDays(from, maxChartDays - 1);
  if (to > maxDay) to = maxDay;
  const days = Math.max(1, daysBetween(from, to) + 1);
  const today = isoDate(new Date());
  // end is what a drag moves: the whole bar, or one of its dates.
  const [drag, setDrag] = useState<{
    id: string;
    x: number;
    d: number;
    end: "both" | "start" | "due";
  } | null>(null);
  // link is the line being drawn from a bar to the one it blocks.
  const [link, setLink] = useState<{
    from: TimelineItem;
    x1: number;
    y1: number;
    x2: number;
    y2: number;
  } | null>(null);
  const [lifted, setLifted] = useState("");
  const [over, setOver] = useState("");
  const grid = useRef<HTMLDivElement>(null);
  const moved = useRef(false);
  // Rows are all as high as each other; their height follows the text size.
  const headRef = useRef<HTMLDivElement>(null);
  const [heights, setHeights] = useState({ head: 36, row: 36 });
  useLayoutEffect(() => {
    const measure = () => {
      const head = headRef.current;
      const row = head?.parentElement?.querySelector("[data-item]");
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
  // The chart opens near today, which a narrow screen would not reach.
  const drawn = items.length > 0;
  useLayoutEffect(() => {
    const frame = grid.current?.parentElement;
    if (!frame || !drawn) return;
    const width =
      frame.clientWidth - headRef.current!.firstElementChild!.clientWidth;
    frame.scrollLeft =
      daysBetween(from, isoDate(new Date())) * dayWidth - width / 3;
  }, [drawn, from, dayWidth]);
  const arrow = useId();
  const lines = useMemo(
    () => dependencyLines(items, from, to, dayWidth, heights.row),
    [items, from, to, dayWidth, heights.row],
  );
  const months = useMemo(() => {
    const out: { label: string; left: number; width: number }[] = [];
    const by = scale === "quarters" ? 3 : 1;
    for (let i = 0; i < days;) {
      const day = addDays(from, i);
      const [y, month] = day.split("-").map(Number);
      const m = month - ((month - 1) % by);
      const next = isoDate(new Date(y, m - 1 + by, 1));
      const n = Math.min(days - i, Math.max(1, daysBetween(day, next)));
      out.push({
        label:
          by === 3
            ? `Q${(m + 2) / 3} ${y}`
            : dayLabel(`${y}-${String(m).padStart(2, "0")}-01`, {
                month: "short",
                year: "numeric",
              }),
        left: i * dayWidth,
        width: n * dayWidth,
      });
      i += n;
    }
    return out;
  }, [from, days, scale, dayWidth]);
  /** weeks are the Mondays drawn while they are far enough apart to read. */
  const weeks = useMemo(() => {
    if (dayWidth < 8) return [];
    const first = (8 - new Date(from + "T12:00:00").getDay()) % 7;
    const out: { day: string; left: number }[] = [];
    for (let i = first; i < days; i += 7)
      out.push({ day: addDays(from, i), left: i * dayWidth });
    return out;
  }, [from, days, dayWidth]);
  /** at is where a pointer is on the drawn lines. */
  const at = (e: React.PointerEvent) => {
    const box = grid.current!.getBoundingClientRect();
    const label = headRef.current!.firstElementChild!.getBoundingClientRect();
    return {
      x2: e.clientX - box.left - label.width,
      y2: e.clientY - lineTop(),
    };
  };
  const lineTop = () =>
    grid.current!.querySelector("[data-item]")!.getBoundingClientRect().top;
  /** itemAt is the issue whose row is under the pointer. */
  const itemAt = (e: React.PointerEvent) => {
    const row = document
      .elementsFromPoint(e.clientX, e.clientY)
      .find((el) => el.closest("[data-item]"));
    const id = row?.closest<HTMLElement>("[data-item]")?.dataset.item;
    return items.find((i) => i.id === id);
  };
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
    <div className="work-tl" data-scale={scale}>
      <div
        className="work-tl-scroll"
        role="region"
        aria-label="Timeline"
        tabIndex={0}
      >
        <div
          className="work-tl-grid"
          ref={grid}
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
                  {m.width > 72 && m.label}
                </span>
              ))}
              {weeks.map((w) => (
                <span
                  key={w.day}
                  className="work-tl-week"
                  style={{ left: w.left }}
                >
                  {Number(w.day.slice(8))}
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
          {sprints.length > 0 && (
            <div className="work-tl-row work-tl-sprints">
              <span className="work-tl-label">Sprints</span>
              <div className="work-tl-track">
                {sprints
                  .filter((s) => s.start <= to && s.end >= from)
                  .map((s) => {
                    const start = s.start < from ? from : s.start;
                    const end = s.end > to ? to : s.end;
                    const says = `${s.title}, ${s.start} to ${s.end}`;
                    return (
                      <span
                        key={s.id}
                        className="work-tl-sprint"
                        title={says}
                        style={{
                          left: x(start),
                          width: (daysBetween(start, end) + 1) * dayWidth,
                        }}
                      >
                        <span aria-hidden="true">{s.title}</span>
                        <span className="sr-only">{says}</span>
                      </span>
                    );
                  })}
              </div>
            </div>
          )}
          {items.map((i, n) => {
            const moving = drag?.id === i.id ? drag : null;
            let [s, d] = span(i);
            if (moving && moving.end !== "due") s = addDays(s, moving.d);
            if (moving && moving.end !== "start") d = addDays(d, moving.d);
            const left = x(s);
            const width = Math.max(6, (daysBetween(s, d) + 1) * dayWidth);
            const edits = !!onMove && i.canEdit;
            const blocked = i.blockedBy.map((b) => keys.get(b) ?? b).join(", ");
            const label = `${i.key} ${i.summary}, ${s === d ? d : s + " to " + d}, ${i.progress}% done${i.late ? ", late" : ""}${blocked ? ", blocked by " + blocked : ""}`;
            return (
              <div
                key={i.id}
                className={
                  "work-tl-row" + (over === i.id ? " drop-before" : "")
                }
                data-item={i.id}
                onDragOver={(e) => {
                  if (!lifted) return;
                  e.preventDefault();
                  setOver(i.id);
                }}
                onDrop={(e) => {
                  if (!lifted) return;
                  e.preventDefault();
                  const from = items.findIndex((y) => y.id === lifted);
                  setLifted("");
                  setOver("");
                  if (from >= 0 && from !== n)
                    onRank?.(
                      items[from],
                      from < n ? { after: i.key } : { before: i.key },
                    );
                }}
              >
                <span
                  className="work-tl-label"
                  style={
                    {
                      "--level": 2 - Math.max(0, Math.min(2, i.level)),
                    } as React.CSSProperties
                  }
                >
                  {onRank && i.canEdit && (
                    <button
                      type="button"
                      className="icon-button work-grip"
                      draggable
                      aria-label={`Move ${i.key}`}
                      aria-keyshortcuts="ArrowUp ArrowDown"
                      title="Drag, or press the up and down arrow keys"
                      onDragStart={(e) => {
                        // Firefox drags nothing without data.
                        e.dataTransfer.setData("text/plain", i.key);
                        e.dataTransfer.effectAllowed = "move";
                        setLifted(i.id);
                      }}
                      onDragEnd={() => {
                        setLifted("");
                        setOver("");
                      }}
                      onKeyDown={(e) => {
                        const up = e.key === "ArrowUp";
                        if (!up && e.key !== "ArrowDown") return;
                        e.preventDefault();
                        const next = items[n + (up ? -1 : 1)];
                        if (next)
                          onRank(
                            i,
                            up ? { before: next.key } : { after: next.key },
                          );
                      }}
                    >
                      <GripVertical size={14} aria-hidden="true" />
                    </button>
                  )}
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
                      if (!edits || e.button !== 0) return;
                      moved.current = false;
                      const end = (e.target as HTMLElement).dataset.end;
                      e.currentTarget.setPointerCapture?.(e.pointerId);
                      setDrag({
                        id: i.id,
                        x: e.clientX,
                        d: 0,
                        end: end === "start" || end === "due" ? end : "both",
                      });
                    }}
                    onPointerMove={(e) => {
                      if (drag?.id !== i.id) return;
                      const long = daysBetween(...span(i));
                      let d = Math.round((e.clientX - drag.x) / dayWidth);
                      // One end never passes the other.
                      if (drag.end === "start") d = Math.min(d, long);
                      if (drag.end === "due") d = Math.max(d, -long);
                      if (d !== drag.d) {
                        moved.current = true;
                        setDrag({ ...drag, d });
                      }
                    }}
                    onPointerUp={() => {
                      if (drag?.id !== i.id) return;
                      const { d: by, end } = drag;
                      setDrag(null);
                      if (!by || !onMove) return;
                      const [first, last] = span(i);
                      if (end === "start") onMove(i, addDays(first, by), last);
                      else if (end === "due")
                        onMove(i, first, addDays(last, by));
                      else
                        onMove(
                          i,
                          i.startDate ? addDays(i.startDate, by) : "",
                          i.dueDate ? addDays(i.dueDate, by) : "",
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
                    {/* The ends take the pointer only: the keys and the
                        dialog change one date too. */}
                    {edits && width >= 24 && (
                      <>
                        <span className="work-tl-end" data-end="start" />
                        <span className="work-tl-end" data-end="due" />
                      </>
                    )}
                  </button>
                  {onLink && i.canEdit && (
                    <span
                      className="work-tl-link"
                      style={{ left: left + width }}
                      title="Drag to the issue that this one blocks"
                      aria-hidden="true"
                      onPointerDown={(e) => {
                        if (e.button !== 0) return;
                        e.preventDefault();
                        e.currentTarget.setPointerCapture?.(e.pointerId);
                        const p = at(e);
                        setLink({ from: i, x1: p.x2, y1: p.y2, ...p });
                      }}
                      onPointerMove={(e) =>
                        link?.from.id === i.id && setLink({ ...link, ...at(e) })
                      }
                      onPointerUp={(e) => {
                        if (link?.from.id !== i.id) return;
                        setLink(null);
                        const to = itemAt(e);
                        if (to && to.id !== i.id) onLink(i, to);
                      }}
                      onPointerCancel={() => setLink(null)}
                    />
                  )}
                </div>
              </div>
            );
          })}
          {(lines.length > 0 || link) && (
            // Each blocked bar's name says what blocks it.
            <svg
              className="work-tl-lines"
              aria-hidden="true"
              style={{
                top: heights.head + (sprints.length ? heights.row : 0),
              }}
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
              {link && (
                <path
                  className="drawn"
                  d={`M${link.x1} ${link.y1}L${link.x2} ${link.y2}`}
                />
              )}
            </svg>
          )}
        </div>
      </div>
    </div>
  );
}

/** RescheduleDialog sets an issue's start and due dates; given the other
 * issues, also one that it blocks. */
export function RescheduleDialog({
  item,
  others = [],
  onLink,
  onSave,
  onClose,
}: {
  item: TimelineItem;
  others?: TimelineItem[];
  onLink?: (blocked: TimelineItem) => Promise<void>;
  onSave: (start: string, due: string) => Promise<void>;
  onClose: () => void;
}) {
  const [start, setStart] = useState(item.startDate);
  const [due, setDue] = useState(item.dueDate);
  const [blocks, setBlocks] = useState("");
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
        {onLink && item.canEdit && others.length > 0 && (
          <Field label="Blocks">
            <select value={blocks} onChange={(e) => setBlocks(e.target.value)}>
              <option value="">No new link</option>
              {others.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.key} {o.summary}
                </option>
              ))}
            </select>
          </Field>
        )}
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
                const other = others.find((o) => o.id === blocks);
                if (start !== item.startDate || due !== item.dueDate || !other)
                  await onSave(start, due);
                if (other) await onLink?.(other);
                onClose();
              } catch (e) {
                setError(message(e));
              }
            }}
          >
            Save
          </Button>
        )}
      </div>
    </Modal>
  );
}

/** WorkTimeline is a project's Timeline tab; Project widens it to every
 * project the person may browse. */
export default function WorkTimeline({ project: own }: { project: Project }) {
  const [scale, setScale] = useState<Scale>("weeks");
  const [from, setFrom] = useState(() =>
    addDays(isoDate(new Date()), -scales.weeks.before),
  );
  const [to, setTo] = useState(() =>
    addDays(isoDate(new Date()), scales.weeks.after),
  );
  const [order, setOrder] = useState("");
  const catalog = useCatalog();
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
      .timeline({ from, to, projects: project, level, order })
      .then((t) => mine === asked.current && setData(t))
      .catch((e) => mine === asked.current && setError(message(e)));
  };
  useEffect(() => {
    workApi
      .projects()
      .then(setProjects)
      .catch(() => {});
  }, []);
  useEffect(load, [from, to, project, level, order]);
  async function link(blocking: TimelineItem, blocked: TimelineItem) {
    const type = (await workApi.linkTypes()).find(
      (t) => t.outward.toLowerCase() === "blocks" && !t.archived,
    );
    if (!type) throw new Error("Work has no link type that says blocks.");
    await api(
      `/work/issues/${encodeURIComponent(blocking.key)}/links`,
      "POST",
      { typeId: type.id, issueId: blocked.key, direction: "outward" },
    );
    setSaid(`${blocking.key} now blocks ${blocked.key}.`);
    load();
  }
  async function rank(
    i: TimelineItem,
    where: { before?: string; after?: string },
  ) {
    setError("");
    try {
      await boardApi.rank(i.key, where);
      setSaid(`Moved ${i.key} ${where.before ? "up" : "down"}.`);
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  const shownLevel = Math.max(0, Number(level));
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
        <Field label="Show">
          <select
            value={scale}
            onChange={(e) => {
              const next = e.target.value as Scale;
              const today = isoDate(new Date());
              setScale(next);
              setFrom(addDays(today, -scales[next].before));
              setTo(addDays(today, scales[next].after));
            }}
          >
            {Object.entries(scales).map(([k, s]) => (
              <option key={k} value={k}>
                {s.label}
              </option>
            ))}
          </select>
        </Field>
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
        <Field label="Order">
          <select value={order} onChange={(e) => setOrder(e.target.value)}>
            <option value="">By Date</option>
            <option value="rank">By Rank</option>
          </select>
        </Field>
      </div>
      <p className="help-text">
        Drag a bar, or focus it and press the left and right arrow keys, to move
        its dates by a day; Shift with an arrow changes only the due date. Drag
        an end of a bar to change one date, and the dot after it to the issue it
        blocks. Press Enter or click a bar to set its dates and what it blocks.
        Late bars are past their due date and not done.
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
            scale={scale}
            // Sprints overlap between projects, so only one project's show.
            sprints={project ? data.sprints : []}
            onMove={move}
            onOpen={setOpen}
            onLink={(a, b) => {
              setError("");
              link(a, b).catch((e) => setError(message(e)));
            }}
            onRank={order === "rank" && project ? rank : undefined}
          />
        </>
      )}
      {project === own.key && data && (
        <InlineCreate
          project={own}
          types={catalog.types}
          typeIds={[]}
          level={shownLevel}
          where="the Timeline"
          // Two weeks from today, to be dragged where it belongs.
          fields={{
            startDate: isoDate(new Date()),
            dueDate: addDays(isoDate(new Date()), 13),
          }}
          onCreated={async () => load()}
          onError={(e) => setError(message(e))}
        />
      )}
      {open && (
        <RescheduleDialog
          item={open}
          others={(data?.items ?? []).filter(
            (i) => i.id !== open.id && !i.blockedBy.includes(open.id),
          )}
          onLink={(to) => link(open, to)}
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
