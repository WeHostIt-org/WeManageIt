// diffGraphs compares two versions of a graph Flow for review on the
// canvas. Nodes match by ID, so a renamed node is changed rather than
// removed and added; connections match by their ends and handles.

import { canon } from "./coedit";
import { MAIN, type Graph, type GraphEdge, type GraphNode } from "./graph";

export type Status = "added" | "removed" | "changed" | "moved";
export type FieldChange = { label: string; before?: string; after?: string };
export type NodeChange = {
  id: string;
  name: string;
  status: Status;
  fields: FieldChange[];
};
export type EdgeChange = {
  id: string;
  status: "added" | "removed";
  from: string;
  to: string;
};
export type GraphDiff = {
  nodes: NodeChange[];
  edges: EdgeChange[];
  flow: FieldChange[];
  // merged is the newer graph plus what the older one had and lost, drawn
  // where it was; status marks each node and connection in it.
  merged: Graph;
  status: { nodes: Record<string, Status>; edges: Record<string, Status> };
  count: number;
};

const settingLabels: Record<string, string> = {
  disabled: "disabled",
  mode: "mode",
  itemParallelism: "item parallelism",
  alwaysOutputData: "always output data",
  executeOnce: "execute once",
  onError: "on error",
  retry: "retry",
  skipIf: "skip if",
  timeout: "timeout",
  tag: "worker tag",
  priority: "priority",
  notes: "notes",
  concurrency: "concurrency",
  parallelism: "parallelism",
  errorFlow: "error Flow",
  timezone: "time zone",
};

// show turns a value into text for the diff: strings as they are,
// anything else as indented JSON.
export function show(v: unknown): string | undefined {
  if (v === undefined || v === null) return undefined;
  if (typeof v === "string") return v;
  return JSON.stringify(v, null, 2);
}

function compareMaps(
  out: FieldChange[],
  label: (k: string) => string,
  a: Record<string, unknown> | undefined,
  b: Record<string, unknown> | undefined,
) {
  const keys = [...new Set([...Object.keys(a ?? {}), ...Object.keys(b ?? {})])];
  for (const k of keys.sort()) {
    const x = a?.[k],
      y = b?.[k];
    if (canon(x) !== canon(y))
      out.push({ label: label(k), before: show(x), after: show(y) });
  }
}

function nodeFields(a: GraphNode, b: GraphNode): FieldChange[] {
  const out: FieldChange[] = [];
  if (a.name !== b.name)
    out.push({ label: "Name", before: a.name, after: b.name });
  if (a.type !== b.type)
    out.push({ label: "Type", before: a.type, after: b.type });
  if ((a.typeVersion ?? 1) !== (b.typeVersion ?? 1))
    out.push({
      label: "Type version",
      before: String(a.typeVersion ?? 1),
      after: String(b.typeVersion ?? 1),
    });
  compareMaps(out, (k) => "Parameter: " + k, a.parameters, b.parameters);
  // A credential is a reference by name; its secret is never part of it.
  compareMaps(out, (k) => "Credential: " + k, a.credentials, b.credentials);
  compareMaps(
    out,
    (k) => "Setting: " + (settingLabels[k] ?? k),
    a.settings as Record<string, unknown>,
    b.settings as Record<string, unknown>,
  );
  return out;
}

const link = (e: GraphEdge) =>
  `${e.source}/${e.sourceHandle || MAIN}>${e.target}/${e.targetHandle || MAIN}`;

