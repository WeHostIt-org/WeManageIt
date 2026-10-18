import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent as ReactPointerEvent,
} from "react";
import {
  ExternalLink,
  GripVertical,
  Maximize2,
  Minimize2,
  RotateCw,
  ShieldX,
  Unplug,
  Lock,
  Hourglass,
} from "lucide-react";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import { Status } from "../../components/workspace";
import {
  barrier,
  containerState,
  hostOf,
  monogram,
  probe,
  sandboxFor,
  useProbe,
  widths,
  type Item,
  type WebApp,
} from "./model";

export function PageIcon({ item, size = 20 }: { item: Item; size?: number }) {
  return item.icon ? (
    <img
      className="wv-icon"
      src={item.icon}
      alt=""
      width={size}
      height={size}
    />
  ) : (
    <span
      className="wv-icon wv-monogram"
      aria-hidden="true"
      style={{ width: size, height: size }}
    >
      {monogram(item.title)}
    </span>
  );
}

// ContainerStatus is the live state of the container a page came from.
export function ContainerStatus({
  app,
  onOpen,
}: {
  app: WebApp | "missing" | "unreadable" | undefined;
  onOpen?: () => void;
}) {
  if (app === undefined) return null;
  if (app === "unreadable")
    return <Status tone="unknown">Server not checked</Status>;
  const [tone, words] = containerState(app === "missing" ? undefined : app);
  return onOpen && app !== "missing" ? (
    <button
      type="button"
      className="wv-status-link"
      onClick={onOpen}
      title={`Open the ${app.container} container`}
    >
      <Status tone={tone}>{words}</Status>
    </button>
  ) : (
    <Status tone={tone}>{words}</Status>
  );
}

// Frame shows one page in a sandboxed iframe, or says plainly why it
// cannot, with a way to open it in its own tab.
export function Frame({
  item,
  checks,
  reloads,
  onLoad,
}: {
  item: Item;
  checks: boolean;
  reloads: number;
  onLoad?: () => void;
}) {
  const result = useProbe(item.url, checks && !item.blocked);
  const [forced, setForced] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [slow, setSlow] = useState(false);
  const [checking, setChecking] = useState(false);
  const stop = barrier(item, result);
  const shown = !stop || (stop.kind === "refused" && forced);
  useEffect(() => {
    setLoaded(false);
    setSlow(false);
    if (!shown) return;
    const t = setTimeout(() => setSlow(true), 15000);
    return () => clearTimeout(t);
  }, [item.url, reloads, shown]);
  const host = hostOf(item.url);
  if (!shown && stop) {
    const Icon =
      stop.kind === "policy" ? Lock : stop.kind === "mixed" ? Unplug : ShieldX;
    return (
      <div className="wv-fallback" role="note">
        <span className="wv-fallback-icon" aria-hidden="true">
          <Icon size={22} />
        </span>
        <h4>
          {stop.kind === "policy"
            ? "The embed policy blocks this page"
            : stop.kind === "mixed"
              ? "This page can only open in its own tab"
              : `${host} does not allow embedding`}
        </h4>
        <p>{stop.reason}</p>
        <div className="wv-fallback-actions">
          <a
            className="wv-open"
            href={item.url}
            target="_blank"
            rel="noopener noreferrer"
          >
            <ExternalLink size={16} aria-hidden="true" />
            Open in a new tab
          </a>
          {stop.kind === "refused" && (
            <>
              <button
                type="button"
                className="text-button"
                onClick={() => setForced(true)}
              >
                Try embedding anyway
              </button>
              <button
                type="button"
                className="text-button"
                disabled={checking}
                onClick={() => {
                  setChecking(true);
                  void probe(item.url, true).finally(() => setChecking(false));
                }}
              >
                {checking ? "Checking…" : "Check again"}
              </button>
            </>
          )}
        </div>
      </div>
    );
  }
  const zoom = item.zoom || 100;
  return (
    <div className="wv-frame-host">
      <iframe
        key={reloads}
        src={item.url}
        title={`${item.title} (embedded page)`}
        sandbox={sandboxFor(item)}
        referrerPolicy="no-referrer"
        allow="fullscreen; clipboard-write"
        loading="lazy"
        onLoad={() => {
          setLoaded(true);
          onLoad?.();
        }}
        style={
          zoom < 100
            ? {
                width: `${10000 / zoom}%`,
                height: `${10000 / zoom}%`,
                transform: `scale(${zoom / 100})`,
              }
            : undefined
        }
      />
      {!loaded && (
        <div className="wv-veil" aria-live="polite">
          <span className="wv-spinner" aria-hidden="true" />
          <span>Loading {host}…</span>
          {slow && (
            <span className="wv-veil-slow">
              <Hourglass size={15} aria-hidden="true" />
              It is taking a while.{" "}
              <a href={item.url} target="_blank" rel="noopener noreferrer">
                Open it in a new tab
              </a>
            </span>
          )}
        </div>
      )}
      {result?.framing === "unknown" && result.error && loaded === false && (
        <p className="wv-advice">
          WeManageIt could not reach it ({result.error}); your browser may
          still.
        </p>
      )}
    </div>
  );
}

