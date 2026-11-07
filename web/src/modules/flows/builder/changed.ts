// Changed nodes: the nodes that differ from the graph a test run ran, and
// the stale ones after them, whose earlier output may no longer hold. The
// rules match internal/modules/flows/changed.go, which decides what a
// partial test run runs again; both run the cases in
// internal/modules/flows/testdata/changed.json.

import { AGENT, TOOLS_HANDLE, type Graph, type GraphNode } from "./graph";

export type ChangedNodes = { changed: string[]; stale: string[] };

// changedNodes compares before (a run's graph) with after (the editor's).
// A node changed when it is new, or its type, version, parameters,
// credentials, settings, pinned data or incoming connections differ.
// Moving or renaming it, notes, groups and Flow settings change nothing.
export function changedNodes(
  before: Graph | null | undefined,
  after: Graph,
): ChangedNodes {
  const old = new Map<string, string>();
  const oldIns = before ? incoming(before) : new Map<string, string>();
  for (const n of before?.nodes ?? []) old.set(n.id, fingerprint(before!, n));
  const newIns = incoming(after);
  const changed = new Set<string>();
  for (const n of after.nodes) {
    const was = old.get(n.id);
    if (
      was === undefined ||
      was !== fingerprint(after, n) ||
      (oldIns.get(n.id) ?? "") !== (newIns.get(n.id) ?? "")
    )
      changed.add(n.id);
  }
  const next = dependents(after);
  const stale = new Set<string>();
  const visit = (id: string) => {
    for (const to of next.get(id) ?? []) {
      if (changed.has(to) || stale.has(to)) continue;
      stale.add(to);
      visit(to);
    }
  };
  for (const id of changed) visit(id);
  return { changed: [...changed].sort(), stale: [...stale].sort() };
}

// dependents: the targets of each node's item connections, and for a tool
// node the AI Agent that uses it.
function dependents(g: Graph): Map<string, string[]> {
  const byID = new Map(g.nodes.map((n) => [n.id, n]));
  const next = new Map<string, string[]>();
  const add = (from: string, to: string) =>
    next.set(from, [...(next.get(from) ?? []), to]);
  for (const e of g.edges) {
    const tool =
      byID.get(e.source)?.type === AGENT && e.sourceHandle === TOOLS_HANDLE;
    if (tool) add(e.target, e.source);
    else add(e.source, e.target);
  }
  return next;
}

function incoming(g: Graph): Map<string, string> {
  const ins = new Map<string, string[]>();
  for (const e of g.edges)
    ins.set(e.target, [
      ...(ins.get(e.target) ?? []),
      [e.source, e.sourceHandle ?? "", e.targetHandle ?? ""].join("\0"),
    ]);
  const out = new Map<string, string>();
  for (const [id, list] of ins)
    out.set(id, JSON.stringify([...new Set(list)].sort()));
  return out;
}

function fingerprint(g: Graph, n: GraphNode): string {
  return canonical(
    prune({
      type: n.type,
      typeVersion: n.typeVersion,
      parameters: n.parameters,
      credentials: n.credentials,
      settings: n.settings,
      pin: g.pinData?.[n.id],
    }),
  );
}

// prune drops empty values (null, false, 0, "", and empty lists and
// objects), so a field set to its empty value matches one never set. List
// entries keep their places.
export function prune(v: unknown): unknown {
  if (v === null || v === undefined || v === false || v === 0 || v === "")
    return undefined;
  if (Array.isArray(v)) {
    if (!v.length) return undefined;
    return v.map((x) => prune(x) ?? null);
  }
  if (typeof v === "object") {
    const out: Record<string, unknown> = {};
    for (const [k, x] of Object.entries(v as Record<string, unknown>)) {
      const p = prune(x);
      if (p !== undefined) out[k] = p;
    }
    return Object.keys(out).length ? out : undefined;
  }
  return v;
}

// canonical is JSON with sorted keys.
function canonical(v: unknown): string {
  if (v === undefined) return "null";
  if (Array.isArray(v)) return "[" + v.map(canonical).join(",") + "]";
  if (v && typeof v === "object")
    return (
      "{" +
      Object.keys(v)
        .sort()
        .map(
          (k) =>
            JSON.stringify(k) +
            ":" +
            canonical((v as Record<string, unknown>)[k]),
        )
        .join(",") +
      "}"
    );
  return JSON.stringify(v);
}

// changeMarks maps each changed node to "changed" and each stale one to
// "stale", for the canvas.
export function changeMarks(
  c: ChangedNodes | null,
): Record<string, "changed" | "stale"> {
  const out: Record<string, "changed" | "stale"> = {};
  for (const id of c?.stale ?? []) out[id] = "stale";
  for (const id of c?.changed ?? []) out[id] = "changed";
  return out;
}
