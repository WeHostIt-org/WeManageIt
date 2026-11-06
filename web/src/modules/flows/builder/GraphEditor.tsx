import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Copy, Plus, Redo2, Sparkles, Trash2, Undo2 } from "lucide-react";
import { Modal } from "../../../components/ui";
import { BuildPanel, previewOf, type Proposal } from "./AIBuild";
import Builder, { noSelection, type RunState, type Selection } from "./Builder";
import {
  addNode,
  connect,
  emptyHistory,
  moveNodes,
  outline,
  parseGraph,
  ports,
  pruneEdges,
  record,
  redo,
  removeItems,
  undo,
  updateNode,
  type Graph,
  type History,
  type NodeSpec,
} from "./graph";
import { NodeIcon } from "./icons";
import NodePalette from "./NodePalette";
import NodeDetails, { type DetailsTab, type ShownRun } from "./NodeDetails";
import { tidy } from "./tidy";

type Named = { id: string; name: string };
export type View = "builder" | "outline" | "json";

// DrawerContext lets the Executions drawer follow and set the selected
// node, open its details, and change the graph through the undo history.
export type DrawerContext = {
  selected?: string;
  select: (id: string) => void;
  open: (id: string) => void;
  change: (g: Graph, key?: string) => void;
  graph: Graph;
};

export const narrow = () =>
  typeof window !== "undefined" &&
  window.matchMedia?.("(max-width: 760px)").matches;

