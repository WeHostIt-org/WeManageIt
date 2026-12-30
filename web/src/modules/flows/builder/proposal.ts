import { costText } from "../../../lib/cost";
import type { Graph, GraphNode } from "./graph";

// A Build with AI proposal, and what it changes (AIBuild.tsx).

export type BuildChange = {
  kind: "added" | "changed" | "removed";
  node: string;
  name: string;
  fields?: string[];
};
export type Proposal = {
  graph: Graph;
  summary: string;
  changes: BuildChange[];
  problems: string[];
  checks: number;
  usage?: { inputTokens?: number; outputTokens?: number; costUsd?: number };
};
// previewOf is what the canvas shows for a proposal: its graph, with the
// nodes it removes kept in place to show struck through, and each node's
// mark.
export function previewOf(
  current: Graph,
  p: Proposal,
): { graph: Graph; marks: Record<string, BuildChange["kind"]> } {
  const marks: Record<string, BuildChange["kind"]> = {};
  for (const c of p.changes) marks[c.node] = c.kind;
  const removed = current.nodes.filter((n) => marks[n.id] === "removed");
  return {
    graph: { ...p.graph, nodes: [...p.graph.nodes, ...removed] },
    marks,
  };
}

export function usageText(u?: Proposal["usage"]) {
  if (!u) return "";
  const n = (x?: number) => (x ?? 0).toLocaleString();
  return (
    `${n(u.inputTokens)} tokens in · ${n(u.outputTokens)} out` +
    (u.costUsd !== undefined ? ` · ${costText(u.costUsd)}` : "")
  );
}

// COUNTED_TYPES are the nodes whose every item says what its model calls
// used and cost.
export const COUNTED_TYPES = ["ai.llm", "ai.agent"];

// itemsUsage adds up what the AI requests behind some items used. One
// request without a price leaves the cost out: the sum would look whole.
export function itemsUsage(items: { json?: unknown }[]): string {
  let calls = 0,
    inputTokens = 0,
    outputTokens = 0,
    cost: number | undefined = 0;
  for (const item of items) {
    const u = (item.json as { usage?: Record<string, unknown> } | undefined)
      ?.usage;
    if (typeof u?.calls !== "number" || typeof u.inputTokens !== "number")
      continue;
    calls += u.calls;
    inputTokens += u.inputTokens;
    outputTokens += Number(u.outputTokens) || 0;
    cost =
      cost === undefined || typeof u.costUsd !== "number"
        ? undefined
        : cost + u.costUsd;
  }
  if (!calls) return "";
  return (
    `${calls} AI ${calls === 1 ? "request" : "requests"} · ` +
    usageText({ inputTokens, outputTokens, costUsd: cost })
  );
}

// diffGraphs lists what changes from one graph to the next, as the server
// does for a proposal.
export function diffGraphs(before: Graph, after: Graph): BuildChange[] {
  const out: BuildChange[] = [];
  const old = new Map(before.nodes.map((n) => [n.id, n]));
  const keys = (n: GraphNode) => Object.keys(n.parameters ?? {});
  for (const n of after.nodes) {
    const o = old.get(n.id);
    if (!o) {
      out.push({ kind: "added", node: n.id, name: n.name });
      continue;
    }
    const fields: string[] = [];
    if (o.name !== n.name) fields.push("name");
    if (o.type !== n.type) fields.push("type");
    for (const k of [...new Set([...keys(o), ...keys(n)])].sort())
      if (
        JSON.stringify(o.parameters?.[k]) !== JSON.stringify(n.parameters?.[k])
      )
        fields.push(k);
    if (
      JSON.stringify(o.credentials ?? {}) !==
      JSON.stringify(n.credentials ?? {})
    )
      fields.push("credentials");
    if (JSON.stringify(o.settings) !== JSON.stringify(n.settings))
      fields.push("settings");
    if (fields.length)
      out.push({ kind: "changed", node: n.id, name: n.name, fields });
  }
  const now = new Set(after.nodes.map((n) => n.id));
  for (const n of before.nodes)
    if (!now.has(n.id)) out.push({ kind: "removed", node: n.id, name: n.name });
  return out;
}
