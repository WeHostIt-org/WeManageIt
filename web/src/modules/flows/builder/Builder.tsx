import {
  createContext,
  Fragment,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import {
  Background,
  BackgroundVariant,
  BaseEdge,
  EdgeLabelRenderer,
  getBezierPath,
  Handle,
  MiniMap,
  NodeResizer,
  Position,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  useStore,
  ViewportPortal,
  type Edge,
  type EdgeChange,
  type EdgeProps,
  type FinalConnectionState,
  type Node,
  type NodeChange,
  type NodeProps,
} from "@xyflow/react";
import "@xyflow/react/dist/base.css";
import {
  Check,
  ChevronDown,
  ChevronRight,
  Group,
  Keyboard,
  Maximize,
  Maximize2,
  Minus,
  Network,
  Pause,
  Pin,
  Plus,
  StickyNote,
  X,
} from "lucide-react";
import { Modal } from "../../../components/ui";
import {
  addNode,
  addNote,
  AGENT,
  canBeTool,
  connect,
  connectProblem,
  copyItems,
  groupNodes,
  handleLabel,
  isToolEdge,
  MAIN,
  moveNodes,
  NOTE_COLORS,
  parseClip,
  pasteClip,
  ports,
  removeItems,
  TOOL_HANDLE,
  toolName,
  TOOLS_HANDLE,
  toolsOf,
  ungroup,
  updateGroup,
  updateNode,
  renameProblem,
  updateNote,
  type Clip,
  type Connection,
  type Graph,
  type GraphGroup,
  type GraphNode,
  type GraphNote,
  type NodeRun,
  type NodeSpec,
} from "./graph";
import type { PeerView } from "./coedit";
import type { GraphDiff, Status } from "./diff";
import { NodeIcon } from "./icons";
import NodePalette, { DRAG_OPERATION, DRAG_TYPE } from "./NodePalette";
import { tidy } from "./tidy";
import { SCHEDULE, scheduleSummary } from "./schedule";
import { left } from "./listen";
import { poll } from "../../../lib/poll";
import { HelpTip } from "../../../components/HelpTip";

export const NODE_W = 220;
export const nodeHeight = (inputs: number, outputs: number) =>
  Math.max(64, 20 + 24 * Math.max(inputs, outputs));
const slot = (i: number, n: number) => `${((i + 1) / (n + 1)) * 100}%`;
const isMac =
  typeof navigator !== "undefined" &&
  /Mac|iPhone|iPad/.test(navigator.platform);

export type Selection = {
  nodes: string[];
  edges: string[];
  notes: string[];
  groups: string[];
};
export const noSelection: Selection = {
  nodes: [],
  edges: [],
  notes: [],
  groups: [],
};

// RunState is a node's latest record in the run shown on the canvas.
export type RunState = {
  state: string;
  items: number;
  outputs: number[];
  error?: string;
};

// runStates reads a graph run's top-level node records, the last run of
// each node winning.
export function runStates(
  nodes: NodeRun[] | undefined,
): Record<string, RunState> {
  const out: Record<string, RunState> = {};
  for (const r of nodes ?? []) {
    if (r.path.includes(">")) continue;
    out[r.nodeId] = {
      state: r.state,
      items: (r.outputCounts ?? []).reduce((a, b) => a + b, 0),
      outputs: r.outputCounts ?? [],
      error: r.error,
    };
  }
  return out;
}

// The last copied nodes, for pasting when the clipboard is out of reach.
let memoryClip: Clip | null = null;

type Actions = {
  readOnly: boolean;
  note: (id: string, change: Partial<GraphNote>, key?: string) => void;
  group: (id: string, change: Partial<GraphGroup>, key?: string) => void;
  removeEdge: (id: string) => void;
  // renaming is the node being renamed in place (F2); rename ends it with
  // the new name, or null to keep the old one.
  renaming: string;
  rename: (id: string, name: string | null) => void;
  nameProblem: (id: string, name: string) => string;
};
const BuilderActions = createContext<Actions>({
  readOnly: true,
  note: () => {},
  group: () => {},
  removeEdge: () => {},
  renaming: "",
  rename: () => {},
  nameProblem: () => "",
});

// RenameField renames a node in place on the canvas.
function RenameField({ id, name }: { id: string; name: string }) {
  const actions = useContext(BuilderActions);
  const [value, setValue] = useState(name);
  const problem = actions.nameProblem(id, value);
  const done = useRef(false);
  const end = (v: string | null) => {
    if (done.current) return;
    done.current = true;
    actions.rename(id, v);
  };
  return (
    <input
      className="nodrag nowheel bn-rename"
      aria-label="Node name"
      autoFocus
      value={value}
      maxLength={80}
      aria-invalid={!!problem}
      title={problem || "Enter keeps the name; Esc cancels"}
      onFocus={(e) => e.target.select()}
      onChange={(e) => setValue(e.target.value)}
      onBlur={() => end(problem ? null : value)}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.key === "Enter" && !problem) end(value);
        if (e.key === "Escape") end(null);
      }}
    />
  );
}

type NodeData = {
  node: GraphNode;
  spec?: NodeSpec;
  inputs: string[];
  outputs: string[];
  // linked lists the connected outputs, whose edges carry the label.
  linked: string;
  run?: RunState;
  // pinned is how many pinned items stand in for the node in test runs.
  pinned?: number;
  // agent shows the AI Agent's Tools handle; toolHandle the handle an
  // agent's Tools connect to; asTool the tool name a tool node goes by.
  agent?: boolean;
  toolHandle?: boolean;
  asTool?: string;
  // peers are the people co-editing the Flow who selected this node.
  peers?: { name: string; color: string }[];
  diff?: Status;
  // mark is what a Build with AI proposal does to the node.
  mark?: "added" | "changed" | "removed";
  // change: the node changed since the shown test run, or comes after one
  // that did (changed.ts).
  change?: "changed" | "stale";
  // listening: until when the node listens for a test event (listen.ts).
  listening?: number;
};
type NoteData = { note: GraphNote };
type GroupData = { group: GraphGroup; count: number };
type EdgeData = { count?: number; label: string; active: boolean };

const runIcon = (state: string) =>
  state === "succeeded" ? (
    <Check size={12} />
  ) : state === "waiting" ? (
    <Pause size={12} />
  ) : state === "failed" ? (
    <X size={12} />
  ) : null;

