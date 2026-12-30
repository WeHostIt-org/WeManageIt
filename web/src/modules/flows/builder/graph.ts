// The graph Flow document (kind "graph") as the server stores it, and the
// pure edits the Builder, Outline and JSON views make to it. Every edit
// returns a new graph; nothing here touches the DOM.

import type { InputSchema } from "../../actions/SchemaForm";

export type NodeSettings = {
  disabled?: boolean;
  mode?: string;
  itemParallelism?: number;
  alwaysOutputData?: boolean;
  executeOnce?: boolean;
  onError?: "" | "stop" | "continue" | "errorOutput";
  retry?: { attempts: number; seconds?: number; multiplier?: number };
  skipIf?: string;
  timeout?: number;
  tag?: string;
  priority?: number;
  notes?: string;
  // tool is how an AI Agent sees the node when it is one of its tools.
  tool?: ToolSettings;
};
export type ToolInput = {
  name: string;
  type: string;
  description?: string;
  required?: boolean;
};
export type ToolSettings = {
  name?: string;
  description?: string;
  inputs?: ToolInput[];
  requireApproval?: boolean;
};
export type GraphNode = {
  id: string;
  name: string;
  type: string;
  typeVersion?: number;
  position: [number, number];
  parameters?: Record<string, unknown>;
  credentials?: Record<string, string>;
  settings: NodeSettings;
};
export type GraphEdge = {
  id: string;
  source: string;
  sourceHandle?: string;
  target: string;
  targetHandle?: string;
};
export type GraphNote = {
  id: string;
  text: string;
  x: number;
  y: number;
  width?: number;
  color?: string;
};
export type GraphGroup = {
  id: string;
  summary: string;
  modules: string[];
  collapsed?: boolean;
  color?: string;
};
export type GraphSettings = {
  concurrency?: number;
  parallelism?: number;
  // errorFlow is the ID of a Flow to run once a run has failed for good.
  errorFlow?: string;
  timezone?: string;
  // retry queues failed runs again, waiting minutes and doubling.
  retry?: { attempts: number; minutes: number; from?: "node" | "start" };
};
export type Graph = {
  summary?: string;
  description?: string;
  schema?: InputSchema | null;
  nodes: GraphNode[];
  edges: GraphEdge[];
  settings: GraphSettings;
  pinData?: Record<string, unknown[]>;
  notes?: GraphNote[];
  groups?: GraphGroup[];
};

// NodeSpec is a node type, as GET /api/flows/node-types serves it.
export type ParamSpec = {
  name: string;
  label: string;
  type: string;
  description?: string;
  required?: boolean;
  default?: unknown;
  options?: string[];
  // showWhen shows the parameter only while each named parameter has one of
  // the listed values (a missing one counts as its default).
  showWhen?: Record<string, unknown[]>;
  fields?: ParamSpec[];
  // Plugin nodes (plugin API 7): labelled choices (group is an
  // operation's resource), choices loaded from POST /flows/node-options
  // (load), searched as you type (search), the parameters they depend on,
  // and advanced parameters shown under Options.
  choices?: Choice[];
  load?: boolean;
  search?: boolean;
  dependsOn?: string[];
  advanced?: boolean;
  placeholder?: string;
  // locked is a switch the node keeps at its default, shown but not
  // changeable (Require Recent Sign-In on nodes that change
  // infrastructure).
  locked?: boolean;
};
export type Choice = {
  value: string;
  label: string;
  description?: string;
  group?: string;
};
export type OperationSpec = {
  id: string;
  resource?: string;
  title: string;
  description?: string;
  action: "read" | "write" | "infra";
};
export type NodeSpec = {
  type: string;
  version: number;
  title: string;
  group: string;
  description: string;
  trigger?: boolean;
  mode: string;
  perItem?: boolean;
  parameters: ParamSpec[];
  credentials?: {
    name: string;
    label: string;
    types: string[];
    required?: boolean;
  }[];
  childJob?: boolean;
  // icon is a Lucide icon name, or a plugin icon's address (/api/...).
  icon?: string;
  // plugin is the plugin a node comes from (installed false when a saved
  // Flow uses a node whose plugin is gone), subgroup its heading under the
  // plugin, and operations what it does.
  plugin?: { id: string; name: string; version: string; installed: boolean };
  subgroup?: string;
  operations?: OperationSpec[];
  // docs is the node's reference page below docs/ (flow-nodes/if.md).
  docs?: string;
};

// docsSlug is the Wiki page of a node's reference (flow-nodes/if.md is
// flow-nodes-if), or "" for a node without one.
export const docsSlug = (spec?: Pick<NodeSpec, "docs">) =>
  spec?.docs && /^flow-nodes\/[\w-]+\.md$/.test(spec.docs)
    ? spec.docs.replace(/\.md$/, "").replace("/", "-").toLowerCase()
    : "";

