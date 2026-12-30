import {
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { InTenant } from "../../../lib/in-tenant";
import {
  Copy,
  Keyboard,
  LayoutGrid,
  LocateFixed,
  MessagesSquare,
  PenLine,
  Pin,
  Plus,
  Redo2,
  RotateCw,
  Save,
  Sparkles,
  Trash2,
  Undo2,
  Maximize2,
  Minimize2,
} from "lucide-react";
import { message } from "../../../lib/api";
import { searchEverything } from "../../../lib/searchEverything";
import { CommandBar, type Command } from "./CommandBar";
import { Modal } from "../../../components/ui";
import { BuildPanel, previewOf, type Proposal } from "./AIBuild";
import Builder, {
  noSelection,
  type CanvasRequest,
  type RunState,
  type Selection,
} from "./Builder";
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
import { changeMarks, type ChangedNodes } from "./changed";
import { onTestEvent, useListens, type Listen } from "./listen";
import { CHAT_TYPE, TestChatPanel } from "./TestChat";
import NodePalette from "./NodePalette";
import NodeDetails, {
  runOutput,
  FieldPeers,
  type DetailsTab,
  type ShownRun,
} from "./NodeDetails";
import { tidy } from "./tidy";
import type { CollabStatus } from "../../../lib/collab";
import type { FlowRoom, PeerView } from "./coedit";
import { HelpTip } from "../../../components/HelpTip";
import { workPane } from "../../../lib/workpane";
import { useFullScreen } from "../../../lib/fullscreen";

// Collab is the co-editing room of the open Flow and who is in it.
export type Collab = {
  room: FlowRoom;
  peers: PeerView[];
  status: CollabStatus;
};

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
  collab,
  changes,
  runNumber,
  onRunChanged,
  dirty = false,
  onSaveFirst,
  onChatRun,
  flowCommands = [],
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
  // onBuilt hears the summary of each Build with AI proposal accepted,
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
  collab?: Collab;
  // changes are the nodes changed since the shown run (runNumber), and the
  // stale ones after them; onRunChanged runs only those again.
  changes?: ChangedNodes | null;
  runNumber?: number;
  onRunChanged?: () => void;
  // dirty: unsaved changes; onSaveFirst saves them and gives the Flow's ID
  // (listening for a test event needs the saved route).
  dirty?: boolean;
  onSaveFirst?: () => Promise<string | undefined>;
  // onChatRun hears each run Test Chat starts.
  onChatRun?: (jobId: string) => void;
  // flowCommands are the Flow's own commands for the command bar (Ctrl K):
  // test, duplicate, import, export, save with a note.
  flowCommands?: Command[];
}) {
  const inTenant = useContext(InTenant);
  const [fullScreen, toggleFullScreen] = useFullScreen();
  // Test Chat talks to the Flow's Chat node (TestChat.tsx).
  const [chatting, setChatting] = useState(false);
  const chatNode = graph.nodes.find((n) => n.type === CHAT_TYPE);
  const changeMap = useMemo(() => changeMarks(changes ?? null), [changes]);
  // Listening Webhook and Form nodes show it on the canvas; the event that
  // arrives is pinned on its node, as an edit to undo or save.
  const listens = useListens(flowId);
  const listenTags = useMemo(() => {
    const out: Record<string, number> = {};
    for (const l of Object.values(listens))
      if (l.state === "listening") out[l.nodeId] = l.expiresAt;
    return out;
  }, [listens]);
  const pinEvent = useRef<(l: Listen) => void>(() => {});
  pinEvent.current = (l) => {
    if (l.flowId !== flowId || !l.item) return;
    const g = graphRef.current;
    if (!g.nodes.some((n) => n.id === l.nodeId)) return;
    change(
      {
        ...g,
        pinData: { ...(g.pinData ?? {}), [l.nodeId]: [{ json: l.item }] },
      },
      "pin:" + l.nodeId,
    );
    setSelection({ ...noSelection, nodes: [l.nodeId] });
    setDetailsTab("output");
  };
  useEffect(() => onTestEvent((l) => pinEvent.current(l)), []);
  // The command bar (Ctrl K), and what it asks of the canvas.
  const [commanding, setCommanding] = useState(false);
  const [request, setRequest] = useState<CanvasRequest>();
  const ask = (r: Omit<CanvasRequest, "at">) => {
    setView("builder");
    setRequest({ ...r, at: Date.now() });
  };
  const [notice, setNotice] = useState("");
  useEffect(() => {
    if (!notice) return;
    const t = setTimeout(() => setNotice(""), 4000);
    return () => clearTimeout(t);
  }, [notice]);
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

  const room = collab?.room;
  const live = !!room?.live;
  function change(next: Graph, key = "") {
    if (readOnly || next === graphRef.current) return;
    const pruned = pruneEdges(next, specs);
    // In a room, the edit merges with everyone else's and undo is the
    // room's, limited to this browser's own changes.
    if (room?.live)
      return onGraph(room.editGraph(graphRef.current, pruned, key));
    setHistory((h) => record(h, graphRef.current, key));
    onGraph(pruned);
  }
  function step(fn: typeof undo) {
    if (room?.live) return room.step(fn === redo);
    const r = fn(historyRef.current, graphRef.current);
    if (!r) return;
    setHistory(r.history);
    onGraph(r.graph);
  }

  // Presence: what this browser has selected, where its pointer is (hidden
  // after 10 seconds without moving) and which field it is typing in.
  useEffect(() => {
    room?.setPresence({ selected: selection.nodes });
  }, [room, selection.nodes]);
  const pointerAt = useRef(0);
  const idle = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(idle.current), []);
  const onPointer = room
    ? (at: [number, number] | null) => {
        clearTimeout(idle.current);
        if (at)
          idle.current = setTimeout(
            () => room.setPresence({ cursor: null }),
            10_000,
          );
        const now = Date.now();
        if (at && now - pointerAt.current < 50) return;
        pointerAt.current = now;
        room.setPresence({ cursor: at });
      }
    : undefined;
  const fieldPeers = useMemo(() => {
    const out: Record<string, { name: string; color: string }[]> = {};
    for (const p of collab?.peers ?? [])
      if (p.field) (out[p.field] ??= []).push(p);
    return out;
  }, [collab?.peers]);
  const canUndo = live ? room!.canStep(false) : history.past.length > 0;
  const canRedo = live ? room!.canStep(true) : history.future.length > 0;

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

  // pin (P) pins the node's output from the shown run, or unpins it.
  async function pin(id: string) {
    const g = graphRef.current;
    const node = g.nodes.find((n) => n.id === id);
    if (!node || readOnly) return;
    if (g.pinData?.[id]) {
      const pinData = { ...g.pinData };
      delete pinData[id];
      change(
        { ...g, pinData: Object.keys(pinData).length ? pinData : undefined },
        "pin:" + id,
      );
      return setNotice(`Unpinned ${node.name}.`);
    }
    const job = run ? run.currentJob || run.jobId : "";
    const ran = runs?.[id]?.state === "succeeded";
    if (!job || !ran)
      return setNotice(
        `${node.name} has no output in the shown run to pin; run it first.`,
      );
    try {
      const out = ports(node, specs[node.type]).outputs[0] ?? "main";
      const items = await runOutput(job, id, out);
      const now = graphRef.current;
      change(
        { ...now, pinData: { ...(now.pinData ?? {}), [id]: items } },
        "pin:" + id,
      );
      setNotice(
        `Pinned ${items.length} ${items.length === 1 ? "item" : "items"} on ${node.name}.`,
      );
    } catch (e) {
      setNotice(message(e));
    }
  }

  function commands(): Command[] {
    const edit = !readOnly && !proposal;
    const out: Command[] = [];
    const add = (c: Omit<Command, "group"> | false) => {
      if (c) out.push({ group: "Actions", ...c });
    };
    add(
      edit && {
        id: "save",
        label: "Save",
        shortcut: "Ctrl S",
        icon: <Save size={15} />,
        run: onSave,
      },
    );
    out.push(...flowCommands);
    add(
      !!onRunChanged && {
        id: "run-changed",
        label: "Run Changed",
        hint: "Changed nodes and the ones after them",
        keywords: "partial rerun",
        icon: <RotateCw size={15} />,
        run: onRunChanged,
      },
    );
    add(
      edit && {
        id: "tidy",
        label: "Tidy Up",
        keywords: "layout arrange",
        shortcut: "Shift Alt T",
        icon: <LayoutGrid size={15} />,
        run: () => ask({ kind: "tidy" }),
      },
    );
    add(
      edit &&
        canUndo && {
          id: "undo",
          label: "Undo",
          shortcut: "Ctrl Z",
          icon: <Undo2 size={15} />,
          run: () => step(undo),
        },
    );
    add(
      edit &&
        canRedo && {
          id: "redo",
          label: "Redo",
          shortcut: "Ctrl Shift Z",
          icon: <Redo2 size={15} />,
          run: () => step(redo),
        },
    );
    add(
      !readOnly && {
        id: "build",
        label: "Build with AI",
        icon: <Sparkles size={15} />,
        run: () => {
          setBuilding(true);
          setChatting(false);
          setSelection(noSelection);
        },
      },
    );
    add(
      !!chatNode &&
        (!!flowId || !readOnly) && {
          id: "test-chat",
          label: "Test Chat",
          icon: <MessagesSquare size={15} />,
          run: () => {
            setChatting(true);
            closeBuild();
          },
        },
    );
    const one = current;
    add(
      edit &&
        !!one && {
          id: "rename",
          label: "Rename Node",
          hint: one.name,
          shortcut: "F2",
          icon: <PenLine size={15} />,
          run: () => ask({ kind: "rename", id: one.id }),
        },
    );
    add(
      edit &&
        !!one && {
          id: "pin",
          label: graph.pinData?.[one.id] ? "Unpin Output" : "Pin Output",
          hint: one.name,
          shortcut: "P",
          icon: <Pin size={15} />,
          run: () => void pin(one.id),
        },
    );
    add({
      id: "full-screen",
      label: fullScreen ? "Exit Full Screen" : "Full Screen",
      shortcut: "F",
      icon: <Maximize2 size={15} />,
      run: toggleFullScreen,
    });
    add({
      id: "help",
      label: "Keyboard Shortcuts",
      shortcut: "?",
      icon: <Keyboard size={15} />,
      run: () => ask({ kind: "help" }),
    });
    for (const n of graph.nodes)
      out.push({
        id: "node:" + n.id,
        group: "Go to Node",
        label: n.name,
        hint: specs[n.type]?.title ?? n.type,
        icon: <LocateFixed size={15} />,
        run: () => {
          ask({ kind: "focus", id: n.id });
          open(n.id);
        },
      });
    if (edit)
      for (const s of specList)
        out.push({
          id: "add:" + s.type,
          group: "Add Node",
          label: s.title,
          hint: s.group,
          keywords: s.type + " " + s.description,
          icon: <NodeIcon type={s.type} group={s.group} icon={s.icon} />,
          run: () => ask({ kind: "add", spec: s }),
        });
    return out;
  }

  return (
    <div
      className={"bn-editor" + (fullScreen ? " full-screen" : "")}
      onKeyDownCapture={(e) => {
        const mod = /Mac|iPhone|iPad/.test(navigator.platform)
          ? e.metaKey
          : e.ctrlKey;
        if (mod && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "k") {
          // The Builder's own commands; Global Search keeps Ctrl K
          // everywhere else, and the bar hands over to it.
          e.preventDefault();
          e.stopPropagation();
          setCommanding(true);
        }
      }}
    >
      {commanding && (
        <CommandBar
          commands={commands()}
          onSearchEverything={searchEverything}
          onClose={() => setCommanding(false)}
        />
      )}
      {notice && (
        <div className="bn-toast" role="status">
          {notice}
        </div>
      )}
      <div className="bn-bar" role="toolbar" aria-label="Flow views">
        <div className="seg" role="group" aria-label="View">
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
              aria-pressed={view === id}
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
              disabled={!canUndo}
              onClick={() => step(undo)}
            >
              <Undo2 size={17} />
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="Redo"
              title="Redo (Ctrl Shift Z)"
              disabled={!canRedo}
              onClick={() => step(redo)}
            >
              <Redo2 size={17} />
            </button>
            {!inTenant && (
              <button
                type="button"
                className={"bn-ai-button" + (building ? " active" : "")}
                aria-pressed={building}
                onClick={() => {
                  if (building) return closeBuild();
                  setBuilding(true);
                  setChatting(false);
                  setSelection(noSelection);
                }}
              >
                <Sparkles size={15} /> Build with AI
              </button>
            )}
          </>
        )}
        {chatNode && (flowId || !readOnly) && (
          <button
            type="button"
            className={"bn-ai-button" + (chatting ? " active" : "")}
            aria-pressed={chatting}
            title="Chat with the saved Flow to test its Chat trigger"
            onClick={() => {
              setChatting((c) => !c);
              closeBuild();
            }}
          >
            <MessagesSquare size={15} /> Test Chat
          </button>
        )}
        {!!changes?.changed.length && (
          <span className="bn-changed" role="status">
            <span className="bn-changed-pill">
              {changes.changed.length + changes.stale.length}{" "}
              {changes.changed.length + changes.stale.length === 1
                ? "node"
                : "nodes"}{" "}
              changed since {runNumber ? `run #${runNumber}` : "the run"}
            </span>
            {onRunChanged && (
              <button
                type="button"
                className="ghost"
                title="Run the changed nodes and the ones after them; the others keep their results"
                onClick={onRunChanged}
              >
                <RotateCw size={15} /> Run Changed
              </button>
            )}
          </span>
        )}
        <button
          type="button"
          className="ghost bn-cmd-hint"
          title="Builder commands: actions, go to a node, add a node"
          onClick={() => setCommanding(true)}
        >
          <kbd>Ctrl K</kbd>
        </button>
        <span className="muted small bn-count">
          {graph.nodes.length} {graph.nodes.length === 1 ? "node" : "nodes"}
          {selection.nodes.length > 1
            ? ` · ${selection.nodes.length} selected`
            : ""}
        </span>
        {collab && <Presence collab={collab} />}
        {fullScreen && (
          <>
            {!readOnly && (
              <button
                type="button"
                className="primary"
                disabled={!dirty}
                title="Save (Ctrl S)"
                onClick={onSave}
              >
                Save
              </button>
            )}
            <button type="button" onClick={toggleFullScreen}>
              <Minimize2 size={15} /> Exit Full Screen
            </button>
          </>
        )}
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
        <div
          className={
            "bn-body" +
            (current || building || (chatting && chatNode) ? " with-panel" : "")
          }
          ref={drawer ? undefined : workPane}
          onFocus={(e) => {
            const id = (e.target as HTMLElement).id;
            if (room && id.startsWith("nd-")) room.setPresence({ field: id });
          }}
          onBlur={() => room?.setPresence({ field: null })}
        >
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
              changes={changeMap}
              listens={listenTags}
              onUndo={() => step(undo)}
              onRedo={() => step(redo)}
              onSave={onSave}
              onOpenNode={open}
              onRunNode={onRunNode ? (id) => onRunNode(id, "node") : undefined}
              readOnly={readOnly || !!proposal}
              peers={collab?.peers}
              onPointer={onPointer}
              onPin={readOnly || proposal ? undefined : (id) => void pin(id)}
              request={request}
              onFullScreen={toggleFullScreen}
              fullScreen={fullScreen}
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
          {chatting && chatNode && !building && (
            <TestChatPanel
              flowId={flowId}
              flowName={flowName}
              node={chatNode}
              dirty={dirty}
              onSaveFirst={onSaveFirst}
              onRun={onChatRun}
              onClose={() => setChatting(false)}
            />
          )}
          {current &&
            !building &&
            !(chatting && chatNode) &&
            view !== "json" && (
              <FieldPeers.Provider value={fieldPeers}>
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
                    change(
                      removeItems(graphRef.current, { nodes: [current.id] }),
                    );
                    setSelection(noSelection);
                  }}
                  onClose={() => setSelection(noSelection)}
                  flowName={flowName}
                  onRun={
                    onRunNode
                      ? (mode) => onRunNode(current.id, mode)
                      : undefined
                  }
                  onOpenRun={onOpenRun}
                  readOnly={readOnly}
                  change={changeMap[current.id]}
                  dirty={dirty}
                  onSaveFirst={onSaveFirst}
                />
              </FieldPeers.Provider>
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
    <div className="bn-stage" ref={workPane}>
      {children}
      {drawer}
    </div>
  );
}