// GraphEditor edits a graph Flow in three views of one document: the
// Builder canvas, the Outline list and the JSON. It keeps the undo
// history and the selection, which all three share.
export default function GraphEditor({
  graph,
  onGraph,
  specList,
  actions,
  flows,
  runs,
  run,
  workspaceId,
  flowId,
  flowName,
  onSave,
  onBuilt,
  onRunNode,
  onOpenRun,
  drawer,
  readOnly = false,
}: {
  graph: Graph;
  onGraph: (g: Graph) => void;
  specList: NodeSpec[];
  actions: Named[];
  flows: Named[];
  runs?: Record<string, RunState>;
  // run is the run the canvas shows, whose items node details show.
  run?: ShownRun;
  workspaceId: string;
  flowId?: string;
  flowName?: string;
  onSave: () => void;
  // onBuilt hears the summary of each Build With AI proposal accepted,
  // for the version note.
  onBuilt?: (summary: string) => void;
  // onRunNode runs one node (mode node) or the Flow up to it (mode to).
  onRunNode?: (id: string, mode: "node" | "to") => void;
  onOpenRun?: () => void;
  // drawer renders the Executions drawer under the canvas.
  drawer?: (ctx: DrawerContext) => ReactNode;
  // readOnly shows the Flow without editing controls: the caller may read
  // or run it but not change it.
  readOnly?: boolean;
}) {
  const [view, setView] = useState<View>(() =>
    narrow() ? "outline" : "builder",
  );
  const [selection, setSelection] = useState<Selection>(noSelection);
  const [history, setHistory] = useState<History>(emptyHistory);
  // The details tab you last chose, kept from node to node.
  const [detailsTab, setDetailsTab] = useState<DetailsTab | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [building, setBuilding] = useState(false);
  const [proposal, setProposal] = useState<Proposal | null>(null);
  const specs = useMemo(
    () => Object.fromEntries(specList.map((s) => [s.type, s])),
    [specList],
  );
  const graphRef = useRef(graph);
  graphRef.current = graph;
  const historyRef = useRef(history);
  historyRef.current = history;

  // A selection the graph no longer has (after undo, say) is dropped.
  useEffect(() => {
    const ids = new Set(graph.nodes.map((n) => n.id));
    const keep = selection.nodes.filter((id) => ids.has(id));
    if (keep.length !== selection.nodes.length)
      setSelection((s) => ({ ...s, nodes: keep }));
  }, [graph]);

  function change(next: Graph, key = "") {
    if (readOnly || next === graphRef.current) return;
    setHistory((h) => record(h, graphRef.current, key));
    onGraph(pruneEdges(next, specs));
  }
  function step(fn: typeof undo) {
    const r = fn(historyRef.current, graphRef.current);
    if (!r) return;
    setHistory(r.history);
    onGraph(r.graph);
  }

  const current =
    selection.nodes.length === 1
      ? graph.nodes.find((n) => n.id === selection.nodes[0])
      : undefined;
  useEffect(() => {
    if (!current) setExpanded(false);
  }, [current?.id]);
  const preview = useMemo(
    () => (proposal ? previewOf(graph, proposal) : null),
    [graph, proposal],
  );
  // Accepting is one change to undo. A new Flow is tidied; a changed one
  // keeps its drawing, with new nodes placed after what feeds them.
  async function accept(p: Proposal, created: boolean) {
    let g = p.graph;
    if (created || !graphRef.current.nodes.length) {
      try {
        g = moveNodes(g, await tidy(g, () => ({ width: 240, height: 80 })));
      } catch {
        // The placement the server gave stands.
      }
    }
    change(g, "ai-build");
    setProposal(null);
    onBuilt?.(p.summary);
  }
  function closeBuild() {
    setBuilding(false);
    setProposal(null);
  }

  const open = (id: string) => {
    setSelection({ ...noSelection, nodes: [id] });
    setExpanded(true);
  };

  return (
    <div className="bn-editor">
      <div className="bn-bar" role="toolbar" aria-label="Flow views">
        <div className="seg" role="tablist" aria-label="View">
          {(
            [
              ["builder", "Builder"],
              ["outline", "Outline"],
              ["json", "JSON"],
            ] as [View, string][]
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={view === id}
              className={view === id ? "active" : ""}
              onClick={() => setView(id)}
            >
              {label}
            </button>
          ))}
        </div>
        {!readOnly && (
          <>
            <button
              type="button"
              className="icon-button"
              aria-label="Undo"
              title="Undo (Ctrl Z)"
              disabled={!history.past.length}
              onClick={() => step(undo)}
            >
              <Undo2 size={17} />
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="Redo"
              title="Redo (Ctrl Shift Z)"
              disabled={!history.future.length}
              onClick={() => step(redo)}
            >
              <Redo2 size={17} />
            </button>
            <button
              type="button"
              className={"bn-ai-button" + (building ? " active" : "")}
              aria-pressed={building}
              onClick={() => {
                if (building) return closeBuild();
                setBuilding(true);
                setSelection(noSelection);
              }}
            >
              <Sparkles size={15} /> Build With AI
            </button>
          </>
        )}
        <span className="muted small bn-count">
          {graph.nodes.length} {graph.nodes.length === 1 ? "node" : "nodes"}
          {selection.nodes.length > 1
            ? ` · ${selection.nodes.length} selected`
            : ""}
        </span>
      </div>
      <Stage
        drawer={drawer?.({
          selected: current?.id,
          select: (id) => setSelection({ ...noSelection, nodes: [id] }),
          open,
          change: (g, key) => change(g, key),
          graph,
        })}
      >
        <div className={"bn-body" + (current || building ? " with-panel" : "")}>
          {view === "builder" && (
            <Builder
              graph={preview?.graph ?? graph}
              marks={preview?.marks}
              specs={specs}
              specList={specList}
              onChange={change}
              selection={selection}
              onSelection={(s) => {
                setSelection(s);
                if (s.nodes.length && !proposal) setBuilding(false);
              }}
              runs={runs}
              onUndo={() => step(undo)}
              onRedo={() => step(redo)}
              onSave={onSave}
              onOpenNode={open}
              onRunNode={onRunNode ? (id) => onRunNode(id, "node") : undefined}
              readOnly={readOnly || !!proposal}
            />
          )}
          {view === "outline" && (
            <Outline
              graph={graph}
              specs={specs}
              specList={specList}
              selected={selection.nodes}
              runs={runs}
              onSelect={(id) =>
                setSelection({ ...noSelection, nodes: id ? [id] : [] })
              }
              readOnly={readOnly}
              onChange={change}
            />
          )}
          {view === "json" && (
            <JsonView
              graph={graph}
              onChange={(g) => change(g)}
              readOnly={readOnly}
            />
          )}
          {building && !readOnly && (
            <BuildPanel
              graph={graph}
              specs={specs}
              workspaceId={workspaceId}
              flowId={flowId}
              flowName={flowName}
              proposal={proposal}
              onProposal={(p) => {
                setProposal(p);
                if (p) setView("builder");
              }}
              onAccept={(p, created) => void accept(p, created)}
              onClose={closeBuild}
            />
          )}
          {current && !building && view !== "json" && (
            <NodeDetails
              graph={graph}
              node={current}
              spec={specs[current.type]}
              specs={specs}
              actions={actions}
              flows={flows}
              workspaceId={workspaceId}
              flowId={flowId}
              run={run}
              tab={detailsTab}
              onTab={setDetailsTab}
              expanded={expanded}
              onExpand={setExpanded}
              onChange={(n, key) =>
                change(
                  updateNode(graphRef.current, n.id, () => n),
                  key,
                )
              }
              onGraph={(g, key) => change(g, key)}
              onDelete={() => {
                change(removeItems(graphRef.current, { nodes: [current.id] }));
                setSelection(noSelection);
              }}
              onClose={() => setSelection(noSelection)}
              flowName={flowName}
              onRun={
                onRunNode ? (mode) => onRunNode(current.id, mode) : undefined
              }
              onOpenRun={onOpenRun}
              readOnly={readOnly}
            />
          )}
        </div>
      </Stage>
    </div>
  );
}