// NodeRun is one node's record in a graph run.
export type NodeRun = {
  path: string;
  nodeId: string;
  name: string;
  type: string;
  state: string;
  startedAt?: string;
  finishedAt?: string;
  durationMs?: number;
  attempts?: number;
  jobIds?: string[];
  inputCounts: number[];
  outputCounts: number[];
  error?: string;
  note?: string;
};

export const MAIN = "main";
export const ERROR_HANDLE = "error";
// An AI Agent's tools hang from its Tools handle (bottom) by their tool
// handle (top); such tool connections carry no items (aitools.go).
export const AGENT = "ai.agent";
export const MCP = "ai.mcp";
export const TOOLS_HANDLE = "tools";
export const TOOL_HANDLE = "tool";
export const TOOL_INPUT_TYPES = [
  "string",
  "number",
  "integer",
  "boolean",
  "object",
  "array",
];
const NOT_TOOLS = ["core.loop", "core.merge", "core.respond"];
// MAX_AGENT_DEPTH is how many agents deep an agent's tools may go.
export const MAX_AGENT_DEPTH = 4;
export const NOTE_COLORS = ["yellow", "blue", "green", "pink", "grey"];

// groupLabels name the node types' groups in the node panel, in order.
export const groupLabels: Record<string, string> = {
  trigger: "Triggers",
  wmi: "WeManageIt",
  flow: "Flow",
  data: "Data",
  core: "Core",
  files: "Files",
  ai: "AI",
  plugin: "Plugins",
};
export const groupOrder = (g: string) => {
  const i = Object.keys(groupLabels).indexOf(g);
  return i < 0 ? 99 : i;
};

const num = (v: unknown, fallback: number) =>
  typeof v === "number" && Number.isFinite(v) ? Math.trunc(v) : fallback;

// ports are a node's input and output handles, as the engine names them
// (graphnodes.go): triggers have no input, Merge has in0..in9, If has
// true and false, Switch out0.. and fallback, Compare Datasets in0 and in1
// and four outputs, and an errorOutput node an extra error handle.
export function ports(
  n: Pick<GraphNode, "type" | "parameters" | "settings">,
  spec?: NodeSpec,
): { inputs: string[]; outputs: string[] } {
  let inputs = [MAIN],
    outputs = [MAIN];
  const p = n.parameters ?? {};
  if (spec?.trigger || n.type.startsWith("trigger.")) inputs = [];
  switch (n.type) {
    // An MCP Client is only ever a tool: no main input or output.
    case MCP:
      return { inputs: [], outputs: [] };
    case "core.merge": {
      const k = Math.min(Math.max(num(p.inputs, 2), 2), 10);
      inputs = Array.from({ length: k }, (_, i) => "in" + i);
      break;
    }
    case "core.if":
      outputs = ["true", "false"];
      break;
    case "core.compare":
      inputs = ["in0", "in1"];
      outputs = ["inA", "same", "different", "inB"];
      break;
    case "core.switch": {
      const rules = Array.isArray(p.rules) ? p.rules : [];
      outputs = rules.map((_, i) => "out" + i);
      if (p.fallback !== false) outputs.push("fallback");
      break;
    }
  }
  if (n.settings?.onError === "errorOutput")
    outputs = [...outputs, ERROR_HANDLE];
  return { inputs, outputs };
}

// COMPARE_HANDLES are Compare Datasets' inputs and outputs (comparenode.go).
const COMPARE_HANDLES: Record<string, string> = {
  in0: "Input A",
  in1: "Input B",
  inA: "In A Only",
  same: "Same",
  different: "Different",
  inB: "In B Only",
};

// handleLabel is how a handle reads on the canvas; "" for the main one.
export function handleLabel(
  n: Pick<GraphNode, "type" | "parameters">,
  handle: string,
): string {
  if (handle === MAIN || handle === "") return "";
  if (n.type === "core.compare") {
    const label = COMPARE_HANDLES[handle];
    if (label) return label;
  }
  if (/^in\d+$/.test(handle)) return "Input " + (Number(handle.slice(2)) + 1);
  if (/^out\d+$/.test(handle)) {
    const rules = Array.isArray(n.parameters?.rules)
      ? (n.parameters!.rules as { name?: string }[])
      : [];
    const i = Number(handle.slice(3));
    return rules[i]?.name || "Case " + (i + 1);
  }
  if (handle === "true") return "True";
  if (handle === "false") return "False";
  if (handle === "fallback") return "Fallback";
  if (handle === ERROR_HANDLE) return "Error";
  if (handle === TOOLS_HANDLE) return "Tool";
  return handle;
}

// canBeTool says whether a node may be an AI Agent's tool.
export function canBeTool(
  n: Pick<GraphNode, "type">,
  spec?: NodeSpec,
): boolean {
  return (
    !spec?.trigger &&
    !n.type.startsWith("trigger.") &&
    !NOT_TOOLS.includes(n.type)
  );
}

