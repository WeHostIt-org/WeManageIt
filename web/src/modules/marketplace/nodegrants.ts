import type { Manifest, NodeOperation } from "./types";

// Grants of a plugin's Flow nodes, as Core names them (pluginkit grants7
// and nodeGuardGrants): an update that adds one is installed only with the
// administrator's consent, which installing sends.

// infraCategories are the categories whose writes change infrastructure
// (pluginkit.InfraCategories).
const infraCategories = new Set([
  "dns",
  "storage",
  "cloud",
  "security",
  "access",
  "identity",
]);

// nodeAction is an operation's read, write or infra, as Core decides it
// (pluginkit.Manifest.DefaultAction).
export function nodeAction(m: Manifest, o: NodeOperation) {
  if (o.action) return o.action;
  if (o.handler && m.handlers[o.handler]?.mode === "read") return "read";
  const method = (o.request?.method ?? "").toUpperCase();
  if (o.request && (method === "" || method === "GET")) return "read";
  return infraCategories.has(m.category) ? "infra" : "write";
}

// nodeGrants are an API 7 plugin's credential types and the hosts they are
// sent to, its webhook triggers and each operation that changes something.
export function nodeGrants(m: Manifest) {
  const out: string[] = [];
  for (const c of m.credentials ?? [])
    out.push(`credential:${c.id}:${(c.hosts ?? []).join(",")}`);
  for (const n of m.nodes ?? []) {
    if (n.trigger?.webhook) out.push(`node:${n.id}:webhook`);
    for (const o of n.operations ?? []) {
      const a = nodeAction(m, o);
      if (a !== "read") out.push(`node:${n.id}:${o.id}:${a}`);
    }
  }
  return out;
}

// nodeUnguarded names the guards each Flow operation of an API 12 plugin
// that changes something goes without: its own approval, and an infra
// handler operation's right, switch and Change Calendar.
export function nodeUnguarded(m: Manifest) {
  const out: string[] = [];
  if (m.api < 12) return out;
  for (const n of m.nodes ?? [])
    for (const o of n.operations ?? []) {
      const a = nodeAction(m, o);
      if (a === "read") continue;
      const w = `unguarded:node:${n.id}/${o.id}:`;
      if (o.approval === undefined || o.approval === null)
        out.push(`${w}approval`);
      if (a !== "infra" || !o.handler) continue;
      if (!o.right) out.push(`${w}right`);
      if (!o.enabledBy) out.push(`${w}switch`);
      if (!o.change) out.push(`${w}change`);
    }
  return out;
}

const checks: Record<string, string> = {
  approval: "its own approval",
  right: "its right",
  switch: "its connection switch",
  change: "the Change Calendar",
};

// droppedNodeChecks says, for an update's review, each check a Flow
// operation had and no longer has.
export function droppedNodeChecks(next: Manifest, prev: Manifest) {
  if (prev.api < 12) return [];
  const had = new Set(nodeUnguarded(prev));
  const out: string[] = [];
  for (const g of nodeUnguarded(next)) {
    if (had.has(g)) continue;
    const [, , where, check] = g.split(":");
    const [node, op] = where.split("/");
    const was = prev.nodes
      ?.find((n) => n.id === node)
      ?.operations?.find((o) => o.id === op);
    if (!was || nodeAction(prev, was) === "read") continue;
    const title =
      next.nodes
        ?.find((n) => n.id === node)
        ?.operations?.find((o) => o.id === op)?.title ?? where;
    out.push(
      `Drops a check from the Flow operation ${title}: ${checks[check]}`,
    );
  }
  return out;
}
