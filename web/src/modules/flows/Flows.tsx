import { Button } from "../../components/Button";
import {
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
} from "react";
import {
  ArrowDown,
  ArrowUp,
  BookmarkPlus,
  ChevronDown,
  Copy,
  Download,
  FlaskConical,
  Layers,
  MessageSquarePlus,
  Play,
  Plus,
  Save,
  GitCompare,
  StickyNote,
  Trash2,
  Upload,
} from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { InTenant } from "../../lib/in-tenant";
import { useLeaveGuard } from "../../components/useLeaveGuard";
import { makeHash } from "../chatops/panel";
import { useLive } from "../../lib/live";
import { JobDialog } from "../jobs/Executions";
import type { RuntimeOption } from "../actions/RuntimeFields";
import SchemaForm, {
  defaults,
  type InputSchema,
  type Values,
} from "../actions/SchemaForm";
import SchemaEditor from "../actions/SchemaEditor";
import { Prompt } from "../approvals/Approvals";
import { ItemSchedules } from "../schedules/Schedules";
import ResultView from "../actions/ResultView";
import FlowGraph, { canonical, type ListKey } from "./FlowGraph";
import StepEditor, { type Named } from "./StepEditor";
import type { Contribution } from "../marketplace/types";
import GraphEditor, { type Collab } from "./builder/GraphEditor";
import type { Command } from "./builder/CommandBar";
import { canon, FlowRoom, type FlowState } from "./builder/coedit";
import { changedNodes } from "./builder/changed";
import { FlowCompare, type Side } from "./builder/FlowCompare";
import Builder, { noSelection, runStates } from "./builder/Builder";
import { accessLabels, flowAccess, type Access } from "./access";
import {
  blankGraph,
  normalizeGraph,
  type Graph,
  type NodeRun,
  type NodeSpec,
} from "./builder/graph";
import { Evaluations } from "./builder/Evaluations";
import { FlowVersions } from "./builder/FlowVersions";
import {
  InsightLine,
  InsightsStrip,
  SavedTimeField,
  useFlowInsights,
} from "./FlowInsights";
import {
  ExecutionsDrawer,
  ExecutionsPanel,
  activeState,
  useRuns,
  type RunInfo as ExecutionInfo,
} from "./builder/Executions";
import { ConvertPreview, OpenFlowJson } from "./builder/OpenFlowViews";
import {
  ImportDialog,
  SaveTemplateDialog,
  TemplateGallery,
  type FlowTemplate,
  type N8nImport,
} from "./Templates";
import {
  allIds,
  blankFlow,
  children,
  copyStep,
  locate,
  newStep,
  newApproval,
  nextId,
  typeLabels,
  type OpenFlow,
  type Step,
  type StepRun,
  type StepType,
} from "./model";
import { tabKeys } from "../../components/workspace";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { AIHelperButton } from "../ai/assistant/AIHelp";
import { OpenView } from "../../lib/pagewidth";

