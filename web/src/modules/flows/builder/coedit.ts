import * as Y from "yjs";
import { Awareness } from "y-protocols/awareness";
import {
  joinRoom,
  peerColor,
  peerLabel,
  type CollabStatus,
  type Peer,
} from "../../../lib/collab";
import {
  normalizeGraph,
  setIdSuffix,
  uniqueName,
  type Graph,
  type GraphEdge,
  type GraphGroup,
  type GraphNode,
  type GraphNote,
} from "./graph";

// Co-editing a graph Flow (wmi.collab.v1, see lib/collab.ts). The shared
// Y.Doc holds the Flow as maps keyed by ID, with one entry per field, so
// edits to different fields merge and the same field is last writer wins:
//
//   meta:   name, description (the Flow's), summary, graphDescription, schema
//   flow:   the graph's settings, one entry per setting
//   pins:   pinned data by node ID
//   nodes, edges, notes, groups: ID → Y.Map of fields, plus "i" (creation
//   order) and "by" (the Yjs client that created it). A node's
//   parameters, credentials and settings are nested maps, one entry each.
//
// Every browser reads the document the same way (readFlow), repairing what
// concurrent edits can break: connections to deleted nodes, duplicate node
// names and loops.

export type FlowState = { name: string; description: string; graph: Graph };

export const LOCAL = "local";
const SEED = "seed",
  REPAIR = "repair";

const NESTED = ["parameters", "credentials", "settings"] as const;

// canon is a value's canonical JSON: keys sorted, and null, undefined,
// empty arrays and empty objects left out, so a saved Flow and the shared
// document compare equal whatever order or defaults each one has.
export function canon(v: unknown): string {
  return JSON.stringify(strip(v)) ?? "";
}
function strip(v: unknown): unknown {
  if (v === null || v === undefined) return undefined;
  if (Array.isArray(v)) {
    const a = v.map((x) => strip(x) ?? null);
    return a.length ? a : undefined;
  }
  if (typeof v === "object") {
    const out: Record<string, unknown> = {};
    for (const k of Object.keys(v as object).sort()) {
      const x = strip((v as Record<string, unknown>)[k]);
      if (x !== undefined) out[k] = x;
    }
    return Object.keys(out).length ? out : undefined;
  }
  return v;
}
const same = (a: unknown, b: unknown) => canon(a) === canon(b);

type Item = { id: string };
type Fields = Record<string, unknown>;
type YItem = Y.Map<unknown>;

export function maps(doc: Y.Doc) {
  return {
    meta: doc.getMap<unknown>("meta"),
    flow: doc.getMap<unknown>("flow"),
    pins: doc.getMap<unknown>("pins"),
    nodes: doc.getMap<YItem>("nodes"),
    edges: doc.getMap<YItem>("edges"),
    notes: doc.getMap<YItem>("notes"),
    groups: doc.getMap<YItem>("groups"),
  };
}

export const isEmptyFlow = (doc: Y.Doc) => maps(doc).meta.size === 0;

const nodeFields = (n: GraphNode): Fields => ({
  name: n.name,
  type: n.type,
  typeVersion: n.typeVersion,
  position: n.position,
  parameters: n.parameters,
  credentials: n.credentials,
  settings: n.settings,
});
const edgeFields = (e: GraphEdge): Fields => ({
  source: e.source,
  sourceHandle: e.sourceHandle,
  target: e.target,
  targetHandle: e.targetHandle,
});
const noteFields = (n: GraphNote): Fields => ({
  text: n.text,
  x: n.x,
  y: n.y,
  width: n.width,
  color: n.color,
});
const groupFields = (g: GraphGroup): Fields => ({
  summary: g.summary,
  modules: g.modules,
  collapsed: g.collapsed,
  color: g.color,
});

function setField(m: Y.Map<unknown>, k: string, v: unknown) {
  if (v === undefined) m.delete(k);
  else m.set(k, v);
}

// writeMap writes the entries of an object that changed from base to next.
function writeMap(
  m: Y.Map<unknown>,
  base: Fields | undefined,
  next: Fields | undefined,
) {
  for (const k of Object.keys(base ?? {}))
    if (!next || !(k in next)) m.delete(k);
  for (const [k, v] of Object.entries(next ?? {}))
    if (!base || !same(base[k], v)) setField(m, k, v);
}