function FlowNode({ data, selected }: NodeProps<Node<NodeData>>) {
  const { node, spec, inputs, outputs, linked, run, pinned, peers, diff } =
    data;
  const { renaming } = useContext(BuilderActions);
  const failed = run?.state === "failed";
  const names = peers?.map((p) => p.name).join(", ");
  return (
    <div
      className={
        "bn-node" +
        (selected ? " selected" : "") +
        (node.settings.disabled ? " disabled" : "") +
        (failed ? " failed" : "") +
        (data.asTool ? " as-tool" : "") +
        (!spec && node.type.startsWith("plugin:") ? " missing" : "") +
        (peers?.length ? " peer" : "") +
        (diff ? " diff-" + diff : "") +
        (data.mark ? " ai-" + data.mark : "") +
        (data.change ? " change-" + data.change : "")
      }
      style={
        {
          height: nodeHeight(inputs.length, outputs.length),
          ...(peers?.length ? { "--peer": peers[0].color } : {}),
        } as CSSProperties
      }
      title={node.settings.notes || spec?.description}
    >
      {data.toolHandle && (
        <Handle
          id={TOOL_HANDLE}
          type="target"
          position={Position.Top}
          className="bn-tool-handle"
          title="Connect an AI Agent's Tools here"
        />
      )}
      {data.agent && (
        <>
          <Handle
            id={TOOLS_HANDLE}
            type="source"
            position={Position.Bottom}
            className="bn-tools-handle"
            title="Tools: connect nodes the agent may call"
          />
          <span className="bn-handle-label tools">Tools</span>
        </>
      )}
      {names && <span className="bn-peer-tag">{names}</span>}
      {diff && diff !== "moved" && (
        <span className={"bn-diff-tag " + diff}>
          {diff === "added"
            ? "Added"
            : diff === "removed"
              ? "Removed"
              : "Changed"}
        </span>
      )}
      {data.listening !== undefined && <ListeningTag until={data.listening} />}
      {data.change && !diff && data.listening === undefined && (
        <span
          className={"bn-change-tag " + data.change}
          title={
            data.change === "changed"
              ? "Changed since the shown test run; partial runs run it again"
              : "After a changed node; partial runs run it again"
          }
        >
          {data.change === "changed" ? "Changed" : "Stale"}
        </span>
      )}
      {inputs.map((p, i) => (
        <Fragment key={p}>
          <Handle
            id={p}
            type="target"
            position={Position.Left}
            style={{ top: slot(i, inputs.length) }}
          />
          {inputs.length > 1 && (
            <span
              className="bn-handle-label in"
              style={{ top: slot(i, inputs.length) }}
            >
              {i + 1}
            </span>
          )}
        </Fragment>
      ))}
      <NodeIcon type={node.type} group={spec?.group} icon={spec?.icon} />
      <span className="bn-node-text">
        {renaming === node.id ? (
          <RenameField id={node.id} name={node.name} />
        ) : (
          <strong>{node.name}</strong>
        )}
        <small>
          {data.asTool ? (
            <>
              Tool · <span className="mono">{data.asTool}</span>
            </>
          ) : node.type === SCHEDULE ? (
            scheduleSummary(node.parameters ?? {})
          ) : (
            (spec?.title ??
            (node.type.startsWith("plugin:")
              ? "Plugin not installed"
              : node.type))
          )}
          {node.settings.disabled ? " · disabled" : ""}
        </small>
      </span>
      {outputs.map((p, i) => {
        const label = linked.split(",").includes(p) ? "" : handleLabel(node, p);
        return (
          <Fragment key={p}>
            <Handle
              id={p}
              type="source"
              position={Position.Right}
              className={p === "error" ? "error" : ""}
              style={{ top: slot(i, outputs.length) }}
            />
            {label && (
              <span
                className="bn-handle-label out"
                style={{ top: slot(i, outputs.length) }}
              >
                {label}
              </span>
            )}
          </Fragment>
        );
      })}
      {pinned !== undefined && !run && (
        <span
          className="bn-run pinned"
          title="Test runs use this node's pinned data"
        >
          <Pin size={11} aria-hidden="true" />
          Pinned
        </span>
      )}
      {run && (
        <span className={"bn-run " + run.state} title={run.error}>
          {runIcon(run.state)}
          {run.state === "succeeded"
            ? `${run.items} ${run.items === 1 ? "item" : "items"}`
            : run.state}
        </span>
      )}
    </div>
  );
}

// ListeningTag counts down a node's listen for a test event.
function ListeningTag({ until }: { until: number }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    return poll(() => setNow(Date.now()), 1000);
  }, []);
  return (
    <span className="bn-listen-tag" title="Listening for a test event">
      <span className="nd-pulse" aria-hidden="true" />
      Listening {left(until, now)}
    </span>
  );
}

function NoteNode({ id, data, selected }: NodeProps<Node<NoteData>>) {
  const { note } = data;
  const actions = useContext(BuilderActions);
  const [editing, setEditing] = useState(false);
  const noteId = id.slice(5);
  return (
    <div
      className={
        "bn-note c-" + (note.color || "yellow") + (selected ? " selected" : "")
      }
    >
      {!actions.readOnly && (
        <NodeResizer
          isVisible={selected}
          minWidth={140}
          maxWidth={720}
          minHeight={40}
          lineClassName="bn-resize-line"
          handleClassName="bn-resize-handle"
        />
      )}
      {editing ? (
        <textarea
          className="nodrag nowheel"
          autoFocus
          aria-label="Note text"
          defaultValue={note.text}
          onBlur={(e) => {
            setEditing(false);
            if (e.target.value !== note.text)
              actions.note(noteId, { text: e.target.value });
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") (e.target as HTMLTextAreaElement).blur();
            e.stopPropagation();
          }}
        />
      ) : (
        <p onDoubleClick={() => !actions.readOnly && setEditing(true)}>
          {note.text}
        </p>
      )}
      {selected && !actions.readOnly && !editing && (
        <div className="bn-note-tools nodrag">
          <button type="button" onClick={() => setEditing(true)}>
            Edit
          </button>
          {NOTE_COLORS.map((c) => (
            <button
              key={c}
              type="button"
              className={
                "bn-swatch c-" +
                c +
                ((note.color || "yellow") === c ? " on" : "")
              }
              aria-label={c[0].toUpperCase() + c.slice(1)}
              aria-pressed={(note.color || "yellow") === c}
              onClick={() => actions.note(noteId, { color: c })}
            />
          ))}
        </div>
      )}
    </div>
  );
}

function GroupName({ group }: { group: GraphGroup }) {
  const actions = useContext(BuilderActions);
  const [editing, setEditing] = useState(false);
  return editing ? (
    <input
      className="nodrag bn-group-name"
      autoFocus
      aria-label="Group name"
      defaultValue={group.summary}
      maxLength={80}
      onBlur={(e) => {
        setEditing(false);
        const v = e.target.value.trim();
        if (v && v !== group.summary) actions.group(group.id, { summary: v });
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === "Escape")
          (e.target as HTMLInputElement).blur();
        e.stopPropagation();
      }}
    />
  ) : (
    <span
      className="bn-group-name"
      onDoubleClick={() => !actions.readOnly && setEditing(true)}
      title={actions.readOnly ? undefined : "Double-click to rename"}
    >
      {group.summary}
    </span>
  );
}

function GroupFrame({ data, selected }: NodeProps<Node<GroupData>>) {
  const actions = useContext(BuilderActions);
  return (
    <div className={"bn-group" + (selected ? " selected" : "")}>
      <div className="bn-group-head">
        <button
          type="button"
          className="nodrag"
          aria-label={"Collapse " + data.group.summary}
          onClick={() => actions.group(data.group.id, { collapsed: true })}
        >
          <ChevronDown size={14} />
        </button>
        <GroupName group={data.group} />
      </div>
    </div>
  );
}