// isToolEdge says an edge joins an agent's Tools handle to a tool.
export function isToolEdge(g: Graph, e: GraphEdge): boolean {
  return (
    e.sourceHandle === TOOLS_HANDLE &&
    g.nodes.some((n) => n.id === e.source && n.type === AGENT)
  );
}

// toolsOf lists, for each tool node, the agent it is a tool of.
export function toolsOf(g: Graph): Map<string, string> {
  const out = new Map<string, string>();
  for (const e of g.edges) if (isToolEdge(g, e)) out.set(e.target, e.source);
  return out;
}

// agentsBelow is how many agents deep a node goes: 1 for an agent whose
// tools hold no agents.
function agentsBelow(g: Graph, id: string, seen = new Set<string>()): number {
  if (seen.has(id) || g.nodes.find((n) => n.id === id)?.type !== AGENT)
    return 0;
  seen.add(id);
  return (
    1 +
    Math.max(
      0,
      ...g.edges
        .filter((e) => e.source === id && isToolEdge(g, e))
        .map((e) => agentsBelow(g, e.target, seen)),
    )
  );
}

// toolName is the name the model calls a tool by: its own, or the node's
// name in snake case, as the engine names it.
export function toolName(
  n: Pick<GraphNode, "id" | "name" | "settings">,
): string {
  const own = n.settings.tool?.name;
  if (own) return own;
  return (
    n.name
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "_")
      .replace(/^_+|_+$/g, "") || n.id
  ).slice(0, 64);
}

// norm treats an empty handle as the node's first one, as the engine does.
function norm(handle: string | undefined, list: string[]) {
  return handle || list[0] || MAIN;
}

export function blankGraph(): Graph {
  return {
    nodes: [
      {
        id: "start",
        name: "Start",
        type: "trigger.manual",
        typeVersion: 1,
        position: [0, 0],
        settings: {},
      },
    ],
    edges: [],
    settings: {},
  };
}

// normalizeGraph fills in what the server may leave out.
export function normalizeGraph(g: Partial<Graph> | null | undefined): Graph {
  return {
    ...g,
    nodes: (g?.nodes ?? []).map((n) => ({
      ...n,
      position: n.position ?? [0, 0],
      settings: n.settings ?? {},
    })),
    edges: g?.edges ?? [],
    settings: g?.settings ?? {},
  };
}

// idSuffix, while others co-edit the Flow, goes on every new ID, so two
// people adding the same node at once make different nodes.
let idSuffix = "";
export function setIdSuffix(suffix: string) {
  idSuffix = suffix;
}

// nodeId makes a node ID from a name: ^[a-z][a-z0-9_]{0,63}$, unique.
export function nodeId(name: string, taken: Iterable<string>): string {
  const used = new Set(taken);
  let base = name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "");
  if (!/^[a-z]/.test(base)) base = "node" + (base ? "_" + base : "");
  base = base.slice(0, 56) + (idSuffix ? "_" + idSuffix : "");
  if (!used.has(base)) return base;
  for (let i = 2; ; i++) if (!used.has(`${base}_${i}`)) return `${base}_${i}`;
}

// uniqueName returns name, or "name 2", "name 3"… when it is taken.
export function uniqueName(name: string, taken: Iterable<string>): string {
  const used = new Set([...taken].map((x) => x.toLowerCase()));
  if (!used.has(name.toLowerCase())) return name;
  const base = name.replace(/ \d+$/, "");
  for (let i = 2; ; i++) {
    const next = `${base} ${i}`;
    if (!used.has(next.toLowerCase())) return next;
  }
}

function nextId(prefix: string, taken: Iterable<string>) {
  const used = new Set(taken);
  if (idSuffix) prefix += idSuffix + "_";
  for (let i = 1; ; i++) if (!used.has(prefix + i)) return prefix + i;
}

export function defaultParameters(spec: NodeSpec): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const p of spec.parameters ?? [])
    if (p.default !== undefined) out[p.name] = p.default;
  return out;
}

// toggleOption adds or removes one of a parameter's choices, keeping the
// choices' own order.
export const toggleOption = (
  choices: Choice[],
  on: string[],
  value: string,
): string[] =>
  choices
    .map((c) => c.value)
    .filter((v) => (v === value ? !on.includes(v) : on.includes(v)));

// addNode adds a node of a type at a position, named after the type.
export function addNode(
  g: Graph,
  spec: NodeSpec,
  position: [number, number],
  parameters?: Record<string, unknown>,
): { graph: Graph; id: string } {
  const name = uniqueName(
    spec.title,
    g.nodes.map((n) => n.name),
  );
  const id = nodeId(
    name,
    g.nodes.map((n) => n.id),
  );
  const node: GraphNode = {
    id,
    name,
    type: spec.type,
    typeVersion: spec.version,
    position: [Math.round(position[0]), Math.round(position[1])],
    parameters: { ...defaultParameters(spec), ...parameters },
    settings: {},
  };
  return { graph: { ...g, nodes: [...g.nodes, node] }, id };
}