function writeItems<T extends Item>(
  doc: Y.Doc,
  map: Y.Map<YItem>,
  base: T[] | undefined,
  next: T[] | undefined,
  fields: (x: T) => Fields,
  nested: readonly string[] = [],
) {
  const before = new Map((base ?? []).map((x) => [x.id, x]));
  const after = new Set((next ?? []).map((x) => x.id));
  for (const id of before.keys()) if (!after.has(id)) map.delete(id);
  let order = 0;
  map.forEach((m) => (order = Math.max(order, Number(m.get("i")) || 0)));
  for (const x of next ?? []) {
    const f = fields(x);
    let m = map.get(x.id);
    const b = m ? before.get(x.id) : undefined;
    const bf = b ? fields(b) : undefined;
    if (!m) {
      m = new Y.Map<unknown>();
      map.set(x.id, m);
      m.set("i", ++order);
      m.set("by", doc.clientID);
    }
    for (const [k, v] of Object.entries(f)) {
      if (nested.includes(k)) {
        if (v === undefined) {
          if (!bf || bf[k] !== undefined) m.delete(k);
          continue;
        }
        let sub = m.get(k) as Y.Map<unknown> | undefined;
        if (!(sub instanceof Y.Map)) {
          sub = new Y.Map<unknown>();
          m.set(k, sub);
          writeMap(sub, undefined, v as Fields);
        } else writeMap(sub, bf?.[k] as Fields | undefined, v as Fields);
      } else if (!bf || !same(bf[k], v)) setField(m, k, v);
    }
  }
}

// writeEdit writes the change from base to next into the document: only
// what this edit changed, so concurrent edits to anything else survive.
// With no base, it writes everything (seeding an empty room).
export function writeEdit(
  doc: Y.Doc,
  base: FlowState | null,
  next: FlowState,
  origin: unknown = LOCAL,
) {
  const m = maps(doc);
  const bg = base?.graph,
    ng = next.graph;
  doc.transact(() => {
    writeMap(
      m.meta,
      base
        ? {
            name: base.name,
            description: base.description,
            summary: bg?.summary,
            graphDescription: bg?.description,
            schema: bg?.schema ?? undefined,
          }
        : undefined,
      {
        name: next.name,
        description: next.description,
        summary: ng.summary,
        graphDescription: ng.description,
        schema: ng.schema ?? undefined,
      },
    );
    writeMap(m.flow, bg?.settings as Fields, ng.settings as Fields);
    writeMap(m.pins, bg?.pinData, ng.pinData);
    writeItems(doc, m.nodes, bg?.nodes, ng.nodes, nodeFields, NESTED);
    writeItems(doc, m.edges, bg?.edges, ng.edges, edgeFields);
    writeItems(doc, m.notes, bg?.notes, ng.notes, noteFields);
    writeItems(doc, m.groups, bg?.groups, ng.groups, groupFields);
  }, origin);
}

export const seedFlow = (doc: Y.Doc, state: FlowState) =>
  writeEdit(doc, null, state, SEED);

export type Repairs = {
  renames: [string, string][];
  dropped: { id: string; by: number; why: "loop" | "dangling" | "duplicate" }[];
};

function entries(map: Y.Map<YItem>) {
  const out: [string, YItem][] = [];
  map.forEach((m, id) => out.push([id, m]));
  return out.sort(
    ([a, x], [b, y]) =>
      (Number(x.get("i")) || 0) - (Number(y.get("i")) || 0) ||
      (a < b ? -1 : a > b ? 1 : 0),
  );
}

function plain(m: YItem, k: string): unknown {
  const v = m.get(k);
  return v instanceof Y.Map ? v.toJSON() : v;
}

function pick(m: YItem, keys: string[]): Fields {
  const out: Fields = {};
  for (const k of keys) {
    const v = plain(m, k);
    if (v !== undefined) out[k] = v;
  }
  return out;
}

