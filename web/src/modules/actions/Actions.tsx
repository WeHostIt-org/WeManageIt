import {
  lazy,
  Suspense,
  useEffect,
  useRef,
  useState,
  type CSSProperties,
  type FormEvent,
} from "react";
import { PageStar } from "../../components/QuickAccessStar";
import {
  ChevronDown,
  Copy,
  Languages as LanguagesIcon,
  FlaskConical,
  GitCompareArrows,
  Import,
  PanelLeftClose,
  PanelLeftOpen,
  Play,
  Plus,
  Rocket,
  Save,
  TerminalSquare,
  Trash2,
  Undo2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";
import type { CollabStatus, Peer } from "./collaborate";
import {
  RuntimeFields,
  type RuntimeOption,
  type RuntimeSettings,
} from "./RuntimeFields";
import type { Environment } from "../../lib/api";
import SchemaForm, {
  defaults,
  missing,
  type InputSchema,
  type Values,
} from "./SchemaForm";
import SchemaEditor from "./SchemaEditor";
import DependenciesTab, { type Ecosystem } from "./DependenciesTab";
import { ItemSchedules } from "../schedules/Schedules";
import WorkflowRunView, { type WorkflowRunInfo } from "./WorkflowRun";
import ScriptExplorer, {
  languageMark,
  type ExplorerFolder,
} from "./ScriptExplorer";
import RunPanel, { type ScriptRun } from "./RunPanel";
import Splitter from "./Splitter";
import { placementOf, placementSummary } from "./placement";
import HostRunPanel from "./HostRunPanel";
import { HostWaiverRow } from "./HostWaiver";
import WindmillImport from "./WindmillImport";
import {
  CopyLanguage,
  LanguageMatrix,
  LanguageSummary,
  type Language,
} from "./Languages";
import "./studio.css";
import { tabKeys } from "../../components/workspace";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { AIHelperButton } from "../ai/assistant/AIHelp";

// isWorkflow mirrors the server: a script that imports the workflow
// helpers is a durable workflow.
const isWorkflow = (runtime: string, script: string) =>
  ["deno", "bun", "node"].includes(runtime)
    ? /\bfrom\s*["']\.\/workflow\.ts["']/.test(script)
    : runtime === "python" &&
      /^\s*(from\s+wmi_workflow\s+import|import\s+wmi_workflow\b)/m.test(
        script,
      );

const CodeEditor = lazy(() => import("./CodeEditor"));
const DiffView = lazy(() => import("./DiffView"));

type Run = ScriptRun;
type Summary = {
  id: string;
  runtime: string;
  name: string;
  description: string;
  version: number;
  updatedAt: string;
  updatedBy: string;
  lastRun: Run | null;
};
type DraftInfo = {
  name: string;
  description: string;
  runtime: string;
  settings: RuntimeSettings;
  script: string;
  arguments: Record<string, unknown> | null;
  schema: InputSchema | null;
  codebase?: string;
  baseVersion: number;
  updatedBy: string;
  updatedAt: string;
};
type Action = Omit<Summary, "lastRun"> & {
  workspaceId: string;
  codebase: string;
  settings: RuntimeSettings;
  script: string;
  arguments: Record<string, unknown>;
  schema: InputSchema | null;
  draft: DraftInfo | null;
};
type Version = {
  version: number;
  message: string;
  deployedBy: string;
  deployedAt: string;
  script?: string;
};
// Editing is what the editor holds: a new script, the draft, or the
// deployed version when there is no draft.
type Editing = {
  id?: string;
  version: number;
  runtime: string;
  settings: RuntimeSettings;
  name: string;
  description: string;
  script: string;
  arguments: string;
  schema: InputSchema | null;
  // codebase is the hash of the codebase unpacked next to the script.
  codebase: string;
};
type Tab = "code" | "inputs" | "dependencies" | "settings" | "versions";
// On narrow screens one region shows at a time.
type View = "scripts" | "code" | "inputs" | "results";
type Panes = { explorer: number; inspector: number; drawer: number };

const template = `// The wmi client is already authenticated for this run.
const environments = await wmi.listEnvironments();
console.log(\`Found \${environments.length} environments\`);

// Commands run on Core; output is captured and shown in the run log.
const git = await wmi.run("git", ["--version"]);
console.log("exit code", git.code);

// Arguments merge the defaults below with values supplied at run time.
console.log("target", args.target ?? "none");
`;
const blank: Editing = {
  version: 0,
  runtime: "deno",
  settings: {},
  name: "",
  description: "",
  script: template,
  arguments: "{}",
  schema: null,
  codebase: "",
};
const templateOf = (runtimes: RuntimeOption[], id: string) =>
  id === "deno"
    ? template
    : (runtimes.find((r) => r.id === id)?.template ?? "");
function parseArguments(text: string) {
  const value = JSON.parse(text || "{}");
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new Error("Default arguments must be a JSON object");
  return value as Record<string, unknown>;
}
const safeArguments = (text: string) => {
  try {
    return parseArguments(text);
  } catch {
    return {};
  }
};
// stable serializes with sorted keys, so equal values compare equal.
function stable(v: unknown): string {
  if (Array.isArray(v)) return "[" + v.map(stable).join(",") + "]";
  if (v && typeof v === "object")
    return (
      "{" +
      Object.keys(v as object)
        .sort()
        .map(
          (k) =>
            JSON.stringify(k) + ":" + stable((v as Record<string, unknown>)[k]),
        )
        .join(",") +
      "}"
    );
  return JSON.stringify(v ?? null);
}
// An inputs schema without inputs or main is no schema.
const normalized = (s: InputSchema | null) =>
  s && (Object.keys(s.properties ?? {}).length || s["x-wmi-main"]) ? s : null;
// declared keeps a schema's inputs without marking them as read from the
// script, so a script in another language keeps them until it is ported.
function declared(s: InputSchema | null): InputSchema | null {
  if (!s) return null;
  const properties = Object.fromEntries(
    Object.entries(s.properties ?? {}).map(([k, v]) => {
      const { ["x-wmi-inferred"]: _inferred, ...rest } = v;
      return [k, rest];
    }),
  );
  return { ...s, properties, "x-wmi-main": false };
}
const snapshot = (e: Editing) =>
  stable([
    e.name,
    e.description,
    e.runtime,
    e.settings,
    e.script,
    e.arguments,
    normalized(e.schema),
    e.codebase,
  ]);
const editing = (a: Action): Editing => {
  const d = a.draft;
  return {
    id: a.id,
    version: a.version,
    name: d?.name ?? a.name,
    description: d?.description ?? a.description,
    script: d?.script ?? a.script,
    arguments: JSON.stringify(d ? (d.arguments ?? {}) : a.arguments, null, 2),
    runtime: (d?.runtime ?? a.runtime) || "deno",
    settings: (d ? d.settings : a.settings) ?? {},
    schema: d ? d.schema : a.schema,
    codebase: (d ? d.codebase : a.codebase) ?? "",
  };
};

const paneKey = "wmi.scripts.panes";
function readPanes(): Panes {
  const fallback = { explorer: 240, inspector: 330, drawer: 280 };
  try {
    return {
      ...fallback,
      ...JSON.parse(localStorage.getItem(paneKey) ?? "{}"),
    };
  } catch {
    return fallback;
  }
}
const wide = () =>
  typeof matchMedia === "function" && matchMedia("(min-width: 1280px)").matches;

// The Scripts workspace: a Windmill-style editor with a file explorer,
// code tabs, a test inspector and a result drawer. Scripts are stored as
// Actions; their API, IDs and links are unchanged.
export default function Actions({
  workspace,
  username,
  initial,
  servers = [],
}: {
  workspace?: string;
  username?: string;
  initial?: string;
  // Docker servers that container runtimes can run on.
  servers?: Environment[];
}) {
  const [actions, setActions] = useState<Summary[]>([]),
    [folders, setFolders] = useState<ExplorerFolder[] | null>(null),
    [folderOf, setFolderOf] = useState<Record<string, string | null>>({}),
    [pendingFolder, setPendingFolder] = useState(""),
    [draft, setDraft] = useState<Editing | null>(null),
    [loaded, setLoaded] = useState<Action | null>(null),
    [baseline, setBaseline] = useState(""),
    [runs, setRuns] = useState<Run[]>([]),
    [runtime, setRuntime] = useState<{
      declarations: string;
      denoVersion: string;
      runtimes: RuntimeOption[];
      dialects: string[];
      ecosystems: Ecosystem[];
      workflow: string;
    } | null>(null),
    [secrets, setSecrets] = useState<string[]>([]),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(""),
    [busy, setBusy] = useState(false),
    [running, setRunning] = useState(false),
    [testError, setTestError] = useState(""),
    [values, setValues] = useState<Values>({}),
    [runValues, setRunValues] = useState<Values | null>(null),
    [deploying, setDeploying] = useState(false),
    [deployMessage, setDeployMessage] = useState(""),
    [remove, setRemove] = useState(false),
    [job, setJob] = useState(""),
    [peers, setPeers] = useState<Peer[]>([]),
    [live, setLive] = useState<CollabStatus | "">(""),
    [tab, setTab] = useState<Tab>("code"),
    [view, setView] = useState<View>("code"),
    [inferred, setInferred] = useState({ supported: false, main: false }),
    [versions, setVersions] = useState<Version[]>([]),
    [compareTo, setCompareTo] = useState<number | "deployed">("deployed"),
    [compareScript, setCompareScript] = useState(""),
    [workflowRuns, setWorkflowRuns] = useState<WorkflowRunInfo[]>([]),
    [openRun, setOpenRun] = useState(""),
    [selectedRun, setSelectedRun] = useState(""),
    [hostRun, setHostRun] = useState(""),
    [creating, setCreating] = useState<{ from?: Editing } | null>(null),
    [importing, setImporting] = useState(false),
    [languages, setLanguages] = useState<Language[]>([]),
    [matrix, setMatrix] = useState(false),
    [copying, setCopying] = useState(false),
    [diagnostics, setDiagnostics] = useState<{
      errors: number;
      warnings: number;
      first?: number;
    }>({ errors: 0, warnings: 0 }),
    [cursor, setCursor] = useState({ line: 1, column: 1 }),
    [jump, setJump] = useState<{ line: number } | undefined>(),
    [panes, setPanes] = useState<Panes>(readPanes),
    [explorerOpen, setExplorerOpen] = useState(wide);
  const latest = useRef<Editing | null>(null);
  latest.current = draft;
  const rt = runtime?.runtimes ?? [];
  function resize(p: Partial<Panes>) {
    const next = { ...panes, ...p };
    setPanes(next);
    try {
      localStorage.setItem(paneKey, JSON.stringify(next));
    } catch {
      /* Remembering pane sizes is a convenience. */
    }
  }
  async function loadFolders() {
    if (!workspace) {
      setFolders(null);
      setFolderOf({});
      return;
    }
    try {
      const [f, items] = await Promise.all([
        api<ExplorerFolder[]>(`/workspaces/${workspace}/folders`),
        api<{ id: string; folderId: string | null }[]>(
          `/workspaces/${workspace}/items?kind=action`,
        ),
      ]);
      setFolders(f);
      setFolderOf(Object.fromEntries(items.map((i) => [i.id, i.folderId])));
    } catch {
      // Without folders the explorer is a flat list.
      setFolders(null);
    }
  }
  async function load() {
    try {
      const [list, info] = await Promise.all([
        api<Summary[]>(
          "/actions" + (workspace ? "?workspace=" + workspace : ""),
        ),
        runtime
          ? Promise.resolve(runtime)
          : api<NonNullable<typeof runtime>>("/actions/runtime"),
      ]);
      setActions(list);
      setRuntime(info);
      api<Language[]>("/actions/languages")
        .then(setLanguages)
        .catch(() => setLanguages([]));
      setError("");
      void loadFolders();
      // Shared configuration names, for connections and bindings.
      api<{ name: string }[]>("/stack-values")
        .then((v) => setSecrets(v.map((x) => x.name)))
        .catch(() => setSecrets([]));
    } catch (e) {
      setError(message(e));
    }
  }
  async function loadRuns(id: string) {
    try {
      const [r, w] = await Promise.all([
        api<Run[]>("/actions/" + id + "/runs"),
        api<WorkflowRunInfo[]>("/actions/" + id + "/workflow-runs"),
      ]);
      setRuns(r);
      setWorkflowRuns(w);
      return w;
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setDraft(null);
    setLoaded(null);
    void load();
  }, [workspace]);
  useEffect(() => {
    if (initial) void open(initial);
  }, [initial]);
  useEffect(() => {
    if (!draft?.id) return;
    const id = draft.id;
    void loadRuns(id);
    return poll(() => loadRuns(id), 5000);
  }, [draft?.id]);
  // Inputs follow the script's parameters as it changes.
  useEffect(() => {
    if (!draft) return;
    const timer = setTimeout(() => {
      // Infer from the latest editor state, and apply the answer only if the
      // script and inputs are still what was sent: an edit made meanwhile
      // (such as a label) must not be overwritten.
      const sent = latest.current;
      if (!sent) return;
      const sentSchema = stable(normalized(sent.schema));
      void api<{ schema: InputSchema; supported: boolean; main: boolean }>(
        "/actions/infer",
        "POST",
        { runtime: sent.runtime, script: sent.script, schema: sent.schema },
      )
        .then((r) => {
          setInferred({ supported: r.supported, main: r.main });
          setDraft((d) =>
            d &&
            d.script === sent.script &&
            d.runtime === sent.runtime &&
            stable(normalized(d.schema)) === sentSchema &&
            sentSchema !== stable(normalized(r.schema))
              ? { ...d, schema: normalized(r.schema) }
              : d,
          );
        })
        .catch(() => undefined);
    }, 400);
    return () => clearTimeout(timer);
  }, [draft?.script, draft?.runtime, draft?.id]);
  // Test inputs gain the defaults of inputs as they appear.
  useEffect(() => {
    if (draft) setValues((v) => defaults(normalized(draft.schema), v));
  }, [stable(draft?.schema ?? null)]);
  useEffect(() => {
    if (tab !== "versions" || !draft?.id) return;
    void api<Version[]>("/actions/" + draft.id + "/versions")
      .then(setVersions)
      .catch(() => setVersions([]));
  }, [tab, draft?.id, loaded?.version]);
  useEffect(() => {
    if (!draft?.id || compareTo === "deployed") return setCompareScript("");
    void api<Version>(`/actions/${draft.id}/versions/${compareTo}`)
      .then((v) => setCompareScript(v.script ?? ""))
      .catch((e) => setError(message(e)));
  }, [compareTo, draft?.id]);
  function show(a: Action) {
    const e = editing(a);
    setLoaded(a);
    setDraft(e);
    setBaseline(snapshot(e));
  }
  function begin(e: Editing, folder = "") {
    setDraft(e);
    setLoaded(null);
    setBaseline(snapshot(e));
    setRuns([]);
    setWorkflowRuns([]);
    setSelectedRun("");
    setPendingFolder(folder);
    setValues(defaults(normalized(e.schema), safeArguments(e.arguments)));
    setSaved("");
    setTab("code");
    setView("code");
  }
  async function open(id: string) {
    setSaved("");
    setError("");
    setTab("code");
    setView("code");
    setCompareTo("deployed");
    setSelectedRun("");
    setTestError("");
    setDiagnostics({ errors: 0, warnings: 0 });
    try {
      const a = await api<Action>("/actions/" + id);
      show(a);
      const src = a.draft ?? a;
      setValues(defaults(src.schema, src.arguments ?? {}));
    } catch (e) {
      setError(message(e));
    }
  }
  const dirty = !!draft && snapshot(draft) !== baseline;
  const body = (d: Editing) => ({
    name: d.name,
    description: d.description,
    script: d.script,
    arguments: parseArguments(d.arguments),
    schema: normalized(d.schema),
    runtime: d.runtime,
    settings: d.settings,
    codebase: d.codebase,
  });
  // create saves a new script as version 1, in the folder chosen for it.
  async function create() {
    if (!draft) return null;
    const a = await api<Action>("/actions", "POST", {
      ...body(draft),
      version: 0,
      workspaceId: workspace,
    });
    if (workspace && pendingFolder) {
      await api(`/workspaces/${workspace}/items/action/${a.id}/folder`, "PUT", {
        folderId: pendingFolder,
      }).catch((e) => setError(message(e)));
      setPendingFolder("");
    }
    show(a);
    setSaved("Script saved as version 1.");
    await load();
    return a;
  }
  // saveDraft keeps the shared draft; runs keep using the deployed version.
  async function saveDraft() {
    if (!draft?.id || !loaded) return loaded;
    const a = await api<Action>(`/actions/${draft.id}/draft`, "PUT", {
      ...body(draft),
      version: loaded.version,
    });
    setLoaded(a);
    setBaseline(snapshot(draft));
    setSaved("Draft saved.");
    return a;
  }
  async function act(work: () => Promise<unknown>) {
    setBusy(true);
    try {
      await work();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function save(e?: FormEvent) {
    e?.preventDefault();
    if (!draft?.name.trim()) {
      setTab("settings");
      return setError("Name the script in Settings before saving it.");
    }
    void act(() => (draft?.id ? saveDraft() : create()));
  }
  // test saves the editor's contents as the draft and tests it with the
  // inspector's inputs.
  async function test() {
    if (!draft || busy || running) return;
    if (!draft.name.trim()) {
      setTab("settings");
      return setError("Name the script in Settings before testing it.");
    }
    const absent = missing(normalized(draft.schema), values);
    if (absent.length) {
      setView("inputs");
      return setTestError("Fill in " + absent.join(", ") + " before testing.");
    }
    setTestError("");
    setRunning(true);
    try {
      let a = loaded;
      if (!draft.id) a = await create();
      else if (dirty) a = await saveDraft();
      if (!a) return;
      const started = await api<Job>(`/actions/${a.id}/test`, "POST", {
        version: a.version,
        arguments: values,
      });
      // On Server hosts the answer is a host run (HostRun), not a job.
      if (onHosts) {
        setHostRun(started.id);
        setView("results");
        setError("");
        return;
      }
      const w = await loadRuns(a.id);
      setSelectedRun(started.id);
      setView("results");
      setTestError("");
      // A workflow's run outlives its first replay: follow the run.
      if (isWorkflow(draft.runtime, draft.script) && w?.length)
        setOpenRun(w[0].id);
      setError("");
    } catch (e) {
      setTestError(message(e));
      setView("inputs");
    } finally {
      setRunning(false);
    }
  }
  async function runDeployed(e: FormEvent) {
    e.preventDefault();
    if (!draft?.id || !loaded || !runValues) return;
    await act(async () => {
      const started = await api<Job>(`/actions/${draft.id}/run`, "POST", {
        version: loaded.version,
        arguments: runValues,
      });
      setRunValues(null);
      if (deployedOnHosts) {
        setHostRun(started.id);
        setView("results");
        return;
      }
      const w = await loadRuns(draft.id!);
      setSelectedRun(started.id);
      setView("results");
      // A workflow's run outlives its first replay: follow the run.
      if (isWorkflow(loaded.runtime, loaded.script) && w?.length)
        setOpenRun(w[0].id);
    });
  }
  async function deploy() {
    if (!draft?.id || !loaded) return;
    await act(async () => {
      const a = await api<Action>(`/actions/${draft.id}/deploy`, "POST", {
        version: loaded.version,
        message: deployMessage,
      });
      show(a);
      setDeploying(false);
      setDeployMessage("");
      setSaved(`Deployed version ${a.version}.`);
      await load();
    });
  }
  async function confirmRemove() {
    if (!draft?.id) return;
    await act(async () => {
      await api("/actions/" + draft.id, "DELETE", { version: draft.version });
      setRemove(false);
      setDraft(null);
      setLoaded(null);
      await load();
    });
  }
  async function moveTo(folderId: string) {
    if (!draft?.id || !workspace) return setPendingFolder(folderId);
    await act(async () => {
      await api(
        `/workspaces/${workspace}/items/action/${draft.id}/folder`,
        "PUT",
        {
          folderId: folderId || null,
        },
      );
      setFolderOf((f) => ({ ...f, [draft.id!]: folderId || null }));
      setSaved(folderId ? "Moved to the folder." : "Removed from its folder.");
    });
  }
  // copyTo opens a new, unsaved script in another language with this one's
  // name, description, folder, inputs and default arguments. Inputs are
  // kept as declared ones so the new template does not drop them before
  // the script is ported.
  function copyTo(id: string) {
    if (!draft || !runtime) return;
    const to = runtime.runtimes.find((r) => r.id === id);
    const original = draft.name;
    setCopying(false);
    begin(
      {
        ...blank,
        name: `${draft.name} (${to?.label ?? id})`.slice(0, 80),
        description: draft.description,
        arguments: draft.arguments,
        schema: declared(draft.schema),
        runtime: id,
        script: templateOf(runtime.runtimes, id),
      },
      folderId,
    );
    setSaved(
      `A copy of ${original} in ${to?.label ?? id}, not saved yet. Port the script, choose where it runs and test it before deploying; ${original} is unchanged.`,
    );
  }
  // Keyboard shortcuts outside the editor; Monaco handles its own.
  const commands = useRef({ save, test });
  commands.current = { save, test };
  useEffect(() => {
    const handle = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.altKey) return;
      const target = e.target as HTMLElement | null;
      if (
        target?.closest?.(".monaco-editor") ||
        document.querySelector("dialog[open]")
      )
        return;
      if (e.key === "s" || e.key === "S") {
        e.preventDefault();
        commands.current.save();
      } else if (e.key === "Enter") {
        e.preventDefault();
        void commands.current.test();
      }
    };
    window.addEventListener("keydown", handle);
    return () => window.removeEventListener("keydown", handle);
  }, []);

  const language =
    rt.find((r) => r.id === draft?.runtime)?.language ?? "typescript";
  const option = rt.find((r) => r.id === draft?.runtime);
  const canRun = draft?.runtime !== "deno" || !!runtime?.denoVersion;
  const folderId = draft?.id ? (folderOf[draft.id] ?? "") : pendingFolder;
  const folderName = folders?.find((f) => f.id === folderId)?.name;
  const inputCount = Object.keys(draft?.schema?.properties ?? {}).length;
  const state = !draft
    ? null
    : !draft.id
      ? { label: "Not saved", tone: "warn" as const }
      : dirty
        ? { label: "Unsaved changes", tone: "warn" as const }
        : loaded?.draft
          ? { label: "Saved draft", tone: "neutral" as const }
          : { label: "Deployed", tone: "good" as const };
  const identity = !draft
    ? ""
    : !draft.id
      ? "New script: saving makes version 1."
      : [
          `Deployed version ${loaded?.version}`,
          loaded?.draft
            ? `draft saved by ${loaded.draft.updatedBy}, ${formatDateTime(loaded.draft.updatedAt)}` +
              (loaded.draft.baseVersion !== loaded.version
                ? ` (started from version ${loaded.draft.baseVersion})`
                : "")
            : "no draft",
          isWorkflow(draft.runtime, draft.script) ? "durable workflow" : "",
        ]
          .filter(Boolean)
          .join(" · ");
  // onHosts runs on Server hosts (a HostRun per run); the deployed
  // version's settings decide where its runs go.
  const onHosts =
    !!draft && placementOf(option?.kind, draft.settings) === "host";
  const deployedOnHosts =
    !!loaded && placementOf(option?.kind, loaded.settings) === "host";
  const place = !draft
    ? ""
    : option?.kind === "sql" && !draft.settings.tag
      ? `Core, connecting with ${draft.settings.connection || "no connection yet"}`
      : option?.kind === "ssh" && !draft.settings.tag
        ? `Over SSH with ${draft.settings.ssh || "no host yet"}`
        : placementSummary(
            option?.kind,
            draft.runtime,
            draft.settings,
            (id) => servers.find((s) => s.id === id)?.name,
          );
  const tabs: [Tab, string][] = [
    ["code", "Code"],
    ["inputs", inputCount ? `Inputs (${inputCount})` : "Inputs"],
    ["dependencies", "Dependencies"],
    ["settings", "Settings"],
    ...(draft?.id ? ([["versions", "Versions"]] as [Tab, string][]) : []),
  ];
  const frameStyle = {
    "--explorer": panes.explorer + "px",
    "--inspector": panes.inspector + "px",
    "--drawer": panes.drawer + "px",
  } as CSSProperties;

  return (
    <div className="studio" data-view={view}>
      {openRun && (
        <WorkflowRunView
          id={openRun}
          onClose={() => {
            setOpenRun("");
            if (draft?.id) void loadRuns(draft.id);
          }}
          onJob={setJob}
        />
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            if (draft?.id) void loadRuns(draft.id);
            void load();
          }}
        />
      )}
      <header className="studio-header">
        {draft && (
          <nav className="crumbs" aria-label="Breadcrumb">
            <ol>
              <li>
                <button
                  type="button"
                  className="crumb-link"
                  onClick={() => {
                    setDraft(null);
                    setLoaded(null);
                    setView("scripts");
                  }}
                >
                  Scripts
                </button>
              </li>
              {draft && <li>{folderName ?? "No folder"}</li>}
              {draft && <li aria-current="page">{draft.name || "Untitled"}</li>}
            </ol>
          </nav>
        )}
        <div className="studio-title">
          <div className="studio-heading">
            <h1>{draft ? draft.name || "Untitled Script" : "Scripts"}</h1>
            <PageStar />
            {draft && option && (
              <span className="studio-lang">
                <span aria-hidden>{languageMark(draft.runtime)}</span>
                {option.label}
              </span>
            )}
            {state && <Badge tone={state.tone}>{state.label}</Badge>}
          </div>
          {draft && (
            <div className="studio-actions">
              {draft.id && (
                <button
                  type="button"
                  onClick={() => {
                    setTab("versions");
                    setView("code");
                  }}
                >
                  <GitCompareArrows size={16} />
                  Compare
                </button>
              )}
              {draft.id && (
                <button
                  type="button"
                  disabled={busy || !canRun}
                  title={`Runs deployed version ${loaded?.version}`}
                  onClick={() =>
                    loaded &&
                    setRunValues(
                      defaults(loaded.schema, loaded.arguments ?? {}),
                    )
                  }
                >
                  <Play size={16} />
                  Run Deployed
                </button>
              )}
              <button
                type="button"
                disabled={busy || (!!draft.id && !dirty)}
                onClick={() => save()}
                aria-keyshortcuts="Control+S"
              >
                <Save size={16} />
                {draft.id ? "Save Draft" : "Save"}
              </button>
              <button
                type="button"
                className="studio-test"
                disabled={busy || running || !canRun}
                onClick={() => void test()}
                aria-keyshortcuts="Control+Enter"
              >
                <FlaskConical size={16} />
                {running ? "Testing…" : "Test Draft"}
              </button>
              {draft.id && (
                <button
                  type="button"
                  className="primary"
                  disabled={busy || (!dirty && !loaded?.draft)}
                  onClick={() =>
                    void act(async () => {
                      if (dirty) await saveDraft();
                      setDeploying(true);
                    })
                  }
                >
                  <Rocket size={16} />
                  Deploy
                </button>
              )}
              <details className="studio-more">
                <summary aria-label="More script actions">
                  <ChevronDown size={16} aria-hidden />
                </summary>
                <div className="studio-menu">
                  <button
                    type="button"
                    onClick={(e) => {
                      e.currentTarget.closest("details")!.open = false;
                      setCreating({ from: draft });
                    }}
                  >
                    <Copy size={16} />
                    Duplicate
                  </button>
                  {draft.id && languages.length > 0 && (
                    <button
                      type="button"
                      onClick={(e) => {
                        e.currentTarget.closest("details")!.open = false;
                        setCopying(true);
                      }}
                    >
                      <LanguagesIcon size={16} />
                      Copy in Another Language
                    </button>
                  )}
                  {draft.id && loaded?.draft && (
                    <button
                      type="button"
                      disabled={busy}
                      onClick={(e) => {
                        e.currentTarget.closest("details")!.open = false;
                        void act(async () => {
                          await api(`/actions/${draft.id}/draft`, "DELETE");
                          await open(draft.id!);
                          setSaved("Draft discarded.");
                        });
                      }}
                    >
                      <Undo2 size={16} />
                      Discard Draft
                    </button>
                  )}
                  {draft.id && (
                    <button
                      type="button"
                      className="danger"
                      onClick={(e) => {
                        e.currentTarget.closest("details")!.open = false;
                        setRemove(true);
                      }}
                    >
                      <Trash2 size={16} />
                      Move to Trash
                    </button>
                  )}
                </div>
              </details>
            </div>
          )}
        </div>
        {draft && (
          <p className="studio-identity" aria-label="Draft status">
            <span>{identity}</span>
            {saved && (
              <span className="success" role="status">
                {saved}
              </span>
            )}
          </p>
        )}
      </header>
      {runtime && !runtime.denoVersion && (
        <p className="notice" role="status">
          Deno is not available on Core, so TypeScript (Deno) scripts cannot
          run. Install Deno 2 or set DENO_BIN.
        </p>
      )}
      <ErrorBox error={error} />
      <div
        className="studio-views"
        role="tablist"
        aria-label="Workspace regions"
      >
        {(
          [
            ["scripts", "Scripts"],
            ["code", "Code"],
            ["inputs", "Test Inputs"],
            ["results", "Results"],
          ] as [View, string][]
        ).map(([id, label]) => (
          <button
            key={id}
            type="button"
            role="tab"
            aria-selected={view === id}
            tabIndex={view === id ? 0 : -1}
            onKeyDown={tabKeys}
            className={view === id ? "active" : ""}
            disabled={id !== "scripts" && !draft}
            onClick={() => setView(id)}
          >
            {label}
          </button>
        ))}
      </div>
      <div
        className="studio-frame"
        style={frameStyle}
        data-explorer={explorerOpen ? "open" : "closed"}
        data-empty={draft ? undefined : "true"}
      >
        <div className="studio-region region-scripts">
          <ScriptExplorer
            scripts={actions.map((a) => ({
              id: a.id,
              name: a.name,
              description: a.description,
              runtime: a.runtime,
              folderId: folderOf[a.id] ?? null,
              lastRun: a.lastRun,
            }))}
            folders={folders}
            selected={draft?.id}
            onOpen={(id) => void open(id)}
            onNew={() => setCreating({})}
            onImport={() => setImporting(true)}
          />
        </div>
        {explorerOpen && (
          <Splitter
            label="Resize the script list"
            area="split-explorer"
            orientation="vertical"
            value={panes.explorer}
            min={180}
            max={420}
            grow={1}
            onChange={(explorer) => resize({ explorer })}
          />
        )}
        {!draft ? (
          <section className="studio-welcome" aria-label="Get started">
            <h2>Write, Test and Deploy Scripts</h2>
            <HelpTip doc="actions">
              Scripts keep a shared draft: test it beside the editor, then
              deploy it as a new version.
            </HelpTip>
            <div className="button-row">
              <button
                type="button"
                className="primary"
                onClick={() => setCreating({})}
              >
                <Plus size={16} />
                New Script
              </button>
              <button type="button" onClick={() => setImporting(true)}>
                <Import size={16} />
                Import From Windmill
              </button>
            </div>
            <dl className="studio-keys">
              <dt>
                <kbd>Ctrl</kbd> + <kbd>Enter</kbd>
              </dt>
              <dd>Test the draft</dd>
              <dt>
                <kbd>Ctrl</kbd> + <kbd>S</kbd>
              </dt>
              <dd>Save the draft</dd>
            </dl>
          </section>
        ) : (
          <>
            <section className="studio-region region-code studio-editor">
              <div className="editor-bar">
                <button
                  type="button"
                  className="icon-button editor-explorer-toggle"
                  aria-label={
                    explorerOpen ? "Hide script list" : "Show script list"
                  }
                  aria-expanded={explorerOpen}
                  onClick={() => setExplorerOpen(!explorerOpen)}
                >
                  {explorerOpen ? (
                    <PanelLeftClose size={17} />
                  ) : (
                    <PanelLeftOpen size={17} />
                  )}
                </button>
                <div
                  className="studio-tabs"
                  role="tablist"
                  aria-label="Script editor"
                >
                  {tabs.map(([id, label]) => (
                    <button
                      key={id}
                      type="button"
                      role="tab"
                      id={"editor-tab-" + id}
                      aria-controls={"editor-panel-" + id}
                      aria-selected={tab === id}
                      tabIndex={tab === id ? 0 : -1}
                      onKeyDown={tabKeys}
                      className={tab === id ? "active" : ""}
                      onClick={() => setTab(id)}
                    >
                      {label}
                    </button>
                  ))}
                </div>
                {draft.id && (
                  <AIHelperButton
                    helper="action_script"
                    node="automation/actions"
                    item={{ kind: "action", id: draft.id, name: draft.name }}
                  />
                )}
              </div>
              <div
                className="script-pane editor-code"
                role="tabpanel"
                id="editor-panel-code"
                aria-labelledby="editor-tab-code"
                hidden={tab !== "code"}
              >
                <Suspense
                  fallback={
                    <div className="code-editor-host loading">
                      Loading editor…
                    </div>
                  }
                >
                  {runtime && (
                    <CodeEditor
                      key={draft.id || "new"}
                      label="Script"
                      value={draft.script}
                      declarations={runtime.declarations}
                      workflow={runtime.workflow}
                      language={language}
                      onChange={(script) =>
                        setDraft((d) => (d ? { ...d, script } : d))
                      }
                      onDiagnostics={setDiagnostics}
                      onCursor={(line, column) => setCursor({ line, column })}
                      shortcuts={{ save: () => save(), run: () => void test() }}
                      jump={jump}
                      collaboration={
                        draft.id
                          ? {
                              actionId: draft.id,
                              onPeers: setPeers,
                              onStatus: setLive,
                              onSaved: (version, by, isDraft) => {
                                if (by !== username)
                                  setSaved(
                                    isDraft
                                      ? `${by} saved the draft.`
                                      : `${by} deployed version ${version}.`,
                                  );
                                // The shared text is already here; refresh
                                // the deployed version and draft details.
                                void api<Action>("/actions/" + draft.id)
                                  .then((a) => {
                                    setLoaded(a);
                                    setDraft((d) =>
                                      d ? { ...d, version: a.version } : d,
                                    );
                                  })
                                  .catch(() => undefined);
                                void load();
                              },
                              onDeleted: (by) => {
                                setError(
                                  `${by} moved this script to the trash.`,
                                );
                                setDraft(null);
                                setLoaded(null);
                                void load();
                              },
                            }
                          : undefined
                      }
                    />
                  )}
                </Suspense>
                <footer className="editor-status">
                  <span>
                    {option?.label ?? draft.runtime}
                    <span className="collab-status" role="status">
                      {draft.id && live === "live" && (
                        <>
                          {" · "}
                          {peers.length === 0 ? (
                            "Live editing"
                          ) : (
                            <>
                              Editing with{" "}
                              {peers.map((p, i) => (
                                <span key={p.id} className="collab-peer">
                                  <i
                                    style={{ background: p.color }}
                                    aria-hidden
                                  />
                                  {p.name}
                                  {i < peers.length - 1 ? ", " : ""}
                                </span>
                              ))}
                            </>
                          )}
                        </>
                      )}
                      {draft.id &&
                        live === "connecting" &&
                        " · Joining live editing…"}
                      {draft.id && live === "offline" && (
                        <span className="warn">
                          {" · "}Live editing disconnected; your text stays here
                        </span>
                      )}
                    </span>
                  </span>
                  <span>
                    Ln {cursor.line}, Col {cursor.column}
                    {" · "}
                    {diagnostics.errors + diagnostics.warnings === 0 ? (
                      "No problems"
                    ) : (
                      <button
                        type="button"
                        className="text-button status-problems"
                        onClick={() =>
                          diagnostics.first &&
                          setJump({ line: diagnostics.first })
                        }
                      >
                        {diagnostics.errors > 0 &&
                          `${diagnostics.errors} ${diagnostics.errors === 1 ? "error" : "errors"}`}
                        {diagnostics.errors > 0 &&
                          diagnostics.warnings > 0 &&
                          ", "}
                        {diagnostics.warnings > 0 &&
                          `${diagnostics.warnings} ${diagnostics.warnings === 1 ? "warning" : "warnings"}`}
                      </button>
                    )}
                  </span>
                </footer>
              </div>
              {tab === "inputs" && (
                <div
                  className="script-pane editor-scroll"
                  role="tabpanel"
                  id="editor-panel-inputs"
                  aria-labelledby="editor-tab-inputs"
                >
                  <SchemaEditor
                    schema={draft.schema}
                    inferred={inferred}
                    onChange={(schema) =>
                      setDraft((d) => (d ? { ...d, schema } : d))
                    }
                  />
                </div>
              )}
              {tab === "dependencies" && (
                <div
                  className="script-pane editor-scroll"
                  role="tabpanel"
                  id="editor-panel-dependencies"
                  aria-labelledby="editor-tab-dependencies"
                >
                  <DependenciesTab
                    actionId={draft.id}
                    workspaceId={loaded?.workspaceId ?? workspace}
                    runtime={draft.runtime}
                    settings={draft.settings}
                    script={draft.script}
                    codebase={draft.codebase}
                    ecosystems={runtime?.ecosystems ?? []}
                    container={option?.kind === "container"}
                    onCodebase={(codebase) =>
                      setDraft((d) => (d ? { ...d, codebase } : d))
                    }
                  />
                </div>
              )}
              {tab === "settings" && (
                <form
                  className="script-pane editor-scroll studio-settings"
                  role="tabpanel"
                  id="editor-panel-settings"
                  aria-labelledby="editor-tab-settings"
                  onSubmit={save}
                >
                  <h3>Script</h3>
                  <div className="form-grid">
                    <Field
                      label="Name"
                      hint="Other scripts import it by this name."
                    >
                      <input
                        value={draft.name}
                        maxLength={80}
                        required
                        onChange={(e) =>
                          setDraft({ ...draft, name: e.target.value })
                        }
                      />
                    </Field>
                    {folders && (
                      <Field label="Folder">
                        <select
                          value={folderId}
                          disabled={busy}
                          onChange={(e) => void moveTo(e.target.value)}
                        >
                          <option value="">No folder</option>
                          {folders.map((f) => (
                            <option key={f.id} value={f.id}>
                              {f.name}
                            </option>
                          ))}
                        </select>
                      </Field>
                    )}
                  </div>
                  <Field label="Description">
                    <input
                      value={draft.description}
                      maxLength={500}
                      onChange={(e) =>
                        setDraft({ ...draft, description: e.target.value })
                      }
                    />
                  </Field>
                  <h3>Where It Runs</h3>
                  {runtime && (
                    <RuntimeFields
                      locked={!!draft.id}
                      runtime={draft.runtime}
                      runtimes={runtime.runtimes}
                      dialects={runtime.dialects}
                      settings={draft.settings}
                      servers={servers}
                      secrets={secrets}
                      onRuntime={(id) =>
                        setDraft((d) => {
                          if (!d) return d;
                          // Swap in the new template unless the script was edited.
                          const untouched =
                            d.script ===
                            templateOf(runtime.runtimes, d.runtime);
                          return {
                            ...d,
                            runtime: id,
                            script: untouched
                              ? templateOf(runtime.runtimes, id)
                              : d.script,
                          };
                        })
                      }
                      onSettings={(settings) =>
                        setDraft((d) => (d ? { ...d, settings } : d))
                      }
                    />
                  )}
                  {deployedOnHosts && loaded && (
                    <HostWaiverRow
                      actionId={loaded.id}
                      version={loaded.version}
                      targets={loaded.settings?.host?.targets}
                    />
                  )}
                  <RuntimeHint runtime={draft.runtime} />
                  <LanguageSummary
                    language={languages.find((l) => l.id === draft.runtime)}
                  />
                  {languages.length > 0 && (
                    <div className="button-row">
                      {draft.id && (
                        <button type="button" onClick={() => setCopying(true)}>
                          <Copy size={16} />
                          Copy in Another Language
                        </button>
                      )}
                      <button type="button" onClick={() => setMatrix(true)}>
                        Compare Languages
                      </button>
                    </div>
                  )}
                  <h3>Defaults</h3>
                  <Field
                    helpDoc="actions"
                    label="Default arguments (JSON)"
                    hint="Merged under the values given at run time; input defaults apply after these."
                  >
                    <textarea
                      className="actions-arguments"
                      rows={4}
                      value={draft.arguments}
                      onChange={(e) =>
                        setDraft({ ...draft, arguments: e.target.value })
                      }
                    />
                  </Field>
                  {draft.id && (
                    <>
                      <h3>Schedules</h3>
                      <ItemSchedules
                        workspace={workspace}
                        target={"action:" + draft.id}
                      />
                    </>
                  )}
                  <HelpTip doc="actions" className="muted small">
                    Settings are part of the draft: save it to keep them, and
                    deploy to use them in runs.
                  </HelpTip>
                </form>
              )}
              {tab === "versions" && draft.id && (
                <div
                  className="script-pane editor-versions"
                  role="tabpanel"
                  id="editor-panel-versions"
                  aria-labelledby="editor-tab-versions"
                >
                  <div className="versions-bar">
                    <Field label="Compare the editor with">
                      <select
                        value={String(compareTo)}
                        onChange={(e) =>
                          setCompareTo(
                            e.target.value === "deployed"
                              ? "deployed"
                              : Number(e.target.value),
                          )
                        }
                      >
                        <option value="deployed">
                          The deployed version ({loaded?.version})
                        </option>
                        {versions.map((v) => (
                          <option key={v.version} value={v.version}>
                            Version {v.version}
                            {v.message ? ` – ${v.message}` : ""}
                          </option>
                        ))}
                      </select>
                    </Field>
                  </div>
                  <div className="versions-diff">
                    <Suspense
                      fallback={
                        <div className="code-editor-host loading">
                          Loading comparison…
                        </div>
                      }
                    >
                      <DiffView
                        original={
                          compareTo === "deployed"
                            ? (loaded?.script ?? "")
                            : compareScript
                        }
                        modified={draft.script}
                        language={language}
                        label="Changes"
                      />
                    </Suspense>
                  </div>
                  {versions.length > 0 && (
                    <ol
                      className="version-history"
                      aria-label="Version history"
                    >
                      {versions.map((v) => (
                        <li key={v.version}>
                          <strong>Version {v.version}</strong>{" "}
                          {v.message || (
                            <span className="muted">no message</span>
                          )}
                          <small className="muted">
                            {" "}
                            · {v.deployedBy}, {formatDateTime(v.deployedAt)}
                          </small>
                        </li>
                      ))}
                    </ol>
                  )}
                </div>
              )}
            </section>
            <Splitter
              label="Resize the test inputs"
              area="split-inspector"
              orientation="vertical"
              value={panes.inspector}
              min={260}
              max={520}
              grow={-1}
              onChange={(inspector) => resize({ inspector })}
            />
            <aside
              className="studio-region region-inputs studio-inspector"
              aria-label="Test inputs"
            >
              <h2>Test Inputs</h2>
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  void test();
                }}
              >
                {normalized(draft.schema) ? (
                  <SchemaForm
                    schema={normalized(draft.schema)}
                    value={values}
                    onChange={setValues}
                  />
                ) : (
                  <p className="muted">
                    {inferred.supported
                      ? "This script takes no inputs."
                      : "This runtime has no main to read: add inputs under Inputs."}
                  </p>
                )}
                {testError && (
                  <p className="inspector-error" role="alert">
                    {testError}
                  </p>
                )}
                <button
                  className="studio-test inspector-test"
                  disabled={busy || running || !canRun}
                >
                  <FlaskConical size={16} />
                  {running ? "Testing…" : "Test Draft"}
                  <kbd>Ctrl</kbd>
                  <kbd>Enter</kbd>
                </button>
              </form>
              <dl className="inspector-facts">
                <dt>Runs on</dt>
                <dd>{place}</dd>
                <dt>Runs as</dt>
                <dd>
                  {onHosts
                    ? `${draft.settings.host?.runAs || "root"} on each Server host`
                    : "Your account, with a token for this run only"}
                </dd>
                <dt>Tests</dt>
                <dd>
                  {draft.id
                    ? `The editor's text, saved as the draft${loaded ? ` on version ${loaded.version}` : ""}`
                    : "Saving creates version 1 first"}
                </dd>
              </dl>
              <p className="inspector-note">
                Tests run with real credentials and can change things, like any
                run.
              </p>
            </aside>
            <Splitter
              label="Resize the results"
              area="split-drawer"
              orientation="horizontal"
              value={panes.drawer}
              min={140}
              max={640}
              grow={-1}
              onChange={(drawer) => resize({ drawer })}
            />
            <div className="studio-region region-results">
              {onHosts ? (
                <HostRunPanel
                  actionId={draft.id}
                  selected={hostRun}
                  onSelect={setHostRun}
                />
              ) : (
                <RunPanel
                  actionId={draft.id}
                  runs={runs}
                  workflowRuns={workflowRuns}
                  selected={selectedRun}
                  onSelect={setSelectedRun}
                  onOpenJob={setJob}
                  onOpenWorkflow={setOpenRun}
                  onChanged={() => {
                    if (draft.id) void loadRuns(draft.id);
                    void load();
                  }}
                />
              )}
            </div>
          </>
        )}
      </div>
      {creating && runtime && (
        <NewScript
          from={creating.from}
          runtimes={runtime.runtimes}
          dialects={runtime.dialects}
          folders={folders}
          folder={folderId}
          servers={servers}
          secrets={secrets}
          languages={languages}
          onCompare={() => setMatrix(true)}
          onClose={() => setCreating(null)}
          onCreate={(e, folder) => {
            setCreating(null);
            begin(e, folder);
          }}
        />
      )}
      {matrix && (
        <LanguageMatrix
          languages={languages}
          onClose={() => setMatrix(false)}
        />
      )}
      {copying && draft && (
        <CopyLanguage
          name={draft.name}
          current={draft.runtime}
          languages={languages}
          onClose={() => setCopying(false)}
          onCopy={copyTo}
        />
      )}
      {importing && runtime && (
        <WindmillImport
          workspace={workspace}
          runtimes={runtime.runtimes}
          servers={servers}
          secrets={secrets}
          onClose={() => setImporting(false)}
          onImported={(first) => {
            setImporting(false);
            void load();
            if (first) void open(first);
          }}
        />
      )}
      {runValues && draft && loaded && (
        <Modal title={"Run " + loaded.name} onClose={() => setRunValues(null)}>
          <form onSubmit={runDeployed}>
            <SchemaForm
              schema={loaded.schema}
              value={runValues}
              onChange={setRunValues}
            />
            <p className="muted small">
              Runs deployed version {loaded.version} with your administrator
              permissions; the draft is not used. Cancel from the results at any
              time.
            </p>
            <div className="form-actions">
              <button type="button" onClick={() => setRunValues(null)}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                <Play size={16} />
                Run
              </button>
            </div>
          </form>
        </Modal>
      )}
      {deploying && draft && loaded && (
        <Modal
          title={"Deploy " + draft.name}
          onClose={() => setDeploying(false)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void deploy();
            }}
          >
            <p>
              The draft becomes version {loaded.version + 1}. Runs, Schedules,
              Procedures and calls use it from now on.
            </p>
            {deployedOnHosts && (
              <p className="notice">
                Deploying turns off Run Without Approval: runs of version{" "}
                {loaded.version + 1} on Server hosts wait for an Approval until
                it is turned on again.
              </p>
            )}
            {loaded.draft && loaded.draft.baseVersion !== loaded.version && (
              <p className="notice">
                The draft started from version {loaded.draft.baseVersion}, but
                version {loaded.version} is deployed. Compare them, then save
                the draft again to deploy over it.
              </p>
            )}
            <Field label="Deploy message" hint="Kept in the version history.">
              <input
                value={deployMessage}
                maxLength={500}
                onChange={(e) => setDeployMessage(e.target.value)}
              />
            </Field>
            <div className="form-actions">
              <button
                type="button"
                onClick={() => {
                  setDeploying(false);
                  setTab("versions");
                }}
              >
                <GitCompareArrows size={16} />
                Compare First
              </button>
              <button className="primary" disabled={busy}>
                <Rocket size={16} />
                Deploy Version {loaded.version + 1}
              </button>
            </div>
          </form>
        </Modal>
      )}
      {remove && draft && (
        <Modal
          title={"Move " + draft.name + " to the trash?"}
          onClose={() => setRemove(false)}
        >
          <p>
            The script moves to its workspace's trash, where an administrator
            can restore it. Its run history remains in Executions.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(false)}>Cancel</button>
            <button className="danger" disabled={busy} onClick={confirmRemove}>
              Move to Trash
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

// RuntimeHint says how a script reaches the API and its inputs.
function RuntimeHint({ runtime }: { runtime: string }) {
  return (
    <HelpTip doc="actions" className="muted small runtime-hint">
      <TerminalSquare size={14} aria-hidden />
      {runtime === "deno" ? (
        <span>
          Type <code>wmi.</code> for API operations;{" "}
          <code>export function main(…)</code> takes inputs and its return value
          is the result.
        </span>
      ) : (
        <span>
          WMI_API_URL, WMI_TOKEN and WMI_ARGS are set for the run; write a
          result to WMI_RESULT.
        </span>
      )}
    </HelpTip>
  );
}

// NewScript asks for what a script needs before its first line: a name,
// a folder and the language it runs in. Copying keeps the original.
function NewScript({
  from,
  runtimes,
  dialects,
  folders,
  folder,
  servers,
  secrets,
  languages,
  onCompare,
  onClose,
  onCreate,
}: {
  languages: Language[];
  onCompare: () => void;
  from?: Editing;
  runtimes: RuntimeOption[];
  dialects: string[];
  folders: ExplorerFolder[] | null;
  folder: string;
  servers: Environment[];
  secrets: string[];
  onClose: () => void;
  onCreate: (e: Editing, folder: string) => void;
}) {
  const [e, setE] = useState<Editing>(
      from
        ? {
            ...from,
            id: undefined,
            version: 0,
            name: (from.name + "_copy").slice(0, 80),
          }
        : { ...blank },
    ),
    [place, setPlace] = useState(folder);
  const ported = !!from && e.runtime !== from.runtime;
  return (
    <Modal
      title={from ? "Copy " + from.name : "New Script"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(ev) => {
          ev.preventDefault();
          onCreate(e, place);
        }}
      >
        <div className="form-grid">
          <Field label="Name" hint="Other scripts import it by this name.">
            <input
              value={e.name}
              maxLength={80}
              required
              autoFocus
              onChange={(ev) => setE({ ...e, name: ev.target.value })}
            />
          </Field>
          {folders && (
            <Field label="Folder">
              <select
                value={place}
                onChange={(ev) => setPlace(ev.target.value)}
              >
                <option value="">No folder</option>
                {folders.map((f) => (
                  <option key={f.id} value={f.id}>
                    {f.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
        </div>
        <Field label="Description">
          <input
            value={e.description}
            maxLength={500}
            onChange={(ev) => setE({ ...e, description: ev.target.value })}
          />
        </Field>
        <RuntimeFields
          runtime={e.runtime}
          runtimes={runtimes}
          dialects={dialects}
          settings={e.settings}
          servers={servers}
          secrets={secrets}
          onRuntime={(id) =>
            setE((d) => ({
              ...d,
              runtime: id,
              // A copy in its own language keeps the code; another language
              // starts from that language's template.
              script:
                from && id === from.runtime
                  ? from.script
                  : templateOf(runtimes, id),
              schema: from
                ? id === from.runtime
                  ? from.schema
                  : declared(from.schema)
                : d.schema,
            }))
          }
          onSettings={(settings) => setE((d) => ({ ...d, settings }))}
        />
        <RuntimeHint runtime={e.runtime} />
        <LanguageSummary language={languages.find((l) => l.id === e.runtime)} />
        {languages.length > 0 && (
          <button type="button" onClick={onCompare}>
            Compare Languages
          </button>
        )}
        {from && (
          <p className="notice">
            {ported
              ? `The copy starts from the ${runtimes.find((r) => r.id === e.runtime)?.label ?? e.runtime} template, with the same inputs and default arguments. Code is not converted: port it from ${from.name}, which stays unchanged.`
              : `The copy has the same code, inputs and settings. ${from.name} stays unchanged.`}
          </p>
        )}
        <HelpTip doc="actions" className="muted small">
          Nothing is saved until you save or test the script; saving makes
          version 1.
        </HelpTip>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={!e.name.trim()}>
            <Plus size={16} />
            {from ? "Create Copy" : "Create Script"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