// reaches says whether target can be reached from source along edges.
export function reaches(g: Graph, source: string, target: string): boolean {
  const out = new Map<string, string[]>();
  for (const e of g.edges)
    if (!isToolEdge(g, e))
      (out.get(e.source) ?? out.set(e.source, []).get(e.source)!).push(
        e.target,
      );
  const seen = new Set<string>();
  const stack = [source];
  while (stack.length) {
    const x = stack.pop()!;
    if (x === target) return true;
    if (seen.has(x)) continue;
    seen.add(x);
    stack.push(...(out.get(x) ?? []));
  }
  return false;
}

export type Connection = {
  source: string;
  sourceHandle?: string | null;
  target: string;
  targetHandle?: string | null;
};

// connectProblem says why a connection is refused, or "" when it is fine.
export function connectProblem(
  g: Graph,
  c: Connection,
  specs: Record<string, NodeSpec>,
): string {
  const from = g.nodes.find((n) => n.id === c.source),
    to = g.nodes.find((n) => n.id === c.target);
  if (!from || !to) return "That node is gone.";
  if (from.id === to.id) return "A node cannot connect to itself.";
  if (c.sourceHandle === TOOLS_HANDLE || c.targetHandle === TOOL_HANDLE) {
    if (from.type !== AGENT || c.sourceHandle !== TOOLS_HANDLE)
      return "Connect an AI Agent's Tools to the top of a node.";
    if (!canBeTool(to, specs[to.type]))
      return `${to.name} cannot be a tool: triggers, Loop, Merge and Respond to Webhook cannot.`;
    // An agent used as a tool keeps the tools of its own.
    if (
      g.edges.some(
        (e) => e.target === to.id || (e.source === to.id && !isToolEdge(g, e)),
      )
    )
      return `${to.name} has other connections; a tool connects only to its agent.`;
    if (to.type === AGENT) {
      const up = toolsOf(g);
      let above = 1;
      for (let at = from.id; up.has(at); at = up.get(at)!) {
        if (up.get(at) === to.id)
          return `${from.name} is a tool of ${to.name} already; agents cannot be each other's tools.`;
        above++;
      }
      if (above + agentsBelow(g, to.id) > MAX_AGENT_DEPTH)
        return `That would make agents more than ${MAX_AGENT_DEPTH} deep.`;
    }
    return "";
  }
  const tools = toolsOf(g);
  for (const n of [from, to])
    if (tools.has(n.id))
      return `${n.name} is a tool of ${g.nodes.find((x) => x.id === tools.get(n.id))?.name ?? "an agent"}, so it has no other connections.`;
  const fp = ports(from, specs[from.type]),
    tp = ports(to, specs[to.type]);
  if (!tp.inputs.length)
    return to.type === MCP
      ? `${to.name} is only a tool: connect an AI Agent's Tools to it.`
      : `${to.name} is a trigger: it has no input.`;
  const sh = norm(c.sourceHandle ?? undefined, fp.outputs),
    th = norm(c.targetHandle ?? undefined, tp.inputs);
  if (!fp.outputs.includes(sh)) return `${from.name} has no output ${sh}.`;
  if (!tp.inputs.includes(th)) return `${to.name} has no input ${th}.`;
  if (
    g.edges.some(
      (e) =>
        e.source === from.id &&
        e.target === to.id &&
        norm(e.sourceHandle, fp.outputs) === sh &&
        norm(e.targetHandle, tp.inputs) === th,
    )
  )
    return "Those two are connected already.";
  if (reaches(g, to.id, from.id))
    return "That would make a loop. Flows run left to right; use Split Out or a sub-Flow to repeat work.";
  return "";
}

// connect adds an edge, or returns why it cannot.
export function connect(
  g: Graph,
  c: Connection,
  specs: Record<string, NodeSpec>,
): { graph: Graph; error?: undefined } | { graph?: undefined; error: string } {
  const problem = connectProblem(g, c, specs);
  if (problem) return { error: problem };
  const from = g.nodes.find((n) => n.id === c.source)!,
    to = g.nodes.find((n) => n.id === c.target)!;
  if (c.sourceHandle === TOOLS_HANDLE) {
    const edge: GraphEdge = {
      id: nextId(
        "e",
        g.edges.map((e) => e.id),
      ),
      source: from.id,
      sourceHandle: TOOLS_HANDLE,
      target: to.id,
      targetHandle: TOOL_HANDLE,
    };
    return { graph: { ...g, edges: [...g.edges, edge] } };
  }
  const sh = norm(
      c.sourceHandle ?? undefined,
      ports(from, specs[from.type]).outputs,
    ),
    th = norm(c.targetHandle ?? undefined, ports(to, specs[to.type]).inputs);
  const edge: GraphEdge = {
    id: nextId(
      "e",
      g.edges.map((e) => e.id),
    ),
    source: from.id,
    target: to.id,
  };
  if (sh !== MAIN) edge.sourceHandle = sh;
  if (th !== MAIN) edge.targetHandle = th;
  return { graph: { ...g, edges: [...g.edges, edge] } };
}