export function diffGraphs(a: Graph, b: Graph): GraphDiff {
  const older = new Map(a.nodes.map((n) => [n.id, n]));
  const newer = new Map(b.nodes.map((n) => [n.id, n]));
  const status: GraphDiff["status"] = { nodes: {}, edges: {} };
  const changes: NodeChange[] = [];
  const moved: NodeChange[] = [];
  const nodes: GraphNode[] = [];
  for (const n of b.nodes) {
    const o = older.get(n.id);
    nodes.push(n);
    if (!o) {
      status.nodes[n.id] = "added";
      changes.push({ id: n.id, name: n.name, status: "added", fields: [] });
      continue;
    }
    const fields = nodeFields(o, n);
    if (fields.length) {
      status.nodes[n.id] = "changed";
      changes.push({ id: n.id, name: n.name, status: "changed", fields });
    } else if (canon(o.position) !== canon(n.position)) {
      status.nodes[n.id] = "moved";
      moved.push({ id: n.id, name: n.name, status: "moved", fields: [] });
    }
  }
  for (const o of a.nodes)
    if (!newer.has(o.id)) {
      nodes.push(o);
      status.nodes[o.id] = "removed";
      changes.push({ id: o.id, name: o.name, status: "removed", fields: [] });
    }
  // Changes follow the newer graph's order, removed nodes after.
  const order = new Map(nodes.map((n, i) => [n.id, i]));
  const at = (id: string) => order.get(id) ?? Number.MAX_SAFE_INTEGER;
  changes.sort((x, y) => at(x.id) - at(y.id));

  const name = (id: string) => (newer.get(id) ?? older.get(id))?.name ?? id;
  const before = new Set(a.edges.map(link));
  const after = new Set(b.edges.map(link));
  const edges: GraphEdge[] = [...b.edges];
  const edgeChanges: EdgeChange[] = [];
  const taken = new Set(b.edges.map((e) => e.id));
  for (const e of b.edges)
    if (!before.has(link(e))) {
      status.edges[e.id] = "added";
      edgeChanges.push({
        id: e.id,
        status: "added",
        from: name(e.source),
        to: name(e.target),
      });
    }
  for (const e of a.edges)
    if (!after.has(link(e))) {
      let id = e.id;
      while (taken.has(id)) id = "old:" + id;
      taken.add(id);
      edges.push({ ...e, id });
      status.edges[id] = "removed";
      edgeChanges.push({
        id,
        status: "removed",
        from: name(e.source),
        to: name(e.target),
      });
    }

  const flow: FieldChange[] = [];
  if ((a.summary ?? "") !== (b.summary ?? ""))
    flow.push({ label: "Summary", before: a.summary, after: b.summary });
  if ((a.description ?? "") !== (b.description ?? ""))
    flow.push({
      label: "Description",
      before: a.description,
      after: b.description,
    });
  if (canon(a.schema) !== canon(b.schema))
    flow.push({
      label: "Inputs",
      before: show(a.schema ?? undefined),
      after: show(b.schema ?? undefined),
    });
  compareMaps(
    flow,
    (k) => "Flow setting: " + (settingLabels[k] ?? k),
    a.settings as Record<string, unknown>,
    b.settings as Record<string, unknown>,
  );
  compareMaps(flow, (id) => "Pinned data: " + name(id), a.pinData, b.pinData);
  const keyed = <T extends { id: string }>(
    label: string,
    x: T[] | undefined,
    y: T[] | undefined,
    text: (v: T) => string,
  ) => {
    const ox = new Map((x ?? []).map((v) => [v.id, v]));
    const oy = new Map((y ?? []).map((v) => [v.id, v]));
    for (const [id, v] of oy) {
      const o = ox.get(id);
      if (!o) flow.push({ label: label + " added", after: text(v) });
      else if (canon(o) !== canon(v))
        flow.push({
          label: label + " changed",
          before: text(o),
          after: text(v),
        });
    }
    for (const [id, v] of ox)
      if (!oy.has(id))
        flow.push({ label: label + " removed", before: text(v) });
  };
  keyed("Note", a.notes, b.notes, (n) => n.text);
  keyed(
    "Group",
    a.groups,
    b.groups,
    (g) => `${g.summary}: ${g.modules.map(name).join(", ")}`,
  );

  const listed = [...changes, ...moved];
  return {
    nodes: listed,
    edges: edgeChanges,
    flow,
    merged: { ...b, nodes, edges },
    status,
    count: listed.length + edgeChanges.length + flow.length,
  };
}

export type Line = { kind: "same" | "del" | "add"; text: string };

// lineDiff compares two texts line by line (longest common subsequence).
// Very long texts fall back to all of one, then all of the other.
export function lineDiff(before = "", after = ""): Line[] {
  const a = before === "" ? [] : before.split("\n");
  const b = after === "" ? [] : after.split("\n");
  if (a.length * b.length > 250_000)
    return [
      ...a.map((text) => ({ kind: "del" as const, text })),
      ...b.map((text) => ({ kind: "add" as const, text })),
    ];
  const lcs: number[][] = Array.from({ length: a.length + 1 }, () =>
    new Array(b.length + 1).fill(0),
  );
  for (let i = a.length - 1; i >= 0; i--)
    for (let j = b.length - 1; j >= 0; j--)
      lcs[i][j] =
        a[i] === b[j]
          ? lcs[i + 1][j + 1] + 1
          : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
  const out: Line[] = [];
  let i = 0,
    j = 0;
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      out.push({ kind: "same", text: a[i] });
      i++;
      j++;
    } else if (
      j < b.length &&
      (i >= a.length || lcs[i][j + 1] >= lcs[i + 1][j])
    ) {
      out.push({ kind: "add", text: b[j++] });
    } else out.push({ kind: "del", text: a[i++] });
  }
  return out;
}