type RunInfo = ExecutionInfo;
type Summary = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  version: number;
  updatedAt: string;
  updatedBy: string;
  kind?: Kind;
  lastRun?: RunInfo;
  // access is what the caller may do with the Flow.
  access?: Access;
  // The time each successful production run saves, in minutes.
  savedMinutes?: number | null;
};
// A Flow is an Outline Flow (OpenFlow, kind openflow) or a Builder Flow
// (a graph).
type Kind = "openflow" | "graph";
type Flow = Summary & { definition?: OpenFlow; graph?: Graph };
// PartialTest answers a test that reuses a run: the nodes that run again.
type PartialTest = { id: string; changed?: string[]; stale?: string[] };
type Run = RunInfo & {
  flowId: string;
  result: unknown;
  earlyResult: unknown;
  steps: StepRun[];
  definition: OpenFlow | null;
  currentJob?: string;
  kind?: Kind;
  nodes?: NodeRun[];
  graph?: Graph;
};
// RestartRun runs a finished run again from one of its top-level steps:
// the steps before it keep their results.
function RestartRun({
  run,
  onRestarted,
  onError,
}: {
  run: Run;
  onRestarted: (job: string) => void;
  onError: (e: string) => void;
}) {
  const steps = run.definition?.value.modules ?? [];
  const failed = run.steps
    .find((s) => s.state === "failed")
    ?.path.split(/[/[>]/)[0];
  const [from, setFrom] = useState(failed ?? steps[0]?.id ?? "");
  const [latest, setLatest] = useState(true);
  return (
    <span className="restart-run">
      {" "}
      <select
        aria-label="Restart from step"
        value={from}
        onChange={(e) => setFrom(e.target.value)}
      >
        {steps.map((s) => (
          <option key={s.id} value={s.id}>
            {s.summary || s.id}
          </option>
        ))}
      </select>{" "}
      <label className="check inline">
        <input
          type="checkbox"
          checked={latest}
          onChange={(e) => setLatest(e.target.checked)}
        />
        latest version
      </label>{" "}
      <button
        type="button"
        onClick={() =>
          void api<{ id: string }>(`/flow-runs/${run.jobId}/restart`, "POST", {
            from,
            latest,
          })
            .then((j) => onRestarted(j.id))
            .catch((e) => onError(message(e)))
        }
      >
        Restart From This Step
      </button>
    </span>
  );
}
// GraphRunTable lists a graph run's node records in the order they ran.
function GraphRunTable({
  nodes,
  onJob,
}: {
  nodes: NodeRun[];
  onJob: (id: string) => void;
}) {
  if (!nodes.length) return <p className="muted">No node has run yet.</p>;
  return (
    <TableWrap>
      <table aria-label="Nodes in this run">
        <thead>
          <tr>
            <th>Node</th>
            <th>State</th>
            <th>Items In</th>
            <th>Items Out</th>
            <th>Time</th>
            <th aria-label="Executions" />
          </tr>
        </thead>
        <tbody>
          {nodes.map((n) => (
            <tr key={n.path + n.state}>
              <td>
                {n.name} <code className="muted">{n.path}</code>
                {n.error && <div className="error small">{n.error}</div>}
              </td>
              <td>
                <Badge tone={tone(n.state)}>{n.state}</Badge>
              </td>
              <td>{(n.inputCounts ?? []).reduce((a, b) => a + b, 0)}</td>
              <td>{(n.outputCounts ?? []).join(" / ") || 0}</td>
              <td>
                {n.durationMs !== undefined && n.durationMs !== null
                  ? `${n.durationMs} ms`
                  : ""}
              </td>
              <td>
                {(n.jobIds ?? []).map((j, i) => (
                  <button
                    key={j}
                    type="button"
                    className="link-button"
                    onClick={() => onJob(j)}
                  >
                    View Execution
                    {(n.jobIds ?? []).length > 1 ? ` ${i + 1}` : ""}
                  </button>
                ))}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

type Editing = {
  id?: string;
  version: number;
  name: string;
  description: string;
  kind: Kind;
  // def is the Outline Flow's document; a Builder Flow keeps an empty one.
  def: OpenFlow;
  graph: Graph;
  access?: Access;
  // updatedBy last saved the Flow; its own triggers run as them.
  updatedBy?: string;
};

const tone = (state?: string) =>
  state === "succeeded"
    ? "good"
    : state === "failed" || state === "cancelled"
      ? "bad"
      : state === "running" || state === "pending" || state === "waiting"
        ? "warn"
        : "neutral";

const schemaOf = (e: Editing) =>
  ((e.kind === "graph" ? e.graph.schema : e.def.schema) ??
    null) as InputSchema | null;

// normalize fills the lists OpenFlow lets documents leave out.
function normalize(def: OpenFlow): OpenFlow {
  const d = structuredClone(def);
  d.value = d.value ?? { modules: [] };
  d.value.modules = d.value.modules ?? [];
  const fix = (s: Step) => {
    const v = s.value;
    if (v.type === "forloopflow" || v.type === "whileloopflow")
      v.modules = v.modules ?? [];
    if (v.type === "branchone") v.default = v.default ?? [];
    if (v.type === "branchone" || v.type === "branchall")
      v.branches = (v.branches ?? []).map((b) => ({
        ...b,
        modules: b.modules ?? [],
      }));
    for (const c of children(s)) c.list.forEach(fix);
  };
  d.value.modules.forEach(fix);
  return d;
}

// listOf finds a list of a (cloned) definition by its key.
function listOf(def: OpenFlow, key: ListKey): Step[] | null {
  if (key.owner === null) return def.value.modules;
  const found = locate(def.value.modules, key.owner);
  const s = found
    ? found.list[found.index]
    : def.value.failure_module?.id === key.owner
      ? def.value.failure_module
      : null;
  if (!s) return null;
  const v = s.value;
  if (v.type === "forloopflow" || v.type === "whileloopflow")
    return (v.modules = v.modules ?? []);
  if (v.type === "branchone" && key.child >= (v.branches ?? []).length)
    return (v.default = v.default ?? []);
  return v.branches?.[key.child]?.modules ?? null;
}

// snapshot is what counts as an unsaved change. It is canonical, so the
// same Flow read from the server or the co-editing room compares equal.
const snapshot = (e: Editing) =>
  canon([e.name, e.description, e.kind === "graph" ? e.graph : e.def]);

const flowState = (e: Editing): FlowState => ({
  name: e.name,
  description: e.description,
  graph: e.graph,
});

// newEditing is an unsaved Flow of a kind.
const newEditing = (kind: Kind): Editing => ({
  version: 0,
  name: "",
  description: "",
  kind,
  def: blankFlow(),
  graph: blankGraph(),
});

// Flows edits visual workflows: a graph of steps in any runtime, Actions
// and subflows, with loops, branches and options, plus test runs and the
// run history.
export default function Flows({
  workspace,
  servers = [],
  canCreate = true,
}: {
  workspace?: string;
  servers?: Environment[];
  // canCreate shows New Flow: administrators, and the workspace's admins
  // and developers.
  canCreate?: boolean;
}) {
  // Inside a tenant Flows are made in the Builder only, of the nodes that
  // work there; what reads the platform's modules is left out.
  const inTenant = useContext(InTenant);
  const [list, setList] = useState<Summary[]>([]),
    [editing, setEditing] = useState<Editing | null>(null),
    [baseline, setBaseline] = useState(""),
    [selected, setSelected] = useState<string[]>([]),
    [tab, setTab] = useState<
      "graph" | "inputs" | "settings" | "runs" | "evaluations" | "versions"
    >("graph"),
    // outlineView is the view of an Outline Flow's graph tab.
    [outlineView, setOutlineView] = useState<"builder" | "outline" | "json">(
      "outline",
    ),
    [nodeSpecs, setNodeSpecs] = useState<NodeSpec[]>([]),
    // theirs is a newer version someone else saved while this one has
    // unsaved changes.
    [theirs, setTheirs] = useState(0),
    [newMenu, setNewMenu] = useState(false),
    [insertAt, setInsertAt] = useState<{ list: ListKey; index: number } | null>(
      null,
    ),
    [target, setTarget] = useState(""),
    [dialog, setDialog] = useState<
      | "test"
      | "run"
      | "import"
      | "delete"
      | "templates"
      | "importNew"
      | "saveTemplate"
      | "saveNote"
      | null
    >(null),
    [saveNote, setSaveNote] = useState(""),
    [values, setValues] = useState<Values>({}),
    [importText, setImportText] = useState(""),
    [problems, setProblems] = useState<string[]>([]),
    [runs, setRuns] = useState<RunInfo[]>([]),
    [run, setRun] = useState<Run | null>(null),
    [runNode, setRunNode] = useState(""),
    [job, setJob] = useState(""),
    [subflows, setSubflows] = useState<
      Record<string, OpenFlow | "loading" | string>
    >({}),
    [runtime, setRuntime] = useState<{
      declarations: string;
      runtimes: RuntimeOption[];
      dialects: string[];
    } | null>(null),
    [secrets, setSecrets] = useState<string[]>([]),
    [actions, setActions] = useState<Named[]>([]),
    [pluginSteps, setPluginSteps] = useState<Contribution[]>([]),
    [notice, setNotice] = useState(""),
    // builtNote collects accepted Build with AI summaries for the version note.
    [builtNote, setBuiltNote] = useState<string[]>([]),
    [error, setError] = useState(""),
    // The Executions drawer and tab: whether the shown run follows new
    // runs, the run search and state filter, and a Copy to Editor asked
    // for from the tab.
    [follow, setFollow] = useState(true),
    [runQuery, setRunQuery] = useState(""),
    [runFilter, setRunFilter] = useState<"" | "failed" | "running" | "waiting">(
      "",
    ),
    [copyRequested, setCopyRequested] = useState(false),
    [drawerOpen, setDrawerOpen] = useState<boolean | undefined>(undefined),
    // collab is the open Builder Flow's co-editing room.
    [collab, setCollab] = useState<Collab | null>(null),
    // roomSaved is a version saved from elsewhere that the shared draft
    // differs from.
    [roomSaved, setRoomSaved] = useState<{
      version: number;
      by: string;
      state: FlowState;
    } | null>(null),
    [compare, setCompare] = useState<{ from: number; to: Side } | null>(null);
  const roomRef = useRef<FlowRoom | null>(null);
  const editingRef = useRef<Editing | null>(null);
  const query = workspace ? "?workspace=" + workspace : "";
  const insights = useFlowInsights(workspace, !inTenant);
  async function load() {
    try {
      // The runtimes are for editing; Viewers and Operators may not read
      // them, and see the Flows they can read without.
      const [flows, rt, acts] = await Promise.all([
        api<Summary[]>("/flows" + query),
        runtime || inTenant
          ? Promise.resolve(runtime)
          : api<typeof runtime>("/actions/runtime").catch(() => null),
        inTenant
          ? Promise.resolve([] as Named[])
          : api<Named[]>("/actions" + query).catch(() => [] as Named[]),
      ]);
      setList(flows);
      setRuntime(rt);
      setActions(acts);
      if (!nodeSpecs.length)
        api<NodeSpec[]>("/flows/node-types")
          .then(setNodeSpecs)
          .catch(() => setNodeSpecs([]));
      if (inTenant) return;
      api<{ name: string }[]>("/stack-values")
        .then((v) => setSecrets(v.map((x) => x.name)))
        .catch(() => setSecrets([]));
      // Steps that installed plugins add (plugin API 4).
      api<Contribution[]>("/plugins/contributions")
        .then((c) => setPluginSteps(c.filter((x) => x.kind === "flowStep")))
        .catch(() => setPluginSteps([]));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setEditing(null);
    void load();
  }, [workspace]);
  async function loadRuns(id: string) {
    try {
      setRuns(await api<RunInfo[]>(`/flows/${id}/runs`));
    } catch (e) {
      setError(message(e));
    }
  }
  // A run being watched refreshes until it ends; one waiting for an
  // approval, more slowly.
  useEffect(() => {
    if (!run || !["pending", "running", "waiting"].includes(run.state)) return;
    const timer = setTimeout(
      () => void showRun(run.jobId),
      run.state === "waiting" ? 3000 : 1000,
    );
    return () => clearTimeout(timer);
  }, [run]);
  // What a waiting run waits for.
  const [waitingFor, setWaitingFor] = useState<string[]>([]);
  useEffect(() => {
    if (run?.state !== "waiting") return setWaitingFor([]);
    api<{ id: string }[]>("/approvals?run=" + run.jobId)
      .then((list) => setWaitingFor(list.map((a) => a.id)))
      .catch(() => setWaitingFor([]));
  }, [run?.jobId, run?.state]);
  // The list follows the watched run: a new run appears once its
  // coordinator starts, and its state as it changes.
  useEffect(() => {
    if (tab === "runs" && editing?.id) void loadRuns(editing.id);
  }, [tab, editing?.id, run?.jobId, run?.state]);
  // Installing, updating or removing a plugin changes the node types it
  // adds (plugin API 7); an open Builder picks them up.
  useLive(["api:/plugins*"], () =>
    api<NodeSpec[]>("/flows/node-types")
      .then(setNodeSpecs)
      .catch(() => undefined),
  );
  // job@flow:* is any Flow run starting or ending, for the list's badges.
  useLive(
    [
      "api:/flows",
      "api:/flow-runs",
      "job@flow:*",
      ...(job ? [`job:${job}`] : []),
    ],
    () =>
      Promise.all([
        load(),
        tab === "runs" && editing?.id ? loadRuns(editing.id) : undefined,
      ]),
  );
  function show(f: Flow) {
    setCompare(null);
    setBuiltNote([]);
    const kind: Kind = f.kind === "graph" ? "graph" : "openflow";
    const e: Editing = {
      id: f.id,
      version: f.version,
      name: f.name,
      description: f.description,
      kind,
      def: f.definition ? normalize(f.definition) : blankFlow(),
      graph: normalizeGraph(f.graph ?? blankGraph()),
      access: f.access,
      updatedBy: f.updatedBy,
    };
    setEditing(e);
    setBaseline(snapshot(e));
    setSelected([]);
    setSubflows({});
    setProblems([]);
    setTheirs(0);
  }
  // Someone else saving the open Flow reloads it, unless it has unsaved
  // changes here: then a banner offers their version. In a co-editing
  // room, the room announces saves instead (onRoomSaved).
  useEffect(() => {
    if (!editing?.id || roomRef.current?.live) return;
    const s = list.find((f) => f.id === editing.id);
    if (!s || s.version <= editing.version) return setTheirs(0);
    if (!dirty) void open(editing.id, true);
    else setTheirs(s.version);
  }, [list]);
  async function open(id: string, keep = false) {
    if (!keep) {
      setNotice("");
      setError("");
      setRun(null);
      setTab("graph");
      setOutlineView("outline");
    }
    try {
      show(await api<Flow>("/flows/" + id));
    } catch (e) {
      setError(message(e));
    }
  }
  async function showRun(jobId: string) {
    try {
      const r = await api<Run>("/flow-runs/" + jobId);
      setRun(r);
    } catch {
      // The coordinator records the run when it starts.
      setRun({
        jobId,
        state: "pending",
        actor: "",
        test: true,
        version: 0,
        skipped: false,
        createdAt: new Date().toISOString(),
        finishedAt: null,
        flowId: "",
        result: null,
        earlyResult: null,
        steps: [],
        definition: editing?.def ?? null,
      });
    }
  }
  const dirty = !!editing && snapshot(editing) !== baseline;
  useLeaveGuard(dirty, "This Flow");
  editingRef.current = editing;

  // A saved Builder Flow is co-edited with everyone else who has it open.
  const roomId =
    !inTenant && editing?.kind === "graph" ? editing.id : undefined;
  useEffect(() => {
    if (!roomId || !editingRef.current) return;
    const id = roomId;
    const room = new FlowRoom(id, flowState(editingRef.current), {
      onState: (s) =>
        setEditing((e) =>
          e && e.id === id
            ? { ...e, name: s.name, description: s.description, graph: s.graph }
            : e,
        ),
      onStatus: (status) => setCollab((c) => (c ? { ...c, status } : c)),
      onPeers: (peers) => setCollab((c) => (c ? { ...c, peers } : c)),
      onSaved: (version, by) => void onRoomSaved(room, version, by),
      onDeleted: (by) => {
        setNotice("");
        setError(
          `${by} moved this Flow to the trash. Restore it from the workspace's trash to keep editing.`,
        );
        void load();
      },
      onNotice: setNotice,
    });
    roomRef.current = room;
    setCollab({ room, peers: [], status: room.status });
    setRoomSaved(null);
    return () => {
      room.close();
      roomRef.current = null;
      setCollab(null);
    };
  }, [roomId]);
  // Edits outside the canvas (name, description, inputs, settings) join
  // the shared document here; the canvas writes its own edits directly.
  useEffect(() => {
    const room = roomRef.current;
    if (!room?.live || !editing || editing.id !== roomId) return;
    const merged = room.sync(flowState(editing));
    if (merged && canon(merged) !== canon(flowState(editing)))
      setEditing({ ...editing, ...merged });
  }, [editing]);
  // onRoomSaved handles a version saved while the Flow is open in a room:
  // by this browser, by someone else in the room, or from outside it (a
  // restore, the API).
  async function onRoomSaved(room: FlowRoom, version: number, by: string) {
    const cur = editingRef.current;
    if (!cur?.id || version <= cur.version) return;
    let f: Flow;
    try {
      f = await api<Flow>("/flows/" + cur.id);
    } catch {
      return;
    }
    const savedState: FlowState = {
      name: f.name,
      description: f.description,
      graph: normalizeGraph(f.graph ?? blankGraph()),
    };
    const previous = room.saved;
    room.markSaved(savedState);
    setEditing((e) => (e && e.id === f.id ? { ...e, version: f.version } : e));
    setBaseline(snapshot({ ...cur, ...savedState, kind: "graph" }));
    setTheirs(0);
    const draft = room.synced;
    if (canon(draft) === canon(savedState)) {
      setRoomSaved(null);
      if (by !== room.me()?.name)
        setNotice(`${by} saved version ${f.version}.`);
    } else if (canon(draft) === canon(previous)) {
      // Nothing unsaved here: the room takes the new version.
      room.load(savedState);
      setRoomSaved(null);
      if (by !== room.me()?.name)
        setNotice(`${by} saved version ${f.version}.`);
    } else setRoomSaved({ version: f.version, by, state: savedState });
  }
  const def = editing?.def;
  const update = (change: (d: OpenFlow) => void) =>
    setEditing((e) => {
      if (!e) return e;
      const d = structuredClone(e.def);
      change(d);
      return { ...e, def: d };
    });
  const ids = def ? allIds(def) : [];
  const step = (id: string): Step | null => {
    if (!def) return null;
    const found = locate(def.value.modules, id);
    return found
      ? found.list[found.index]
      : def.value.failure_module?.id === id
        ? def.value.failure_module
        : null;
  };
  const current = selected.length === 1 ? step(selected[0]) : null;
  // earlier are the steps before the selected one, for expression hints.
  const earlier = useMemo(() => {
    if (!def || !current) return [];
    const out: string[] = [];
    for (const s of def.value.modules) {
      if (s.id === current.id) break;
      out.push(s.id);
    }
    return out;
  }, [def, current?.id]);
  function select(id: string, additive: boolean) {
    setSelected((sel) =>
      additive
        ? sel.includes(id)
          ? sel.filter((x) => x !== id)
          : [...sel, id]
        : sel.length === 1 && sel[0] === id
          ? []
          : [id],
    );
  }
  function insert(type: StepType | "approval") {
    if (!insertAt || !def) return;
    const id = nextId(ids);
    update((d) =>
      listOf(d, insertAt.list)?.splice(
        insertAt.index,
        0,
        type === "approval" ? newApproval(id) : newStep(type, id),
      ),
    );
    setInsertAt(null);
    setSelected([id]);
  }
  // sameList checks the selected steps share a list, and returns it sorted.
  function sameList(d: OpenFlow) {
    const found = selected
      .map((id) => ({ id, at: locate(d.value.modules, id) }))
      .filter((x) => x.at);
    if (
      found.length !== selected.length ||
      found.length === 0 ||
      found.some((x) => x.at!.list !== found[0].at!.list)
    )
      return null;
    return {
      list: found[0].at!.list,
      indexes: found.map((x) => x.at!.index).sort((a, b) => a - b),
    };
  }
  function move(delta: number) {
    update((d) => {
      const s = sameList(d);
      if (!s) return setError("Select steps of one list to move them together");
      const { list, indexes } = s;
      if (
        delta < 0
          ? indexes[0] === 0
          : indexes[indexes.length - 1] === list.length - 1
      )
        return;
      const order = delta < 0 ? indexes : [...indexes].reverse();
      for (const i of order)
        [list[i], list[i + delta]] = [list[i + delta], list[i]];
    });
  }
  function duplicate() {
    const taken = [...ids];
    const copies: string[] = [];
    update((d) => {
      const s = sameList(d);
      if (!s)
        return setError("Select steps of one list to duplicate them together");
      const made = s.indexes.map((i) => copyStep(s.list[i], taken));
      s.list.splice(s.indexes[s.indexes.length - 1] + 1, 0, ...made);
      copies.push(...made.map((m) => m.id));
    });
    setSelected(copies);
  }
  function remove() {
    update((d) => {
      for (const id of selected) {
        const at = locate(d.value.modules, id);
        if (at) at.list.splice(at.index, 1);
        if (d.value.failure_module?.id === id) delete d.value.failure_module;
      }
      const gone = new Set(selected);
      d.value.groups = (d.value.groups ?? [])
        .map((g) => ({ ...g, modules: g.modules.filter((m) => !gone.has(m)) }))
        .filter((g) => g.modules.length);
      if (d.value.early_return && gone.has(d.value.early_return))
        delete d.value.early_return;
    });
    setSelected([]);
  }
  function group() {
    update((d) => {
      const s = sameList(d);
      if (!s || s.indexes.some((x, i) => i > 0 && x !== s.indexes[i - 1] + 1))
        return setError("Select consecutive steps of one list to group them");
      const members = s.indexes.map((i) => s.list[i].id);
      const groups = (d.value.groups ?? [])
        .map((g) => ({
          ...g,
          modules: g.modules.filter((m) => !members.includes(m)),
        }))
        .filter((g) => g.modules.length);
      groups.push({
        id: nextId(
          groups.map((g) => g.id),
          "group",
        ),
        summary: "Group of " + members.join(", "),
        modules: members,
      });
      d.value.groups = groups;
    });
  }
  function rename(from: string, to: string): string | null {
    if (!/^[a-z][a-z0-9_]{0,31}$/.test(to))
      return "Use lower-case letters, digits and underscores, starting with a letter.";
    if (ids.includes(to)) return "Another step has that ID.";
    update((d) => {
      const s = locate(d.value.modules, from);
      if (s) s.list[s.index].id = to;
      if (d.value.failure_module?.id === from) d.value.failure_module.id = to;
      d.value.groups = (d.value.groups ?? []).map((g) => ({
        ...g,
        modules: g.modules.map((m) => (m === from ? to : m)),
      }));
      if (d.value.early_return === from) d.value.early_return = to;
    });
    setSelected([to]);
    return null;
  }
  function replaceStep(next: Step) {
    update((d) => {
      const s = locate(d.value.modules, next.id);
      if (s) s.list[s.index] = next;
      else if (d.value.failure_module?.id === next.id)
        d.value.failure_module = next;
    });
  }
  async function act(work: () => Promise<unknown>): Promise<boolean> {
    try {
      await work();
      setError("");
      return true;
    } catch (e) {
      setNotice("");
      setError(message(e));
      return false;
    }
  }
  // problemsOf reads the list a 400 carries.
  async function send<T>(
    path: string,
    method: string,
    body: unknown,
  ): Promise<T> {
    const res = await fetch("/api" + path, {
      method,
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
      body: JSON.stringify(body),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      setProblems(data.problems ?? []);
      throw new Error(data.error || "Request failed");
    }
    setProblems([]);
    return data as T;
  }
  // save saves the editor's Flow and gives its ID once saved.
  // A note given with Save with Note… is kept with the version.
  async function save(
    e?: FormEvent | null,
    note?: string,
  ): Promise<string | undefined> {
    e?.preventDefault();
    if (!editing || !canWrite) return;
    let saved: string | undefined;
    const ok = await act(async () => {
      const body = {
        name: editing.name,
        description: editing.description,
        ...(editing.kind === "graph"
          ? { kind: "graph", graph: editing.graph }
          : { definition: editing.def }),
        version: editing.version,
        workspaceId: workspace,
        ...(note?.trim()
          ? { note: note.trim() }
          : builtNote.length && editing.kind === "graph"
            ? { note: "Built with AI: " + builtNote.join(" ") }
            : {}),
      };
      const f = await send<Flow>(
        editing.id ? "/flows/" + editing.id : "/flows",
        editing.id ? "PUT" : "POST",
        body,
      );
      const room = roomRef.current;
      if (room?.live && editing.kind === "graph" && f.id === editing.id) {
        // Others may have edited while this saved: keep the shared draft
        // and compare it with what was saved.
        const savedState: FlowState = {
          name: f.name,
          description: f.description,
          graph: normalizeGraph(f.graph ?? blankGraph()),
        };
        room.markSaved(savedState);
        setEditing((e) => (e ? { ...e, version: f.version } : e));
        setBaseline(snapshot({ ...editing, ...savedState }));
        setRoomSaved(null);
        setCompare(null);
      } else show(f);
      setNotice(editing.id ? `Saved version ${f.version}.` : "Flow saved.");
      saved = f.id;
      await load();
    });
    return ok ? saved : undefined;
  }
  // saveFirst saves unsaved changes before something that needs the saved
  // Flow (listening for a test event, Test Chat) and gives its ID.
  async function saveFirst(): Promise<string | undefined> {
    if (editing?.id && !dirty) return editing.id;
    return save();
  }
  // duplicate saves a copy of the editor's Flow, as it is in the editor,
  // and opens it.
  async function duplicateFlow() {
    if (!editing || editing.kind !== "graph" || !canWrite) return;
    await act(async () => {
      const f = await send<Flow>("/flows", "POST", {
        name: (editing.name + " (Copy)").slice(0, 80),
        description: editing.description,
        kind: "graph",
        graph: editing.graph,
        workspaceId: workspace,
      });
      show(f);
      setNotice(`Saved a copy as ${f.name}.`);
      await load();
    });
  }
  // flowCommands are this page's commands for the Builder's command bar.
  function flowCommands(): Command[] {
    if (!editing) return [];
    const out: Command[] = [];
    const add = (c: Omit<Command, "group">) =>
      out.push({ group: "Actions", ...c });
    if (canWrite) {
      add({
        id: "save-note",
        label: "Save with Note…",
        keywords: "publish version",
        icon: <BookmarkPlus size={15} />,
        run: () => {
          setSaveNote(
            builtNote.length ? "Built with AI: " + builtNote.join(" ") : "",
          );
          setDialog("saveNote");
        },
      });
      add({
        id: "test",
        label: "Test Flow",
        keywords: "run execute",
        icon: <FlaskConical size={15} />,
        run: () => openRunDialog("test"),
      });
      add({
        id: "duplicate",
        label: "Duplicate Flow",
        keywords: "copy clone",
        icon: <Copy size={15} />,
        run: () => void duplicateFlow(),
      });
      if (!inTenant)
        add({
          id: "import",
          label: "Import…",
          hint: "A new Flow from JSON, n8n or OpenFlow",
          icon: <Upload size={15} />,
          run: () => {
            setImportText("");
            setDialog("importNew");
          },
        });
    }
    if (editing.id && !inTenant)
      add({
        id: "chat-command",
        label: "Make a Chat Command",
        keywords: "chatops discord slack telegram bot",
        icon: <MessageSquarePlus size={15} />,
        run: () => (location.hash = makeHash("flow", editing.id!)),
      });
    if (editing.id)
      add({
        id: "export",
        label: "Export JSON",
        keywords: "download",
        icon: <Download size={15} />,
        run: () => {
          const a = document.createElement("a");
          a.href = `/api/flows/${editing.id}/graph`;
          a.download = "";
          a.click();
        },
      });
    return out;
  }
  function openRunDialog(mode: "test" | "run") {
    if (!editing) return;
    if (mode === "run" && dirty)
      return setError(
        "Save the Flow before running it, or test the editor's version.",
      );
    setValues(defaults(schemaOf(editing), {}));
    setTarget("");
    setDialog(mode);
  }
  // runToNode tests the editor's graph up to a node. Run This Node (mode
  // node) reuses the shown run of the saved Flow: only the node, the nodes
  // that changed since that run and the ones after them run again
  // (changed.ts). Run to Here, or no run to reuse, runs everything the
  // node depends on; a Flow with inputs then asks for them first. Pinned
  // data still stands in for its node.
  function runToNode(node: string, mode: "node" | "to") {
    if (!editing) return;
    const reuse = mode === "node" && editing.id ? canvasRun?.jobId : undefined;
    if (!reuse && Object.keys(schemaOf(editing)?.properties ?? {}).length) {
      setValues(defaults(schemaOf(editing), {}));
      setTarget(node);
      setDialog("test");
      return;
    }
    void act(async () => {
      const j = await send<PartialTest>("/flows/test", "POST", {
        workspaceId: workspace,
        flowId: editing.id,
        name: editing.name,
        kind: "graph",
        graph: editing.graph,
        input: {},
        destination: node,
        ...(reuse ? { reuse } : {}),
      });
      checkChanged(j);
      await showRun(j.id);
    });
  }
  // runChanged runs the whole Flow again, but only the nodes that changed
  // since the shown run and the ones after them.
  function runChanged() {
    if (!editing?.id || !canvasRun) return;
    void act(async () => {
      const j = await send<PartialTest>("/flows/test", "POST", {
        workspaceId: workspace,
        flowId: editing.id,
        name: editing.name,
        kind: "graph",
        graph: editing.graph,
        input: {},
        reuse: canvasRun.jobId,
        changedOnly: true,
      });
      checkChanged(j);
      setFollow(true);
      setDrawerOpen(true);
      await showRun(j.id);
    });
  }
  // The server decides what runs again; the Builder's markers use the
  // same rules, so a difference is a bug worth hearing about.
  function checkChanged(j: PartialTest) {
    if (!j.changed || !changes) return;
    const same = (a: string[], b: string[]) => a.join() === b.join();
    if (
      !same(j.changed, changes.changed) ||
      !same(j.stale ?? [], changes.stale)
    )
      console.warn("Changed nodes differ from the server's", changes, j);
  }
  async function start(e: FormEvent) {
    e.preventDefault();
    if (!editing) return;
    await act(async () => {
      const j =
        dialog === "test"
          ? await send<{ id: string }>("/flows/test", "POST", {
              workspaceId: workspace,
              flowId: editing.id,
              name: editing.name,
              ...(editing.kind === "graph"
                ? { kind: "graph", graph: editing.graph }
                : { definition: editing.def }),
              input: values,
              ...(target ? { destination: target } : {}),
            })
          : await send<{ id: string }>(`/flows/${editing.id}/run`, "POST", {
              version: editing.version,
              input: values,
            });
      setDialog(null);
      if (target) {
        setTarget("");
        await showRun(j.id);
        return;
      }
      setRunNode("");
      if (editing.kind === "graph") {
        // A Builder Flow's runs show in the drawer under the canvas.
        setFollow(true);
        setDrawerOpen(true);
        await showRun(j.id);
        return;
      }
      setTab("runs");
      await showRun(j.id);
      if (editing.id) await loadRuns(editing.id);
    });
  }
  async function importFlow(text = importText) {
    await act(async () => {
      const r = await api<{ definition: OpenFlow; problems: string[] }>(
        "/flows/openflow",
        "POST",
        { text },
      );
      const d = normalize(r.definition);
      setEditing((e) => ({
        id: e?.id,
        version: e?.version ?? 0,
        name: e?.name || d.summary || "Imported Flow",
        description: e?.description || d.description || "",
        kind: "openflow",
        def: d,
        graph: e?.graph ?? blankGraph(),
      }));
      setProblems(r.problems);
      setDialog(null);
      setImportText("");
      setNotice("Imported. Save to keep it.");
    });
  }
  async function expand(s: Step) {
    if (subflows[s.id]) {
      const next = { ...subflows };
      delete next[s.id];
      return setSubflows(next);
    }
    const f = list.find(
      (x) => x.name === s.value.path || x.id === s.value.path,
    );
    if (!f)
      return setSubflows({
        ...subflows,
        [s.id]: "No Flow " + s.value.path + " in this workspace",
      });
    setSubflows({ ...subflows, [s.id]: "loading" });
    try {
      const full = await api<Flow>("/flows/" + f.id);
      setSubflows((x) => ({
        ...x,
        [s.id]: normalize(full.definition ?? blankFlow()),
      }));
    } catch (e) {
      setSubflows((x) => ({ ...x, [s.id]: message(e) }));
    }
  }
  const runtimeLabel = (id: string) =>
    runtime?.runtimes.find((r) => r.id === id)?.label ?? id;
  const runRecords = useMemo(() => {
    const out: Record<string, StepRun[]> = {};
    for (const s of run?.steps ?? []) (out[canonical(s.path)] ??= []).push(s);
    return out;
  }, [run]);
  const flowNames = list
    .filter((f) => f.id !== editing?.id)
    .map((f) => ({ id: f.id, name: f.name }));
  function startNew(kind: Kind) {
    const e = newEditing(kind);
    setNewMenu(false);
    setEditing(e);
    setBaseline(snapshot(e));
    setSelected([]);
    setRun(null);
    setTab("graph");
    setOutlineView("outline");
    setTheirs(0);
  }
  // startFrom opens a new, unsaved Builder Flow with a graph: from a
  // template or an import.
  function startFrom(name: string, description: string, graph: Graph) {
    startNew("graph");
    setDialog(null);
    setEditing((e) =>
      e ? { ...e, name, description, graph: normalizeGraph(graph) } : e,
    );
  }
  function applyTemplate(t: FlowTemplate) {
    startFrom(t.name, t.description, t.graph);
    setNotice(
      "Opened the template as a new Flow." +
        (t.fill?.length
          ? " Set " + t.fill.join("; ") + ", then save."
          : " Save to keep it."),
    );
  }
  function openImported(r: N8nImport) {
    startFrom(r.name || "Imported Flow", "", r.graph);
    const unconverted = r.nodes.filter((n) => n.result === "unconverted");
    setProblems([
      ...unconverted.map(
        (n) =>
          `${n.name} was not converted (${n.from}); replace or remove its placeholder.`,
      ),
      ...r.problems,
    ]);
    setNotice("Imported. Save to keep it.");
  }
  const setGraph = (graph: Graph) =>
    setEditing((e) => (e ? { ...e, graph } : e));
  const runNodes = useMemo(
    () => (run?.kind === "graph" ? runStates(run.nodes) : undefined),
    [run],
  );
  // The canvas shows the latest test or run of the open version; an
  // unsaved Flow, its own tests.
  const canvasRun =
    run?.kind === "graph" &&
    editing &&
    (editing.id ? run.flowId === editing.id : !run.flowId)
      ? run
      : undefined;
  const canvasRuns = canvasRun ? runNodes : undefined;
  // The nodes changed since the shown run, for the canvas markers and
  // partial runs (changed.ts); only a saved Flow's runs can be reused.
  const changes = useMemo(
    () =>
      canvasRun?.graph && editing?.kind === "graph" && editing.id
        ? changedNodes(canvasRun.graph, editing.graph)
        : null,
    [canvasRun?.graph, editing?.graph, editing?.kind, editing?.id],
  );
  const graphFlow = editing?.kind === "graph" ? editing.id : undefined;
  const runList = useRuns(graphFlow, runQuery, runFilter);
  // Latest shows each new run of the Flow as it starts.
  const newest = runList.runs[0];
  useEffect(() => {
    if (!follow || !newest || runFilter || runQuery.trim().length >= 3) return;
    if (newest.jobId === run?.jobId) return;
    if (
      run &&
      run.flowId === graphFlow &&
      Date.parse(run.createdAt) > Date.parse(newest.createdAt)
    )
      return;
    void showRun(newest.jobId);
  }, [follow, newest?.jobId, graphFlow, !run]);
  // The shown run refreshes when the list says it changed: its retry was
  // cancelled or started, or its Error Flow started.
  const listed = runList.runs.find((r) => r.jobId === run?.jobId);
  const listedKey = listed
    ? [listed.state, listed.retryState, listed.errorFlowJob].join("|")
    : "";
  useEffect(() => {
    if (!run || !listed) return;
    if (listedKey !== [run.state, run.retryState, run.errorFlowJob].join("|"))
      void showRun(run.jobId);
  }, [listedKey]);
  // #Flows?flow=<id>&run=<job> (Open in Builder on the Executions page)
  // opens the Flow with that run in the drawer.
  const pendingRun = useRef("");
  const openGraph = useRef<string | undefined>(undefined);
  openGraph.current = graphFlow;
  useEffect(() => {
    function fromHash() {
      const [page, query] = location.hash.slice(1).split("?");
      if (decodeURIComponent(page) !== "Flows" || !query) return;
      const p = new URLSearchParams(query);
      const flow = p.get("flow");
      if (!flow) return;
      history.replaceState(null, "", "#Flows");
      const job = p.get("run") ?? "";
      // The Flow already open keeps its edits and shows the run.
      if (job && openGraph.current === flow) {
        setFollow(false);
        setTab("graph");
        setDrawerOpen(true);
        void showRun(job);
        return;
      }
      pendingRun.current = job;
      void open(flow);
    }
    fromHash();
    window.addEventListener("hashchange", fromHash);
    return () => window.removeEventListener("hashchange", fromHash);
  }, []);
  useEffect(() => {
    setRunQuery("");
    setRunFilter("");
    // A run linked to waits for its Flow to open.
    if (!graphFlow) return;
    const job = pendingRun.current;
    pendingRun.current = "";
    setFollow(!job);
    if (job) {
      setTab("graph");
      setDrawerOpen(true);
      void showRun(job);
    }
  }, [graphFlow]);
  // Viewers and Operators see the Flow read-only; Operators run it.
  const {
    canWrite,
    canRun,
    note: accessNote,
  } = flowAccess(!!editing?.id, editing?.access);
  const runCounts = {
    running: runList.runs.filter(
      (r) => r.state === "running" || r.state === "pending",
    ).length,
    waiting: runList.runs.filter((r) => r.state === "waiting").length,
  };
  const specMap = useMemo(
    () => Object.fromEntries(nodeSpecs.map((s) => [s.type, s])),
    [nodeSpecs],
  );
  const cancelRun = (job: string) =>
    void api<Run>(`/flow-runs/${job}/cancel`, "POST")
      .then(setRun)
      .catch((e) => setError(message(e)));
  const prompts = run
    ? waitingFor.map((id) => (
        <Prompt key={id} id={id} onDone={() => void showRun(run.jobId)} />
      ))
    : null;
  const panelProps = {
    flowId: editing?.id,
    list: runList,
    run,
    follow,
    onFollow: () => {
      setFollow(true);
      if (newest) void showRun(newest.jobId);
    },
    onSelectRun: (id: string) => {
      setFollow(false);
      void showRun(id);
    },
    graph: editing?.graph ?? blankGraph(),
    specs: specMap,
    onRestarted: (id: string) => {
      setFollow(true);
      void showRun(id);
    },
    onCancel: cancelRun,
    onError: setError,
    prompts,
    q: runQuery,
    onQ: setRunQuery,
    filter: runFilter,
    onFilter: setRunFilter,
    canRun,
  };
  return (
    <>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      <SectionTitle
        helpDoc="flows"
        eyebrow="AUTOMATION"
        title="Flows"
        description={
          inTenant
            ? "Automation of your own: what happens on a schedule, a webhook or a click, step by step."
            : "Workflows of steps in any language, Actions and other Flows, with branches, loops, retries and failure handling."
        }
        action={
          canCreate && (
            <div className="split-button" data-tour="flows-new">
              <button className="primary" onClick={() => startNew("graph")}>
                <Plus size={16} />
                New Flow
              </button>
              {!inTenant && (
                <button
                  className="primary"
                  aria-label="New Flow options"
                  aria-haspopup="menu"
                  aria-expanded={newMenu}
                  onClick={() => setNewMenu((m) => !m)}
                >
                  <ChevronDown size={16} />
                </button>
              )}
              {newMenu && (
                <div className="split-menu" role="menu">
                  <button role="menuitem" onClick={() => startNew("graph")}>
                    <strong>Builder Flow</strong>
                    <HelpTip as="small" doc="flows">
                      Nodes on a canvas, connected in any shape.
                    </HelpTip>
                  </button>
                  <button role="menuitem" onClick={() => startNew("openflow")}>
                    <strong>Outline Flow</strong>
                    <HelpTip as="small" doc="flows">
                      Steps in a list, with branches and loops.
                    </HelpTip>
                  </button>
                  <button
                    role="menuitem"
                    onClick={() => {
                      setNewMenu(false);
                      setDialog("templates");
                    }}
                  >
                    <strong>From a Template…</strong>
                    <HelpTip as="small" doc="flows">
                      Start from a built-in or workspace template.
                    </HelpTip>
                  </button>
                  <button
                    role="menuitem"
                    onClick={() => {
                      setNewMenu(false);
                      setImportText("");
                      setDialog("importNew");
                    }}
                  >
                    <strong>Import…</strong>
                    <HelpTip as="small" doc="flows">
                      An OpenFlow document, or a workflow exported from n8n.
                    </HelpTip>
                  </button>
                </div>
              )}
            </div>
          )
        }
      />
      <ErrorBox error={error} />
      {problems.length > 0 && (
        <div className="error" role="alert" aria-label="Problems">
          <strong>Fix these first:</strong>
          <ul>
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </div>
      )}
      {list.length > 0 && !inTenant && (
        <InsightsStrip
          period={insights.period}
          setPeriod={insights.setPeriod}
          data={insights.data}
        />
      )}
      <div className="actions-layout flows-layout">
        <aside
          className="actions-list"
          aria-label="Flows"
          data-tour="flows-list"
        >
          {list.length === 0 ? (
            <p className="muted">
              {inTenant ? "No Flows yet." : "No Flows in this workspace yet."}
            </p>
          ) : (
            list.map((f) => (
              <button
                key={f.id}
                type="button"
                className={
                  "actions-card" + (editing?.id === f.id ? " active" : "")
                }
                onClick={() => void open(f.id)}
              >
                <strong>{f.name}</strong>
                <span className="muted">
                  {f.description || "No description"}
                </span>
                {!inTenant && (
                  <InsightLine
                    insight={insights.byFlow.get(f.id)}
                    savedMinutes={f.savedMinutes}
                    period={insights.period}
                  />
                )}
                {f.lastRun && (
                  <Badge tone={tone(f.lastRun.state)}>{f.lastRun.state}</Badge>
                )}
                {f.access && (
                  <span className="muted small" aria-label="Access">
                    {accessLabels[f.access]}
                  </span>
                )}
              </button>
            ))
          )}
        </aside>
        {editing && <OpenView name="Flows/Editor" />}
        {!editing ? (
          <Empty
            title="Choose or Create a Flow"
            action={
              canCreate ? (
                <button type="button" onClick={() => startNew("graph")}>
                  New Flow
                </button>
              ) : undefined
            }
          >
            No Flow is open.
          </Empty>
        ) : (
          <form className="panel flows-editor" onSubmit={save}>
            <p className="muted small" aria-label="Flow status">
              {editing.id
                ? `Version ${editing.version}`
                : "New Flow: saving makes version 1."}
              {dirty ? " · unsaved changes" : ""}
              {!inTenant &&
                (editing.kind === "graph"
                  ? " · Builder Flow"
                  : " · Outline Flow")}
            </p>
            {!canWrite && (
              <p role="status" aria-label="Read only">
                <Badge tone="neutral">{accessNote}</Badge>
              </p>
            )}
            {roomSaved && editing.id && (
              <div className="notice" role="status">
                {roomSaved.by} saved version {roomSaved.version}. The shared
                draft has changes that version doesn't have.{" "}
                <button
                  type="button"
                  className="link-button"
                  onClick={() => {
                    roomRef.current?.load(roomSaved.state);
                    setRoomSaved(null);
                  }}
                >
                  Load Saved Version
                </button>{" "}
                <button
                  type="button"
                  className="link-button"
                  onClick={() => setRoomSaved(null)}
                >
                  Keep Draft
                </button>
              </div>
            )}
            {theirs > 0 && editing.id && (
              <div className="notice" role="status">
                Someone else saved version {theirs} of this Flow while you were
                editing it. Saving yours now would fail.{" "}
                <button
                  type="button"
                  className="link-button"
                  onClick={() => void open(editing.id!, true)}
                >
                  Load Their Version
                </button>
              </div>
            )}
            <div className="form-grid">
              <Field label="Name">
                <input
                  value={editing.name}
                  required
                  readOnly={!canWrite}
                  maxLength={80}
                  onChange={(e) =>
                    setEditing({ ...editing, name: e.target.value })
                  }
                />
              </Field>
              <Field label="Description">
                <input
                  value={editing.description}
                  readOnly={!canWrite}
                  maxLength={500}
                  onChange={(e) =>
                    setEditing({ ...editing, description: e.target.value })
                  }
                />
              </Field>
            </div>
            <div className="host-tabs" role="tablist" aria-label="Flow editor">
              {(
                [
                  ["graph", "Flow"],
                  ["inputs", "Inputs"],
                  ["settings", "Settings"],
                  ["runs", editing.kind === "graph" ? "Executions" : "Runs"],
                  ...(editing.id && editing.kind === "graph" && !inTenant
                    ? [["evaluations", "Evaluations"]]
                    : []),
                  ...(editing.id ? [["versions", "Versions"]] : []),
                ] as [typeof tab, string][]
              ).map(([id, label]) => (
                <button
                  key={id}
                  type="button"
                  role="tab"
                  aria-selected={tab === id}
                  tabIndex={tab === id ? 0 : -1}
                  onKeyDown={tabKeys}
                  className={tab === id ? "active" : ""}
                  onClick={() => setTab(id)}
                >
                  {label}
                  {id === "inputs" &&
                    Object.keys(schemaOf(editing)?.properties ?? {}).length >
                      0 &&
                    ` (${Object.keys(schemaOf(editing)!.properties!).length})`}
                </button>
              ))}
            </div>
            {editing.id && !inTenant && (
              <div className="ai-helpers">
                <AIHelperButton
                  helper="docs_from_flow"
                  node="automation/flows"
                  item={{ kind: "flow", id: editing.id, name: editing.name }}
                />
              </div>
            )}
            {compare &&
              tab === "graph" &&
              editing.id &&
              editing.kind === "graph" && (
                <FlowCompare
                  flowId={editing.id}
                  version={editing.version}
                  draft={editing.graph}
                  dirty={dirty}
                  from={compare.from}
                  to={compare.to}
                  specList={nodeSpecs}
                  onClose={() => setCompare(null)}
                  onSave={() => save()}
                  onRestored={(f) => {
                    show(f as Flow);
                    setNotice(`Restored as version ${f.version}.`);
                    void load();
                  }}
                  onError={setError}
                />
              )}
            {!compare && tab === "graph" && editing.kind === "graph" && (
              <GraphEditor
                key={editing.id ?? "new"}
                graph={editing.graph}
                onGraph={setGraph}
                specList={nodeSpecs}
                actions={actions}
                flows={flowNames}
                runs={canvasRuns}
                run={canvasRun}
                workspaceId={workspace ?? ""}
                flowId={editing.id}
                flowName={editing.name}
                onBuilt={(summary) =>
                  setBuiltNote((n) =>
                    n.includes(summary) ? n : [...n, summary],
                  )
                }
                onSave={() => save()}
                flowCommands={flowCommands()}
                onRunNode={canWrite ? runToNode : undefined}
                changes={changes}
                runNumber={canvasRun?.number}
                onRunChanged={canWrite && changes ? runChanged : undefined}
                dirty={dirty}
                onSaveFirst={canWrite ? saveFirst : undefined}
                onChatRun={(id) => {
                  setFollow(true);
                  setDrawerOpen(true);
                  void showRun(id);
                }}
                readOnly={!canWrite}
                onOpenRun={
                  canvasRun && !inTenant
                    ? () => setJob(canvasRun.currentJob || canvasRun.jobId)
                    : undefined
                }
                drawer={(ctx) => (
                  <ExecutionsDrawer
                    latest={newest}
                    counts={runCounts}
                    open={drawerOpen}
                    onOpen={setDrawerOpen}
                  >
                    <ExecutionsPanel
                      {...panelProps}
                      graph={ctx.graph}
                      selectedNode={ctx.selected}
                      onSelectNode={ctx.select}
                      onOpenNode={ctx.open}
                      copyRequested={copyRequested}
                      onCopyHandled={() => setCopyRequested(false)}
                      onCopy={
                        !canWrite
                          ? undefined
                          : (pins, note) => {
                              const pinData = { ...(ctx.graph.pinData ?? {}) };
                              for (const [id, items] of Object.entries(pins))
                                pinData[id] = items;
                              ctx.change({ ...ctx.graph, pinData }, "copy-run");
                              setNotice(
                                note ||
                                  `Pinned items on ${Object.keys(pins).length} ${Object.keys(pins).length === 1 ? "node" : "nodes"}. Save the Flow to keep them.`,
                              );
                            }
                      }
                    />
                  </ExecutionsDrawer>
                )}
                collab={collab ?? undefined}
              />
            )}
            {tab === "graph" && editing.kind !== "graph" && (
              <div className="bn-bar" role="toolbar" aria-label="Flow views">
                <div className="seg" role="group" aria-label="View">
                  {(
                    [
                      ["builder", "Builder"],
                      ["outline", "Outline"],
                      ["json", "JSON"],
                    ] as const
                  ).map(([id, label]) => (
                    <button
                      key={id}
                      type="button"
                      aria-pressed={outlineView === id}
                      className={outlineView === id ? "active" : ""}
                      onClick={() => setOutlineView(id)}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </div>
            )}
            {tab === "graph" &&
              editing.kind !== "graph" &&
              outlineView === "builder" && (
                <fieldset className="nd-readonly" disabled={!canWrite}>
                  <ConvertPreview
                    flowId={editing.id}
                    version={editing.version}
                    dirty={dirty}
                    definition={editing.def}
                    specs={nodeSpecs}
                    onConverted={(f) => {
                      show(f as Flow);
                      setNotice(
                        `Converted to a Builder Flow as version ${f.version}. Versions → Restore undoes it.`,
                      );
                      void load();
                    }}
                  />
                </fieldset>
              )}
            {tab === "graph" &&
              editing.kind !== "graph" &&
              outlineView === "json" && (
                <OpenFlowJson definition={editing.def} />
              )}
            {tab === "graph" &&
              editing.kind !== "graph" &&
              outlineView === "outline" &&
              def && (
                <>
                  <div
                    style={canWrite ? undefined : { display: "none" }}
                    className="flow-toolbar"
                    role="toolbar"
                    aria-label="Selected steps"
                  >
                    <HelpTip
                      as="span"
                      doc="flows"
                      keep={!!selected.length}
                      className="muted small"
                    >
                      {selected.length
                        ? `${selected.length} selected`
                        : "Select a step; Ctrl- or Shift-click selects several."}
                    </HelpTip>
                    <button
                      type="button"
                      disabled={!selected.length}
                      onClick={() => move(-1)}
                      aria-label="Move up"
                    >
                      <ArrowUp size={15} />
                    </button>
                    <button
                      type="button"
                      disabled={!selected.length}
                      onClick={() => move(1)}
                      aria-label="Move down"
                    >
                      <ArrowDown size={15} />
                    </button>
                    <button
                      type="button"
                      disabled={!selected.length}
                      onClick={duplicate}
                    >
                      <Copy size={15} /> Duplicate
                    </button>
                    <button
                      type="button"
                      disabled={!selected.length}
                      onClick={group}
                    >
                      <Layers size={15} /> Group
                    </button>
                    <button
                      type="button"
                      className="danger"
                      disabled={!selected.length}
                      onClick={remove}
                    >
                      <Trash2 size={15} /> Delete
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        update((d) => {
                          const notes = d.value.notes ?? [];
                          notes.push({
                            id: nextId(
                              notes.map((n) => n.id),
                              "note",
                            ),
                            text: "**Note**\n\nWhat this part of the Flow does.",
                            x: 16,
                            y: 16 + 24 * notes.length,
                          });
                          d.value.notes = notes;
                        })
                      }
                    >
                      <StickyNote size={15} /> Add Note
                    </button>
                  </div>
                  <div
                    className={
                      "flow-workspace" + (current ? " with-panel" : "")
                    }
                  >
                    <FlowGraph
                      flow={def}
                      edit={canWrite}
                      selected={selected}
                      onSelect={select}
                      onInsert={(l, index) => setInsertAt({ list: l, index })}
                      runtimeLabel={runtimeLabel}
                      onGroups={(groups) =>
                        update((d) => (d.value.groups = groups))
                      }
                      onNotes={(notes) =>
                        update((d) => (d.value.notes = notes))
                      }
                      subflows={subflows}
                      onExpand={(s) => void expand(s)}
                      onOpenFlow={(name) => {
                        const f = list.find((x) => x.name === name);
                        if (f) void open(f.id);
                      }}
                    />
                    {current && runtime && (
                      <fieldset className="nd-readonly" disabled={!canWrite}>
                        <StepEditor
                          step={current}
                          runtimes={runtime.runtimes}
                          dialects={runtime.dialects}
                          servers={servers}
                          secrets={secrets}
                          actions={actions}
                          pluginSteps={pluginSteps}
                          flows={flowNames}
                          declarations={runtime.declarations}
                          earlier={earlier}
                          workspaceId={workspace ?? undefined}
                          onChange={replaceStep}
                          onRename={(to) => rename(current.id, to)}
                          onClose={() => setSelected([])}
                        />
                      </fieldset>
                    )}
                  </div>
                </>
              )}
            <fieldset className="nd-readonly" disabled={!canWrite}>
              {tab === "inputs" && (
                <>
                  <HelpTip doc="flows" className="muted small">
                    {editing.kind === "graph" ? (
                      <>
                        The Flow's inputs: the Start node outputs them as one
                        item, which the next node reads as{" "}
                        <code>{"{{ $json.name }}"}</code>.
                      </>
                    ) : (
                      <>
                        The Flow's inputs: steps read them as{" "}
                        <code>flow_input.name</code>.
                      </>
                    )}{" "}
                    Runs, tests, Schedules and callers fill them in.
                  </HelpTip>
                  <SchemaEditor
                    schema={schemaOf(editing)}
                    inferred={{ supported: false, main: false }}
                    context="flow"
                    onChange={(schema) =>
                      editing.kind === "graph"
                        ? setGraph({ ...editing.graph, schema })
                        : update((d) => (d.schema = schema))
                    }
                  />
                </>
              )}
              {tab === "settings" && editing.kind === "graph" && (
                <div className="form-grid">
                  {editing.id && editing.updatedBy && (
                    <Field
                      label="Automatic Runs"
                      hint={`Automatic runs use ${editing.updatedBy}'s rights. Whoever saves the Flow next becomes the owner.`}
                      keepHint
                    >
                      <input
                        readOnly
                        value={`Act as ${editing.updatedBy}, who last saved this Flow`}
                      />
                    </Field>
                  )}
                  <Field
                    helpDoc="flows"
                    label="Runs at once"
                    hint="How many runs of the saved Flow may be active together; 1 runs them one after another. Empty is 10."
                  >
                    <input
                      type="number"
                      min={1}
                      max={100}
                      value={editing.graph.settings.concurrency ?? ""}
                      onChange={(e) =>
                        setGraph({
                          ...editing.graph,
                          settings: {
                            ...editing.graph.settings,
                            concurrency: e.target.value
                              ? Number(e.target.value)
                              : undefined,
                          },
                        })
                      }
                    />
                  </Field>
                  <Field
                    helpDoc="flows"
                    label="Nodes at once"
                    hint="How many nodes of one run may run together. Empty is 4."
                  >
                    <input
                      type="number"
                      min={1}
                      max={16}
                      value={editing.graph.settings.parallelism ?? ""}
                      onChange={(e) =>
                        setGraph({
                          ...editing.graph,
                          settings: {
                            ...editing.graph.settings,
                            parallelism: e.target.value
                              ? Number(e.target.value)
                              : undefined,
                          },
                        })
                      }
                    />
                  </Field>
                  <h3 className="flow-settings-heading">When a Run Fails</h3>
                  <Field
                    helpDoc="flows"
                    label="Retry failed runs"
                    hint="Each retry starts from the node that failed. Tests, cancelled runs and rejected Approvals are not retried."
                  >
                    <select
                      value={editing.graph.settings.retry?.attempts ?? 0}
                      onChange={(e) => {
                        const attempts = Number(e.target.value);
                        const prev = editing.graph.settings.retry;
                        setGraph({
                          ...editing.graph,
                          settings: {
                            ...editing.graph.settings,
                            retry: attempts
                              ? {
                                  attempts,
                                  minutes: prev?.minutes ?? 5,
                                  from: prev?.from ?? "node",
                                }
                              : undefined,
                          },
                        });
                      }}
                    >
                      <option value={0}>Off</option>
                      {[1, 2, 3, 4, 5].map((n) => (
                        <option key={n} value={n}>
                          Up to {n} {n === 1 ? "time" : "times"}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field
                    helpDoc="flows"
                    label="Wait before the first retry"
                    hint="Each later retry waits twice as long, up to 6 hours."
                  >
                    <select
                      disabled={!editing.graph.settings.retry}
                      value={editing.graph.settings.retry?.minutes ?? 5}
                      onChange={(e) =>
                        editing.graph.settings.retry &&
                        setGraph({
                          ...editing.graph,
                          settings: {
                            ...editing.graph.settings,
                            retry: {
                              ...editing.graph.settings.retry,
                              minutes: Number(e.target.value),
                            },
                          },
                        })
                      }
                    >
                      {[1, 5, 15, 60].map((m) => (
                        <option key={m} value={m}>
                          {m === 60
                            ? "1 hour"
                            : `${m} ${m === 1 ? "minute" : "minutes"}`}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field label="Retry from">
                    <select
                      disabled={!editing.graph.settings.retry}
                      value={editing.graph.settings.retry?.from ?? "node"}
                      onChange={(e) =>
                        editing.graph.settings.retry &&
                        setGraph({
                          ...editing.graph,
                          settings: {
                            ...editing.graph.settings,
                            retry: {
                              ...editing.graph.settings.retry,
                              from: e.target.value as "node" | "start",
                            },
                          },
                        })
                      }
                    >
                      <option value="node">The node that failed</option>
                      <option value="start">
                        The start, with the same inputs
                      </option>
                    </select>
                  </Field>
                  <Field
                    helpDoc="flows"
                    label="Error Flow"
                    hint="Runs once a run has failed for good, with one item describing the failure. Leave empty for none."
                  >
                    <select
                      value={editing.graph.settings.errorFlow ?? ""}
                      onChange={(e) =>
                        setGraph({
                          ...editing.graph,
                          settings: {
                            ...editing.graph.settings,
                            errorFlow: e.target.value || undefined,
                          },
                        })
                      }
                    >
                      <option value="">None</option>
                      {editing.graph.settings.errorFlow &&
                        !flowNames.some(
                          (f) => f.id === editing.graph.settings.errorFlow,
                        ) && (
                          <option value={editing.graph.settings.errorFlow}>
                            A Flow that no longer exists
                          </option>
                        )}
                      {flowNames.map((f) => (
                        <option key={f.id} value={f.id}>
                          {f.name}
                        </option>
                      ))}
                    </select>
                  </Field>
                </div>
              )}
              {tab === "settings" && !inTenant && (
                <SavedTimeField
                  flowId={editing.id}
                  savedMinutes={
                    list.find((f) => f.id === editing.id)?.savedMinutes
                  }
                />
              )}
              {tab === "evaluations" &&
                editing.id &&
                editing.kind === "graph" && (
                  <Evaluations
                    flowId={editing.id}
                    version={editing.version}
                    graph={editing.graph}
                    specs={specMap}
                    workspaceId={workspace ?? ""}
                    canWrite={canWrite}
                    canRun={canRun}
                    dirty={dirty}
                    onOpenRun={(job) => {
                      setTab("graph");
                      setDrawerOpen(true);
                      void showRun(job);
                    }}
                  />
                )}
              {tab === "versions" && editing.id && (
                <FlowVersions
                  flowId={editing.id}
                  version={editing.version}
                  dirty={dirty}
                  onRestored={(f) => {
                    show(f as Flow);
                    setNotice(`Restored as version ${f.version}.`);
                    void load();
                  }}
                  onCompare={
                    editing.kind === "graph"
                      ? (v) => {
                          setTab("graph");
                          setCompare({ from: v, to: editing.version });
                        }
                      : undefined
                  }
                  onError={setError}
                  canRestore={canWrite}
                />
              )}
              {tab === "settings" && editing.kind !== "graph" && def && (
                <div className="form-grid">
                  <Field
                    helpDoc="flows"
                    label="Return early after"
                    hint="The caller gets this step's result as soon as it finishes; the rest of the Flow continues."
                  >
                    <select
                      value={def.value.early_return ?? ""}
                      onChange={(e) =>
                        update((d) =>
                          e.target.value
                            ? (d.value.early_return = e.target.value)
                            : delete d.value.early_return,
                        )
                      }
                    >
                      <option value="">The end of the Flow</option>
                      {def.value.modules.map((s) => (
                        <option key={s.id} value={s.id}>
                          {s.id} {s.summary ? "– " + s.summary : ""}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field
                    helpDoc="flows"
                    label="When a step fails"
                    hint="A failure handler runs with error.message and error.step; its result becomes the run's result."
                  >
                    <select
                      value={def.value.failure_module ? "handler" : ""}
                      onChange={(e) =>
                        update((d) => {
                          if (e.target.value) {
                            const s = newStep("rawscript", "failure");
                            s.value.content =
                              "export function main(message: string, step: string) {\n  return { failed: step, message };\n}\n";
                            s.value.input_transforms = {
                              message: {
                                type: "javascript",
                                expr: "error.message",
                              },
                              step: { type: "javascript", expr: "error.step" },
                            };
                            d.value.failure_module = s;
                          } else delete d.value.failure_module;
                        })
                      }
                    >
                      <option value="">Stop the run</option>
                      <option value="handler">Run a failure handler</option>
                    </select>
                  </Field>
                </div>
              )}
            </fieldset>
            {tab === "runs" && editing?.id && !inTenant && (
              <ItemSchedules
                workspace={workspace}
                target={"flow:" + editing.id}
                canEdit={canWrite}
              />
            )}
            {tab === "runs" && editing.kind === "graph" && (
              <section className="fx-tab" aria-label="Executions">
                <ExecutionsPanel
                  {...panelProps}
                  onCopyElsewhere={
                    !canWrite
                      ? undefined
                      : () => {
                          setTab("graph");
                          setDrawerOpen(true);
                          setCopyRequested(true);
                        }
                  }
                  canvas={
                    run?.kind === "graph" && run.graph ? (
                      <div className="fx-run-canvas bn-run-view">
                        <Builder
                          graph={normalizeGraph(run.graph)}
                          specs={specMap}
                          specList={nodeSpecs}
                          onChange={() => {}}
                          selection={noSelection}
                          onSelection={() => {}}
                          runs={runNodes}
                          readOnly
                        />
                      </div>
                    ) : null
                  }
                />
              </section>
            )}
            {tab === "runs" && editing.kind !== "graph" && (
              <section aria-label="Runs">
                {editing.id && (
                  <TableWrap>
                    <table aria-label="Flow runs">
                      <thead>
                        <tr>
                          <th>Started</th>
                          <th>State</th>
                          <th>Of</th>
                          <th>By</th>
                          <th aria-label="Actions" />
                        </tr>
                      </thead>
                      <tbody>
                        {runs.map((r) => (
                          <tr
                            key={r.jobId}
                            className={run?.jobId === r.jobId ? "active" : ""}
                          >
                            <td>{formatDateTime(r.createdAt)}</td>
                            <td>
                              <Badge tone={tone(r.state)}>
                                {r.skipped ? "skipped" : r.state}
                              </Badge>
                            </td>
                            <td>
                              {r.test ? (
                                <Badge tone="warn">test</Badge>
                              ) : (
                                `version ${r.version}`
                              )}
                            </td>
                            <td>{r.actor}</td>
                            <td>
                              <button
                                type="button"
                                className="link-button"
                                onClick={() => {
                                  setRunNode("");
                                  void showRun(r.jobId);
                                }}
                              >
                                Show
                              </button>
                            </td>
                          </tr>
                        ))}
                        {runs.length === 0 && (
                          <tr>
                            <td colSpan={5} className="muted">
                              This Flow has not run yet.
                            </td>
                          </tr>
                        )}
                      </tbody>
                    </table>
                  </TableWrap>
                )}
                {run && (
                  <div className="flow-run" role="region" aria-label="Run">
                    <p>
                      <Badge tone={tone(run.state)}>
                        {run.skipped ? "skipped" : run.state}
                      </Badge>{" "}
                      {run.test && <Badge tone="warn">test run</Badge>}{" "}
                      <button type="button" onClick={() => setJob(run.jobId)}>
                        View Output
                      </button>
                      {run.currentJob && run.currentJob !== run.jobId && (
                        <>
                          {" · "}
                          <button
                            type="button"
                            onClick={() => setJob(run.currentJob!)}
                          >
                            Latest Execution
                          </button>
                        </>
                      )}
                      {["pending", "running", "waiting"].includes(
                        run.state,
                      ) && (
                        <>
                          {" "}
                          <button
                            type="button"
                            className="link-button danger"
                            onClick={() =>
                              void api<Run>(
                                `/flow-runs/${run.jobId}/cancel`,
                                "POST",
                              )
                                .then(setRun)
                                .catch((e) => setError(message(e)))
                            }
                          >
                            Cancel the Run
                          </button>
                        </>
                      )}
                      {["succeeded", "failed", "cancelled"].includes(
                        run.state,
                      ) &&
                        (run.definition?.value.modules.length ?? 0) > 0 && (
                          <RestartRun
                            run={run}
                            onRestarted={(id) => void showRun(id)}
                            onError={setError}
                          />
                        )}
                    </p>
                    {waitingFor.map((id) => (
                      <Prompt
                        key={id}
                        id={id}
                        onDone={() => void showRun(run.jobId)}
                      />
                    ))}
                    {run.kind === "graph" && run.graph && (
                      <div className="bn-run-view">
                        <Builder
                          graph={normalizeGraph(run.graph)}
                          specs={Object.fromEntries(
                            nodeSpecs.map((s) => [s.type, s]),
                          )}
                          specList={nodeSpecs}
                          onChange={() => {}}
                          selection={noSelection}
                          onSelection={() => {}}
                          runs={runNodes}
                          readOnly
                        />
                        <GraphRunTable nodes={run.nodes ?? []} onJob={setJob} />
                      </div>
                    )}
                    {run.definition && (
                      <div
                        className={
                          "flow-workspace" + (runNode ? " with-panel" : "")
                        }
                      >
                        <FlowGraph
                          flow={normalize(run.definition)}
                          edit={false}
                          selected={runNode ? [runNode] : []}
                          onSelect={(id) =>
                            setRunNode(id === runNode ? "" : id)
                          }
                          runs={runRecords}
                          runtimeLabel={runtimeLabel}
                        />
                        {runNode && (
                          <aside
                            className="flow-step-editor"
                            aria-label={"Run of step " + runNode}
                          >
                            <h3>
                              Step <code>{runNode}</code>
                            </h3>
                            {run.steps.filter((s) => s.id === runNode)
                              .length === 0 && (
                              <p className="muted">This step did not run.</p>
                            )}
                            {run.steps
                              .filter((s) => s.id === runNode)
                              .map((s) => (
                                <div key={s.path} className="flow-step-run">
                                  <p>
                                    <code>{s.path}</code>{" "}
                                    <Badge
                                      tone={
                                        s.state === "mocked"
                                          ? "warn"
                                          : tone(
                                              s.state === "cached"
                                                ? "succeeded"
                                                : s.state,
                                            )
                                      }
                                    >
                                      {s.state}
                                    </Badge>
                                    {s.attempts && s.attempts > 1
                                      ? ` · ${s.attempts} attempts`
                                      : ""}
                                    {s.note ? ` · ${s.note}` : ""}
                                  </p>
                                  {s.error && (
                                    <p className="error">{s.error}</p>
                                  )}
                                  {s.result !== undefined &&
                                    s.result !== null && (
                                      <ResultView result={s.result} />
                                    )}
                                  {(s.jobIds ?? []).map((j, i) => (
                                    <button
                                      key={j}
                                      type="button"
                                      onClick={() => setJob(j)}
                                    >
                                      View Execution{" "}
                                      {(s.jobIds ?? []).length > 1 ? i + 1 : ""}
                                    </button>
                                  ))}
                                </div>
                              ))}
                          </aside>
                        )}
                      </div>
                    )}
                    {run.earlyResult !== null &&
                      run.earlyResult !== undefined && (
                        <section aria-label="Early result">
                          <h4>Returned Early</h4>
                          <ResultView result={run.earlyResult} />
                        </section>
                      )}
                    {run.result !== null && run.result !== undefined && (
                      <section aria-label="Run result">
                        <h4>Result</h4>
                        <ResultView result={run.result} />
                      </section>
                    )}
                  </div>
                )}
              </section>
            )}
            <div className="form-actions wrap">
              {notice && (
                <span className="success" role="status">
                  {notice}
                </span>
              )}
              {canWrite && editing.id && (
                <button
                  type="button"
                  className="danger"
                  onClick={() => setDialog("delete")}
                >
                  <Trash2 size={16} /> Delete
                </button>
              )}
              {canWrite && editing.kind !== "graph" && (
                <button type="button" onClick={() => setDialog("import")}>
                  <Upload size={16} /> Import
                </button>
              )}
              {editing.id && editing.kind === "graph" && (
                <button
                  type="button"
                  onClick={() => {
                    // The server names the file; a link starts the download.
                    const a = document.createElement("a");
                    a.href = `/api/flows/${editing.id}/graph`;
                    a.download = "";
                    a.click();
                  }}
                >
                  <Download size={16} /> Export JSON
                </button>
              )}
              {canCreate &&
                !inTenant &&
                editing.kind === "graph" &&
                editing.graph.nodes.length > 0 && (
                  <button
                    type="button"
                    onClick={() => setDialog("saveTemplate")}
                  >
                    <BookmarkPlus size={16} /> Save as Template
                  </button>
                )}
              {editing.id && editing.kind !== "graph" && (
                <>
                  {(["yaml", "json"] as const).map((format) => (
                    <button
                      key={format}
                      type="button"
                      onClick={() => {
                        // The server names the file; a link starts the download.
                        const a = document.createElement("a");
                        a.href = `/api/flows/${editing.id}/openflow${format === "yaml" ? "?format=yaml" : ""}`;
                        a.download = "";
                        a.click();
                      }}
                    >
                      <Download size={16} /> Export {format.toUpperCase()}
                    </button>
                  ))}
                </>
              )}
              {editing.id && !inTenant && (
                <button
                  type="button"
                  onClick={() =>
                    (location.hash = makeHash("flow", editing.id!))
                  }
                >
                  <MessageSquarePlus size={16} /> Make a Chat Command
                </button>
              )}
              {canWrite && (
                <>
                  <button type="button" onClick={() => openRunDialog("test")}>
                    <FlaskConical size={16} /> Test
                  </button>
                  {editing.id &&
                    editing.kind === "graph" &&
                    dirty &&
                    !compare && (
                      <button
                        type="button"
                        onClick={() => {
                          setTab("graph");
                          setCompare({ from: editing.version, to: "draft" });
                        }}
                      >
                        <GitCompare size={16} /> Review Changes
                      </button>
                    )}
                  <button className="primary">
                    <Save size={16} /> {editing.id ? "Save" : "Create"}
                  </button>
                </>
              )}
              {canRun && editing.id && (
                <button type="button" onClick={() => openRunDialog("run")}>
                  <Play size={16} /> Run
                </button>
              )}
            </div>
          </form>
        )}
      </div>
      {insertAt && (
        <Modal title="Add a Step" onClose={() => setInsertAt(null)}>
          <div className="flow-step-types">
            {(Object.keys(typeLabels) as StepType[]).map((t) => (
              <button key={t} type="button" onClick={() => insert(t)}>
                {typeLabels[t]}
              </button>
            ))}
            <button type="button" onClick={() => insert("approval")}>
              Approval
            </button>
          </div>
        </Modal>
      )}
      {(dialog === "test" || dialog === "run") && editing && (
        <Modal
          title={
            target
              ? "Run to " +
                (editing.graph.nodes.find((n) => n.id === target)?.name ??
                  target)
              : (dialog === "test" ? "Test " : "Run ") +
                (editing.name || "the Flow")
          }
          onClose={() => (setDialog(null), setTarget(""))}
        >
          <form onSubmit={start}>
            <SchemaForm
              schema={schemaOf(editing)}
              value={values}
              onChange={setValues}
            />
            <p className="muted small">
              {dialog === "test"
                ? "Runs the editor's version without saving it. Mocked steps return their pinned results."
                : `Runs version ${editing.version}. Steps run with your permissions.`}
            </p>
            <div className="form-actions">
              <button type="button" onClick={() => setDialog(null)}>
                Cancel
              </button>
              <button className="primary">
                {dialog === "test" ? (
                  <FlaskConical size={16} />
                ) : (
                  <Play size={16} />
                )}{" "}
                {dialog === "test" ? "Test" : "Run"}
              </button>
            </div>
          </form>
        </Modal>
      )}
      {dialog === "templates" && (
        <TemplateGallery
          workspace={workspace}
          specs={specMap}
          specList={nodeSpecs}
          canSave={canCreate}
          onUse={applyTemplate}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog === "importNew" && (
        <ImportDialog
          workspace={workspace}
          onOpenFlow={(text) => {
            startNew("openflow");
            setDialog(null);
            void importFlow(text);
          }}
          onOpenGraph={openImported}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog === "saveNote" && editing && (
        <Modal title="Save with Note" onClose={() => setDialog(null)}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setDialog(null);
              void save(null, saveNote);
            }}
          >
            <Field
              helpDoc="flows"
              label="Note"
              hint="Kept with the version, in its history and when comparing versions."
            >
              <textarea
                rows={3}
                maxLength={500}
                autoFocus
                value={saveNote}
                onChange={(e) => setSaveNote(e.target.value)}
              />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={() => setDialog(null)}>
                Cancel
              </button>
              <button type="submit" className="primary">
                <Save size={16} /> Save
              </button>
            </div>
          </form>
        </Modal>
      )}
      {dialog === "saveTemplate" && editing?.kind === "graph" && (
        <SaveTemplateDialog
          workspace={workspace}
          graph={editing.graph}
          name={editing.name}
          description={editing.description}
          onClose={() => setDialog(null)}
          onSaved={(t) => {
            setDialog(null);
            setNotice(`Saved ${t.name} to the workspace's template library.`);
          }}
        />
      )}
      {dialog === "import" && (
        <Modal
          title="Import an OpenFlow Document"
          onClose={() => setDialog(null)}
        >
          <Field
            helpDoc="flows"
            label="OpenFlow (JSON or YAML)"
            hint="Replaces the editor's steps; save to keep them."
          >
            <textarea
              className="actions-arguments"
              rows={12}
              value={importText}
              onChange={(e) => setImportText(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <button type="button" onClick={() => setDialog(null)}>
              Cancel
            </button>
            <Button
              busyLabel="Importing…"
              type="button"
              className="primary"
              disabled={!importText.trim()}
              onClick={() => importFlow()}
            >
              <Upload size={16} /> Import
            </Button>
          </div>
        </Modal>
      )}
      {dialog === "delete" && editing?.id && (
        <Modal title={"Delete " + editing.name} onClose={() => setDialog(null)}>
          <p>
            {inTenant
              ? "The Flow, its versions, schedules and webhook addresses are deleted. This cannot be undone."
              : "The Flow moves to its workspace's trash; its runs remain in Executions."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setDialog(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="danger"
              onClick={() =>
                void act(async () => {
                  await api("/flows/" + editing.id, "DELETE", {
                    version: editing.version,
                  });
                  setDialog(null);
                  setEditing(null);
                  await load();
                })
              }
            >
              <Trash2 size={16} /> Delete
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
