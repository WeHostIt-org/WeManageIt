// Node graph (design §2.1): services as nodes with their main figures as
// text and arcs for shares (errors), edges with rate and error figures.
// The layout is a layered grid (sources left, sinks right); NodeGraph
// takes plain nodes/edges arrays so a future elkjs layout can replace
// layoutGraph without changing callers. Frames follow Grafana's
// "nodes"/"edges" shape.
import { useMemo, useState } from "react";
import { fieldDisplayName, frameLength, type Frame } from "../lib/frames";
import { cssColour } from "../lib/palette";
import { PanelFigure } from "./common";
import type { PanelProps } from "./types";

export type GraphArc = { name: string; value: number; color: string };
export type GraphNode = {
  id: string;
  title: string;
  subTitle?: string;
  mainStat?: string;
  secondaryStat?: string;
  arcs?: GraphArc[];
  details?: Record<string, string>;
  color?: string;
};
export type GraphEdge = {
  id: string;
  source: string;
  target: string;
  mainStat?: string;
  secondaryStat?: string;
  details?: Record<string, string>;
  thickness?: number;
};
export type Positioned = { node: GraphNode; x: number; y: number };

// layoutGraph places nodes in layers by longest path from the sources.
// Cycles are broken by ignoring edges back to a node already on the path.
export function layoutGraph(
  nodes: GraphNode[],
  edges: GraphEdge[],
  opts: { gapX?: number; gapY?: number } = {},
): { pos: Map<string, Positioned>; width: number; height: number } {
  const gapX = opts.gapX ?? 170,
    gapY = opts.gapY ?? 110;
  const out = new Map<string, string[]>();
  const indeg = new Map<string, number>();
  for (const n of nodes) {
    out.set(n.id, []);
    indeg.set(n.id, 0);
  }
  for (const e of edges) {
    if (!out.has(e.source) || !out.has(e.target) || e.source === e.target)
      continue;
    out.get(e.source)!.push(e.target);
    indeg.set(e.target, (indeg.get(e.target) ?? 0) + 1);
  }
  const rank = new Map<string, number>();
  const onPath = new Set<string>();
  const visit = (id: string, r: number) => {
    if (onPath.has(id)) return;
    if ((rank.get(id) ?? -1) >= r) return;
    rank.set(id, r);
    if (r > nodes.length) return;
    onPath.add(id);
    for (const t of out.get(id) ?? []) visit(t, r + 1);
    onPath.delete(id);
  };
  const sources = nodes.filter((n) => !indeg.get(n.id));
  (sources.length ? sources : nodes.slice(0, 1)).forEach((n) => visit(n.id, 0));
  for (const n of nodes) if (!rank.has(n.id)) visit(n.id, 0);
  const layers: string[][] = [];
  for (const n of nodes) {
    const r = rank.get(n.id) ?? 0;
    (layers[r] ??= []).push(n.id);
  }
  const pos = new Map<string, Positioned>();
  const byId = new Map(nodes.map((n) => [n.id, n]));
  const tallest = Math.max(1, ...layers.map((l) => l?.length ?? 0));
  layers.forEach((layer, r) => {
    (layer ?? []).forEach((id, k) => {
      const offset = ((tallest - layer.length) * gapY) / 2;
      pos.set(id, {
        node: byId.get(id)!,
        x: 70 + r * gapX,
        y: 60 + offset + k * gapY,
      });
    });
  });
  return {
    pos,
    width: 140 + Math.max(0, layers.length - 1) * gapX,
    height: 120 + (tallest - 1) * gapY,
  };
}

const R = 30;

function arcPath(cx: number, cy: number, r: number, f0: number, f1: number) {
  const a0 = -Math.PI / 2 + f0 * Math.PI * 2,
    a1 = -Math.PI / 2 + f1 * Math.PI * 2;
  const large = f1 - f0 > 0.5 ? 1 : 0;
  if (f1 - f0 >= 0.9999)
    return `M${cx},${cy - r}a${r},${r} 0 1 1 0,${2 * r}a${r},${r} 0 1 1 0,${-2 * r}`;
  return `M${cx + r * Math.cos(a0)},${cy + r * Math.sin(a0)}A${r},${r} 0 ${large} 1 ${cx + r * Math.cos(a1)},${cy + r * Math.sin(a1)}`;
}