function GroupCard({ data, selected }: NodeProps<Node<GroupData>>) {
  const actions = useContext(BuilderActions);
  return (
    <div
      className={"bn-node bn-group-card" + (selected ? " selected" : "")}
      style={{ height: 64 }}
    >
      <Handle
        id="in"
        type="target"
        position={Position.Left}
        isConnectable={false}
      />
      <button
        type="button"
        className="nodrag bn-icon"
        aria-label={"Expand " + data.group.summary}
        onClick={() => actions.group(data.group.id, { collapsed: false })}
      >
        <ChevronRight size={15} />
      </button>
      <span className="bn-node-text">
        <GroupName group={data.group} />
        <small>
          Group of {data.count} {data.count === 1 ? "node" : "nodes"}
        </small>
      </span>
      <Handle
        id="out"
        type="source"
        position={Position.Right}
        isConnectable={false}
      />
    </div>
  );
}

function FlowEdge(props: EdgeProps<Edge<EdgeData>>) {
  const actions = useContext(BuilderActions);
  const [path, x, y] = getBezierPath(props);
  const d = props.data;
  const text = [
    d?.label,
    d?.count !== undefined
      ? `${d.count} ${d.count === 1 ? "item" : "items"}`
      : "",
  ]
    .filter(Boolean)
    .join(" · ");
  return (
    <>
      <BaseEdge
        id={props.id}
        path={path}
        markerEnd={props.markerEnd}
        interactionWidth={18}
      />
      <EdgeLabelRenderer>
        <div
          className={
            "bn-edge-label nodrag nopan" + (d?.active ? " active" : "")
          }
          style={{
            transform: `translate(-50%, -50%) translate(${x}px,${y}px)`,
          }}
        >
          {text && <span>{text}</span>}
          {props.selected && !actions.readOnly && (
            <button
              type="button"
              aria-label="Delete connection"
              onClick={() => actions.removeEdge(props.id)}
            >
              <X size={12} />
            </button>
          )}
        </div>
      </EdgeLabelRenderer>
    </>
  );
}

const nodeTypes = {
  wmi: FlowNode,
  wmiNote: NoteNode,
  wmiGroup: GroupFrame,
  wmiGroupCard: GroupCard,
};
const edgeTypes = { wmi: FlowEdge };

export type BuilderProps = {
  graph: Graph;
  specs: Record<string, NodeSpec>;
  specList: NodeSpec[];
  onChange: (g: Graph, key?: string) => void;
  selection: Selection;
  onSelection: (s: Selection) => void;
  runs?: Record<string, RunState>;
  readOnly?: boolean;
  onUndo?: () => void;
  onRedo?: () => void;
  onSave?: () => void;
  // onOpenNode opens a node's details (Enter, double-click); onRunNode
  // runs it (Shift Enter).
  onOpenNode?: (id: string) => void;
  onRunNode?: (id: string) => void;
  // peers are the others co-editing the Flow; onPointer reports this
  // browser's pointer on the canvas, in canvas coordinates.
  peers?: PeerView[];
  onPointer?: (at: [number, number] | null) => void;
  // diff marks nodes and connections when reviewing versions.
  diff?: GraphDiff["status"];
  // focus centres the canvas on a node (at changes with each request).
  focus?: { id: string; at: number };
  // marks show a Build with AI proposal: what it adds, changes and removes.
  marks?: Record<string, "added" | "changed" | "removed">;
  // changes mark the nodes changed since the shown test run, and the
  // stale ones after them.
  changes?: Record<string, "changed" | "stale">;
  // listens: the nodes listening for a test event, until when.
  listens?: Record<string, number>;
  // onPin pins the node's output from the shown run, or unpins it (P).
  onPin?: (id: string) => void;
  // onFullScreen fills the screen with the editor, or leaves it.
  onFullScreen?: () => void;
  fullScreen?: boolean;
  // request asks the canvas to do something from outside, such as the
  // command bar; at changes with each request.
  request?: CanvasRequest;
};

export type CanvasRequest = {
  kind: "tidy" | "help" | "rename" | "add" | "focus";
  id?: string;
  spec?: NodeSpec;
  at: number;
};

export default function Builder(props: BuilderProps) {
  return (
    <ReactFlowProvider>
      <Canvas {...props} />
    </ReactFlowProvider>
  );
}

const sameList = (a: string[], b: string[]) =>
  a.length === b.length && a.every((x, i) => x === b[i]);