// readFlow reads the document as a Flow, with the repairs that make it a
// valid graph. Every browser gets the same result from the same document.
export function readFlow(doc: Y.Doc): { state: FlowState; repairs: Repairs } {
  const m = maps(doc);
  const repairs: Repairs = { renames: [], dropped: [] };
  const names: string[] = [];
  const nodes: GraphNode[] = [];
  for (const [id, x] of entries(m.nodes)) {
    const f = pick(x, [
      "name",
      "type",
      "typeVersion",
      "position",
      "parameters",
      "credentials",
      "settings",
    ]);
    let name = String(f.name ?? id);
    // Expressions find nodes by name: the node created later gives way.
    const unique = uniqueName(name, names);
    if (unique !== name) {
      repairs.renames.push([id, unique]);
      name = unique;
    }
    names.push(name);
    nodes.push({
      ...(f as Partial<GraphNode>),
      id,
      name,
      type: String(f.type ?? ""),
      position: (f.position as [number, number]) ?? [0, 0],
      settings: (f.settings as GraphNode["settings"]) ?? {},
    });
  }
  const ids = new Set(nodes.map((n) => n.id));
  const edges: GraphEdge[] = [];
  const next = new Map<string, string[]>();
  const reaches = (from: string, to: string) => {
    const seen = new Set<string>(),
      stack = [from];
    while (stack.length) {
      const x = stack.pop()!;
      if (x === to) return true;
      if (seen.has(x)) continue;
      seen.add(x);
      stack.push(...(next.get(x) ?? []));
    }
    return false;
  };
  const links = new Set<string>();
  for (const [id, x] of entries(m.edges)) {
    const e = {
      id,
      ...pick(x, ["source", "sourceHandle", "target", "targetHandle"]),
    } as GraphEdge;
    const by = Number(x.get("by")) || 0;
    if (!ids.has(e.source) || !ids.has(e.target)) {
      repairs.dropped.push({ id, by, why: "dangling" });
      continue;
    }
    const link = `${e.source}/${e.sourceHandle ?? ""}>${e.target}/${e.targetHandle ?? ""}`;
    if (links.has(link)) {
      repairs.dropped.push({ id, by, why: "duplicate" });
      continue;
    }
    // Flows must not loop: the connection added later gives way.
    if (reaches(e.target, e.source)) {
      repairs.dropped.push({ id, by, why: "loop" });
      continue;
    }
    links.add(link);
    (next.get(e.source) ?? next.set(e.source, []).get(e.source)!).push(
      e.target,
    );
    edges.push(e);
  }
  const notes = entries(m.notes).map(
    ([id, x]) =>
      ({ id, ...pick(x, ["text", "x", "y", "width", "color"]) }) as GraphNote,
  );
  const groups = entries(m.groups).map(([id, x]) => {
    const g = pick(x, ["summary", "modules", "collapsed", "color"]);
    return {
      ...g,
      id,
      summary: String(g.summary ?? ""),
      modules: ((g.modules as string[]) ?? []).filter((n) => ids.has(n)),
    } as GraphGroup;
  });
  const pinData: Record<string, unknown[]> = {};
  m.pins.forEach((v, id) => {
    if (ids.has(id)) pinData[id] = v as unknown[];
  });
  const meta = m.meta.toJSON() as Fields;
  const graph: Graph = normalizeGraph({
    ...(meta.summary !== undefined ? { summary: String(meta.summary) } : {}),
    ...(meta.graphDescription !== undefined
      ? { description: String(meta.graphDescription) }
      : {}),
    ...(meta.schema ? { schema: meta.schema as Graph["schema"] } : {}),
    nodes,
    edges,
    settings: m.flow.toJSON() as Graph["settings"],
    ...(Object.keys(pinData).length ? { pinData } : {}),
    ...(notes.length ? { notes } : {}),
    ...(groups.length ? { groups } : {}),
  });
  return {
    state: {
      name: String(meta.name ?? ""),
      description: String(meta.description ?? ""),
      graph,
    },
    repairs,
  };
}

// applyRepairs writes readFlow's repairs back, so the next edit starts from
// a valid graph. Browsers that find the same repairs write the same thing.
export function applyRepairs(doc: Y.Doc, r: Repairs) {
  if (!r.renames.length && !r.dropped.length) return;
  const m = maps(doc);
  doc.transact(() => {
    for (const [id, name] of r.renames) m.nodes.get(id)?.set("name", name);
    for (const d of r.dropped) m.edges.delete(d.id);
  }, REPAIR);
}

// --- the room -------------------------------------------------------------

export type PeerView = {
  client: number;
  name: string;
  color: string;
  cursor?: [number, number];
  selected: string[];
  // field is "<node ID>/<parameter>" while they type in a node's field.
  field?: string;
};

export type RoomEvents = {
  onState: (s: FlowState) => void;
  onStatus: (s: CollabStatus) => void;
  onPeers: (peers: PeerView[]) => void;
  onSaved: (version: number, by: string) => void;
  onDeleted: (by: string) => void;
  onNotice: (text: string) => void;
};

// FlowRoom keeps a Flow's shared document in step with the editor. Edits
// made before the room's document arrives are merged into it on arrival.
export class FlowRoom {
  doc = new Y.Doc();
  awareness = new Awareness(this.doc);
  undo: Y.UndoManager;
  status: CollabStatus = "connecting";
  // synced is the state the editor and the document agree on.
  synced: FlowState;
  private ready = false;
  // saved is the version the document was last saved as.
  saved: FlowState;
  private key = "";
  private leave: () => void;
  private others = 0;

