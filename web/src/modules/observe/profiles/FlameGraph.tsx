// FlameGraph draws a profile's stacks on a canvas: the root on top, each
// call below its caller, widths by share. Click (or Enter) zooms into a
// box, hovering (or moving with the arrow keys) tells its Self and Total.
// Colours come from the chart palette tokens, by package, or red and green
// by change in share for a diff; search dims everything that doesn't
// match. The Top Table beside it is the accessible alternative.
import { useEffect, useId, useRef, useState } from "react";
import { paletteVar, resolveColour, withAlpha } from "../lib/palette";
import { useThemeVersion } from "../panels/common";
import {
  boxAt,
  colourIndex,
  diffTone,
  formatProfileValue,
  maxShareChange,
  placeIn,
  shareChange,
  shareText,
  type Layout,
  type View,
} from "./flame";

const ROW = 20;

// useWidth measures an element's width (the pages' own helper lives with
// the editors, which panels must not pull in).
export function useWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    setWidth(el.clientWidth);
    return () => ro.disconnect();
  }, []);
  return [ref, width] as const;
}
const HUES = ["blue", "teal", "green", "yellow", "orange", "red", "purple"];

type Hover = { index: number; left: number; top: number } | null;

export function describeBox(l: Layout, index: number): string {
  const b = l.boxes[index];
  if (!b) return "";
  const v = (n: number) => formatProfileValue(n, l.unit);
  if (l.diff)
    return `${b.label}: baseline ${shareText(b.total, l.total)}, comparison ${shareText(b.totalRight ?? 0, l.totalRight)} of all samples`;
  return `${b.label}: total ${v(b.total)} (${shareText(b.total, l.total)}), self ${v(b.self)} (${shareText(b.self, l.total)})`;
}

export default function FlameGraph({
  layout: l,
  view,
  hits,
  marked = null,
  onZoom,
  onHover,
  maxHeight = 520,
  label,
}: {
  layout: Layout;
  view: View;
  // Boxes a search matches; the others are dimmed. null: no search.
  hits: Set<number> | null;
  // A box to outline (the Top Table's choice).
  marked?: number | null;
  onZoom: (index: number) => void;
  onHover?: (hovering: boolean) => void;
  maxHeight?: number;
  label: string;
}) {
  const [wrap, width] = useWidth<HTMLDivElement>();
  const canvas = useRef<HTMLCanvasElement>(null);
  const theme = useThemeVersion();
  const [hover, setHover] = useState<Hover>(null);
  // The keyboard's box; -1 until the canvas is used from the keyboard.
  const [cursor, setCursor] = useState(-1);
  const status = useId();
  const height = Math.max(1, l.levels) * ROW;

  useEffect(() => {
    const c = canvas.current;
    if (!c || width <= 0) return;
    const dpr = window.devicePixelRatio || 1;
    c.width = Math.round(width * dpr);
    c.height = Math.round(height * dpr);
    c.style.width = `${width}px`;
    c.style.height = `${height}px`;
    const g = c.getContext("2d");
    if (!g) return;
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, width, height);
    const family = getComputedStyle(c).fontFamily || "sans-serif";
    g.font = `12px ${family}`;
    g.textBaseline = "middle";
    const charW = g.measureText("abcdefghijklmnopqrstuvwxyz").width / 26 || 7;
    const fg = resolveColour("var(--foreground)");
    const muted = resolveColour("var(--secondary)");
    const gray = resolveColour(paletteVar("gray"));
    const red = resolveColour(paletteVar("red"));
    const green = resolveColour(paletteVar("green"));
    const accent = resolveColour("var(--cyan)");
    const hues = HUES.map((h) => resolveColour(paletteVar(h)));
    const maxChange = l.diff ? maxShareChange(l) : 0;
    const fill = (i: number) => {
      const b = l.boxes[i];
      if (hits && !hits.has(i)) return withAlpha(gray, 0.14);
      if (b.level === 0 && b.label === "total") return withAlpha(gray, 0.35);
      if (l.diff) {
        const t = diffTone(shareChange(b, l.total, l.totalRight), maxChange);
        if (t.sign === 0) return withAlpha(gray, 0.3);
        return withAlpha(t.sign > 0 ? red : green, 0.2 + 0.5 * t.strength);
      }
      // Seven hues at two strengths: fourteen package colours.
      const k = colourIndex(b.label, hues.length * 2);
      return withAlpha(hues[k % hues.length], k < hues.length ? 0.62 : 0.4);
    };
    for (let level = 0; level < l.levels; level++) {
      const y = level * ROW;
      for (const i of l.byLevel[level] ?? []) {
        const p = placeIn(l, view, i);
        if (!p) continue;
        const x = Math.max(0, p.x * width);
        const w = Math.min(width, (p.x + p.w) * width) - x;
        if (w < 0.6) continue;
        g.fillStyle = fill(i);
        g.fillRect(x, y, Math.max(0.6, w - 1), ROW - 1);
        if (i === marked || i === cursor || i === hover?.index) {
          g.strokeStyle = i === hover?.index ? fg : accent;
          g.lineWidth = 1.5;
          g.strokeRect(x + 0.75, y + 0.75, Math.max(0, w - 2.5), ROW - 2.5);
        }
        if (w > 28) {
          const room = Math.floor((w - 8) / charW);
          const text = l.boxes[i].label;
          g.fillStyle = hits && !hits.has(i) ? muted : fg;
          g.fillText(
            text.length > room
              ? text.slice(0, Math.max(1, room - 1)) + "…"
              : text,
            x + 4,
            y + ROW / 2,
          );
        }
      }
    }
  }, [l, view, hits, marked, cursor, hover?.index, width, height, theme]);

  const at = (clientX: number, clientY: number) => {
    const r = canvas.current?.getBoundingClientRect();
    if (!r || width <= 0) return null;
    const x = clientX - r.left,
      y = clientY - r.top;
    const index = boxAt(l, view, Math.floor(y / ROW), x / width);
    return index < 0 ? null : { index, left: x, top: y };
  };

  // Keyboard: arrows walk the boxes in view, Enter zooms, Escape resets.
  const visible = (i: number) => i >= 0 && placeIn(l, view, i) !== null;
  const move = (key: string) => {
    const from =
      cursor >= 0
        ? cursor
        : view.focus >= 0
          ? view.focus
          : (l.byLevel[0]?.[0] ?? -1);
    if (from < 0) return -1;
    const b = l.boxes[from];
    if (cursor < 0) return from;
    if (key === "ArrowUp") return visible(b.parent) ? b.parent : from;
    if (key === "ArrowDown") {
      const kids = b.children
        .filter(visible)
        .sort((x, y) => l.boxes[y].total - l.boxes[x].total);
      return kids[0] ?? from;
    }
    const row = (l.byLevel[b.level] ?? []).filter(visible);
    const k = row.indexOf(from);
    if (key === "ArrowLeft") return row[k - 1] ?? from;
    if (key === "ArrowRight") return row[k + 1] ?? from;
    return from;
  };
  const shown: Hover =
    hover ?? (cursor >= 0 && placeIn(l, view, cursor) ? pos(cursor) : null);
  function pos(i: number): Hover {
    const p = placeIn(l, view, i);
    if (!p) return null;
    return {
      index: i,
      left: Math.max(0, p.x) * width + 8,
      top: l.boxes[i].level * ROW + ROW,
    };
  }

  return (
    <div className="ox-flame" ref={wrap} style={{ maxHeight }}>
      <canvas
        ref={canvas}
        tabIndex={0}
        role="application"
        aria-roledescription="flame graph"
        aria-label={`${label}. Arrow keys move between functions, Enter zooms in, Escape resets the zoom. The Top Table lists the same functions.`}
        aria-describedby={status}
        onMouseMove={(e) => setHover(at(e.clientX, e.clientY))}
        onMouseEnter={() => onHover?.(true)}
        onMouseLeave={() => {
          setHover(null);
          onHover?.(false);
        }}
        onClick={(e) => {
          const h = at(e.clientX, e.clientY);
          if (!h) return;
          const b = l.boxes[h.index];
          onZoom(b.level === 0 ? -1 : h.index);
        }}
        onBlur={() => setCursor(-1)}
        onKeyDown={(e) => {
          if (
            ["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"].includes(e.key)
          ) {
            e.preventDefault();
            setCursor(move(e.key));
          } else if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            const i = cursor >= 0 ? cursor : -1;
            if (i >= 0) onZoom(l.boxes[i].level === 0 ? -1 : i);
          } else if (e.key === "Escape") {
            onZoom(-1);
          }
        }}
      />
      <p id={status} className="sr-only" aria-live="polite">
        {cursor >= 0 ? describeBox(l, cursor) : ""}
      </p>
      {shown && width > 0 && (
        <FlameTip
          layout={l}
          index={shown.index}
          left={shown.left}
          top={shown.top}
          width={width}
        />
      )}
    </div>
  );
}