function Canvas({
  graph,
  specs,
  specList,
  onChange,
  selection,
  onSelection,
  runs,
  readOnly = false,
  onUndo,
  onRedo,
  onSave,
  onOpenNode,
  onRunNode,
  peers,
  onPointer,
  diff,
  focus,
  marks,
  changes,
  listens,
  onPin,
  onFullScreen,
  fullScreen = false,
  request,
}: BuilderProps) {
  const flow = useReactFlow();
  const zoom = useStore((s) => s.transform[2]);
  const wrapper = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);
  // A Build with AI proposal comes into view as it arrives, in the part
  // of the canvas a floating side panel leaves free.
  const proposing = !!marks;
  useEffect(() => {
    if (!proposing) return;
    const t = setTimeout(() => {
      const box = wrapper.current?.getBoundingClientRect();
      const panel = wrapper.current
        ?.closest(".bn-body")
        ?.querySelector(":scope > .bn-panel")
        ?.getBoundingClientRect();
      const nodes = flow.getNodes();
      if (!box || !nodes.length) return;
      const cover =
        panel && panel.left < box.right ? box.right - panel.left : 0;
      const width = Math.max(box.width - cover, box.width / 3);
      const b = flow.getNodesBounds(nodes);
      const zoom = Math.min(
        1.2,
        width / (b.width * 1.3 || 1),
        box.height / (b.height * 1.6 || 1),
      );
      void flow.setViewport(
        {
          x: (width - b.width * zoom) / 2 - b.x * zoom,
          y: (box.height - b.height * zoom) / 2 - b.y * zoom,
          zoom,
        },
        { duration: 250 },
      );
    }, 80);
    return () => clearTimeout(t);
  }, [proposing, marks]);
  const measured = useRef(new Map<string, { width: number; height: number }>());
  const [tick, setTick] = useState(0);
  const [toast, setToast] = useState("");
  // The canvas says how to select an area until the person has done it.
  const [hint, setHint] = useState(() => !seen(HINT_KEY));
  const areaSelected = () => {
    if (hint) markSeen(HINT_KEY);
    setHint(false);
  };
  const [palette, setPalette] = useState<null | {
    connect?: { from: string; handle: string; at: [number, number] };
  }>(null);
  const [help, setHelp] = useState(false);
  const [renaming, setRenaming] = useState("");
  const pointer = useRef<[number, number] | null>(null);
  const dragKey = useRef("");
  const drags = useRef(0);

  // graphRef keeps the latest graph for handlers React Flow holds on to.
  const graphRef = useRef(graph);
  graphRef.current = graph;
  const selRef = useRef(selection);
  selRef.current = selection;

  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => setToast(""), 4000);
    return () => clearTimeout(t);
  }, [toast]);

  const size = useCallback(
    (id: string) => {
      const m = measured.current.get(id);
      if (m) return m;
      const n = graphRef.current.nodes.find((x) => x.id === id);
      const p = n
        ? ports(n, specs[n.type])
        : { inputs: [MAIN], outputs: [MAIN] };
      return {
        width: NODE_W,
        height: nodeHeight(p.inputs.length, p.outputs.length),
      };
    },
    [specs],
  );

  // --- graph → React Flow -------------------------------------------------
  const cache = useRef(new Map<string, { deps: unknown[]; node: Node }>());
  const memo = (id: string, deps: unknown[], make: () => Node): Node => {
    const c = cache.current.get(id);
    if (
      c &&
      c.deps.length === deps.length &&
      c.deps.every((d, i) => d === deps[i])
    )
      return c.node;
    const node = make();
    cache.current.set(id, { deps, node });
    return node;
  };

  const hidden = useMemo(() => {
    const out = new Map<string, string>();
    for (const x of graph.groups ?? [])
      if (x.collapsed) for (const m of x.modules) out.set(m, x.id);
    return out;
  }, [graph.groups]);

  const sel = useMemo(
    () => ({
      nodes: new Set(selection.nodes),
      edges: new Set(selection.edges),
      notes: new Set(selection.notes),
      groups: new Set(selection.groups),
    }),
    [selection],
  );

  // Who has each node selected, for the rings and name tags.
  const peerSel = useMemo(() => {
    const out = new Map<string, { name: string; color: string }[]>();
    for (const p of peers ?? [])
      for (const id of p.selected)
        (out.get(id) ?? out.set(id, []).get(id)!).push({
          name: p.name,
          color: p.color,
        });
    return out;
  }, [peers]);
  const peerKey = (id: string) =>
    (peerSel.get(id) ?? []).map((p) => p.name + p.color).join("|");

  useEffect(() => {
    if (!focus) return;
    void flow.fitView({
      nodes: [{ id: focus.id }],
      duration: 250,
      maxZoom: 1,
      padding: 0.6,
    });
  }, [focus?.at]);

  const rfNodes = useMemo(() => {
    const out: Node[] = [];
    const byId = new Map(graph.nodes.map((n) => [n.id, n]));
    const tools = toolsOf(graph);
    // An agent's own tools do not keep it from being another agent's tool.
    const wired = new Set(
      graph.edges.flatMap((e) =>
        isToolEdge(graph, e) ? [e.target] : [e.source, e.target],
      ),
    );
    for (const x of graph.groups ?? []) {
      const members = x.modules
        .map((m) => byId.get(m))
        .filter(Boolean) as GraphNode[];
      if (!members.length) continue;
      const box = members.reduce(
        (b, n) => {
          const s = size(n.id);
          return {
            x0: Math.min(b.x0, n.position[0]),
            y0: Math.min(b.y0, n.position[1]),
            x1: Math.max(b.x1, n.position[0] + s.width),
            y1: Math.max(b.y1, n.position[1] + s.height),
          };
        },
        { x0: Infinity, y0: Infinity, x1: -Infinity, y1: -Infinity },
      );
      const id = "group:" + x.id;
      const m = measured.current.get(id);
      if (x.collapsed)
        out.push(
          memo(
            id,
            [
              x,
              members.length,
              box.x0,
              box.y0,
              sel.groups.has(x.id),
              m?.width,
              m?.height,
            ],
            () => ({
              id,
              type: "wmiGroupCard",
              position: { x: box.x0, y: box.y0 },
              data: { group: x, count: members.length },
              selected: sel.groups.has(x.id),
              measured: m,
              width: NODE_W,
            }),
          ),
        );
      else
        out.push(
          memo(
            id,
            [x, box.x0, box.y0, box.x1, box.y1, sel.groups.has(x.id)],
            () => ({
              id,
              type: "wmiGroup",
              position: { x: box.x0 - 24, y: box.y0 - 44 },
              data: { group: x, count: members.length },
              selected: sel.groups.has(x.id),
              zIndex: -1,
              width: box.x1 - box.x0 + 48,
              height: box.y1 - box.y0 + 68,
              measured: {
                width: box.x1 - box.x0 + 48,
                height: box.y1 - box.y0 + 68,
              },
              ariaLabel: "Group " + x.summary,
            }),
          ),
        );
    }
    for (const n of graph.notes ?? []) {
      const id = "note:" + n.id;
      const m = measured.current.get(id);
      out.push(
        memo(
          id,
          [n, sel.notes.has(n.id), m?.width, m?.height, readOnly],
          () => ({
            id,
            type: "wmiNote",
            position: { x: n.x, y: n.y },
            data: { note: n },
            selected: sel.notes.has(n.id),
            style: { width: n.width ?? 240 },
            measured: m,
            zIndex: -1,
            ariaLabel: "Note",
          }),
        ),
      );
    }
    for (const n of graph.nodes) {
      if (hidden.has(n.id)) continue;
      const spec = specs[n.type];
      const run = runs?.[n.id];
      const pinned = graph.pinData?.[n.id]?.length;
      const m = measured.current.get(n.id);
      const linked = graph.edges
        .filter((e) => e.source === n.id && !hidden.has(e.target))
        .map((e) => e.sourceHandle)
        .join(",");
      const asTool = tools.has(n.id) ? toolName(n) : undefined;
      // While the Flow has an agent, a node with no connections can
      // take its Tools.
      const toolHandle =
        asTool !== undefined ||
        (!readOnly &&
          graph.nodes.some((a) => a.type === AGENT && a.id !== n.id) &&
          canBeTool(n, spec) &&
          !wired.has(n.id));
      out.push(
        memo(
          n.id,
          [
            n,
            spec,
            run,
            pinned,
            sel.nodes.has(n.id),
            m?.width,
            m?.height,
            linked,
            asTool,
            toolHandle,
            peerKey(n.id),
            diff?.nodes[n.id],
            marks?.[n.id],
            changes?.[n.id],
            listens?.[n.id],
          ],
          () => {
            // A tool node runs only when its agent calls it.
            const p =
              asTool !== undefined
                ? { inputs: [], outputs: [] }
                : ports(n, spec);
            return {
              id: n.id,
              type: "wmi",
              position: { x: n.position[0], y: n.position[1] },
              data: {
                node: n,
                spec,
                inputs: p.inputs,
                outputs: p.outputs,
                linked,
                run,
                pinned,
                agent: n.type === AGENT,
                toolHandle,
                asTool,
                peers: peerSel.get(n.id),
                diff: diff?.nodes[n.id],
                mark: marks?.[n.id],
                change: changes?.[n.id],
                listening: listens?.[n.id],
              },
              selected: sel.nodes.has(n.id),
              measured: m,
              ariaLabel: `${n.name}, ${spec?.title ?? n.type}`,
            };
          },
        ),
      );
    }
    return out;
    // size reads measured, which the tick refreshes.
  }, [
    graph,
    specs,
    runs,
    sel,
    hidden,
    readOnly,
    size,
    tick,
    peerSel,
    diff,
    marks,
    changes,
    listens,
  ]);

  const rfEdges = useMemo(() => {
    const byId = new Map(graph.nodes.map((n) => [n.id, n]));
    const out: Edge<EdgeData>[] = [];
    const seen = new Set<string>();
    for (const e of graph.edges) {
      const from = byId.get(e.source),
        to = byId.get(e.target);
      if (!from || !to) continue;
      if (isToolEdge(graph, e)) {
        if (hidden.has(e.source) || hidden.has(e.target)) continue;
        out.push({
          id: e.id,
          type: "wmi",
          source: e.source,
          target: e.target,
          sourceHandle: TOOLS_HANDLE,
          targetHandle: TOOL_HANDLE,
          selected: sel.edges.has(e.id),
          data: { label: "", active: false },
          className: "tool",
        });
        continue;
      }
      const fp = ports(from, specs[from.type]),
        tp = ports(to, specs[to.type]);
      const sh = e.sourceHandle || fp.outputs[0] || MAIN,
        th = e.targetHandle || tp.inputs[0] || MAIN;
      const hs = hidden.get(e.source),
        ht = hidden.get(e.target);
      if (hs && hs === ht) continue;
      const source = hs ? "group:" + hs : e.source,
        target = ht ? "group:" + ht : e.target;
      // A collapsed group shows one edge per outside neighbour.
      const key = `${source}/${hs ? "out" : sh}>${target}/${ht ? "in" : th}`;
      if ((hs || ht) && seen.has(key)) continue;
      seen.add(key);
      const run = runs?.[e.source];
      const count =
        run && !hs && !ht ? run.outputs[fp.outputs.indexOf(sh)] : undefined;
      out.push({
        id: e.id,
        type: "wmi",
        source,
        target,
        sourceHandle: hs ? "out" : sh,
        targetHandle: ht ? "in" : th,
        selected: sel.edges.has(e.id),
        selectable: !hs && !ht,
        data: {
          count,
          label: hs ? "" : fp.outputs.length > 1 ? handleLabel(from, sh) : "",
          active: count !== undefined && count > 0,
        },
        className:
          [
            sh === "error" ? "error" : "",
            diff?.edges[e.id] ? "diff-" + diff.edges[e.id] : "",
          ]
            .filter(Boolean)
            .join(" ") || undefined,
      });
    }
    return out;
  }, [graph, specs, runs, sel, hidden, diff]);

  // --- edits ----------------------------------------------------------------
  const change = useCallback(
    (g: Graph, key?: string) => onChange(g, key),
    [onChange],
  );
  const say = (text: string) => setToast(text);

  const onNodesChange = useCallback(
    (changes: NodeChange[]) => {
      let g = graphRef.current;
      let edited = false,
        measuredChanged = false,
        key = "";
      const moves: Record<string, [number, number]> = {};
      const s = selRef.current;
      const next = {
        nodes: [...s.nodes],
        notes: [...s.notes],
        groups: [...s.groups],
        edges: [...s.edges],
      };
      let selChanged = false;
      for (const c of changes) {
        if (c.type === "dimensions" && c.dimensions) {
          const prev = measured.current.get(c.id);
          if (
            !prev ||
            prev.width !== c.dimensions.width ||
            prev.height !== c.dimensions.height
          ) {
            measured.current.set(c.id, c.dimensions);
            measuredChanged = true;
          }
          if (c.resizing && c.id.startsWith("note:")) {
            g = updateNote(g, c.id.slice(5), {
              width: Math.round(c.dimensions.width),
            });
            edited = true;
            key = "resize:" + c.id;
          }
        } else if (c.type === "position" && c.position && !readOnly) {
          key = c.dragging ? dragKey.current || "~drag" : "nudge";
          if (c.id.startsWith("note:")) {
            g = updateNote(g, c.id.slice(5), {
              x: Math.round(c.position.x),
              y: Math.round(c.position.y),
            });
            edited = true;
          } else if (c.id.startsWith("group:")) {
            // Dragging a group, open or collapsed, moves its nodes.
            const current = flow.getNode(c.id)?.position;
            const x = g.groups?.find((y) => "group:" + y.id === c.id);
            if (current && x) {
              const dx = c.position.x - current.x,
                dy = c.position.y - current.y;
              for (const m of x.modules) {
                const n = g.nodes.find((y) => y.id === m);
                if (n)
                  moves[m] = [
                    (moves[m]?.[0] ?? n.position[0]) + dx,
                    (moves[m]?.[1] ?? n.position[1]) + dy,
                  ];
              }
            }
          } else moves[c.id] = [c.position.x, c.position.y];
        } else if (c.type === "select") {
          const [list, id] = c.id.startsWith("note:")
            ? [next.notes, c.id.slice(5)]
            : c.id.startsWith("group:")
              ? [next.groups, c.id.slice(6)]
              : [next.nodes, c.id];
          const i = list.indexOf(id);
          if (c.selected && i < 0) list.push(id);
          if (!c.selected && i >= 0) list.splice(i, 1);
          selChanged = true;
        }
      }
      if (Object.keys(moves).length) {
        g = moveNodes(g, moves);
        edited = true;
      }
      if (edited) change(g, key);
      if (
        selChanged &&
        !(
          sameList(next.nodes, s.nodes) &&
          sameList(next.notes, s.notes) &&
          sameList(next.groups, s.groups)
        )
      ) {
        // Selecting an area reports nodes and then their edges, before
        // this renders again: the edges must not undo the nodes.
        selRef.current = next;
        onSelection(next);
      }
      if (measuredChanged) setTick((t) => t + 1);
    },
    [change, onSelection, readOnly, flow],
  );

  const onEdgesChange = useCallback(
    (changes: EdgeChange[]) => {
      const s = selRef.current;
      const edges = [...s.edges];
      for (const c of changes)
        if (c.type === "select") {
          const i = edges.indexOf(c.id);
          if (c.selected && i < 0) edges.push(c.id);
          if (!c.selected && i >= 0) edges.splice(i, 1);
        }
      if (!sameList(edges, s.edges)) {
        selRef.current = { ...s, edges };
        onSelection(selRef.current);
      }
    },
    [onSelection],
  );

  const onConnect = useCallback(
    (c: Connection) => {
      const r = connect(graphRef.current, c, specs);
      if (r.error) say(r.error);
      else if (r.graph) change(r.graph);
    },
    [specs, change],
  );

  const isValidConnection = useCallback(
    (c: Edge | Connection) =>
      !connectProblem(graphRef.current, c as Connection, specs),
    [specs],
  );

  const onConnectEnd = useCallback(
    (event: MouseEvent | TouchEvent, state: FinalConnectionState) => {
      if (
        readOnly ||
        state.isValid ||
        !state.fromNode ||
        state.fromHandle?.type !== "source"
      )
        return;
      const target = event.target as Element | null;
      if (!target?.classList.contains("react-flow__pane")) return;
      const pt = "changedTouches" in event ? event.changedTouches[0] : event;
      const at = flow.screenToFlowPosition({ x: pt.clientX, y: pt.clientY });
      setPalette({
        connect: {
          from: state.fromNode.id,
          handle: state.fromHandle.id ?? MAIN,
          at: [at.x, at.y - 32],
        },
      });
    },
    [flow, readOnly],
  );

  // place adds a node of a type: where a dragged connection ended, after
  // the one selected node (connected to it), or in the middle of the view.
  function place(
    spec: NodeSpec,
    at?: [number, number],
    parameters?: Record<string, unknown>,
  ) {
    let g = graphRef.current;
    let from: { id: string; handle: string } | null = null;
    let pos = at;
    const connectFrom = palette?.connect;
    if (!pos && connectFrom) {
      pos = connectFrom.at;
      from = { id: connectFrom.from, handle: connectFrom.handle };
    }
    if (!pos && selRef.current.nodes.length === 1) {
      const prev = g.nodes.find((n) => n.id === selRef.current.nodes[0]);
      if (prev) {
        const outs = ports(prev, specs[prev.type]).outputs;
        if (outs.length) {
          const taken = g.edges.filter((e) => e.source === prev.id).length;
          pos = [
            prev.position[0] + NODE_W + 80,
            prev.position[1] + taken * 100,
          ];
          from = { id: prev.id, handle: outs[0] };
        }
      }
    }
    if (!pos) {
      const r = wrapper.current?.getBoundingClientRect();
      const c = flow.screenToFlowPosition({
        x: (r?.left ?? 0) + (r?.width ?? 600) / 2,
        y: (r?.top ?? 0) + (r?.height ?? 400) / 2,
      });
      pos = [c.x - NODE_W / 2, c.y - 32];
    }
    const added = addNode(g, spec, pos, parameters);
    g = added.graph;
    if (from && !spec.trigger) {
      const r = connect(
        g,
        { source: from.id, sourceHandle: from.handle, target: added.id },
        specs,
      );
      if (r.graph) g = r.graph;
    }
    change(g);
    onSelection({ ...noSelection, nodes: [added.id] });
    setPalette(null);
    reveal(pos);
    wrapper.current?.focus();
  }

  // reveal pans to a new node when it lands outside the visible canvas.
  function reveal([x, y]: [number, number]) {
    const r = wrapper.current?.getBoundingClientRect();
    if (!r) return;
    const a = flow.screenToFlowPosition({ x: r.left + 24, y: r.top + 24 });
    const b = flow.screenToFlowPosition({ x: r.right - 24, y: r.bottom - 24 });
    if (x >= a.x && y >= a.y && x + NODE_W <= b.x && y + 64 <= b.y) return;
    flow.setCenter(x + NODE_W / 2, y + 32, {
      zoom: flow.getZoom(),
      duration: 200,
    });
  }

  function selectedNodes() {
    return selRef.current.nodes.length ? selRef.current.nodes : [];
  }

  function copy(cut = false) {
    const s = selRef.current;
    const ids = [...s.nodes];
    for (const x of graphRef.current.groups ?? [])
      if (s.groups.includes(x.id))
        ids.push(...x.modules.filter((m) => !ids.includes(m)));
    if (!ids.length && !s.notes.length) return;
    const clip = copyItems(graphRef.current, ids, s.notes);
    memoryClip = clip;
    navigator.clipboard
      ?.writeText(JSON.stringify(clip, null, 2))
      .catch(() => {});
    if (cut) remove();
    say(
      `${cut ? "Cut" : "Copied"} ${ids.length} ${ids.length === 1 ? "node" : "nodes"}.`,
    );
  }

  function paste(clip: Clip | null) {
    if (!clip || readOnly) return;
    const xs = [
        ...clip.nodes.map((n) => n.position?.[0] ?? 0),
        ...clip.notes.map((n) => n.x),
      ],
      ys = [
        ...clip.nodes.map((n) => n.position?.[1] ?? 0),
        ...clip.notes.map((n) => n.y),
      ];
    const left = Math.min(...xs),
      top = Math.min(...ys);
    const at = pointer.current;
    const offset: [number, number] = at
      ? [at[0] - left, at[1] - top]
      : [40, 40];
    const r = pasteClip(graphRef.current, clip, offset);
    change(r.graph);
    onSelection({ ...noSelection, nodes: r.nodes, notes: r.notes });
  }

  function remove() {
    const s = selRef.current;
    if (
      !s.nodes.length &&
      !s.edges.length &&
      !s.notes.length &&
      !s.groups.length
    )
      return;
    // Deleting a group deletes its frame, not its nodes; Ungroup does the same.
    change(removeItems(graphRef.current, s));
    onSelection(noSelection);
  }

  function duplicate() {
    const s = selRef.current;
    if (!s.nodes.length && !s.notes.length) return;
    paste(copyItems(graphRef.current, s.nodes, s.notes));
  }

  function toggleDisabled() {
    const ids = selectedNodes();
    if (!ids.length) return;
    const g = graphRef.current;
    const off = !ids.every(
      (id) => g.nodes.find((n) => n.id === id)?.settings.disabled,
    );
    let next = g;
    for (const id of ids)
      next = updateNode(next, id, (n) => {
        const settings = { ...n.settings };
        if (off) settings.disabled = true;
        else delete settings.disabled;
        return { ...n, settings };
      });
    change(next);
  }

  function group() {
    const ids = selectedNodes();
    if (!ids.length) return say("Select the nodes to group first.");
    const r = groupNodes(graphRef.current, ids);
    change(r.graph);
    onSelection({ ...noSelection, groups: [r.id] });
  }

  function ungroupSelected() {
    const s = selRef.current;
    const g = graphRef.current;
    const ids = new Set(s.groups);
    for (const x of g.groups ?? [])
      if (x.modules.some((m) => s.nodes.includes(m))) ids.add(x.id);
    if (!ids.size) return;
    change(ungroup(g, [...ids]));
  }

  function note() {
    const r = wrapper.current?.getBoundingClientRect();
    const c = flow.screenToFlowPosition({
      x: (r?.left ?? 0) + (r?.width ?? 600) / 2 - 120,
      y: (r?.top ?? 0) + (r?.height ?? 400) / 2 - 40,
    });
    const added = addNote(graphRef.current, [c.x, c.y]);
    change(added.graph);
    onSelection({ ...noSelection, notes: [added.id] });
  }

  async function tidyUp() {
    try {
      const moves = await tidy(graphRef.current, size);
      change(moveNodes(graphRef.current, moves));
      requestAnimationFrame(
        () => void flow.fitView({ padding: 0.15, duration: 250 }),
      );
    } catch (e) {
      say("Tidy Up did not finish: " + (e as Error).message);
    }
  }

  // Paste reads the clipboard through the paste event, which needs no
  // permission; when the event does not come, the last copy is used.
  const pasted = useRef(false);
  useEffect(() => {
    const onPaste = (e: ClipboardEvent) => {
      const el = document.activeElement;
      if (!wrapper.current?.contains(el) || isTyping(el)) return;
      pasted.current = true;
      const clip = parseClip(e.clipboardData?.getData("text/plain") ?? "");
      if (clip) {
        e.preventDefault();
        paste(clip);
      } else if (memoryClip) paste(memoryClip);
    };
    document.addEventListener("paste", onPaste);
    return () => document.removeEventListener("paste", onPaste);
  });

  function onKeyDown(e: ReactKeyboardEvent) {
    if (isTyping(e.target as Element)) return;
    const mod = isMac ? e.metaKey : e.ctrlKey;
    const k = e.key.toLowerCase();
    const run = (fn: () => void) => {
      e.preventDefault();
      e.stopPropagation();
      fn();
    };
    if (mod && k === "s") return run(() => onSave?.());
    if (mod && k === "a")
      return run(() =>
        onSelection({
          nodes: graphRef.current.nodes
            .filter((n) => !hidden.has(n.id))
            .map((n) => n.id),
          notes: (graphRef.current.notes ?? []).map((n) => n.id),
          edges: [],
          groups: [],
        }),
      );
    if (k === "1" && !mod)
      return run(() => void flow.fitView({ padding: 0.15, duration: 200 }));
    if (k === "0" && !mod)
      return run(() => void flow.zoomTo(1, { duration: 200 }));
    if ((k === "+" || k === "=") && !mod)
      return run(() => void flow.zoomIn({ duration: 150 }));
    if (k === "-" && !mod)
      return run(() => void flow.zoomOut({ duration: 150 }));
    if (e.key === "?") return run(() => setHelp(true));
    if (k === "f" && !mod && !e.altKey && onFullScreen)
      return run(onFullScreen);
    const one =
      selection.nodes.length === 1 &&
      !selection.notes.length &&
      !selection.groups.length
        ? selection.nodes[0]
        : "";
    if (e.key === "Enter" && one && !mod) {
      if (e.shiftKey && onRunNode) return run(() => onRunNode(one));
      if (!e.shiftKey && onOpenNode) return run(() => onOpenNode(one));
    }
    if (e.key === "Escape")
      return run(() => (palette ? setPalette(null) : onSelection(noSelection)));
    if (readOnly) return;
    if (mod && k === "z" && !e.shiftKey) return run(() => onUndo?.());
    if ((mod && k === "z" && e.shiftKey) || (mod && k === "y"))
      return run(() => onRedo?.());
    if (mod && k === "c") return run(() => copy());
    if (mod && k === "x") return run(() => copy(true));
    if (mod && k === "d") return run(duplicate);
    if (mod && k === "g") return run(e.shiftKey ? ungroupSelected : group);
    if (mod && k === "v") {
      // Let the browser fire the paste event; fall back to the last copy.
      pasted.current = false;
      setTimeout(() => {
        if (!pasted.current) paste(memoryClip);
      }, 60);
      return;
    }
    if (e.key === "Delete" || e.key === "Backspace") return run(remove);
    if (e.key === "F2" && one) return run(() => setRenaming(one));
    if (k === "p" && one && onPin && !mod && !e.altKey)
      return run(() => onPin(one));
    if (e.shiftKey && e.altKey && k === "t") return run(() => void tidyUp());
    if (mod || e.altKey) return;
    if (k === "d") return run(toggleDisabled);
    if (k === "n" || e.key === "/")
      return run(() => {
        setPalette((p) => p ?? {});
        requestAnimationFrame(() => search.current?.focus());
      });
  }

  const actions = useMemo<Actions>(
    () => ({
      readOnly,
      note: (id, c, key) => change(updateNote(graphRef.current, id, c), key),
      group: (id, c, key) => change(updateGroup(graphRef.current, id, c), key),
      removeEdge: (id) => {
        change(removeItems(graphRef.current, { edges: [id] }));
        onSelection({
          ...selRef.current,
          edges: selRef.current.edges.filter((x) => x !== id),
        });
      },
      renaming,
      rename: (id, name) => {
        setRenaming("");
        const t = name?.trim();
        const g = graphRef.current;
        if (
          t &&
          !renameProblem(g, id, t) &&
          g.nodes.some((n) => n.id === id && n.name !== t)
        )
          change(
            updateNode(g, id, (n) => ({ ...n, name: t })),
            "name:" + id,
          );
        requestAnimationFrame(() => wrapper.current?.focus());
      },
      nameProblem: (id, name) => renameProblem(graphRef.current, id, name),
    }),
    [readOnly, change, onSelection, renaming],
  );

  // Requests from outside the canvas (the command bar).
  useEffect(() => {
    if (!request) return;
    if (request.kind === "tidy" && !readOnly) void tidyUp();
    else if (request.kind === "help") setHelp(true);
    else if (request.kind === "rename" && request.id && !readOnly)
      setRenaming(request.id);
    else if (request.kind === "add" && request.spec && !readOnly)
      place(request.spec);
    else if (request.kind === "focus" && request.id) {
      void flow.fitView({
        nodes: [{ id: request.id }],
        padding: 0.6,
        maxZoom: 1.2,
        duration: 250,
      });
    }
  }, [request?.at]);

  const connectFrom =
    palette?.connect && graph.nodes.find((n) => n.id === palette.connect!.from);
  const one =
    selection.nodes.length + selection.notes.length + selection.groups.length;

  return (
    <BuilderActions.Provider value={actions}>
      <div
        className={
          "bn-builder" +
          (readOnly ? " read-only" : "") +
          (palette ? " palette-open" : "")
        }
      >
        {!readOnly && (
          <aside className="bn-palette" aria-label="Add a node">
            <NodePalette
              ref={search}
              specs={specList}
              onPick={(s, params) => place(s, undefined, params)}
              onClose={() => {
                setPalette(null);
                wrapper.current?.focus();
              }}
              heading={
                connectFrom ? `Connect from ${connectFrom.name}` : undefined
              }
            />
            <button
              type="button"
              className="bn-palette-close"
              onClick={() => setPalette(null)}
            >
              Close
            </button>
          </aside>
        )}
        <div
          className="bn-canvas"
          ref={wrapper}
          tabIndex={0}
          role="application"
          aria-label="Flow canvas. Press ? for keyboard shortcuts."
          aria-roledescription="Flow canvas"
          onKeyDown={onKeyDown}
          onMouseMove={
            onPointer
              ? (e) => {
                  const p = flow.screenToFlowPosition({
                    x: e.clientX,
                    y: e.clientY,
                  });
                  onPointer([Math.round(p.x), Math.round(p.y)]);
                }
              : undefined
          }
          onMouseLeave={onPointer ? () => onPointer(null) : undefined}
          onDragOver={(e) => {
            if (readOnly || !e.dataTransfer.types.includes(DRAG_TYPE)) return;
            e.preventDefault();
            e.dataTransfer.dropEffect = "copy";
          }}
          onDrop={(e) => {
            const type = e.dataTransfer.getData(DRAG_TYPE);
            const spec = specs[type];
            if (readOnly || !spec) return;
            e.preventDefault();
            const p = flow.screenToFlowPosition({ x: e.clientX, y: e.clientY });
            const op = e.dataTransfer.getData(DRAG_OPERATION);
            place(
              spec,
              [p.x - NODE_W / 2, p.y - 32],
              op ? { operation: op } : undefined,
            );
          }}
        >
          <ReactFlow
            nodes={rfNodes}
            edges={rfEdges}
            nodeTypes={nodeTypes}
            edgeTypes={edgeTypes}
            onNodesChange={onNodesChange}
            onEdgesChange={onEdgesChange}
            onConnect={readOnly ? undefined : onConnect}
            onConnectEnd={onConnectEnd}
            isValidConnection={isValidConnection}
            onNodeDoubleClick={(_, n) => {
              if (n.type === "wmi") onOpenNode?.(n.id);
            }}
            onNodeDragStart={() => {
              dragKey.current = "~drag" + ++drags.current;
            }}
            onNodeDragStop={() => {
              dragKey.current = "";
            }}
            onPaneClick={() => {
              setPalette(null);
              wrapper.current?.focus();
            }}
            onPaneMouseMove={(e) => {
              const p = flow.screenToFlowPosition({
                x: e.clientX,
                y: e.clientY,
              });
              pointer.current = [p.x, p.y];
            }}
            onPaneMouseLeave={() => {
              pointer.current = null;
            }}
            nodesDraggable={!readOnly}
            nodesConnectable={!readOnly}
            deleteKeyCode={null}
            selectionKeyCode={AREA_KEYS}
            onSelectionEnd={areaSelected}
            multiSelectionKeyCode={isMac ? "Meta" : "Control"}
            fitView
            fitViewOptions={{ padding: 0.15, maxZoom: 1 }}
            minZoom={0.15}
            maxZoom={2}
            snapToGrid
            snapGrid={[10, 10]}
            proOptions={{ hideAttribution: true }}
            defaultEdgeOptions={{ type: "wmi" }}
            connectionRadius={28}
            aria-label="Flow canvas"
          >
            <Background variant={BackgroundVariant.Dots} gap={20} size={1.4} />
            {!!peers?.length && (
              <ViewportPortal>
                {peers
                  .filter((p) => p.cursor)
                  .map((p) => (
                    <div
                      key={p.client}
                      className="bn-cursor"
                      aria-hidden="true"
                      style={
                        {
                          transform: `translate(${p.cursor![0]}px, ${p.cursor![1]}px) scale(${1 / zoom})`,
                          "--peer": p.color,
                        } as CSSProperties
                      }
                    >
                      <svg width="16" height="18" viewBox="0 0 16 18">
                        <path d="M1 1 L1 15 L5 11 L8 17 L10 16 L7 10 L13 10 Z" />
                      </svg>
                      <span>{p.name}</span>
                    </div>
                  ))}
              </ViewportPortal>
            )}
            <MiniMap
              className="bn-minimap"
              pannable
              zoomable
              ariaLabel="Overview of the Flow"
            />
          </ReactFlow>
          {!readOnly && (
            <button
              type="button"
              className="bn-add primary"
              onClick={() => {
                setPalette((p) => (p ? null : {}));
                requestAnimationFrame(() => search.current?.focus());
              }}
            >
              <Plus size={16} />
              <span>Add Node</span>
            </button>
          )}
          {hint && !readOnly && graph.nodes.length > 1 && (
            <p className="bn-hint">
              <kbd>{isMac ? "⌘" : "Ctrl"}</kbd> and drag to select several nodes
            </p>
          )}
          <div className="bn-controls" role="toolbar" aria-label="Canvas">
            <button
              type="button"
              aria-label="Zoom out"
              onClick={() => void flow.zoomOut({ duration: 150 })}
            >
              <Minus size={15} />
            </button>
            <button
              type="button"
              aria-label="Zoom to 100%"
              onClick={() => void flow.zoomTo(1, { duration: 150 })}
            >
              {Math.round(zoom * 100)}%
            </button>
            <button
              type="button"
              aria-label="Zoom in"
              onClick={() => void flow.zoomIn({ duration: 150 })}
            >
              <Plus size={15} />
            </button>
            <button
              type="button"
              onClick={() =>
                void flow.fitView({ padding: 0.15, duration: 200 })
              }
            >
              <Maximize size={14} /> Fit
            </button>
            {onFullScreen && !fullScreen && (
              <button
                type="button"
                title="Fill the screen (F)"
                onClick={onFullScreen}
              >
                <Maximize2 size={14} /> Full Screen
              </button>
            )}
            {!readOnly && (
              <>
                <button type="button" onClick={() => void tidyUp()}>
                  <Network size={14} /> Tidy Up
                </button>
                <button type="button" onClick={note}>
                  <StickyNote size={14} /> Note
                </button>
                <button
                  type="button"
                  onClick={group}
                  disabled={!selection.nodes.length}
                >
                  <Group size={14} /> Group
                </button>
              </>
            )}
            <button
              type="button"
              aria-label="Keyboard shortcuts"
              onClick={() => setHelp(true)}
            >
              <Keyboard size={15} />
            </button>
          </div>
          {toast && (
            <p className="bn-toast" role="status">
              {toast}
            </p>
          )}
          <p className="sr-only" aria-live="polite">
            {one ? `${one} selected` : ""}
          </p>
        </div>
      </div>
      {help && <Shortcuts onClose={() => setHelp(false)} />}
    </BuilderActions.Provider>
  );
}