const initials = (name: string) =>
  name
    .split(/[s._@-]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0].toUpperCase())
    .join("") || "?";

// Presence shows who else is editing the Flow and whether this browser is
// connected to them.
function Presence({ collab }: { collab: Collab }) {
  const { status, peers, room } = collab;
  const me = room.me();
  const label =
    status === "connecting"
      ? "Connecting…"
      : status === "offline"
        ? "Offline: editing on your own"
        : peers.length
          ? "Editing together"
          : "";
  // One face per person, however many tabs they have open.
  const people = [...new Map(peers.map((p) => [p.name, p])).values()];
  return (
    <span className="bn-presence">
      {label && (
        <span className={"bn-live " + status} role="status">
          {label}
        </span>
      )}
      {status === "live" && people.length > 0 && (
        <span
          className="bn-faces"
          aria-label={
            "Editing now: " + ["you", ...people.map((p) => p.name)].join(", ")
          }
        >
          {me && (
            <span
              className="bn-face"
              style={{ background: me.color }}
              title={me.name + " (you)"}
            >
              {initials(me.name)}
            </span>
          )}
          {people.map((p) => (
            <span
              key={p.client}
              className="bn-face"
              style={{ background: p.color }}
              title={p.name}
            >
              {initials(p.name)}
            </span>
          ))}
        </span>
      )}
    </span>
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
        <HelpTip as="span" doc="flows.builder" className="muted small">
          Apply checks the document; saving the Flow checks it fully.
        </HelpTip>
      </div>
    </section>
  );
}
