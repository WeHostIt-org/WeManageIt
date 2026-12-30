import { LoadingPlaceholder } from "../../../components/Skeleton";
import {
  Fragment,
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type DragEvent,
  type ReactNode,
} from "react";
import { InTenant } from "../../../lib/in-tenant";
import { WebhookAddress } from "./WebhookAddress";
import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Maximize2,
  Minimize2,
  Paperclip,
  Pin,
  Play,
  Trash2,
  X,
} from "lucide-react";
import { api, message } from "../../../lib/api";
import { wikiHash } from "../../../lib/wiki";
import { CredentialPicker } from "../../connections/Credentials";
import {
  AGENT,
  docsSlug,
  handleLabel,
  shownParams as paramsShown,
  toggleOption,
  withTestMode,
  ports,
  renameProblem,
  type Graph,
  type GraphNode,
  type NodeRun,
  type NodeSettings,
  type Choice,
  type NodeSpec,
  type ParamSpec,
} from "./graph";
import { NeverBanNotice } from "./NeverBanNotice";
import { NodeIcon } from "./icons";
import { AISections } from "./AINodeDetails";
import { LibrarySelect, libraryParam } from "../../agentlib/library";
import { SaveToLibrary } from "../../agentlib/SaveToLibrary";
import { ScheduleSettings } from "./ScheduleSettings";
import { SCHEDULE } from "./schedule";
import { FixWithAI } from "./AIBuild";
import { COUNTED_TYPES, itemsUsage } from "./proposal";
import {
  ConnectionPicker,
  HookInfo,
  LoadedOptions,
  OperationPicker,
  type LoadAt,
} from "./PluginParams";
import {
  checkPinned,
  columns,
  fieldExpression,
  filesOf,
  fixedToExpression,
  insertAt,
  isExpression,
  preview,
  schema,
  template,
  valueAt,
  type FieldNode,
  type Item,
} from "./items";
import FilesView from "./FilesView";
import { ListenButton, ListenCard } from "./TestListen";
import { LISTENING_TYPES } from "./listen";
import { CURL_TYPE, ImportCurl } from "./CurlImport";
import { tabKeys } from "../../../components/workspace";
import { formatDateTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

type Named = { id: string; name: string };

// FieldPeers maps a field's element ID to the people co-editing the Flow
// who are typing in it.
export const FieldPeers = createContext<
  Record<string, { name: string; color: string }[]>
>({});

export type DetailsTab = "input" | "settings" | "output";
type View = "schema" | "table" | "json" | "files";

// ShownRun is the run the Builder is showing, whose items the details
// show.
export type ShownRun = {
  jobId: string;
  currentJob?: string;
  state: string;
  test: boolean;
  createdAt: string;
  nodes?: NodeRun[];
};

// runOutput reads a node's output items from a run, to pin them: up to
// the pin limit, from one output.
export async function runOutput(
  job: string,
  nodeId: string,
  handle: string,
): Promise<Item[]> {
  const all: Item[] = [];
  for (;;) {
    const r = await api<{ total: number; items: Item[] }>(
      `/flow-runs/${job}/nodes/${encodeURIComponent(nodeId)}?side=output&handle=${encodeURIComponent(handle)}&limit=500&offset=${all.length}`,
    );
    all.push(...(r.items ?? []));
    if (!r.items?.length || all.length >= r.total || all.length >= PIN_LIMIT)
      break;
  }
  return all.slice(0, PIN_LIMIT);
}

// The drag data a field carries: the expression it reads.
export const FIELD_TYPE = "application/x-wmi-expression";
const PAGE = 50;
const PIN_LIMIT = 10000;
const active = (s?: string) =>
  s === "pending" || s === "running" || s === "waiting";

// NodeDetails shows and edits one node: the items it got, its settings,
// and the items it gave, in a docked panel with tabs or expanded into
// three columns.
export default function NodeDetails({
  graph,
  node,
  spec,
  specs,
  actions,
  flows,
  workspaceId,
  flowId,
  run,
  tab,
  onTab,
  expanded,
  onExpand,
  onChange,
  onGraph,
  onDelete,
  onClose,
  onRun,
  onOpenRun,
  flowName,
  readOnly = false,
  change,
  dirty = false,
  onSaveFirst,
}: {
  graph: Graph;
  node: GraphNode;
  spec?: NodeSpec;
  specs: Record<string, NodeSpec>;
  actions: Named[];
  flows: Named[];
  workspaceId: string;
  flowId?: string;
  run?: ShownRun;
  tab: DetailsTab | null;
  onTab: (t: DetailsTab) => void;
  expanded: boolean;
  onExpand: (e: boolean) => void;
  onChange: (n: GraphNode, key?: string) => void;
  onGraph: (g: Graph, key?: string) => void;
  onDelete: () => void;
  onClose: () => void;
  onRun?: (mode: "node" | "to") => void;
  onOpenRun?: () => void;
  flowName?: string;
  // readOnly shows the node without its editing controls, for people
  // who may read or run the Flow but not change it.
  readOnly?: boolean;
  // change: the node changed since the shown run, or comes after one that
  // did; Run This Node runs those again.
  change?: "changed" | "stale";
  // dirty: the editor has unsaved changes; onSaveFirst saves them, for
  // listening on the saved route, and gives the Flow's ID.
  dirty?: boolean;
  onSaveFirst?: () => Promise<string | undefined>;
}) {
  const job = run ? run.currentJob || run.jobId : "";
  const recordOf = (id: string) =>
    run?.nodes?.filter((r) => r.path === id).at(-1);
  const record = recordOf(node.id);
  const pinned = graph.pinData?.[node.id] as Item[] | undefined;
  const sources = useSources(graph, node, specs);
  const hasData = !!record || sources.some((s) => !!recordOf(s.nodeId));
  const shown: DetailsTab = tab ?? (hasData ? "input" : "settings");
  const [menu, setMenu] = useState(false);
  const running = active(run?.state);

  useEffect(() => {
    if (!expanded) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onExpand(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [expanded]);

  const run1 = (mode: "node" | "to") => {
    setMenu(false);
    onRun?.(mode);
  };
  const input = (
    <InputPane
      key={"in" + node.id}
      graph={graph}
      node={node}
      sources={sources}
      job={job}
      flowId={flowId}
      recordOf={recordOf}
      onRunTo={onRun ? () => run1("to") : undefined}
    />
  );
  const settings = (
    <fieldset className="nd-readonly" disabled={readOnly}>
      <SettingsPane
        key={"set" + node.id}
        graph={graph}
        node={node}
        spec={spec}
        actions={actions}
        flows={flows}
        workspaceId={workspaceId}
        flowId={flowId}
        job={job}
        specs={specs}
        readOnly={readOnly}
        onChange={onChange}
        onDelete={onDelete}
      />
    </fieldset>
  );
  const output = (
    <OutputPane
      key={"out" + node.id}
      graph={graph}
      node={node}
      spec={spec}
      job={job}
      flowId={flowId}
      record={record}
      pinned={pinned}
      onGraph={readOnly ? () => {} : onGraph}
    />
  );
  const runButton = onRun && (
    <div className="split-button nd-run">
      <button
        type="button"
        className="primary"
        disabled={running}
        title="Run this node, reusing the shown run's results for unchanged nodes before it (Shift Enter)"
        onClick={() => run1("node")}
      >
        <Play size={15} /> {running ? "Running" : "Run This Node"}
      </button>
      <button
        type="button"
        className="primary"
        aria-label="More ways to run"
        aria-haspopup="menu"
        aria-expanded={menu}
        disabled={running}
        onClick={() => setMenu((m) => !m)}
      >
        <ChevronDown size={15} />
      </button>
      {menu && (
        <div className="split-menu" role="menu">
          <button role="menuitem" onClick={() => run1("node")}>
            <strong>Run This Node</strong>
            <HelpTip as="small" doc="flows.builder">
              Reuses the shown run's results; only this node, the nodes changed
              since, and the ones after them run.
            </HelpTip>
          </button>
          <button role="menuitem" onClick={() => run1("to")}>
            <strong>Run to Here</strong>
            <HelpTip as="small" doc="flows.builder">
              Runs everything from the trigger up to and including this node
              again.
            </HelpTip>
          </button>
        </div>
      )}
    </div>
  );
  // Webhook and Form nodes listen for a test event (TestListen.tsx).
  const inTenant = useContext(InTenant);
  const listens = !inTenant && LISTENING_TYPES.includes(node.type);
  const listenButton = listens && !readOnly && (
    <ListenButton
      flowId={flowId}
      node={node}
      dirty={dirty}
      onSaveFirst={onSaveFirst}
    />
  );
  const changeTag = change && (
    <span
      className={"bn-change-tag inline " + change}
      title={
        change === "changed"
          ? "Changed since the shown run"
          : "After a node that changed since the shown run"
      }
    >
      {change === "changed" ? "Changed" : "Stale"}
    </span>
  );
  // A node that failed can ask a model for a fix.
  const fixer = !inTenant && !readOnly && record?.state === "failed" && (
    <FixWithAI
      graph={graph}
      node={node}
      specs={specs}
      workspaceId={workspaceId}
      flowId={flowId}
      flowName={flowName}
      error={record.error ?? ""}
      job={job}
      onApply={(n) => onChange(n, "ai-fix")}
    />
  );
  const head = (
    <>
      <header className="bn-panel-head">
        <NodeIcon type={node.type} group={spec?.group} icon={spec?.icon} />
        <span>
          <strong>{node.name}</strong>
          <small>
            {spec?.title ?? "Unknown node type"} · <code>{node.id}</code>
          </small>
        </span>
        {expanded && runButton}
        <button
          type="button"
          className="icon-button"
          aria-label={
            expanded ? "Collapse node details" : "Expand node details"
          }
          title={expanded ? "Collapse (Esc)" : "Expand (Enter on the canvas)"}
          onClick={() => onExpand(!expanded)}
        >
          {expanded ? <Minimize2 size={17} /> : <Maximize2 size={17} />}
        </button>
        <button
          type="button"
          className="icon-button"
          aria-label="Close node details"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </header>
      {!expanded && (
        <div className="nd-actions">
          {runButton}
          {listenButton}
          <Status record={record} pinned={pinned} node={node} spec={spec} />
          {changeTag}
        </div>
      )}
      {expanded && listenButton && (
        <div className="nd-actions">
          {listenButton}
          {changeTag}
        </div>
      )}
      {listens && <ListenCard flowId={flowId} node={node} />}
      {run && (
        <p className="nd-source muted small">
          {run.test ? "Test run" : "Run"} · {ago(run.createdAt)}
          {running ? " · running" : ""}
          {onOpenRun && (
            <>
              {" · "}
              <button type="button" className="nd-link" onClick={onOpenRun}>
                Open Execution
              </button>
            </>
          )}
        </p>
      )}
      {fixer}
    </>
  );
  if (expanded)
    return (
      <section
        className="nd-wide"
        role="dialog"
        aria-label={"Node details: " + node.name}
      >
        {head}
        <div className="nd-columns">
          <div className="nd-col">
            <h3 className="nd-col-head">Input</h3>
            {input}
          </div>
          <div className="nd-col">
            <h3 className="nd-col-head">Settings</h3>
            {settings}
          </div>
          <div className="nd-col">
            <h3 className="nd-col-head">
              Output
              <Status record={record} pinned={pinned} node={node} spec={spec} />
            </h3>
            {output}
          </div>
        </div>
      </section>
    );
  return (
    <aside className="bn-panel nd-panel" aria-label={"Node " + node.name}>
      {head}
      <Tabs shown={shown} onTab={onTab} />
      <div className="nd-pane">
        {shown === "input" && input}
        {shown === "settings" && settings}
        {shown === "output" && output}
      </div>
    </aside>
  );
}

// Tabs switch panes; dragging a field over Settings opens it, so a
// field can be dropped on a parameter.
function Tabs({
  shown,
  onTab,
}: {
  shown: DetailsTab;
  onTab: (t: DetailsTab) => void;
}) {
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const [hover, setHover] = useState<DetailsTab | "">("");
  return (
    <div className="nd-tabs" role="tablist" aria-label="Node details">
      {(
        [
          ["input", "Input"],
          ["settings", "Settings"],
          ["output", "Output"],
        ] as [DetailsTab, string][]
      ).map(([id, label]) => (
        <button
          key={id}
          type="button"
          role="tab"
          aria-selected={shown === id}
          tabIndex={shown === id ? 0 : -1}
          onKeyDown={tabKeys}
          className={
            (shown === id ? "active" : "") + (hover === id ? " drop" : "")
          }
          onClick={() => onTab(id)}
          onDragEnter={(e) => {
            if (!e.dataTransfer.types.includes(FIELD_TYPE)) return;
            setHover(id);
            clearTimeout(timer.current);
            timer.current = setTimeout(() => onTab(id), 500);
          }}
          onDragOver={(e) => {
            if (e.dataTransfer.types.includes(FIELD_TYPE)) e.preventDefault();
          }}
          onDragLeave={() => {
            setHover("");
            clearTimeout(timer.current);
          }}
          onDrop={() => {
            setHover("");
            clearTimeout(timer.current);
          }}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

function Status({
  record,
  pinned,
  node,
  spec,
}: {
  record?: NodeRun;
  pinned?: Item[];
  node: GraphNode;
  spec?: NodeSpec;
}) {
  if (!record && pinned)
    return (
      <span className="nd-pill pinned">Pinned · {count(pinned.length)}</span>
    );
  if (!record) return null;
  const outs = ports(node, spec).outputs;
  const counts = record.outputCounts ?? [];
  let text: string;
  if (record.state === "succeeded" || record.state === "pinned") {
    const parts =
      outs.length > 1
        ? [
            `${record.inputCounts?.[0] ?? 0} in`,
            ...outs.map(
              (h, i) =>
                `${counts[i] ?? 0} ${handleName(node, h).toLowerCase()}`,
            ),
          ]
        : [count(counts[0] ?? 0)];
    text =
      (record.state === "pinned" ? "Pinned · " : "") +
      parts.join(" · ") +
      (record.durationMs !== undefined && record.state !== "pinned"
        ? ` · ${duration(record.durationMs)}`
        : "");
  } else {
    text =
      title(record.state) +
      (record.durationMs !== undefined
        ? ` · ${duration(record.durationMs)}`
        : "");
  }
  return (
    <span className={"nd-pill " + record.state} title={record.error}>
      {text}
    </span>
  );
}

// ---- data ----

// Source is where a node's input comes from: a parent on an edge, or an
// earlier node expressions can name.
type Source = {
  key: string;
  nodeId: string;
  name: string;
  handle: string;
  label: string;
  // main is the node's first input, which $json reads.
  main: boolean;
  direct: boolean;
};

function useSources(
  graph: Graph,
  node: GraphNode,
  specs: Record<string, NodeSpec>,
): Source[] {
  return useMemo(() => {
    const byId = new Map(graph.nodes.map((n) => [n.id, n]));
    const ins = ports(node, specs[node.type]).inputs;
    const out: Source[] = [];
    for (const e of graph.edges.filter((e) => e.target === node.id)) {
      const p = byId.get(e.source);
      if (!p) continue;
      const outs = ports(p, specs[p.type]).outputs;
      const handle = e.sourceHandle || outs[0] || "main";
      const hl = handleLabel(p, handle);
      const inIndex = Math.max(0, ins.indexOf(e.targetHandle || ins[0]));
      out.push({
        key: e.id,
        nodeId: p.id,
        name: p.name,
        handle,
        label:
          p.name +
          (hl ? ` (${hl})` : "") +
          (ins.length > 1 ? ` → Input ${inIndex + 1}` : ""),
        main: inIndex === 0,
        direct: true,
      });
    }
    // Earlier nodes, nearest first.
    const seen = new Set([node.id, ...out.map((s) => s.nodeId)]);
    let frontier = out.map((s) => s.nodeId);
    while (frontier.length) {
      const next: string[] = [];
      for (const id of frontier)
        for (const e of graph.edges.filter((e) => e.target === id)) {
          if (seen.has(e.source)) continue;
          seen.add(e.source);
          const p = byId.get(e.source);
          if (!p) continue;
          next.push(p.id);
          const outs = ports(p, specs[p.type]).outputs;
          out.push({
            key: "up:" + p.id,
            nodeId: p.id,
            name: p.name,
            handle: outs[0] || "main",
            label: p.name,
            main: false,
            direct: false,
          });
        }
      frontier = next;
    }
    return out;
  }, [graph.nodes, graph.edges, node, specs]);
}

type Page = { total: number; items: Item[]; error: string; loading: boolean };

// useItems pages through one node's items in a run; version changes
// when the node's record does, which fetches again.
function useItems(
  job: string,
  path: string,
  handle: string,
  version: string,
  limit: number,
  side: "input" | "output" = "output",
): Page {
  const [page, setPage] = useState<Page>({
    total: 0,
    items: [],
    error: "",
    loading: false,
  });
  useEffect(() => {
    if (!job || !path) {
      setPage({ total: 0, items: [], error: "", loading: false });
      return;
    }
    let live = true;
    setPage((p) => ({ ...p, loading: true }));
    api<{ total: number; items: Item[] }>(
      `/flow-runs/${job}/nodes/${encodeURIComponent(path)}?side=${side}&handle=${encodeURIComponent(handle)}&limit=${limit}`,
    )
      .then((r) => {
        if (live)
          setPage({
            total: r.total,
            items: r.items ?? [],
            error: "",
            loading: false,
          });
      })
      .catch((e) => {
        if (live)
          setPage({ total: 0, items: [], error: message(e), loading: false });
      });
    return () => {
      live = false;
    };
  }, [job, path, handle, version, limit, side]);
  return page;
}

const recordKey = (r?: NodeRun) =>
  r ? [r.state, ...(r.outputCounts ?? [])].join(",") : "";

// ---- input ----

function InputPane({
  graph,
  node,
  sources,
  job,
  flowId,
  recordOf,
  onRunTo,
}: {
  graph: Graph;
  node: GraphNode;
  sources: Source[];
  job: string;
  flowId?: string;
  recordOf: (id: string) => NodeRun | undefined;
  onRunTo?: () => void;
}) {
  const [key, setKey] = useState("");
  const source = sources.find((s) => s.key === key) ?? sources[0];
  const rec = source ? recordOf(source.nodeId) : undefined;
  const pinnedItems = source
    ? (graph.pinData?.[source.nodeId] as Item[] | undefined)
    : undefined;
  if (!sources.length)
    return (
      <div className="nd-empty">
        <strong>No input</strong>
        <span>
          This node starts the Flow, or nothing is connected to it yet.
        </span>
      </div>
    );
  return (
    <div className="nd-items">
      <label className="nd-from">
        <span className="muted small">From</span>
        <select value={source.key} onChange={(e) => setKey(e.target.value)}>
          {sources.some((s) => s.direct) && (
            <optgroup label="Connected">
              {sources
                .filter((s) => s.direct)
                .map((s) => (
                  <option key={s.key} value={s.key}>
                    {s.label}
                  </option>
                ))}
            </optgroup>
          )}
          {sources.some((s) => !s.direct) && (
            <optgroup label="Earlier nodes">
              {sources
                .filter((s) => !s.direct)
                .map((s) => (
                  <option key={s.key} value={s.key}>
                    {s.label}
                  </option>
                ))}
            </optgroup>
          )}
        </select>
      </label>
      <ItemsView
        key={source.key}
        job={rec ? job : ""}
        path={source.nodeId}
        handle={source.handle}
        version={recordKey(rec)}
        fallback={rec ? undefined : pinnedItems}
        flowId={flowId}
        source={source.main ? undefined : source.name}
        draggable
        empty={
          <div className="nd-empty">
            <strong>No input data yet</strong>
            <span>Run the nodes before this one to see the items it gets.</span>
            {onRunTo && (
              <button type="button" className="primary" onClick={onRunTo}>
                <Play size={15} /> Run to Here
              </button>
            )}
          </div>
        }
        hint={
          "Drag a field onto a parameter to map it" +
          (source.main
            ? "."
            : `; it reads ${source.name}'s item with $("${source.name}").`)
        }
      />
    </div>
  );
}

// ItemsView shows a node's items as a schema tree, a table or JSON.
export function ItemsView({
  job,
  path,
  handle,
  side,
  initialView = "schema",
  version,
  fallback,
  flowId,
  source,
  draggable = false,
  empty,
  hint,
  actions,
  counted = false,
}: {
  job: string;
  path: string;
  handle: string;
  // side is output (the default) or input, gathered from earlier nodes.
  side?: "input" | "output";
  initialView?: "schema" | "table" | "json";
  version: string;
  // fallback items show when the run has none (pinned data).
  fallback?: Item[];
  // flowId serves the fallback items' files (pinned files).
  flowId?: string;
  source?: string;
  draggable?: boolean;
  empty: ReactNode;
  hint?: string;
  actions?: ReactNode;
  // counted items carry what their AI requests used: show it.
  counted?: boolean;
}) {
  const [view, setView] = useState<View>(initialView);
  const [limit, setLimit] = useState(PAGE);
  const [index, setIndex] = useState(0);
  const page = useItems(job, path, handle, version, limit, side);
  const items = job ? page.items : (fallback ?? []);
  const total = job ? page.total : items.length;
  const files = useMemo(() => filesOf(items), [items]);
  useEffect(() => {
    if (index >= Math.max(1, items.length)) setIndex(0);
  }, [items.length]);
  useEffect(() => {
    if (view === "files" && !files.length) setView("schema");
  }, [files.length]);
  const views: [View, string][] = [
    ["schema", "Schema"],
    ["table", "Table"],
    ["json", "JSON"],
  ];
  if (files.length) views.push(["files", `Files · ${files.length}`]);
  const bar = (
    <div className="nd-bar">
      <div className="seg" role="group" aria-label="Item view">
        {views.map(([id, label]) => (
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
      {actions}
    </div>
  );
  if (job && page.error) return <p className="error small">{page.error}</p>;
  if (!items.length)
    return (
      <>
        {(job || fallback) && bar}
        {job && page.loading ? (
          <LoadingPlaceholder label="Loading items…" kind="dialog" />
        ) : job || fallback ? (
          <p className="muted small">No items.</p>
        ) : (
          empty
        )}
      </>
    );
  const used = counted ? itemsUsage(items) : "";
  return (
    <>
      {bar}
      {used && <p className="nd-used muted small">{used}</p>}
      {view === "schema" && (
        <>
          <div className="nd-stepper muted small">
            <span>Item</span>
            <button
              type="button"
              className="icon-button"
              aria-label="Previous item"
              disabled={index === 0}
              onClick={() => setIndex((i) => i - 1)}
            >
              <ChevronLeft size={15} />
            </button>
            <span aria-live="polite">
              {index + 1} of {total}
            </span>
            <button
              type="button"
              className="icon-button"
              aria-label="Next item"
              disabled={index >= items.length - 1}
              onClick={() => setIndex((i) => i + 1)}
            >
              <ChevronRight size={15} />
            </button>
          </div>
          <SchemaTree
            fields={schema(items, index)}
            source={source}
            draggable={draggable}
          />
          <FileChips
            files={files.filter((f) => f.item === index)}
            onOpen={() => setView("files")}
          />
        </>
      )}
      {view === "table" && (
        <ItemTable
          items={items}
          source={source}
          draggable={draggable}
          onFiles={files.length ? () => setView("files") : undefined}
        />
      )}
      {view === "files" && (
        <FilesView files={files} at={job ? { job } : { flowId }} />
      )}
      {view === "json" && (
        <pre className="nd-json" tabIndex={0} aria-label="Items as JSON">
          {JSON.stringify(items, null, 2)}
        </pre>
      )}
      {job && items.length < total && (
        <button
          type="button"
          className="nd-more"
          onClick={() => setLimit((l) => Math.min(500, l + 150))}
          disabled={limit >= 500}
        >
          {limit >= 500
            ? `Showing ${items.length} of ${total} items`
            : `Load More (${items.length} of ${total})`}
        </button>
      )}
      {hint && draggable && (
        <HelpTip doc="flows.builder" className="hint">
          {hint}
        </HelpTip>
      )}
    </>
  );
}

function dragField(e: DragEvent, expr: string) {
  e.dataTransfer.setData(FIELD_TYPE, expr);
  e.dataTransfer.setData("text/plain", template(expr));
  e.dataTransfer.effectAllowed = "copy";
}

function SchemaTree({
  fields,
  source,
  draggable,
}: {
  fields: FieldNode[];
  source?: string;
  draggable: boolean;
}) {
  const [copied, setCopied] = useState("");
  if (!fields.length)
    return <p className="muted small">The items are empty.</p>;
  return (
    <ul className="nd-tree" aria-label="Fields">
      {fields.map((f) => {
        const expr = fieldExpression(f.access, source);
        return (
          <li
            key={f.path}
            style={{ paddingLeft: 6 + f.depth * 14 }}
            draggable={draggable}
            tabIndex={draggable ? 0 : undefined}
            title={draggable ? template(expr) : undefined}
            onDragStart={(e) => dragField(e, expr)}
            onKeyDown={(e) => {
              if (e.key !== "Enter" || !draggable) return;
              e.preventDefault();
              void navigator.clipboard
                ?.writeText(template(expr))
                .then(() => setCopied(f.path))
                .catch(() => undefined);
            }}
          >
            <span className="k">{f.key}</span>
            <span className="ty">{f.type}</span>
            {"value" in f && f.type !== "object" && f.type !== "array" && (
              <span className="v">{preview(f.value)}</span>
            )}
            {copied === f.path && <span className="muted small">Copied</span>}
          </li>
        );
      })}
    </ul>
  );
}

// FileChips are an item's files, under its fields; one opens the Files view.
function FileChips({
  files,
  onOpen,
}: {
  files: ReturnType<typeof filesOf>;
  onOpen: () => void;
}) {
  if (!files.length) return null;
  return (
    <div className="nd-chips" aria-label="The item's files">
      <span className="muted small">Files</span>
      {files.map((f) => (
        <button
          key={f.name}
          type="button"
          className="nd-chip"
          title={`binary.${f.name}: ${f.ref.mimeType}`}
          onClick={onOpen}
        >
          <Paperclip size={12} aria-hidden="true" />
          {f.name} · {f.ref.fileName || "file"}
        </button>
      ))}
    </div>
  );
}

function ItemTable({
  items,
  source,
  draggable,
  onFiles,
}: {
  items: Item[];
  source?: string;
  draggable: boolean;
  onFiles?: () => void;
}) {
  const { shown, more } = columns(items);
  return (
    <div className="nd-table">
      <table>
        <thead>
          <tr>
            <th>#</th>
            {shown.map((c) => (
              <th
                key={c.path}
                draggable={draggable}
                onDragStart={(e) =>
                  dragField(e, fieldExpression(c.access, source))
                }
                title={
                  draggable
                    ? template(fieldExpression(c.access, source))
                    : undefined
                }
              >
                {c.path}
              </th>
            ))}
            {more > 0 && <th className="muted">+ {more} more</th>}
            {onFiles && <th>Files</th>}
          </tr>
        </thead>
        <tbody>
          {items.map((it, i) => (
            <tr key={i}>
              <td className="muted">{i + 1}</td>
              {shown.map((c) => (
                <td key={c.path}>{cell(valueAt(it.json, c.access))}</td>
              ))}
              {more > 0 && <td />}
              {onFiles && (
                <td>
                  {Object.keys(it.binary ?? {}).map((name) => (
                    <button
                      key={name}
                      type="button"
                      className="nd-chip"
                      onClick={onFiles}
                    >
                      <Paperclip size={12} aria-hidden="true" />
                      {name}
                    </button>
                  ))}
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const cell = (v: unknown) => (v === undefined ? "" : preview(v, 60));

// ---- output ----

function OutputPane({
  graph,
  node,
  spec,
  job,
  flowId,
  record,
  pinned,
  onGraph,
}: {
  graph: Graph;
  node: GraphNode;
  spec?: NodeSpec;
  job: string;
  flowId?: string;
  record?: NodeRun;
  pinned?: Item[];
  onGraph: (g: Graph, key?: string) => void;
}) {
  const outs = ports(node, spec).outputs;
  const [handle, setHandle] = useState(outs[0] ?? "main");
  const [editing, setEditing] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const h = outs.includes(handle) ? handle : (outs[0] ?? "main");
  const counts = record?.outputCounts ?? [];

  function setPins(items: Item[] | undefined) {
    const pinData = { ...(graph.pinData ?? {}) };
    if (items) pinData[node.id] = items;
    else delete pinData[node.id];
    onGraph(
      {
        ...graph,
        pinData: Object.keys(pinData).length ? pinData : undefined,
      },
      "pin:" + node.id,
    );
  }
  async function pin() {
    setBusy(true);
    setError("");
    try {
      setPins(await runOutput(job, node.id, outs[0] ?? "main"));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  if (editing !== null)
    return (
      <div className="nd-items">
        <label className="field">
          <span>Pinned items (JSON)</span>
          <textarea
            className="mono nd-pin-text"
            spellCheck={false}
            rows={14}
            value={editing}
            aria-invalid={!!error}
            onChange={(e) => {
              setEditing(e.target.value);
              setError("");
            }}
          />
          <small>A list of items. Plain objects become each item's json.</small>
        </label>
        {error && (
          <p className="error small" role="alert">
            {error}
          </p>
        )}
        <div className="form-actions start">
          <button
            type="button"
            className="primary"
            onClick={() => {
              const r = checkPinned(editing, PIN_LIMIT);
              if ("error" in r) return setError(r.error);
              setPins(r.items);
              setEditing(null);
            }}
          >
            Save Pinned Data
          </button>
          <button
            type="button"
            onClick={() => (setEditing(null), setError(""))}
          >
            Cancel
          </button>
        </div>
      </div>
    );

  const pinButton = !pinned && record && (
    <button
      type="button"
      className="nd-pin"
      disabled={busy || !job}
      title={
        outs.length > 1
          ? `Pins the ${handleName(node, outs[0])} output; pinned items always leave by it`
          : "Test runs use these items instead of running the node"
      }
      onClick={() => void pin()}
    >
      <Pin size={14} /> {busy ? "Pinning…" : "Pin Data"}
    </button>
  );
  return (
    <div className="nd-items">
      {pinned && (
        <div className="nd-banner">
          <span>
            <strong>Pinned data.</strong> Test runs use{" "}
            {pinned.length === 1
              ? "this item"
              : `these ${count(pinned.length)}`}{" "}
            instead of running the node. Production runs ignore{" "}
            {pinned.length === 1 ? "it" : "them"}.
          </span>
          <span className="nd-banner-actions">
            <button
              type="button"
              onClick={() => setEditing(JSON.stringify(pinned, null, 2))}
            >
              Edit
            </button>
            <button type="button" onClick={() => setPins(undefined)}>
              Unpin
            </button>
          </span>
        </div>
      )}
      {!pinned && outs.length > 1 && (
        <div className="seg nd-handles" role="group" aria-label="Output">
          {outs.map((o, i) => (
            <button
              key={o}
              type="button"
              aria-pressed={h === o}
              className={h === o ? "active" : ""}
              onClick={() => setHandle(o)}
            >
              {handleName(node, o)}
              {record ? ` (${counts[i] ?? 0})` : ""}
            </button>
          ))}
        </div>
      )}
      {record?.state === "failed" && record.error && (
        <div className="nd-banner failed" role="alert">
          <span>
            <strong>Failed:</strong> {record.error}
          </span>
        </div>
      )}
      {error && <p className="error small">{error}</p>}
      <ItemsView
        key={pinned ? "pinned" : h}
        job={pinned ? "" : record ? job : ""}
        path={node.id}
        handle={h}
        version={recordKey(record)}
        fallback={pinned}
        flowId={flowId}
        actions={pinButton}
        counted={!pinned && COUNTED_TYPES.includes(node.type)}
        empty={
          <div className="nd-empty">
            <strong>No output yet</strong>
            <span>
              Run this node to see what it gives, or pin items for test runs.
            </span>
            <button type="button" onClick={() => setEditing("[\n  {}\n]")}>
              <Pin size={14} /> Pin Items by Hand
            </button>
          </div>
        }
      />
    </div>
  );
}

// ---- settings ----

export function SettingsPane({
  graph,
  node,
  spec,
  actions,
  flows,
  workspaceId,
  flowId,
  job,
  specs,
  readOnly,
  onChange,
  onDelete,
}: {
  graph: Graph;
  node: GraphNode;
  spec?: NodeSpec;
  actions: Named[];
  flows: Named[];
  workspaceId: string;
  flowId?: string;
  job: string;
  specs: Record<string, NodeSpec>;
  readOnly?: boolean;
  onChange: (n: GraphNode, key?: string) => void;
  onDelete: () => void;
}) {
  const inTenant = useContext(InTenant);
  const [name, setName] = useState(node.name);
  const [more, setMore] = useState(false);
  useEffect(() => setName(node.name), [node.id, node.name]);
  const problem = renameProblem(graph, node.id, name);
  // An older If node reads as the expression mode the engine runs it in.
  const params = withTestMode(node.type, node.parameters ?? {});
  const setParam = (p: string, v: unknown) => {
    const next = { ...params };
    if (v === undefined || v === "") delete next[p];
    else next[p] = v;
    onChange({ ...node, parameters: next }, "param:" + node.id + ":" + p);
  };
  const setCredential = (slot: string, id: string) => {
    const next = { ...(node.credentials ?? {}) };
    if (id) next[slot] = id;
    else delete next[slot];
    onChange(
      {
        ...node,
        credentials: Object.keys(next).length ? next : undefined,
      },
      "credential:" + node.id + ":" + slot,
    );
  };
  const setSetting = <K extends keyof NodeSettings>(
    k: K,
    v: NodeSettings[K] | undefined,
  ) => {
    const settings = { ...node.settings };
    if (v === undefined || v === "" || v === false) delete settings[k];
    else settings[k] = v;
    onChange({ ...node, settings }, "setting:" + node.id + ":" + k);
  };
  const credentialsPage = () =>
    window.open(location.pathname + "#Connections", "_blank", "noopener");
  // Plugin nodes show each operation's parameters only while it is chosen,
  // and their advanced ones under Options.
  const [options, setOptions] = useState(false);
  const allParams = spec?.parameters ?? [];
  const shownParams = paramsShown(node.type, params, allParams);
  const load: LoadAt = {
    workspaceId,
    flowId,
    type: node.type,
    parameters: params,
    credentials: node.credentials,
  };
  const param = (p: ParamSpec, i: number) => (
    <Param
      key={node.id + p.name + ":" + i}
      id={"nd-p-" + node.id + "-" + p.name}
      spec={p}
      value={params[p.name]}
      actions={actions}
      flows={flows}
      load={spec?.plugin || p.load || libraryParam[p.type] ? load : undefined}
      preview={flowId ? { flowId, node: node.id, job, graph } : undefined}
      onChange={(v) => setParam(p.name, v)}
    />
  );
  return (
    <div className="nd-settings">
      {(spec?.description || docsSlug(spec)) && (
        <HelpTip doc="flows.builder" className="muted small">
          {spec?.description}
          {docsSlug(spec) && (
            <>
              {spec?.description && " "}
              <a href={wikiHash(docsSlug(spec))}>Node reference</a>
            </>
          )}
        </HelpTip>
      )}
      {node.type === CURL_TYPE && !readOnly && (
        <ImportCurl node={node} onChange={onChange} />
      )}
      {!spec && (
        <p className="error small">
          This Flow uses the node type <code>{node.type}</code>, which this
          server does not have.
        </p>
      )}
      <div className="field">
        <label htmlFor={"nd-name-" + node.id}>Name</label>
        <input
          id={"nd-name-" + node.id}
          value={name}
          maxLength={80}
          aria-invalid={!!problem}
          onChange={(e) => {
            setName(e.target.value);
            if (!renameProblem(graph, node.id, e.target.value))
              onChange(
                { ...node, name: e.target.value.trim() },
                "name:" + node.id,
              );
          }}
        />
        <HelpTip as="small" doc="flows.builder" keep={!!problem}>
          {problem || "Expressions refer to the node by this name."}
        </HelpTip>
      </div>
      {(node.type === AGENT && params.configuration
        ? []
        : (spec?.credentials ?? [])
      ).map((slot) => {
        const value = node.credentials?.[slot.name] ?? "";
        const conns = (slot.types ?? []).filter((t) =>
          t.startsWith("plugin-connection:"),
        );
        const types = (slot.types ?? []).filter(
          (t) => !t.startsWith("plugin-connection:"),
        );
        return (
          <Fragment key={slot.name}>
            {(types.length > 0 || conns.length === 0) && (
              <CredentialPicker
                id={"nd-cred-" + node.id + "-" + slot.name}
                label={slot.label || "Credential"}
                workspaceId={workspaceId}
                types={types.length ? types : undefined}
                value={value.startsWith("connection:") ? "" : value}
                onChange={(id) => setCredential(slot.name, id)}
                onNew={credentialsPage}
                onEdit={credentialsPage}
              />
            )}
            {conns.map((t) => (
              <ConnectionPicker
                key={t}
                id={"nd-conn-" + node.id + "-" + slot.name}
                plugin={t.slice("plugin-connection:".length)}
                label={
                  types.length
                    ? "Or a " + (spec?.plugin?.name ?? "plugin") + " connection"
                    : slot.label || "Connection"
                }
                workspaceId={workspaceId}
                value={value}
                onChange={(id) => setCredential(slot.name, id)}
              />
            ))}
          </Fragment>
        );
      })}
      {inTenant && node.type === "trigger.webhook" && (
        <WebhookAddress
          flowId={flowId}
          node={node.id}
          signed={(params.auth ?? "signature") !== "none"}
          readOnly={readOnly}
        />
      )}
      {spec?.plugin && spec.trigger && flowId && (
        <HookInfo flowId={flowId} node={node.id} />
      )}
      {node.type === "trigger.notify" && flowId && (
        <NotifyUsedBy flowId={flowId} />
      )}
      {node.type === SCHEDULE && (
        <ScheduleSettings
          node={node}
          params={params}
          flowId={flowId}
          readOnly={readOnly}
          setParam={setParam}
        />
      )}
      {shownParams
        .filter((p) => !p.advanced && node.type !== SCHEDULE)
        .map((p, i) =>
          p.name === "operation" && spec?.operations?.length ? (
            <OperationPicker
              key={node.id + p.name}
              id={"nd-p-" + node.id + "-" + p.name}
              spec={spec}
              param={p}
              value={String(params.operation ?? p.default ?? "")}
              onChange={(v) => setParam("operation", v)}
            />
          ) : (
            param(p, i)
          ),
        )}
      {node.type === "wmi.crowdsec.ban" && params.unattended === true && (
        <NeverBanNotice />
      )}
      {shownParams.some((p) => p.advanced) && (
        <>
          <button
            type="button"
            className="nd-group"
            aria-expanded={options}
            onClick={() => setOptions((o) => !o)}
          >
            Options
            <ChevronDown size={14} aria-hidden="true" />
          </button>
          {options && (
            <div className="nd-options-group">
              {shownParams.filter((p) => p.advanced).map(param)}
            </div>
          )}
        </>
      )}
      <AISections
        graph={graph}
        node={node}
        spec={spec}
        specs={specs}
        flowId={flowId}
        onChange={onChange}
        readOnly={readOnly}
      />
      {node.type === AGENT && !params.configuration && !readOnly && flowId && (
        <SaveToLibrary graph={graph} node={node} workspaceId={workspaceId} />
      )}
      <button
        type="button"
        className="nd-group"
        aria-expanded={more}
        onClick={() => setMore((m) => !m)}
      >
        Node Settings
        <ChevronDown size={15} className={more ? "open" : ""} />
      </button>
      {more && (
        <>
          {spec?.perItem && (
            <div className="field">
              <label htmlFor={"nd-mode-" + node.id}>Run</label>
              <select
                id={"nd-mode-" + node.id}
                value={node.settings.mode || spec.mode || "once"}
                onChange={(e) =>
                  setSetting(
                    "mode",
                    e.target.value === spec.mode ? undefined : e.target.value,
                  )
                }
              >
                <option value="once">Once for all items</option>
                <option value="perItem">Once for each item</option>
              </select>
              <HelpTip as="small" doc="flows.builder">
                Once for all its input items, or once for each item.
              </HelpTip>
            </div>
          )}
          <div className="field">
            <label htmlFor={"nd-err-" + node.id}>On error</label>
            <select
              id={"nd-err-" + node.id}
              value={node.settings.onError || "stop"}
              onChange={(e) =>
                setSetting(
                  "onError",
                  e.target.value === "stop"
                    ? undefined
                    : (e.target.value as NodeSettings["onError"]),
                )
              }
            >
              <option value="stop">Stop the Flow</option>
              <option value="continue">Continue with the input items</option>
              <option value="errorOutput">
                Send the items to an Error output
              </option>
            </select>
          </div>
          <div className="field">
            <label htmlFor={"nd-retry-" + node.id}>Retries</label>
            <input
              id={"nd-retry-" + node.id}
              type="number"
              min={0}
              max={10}
              value={node.settings.retry?.attempts ?? 0}
              onChange={(e) => {
                const n = Math.max(
                  0,
                  Math.min(10, Number(e.target.value) || 0),
                );
                setSetting(
                  "retry",
                  n
                    ? { ...(node.settings.retry ?? {}), attempts: n }
                    : undefined,
                );
              }}
            />
            <HelpTip as="small" doc="flows.builder">
              How many more times a failed run of this node is tried.
            </HelpTip>
          </div>
          <label className="bn-check">
            <input
              type="checkbox"
              checked={!!node.settings.disabled}
              onChange={(e) => setSetting("disabled", e.target.checked)}
            />
            Disabled: pass the input items through without running the node
          </label>
          <div className="field">
            <label htmlFor={"nd-notes-" + node.id}>Notes</label>
            <textarea
              id={"nd-notes-" + node.id}
              rows={3}
              value={node.settings.notes ?? ""}
              maxLength={2000}
              onChange={(e) => setSetting("notes", e.target.value)}
            />
          </div>
          <button type="button" className="danger" onClick={onDelete}>
            <Trash2 size={15} /> Delete Node
          </button>
        </>
      )}
    </div>
  );
}

// shown says whether a parameter applies: its showWhen parameters each
// have one of the listed values (or their default does).
export function shown(
  p: ParamSpec,
  params: Record<string, unknown>,
  all: ParamSpec[],
) {
  return Object.entries(p.showWhen ?? {}).every(([k, values]) =>
    values.includes(params[k] ?? all.find((x) => x.name === k)?.default),
  );
}

const asText = (v: unknown) =>
  v === undefined || v === null
    ? ""
    : typeof v === "string"
      ? v
      : JSON.stringify(v);

// Param types that are text, where a dropped field goes in at the caret.
const textTypes = new Set(["string", "expression", "markdown"]);
// Param types that can switch to an expression.
const fixedTypes = new Set([
  "string",
  "number",
  "boolean",
  "options",
  "action",
  "flow",
]);

type PreviewAt = { flowId: string; node: string; job: string; graph: Graph };

export function Param({
  id,
  spec,
  value,
  actions,
  flows,
  preview: at,
  load,
  onChange,
}: {
  id: string;
  spec: ParamSpec;
  value: unknown;
  actions: Named[];
  flows: Named[];
  preview?: PreviewAt;
  load?: LoadAt;
  onChange: (v: unknown) => void;
}) {
  const [exprMode, setExprMode] = useState(isExpression(value));
  const [over, setOver] = useState(false);
  const field = useRef<HTMLInputElement & HTMLTextAreaElement>(null);
  const caret = useRef<[number, number] | null>(null);
  useEffect(() => {
    // Undo or a JSON edit can swap the value either way.
    if (isExpression(value)) setExprMode(true);
    else if (value !== undefined && typeof value !== "string")
      setExprMode(false);
  }, [value]);
  const asExpr =
    spec.type === "expression" || (exprMode && fixedTypes.has(spec.type));
  const accepts =
    asExpr || textTypes.has(spec.type) || fixedTypes.has(spec.type);
  const label = spec.label + (spec.required ? "" : " (optional)");
  const typing = useContext(FieldPeers)[id];

  function drop(e: DragEvent) {
    const expr = e.dataTransfer.getData(FIELD_TYPE);
    setOver(false);
    if (!expr || !accepts) return;
    e.preventDefault();
    const t = template(expr);
    if (asExpr || textTypes.has(spec.type)) {
      const text = asText(value);
      const el = field.current;
      const [s, end] =
        el && document.activeElement === el
          ? [el.selectionStart ?? text.length, el.selectionEnd ?? text.length]
          : (caret.current ?? [text.length, text.length]);
      const r = insertAt(text, t, s, end);
      if (spec.type === "string") setExprMode(true);
      onChange(r.value);
      caret.current = [r.caret, r.caret];
      requestAnimationFrame(() => {
        field.current?.focus();
        field.current?.setSelectionRange(r.caret, r.caret);
      });
      return;
    }
    // A number, choice or switch takes the whole field.
    setExprMode(true);
    onChange(t);
  }
  const dropProps = accepts
    ? {
        onDragOver: (e: DragEvent) => {
          if (!e.dataTransfer.types.includes(FIELD_TYPE)) return;
          e.preventDefault();
          e.dataTransfer.dropEffect = "copy";
          setOver(true);
        },
        onDragLeave: () => setOver(false),
        onDrop: drop,
      }
    : {};
  const remember = () => {
    const el = field.current;
    if (el) caret.current = [el.selectionStart ?? 0, el.selectionEnd ?? 0];
  };
  const fx = fixedTypes.has(spec.type) && (
    <button
      type="button"
      className={"nd-fx" + (exprMode ? " on" : "")}
      aria-pressed={exprMode}
      aria-label={
        (exprMode ? "Use a fixed value for " : "Use an expression for ") +
        spec.label
      }
      title={exprMode ? "Use a fixed value" : "Use an expression"}
      onClick={() => {
        if (exprMode) {
          setExprMode(false);
          onChange(undefined);
        } else {
          setExprMode(true);
          onChange(fixedToExpression(value) || undefined);
        }
      }}
    >
      fx
    </button>
  );
  const wrap = (control: ReactNode, hint = spec.description) => (
    <div className={"field nd-param" + (over ? " drop" : "")} {...dropProps}>
      <div className="nd-label">
        <label htmlFor={id}>{label}</label>
        {fx}
      </div>
      {control}
      {typing?.length ? (
        <small
          className="nd-typing"
          style={{ "--peer": typing[0].color } as CSSProperties}
        >
          {typing.map((p) => p.name).join(", ")}{" "}
          {typing.length === 1 ? "is" : "are"} editing
        </small>
      ) : null}
      {asExpr && at && <Preview at={at} template={asText(value)} />}
      {hint && (
        <HelpTip
          as="small"
          doc="flows.builder"
          keep={!(hint.trim().split(/\s+/).length >= 8)}
        >
          {hint}
        </HelpTip>
      )}
    </div>
  );

  if (asExpr)
    return wrap(
      <textarea
        ref={field}
        id={id}
        className="mono nd-expr"
        rows={Math.min(6, Math.max(1, asText(value).split("\n").length))}
        spellCheck={false}
        value={asText(value)}
        placeholder="{{ $json.field }}"
        onSelect={remember}
        onBlur={remember}
        onChange={(e) => onChange(e.target.value)}
      />,
    );
  switch (spec.type) {
    case "boolean":
      return wrap(
        <label className="bn-check">
          <input
            id={id}
            type="checkbox"
            checked={spec.locked ? spec.default === true : value === true}
            disabled={spec.locked}
            onChange={(e) => onChange(e.target.checked)}
          />
          {spec.description || spec.label}
        </label>,
        "",
      );
    case "number":
      return wrap(
        <input
          id={id}
          type="number"
          value={typeof value === "number" ? value : ""}
          onChange={(e) =>
            onChange(e.target.value === "" ? undefined : Number(e.target.value))
          }
        />,
      );
    case "options":
      if (spec.load && load)
        return wrap(
          <LoadedOptions
            id={id}
            spec={spec}
            value={asText(value)}
            at={load}
            onChange={onChange}
          />,
        );
      return wrap(
        <select
          id={id}
          value={asText(value)}
          onChange={(e) => onChange(e.target.value || undefined)}
        >
          {!spec.required && <option value="">Default</option>}
          {(
            spec.choices ??
            (spec.options ?? []).map((o) => ({ value: o, label: o }))
          ).map((o: Choice) => (
            <option key={o.value} value={o.value} title={o.description}>
              {o.label}
            </option>
          ))}
        </select>,
      );
    case "multiOptions": {
      const choices: Choice[] =
        spec.choices ??
        (spec.options ?? []).map((o) => ({ value: o, label: o }));
      const chosen = value ?? spec.default;
      const on = Array.isArray(chosen) ? chosen.map(String) : [];
      return (
        <div className="field nd-param">
          <span className="nd-label" id={id}>
            {label}
          </span>
          <div role="group" aria-labelledby={id}>
            {choices.map((o) => (
              <label className="bn-check" key={o.value}>
                <input
                  type="checkbox"
                  checked={on.includes(o.value)}
                  onChange={() => onChange(toggleOption(choices, on, o.value))}
                />
                {o.label}
              </label>
            ))}
          </div>
          {spec.description && (
            <HelpTip as="small" doc="flows.builder" keep>
              {spec.description}
            </HelpTip>
          )}
        </div>
      );
    }
    case "action":
    case "flow": {
      const list = spec.type === "action" ? actions : flows;
      const v = asText(value);
      return wrap(
        <select
          id={id}
          value={v}
          onChange={(e) => onChange(e.target.value || undefined)}
        >
          <option value="">
            Choose {spec.type === "action" ? "an Action" : "a Flow"}
          </option>
          {v && !list.some((x) => x.id === v || x.name === v) && (
            <option value={v}>{v}</option>
          )}
          {list.map((x) => (
            <option key={x.id} value={x.id}>
              {x.name}
            </option>
          ))}
        </select>,
      );
    }
    case "agentConfig":
    case "sandboxTemplate":
    case "agentVolume":
      return wrap(
        <LibrarySelect
          id={id}
          kind={libraryParam[spec.type]}
          workspaceId={load?.workspaceId}
          required={spec.required}
          value={asText(value)}
          onChange={(v) => onChange(v || undefined)}
        />,
      );
    case "string":
      return wrap(
        <input
          ref={field}
          id={id}
          value={asText(value)}
          onSelect={remember}
          onBlur={remember}
          onChange={(e) => onChange(e.target.value)}
        />,
      );
    case "code":
    case "markdown":
      return wrap(
        <textarea
          ref={field}
          id={id}
          className={spec.type === "code" ? "mono" : ""}
          rows={spec.type === "code" ? 10 : 4}
          spellCheck={spec.type !== "code"}
          value={asText(value)}
          onSelect={remember}
          onBlur={remember}
          onChange={(e) => onChange(e.target.value)}
        />,
      );
    default:
      return (
        <JsonParam
          id={id}
          spec={spec}
          label={label}
          value={value}
          onChange={onChange}
        />
      );
  }
}

// Preview evaluates an expression field for the shown run's first item,
// with the editor's unsaved graph.
function Preview({ at, template: text }: { at: PreviewAt; template: string }) {
  const [out, setOut] = useState<{ value?: unknown; error?: string } | null>(
    null,
  );
  useEffect(() => {
    if (!text.includes("{{")) return setOut(null);
    let live = true;
    const t = setTimeout(() => {
      api<{ value: unknown; error?: string }>(
        `/flows/${at.flowId}/expressions/evaluate`,
        "POST",
        {
          template: text,
          node: at.node,
          job: at.job || undefined,
          itemIndex: 0,
          graph: at.graph,
        },
      )
        .then((r) => live && setOut(r))
        .catch((e) => live && setOut({ error: message(e) }));
    }, 300);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [text, at.flowId, at.node, at.job, at.graph]);
  if (!out) return null;
  return (
    <p
      className={"nd-preview" + (out.error ? " error" : "")}
      aria-live="polite"
    >
      {out.error ? out.error : "Item 1 → " + preview(out.value, 120)}
    </p>
  );
}

// JsonParam edits a structured parameter (a list, an object, inputs or a
// schema) as JSON, keeping the text while it does not parse.
function JsonParam({
  id,
  spec,
  label,
  value,
  onChange,
}: {
  id: string;
  spec: ParamSpec;
  label: string;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  const [text, setText] = useState(
    value === undefined ? "" : JSON.stringify(value, null, 2),
  );
  const [error, setError] = useState("");
  useEffect(() => {
    try {
      if (
        JSON.stringify(JSON.parse(text || "null")) ===
        JSON.stringify(value ?? null)
      )
        return;
    } catch {
      // The text is mid-edit; the value changed elsewhere.
    }
    setText(value === undefined ? "" : JSON.stringify(value, null, 2));
    setError("");
  }, [value]);
  return (
    <div className="field">
      <label htmlFor={id}>{label + " (JSON)"}</label>
      <textarea
        id={id}
        className="mono"
        rows={5}
        value={text}
        aria-invalid={!!error}
        onChange={(e) => {
          setText(e.target.value);
          if (!e.target.value.trim()) {
            setError("");
            return onChange(undefined);
          }
          try {
            onChange(JSON.parse(e.target.value));
            setError("");
          } catch {
            setError("This is not valid JSON yet.");
          }
        }}
      />
      {(error || spec.description) && (
        <HelpTip as="small" doc="flows.builder" keep={!!error}>
          {error || spec.description}
        </HelpTip>
      )}
    </div>
  );
}

// ---- words ----

const count = (n: number) => `${n} ${n === 1 ? "item" : "items"}`;
const title = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
const duration = (ms: number) =>
  ms < 1000 ? `${Math.round(ms)} ms` : `${(ms / 1000).toFixed(1)} s`;
const handleName = (n: GraphNode, h: string) =>
  handleLabel(n, h) ||
  (h === "error" ? "Error" : title(h === "main" ? "Output" : h));

function ago(at: string): string {
  const s = Math.max(0, (Date.now() - new Date(at).getTime()) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return formatDateTime(at);
}

// NotifyUsedBy lists the notification routes whose Run Flow step starts
// this Flow, for a Notification Event trigger.
function NotifyUsedBy({ flowId }: { flowId: string }) {
  const [routes, setRoutes] = useState<{ id: string; name: string }[] | null>(
    null,
  );
  useEffect(() => {
    let live = true;
    api<
      {
        id: string;
        name: string;
        steps: { kind: string; flowId?: string }[];
      }[]
    >("/notify/routes")
      .then(
        (rs) =>
          live &&
          setRoutes(
            rs.filter((r) =>
              r.steps.some((s) => s.kind === "run_flow" && s.flowId === flowId),
            ),
          ),
      )
      .catch(() => live && setRoutes(null));
    return () => {
      live = false;
    };
  }, [flowId]);
  if (!routes) return null;
  return (
    <p className="muted small">
      {routes.length === 0 ? (
        <>
          No notification route starts this Flow yet. Add a Run Flow step to one
          in <a href="#Routes">Routes</a>.
        </>
      ) : (
        <>
          Used by:{" "}
          {routes.map((r, i) => (
            <Fragment key={r.id}>
              {i > 0 && ", "}
              route{" "}
              <a href={`#Routes?route=${encodeURIComponent(r.id)}`}>{r.name}</a>
            </Fragment>
          ))}
        </>
      )}
    </p>
  );
}