// Held while dragging, these select an area. One array for every render: a
// new one would make the canvas forget the key that is held down.
const AREA_KEYS = ["Shift", isMac ? "Meta" : "Control"];
const HINT_KEY = "wmi.flows.selected-area";
function seen(key: string) {
  try {
    return localStorage.getItem(key) === "1";
  } catch {
    return false;
  }
}
function markSeen(key: string) {
  try {
    localStorage.setItem(key, "1");
  } catch {
    // The hint shows again next time.
  }
}

function isTyping(el: Element | null) {
  if (!el) return false;
  const tag = el.tagName;
  return (
    tag === "INPUT" ||
    tag === "TEXTAREA" ||
    tag === "SELECT" ||
    (el as HTMLElement).isContentEditable
  );
}

const shortcutRows: [string, string][] = [
  ["/ or N", "Search nodes"],
  ["Ctrl Z · Ctrl Shift Z or Ctrl Y", "Undo · Redo"],
  ["Ctrl C · Ctrl X · Ctrl V · Ctrl D", "Copy · Cut · Paste · Duplicate"],
  ["Delete or Backspace", "Delete the selection"],
  ["Ctrl A", "Select all"],
  ["Ctrl G · Ctrl Shift G", "Group · Ungroup"],
  ["D", "Disable or enable the selected nodes"],
  ["F2", "Rename the selected node"],
  ["P", "Pin or unpin the selected node's output"],
  ["Ctrl K", "Builder commands: actions, go to a node, add a node"],
  ["Shift Alt T", "Tidy Up"],
  ["1 · 0 · + and −", "Fit · 100% · Zoom"],
  ["Arrow keys", "Move the selection (Shift for bigger steps)"],
  ["Ctrl-drag or Shift-drag", "Select an area"],
  ["Ctrl-click", "Add a node to the selection, or take it out"],
  ["F", "Full screen"],
  ["Ctrl S", "Save"],
  ["Enter", "Open the selected node's details"],
  ["Shift Enter", "Run the selected node"],
  ["?", "Show these shortcuts"],
];

function Shortcuts({ onClose }: { onClose: () => void }) {
  return (
    <Modal title="Keyboard Shortcuts" onClose={onClose}>
      <table className="bn-shortcuts">
        <tbody>
          {shortcutRows.map(([keys, does]) => (
            <tr key={keys}>
              <td>
                {keys
                  .split(" ")
                  .map((k, i) =>
                    /^(·|or|and)$/.test(k) ? (
                      <span key={i}> {k} </span>
                    ) : (
                      <kbd key={i}>{isMac ? k.replace("Ctrl", "⌘") : k}</kbd>
                    ),
                  )}
              </td>
              <td>{does}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <HelpTip doc="flows.builder" className="muted small">
        Shortcuts work while the canvas has focus, never while you type in a
        field.
      </HelpTip>
    </Modal>
  );
}