function FlameTip({
  layout: l,
  index,
  left,
  top,
  width,
}: {
  layout: Layout;
  index: number;
  left: number;
  top: number;
  width: number;
}) {
  const b = l.boxes[index];
  const v = (n: number) => formatProfileValue(n, l.unit);
  const flip = left > width * 0.6;
  const change = l.diff ? shareChange(b, l.total, l.totalRight) : 0;
  return (
    <div
      className="obs-tooltip ox-flame-tip"
      aria-hidden="true"
      style={{
        left: flip ? undefined : left + 14,
        right: flip ? width - left + 14 : undefined,
        top: top + 8,
      }}
    >
      <strong>{b.label}</strong>
      {l.diff ? (
        <dl>
          <dt>Baseline</dt>
          <dd>
            {v(b.total)} ({shareText(b.total, l.total)})
          </dd>
          <dt>Comparison</dt>
          <dd>
            {v(b.totalRight ?? 0)} ({shareText(b.totalRight ?? 0, l.totalRight)}
            )
          </dd>
          <dt>Change</dt>
          <dd>{changeText(change)}</dd>
        </dl>
      ) : (
        <dl>
          <dt>Total</dt>
          <dd>
            {v(b.total)} ({shareText(b.total, l.total)})
          </dd>
          <dt>Self</dt>
          <dd>
            {v(b.self)} ({shareText(b.self, l.total)})
          </dd>
        </dl>
      )}
    </div>
  );
}

// changeText says a share change in percentage points, with its direction
// in words (colour is never the only cue).
export function changeText(change: number) {
  const pp = change * 100;
  if (Math.abs(pp) < 0.1) return "About the same";
  return `${pp > 0 ? "+" : "−"}${Math.abs(pp).toFixed(2)} points (${pp > 0 ? "more" : "less"} in Comparison)`;
}