const rowRem = 2.5;

// Tile is one page on a grid board: a header with its identity and
// actions, the page, and handles to move and resize it.
export default function Tile({
  item,
  index,
  count,
  checks,
  app,
  dragging,
  onChange,
  onEdit,
  onRemove,
  onMove,
  onDragStart,
  onDragEnd,
  onDrop,
  onOpenContainer,
}: {
  item: Item;
  index: number;
  count: number;
  checks: boolean;
  app: WebApp | "missing" | "unreadable" | undefined;
  dragging: boolean;
  onChange: (next: Item) => void;
  onEdit: () => void;
  onRemove: () => void;
  onMove: (to: number) => void;
  onDragStart: () => void;
  onDragEnd: () => void;
  onDrop: () => void;
  onOpenContainer?: () => void;
}) {
  const ref = useRef<HTMLElement>(null);
  const [reloads, setReloads] = useState(0);
  const [full, setFull] = useState(false);
  const [size, setSize] = useState<{ w: number; h: number } | null>(null);
  const [over, setOver] = useState(false);
  const w = size?.w ?? item.w,
    h = size?.h ?? item.h;
  useEffect(() => {
    const change = () => setFull(document.fullscreenElement === ref.current);
    document.addEventListener("fullscreenchange", change);
    return () => document.removeEventListener("fullscreenchange", change);
  }, []);
  useEffect(() => {
    if (!item.refresh) return;
    const t = setInterval(() => {
      if (document.visibilityState === "visible") setReloads((n) => n + 1);
    }, item.refresh * 1000);
    return () => clearInterval(t);
  }, [item.refresh]);

  // Resizing snaps to the board's columns and rows.
  function startResize(e: ReactPointerEvent<HTMLButtonElement>) {
    const grid = ref.current?.parentElement;
    if (!grid) return;
    e.preventDefault();
    const handle = e.currentTarget;
    handle.setPointerCapture(e.pointerId);
    const style = getComputedStyle(grid);
    const gap = parseFloat(style.columnGap) || 16;
    const col = (grid.clientWidth - gap * 11) / 12;
    const rem = parseFloat(getComputedStyle(document.documentElement).fontSize);
    const row = rowRem * rem;
    const rowGap = parseFloat(style.rowGap) || gap;
    const start = { x: e.clientX, y: e.clientY, w: item.w, h: item.h };
    document.body.classList.add("wv-busy");
    let next = { w: item.w, h: item.h };
    const move = (ev: PointerEvent) => {
      next = {
        w: Math.min(
          12,
          Math.max(
            2,
            Math.round(
              (start.w * (col + gap) - gap + ev.clientX - start.x + gap) /
                (col + gap),
            ),
          ),
        ),
        h: Math.min(
          20,
          Math.max(
            3,
            Math.round(
              (start.h * (row + rowGap) + ev.clientY - start.y) /
                (row + rowGap),
            ),
          ),
        ),
      };
      setSize(next);
    };
    const up = () => {
      handle.removeEventListener("pointermove", move);
      handle.removeEventListener("pointerup", up);
      handle.removeEventListener("pointercancel", up);
      document.body.classList.remove("wv-busy");
      setSize(null);
      if (next.w !== item.w || next.h !== item.h)
        onChange({ ...item, ...next });
    };
    handle.addEventListener("pointermove", move);
    handle.addEventListener("pointerup", up);
    handle.addEventListener("pointercancel", up);
  }
  function resizeKeys(e: KeyboardEvent) {
    const d: Record<string, [number, number]> = {
      ArrowLeft: [-1, 0],
      ArrowRight: [1, 0],
      ArrowUp: [0, -1],
      ArrowDown: [0, 1],
    };
    const step = d[e.key];
    if (!step) return;
    e.preventDefault();
    const next = {
      w: Math.min(12, Math.max(2, item.w + step[0])),
      h: Math.min(20, Math.max(3, item.h + step[1])),
    };
    if (next.w !== item.w || next.h !== item.h) onChange({ ...item, ...next });
  }
  function moveKeys(e: KeyboardEvent) {
    if (e.key === "ArrowLeft" || e.key === "ArrowUp") {
      e.preventDefault();
      if (index > 0) onMove(index - 1);
    } else if (e.key === "ArrowRight" || e.key === "ArrowDown") {
      e.preventDefault();
      if (index < count - 1) onMove(index + 1);
    } else if (e.key === "Home") {
      e.preventDefault();
      onMove(0);
    } else if (e.key === "End") {
      e.preventDefault();
      onMove(count - 1);
    }
  }
  const width = widths.find(([n]) => n === item.w)?.[1] ?? `${item.w} columns`;
  const actions: RowAction[] = [
    { label: "Edit page…", onSelect: onEdit },
    {
      label: "Make wider",
      onSelect: () => onChange({ ...item, w: Math.min(12, item.w + 2) }),
      disabled: item.w >= 12,
    },
    {
      label: "Make narrower",
      onSelect: () => onChange({ ...item, w: Math.max(2, item.w - 2) }),
      disabled: item.w <= 2,
    },
    {
      label: "Make taller",
      onSelect: () => onChange({ ...item, h: Math.min(20, item.h + 2) }),
      disabled: item.h >= 20,
    },
    {
      label: "Make shorter",
      onSelect: () => onChange({ ...item, h: Math.max(3, item.h - 2) }),
      disabled: item.h <= 3,
    },
    {
      label: "Move earlier",
      onSelect: () => onMove(index - 1),
      disabled: index === 0,
    },
    {
      label: "Move later",
      onSelect: () => onMove(index + 1),
      disabled: index === count - 1,
    },
    { label: "Remove from board", onSelect: onRemove, danger: true },
  ];
  return (
    <article
      ref={ref}
      className={
        "wv-tile" +
        (dragging ? " is-dragging" : "") +
        (over ? " is-target" : "") +
        (full ? " is-full" : "")
      }
      style={{
        gridColumn: `span ${w}`,
        gridRow: `span ${h}`,
      }}
      aria-label={item.title}
      onDragOver={(e) => {
        e.preventDefault();
        e.dataTransfer.dropEffect = "move";
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setOver(false);
        onDrop();
      }}
    >
      <header className="wv-tile-head">
        <button
          type="button"
          className="icon-button wv-grip"
          aria-label={`Move ${item.title}, position ${index + 1} of ${count}. Arrow keys move it.`}
          draggable
          onDragStart={(e) => {
            e.dataTransfer.effectAllowed = "move";
            e.dataTransfer.setData("text/plain", item.id);
            if (ref.current) e.dataTransfer.setDragImage(ref.current, 24, 20);
            document.body.classList.add("wv-busy");
            onDragStart();
          }}
          onDragEnd={() => {
            document.body.classList.remove("wv-busy");
            onDragEnd();
          }}
          onKeyDown={moveKeys}
        >
          <GripVertical size={16} aria-hidden="true" />
        </button>
        <PageIcon item={item} />
        <div className="wv-tile-id">
          <h3 title={item.title}>{item.title}</h3>
          <span className="wv-tile-meta">
            <span className="wv-host">{hostOf(item.url)}</span>
            <ContainerStatus app={app} onOpen={onOpenContainer} />
          </span>
        </div>
        <div className="wv-tile-actions">
          <button
            type="button"
            className="icon-button"
            aria-label={`Reload ${item.title}`}
            title="Reload"
            onClick={() => setReloads((n) => n + 1)}
          >
            <RotateCw size={16} aria-hidden="true" />
          </button>
          <a
            className="icon-link"
            href={item.url}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`Open ${item.title} in a new tab`}
            title="Open in a new tab"
          >
            <ExternalLink size={16} aria-hidden="true" />
          </a>
          <button
            type="button"
            className="icon-button"
            aria-label={
              full ? "Leave full screen" : `Show ${item.title} full screen`
            }
            title={full ? "Leave full screen" : "Full screen"}
            onClick={() =>
              full
                ? void document.exitFullscreen()
                : void ref.current?.requestFullscreen().catch(() => {})
            }
          >
            {full ? (
              <Minimize2 size={16} aria-hidden="true" />
            ) : (
              <Maximize2 size={16} aria-hidden="true" />
            )}
          </button>
          <RowMenu label={item.title} actions={actions} />
        </div>
      </header>
      <div className="wv-frame">
        <Frame item={item} checks={checks} reloads={reloads} />
      </div>
      {size && (
        <span className="wv-size" aria-hidden="true">
          {size.w} × {size.h}
        </span>
      )}
      <button
        type="button"
        className="wv-resize"
        aria-label={`Resize ${item.title}: ${width}, ${item.h} rows tall. Arrow keys resize it.`}
        onPointerDown={startResize}
        onKeyDown={resizeKeys}
      />
    </article>
  );
}
