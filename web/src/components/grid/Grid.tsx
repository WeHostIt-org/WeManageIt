import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from "react";
import { GripVertical } from "lucide-react";
import {
  compact,
  describe,
  moveTo,
  resizeTo,
  bottom,
  type Item,
  type Layout,
  type Limits,
} from "./layout";

type Drag = {
  id: string;
  mode: "move" | "resize";
  pointer: number;
  startX: number;
  startY: number;
  origin: Item;
  base: Layout;
  moved: boolean;
};

// Grid lays widgets out on a snapping grid. In edit mode each widget gets
// a grip, which moves it by pointer (mouse, pen or touch) or, picked up
// with Space, by the arrow keys (Shift+arrows resize), and a resize
// handle. Nothing here is drag-only: the widget menus offer the same
// moves (see the dashboard page).
export default function Grid({
  layout,
  cols,
  editing,
  limits,
  gravity = true,
  labels,
  onChange,
  renderItem,
}: {
  layout: Layout;
  cols: number;
  editing: boolean;
  limits: Limits;
  gravity?: boolean;
  labels: Record<string, string>;
  onChange: (layout: Layout) => void;
  renderItem: (id: string, grip: ReactNode) => ReactNode;
}) {
  const grid = useRef<HTMLDivElement>(null);
  const [preview, setPreview] = useState<Layout | null>(null),
    [drag, setDrag] = useState<Drag | null>(null),
    [held, setHeld] = useState<{ id: string; base: Layout } | null>(null),
    [said, setSaid] = useState("");
  const shown = preview ?? layout;
  useEffect(() => {
    if (!editing) {
      setPreview(null);
      setDrag(null);
      setHeld(null);
    }
  }, [editing]);

  // cell converts a pointer movement into whole columns and rows.
  function cell(dx: number, dy: number) {
    const el = grid.current;
    if (!el) return [0, 0];
    const style = getComputedStyle(el);
    const gapX = parseFloat(style.columnGap) || 0,
      gapY = parseFloat(style.rowGap) || 0,
      row = parseFloat(style.gridAutoRows) || 40;
    const colW = (el.clientWidth - gapX * (cols - 1)) / cols;
    return [Math.round(dx / (colW + gapX)), Math.round(dy / (row + gapY))];
  }

  function start(e: ReactPointerEvent, id: string, mode: Drag["mode"]) {
    if (!editing || e.button !== 0) return;
    const origin = layout.find((it) => it.i === id);
    if (!origin || origin.locked) return;
    e.preventDefault();
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    setHeld(null);
    setDrag({
      id,
      mode,
      pointer: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      origin,
      base: layout,
      moved: false,
    });
  }
  function move(e: ReactPointerEvent) {
    if (!drag || e.pointerId !== drag.pointer) return;
    const dx = e.clientX - drag.startX,
      dy = e.clientY - drag.startY;
    if (!drag.moved && Math.hypot(dx, dy) < 6) return;
    if (!drag.moved) setDrag({ ...drag, moved: true });
    const [cx, cy] = cell(dx, dy),
      o = drag.origin;
    setPreview(
      drag.mode === "move"
        ? moveTo(drag.base, o.i, o.x + cx, o.y + cy, cols, limits, gravity)
        : resizeTo(drag.base, o.i, o.w + cx, o.h + cy, cols, limits, gravity),
    );
  }
  function end(e: ReactPointerEvent) {
    if (!drag || e.pointerId !== drag.pointer) return;
    if (preview && drag.moved) {
      const done = compact(preview, gravity);
      onChange(done);
      const it = done.find((x) => x.i === drag.id);
      if (it)
        setSaid(`${labels[drag.id] ?? "Widget"} now at ${describe(it, cols)}`);
    }
    setPreview(null);
    setDrag(null);
  }
  function cancel() {
    setPreview(null);
    setDrag(null);
  }

  // Keyboard: Space or Enter picks a widget up or puts it down; arrows
  // move it, Shift+arrows resize it, Escape puts it back.
  function key(e: KeyboardEvent, id: string) {
    const name = labels[id] ?? "Widget";
    if (e.key === " " || e.key === "Enter") {
      e.preventDefault();
      if (held?.id === id) {
        const done = compact(preview ?? layout, gravity);
        onChange(done);
        const it = done.find((x) => x.i === id);
        setSaid(`${name} dropped at ${it ? describe(it, cols) : "its place"}`);
        setHeld(null);
        setPreview(null);
      } else {
        const it = layout.find((x) => x.i === id);
        if (!it || it.locked) {
          setSaid(`${name} is locked in place`);
          return;
        }
        setHeld({ id, base: layout });
        setPreview(null);
        setSaid(
          `${name} picked up at ${describe(it, cols)}. Arrows move it, Shift and arrows resize it, Space drops it, Escape cancels.`,
        );
      }
      return;
    }
    if (held?.id !== id) return;
    if (e.key === "Escape") {
      e.preventDefault();
      setHeld(null);
      setPreview(null);
      setSaid(`${name} put back`);
      return;
    }
    const step: Record<string, [number, number]> = {
      ArrowLeft: [-1, 0],
      ArrowRight: [1, 0],
      ArrowUp: [0, -1],
      ArrowDown: [0, 1],
    };
    const d = step[e.key];
    if (!d) return;
    e.preventDefault();
    const current = (preview ?? held.base).find((x) => x.i === id)!;
    const next = e.shiftKey
      ? resizeTo(
          held.base,
          id,
          current.w + d[0],
          current.h + d[1],
          cols,
          limits,
          gravity,
        )
      : moveTo(
          held.base,
          id,
          current.x + d[0],
          current.y + d[1],
          cols,
          limits,
          gravity,
        );
    setPreview(next);
    const it = next.find((x) => x.i === id)!;
    setSaid(`${name}: ${describe(it, cols)}`);
  }

  const rows = bottom(shown) + (editing ? 6 : 0);
  return (
    <>
      <div
        ref={grid}
        className={
          "dg-grid" +
          (editing ? " editing" : "") +
          (drag?.moved ? " dragging" : "")
        }
        style={{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }}
        onPointerMove={move}
        onPointerUp={end}
        onPointerCancel={cancel}
      >
        {shown
          .filter((it) => !it.hidden)
          .map((it) => {
            const active = drag?.id === it.i || held?.id === it.i;
            const grip = editing ? (
              <button
                type="button"
                className="dg-grip"
                aria-label={`Move or resize ${labels[it.i] ?? "widget"}`}
                aria-pressed={held?.id === it.i}
                aria-describedby="dg-grip-help"
                disabled={it.locked}
                onPointerDown={(e) => start(e, it.i, "move")}
                onKeyDown={(e) => key(e, it.i)}
                onBlur={() => {
                  if (held?.id === it.i) {
                    setHeld(null);
                    setPreview(null);
                  }
                }}
              >
                <GripVertical size={17} aria-hidden="true" />
              </button>
            ) : null;
            return (
              <div
                key={it.i}
                className={"dg-item" + (active ? " active" : "")}
                style={{
                  gridColumn: `${it.x + 1} / span ${it.w}`,
                  gridRow: `${it.y + 1} / span ${it.h}`,
                }}
              >
                {renderItem(it.i, grip)}
                {editing && !it.locked && (
                  <span
                    className="dg-resize"
                    aria-hidden="true"
                    onPointerDown={(e) => start(e, it.i, "resize")}
                  />
                )}
              </div>
            );
          })}
        {editing && rows > 0 && (
          <div
            className="dg-filler"
            aria-hidden="true"
            style={{ gridColumn: "1 / -1", gridRow: `${rows} / span 1` }}
          />
        )}
      </div>
      <p id="dg-grip-help" hidden>
        Press Space to pick up the widget; then arrows move it, Shift and arrows
        resize it, and Space drops it.
      </p>
      <p className="sr-only" aria-live="polite">
        {said}
      </p>
    </>
  );
}