export function NodeGraph({
  nodes,
  edges,
  width,
  height,
  onSelect,
  keepColours,
  label,
}: {
  nodes: GraphNode[];
  edges: GraphEdge[];
  width: number;
  height: number;
  onSelect?: (kind: "node" | "edge", id: string) => void;
  keepColours?: boolean;
  label: string;
}) {
  const {
    pos,
    width: gw,
    height: gh,
  } = useMemo(() => layoutGraph(nodes, edges), [nodes, edges]);
  const [focus, setFocus] = useState<string | null>(null);
  const vw = Math.max(gw, 200),
    vh = Math.max(gh, 120);
  const related = (id: string) =>
    !focus ||
    focus === id ||
    edges.some(
      (e) =>
        (e.source === focus && e.target === id) ||
        (e.target === focus && e.source === id),
    );
  return (
    <svg
      className="obs-nodegraph"
      width={width}
      height={height}
      viewBox={`0 0 ${vw} ${vh}`}
      preserveAspectRatio="xMidYMid meet"
      role="group"
      aria-label={label}
    >
      <defs>
        <marker
          id="obs-arrow"
          viewBox="0 0 10 10"
          refX="9"
          refY="5"
          markerWidth="7"
          markerHeight="7"
          orient="auto-start-reverse"
        >
          <path d="M0,0L10,5L0,10z" className="obs-edge-arrow" />
        </marker>
      </defs>
      {edges.map((e) => {
        const a = pos.get(e.source),
          b = pos.get(e.target);
        if (!a || !b) return null;
        const dx = b.x - a.x,
          dy = b.y - a.y;
        const len = Math.hypot(dx, dy) || 1;
        const x1 = a.x + (dx / len) * (R + 4),
          y1 = a.y + (dy / len) * (R + 4),
          x2 = b.x - (dx / len) * (R + 6),
          y2 = b.y - (dy / len) * (R + 6);
        const dim = focus && e.source !== focus && e.target !== focus;
        return (
          <g key={e.id} className={"obs-edge" + (dim ? " dim" : "")}>
            <line
              x1={x1}
              y1={y1}
              x2={x2}
              y2={y2}
              markerEnd="url(#obs-arrow)"
              strokeWidth={Math.max(1, Math.min(6, e.thickness ?? 1.5))}
            />
            {(e.mainStat || e.secondaryStat) && (
              <text
                x={(x1 + x2) / 2}
                y={(y1 + y2) / 2 - 6}
                textAnchor="middle"
                className="obs-edge-label"
              >
                {[e.mainStat, e.secondaryStat].filter(Boolean).join(" · ")}
              </text>
            )}
          </g>
        );
      })}
      {[...pos.values()].map(({ node, x, y }) => {
        const total = (node.arcs ?? []).reduce(
          (t, a) => t + Math.max(0, a.value),
          0,
        );
        let at = 0;
        const desc = [
          node.title,
          node.subTitle,
          node.mainStat,
          node.secondaryStat,
          ...(node.arcs ?? [])
            .filter((a) => a.value > 0)
            .map((a) => `${a.name} ${(a.value * 100).toFixed(0)}%`),
        ]
          .filter(Boolean)
          .join(", ");
        return (
          <g
            key={node.id}
            className={"obs-node" + (related(node.id) ? "" : " dim")}
            transform={`translate(${x},${y})`}
            tabIndex={0}
            role="button"
            aria-label={desc}
            onClick={() => onSelect?.("node", node.id)}
            onKeyDown={(ev) =>
              (ev.key === "Enter" || ev.key === " ") &&
              (ev.preventDefault(), onSelect?.("node", node.id))
            }
            onMouseEnter={() => setFocus(node.id)}
            onMouseLeave={() => setFocus(null)}
            onFocus={() => setFocus(node.id)}
            onBlur={() => setFocus(null)}
          >
            <circle r={R} className="obs-node-circle" />
            {total > 0 &&
              (node.arcs ?? []).map((a, k) => {
                const f0 = at,
                  f1 = at + Math.max(0, a.value) / Math.max(1, total);
                at = f1;
                return f1 > f0 ? (
                  <path
                    key={k}
                    d={arcPath(0, 0, R, f0, f1)}
                    style={{ stroke: cssColour(a.color, keepColours) }}
                    className="obs-node-arc"
                  />
                ) : null;
              })}
            <text
              y={node.secondaryStat ? -3 : 4}
              textAnchor="middle"
              className="obs-node-stat"
            >
              {node.mainStat ?? ""}
            </text>
            {node.secondaryStat && (
              <text y={12} textAnchor="middle" className="obs-node-stat2">
                {node.secondaryStat}
              </text>
            )}
            <text y={R + 16} textAnchor="middle" className="obs-node-title">
              {node.title}
            </text>
            {node.subTitle && (
              <text y={R + 30} textAnchor="middle" className="obs-node-sub">
                {node.subTitle}
              </text>
            )}
          </g>
        );
      })}
    </svg>
  );
}