// Stage holds the editor's body and, when there is one, the drawer under
// it, sharing the editor's height.
function Stage({
  drawer,
  children,
}: {
  drawer?: ReactNode;
  children: ReactNode;
}) {
  if (!drawer) return <>{children}</>;
  return (
    <div className="bn-stage">
      {children}
      {drawer}
    </div>
  );
}

// Outline lists the graph's nodes in run order, branches indented under
// the output they hang from. It suits phones and reviews; wiring other
// than "after this node" is done in the Builder.
function Outline({
  graph,
  specs,
  specList,
  selected,
  runs,
  onSelect,
  onChange,
  readOnly = false,
}: {
  graph: Graph;
  specs: Record<string, NodeSpec>;
  specList: NodeSpec[];
  selected: string[];
  runs?: Record<string, RunState>;
  onSelect: (id: string) => void;
  onChange: (g: Graph) => void;
  readOnly?: boolean;
}) {
  const [adding, setAdding] = useState(false);
  const rows = useMemo(() => outline(graph, specs), [graph, specs]);
  const after =
    selected.length === 1
      ? graph.nodes.find((n) => n.id === selected[0])
      : undefined;
  function add(spec: NodeSpec, parameters?: Record<string, unknown>) {
    // A new node goes after the selected one, or after the last node.
    const prev = after ?? rows[rows.length - 1]?.node;
    let g = graph;
    const at: [number, number] = prev
      ? [prev.position[0] + 300, prev.position[1]]
      : [0, 0];
    const r = addNode(g, spec, at, parameters);
    g = r.graph;
    if (prev && !spec.trigger && ports(prev, specs[prev.type]).outputs.length) {
      const c = connect(g, { source: prev.id, target: r.id }, specs);
      if (c.graph) g = c.graph;
    }
    onChange(g);
    onSelect(r.id);
    setAdding(false);
  }
  return (
    <section className="bn-outline" aria-label="Outline">
      <ol>
        {rows.map((r) => {
          const spec = specs[r.node.type];
          const run = runs?.[r.node.id];
          return (
            <li key={r.node.id} style={{ marginLeft: r.depth * 24 }}>
              {r.branch && <span className="bn-branch">{r.branch}</span>}
              <button
                type="button"
                className={
                  "bn-outline-row" +
                  (selected.includes(r.node.id) ? " selected" : "") +
                  (r.node.settings.disabled ? " disabled" : "")
                }
                aria-pressed={selected.includes(r.node.id)}
                onClick={() =>
                  onSelect(selected.includes(r.node.id) ? "" : r.node.id)
                }
              >
                <NodeIcon
                  type={r.node.type}
                  group={spec?.group}
                  icon={spec?.icon}
                />
                <span>
                  <strong>{r.node.name}</strong>
                  <small>
                    {spec?.title ?? r.node.type}
                    {r.node.settings.disabled ? " · disabled" : ""}
                  </small>
                </span>
                {run && (
                  <span className={"bn-run " + run.state}>{run.state}</span>
                )}
              </button>
            </li>
          );
        })}
      </ol>
      {rows.length === 0 && (
        <p className="muted">This Flow has no nodes yet.</p>
      )}
      <div
        className="form-actions start"
        style={readOnly ? { display: "none" } : undefined}
      >
        <button type="button" onClick={() => setAdding(true)}>
          <Plus size={16} /> Add Node
        </button>
        {selected.length > 0 && (
          <button
            type="button"
            className="danger"
            onClick={() => {
              onChange(removeItems(graph, { nodes: selected }));
              onSelect("");
            }}
          >
            <Trash2 size={16} /> Delete
          </button>
        )}
      </div>
      {adding && (
        <Modal
          title={after ? `Add a Node After ${after.name}` : "Add a Node"}
          onClose={() => setAdding(false)}
          medium
        >
          <div className="bn-palette-dialog">
            <NodePalette
              specs={specList}
              onPick={add}
              onClose={() => setAdding(false)}
            />
          </div>
        </Modal>
      )}
    </section>
  );
}