// pruneEdges drops edges whose nodes or handles are gone, for example
// after a Merge loses inputs or a Switch a rule.
export function pruneEdges(g: Graph, specs: Record<string, NodeSpec>): Graph {
  const byId = new Map(g.nodes.map((n) => [n.id, n]));
  const edges = g.edges.filter((e) => {
    const from = byId.get(e.source),
      to = byId.get(e.target);
    if (!from || !to) return false;
    if (e.sourceHandle === TOOLS_HANDLE)
      return from.type === AGENT && canBeTool(to, specs[to.type]);
    const fp = ports(from, specs[from.type]),
      tp = ports(to, specs[to.type]);
    return (
      fp.outputs.includes(norm(e.sourceHandle, fp.outputs)) &&
      tp.inputs.includes(norm(e.targetHandle, tp.inputs))
    );
  });
  return edges.length === g.edges.length ? g : { ...g, edges };
}

// removeItems deletes nodes, edges and notes, and whatever refers to the
// nodes: their edges, group memberships and pinned data.
export function removeItems(
  g: Graph,
  sel: {
    nodes?: string[];
    edges?: string[];
    notes?: string[];
    groups?: string[];
  },
): Graph {
  const nodes = new Set(sel.nodes ?? []),
    edges = new Set(sel.edges ?? []),
    notes = new Set(sel.notes ?? []),
    groups = new Set(sel.groups ?? []);
  const pinData = g.pinData
    ? Object.fromEntries(
        Object.entries(g.pinData).filter(([k]) => !nodes.has(k)),
      )
    : undefined;
  return clean({
    ...g,
    nodes: g.nodes.filter((n) => !nodes.has(n.id)),
    edges: g.edges.filter(
      (e) => !edges.has(e.id) && !nodes.has(e.source) && !nodes.has(e.target),
    ),
    notes: (g.notes ?? []).filter((n) => !notes.has(n.id)),
    groups: (g.groups ?? [])
      .filter((x) => !groups.has(x.id))
      .map((x) => ({ ...x, modules: x.modules.filter((m) => !nodes.has(m)) }))
      .filter((x) => x.modules.length),
    pinData,
  });
}

// clean drops empty optional lists so the saved document stays tidy.
function clean(g: Graph): Graph {
  const out = { ...g };
  if (!out.notes?.length) delete out.notes;
  if (!out.groups?.length) delete out.groups;
  if (out.pinData && !Object.keys(out.pinData).length) delete out.pinData;
  return out;
}

export function moveNodes(
  g: Graph,
  moves: Record<string, [number, number]>,
): Graph {
  return {
    ...g,
    nodes: g.nodes.map((n) =>
      moves[n.id]
        ? {
            ...n,
            position: [Math.round(moves[n.id][0]), Math.round(moves[n.id][1])],
          }
        : n,
    ),
  };
}

export function updateNode(
  g: Graph,
  id: string,
  change: (n: GraphNode) => GraphNode,
): Graph {
  return { ...g, nodes: g.nodes.map((n) => (n.id === id ? change(n) : n)) };
}

// renameProblem says why a node cannot take a name, or "".
export function renameProblem(g: Graph, id: string, name: string): string {
  const t = name.trim();
  if (!t) return "Give the node a name.";
  if (t.length > 80) return "Keep names to 80 characters.";
  if (
    g.nodes.some((n) => n.id !== id && n.name.toLowerCase() === t.toLowerCase())
  )
    return "Another node has that name.";
  return "";
}

// --- notes and groups --------------------------------------------------

export function addNote(
  g: Graph,
  at: [number, number],
): { graph: Graph; id: string } {
  const notes = g.notes ?? [];
  const id = nextId(
    "note",
    notes.map((n) => n.id),
  );
  return {
    graph: {
      ...g,
      notes: [
        ...notes,
        {
          id,
          text: "What this part of the Flow does.",
          x: Math.round(at[0]),
          y: Math.round(at[1]),
          width: 240,
          color: "yellow",
        },
      ],
    },
    id,
  };
}

export function updateNote(
  g: Graph,
  id: string,
  change: Partial<GraphNote>,
): Graph {
  return {
    ...g,
    notes: (g.notes ?? []).map((n) => (n.id === id ? { ...n, ...change } : n)),
  };
}

