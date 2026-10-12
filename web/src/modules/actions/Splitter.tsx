import { useRef, type KeyboardEvent, type PointerEvent } from "react";

// Splitter resizes the pane beside it by pointer or keyboard. value is the
// pane's size in pixels; direction says which way growing the pane drags.
export default function Splitter({
  label,
  value,
  min,
  max,
  orientation,
  grow,
  onChange,
  area,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  // vertical splits columns (drag sideways); horizontal splits rows.
  orientation: "vertical" | "horizontal";
  // grow is the drag direction that makes the pane larger.
  grow: 1 | -1;
  onChange: (size: number) => void;
  // area is the grid area the splitter sits in.
  area: string;
}) {
  const start = useRef<{ at: number; size: number } | null>(null);
  const clamp = (n: number) => Math.round(Math.min(max, Math.max(min, n)));
  const position = (e: PointerEvent) =>
    orientation === "vertical" ? e.clientX : e.clientY;
  function down(e: PointerEvent<HTMLDivElement>) {
    if (e.button !== 0) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    start.current = { at: position(e), size: value };
  }
  function move(e: PointerEvent<HTMLDivElement>) {
    if (!start.current) return;
    onChange(
      clamp(start.current.size + (position(e) - start.current.at) * grow),
    );
  }
  function key(e: KeyboardEvent<HTMLDivElement>) {
    const step = e.shiftKey ? 64 : 16;
    const less = orientation === "vertical" ? "ArrowLeft" : "ArrowUp",
      more = orientation === "vertical" ? "ArrowRight" : "ArrowDown";
    let next: number | null = null;
    if (e.key === less) next = value - step * grow;
    else if (e.key === more) next = value + step * grow;
    else if (e.key === "Home") next = min;
    else if (e.key === "End") next = max;
    if (next === null) return;
    e.preventDefault();
    onChange(clamp(next));
  }
  return (
    <div
      className={"studio-splitter " + orientation}
      style={{ gridArea: area }}
      role="separator"
      tabIndex={0}
      aria-label={label}
      aria-orientation={orientation}
      aria-valuenow={value}
      aria-valuemin={min}
      aria-valuemax={max}
      onPointerDown={down}
      onPointerMove={move}
      onPointerUp={() => (start.current = null)}
      onPointerCancel={() => (start.current = null)}
      onKeyDown={key}
    />
  );
}