// JsonView shows the graph document. Edits apply when they are a valid
// graph; a bad document shows its problem and leaves the Flow as it was.
function JsonView({
  graph,
  onChange,
  readOnly = false,
}: {
  graph: Graph;
  onChange: (g: Graph) => void;
  readOnly?: boolean;
}) {
  const pretty = useMemo(() => JSON.stringify(graph, null, 2), [graph]);
  const [text, setText] = useState(pretty);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState(false);
  const edited = text !== pretty;
  // The document follows the Flow while nobody is editing it here.
  const last = useRef(pretty);
  useEffect(() => {
    if (text === last.current) setText(pretty);
    last.current = pretty;
  }, [pretty]);
  return (
    <section className="bn-json" aria-label="JSON">
      <textarea
        className="mono"
        spellCheck={false}
        aria-label="Graph document"
        value={text}
        readOnly={readOnly}
        onChange={(e) => {
          setText(e.target.value);
          setError("");
        }}
      />
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions start">
        {!readOnly && (
          <>
            <button
              type="button"
              className="primary"
              disabled={!edited}
              onClick={() => {
                const r = parseGraph(text);
                if ("error" in r) return setError(r.error);
                onChange(r.graph);
                setText(JSON.stringify(r.graph, null, 2));
              }}
            >
              Apply
            </button>
            <button
              type="button"
              disabled={!edited}
              onClick={() => (setText(pretty), setError(""))}
            >
              Discard Edits
            </button>
          </>
        )}
        <button
          type="button"
          onClick={() =>
            void navigator.clipboard
              ?.writeText(text)
              .then(() => setCopied(true))
              .catch(() =>
                setError(
                  "The browser did not allow copying; select the text and copy it instead.",
                ),
              )
          }
        >
          <Copy size={15} /> {copied ? "Copied" : "Copy"}
        </button>
        <span className="muted small">
          Apply checks the document; saving the Flow checks it fully.
        </span>
      </div>
    </section>
  );
}
