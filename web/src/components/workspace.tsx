// Building blocks for resource workspaces: a breadcrumb trail, a header
// with identity and freshness, a metric strip, keyboard-operable tabs,
// panels, fact lists and status text that never relies on colour alone.
import {
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import {
  AlertTriangle,
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  CircleHelp,
  MinusCircle,
  XCircle,
} from "lucide-react";
import { poll } from "../lib/poll";
import {
  formatDateTime,
  formatRelative,
  formatRelativeShort,
} from "../lib/datetime";
import { PageStar } from "./QuickAccessStar";
import { StickyContext } from "./StickyContext";

export type Crumb = { label: string; onClick?: () => void };

export function Breadcrumbs({ items }: { items: Crumb[] }) {
  return (
    <nav aria-label="Breadcrumb" className="crumbs">
      <ol>
        {items.map((c, i) => (
          <li key={i}>
            {c.onClick && i < items.length - 1 ? (
              <button type="button" className="crumb-link" onClick={c.onClick}>
                {c.label}
              </button>
            ) : (
              <span aria-current={i === items.length - 1 ? "page" : undefined}>
                {c.label}
              </span>
            )}
          </li>
        ))}
      </ol>
    </nav>
  );
}

// ResourceHeader names a resource: where it sits, what it is, how fresh
// the information is, and what can be done to it. A resource's header (one
// with a kind) leaves its name and where it is in a slim bar at the top of
// the window once it has scrolled away; context adds to that, such as the
// node a guest runs on.
export function ResourceHeader({
  crumbs,
  mark,
  title,
  kind,
  meta,
  actions,
  context,
}: {
  crumbs?: Crumb[];
  /** mark is a small badge before the name, such as a project's key. */
  mark?: ReactNode;
  title: string;
  kind?: string;
  meta?: ReactNode;
  actions?: ReactNode;
  context?: string;
}) {
  const head = useRef<HTMLElement>(null);
  return (
    <>
      <header className="resource-head" ref={head}>
        {crumbs && crumbs.length > 0 && <Breadcrumbs items={crumbs} />}
        <div className="resource-head-row">
          <div className="resource-identity">
            <div className="resource-title" data-tour="page-title">
              {mark}
              <h1>{title}</h1>
              {kind && <span className="kind-tag">{kind}</span>}
              <PageStar />
            </div>
            {meta && <p className="resource-meta">{meta}</p>}
          </div>
          {actions && <div className="resource-actions">{actions}</div>}
        </div>
      </header>
      {kind && (
        <StickyContext
          watch={head}
          title={title}
          kind={kind}
          where={[
            ...(crumbs ?? []).slice(0, -1).map((c) => c.label),
            ...(context ? [context] : []),
          ]}
        />
      )}
    </>
  );
}

export type Metric = {
  label: string;
  value: ReactNode;
  detail?: ReactNode;
  /** level emphasises a value at or above its alert threshold; note says so
   * in words, and link opens the alert. */
  level?: "warning" | "critical";
  note?: string;
  link?: { href: string; label: string };
};

// MetricStrip shows a few key measurements divided by rules. Values that
// are not known must be passed as "Unknown", never as zero.
export function MetricStrip({
  items,
  label,
}: {
  items: Metric[];
  label: string;
}) {
  return (
    <dl className="metric-strip" aria-label={label}>
      {items.map((m) => (
        <div key={m.label} data-level={m.level}>
          <dt>{m.label}</dt>
          <dd>
            <strong>{m.value}</strong>
            {m.detail && <span>{m.detail}</span>}
            {m.level && (
              <span className="metric-alert">
                <Status tone={m.level === "critical" ? "bad" : "warn"}>
                  {m.note ?? (m.level === "critical" ? "Critical" : "Warning")}
                </Status>
                {m.link && <a href={m.link.href}>{m.link.label}</a>}
              </span>
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}

export type Tab = { id: string; label: string; badge?: ReactNode };

// reduceMotion reports the person's reduced-motion choice, or the system's.
export const reduceMotion = () =>
  document.documentElement.dataset.reduceMotion === "true";

// TabStrip keeps a row of tabs on one line however many there are: the row
// scrolls by wheel, touch and keyboard without a scrollbar of its own, a
// chevron at either end appears only while there is more that way, and the
// selected tab is scrolled into view when it changes. It wraps any element
// with role="tablist".
export function TabStrip({
  active,
  children,
}: {
  active: string;
  children: ReactNode;
}) {
  const host = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState({ before: false, after: false });
  const listOf = () =>
    host.current?.querySelector<HTMLElement>('[role="tablist"]') ?? null;
  useEffect(() => {
    const list = listOf();
    if (!list) return;
    const update = () => {
      const end = list.scrollWidth - list.clientWidth;
      const next = {
        before: list.scrollLeft > 1,
        after: list.scrollLeft < end - 1,
      };
      setMore((m) =>
        m.before === next.before && m.after === next.after ? m : next,
      );
    };
    // A vertical wheel moves an overflowing row sideways.
    const wheel = (e: WheelEvent) => {
      if (
        list.scrollWidth <= list.clientWidth ||
        Math.abs(e.deltaX) >= Math.abs(e.deltaY)
      )
        return;
      const before = list.scrollLeft;
      list.scrollLeft += e.deltaY;
      if (list.scrollLeft !== before) e.preventDefault();
    };
    update();
    list.addEventListener("scroll", update, { passive: true });
    list.addEventListener("wheel", wheel, { passive: false });
    const resized = new ResizeObserver(update);
    resized.observe(list);
    // Tabs come and go (counts, plugin tabs); measure again when they do.
    const changed = new MutationObserver(update);
    changed.observe(list, {
      childList: true,
      subtree: true,
      characterData: true,
    });
    return () => {
      list.removeEventListener("scroll", update);
      list.removeEventListener("wheel", wheel);
      resized.disconnect();
      changed.disconnect();
    };
  }, []);
  useEffect(() => {
    const list = listOf();
    const tab = list?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!list || !tab) return;
    // Leave room for the chevron that may cover the row's end.
    const room =
      2.5 * parseFloat(getComputedStyle(document.documentElement).fontSize);
    const start = tab.offsetLeft,
      end = start + tab.offsetWidth;
    if (start - room < list.scrollLeft)
      list.scrollLeft = Math.max(0, start - room);
    else if (end + room > list.scrollLeft + list.clientWidth) {
      // Rest on a tab's start, as the row does by itself: any other place
      // would snap back and leave the chosen tab cut off.
      const least = end - list.clientWidth;
      const rest = Array.from(
        list.querySelectorAll<HTMLElement>('[role="tab"]'),
        (t) => t.offsetLeft - 2 * room,
      ).find((left) => left >= least);
      list.scrollLeft = (rest ?? least) + room;
    }
  }, [active]);
  const step = (direction: number) => {
    const list = listOf();
    list?.scrollBy({
      left: direction * list.clientWidth * 0.75,
      behavior: reduceMotion() ? "auto" : "smooth",
    });
  };
  // The chevrons are for pointers; keyboard users move between tabs with
  // the arrow keys, which scrolls the selected tab into view.
  return (
    <div className="tab-strip" ref={host}>
      {children}
      {more.before && (
        <button
          type="button"
          className="tab-scroll before"
          tabIndex={-1}
          aria-hidden="true"
          title="Earlier tabs"
          onClick={() => step(-1)}
        >
          <ChevronLeft size={18} />
        </button>
      )}
      {more.after && (
        <button
          type="button"
          className="tab-scroll after"
          tabIndex={-1}
          aria-hidden="true"
          title="More tabs"
          onClick={() => step(1)}
        >
          <ChevronRight size={18} />
        </button>
      )}
    </div>
  );
}

// nextTabIndex is where an arrow key, Home or End moves from tab index of
// count tabs (wrapping at either end), or -1 for any other key.
export function nextTabIndex(key: string, index: number, count: number) {
  if (count < 1) return -1;
  switch (key) {
    case "ArrowRight":
      return (index + 1) % count;
    case "ArrowLeft":
      return (index - 1 + count) % count;
    case "Home":
      return 0;
    case "End":
      return count - 1;
    default:
      return -1;
  }
}

// tabKeys is the onKeyDown of a tab in a hand-built role="tablist": arrow
// keys, Home and End select the next tab (by clicking it, so the row's own
// onClick decides what selecting means) and move focus to it. Pair it with
// tabIndex={selected ? 0 : -1} so only the selected tab is in the Tab order.
export function tabKeys(e: KeyboardEvent<HTMLElement>) {
  const list = e.currentTarget.closest('[role="tablist"]');
  if (!list) return;
  const tabs = Array.from(
    list.querySelectorAll<HTMLButtonElement>('[role="tab"]'),
  ).filter((t) => !t.disabled && t.closest('[role="tablist"]') === list);
  const next = nextTabIndex(
    e.key,
    tabs.indexOf(e.currentTarget as HTMLButtonElement),
    tabs.length,
  );
  if (next < 0) return;
  e.preventDefault();
  tabs[next].click();
  tabs[next].focus();
}

// Tabs follow the ARIA tabs pattern: arrow keys, Home and End move between
// tabs and select them; only the selected tab is in the Tab order.
export function Tabs({
  label,
  tabs,
  active,
  onChange,
  children,
}: {
  label: string;
  tabs: Tab[];
  active: string;
  onChange: (id: string) => void;
  children: ReactNode;
}) {
  const base = useId();
  const list = useRef<HTMLDivElement>(null);
  const move = (e: KeyboardEvent, index: number) => {
    const next =
      e.key === "ArrowRight"
        ? (index + 1) % tabs.length
        : e.key === "ArrowLeft"
          ? (index - 1 + tabs.length) % tabs.length
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? tabs.length - 1
              : -1;
    if (next < 0) return;
    e.preventDefault();
    onChange(tabs[next].id);
    list.current
      ?.querySelectorAll<HTMLButtonElement>('[role="tab"]')
      [next]?.focus();
  };
  return (
    <div className="tabs">
      <TabStrip active={active}>
        <div
          className="tab-list"
          role="tablist"
          aria-label={label}
          ref={list}
          data-tour="page-tabs"
        >
          {tabs.map((t, i) => (
            <button
              key={t.id}
              type="button"
              role="tab"
              id={`${base}-${t.id}`}
              aria-selected={t.id === active}
              aria-controls={`${base}-panel`}
              tabIndex={t.id === active ? 0 : -1}
              onClick={() => onChange(t.id)}
              onKeyDown={(e) => move(e, i)}
            >
              {t.label}
              {t.badge !== undefined && (
                <span className="tab-badge">{t.badge}</span>
              )}
            </button>
          ))}
        </div>
      </TabStrip>
      <div
        className="tab-panel"
        role="tabpanel"
        id={`${base}-panel`}
        aria-labelledby={`${base}-${active}`}
      >
        {children}
      </div>
    </div>
  );
}

export function Panel({
  title,
  meta,
  action,
  children,
  className = "",
  flush = false,
}: {
  title: string;
  meta?: ReactNode;
  action?: ReactNode;
  children: ReactNode;
  className?: string;
  flush?: boolean;
}) {
  const id = useId();
  return (
    <section className={"rpanel " + className} aria-labelledby={id}>
      <header>
        <h2 id={id}>{title}</h2>
        {(meta || action) && (
          <div className="rpanel-aside">
            {meta && <span className="rpanel-meta">{meta}</span>}
            {action}
          </div>
        )}
      </header>
      <div className={flush ? "rpanel-body flush" : "rpanel-body"}>
        {children}
      </div>
    </section>
  );
}

export function Facts({
  items,
  className,
}: {
  items: [string, ReactNode | undefined][];
  className?: string;
}) {
  return (
    <dl className={className ? "facts " + className : "facts"}>
      {items
        .filter(([, v]) => v !== undefined)
        .map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v === "" ? "—" : v}</dd>
          </div>
        ))}
    </dl>
  );
}

export type Tone = "good" | "warn" | "bad" | "neutral" | "unknown";
export const toneIcons = {
  good: CheckCircle2,
  warn: AlertTriangle,
  bad: XCircle,
  neutral: MinusCircle,
  unknown: CircleHelp,
};

// Status pairs a state's words with an icon so it reads without colour.
export function Status({
  tone,
  children,
}: {
  tone: Tone;
  children: ReactNode;
}) {
  const Icon = toneIcons[tone];
  return (
    <span className={"status-text " + tone}>
      <Icon size={16} aria-hidden="true" />
      {children}
    </span>
  );
}

// ago describes how long ago a moment was, in words; future moments, such
// as a next run, read "in …". The exact time is formatDateTime's.
export const ago = (at: string | number | Date, now = Date.now()) =>
  formatRelative(at, now);

// Ago shows a relative time that stays current, with the exact time on
// hover and for assistive technology. short is for a narrow column: it
// shows "12m" and still reads "12 minutes ago".
export function Ago({
  at,
  prefix = "",
  short = false,
}: {
  at: string | number | Date;
  prefix?: string;
  short?: boolean;
}) {
  const [, tick] = useState(0);
  useEffect(() => {
    return poll(() => tick((n) => n + 1), 15000);
  }, []);
  const d = new Date(at);
  return (
    <time dateTime={d.toISOString()} title={formatDateTime(d)}>
      {prefix}
      {short ? (
        <>
          <span aria-hidden="true">{formatRelativeShort(d)}</span>
          <span className="sr-only">{ago(d)}</span>
        </>
      ) : (
        ago(d)
      )}
    </time>
  );
}

export function bytes(n: number) {
  if (!Number.isFinite(n) || n < 0) return "Unknown";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n >= 10 || i === 0 ? Math.round(n) : n.toFixed(1)} ${units[i]}`;
}
