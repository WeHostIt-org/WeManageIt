// Tidy Up: an ELK layered layout of a graph Flow, left to right, with
// each group laid out as one block so its nodes stay together.

import type { Graph } from "./graph";

type Size = { width: number; height: number };
type ElkNode = {
  id: string;
  width?: number;
  height?: number;
  x?: number;
  y?: number;
  children?: ElkNode[];
  layoutOptions?: Record<string, string>;
};
type ELK = { layout(graph: unknown): Promise<ElkNode> };

let elk: ELK | null = null;
async function engine(): Promise<ELK> {
  if (elk) return elk;
  const [{ default: ElkApi }, { default: workerUrl }] = await Promise.all([
    import("elkjs/lib/elk-api.js"),
    import("elkjs/lib/elk-worker.min.js?url"),
  ]);
  elk = new ElkApi({ workerUrl }) as unknown as ELK;
  return elk;
}

// tidy returns new positions for the graph's nodes, keeping the top-left
// corner of the current drawing where it is.
export async function tidy(
  g: Graph,
  size: (id: string) => Size,
): Promise<Record<string, [number, number]>> {
  if (!g.nodes.length) return {};
  const inGroup = new Map<string, string>();
  for (const x of g.groups ?? [])
    for (const m of x.modules) inGroup.set(m, x.id);
  const leaf = (id: string): ElkNode => ({ id, ...size(id) });
  const children: ElkNode[] = [];
  for (const x of g.groups ?? []) {
    const members = x.modules.filter((m) => g.nodes.some((n) => n.id === m));
    if (members.length)
      children.push({
        id: "group:" + x.id,
        layoutOptions: { "elk.padding": "[top=40,left=24,bottom=24,right=24]" },
        children: members.map(leaf),
      });
  }
  for (const n of g.nodes) if (!inGroup.has(n.id)) children.push(leaf(n.id));
  const e = await engine();
  const out = await Promise.race([
    e.layout({
      id: "root",
      layoutOptions: {
        "elk.algorithm": "layered",
        "elk.direction": "RIGHT",
        "elk.hierarchyHandling": "INCLUDE_CHILDREN",
        "elk.layered.spacing.nodeNodeBetweenLayers": "80",
        "elk.spacing.nodeNode": "40",
        "elk.layered.nodePlacement.strategy": "BRANDES_KOEPF",
        "elk.separateConnectedComponents": "true",
      },
      children,
      edges: g.edges.map((x) => ({
        id: x.id,
        sources: [x.source],
        targets: [x.target],
      })),
    }),
    new Promise<never>((_, reject) =>
      setTimeout(() => reject(new Error("Tidy Up took too long.")), 8000),
    ),
  ]);
  const left = Math.min(...g.nodes.map((n) => n.position[0])),
    top = Math.min(...g.nodes.map((n) => n.position[1]));
  const moves: Record<string, [number, number]> = {};
  const walk = (list: ElkNode[] | undefined, dx: number, dy: number) => {
    for (const c of list ?? []) {
      const x = dx + (c.x ?? 0),
        y = dy + (c.y ?? 0);
      if (c.children?.length) walk(c.children, x, y);
      else moves[c.id] = [Math.round(left + x), Math.round(top + y)];
    }
  };
  walk(out.children, 0, 0);
  return moves;
}