// groupNodes gathers nodes in a new group; a node belongs to one group,
// so they leave any group they were in.
export function groupNodes(
  g: Graph,
  ids: string[],
  summary = "Group",
): { graph: Graph; id: string } {
  const members = ids.filter((id) => g.nodes.some((n) => n.id === id));
  const others = (g.groups ?? [])
    .map((x) => ({
      ...x,
      modules: x.modules.filter((m) => !members.includes(m)),
    }))
    .filter((x) => x.modules.length);
  const id = nextId(
    "group",
    (g.groups ?? []).map((x) => x.id),
  );
  return {
    graph: {
      ...g,
      groups: [
        ...others,
        {
          id,
          summary: uniqueName(
            summary,
            others.map((x) => x.summary),
          ),
          modules: members,
        },
      ],
    },
    id,
  };
}

export function ungroup(g: Graph, groupIds: string[]): Graph {
  return clean({
    ...g,
    groups: (g.groups ?? []).filter((x) => !groupIds.includes(x.id)),
  });
}

export function updateGroup(
  g: Graph,
  id: string,
  change: Partial<GraphGroup>,
): Graph {
  return {
    ...g,
    groups: (g.groups ?? []).map((x) =>
      x.id === id ? { ...x, ...change } : x,
    ),
  };
}

// --- clipboard ---------------------------------------------------------

export const CLIP_KIND = "wemanageit/flow-nodes";
export type Clip = {
  kind: typeof CLIP_KIND;
  nodes: GraphNode[];
  edges: GraphEdge[];
  notes: GraphNote[];
  pinData?: Record<string, unknown[]>;
};

// copyItems takes nodes and notes with the edges between the nodes.
export function copyItems(
  g: Graph,
  nodeIds: string[],
  noteIds: string[] = [],
): Clip {
  const ids = new Set(nodeIds);
  const pins = Object.fromEntries(
    Object.entries(g.pinData ?? {}).filter(([k]) => ids.has(k)),
  );
  return {
    kind: CLIP_KIND,
    nodes: structuredClone(g.nodes.filter((n) => ids.has(n.id))),
    edges: structuredClone(
      g.edges.filter((e) => ids.has(e.source) && ids.has(e.target)),
    ),
    notes: structuredClone(
      (g.notes ?? []).filter((n) => noteIds.includes(n.id)),
    ),
    ...(Object.keys(pins).length ? { pinData: structuredClone(pins) } : {}),
  };
}

export function parseClip(text: string): Clip | null {
  try {
    const v = JSON.parse(text);
    if (v?.kind !== CLIP_KIND || !Array.isArray(v.nodes)) return null;
    return {
      kind: CLIP_KIND,
      nodes: v.nodes.filter(
        (n: GraphNode) =>
          n && typeof n.type === "string" && typeof n.name === "string",
      ),
      edges: Array.isArray(v.edges) ? v.edges : [],
      notes: Array.isArray(v.notes) ? v.notes : [],
      pinData:
        v.pinData && typeof v.pinData === "object" ? v.pinData : undefined,
    };
  } catch {
    return null;
  }
}

// pasteClip adds a clip's nodes with new IDs and de-duplicated names,
// moved by offset, keeping the edges between them.
export function pasteClip(
  g: Graph,
  clip: Clip,
  offset: [number, number],
): { graph: Graph; nodes: string[]; notes: string[] } {
  const ids = g.nodes.map((n) => n.id),
    names = g.nodes.map((n) => n.name);
  const map = new Map<string, string>();
  const nodes: GraphNode[] = [];
  for (const n of clip.nodes) {
    const name = uniqueName(n.name, names);
    const id = nodeId(name, ids);
    ids.push(id);
    names.push(name);
    map.set(n.id, id);
    nodes.push({
      ...structuredClone(n),
      id,
      name,
      position: [
        Math.round((n.position?.[0] ?? 0) + offset[0]),
        Math.round((n.position?.[1] ?? 0) + offset[1]),
      ],
      settings: n.settings ?? {},
    });
  }
  const edgeIds = g.edges.map((e) => e.id);
  const edges: GraphEdge[] = [];
  for (const e of clip.edges) {
    const source = map.get(e.source),
      target = map.get(e.target);
    if (!source || !target) continue;
    const id = nextId("e", edgeIds);
    edgeIds.push(id);
    edges.push({ ...e, id, source, target });
  }
  const noteIds = (g.notes ?? []).map((n) => n.id);
  const notes: GraphNote[] = [];
  for (const n of clip.notes) {
    const id = nextId("note", noteIds);
    noteIds.push(id);
    notes.push({
      ...n,
      id,
      x: Math.round(n.x + offset[0]),
      y: Math.round(n.y + offset[1]),
    });
  }
  const pinData = { ...(g.pinData ?? {}) };
  for (const [k, v] of Object.entries(clip.pinData ?? {}))
    if (map.has(k)) pinData[map.get(k)!] = v;
  return {
    graph: clean({
      ...g,
      nodes: [...g.nodes, ...nodes],
      edges: [...g.edges, ...edges],
      notes: [...(g.notes ?? []), ...notes],
      pinData,
    }),
    nodes: nodes.map((n) => n.id),
    notes: notes.map((n) => n.id),
  };
}

