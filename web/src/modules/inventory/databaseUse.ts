import type { GraphNode } from "./types";

/** DatabaseUse is a database with the Stacks that use it
 * (GET /api/inventory/database-use). */
export type DatabaseUse = {
  id: string;
  databaseId: string;
  name: string;
  engine: string;
  health: string;
  stacks: {
    id: string;
    stackId: string;
    name: string;
    services: string[];
    own: boolean;
    suggested: boolean;
  }[];
  hidden: number;
};

/** usedAs says how a Stack uses a database. */
export function usedAs(s: DatabaseUse["stacks"][number]) {
  const by = s.services.length ? `used by ${s.services.join(", ")}` : "";
  return (
    [s.own && "runs it", by, s.suggested && "maybe"]
      .filter(Boolean)
      .join(", ") || "uses it"
  );
}

/** databaseOverlay is what the service map adds for the databases: a link
 * from each Stack, and the ends the map does not show already. */
export function databaseOverlay(
  list: DatabaseUse[],
  shown: Pick<GraphNode, "id">[],
) {
  const have = new Set(shown.map((n) => n.id));
  const nodes: { id: string; label: string; kind: string; health?: string }[] =
    [];
  const add = (id: string, label: string, kind: string, health?: string) => {
    if (have.has(id)) return;
    have.add(id);
    nodes.push({ id, label, kind, health });
  };
  const edges = list.flatMap((d) => {
    if (!d.stacks.length) return [];
    add(d.id, d.name, "Database", d.health);
    return d.stacks.map((s) => {
      add(s.id, s.name, "Stack");
      return {
        id: `use:${s.id}:${d.id}`,
        from: s.id,
        to: d.id,
        label: s.suggested ? "maybe" : s.own ? "runs" : "uses",
        dashed: s.suggested,
      };
    });
  });
  return { nodes, edges };
}
