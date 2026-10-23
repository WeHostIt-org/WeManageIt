// Lays out a graph with elkjs (layered, left to right) off the main
// thread, so large maps never block the page (service map design §10.3).
import ELK from "elkjs/lib/elk.bundled.js";
import type { LayoutRequest, LayoutResult } from "./layout";

const elk = new ELK();

self.onmessage = async (e: MessageEvent<LayoutRequest>) => {
  const { id, nodes, edges, width, height } = e.data;
  try {
    const graph = await elk.layout({
      id: "root",
      layoutOptions: {
        "elk.algorithm": "layered",
        "elk.direction": "RIGHT",
        "elk.edgeRouting": "ORTHOGONAL",
        "elk.layered.spacing.nodeNodeBetweenLayers": "60",
        "elk.spacing.nodeNode": "24",
        "elk.layered.nodePlacement.strategy": "BRANDES_KOEPF",
        "elk.separateConnectedComponents": "true",
      },
      children: nodes.map((n) => ({ id: n.id, width, height })),
      edges: edges.map((x) => ({
        id: x.id,
        sources: [x.from],
        targets: [x.to],
      })),
    });
    const result: LayoutResult = {
      id,
      positions: Object.fromEntries(
        (graph.children ?? []).map((c) => [c.id, { x: c.x ?? 0, y: c.y ?? 0 }]),
      ),
      routes: Object.fromEntries(
        (graph.edges ?? []).map((x) => {
          const s = x.sections?.[0];
          const pts = s
            ? [s.startPoint, ...(s.bendPoints ?? []), s.endPoint]
            : [];
          return [x.id, pts.map((p) => ({ x: p.x, y: p.y }))];
        }),
      ),
      width: graph.width ?? 0,
      height: graph.height ?? 0,
    };
    (self as unknown as Worker).postMessage(result);
  } catch (err) {
    (self as unknown as Worker).postMessage({ id, error: String(err) });
  }
};