// graphFromFrames reads Grafana's nodes and edges frames.
export function graphFromFrames(frames: Frame[]): {
  nodes: GraphNode[];
  edges: GraphEdge[];
} {
  const nodesF = frames.find(
    (f) => f.name === "nodes" || f.meta?.type === "node-graph-nodes",
  );
  const edgesF = frames.find(
    (f) => f.name === "edges" || f.meta?.type === "node-graph-edges",
  );
  const col = (f: Frame | undefined, n: string) =>
    f?.fields.find((x) => x.name.toLowerCase() === n.toLowerCase());
  const fmt = (f: Frame, field: any, i: number) => {
    const v = field?.values[i];
    if (v === null || v === undefined) return undefined;
    const unit = field.config?.unit;
    const name = field.config?.displayName ?? "";
    const text =
      typeof v === "number"
        ? (Math.round(v * 100) / 100).toString()
        : String(v);
    return `${text}${unit && !/^(none|short)$/.test(unit) ? " " + unit : ""}${name ? " " + name : ""}`.trim();
  };
  const nodes: GraphNode[] = [];
  if (nodesF) {
    const id = col(nodesF, "id");
    for (let i = 0; i < frameLength(nodesF); i++) {
      const arcs: GraphArc[] = nodesF.fields
        .filter((f) => f.name.startsWith("arc__"))
        .map((f) => ({
          name: f.config?.displayName ?? f.name.slice(5),
          value: Number(f.values[i] ?? 0),
          color:
            f.config?.color?.fixedColor ??
            (f.name.includes("error") || f.name.includes("fail")
              ? "red"
              : "green"),
        }));
      const details: Record<string, string> = {};
      for (const f of nodesF.fields)
        if (
          f.name.startsWith("detail__") &&
          f.values[i] !== null &&
          f.values[i] !== undefined
        )
          details[f.config?.displayName ?? f.name.slice(8)] = String(
            f.values[i],
          );
      nodes.push({
        id: String(id?.values[i] ?? i),
        title: String(col(nodesF, "title")?.values[i] ?? id?.values[i] ?? i),
        subTitle: col(nodesF, "subtitle")?.values[i] ?? undefined,
        mainStat: fmt(nodesF, col(nodesF, "mainstat"), i),
        secondaryStat: fmt(nodesF, col(nodesF, "secondarystat"), i),
        arcs,
        details,
        color: col(nodesF, "color")?.values[i] ?? undefined,
      });
    }
  }
  const edges: GraphEdge[] = [];
  if (edgesF) {
    for (let i = 0; i < frameLength(edgesF); i++) {
      const details: Record<string, string> = {};
      for (const f of edgesF.fields)
        if (
          f.name.startsWith("detail__") &&
          f.values[i] !== null &&
          f.values[i] !== undefined
        )
          details[fieldDisplayName(f, edgesF).replace(/^detail__/, "")] =
            String(f.values[i]);
      const source = String(col(edgesF, "source")?.values[i]);
      const target = String(col(edgesF, "target")?.values[i]);
      edges.push({
        id: String(col(edgesF, "id")?.values[i] ?? `${source}->${target}`),
        source,
        target,
        mainStat: fmt(edgesF, col(edgesF, "mainstat"), i),
        secondaryStat: fmt(edgesF, col(edgesF, "secondarystat"), i),
        details,
        thickness: Number(col(edgesF, "thickness")?.values[i] ?? 1.5),
      });
    }
    // Nodes only named by edges still appear.
    for (const e of edges)
      for (const id of [e.source, e.target])
        if (!nodes.some((n) => n.id === id)) nodes.push({ id, title: id });
  }
  return { nodes, edges };
}

export default function NodeGraphPanel(props: PanelProps) {
  const { frames, width, height, title, keepColours, onSelect } = props;
  const { nodes, edges } = useMemo(() => graphFromFrames(frames), [frames]);
  const summary = nodes.length
    ? `${title}: ${nodes.length} nodes and ${edges.length} edges. ` +
      nodes
        .slice(0, 15)
        .map(
          (n) =>
            `${n.title}${n.mainStat ? `: ${n.mainStat}` : ""}${n.secondaryStat ? `, ${n.secondaryStat}` : ""}`,
        )
        .join(". ") +
      "."
    : `${title}: no nodes.`;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frames}
      keepColours={keepColours}
      className="obs-nodegraph-panel"
    >
      {nodes.length ? (
        <NodeGraph
          nodes={nodes}
          edges={edges}
          width={width}
          height={Math.max(80, height - 8)}
          onSelect={onSelect}
          keepColours={keepColours}
          label={title}
        />
      ) : (
        <p className="obs-empty">No nodes to draw.</p>
      )}
    </PanelFigure>
  );
}
