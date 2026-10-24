// Graph layout: elkjs in a Web Worker (decision 5), with a simple layered
// layout as the fallback when the worker cannot start.

export type Point = { x: number; y: number };
export type LayoutRequest = {
  id: number;
  nodes: { id: string }[];
  edges: { id: string; from: string; to: string }[];
  width: number;
  height: number;
};
export type LayoutResult = {
  id: number;
  positions: Record<string, Point>;
  routes: Record<string, Point[]>;
  width: number;
  height: number;
  error?: string;
};

// ELK runs in its own classic worker (elk-worker.min.js), so large maps
// never block the page; the page side is the small elk-api.
let elk: ELK | null = null;
let failed = false;

async function engine() {
  if (elk || failed) return elk;
  try {
    const [{ default: ElkApi }, { default: workerUrl }] = await Promise.all([
      import("elkjs/lib/elk-api.js"),
      import("elkjs/lib/elk-worker.min.js?url"),
    ]);
    elk = new ElkApi({ workerUrl });
  } catch {
    failed = true;
  }
  return elk;
}

type ELK = InstanceType<typeof import("elkjs/lib/elk-api.js").default>;

// layout positions the nodes, left to right.
export async function layout(
  nodes: { id: string }[],
  edges: { id: string; from: string; to: string }[],
  width: number,
  height: number,
): Promise<LayoutResult> {
  const id = ++seq;
  const fallback = () => layered(id, nodes, edges, width, height);
  const e = await engine();
  if (!e) return fallback();
  try {
    const graph = await Promise.race([
      e.layout({
        id: "root",
        layoutOptions: {
          "elk.algorithm": "layered",
          "elk.direction": "RIGHT",
          "elk.edgeRouting": "ORTHOGONAL",
          "elk.layered.spacing.nodeNodeBetweenLayers": "60",
          "elk.spacing.nodeNode": "24",
          "elk.separateConnectedComponents": "true",
        },
        children: nodes.map((n) => ({ id: n.id, width, height })),
        edges: edges.map((x) => ({
          id: x.id,
          sources: [x.from],
          targets: [x.to],
        })),
      }),
      new Promise<never>((_, reject) =>
        setTimeout(() => reject(new Error("timeout")), 8000),
      ),
    ]);
    return {
      id,
      positions: Object.fromEntries(
        (graph.children ?? []).map((c) => [c.id, { x: c.x ?? 0, y: c.y ?? 0 }]),
      ),
      routes: Object.fromEntries(
        (graph.edges ?? []).map((x) => {
          const sec = x.sections?.[0];
          const pts = sec
            ? [sec.startPoint, ...(sec.bendPoints ?? []), sec.endPoint]
            : [];
          return [x.id, pts.map((p) => ({ x: p.x, y: p.y }))];
        }),
      ),
      width: graph.width ?? 0,
      height: graph.height ?? 0,
    };
  } catch {
    return fallback();
  }
}

let seq = 0;

// layered is a longest-path layering with nodes stacked per layer: no
// crossing minimization, but readable for small graphs.
export function layered(
  id: number,
  nodes: { id: string }[],
  edges: { id: string; from: string; to: string }[],
  width: number,
  height: number,
): LayoutResult {
  const ids = new Set(nodes.map((n) => n.id));
  const out = new Map<string, string[]>();
  const indeg = new Map<string, number>();
  for (const n of nodes) {
    out.set(n.id, []);
    indeg.set(n.id, 0);
  }
  for (const e of edges) {
    if (!ids.has(e.from) || !ids.has(e.to) || e.from === e.to) continue;
    out.get(e.from)!.push(e.to);
    indeg.set(e.to, (indeg.get(e.to) ?? 0) + 1);
  }
  const layer = new Map<string, number>();
  const queue = nodes.filter((n) => !indeg.get(n.id)).map((n) => n.id);
  for (const n of queue) layer.set(n, 0);
  const remaining = new Map(indeg);
  while (queue.length) {
    const x = queue.shift()!;
    for (const y of out.get(x) ?? []) {
      layer.set(y, Math.max(layer.get(y) ?? 0, (layer.get(x) ?? 0) + 1));
      remaining.set(y, (remaining.get(y) ?? 1) - 1);
      if (remaining.get(y) === 0) queue.push(y);
    }
  }
  // Nodes in cycles get the next free layer.
  for (const n of nodes) if (!layer.has(n.id)) layer.set(n.id, 0);
  const columns = new Map<number, string[]>();
  for (const n of nodes) {
    const l = layer.get(n.id)!;
    if (!columns.has(l)) columns.set(l, []);
    columns.get(l)!.push(n.id);
  }
  const positions: Record<string, Point> = {};
  let maxY = 0;
  for (const [l, col] of columns) {
    col.forEach((n, i) => {
      positions[n] = { x: 20 + l * (width + 60), y: 20 + i * (height + 24) };
      maxY = Math.max(maxY, positions[n].y + height);
    });
  }
  const routes: Record<string, Point[]> = {};
  for (const e of edges) {
    const a = positions[e.from],
      b = positions[e.to];
    if (!a || !b) continue;
    routes[e.id] = [
      { x: a.x + width, y: a.y + height / 2 },
      { x: b.x, y: b.y + height / 2 },
    ];
  }
  return {
    id,
    positions,
    routes,
    width: 40 + columns.size * (width + 60),
    height: maxY + 20,
  };
}