// --- outline -----------------------------------------------------------

export type OutlineRow = {
  node: GraphNode;
  depth: number;
  // branch is the output this row hangs from when its parent has several.
  branch: string;
};

// outline lists nodes in run order, depth first from the triggers, each
// under the first node that feeds it; a node fed by several (after a
// Merge) is listed once, at the shallowest depth among its parents.
export function outline(
  g: Graph,
  specs: Record<string, NodeSpec>,
): OutlineRow[] {
  const byId = new Map(g.nodes.map((n) => [n.id, n]));
  const indeg = new Map(g.nodes.map((n) => [n.id, 0]));
  for (const e of g.edges) indeg.set(e.target, (indeg.get(e.target) ?? 0) + 1);
  const pos = (n: GraphNode) => n.position[1] * 1e4 + n.position[0];
  const outs = (n: GraphNode) => {
    const list = ports(n, specs[n.type]).outputs;
    return g.edges
      .filter((e) => e.source === n.id && byId.has(e.target))
      .map((e) => ({
        e,
        handle: norm(e.sourceHandle, list),
        at: list.indexOf(norm(e.sourceHandle, list)),
      }))
      .sort(
        (a, b) =>
          a.at - b.at ||
          pos(byId.get(a.e.target)!) - pos(byId.get(b.e.target)!),
      );
  };
  const rows: OutlineRow[] = [];
  const seen = new Set<string>();
  const remaining = new Map(indeg);
  const depthOf = new Map<string, number>();
  const visit = (n: GraphNode, depth: number, branch: string) => {
    if (seen.has(n.id)) return;
    seen.add(n.id);
    depthOf.set(n.id, depth);
    rows.push({ node: n, depth, branch });
    const list = outs(n);
    // A node branches when it has several edges or labelled outputs.
    const branched =
      list.length > 1 || (list.length === 1 && list[0].handle !== MAIN);
    for (const x of list) {
      const left = (remaining.get(x.e.target) ?? 1) - 1;
      remaining.set(x.e.target, left);
      // A join waits for its last parent, so it lists after every branch,
      // one level out from its shallowest parent.
      if (left > 0) continue;
      const child = byId.get(x.e.target)!;
      if (indeg.get(child.id)! > 1) {
        const parents = g.edges
          .filter((e) => e.target === child.id)
          .map((e) => depthOf.get(e.source) ?? 0);
        visit(child, Math.max(0, Math.min(...parents) - 1), "");
      } else if (branched) visit(child, depth + 1, handleLabel(n, x.handle));
      else visit(child, depth, "");
    }
  };
  const roots = g.nodes
    .filter((n) => !indeg.get(n.id))
    .sort((a, b) => pos(a) - pos(b));
  for (const r of roots) visit(r, 0, "");
  // Whatever is left sits in a cycle or behind one.
  for (const n of [...g.nodes].sort((a, b) => pos(a) - pos(b))) visit(n, 0, "");
  return rows;
}

// --- JSON ----------------------------------------------------------------

// parseGraph reads a graph document typed into the JSON view, checking
// its shape; the server checks the rest when it is saved or tested.
export function parseGraph(text: string): { graph: Graph } | { error: string } {
  let v: unknown;
  try {
    v = JSON.parse(text);
  } catch (e) {
    return { error: "That is not valid JSON: " + (e as Error).message };
  }
  if (!v || typeof v !== "object" || Array.isArray(v))
    return { error: "A graph is an object with nodes and edges." };
  const g = v as Partial<Graph>;
  if (!Array.isArray(g.nodes)) return { error: "nodes must be a list." };
  if (g.edges !== undefined && !Array.isArray(g.edges))
    return { error: "edges must be a list." };
  const ids = new Set<string>();
  for (const [i, n] of g.nodes.entries()) {
    if (!n || typeof n !== "object")
      return { error: `Node ${i + 1} is not an object.` };
    if (typeof n.id !== "string" || !/^[a-z][a-z0-9_]{0,63}$/.test(n.id))
      return {
        error: `Node ${i + 1} needs an id of lower-case letters, digits and underscores.`,
      };
    if (ids.has(n.id)) return { error: `Two nodes have the id ${n.id}.` };
    ids.add(n.id);
    if (typeof n.type !== "string" || !n.type)
      return { error: `Node ${n.id} needs a type.` };
    if (typeof n.name !== "string" || !n.name)
      return { error: `Node ${n.id} needs a name.` };
    if (
      n.position !== undefined &&
      !(
        Array.isArray(n.position) &&
        n.position.length === 2 &&
        n.position.every((x) => typeof x === "number")
      )
    )
      return { error: `Node ${n.id}'s position must be [x, y].` };
  }
  for (const [i, e] of (g.edges ?? []).entries()) {
    if (!e || typeof e.source !== "string" || typeof e.target !== "string")
      return { error: `Edge ${i + 1} needs a source and a target.` };
    if (!ids.has(e.source) || !ids.has(e.target))
      return {
        error: `Edge ${e.id || i + 1} joins a node that does not exist.`,
      };
  }
  return { graph: normalizeGraph(g) };
}

