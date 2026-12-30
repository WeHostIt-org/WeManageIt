// ModelGraph lays models out by depth: each column is one step further
// from the sources. Pipelines and dbt projects draw their graphs with it.
import { useMemo, type ReactNode } from "react";

export type GraphNode = {
  id: string;
  name: string;
  reads: string[];
  meta: string;
  status?: ReactNode;
  // open says that choosing the node shows its details.
  open?: boolean;
};

const step = { x: 236, y: 84 };
const box = { width: 200, height: 72 };

// layout places every node, whatever order they come in. A loop, which
// neither engine builds, does not keep it from ending.
export function layout(nodes: GraphNode[]) {
  const byId = new Map(nodes.map((n) => [n.id, n]));
  const depth = new Map<string, number>();
  const visit = (id: string, path: Set<string>): number => {
    const known = depth.get(id);
    if (known !== undefined) return known;
    if (path.has(id)) return 0;
    path.add(id);
    const reads = byId.get(id)!.reads.filter((r) => byId.has(r));
    const d = reads.length
      ? 1 + Math.max(...reads.map((r) => visit(r, path)))
      : 0;
    path.delete(id);
    depth.set(id, d);
    return d;
  };
  for (const n of nodes) visit(n.id, new Set());
  const columns: GraphNode[][] = [];
  for (const n of nodes) (columns[depth.get(n.id)!] ??= []).push(n);
  const at: Record<string, { x: number; y: number }> = {};
  columns.forEach((column, i) => {
    // A node sits near what it reads, so that fewer lines cross.
    const near = (n: GraphNode) => {
      const ys = n.reads.filter((r) => at[r]).map((r) => at[r].y);
      return ys.length ? ys.reduce((a, b) => a + b, 0) / ys.length : 0;
    };
    column
      .sort((a, b) => near(a) - near(b) || a.name.localeCompare(b.name))
      .forEach((n, j) => {
        at[n.id] = { x: 16 + i * step.x, y: 16 + j * step.y };
      });
  });
  const tallest = Math.max(1, ...columns.map((c) => c?.length ?? 0));
  return {
    at,
    width: columns.length * step.x + 16,
    height: tallest * step.y + 16,
  };
}

export function ModelGraph({
  label,
  nodes,
  selected,
  onSelect,
}: {
  label: string;
  nodes: GraphNode[];
  selected: string;
  onSelect: (id: string) => void;
}) {
  const { at, width, height } = useMemo(() => layout(nodes), [nodes]);
  const middle = box.height / 2;
  return (
    <div className="pl-graph" role="group" aria-label={label}>
      <svg width={width} height={height} aria-hidden="true">
        {nodes.flatMap((n) =>
          n.reads
            .filter((r) => at[r])
            .map((r) => {
              const p = at[r],
                q = at[n.id];
              return (
                <path
                  key={r + "\n" + n.id}
                  className="pl-edge"
                  d={`M${p.x + box.width},${p.y + middle} C${p.x + box.width + 18},${p.y + middle} ${q.x - 18},${q.y + middle} ${q.x},${q.y + middle}`}
                />
              );
            }),
        )}
      </svg>
      {nodes.map((n) => (
        <button
          key={n.id}
          type="button"
          className={
            "pl-node" +
            (n.open ? "" : " source") +
            (selected === n.id ? " selected" : "")
          }
          style={{ left: at[n.id].x, top: at[n.id].y }}
          title={n.name}
          onClick={() => n.open && onSelect(n.id)}
          disabled={!n.open}
          aria-pressed={n.open ? selected === n.id : undefined}
        >
          <span className="pl-node-name">{n.name}</span>
          <span className="pl-node-meta">{n.meta}</span>
          {n.status}
        </button>
      ))}
    </div>
  );
}
