import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
  type WheelEvent,
} from "react";
import { layout, type LayoutResult } from "./layout";
import { useWorkHeight } from "../../lib/workpane";

export type GraphViewNode = {
  id: string;
  label: string;
  // kind is a short second line ("Container", "Server").
  kind: string;
  // health is down, degraded, maintenance, ok or unknown; shown by icon
  // and word, never by colour alone.
  health?: string;
  // badge is a short extra mark ("2 incidents", "C1").
  badge?: string;
  outlined?: boolean;
};

export type GraphViewEdge = {
  id: string;
  from: string;
  to: string;
  label?: string;
  dashed?: boolean;
  faint?: boolean;
  // tone colours an overlay edge (good, warn or bad); its label always
  // says the same in words.
  tone?: "good" | "warn" | "bad";
};

const W = 190,
  H = 54;

const healthMark: Record<string, string> = {
  down: "✕ Down",
  degraded: "! Degraded",
  maintenance: "⚒ Maintenance",
  ok: "✓ OK",
  unknown: "? Unknown",
};

// GraphView draws a graph laid out left to right with elkjs (in a
// worker). It is shared by the service map and the Observability node
// graph. Every node is focusable; arrow keys follow edges, Enter selects.
export default function GraphView({
  nodes,
  edges,
  selected,
  onSelect,
  height: usual = 560,
  fill = false,
  label = "Graph",
}: {
  nodes: GraphViewNode[];
  edges: GraphViewEdge[];
  selected?: string;
  onSelect?: (id: string) => void;
  height?: number;
  // fill takes the rest of the window on a full page (lib/workpane.ts).
  fill?: boolean;
  label?: string;
}) {
  const box = useRef<HTMLDivElement>(null),
    height = useWorkHeight(box, usual, fill);
  const [result, setResult] = useState<LayoutResult | null>(null);
  const [view, setView] = useState({ x: 0, y: 0, k: 1 });
  const drag = useRef<{ x: number; y: number; vx: number; vy: number } | null>(
    null,
  );
  const refs = useRef(new Map<string, SVGGElement>());
  const key = useMemo(
    () =>
      nodes.map((n) => n.id).join(",") +
      "|" +
      edges.map((e) => e.from + ">" + e.to).join(","),
    [nodes, edges],
  );
  useEffect(() => {
    let live = true;
    void layout(
      nodes.map((n) => ({ id: n.id })),
      edges.map((e) => ({ id: e.id, from: e.from, to: e.to })),
      W,
      H,
    ).then((r) => {
      if (live) {
        setResult(r);
        setView({ x: 0, y: 0, k: 1 });
      }
    });
    return () => {
      live = false;
    };
  }, [key]);
  const neighbours = useMemo(() => {
    const m = new Map<string, { id: string; label: string }[]>();
    for (const e of edges) {
      for (const [a, b] of [
        [e.from, e.to],
        [e.to, e.from],
      ]) {
        if (!m.has(a)) m.set(a, []);
        m.get(a)!.push({ id: b, label: e.label ?? "" });
      }
    }
    return m;
  }, [edges]);
  const byId = useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);
  function focusNode(id: string) {
    refs.current.get(id)?.focus();
  }
  function keyDown(e: KeyboardEvent<SVGGElement>, id: string) {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      onSelect?.(id);
      return;
    }
    if (!["ArrowRight", "ArrowLeft", "ArrowUp", "ArrowDown"].includes(e.key))
      return;
    e.preventDefault();
    const list = neighbours.get(id) ?? [];
    if (!list.length || !result) return;
    const here = result.positions[id];
    // Arrow keys move to the nearest neighbour in that direction.
    const dir = {
      ArrowRight: [1, 0],
      ArrowLeft: [-1, 0],
      ArrowUp: [0, -1],
      ArrowDown: [0, 1],
    }[e.key]!;
    let best = "",
      score = Infinity;
    for (const n of list) {
      const p = result.positions[n.id];
      if (!p) continue;
      const dx = p.x - here.x,
        dy = p.y - here.y;
      const along = dx * dir[0] + dy * dir[1];
      if (along <= 0) continue;
      const s = Math.hypot(dx, dy) - along / 2;
      if (s < score) {
        score = s;
        best = n.id;
      }
    }
    if (best) focusNode(best);
  }
  function wheel(e: WheelEvent<SVGSVGElement>) {
    const k = Math.min(3, Math.max(0.2, view.k * (e.deltaY < 0 ? 1.1 : 0.9)));
    setView({ ...view, k });
  }
  function down(e: PointerEvent<SVGSVGElement>) {
    if ((e.target as Element).closest("g.gv-node")) return;
    drag.current = { x: e.clientX, y: e.clientY, vx: view.x, vy: view.y };
    (e.currentTarget as Element).setPointerCapture(e.pointerId);
  }
  function move(e: PointerEvent<SVGSVGElement>) {
    const d = drag.current;
    if (d)
      setView({
        ...view,
        x: d.vx + (e.clientX - d.x),
        y: d.vy + (e.clientY - d.y),
      });
  }
  if (!result)
    return (
      <div ref={box}>
        <div className="gv-loading" style={{ height }} role="status">
          Laying out {nodes.length} assets…
        </div>
      </div>
    );
  return (
    <div className="gv" ref={box} style={{ height }}>
      <div className="gv-zoom">
        <button
          className="icon-button"
          aria-label="Zoom in"
          onClick={() => setView({ ...view, k: Math.min(3, view.k * 1.2) })}
        >
          +
        </button>
        <button
          className="icon-button"
          aria-label="Zoom out"
          onClick={() => setView({ ...view, k: Math.max(0.2, view.k / 1.2) })}
        >
          −
        </button>
        <button
          className="icon-button"
          aria-label="Reset view"
          onClick={() => setView({ x: 0, y: 0, k: 1 })}
        >
          ⤢
        </button>
      </div>
      <svg
        role="group"
        aria-label={label}
        width="100%"
        height={height}
        onWheel={wheel}
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={() => (drag.current = null)}
      >
        <defs>
          <marker
            id="gv-arrow"
            viewBox="0 0 10 10"
            refX="9"
            refY="5"
            markerWidth="7"
            markerHeight="7"
            orient="auto-start-reverse"
          >
            <path d="M 0 0 L 10 5 L 0 10 z" className="gv-arrowhead" />
          </marker>
        </defs>
        <g transform={`translate(${view.x},${view.y}) scale(${view.k})`}>
          {edges.map((e) => {
            const pts = result.routes[e.id];
            if (!pts || pts.length < 2) return null;
            const mid = pts[Math.floor(pts.length / 2)];
            return (
              <g
                key={e.id}
                className={
                  "gv-edge" +
                  (e.dashed ? " dashed" : "") +
                  (e.faint ? " faint" : "") +
                  (e.tone ? " tone-" + e.tone : "")
                }
              >
                <polyline
                  points={pts.map((p) => p.x + "," + p.y).join(" ")}
                  markerEnd="url(#gv-arrow)"
                />
                {e.label && view.k >= 0.7 && (
                  <text x={mid.x + 4} y={mid.y - 4}>
                    {e.label}
                  </text>
                )}
              </g>
            );
          })}
          {nodes.map((n) => {
            const p = result.positions[n.id];
            if (!p) return null;
            const near = (neighbours.get(n.id) ?? [])
              .map((x) => byId.get(x.id)?.label)
              .filter(Boolean);
            return (
              <g
                key={n.id}
                ref={(el) => {
                  if (el) refs.current.set(n.id, el);
                  else refs.current.delete(n.id);
                }}
                className={
                  "gv-node h-" +
                  (n.health ?? "unknown") +
                  (n.id === selected ? " selected" : "") +
                  (n.outlined ? " outlined" : "")
                }
                transform={`translate(${p.x},${p.y})`}
                tabIndex={0}
                role="button"
                aria-pressed={n.id === selected}
                aria-label={`${n.label}, ${n.kind}${n.health ? ", " + n.health : ""}${n.badge ? ", " + n.badge : ""}. Connected to ${near.slice(0, 5).join(", ") || "nothing"}`}
                onClick={() => onSelect?.(n.id)}
                onKeyDown={(e) => keyDown(e, n.id)}
              >
                <rect width={W} height={H} rx={6} />
                <text x={10} y={20} className="gv-label">
                  {n.label.length > 26 ? n.label.slice(0, 25) + "…" : n.label}
                </text>
                <text x={10} y={38} className="gv-kind">
                  {n.kind}
                </text>
                {n.health && (
                  <text x={W - 8} y={38} textAnchor="end" className="gv-health">
                    {healthMark[n.health] ?? n.health}
                  </text>
                )}
                {n.badge && (
                  <text x={W - 8} y={18} textAnchor="end" className="gv-badge">
                    {n.badge}
                  </text>
                )}
              </g>
            );
          })}
        </g>
      </svg>
    </div>
  );
}