  constructor(
    flowId: string,
    saved: FlowState,
    private events: RoomEvents,
  ) {
    this.saved = saved;
    this.synced = saved;
    const m = maps(this.doc);
    this.undo = new Y.UndoManager(
      [m.meta, m.flow, m.pins, m.nodes, m.edges, m.notes, m.groups],
      { trackedOrigins: new Set([LOCAL]), captureTimeout: 1000 },
    );
    this.doc.on("update", (_: Uint8Array, origin: unknown) => {
      if (this.ready && origin !== LOCAL) this.emit();
    });
    this.awareness.on("change", () => this.peers());
    this.leave = joinRoom(
      `/flows/${flowId}/collaborate`,
      this.doc,
      this.awareness,
      () => isEmptyFlow(this.doc),
      {
        onPeers: (list: Peer[]) => {
          this.others = list.length;
          setIdSuffix(
            list.length ? (this.doc.clientID % 1679616).toString(36) : "",
          );
          this.peers();
        },
        onStatus: (s) => {
          this.status = s;
          if (s === "offline") {
            this.ready = false;
            setIdSuffix("");
          }
          events.onStatus(s);
        },
        onReady: (seed) => {
          if (seed) seedFlow(this.doc, this.saved);
          this.ready = true;
          // Edits made while connecting join the shared document.
          const local = this.synced;
          if (!same(local, this.saved)) writeEdit(this.doc, this.saved, local);
          this.undo.clear();
          this.emit();
        },
        onSaved: (version, by) => events.onSaved(version, by),
        onDeleted: events.onDeleted,
      },
    );
  }

  get live() {
    return this.ready;
  }

  private emit() {
    const { state, repairs } = readFlow(this.doc);
    applyRepairs(this.doc, repairs);
    const mine = repairs.dropped.filter(
      (d) => d.by === this.doc.clientID && d.why === "loop",
    );
    if (mine.length)
      this.events.onNotice(
        "Removed a connection that would have made a loop with someone else's change.",
      );
    this.synced = state;
    this.events.onState(state);
  }

  // edit writes one edit, made from base, and returns the merged Flow.
  edit(base: FlowState, next: FlowState, key = ""): FlowState {
    if (!this.ready) {
      this.synced = next;
      return next;
    }
    if (!key || key !== this.key) this.undo.stopCapturing();
    this.key = key;
    writeEdit(this.doc, base, next);
    const { state, repairs } = readFlow(this.doc);
    applyRepairs(this.doc, repairs);
    this.synced = state;
    return state;
  }

  // editGraph writes an edit of the graph alone, made from base.
  editGraph(base: Graph, next: Graph, key = ""): Graph {
    const s = this.synced;
    return this.edit({ ...s, graph: base }, { ...s, graph: next }, key).graph;
  }

  // sync writes what changed in the editor since the last edit or update.
  sync(next: FlowState): FlowState | null {
    if (same(next, this.synced)) return null;
    return this.edit(this.synced, next);
  }

  // load replaces the shared draft with a saved version, for everyone.
  load(state: FlowState) {
    this.saved = state;
    if (!this.ready) return;
    this.undo.stopCapturing();
    writeEdit(this.doc, readFlow(this.doc).state, state);
    this.emit();
  }

  // markSaved records the version the document was last saved as.
  markSaved(state: FlowState) {
    this.saved = state;
  }

  step(redo: boolean) {
    if (!this.ready) return;
    if (redo) this.undo.redo();
    else this.undo.undo();
    this.emit();
  }

  canStep(redo: boolean) {
    return redo ? this.undo.canRedo() : this.undo.canUndo();
  }

  get alone() {
    return this.others === 0;
  }

  // me is this browser's name and colour in the room, once joined.
  me(): { name: string; color: string } | null {
    const user = this.awareness.getLocalState()?.user as
      { name?: string; color?: string } | undefined;
    return user?.name
      ? { name: peerLabel(user.name), color: peerColor(user.color) }
      : null;
  }

  setPresence(p: {
    cursor?: [number, number] | null;
    selected?: string[];
    field?: string | null;
  }) {
    for (const [k, v] of Object.entries(p))
      this.awareness.setLocalStateField(k, v ?? null);
  }

  private peers() {
    const out: PeerView[] = [];
    this.awareness.getStates().forEach((s, client) => {
      const user = s.user as { name?: string; color?: string } | undefined;
      if (client === this.doc.clientID || !user?.name) return;
      out.push({
        client,
        name: peerLabel(user.name),
        color: peerColor(user.color),
        cursor: Array.isArray(s.cursor)
          ? (s.cursor as [number, number])
          : undefined,
        selected: Array.isArray(s.selected) ? (s.selected as string[]) : [],
        field: typeof s.field === "string" ? s.field : undefined,
      });
    });
    this.events.onPeers(out);
  }

  close() {
    this.leave();
    setIdSuffix("");
    this.undo.destroy();
    this.awareness.destroy();
    this.doc.destroy();
  }
}
