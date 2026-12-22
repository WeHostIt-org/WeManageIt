import {
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from "react";
import {
  clampSize,
  dragSize,
  keySize,
  type SplitOrientation,
} from "../lib/panes";

// Splitter resizes the pane beside it by pointer or keyboard. value is the
// pane's size in percent of the box the panes share: the splitter's parent,
// or its closest ancestor that matches within. usePane (lib/panes.ts) keeps
// the size.
export default function Splitter({
  label,
  value,
  min,
  max,
  floor,
  orientation,
  grow,
  onChange,
  area,
  within,
}: {
  label: string;
  value: number;
  /** The pane's bounds in percent. */
  min: number;
  max: number;
  /** The least the pane may be, in pixels. */
  floor: number;
  // vertical splits columns (drag sideways); horizontal splits rows.
  orientation: SplitOrientation;
  // grow is the drag direction that makes the pane larger.
  grow: 1 | -1;
  onChange: (size: number) => void;
  // area is the grid area the splitter sits in, where the grid names them.
  area?: string;
  within?: string;
}) {
  const self = useRef<HTMLDivElement>(null),
    start = useRef<{ at: number; size: number } | null>(null),
    [total, setTotal] = useState(0);
  const bounds = { min, max, floor };
  const box = () =>
    within ? self.current?.closest(within) : self.current?.parentElement;
  function room() {
    const el = box();
    if (!el) return 0;
    return orientation === "vertical" ? el.clientWidth : el.clientHeight;
  }
  // The size read out is the one that shows, floor included.
  useLayoutEffect(() => {
    setTotal(room());
    const el = box();
    if (!el || typeof ResizeObserver !== "function") return;
    const observer = new ResizeObserver(() => setTotal(room()));
    observer.observe(el);
    return () => observer.disconnect();
  }, [within, orientation]);
  const position = (e: PointerEvent) =>
    orientation === "vertical" ? e.clientX : e.clientY;
  function down(e: PointerEvent<HTMLDivElement>) {
    if (e.button !== 0) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    start.current = { at: position(e), size: clampSize(value, room(), bounds) };
  }
  function move(e: PointerEvent<HTMLDivElement>) {
    if (!start.current) return;
    const moved = position(e) - start.current.at;
    if (moved)
      onChange(dragSize(start.current.size, moved, grow, room(), bounds));
  }
  function key(e: KeyboardEvent<HTMLDivElement>) {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const next = keySize(
      e.key,
      e.shiftKey,
      value,
      orientation,
      grow,
      room(),
      bounds,
    );
    if (next === null) return;
    e.preventDefault();
    onChange(next);
  }
  const shown = Math.round(clampSize(value, total, bounds));
  return (
    <div
      ref={self}
      className={"pane-splitter " + orientation}
      style={area ? { gridArea: area } : undefined}
      role="separator"
      tabIndex={0}
      aria-label={label}
      aria-orientation={orientation}
      aria-valuenow={shown}
      aria-valuemin={Math.min(min, shown)}
      aria-valuemax={Math.max(max, shown)}
      aria-valuetext={`${shown}%`}
      onPointerDown={down}
      onPointerMove={move}
      onPointerUp={() => (start.current = null)}
      onPointerCancel={() => (start.current = null)}
      onKeyDown={key}
    />
  );
}