// --- history -------------------------------------------------------------

export type History = {
  past: Graph[];
  future: Graph[];
  key: string;
  at: number;
};
export const HISTORY_LIMIT = 100;
export const emptyHistory = (): History => ({
  past: [],
  future: [],
  key: "",
  at: 0,
});

// record keeps the graph before an edit. Edits with the same key within
// a second of each other (typing in a field, nudging with arrow keys)
// count as one step; so does everything under a key starting with ~
// (one drag), however long it takes.
export function record(
  h: History,
  before: Graph,
  key = "",
  now = Date.now(),
): History {
  if (key && key === h.key && (key.startsWith("~") || now - h.at < 1000))
    return { ...h, at: now, future: [] };
  return {
    past: [...h.past, before].slice(-HISTORY_LIMIT),
    future: [],
    key,
    at: now,
  };
}

export function undo(
  h: History,
  current: Graph,
): { history: History; graph: Graph } | null {
  if (!h.past.length) return null;
  return {
    graph: h.past[h.past.length - 1],
    history: {
      past: h.past.slice(0, -1),
      future: [current, ...h.future],
      key: "",
      at: 0,
    },
  };
}

export function redo(
  h: History,
  current: Graph,
): { history: History; graph: Graph } | null {
  if (!h.future.length) return null;
  return {
    graph: h.future[0],
    history: {
      past: [...h.past, current],
      future: h.future.slice(1),
      key: "",
      at: 0,
    },
  };
}

// paramShown says whether a parameter shows for a node's parameters: each
// parameter its showWhen names must have one of the listed values, a
// missing one counting as its default.
export function paramShown(
  p: ParamSpec,
  params: Record<string, unknown>,
  all: ParamSpec[],
): boolean {
  for (const [name, want] of Object.entries(p.showWhen ?? {})) {
    let v = params[name];
    if (v === undefined) v = all.find((x) => x.name === name)?.default;
    if (!want.some((w) => String(w) === String(v))) return false;
  }
  return true;
}

// withTestMode gives an If node saved before conditions, which has only an
// expression condition, the mode the engine runs it in (testMode in
// graphnodes.go): expression. Node details show and save it that way.
export function withTestMode(
  type: string,
  params: Record<string, unknown>,
): Record<string, unknown> {
  const legacy =
    type === "core.if" &&
    params.mode === undefined &&
    params.conditions === undefined &&
    params.condition !== undefined;
  return legacy ? { ...params, mode: "expression" } : params;
}

// shownParams are the parameters a node's details show.
export function shownParams(
  type: string,
  params: Record<string, unknown>,
  all: ParamSpec[],
): ParamSpec[] {
  const effective = withTestMode(type, params);
  return all.filter((p) => paramShown(p, effective, all));
}

// resources are a plugin node's operations' resources, in order.
export function resources(spec: NodeSpec): string[] {
  const out: string[] = [];
  for (const o of spec.operations ?? [])
    if (o.resource && !out.includes(o.resource)) out.push(o.resource);
  return out;
}

// PaletteEntry is one entry in the node panel: a node type, or one of a
// plugin node's operations ("Example: Create Ticket").
export type PaletteEntry = { spec: NodeSpec; operation?: OperationSpec };

// paletteEntries are the node panel's entries for a search: every node
// type that matches, plus each plugin operation that matches on its own.
export function paletteEntries(
  specs: NodeSpec[],
  query: string,
): PaletteEntry[] {
  const q = query.trim().toLowerCase();
  const out: PaletteEntry[] = [];
  for (const s of specs) {
    const plugin = s.plugin?.name ?? "";
    if (
      !q ||
      s.title.toLowerCase().includes(q) ||
      s.type.toLowerCase().includes(q) ||
      s.description.toLowerCase().includes(q) ||
      plugin.toLowerCase().includes(q) ||
      (groupLabels[s.group] ?? s.group).toLowerCase().includes(q)
    )
      out.push({ spec: s });
    if (!q || (s.operations?.length ?? 0) < 2) continue;
    for (const o of s.operations ?? []) {
      const text = `${s.title} ${o.title} ${o.resource ?? ""} ${o.description ?? ""}`;
      if (
        text.toLowerCase().includes(q) ||
        q.split(/\s+/).every((w) => text.toLowerCase().includes(w))
      )
        out.push({ spec: s, operation: o });
    }
  }
  return out;
}
