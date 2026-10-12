import {
  lazy,
  Suspense,
  useEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import {
  Copy,
  FlaskConical,
  GitCompareArrows,
  PanelLeftClose,
  PanelLeftOpen,
  Play,
  Plus,
  Rocket,
  Save,
  Trash2,
  TerminalSquare,
  Undo2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";
import type { CollabStatus, Peer } from "./collaborate";
import {
  RuntimeFields,
  type RuntimeOption,
  type RuntimeSettings,
} from "./RuntimeFields";
import type { Environment } from "../../lib/api";
import { Facts, Tabs } from "../../components/workspace";
import RunDrawer, { type DrawerRun } from "./RunDrawer";
import {
  CopyLanguage,
  LanguageMatrix,
  LanguageSummary,
  type Language,
} from "./Languages";
import SchemaForm, {
  defaults,
  missing,
  type InputSchema,
  type Values,
} from "./SchemaForm";
import SchemaEditor from "./SchemaEditor";
import ResultView from "./ResultView";
import DependenciesTab, { type Ecosystem } from "./DependenciesTab";
import { ItemSchedules } from "../schedules/Schedules";
import WorkflowRunView, {
  workflowTone,
  type WorkflowRunInfo,
} from "./WorkflowRun";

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

type Run = {
  id: string;
  state: Job["state"];
  actor: string;
  cancelRequested: boolean;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  test: boolean;
  version: number;
  hasResult: boolean;
};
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
// Editing is what the editor holds: a new Action, the draft, or the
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
const tone = (state?: string) =>
  state === "succeeded"
    ? "good"
    : state === "failed"
      ? "bad"
      : state === "running" || state === "pending"
        ? "warn"
        : "neutral";
function parseArguments(text: string) {
  const value = JSON.parse(text || "{}");
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new Error("Arguments must be a JSON object");
  return value as Record<string, unknown>;
}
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

// workspace limits the list to an automation workspace and places new
// Actions in it.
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
    [dialog, setDialog] = useState<"run" | "test" | null>(null),
    [values, setValues] = useState<Values>({}),
    [deploying, setDeploying] = useState(false),
    [deployMessage, setDeployMessage] = useState(""),
    [remove, setRemove] = useState(false),
    [job, setJob] = useState(""),
    [peers, setPeers] = useState<Peer[]>([]),
    [live, setLive] = useState<CollabStatus | "">(""),
    [tab, setTab] = useState<
      "script" | "inputs" | "dependencies" | "settings" | "compare"
    >("script"),
    [testValues, setTestValues] = useState<Values>({}),
    [drawer, setDrawer] = useState<DrawerRun | null>(null),
    [languages, setLanguages] = useState<Language[]>([]),
    [matrix, setMatrix] = useState(false),
    [copying, setCopying] = useState(false),
    [listHidden, setListHidden] = useState(() => {
      try {
        return localStorage.getItem("wmi.actions.listHidden") === "1";
      } catch {
        return false;
      }
    }),
    [inferred, setInferred] = useState({ supported: false, main: false }),
    [versions, setVersions] = useState<Version[]>([]),
    [compareTo, setCompareTo] = useState<number | "deployed">("deployed"),
    [compareScript, setCompareScript] = useState(""),
    [result, setResult] = useState<{ run: Run; value: unknown } | null>(null),
    [workflowRuns, setWorkflowRuns] = useState<WorkflowRunInfo[]>([]),
    [openRun, setOpenRun] = useState("");
  const latest = useRef<Editing | null>(null);
  latest.current = draft;
  async function load() {
    try {
      const [list, rt] = await Promise.all([
        api<Summary[]>(
          "/actions" + (workspace ? "?workspace=" + workspace : ""),
        ),
        runtime
          ? Promise.resolve(runtime)
          : api<typeof runtime>("/actions/runtime"),
      ]);
      setActions(list);
      setRuntime(rt);
      api<Language[]>("/actions/languages")
        .then(setLanguages)
        .catch(() => setLanguages([]));
      setError("");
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
    const timer = setInterval(() => loadRuns(id), 5000);
    return () => clearInterval(timer);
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
  useEffect(() => {
    if (!draft) return;
    let base: Values = {};
    try {
      base = JSON.parse(draft.arguments || "{}");
    } catch {
      base = {};
    }
    setTestValues((v) => ({ ...defaults(draft.schema, base), ...v }));
  }, [draft?.id, JSON.stringify(draft?.schema ?? null)]);
  useEffect(() => {
    if (tab !== "compare" || !draft?.id) return;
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
  // The explorer's visibility is a per-browser preference.
  function toggleList() {
    setListHidden((h) => {
      try {
        localStorage.setItem("wmi.actions.listHidden", h ? "0" : "1");
      } catch {
        // Storage may be unavailable; the choice lasts for this page.
      }
      return !h;
    });
  }
  // chooseRuntime picks a new Action's language, swapping in the new
  // template unless the script was edited.
  function chooseRuntime(id: string) {
    setDraft((d) => {
      if (!d || !runtime) return d;
      const from = runtime.runtimes.find((r) => r.id === d.runtime),
        to = runtime.runtimes.find((r) => r.id === id);
      const untouched =
        d.script === (from?.id === "deno" ? template : from?.template);
      return {
        ...d,
        runtime: id,
        script: untouched
          ? to?.id === "deno"
            ? template
            : to?.template || ""
          : d.script,
      };
    });
  }
  // copyTo opens a new, unsaved Action in another language with this one's
  // name, description, inputs and default arguments. Inputs are kept as
  // declared ones so the new template does not drop them before the script
  // is ported.
  function copyTo(id: string) {
    if (!draft || !runtime) return;
    const to = runtime.runtimes.find((r) => r.id === id);
    const properties = Object.fromEntries(
      Object.entries(draft.schema?.properties ?? {}).map(([k, v]) => {
        const { ["x-wmi-inferred"]: _inferred, ...rest } = v;
        return [k, rest];
      }),
    );
    const schema = draft.schema
      ? { ...draft.schema, properties, "x-wmi-main": false }
      : null;
    const e: Editing = {
      ...blank,
      name: `${draft.name} (${to?.label ?? id})`.slice(0, 80),
      description: draft.description,
      arguments: draft.arguments,
      schema,
      runtime: id,
      script: id === "deno" ? template : to?.template || "",
    };
    const original = draft.name;
    setCopying(false);
    setDraft(e);
    setLoaded(null);
    setBaseline("");
    setRuns([]);
    setDrawer(null);
    setTab("script");
    setSaved(
      `A copy of ${original} in ${to?.label ?? id}, not saved yet. Port the script, choose where it runs and test it before deploying; ${original} is unchanged.`,
    );
  }
  async function open(id: string) {
    setSaved("");
    setError("");
    setDrawer(null);
    setTestValues({});
    setTab("script");
    setCompareTo("deployed");
    try {
      show(await api<Action>("/actions/" + id));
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
  // create saves a new Action as version 1.
  async function create() {
    if (!draft) return;
    const a = await api<Action>("/actions", "POST", {
      ...body(draft),
      version: 0,
      workspaceId: workspace,
    });
    show(a);
    setSaved("Action saved.");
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
  function submit(e?: FormEvent) {
    e?.preventDefault();
    void act(() => (draft?.id ? saveDraft() : create()));
  }
  async function openDialog(mode: "run" | "test") {
    if (!draft) return;
    let a = loaded;
    if (!draft.id) a = (await create()) ?? null;
    else if (mode === "test" && (dirty || !loaded?.draft))
      a = (await saveDraft()) ?? null;
    if (!a) return;
    const source = mode === "test" && a.draft ? a.draft : a;
    setValues(defaults(source.schema, source.arguments ?? {}));
    setDialog(mode);
  }
  async function start(e: FormEvent) {
    e.preventDefault();
    if (!draft?.id || !loaded || !dialog) return;
    await act(async () => {
      const started = await api<Job>(`/actions/${draft.id}/${dialog}`, "POST", {
        version: loaded.version,
        arguments: values,
      });
      setDialog(null);
      const w = await loadRuns(draft.id!);
      // A workflow's run outlives its first replay: follow the run.
      if (isWorkflow(draft.runtime, draft.script) && w?.length)
        setOpenRun(w[0].id);
      else setJob(started.id);
    });
  }
  // testDraft runs the saved draft with the inspector's inputs, saving
  // unsaved changes first, and follows it in the drawer.
  async function testDraft(e?: FormEvent) {
    e?.preventDefault();
    if (!draft?.id || !loaded) return;
    const id = draft.id;
    await act(async () => {
      if (dirty || !loaded.draft) await saveDraft();
      const started = await api<Job>(`/actions/${id}/test`, "POST", {
        version: loaded.version,
        arguments: testValues,
      });
      const w = await loadRuns(id);
      if (isWorkflow(draft.runtime, draft.script) && w?.length)
        setOpenRun(w[0].id);
      else
        setDrawer({
          id: started.id,
          test: true,
          version: loaded.version,
          hasResult: false,
        });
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
  const language =
    runtime?.runtimes.find((r) => r.id === draft?.runtime)?.language ??
    "typescript";
  const canRun = draft?.runtime !== "deno" || !!runtime?.denoVersion;
  const current = runtime?.runtimes.find((r) => r.id === draft?.runtime);
  const languageInfo = languages.find((l) => l.id === draft?.runtime);
  const gaps = draft ? missing(draft.schema, testValues) : [];
  const where = !draft
    ? ""
    : draft.settings.tag
      ? `A worker tagged ${draft.settings.tag}`
      : current?.kind === "deno"
        ? "Core"
        : current?.kind === "sql"
          ? "Core, against the connection's database"
          : current?.kind === "ssh"
            ? "The host in the SSH secret"
            : (servers.find((v) => v.id === draft.settings.environmentId)
                ?.name ?? "No server chosen yet");
  const status = !draft?.id
    ? "New Action: saving makes version 1."
    : [
        `Deployed version ${loaded?.version}`,
        loaded?.draft
          ? `draft saved by ${loaded.draft.updatedBy}, ${new Date(loaded.draft.updatedAt).toLocaleString()}` +
            (loaded.draft.baseVersion !== loaded.version
              ? ` (started from version ${loaded.draft.baseVersion})`
              : "")
          : "no draft",
        dirty ? "unsaved changes" : "",
        draft && isWorkflow(draft.runtime, draft.script)
          ? "durable workflow"
          : "",
      ]
        .filter(Boolean)
        .join(" · ");
  return (
    <>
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
      <SectionTitle
        eyebrow="AUTOMATION"
        title="Actions"
        description="Scripts in TypeScript and other languages, with generated input forms, drafts, tests and results."
        action={
          <button
            className={draft ? undefined : "primary"}
            onClick={() => {
              const e = { ...blank };
              setDraft(e);
              setLoaded(null);
              setBaseline(snapshot(e));
              setRuns([]);
              setSaved("");
              setDrawer(null);
              setTestValues({});
              setTab("script");
            }}
          >
            <Plus size={18} />
            New Action
          </button>
        }
      />
      {runtime && !runtime.denoVersion && (
        <p className="notice" role="status">
          Deno is not available on Core, so Actions cannot run. Install Deno 2
          or set DENO_BIN; you can still write and save Actions.
        </p>
      )}
      <ErrorBox error={error} />
      <div
        className={
          "actions-layout" + (draft && listHidden ? " list-hidden" : "")
        }
      >
        {!(draft && listHidden) && (
          <aside className="actions-list" aria-label="Actions">
            {actions.length === 0 && (
              <p className="muted">
                No Actions yet. Create one to get started.
              </p>
            )}
            {actions.map((a) => (
              <button
                key={a.id}
                className={draft?.id === a.id ? "active" : ""}
                onClick={() => open(a.id)}
              >
                <strong>{a.name}</strong>
                <small>{a.description || "No description"}</small>
                <small className="runtime-label">
                  {runtime?.runtimes.find((r) => r.id === (a.runtime || "deno"))
                    ?.label ?? a.runtime}
                </small>
                {a.lastRun && (
                  <Badge tone={tone(a.lastRun.state)}>{a.lastRun.state}</Badge>
                )}
              </button>
            ))}
          </aside>
        )}
        {!draft ? (
          <Empty title="Write your first Action">
            Actions are scripts with generated input forms, drafts, test runs
            and results. Select one or create a new Action.
          </Empty>
        ) : (
          <div className="action-shell">
            <header className="action-head">
              <div className="action-identity">
                <div className="resource-title">
                  <h2>{draft.name.trim() || "New Action"}</h2>
                  <span className="kind-tag">
                    {current?.label ?? draft.runtime}
                  </span>
                </div>
                <p className="draft-status" aria-label="Draft status">
                  {status}
                </p>
              </div>
              <div className="resource-actions">
                <button
                  type="button"
                  className="icon-button"
                  aria-label={
                    listHidden
                      ? "Show the Actions list"
                      : "Hide the Actions list"
                  }
                  title={
                    listHidden
                      ? "Show the Actions list"
                      : "Hide the Actions list"
                  }
                  aria-pressed={listHidden}
                  onClick={() => toggleList()}
                >
                  {listHidden ? (
                    <PanelLeftOpen size={18} />
                  ) : (
                    <PanelLeftClose size={18} />
                  )}
                </button>
                {draft.id && (
                  <button type="button" onClick={() => setTab("compare")}>
                    <GitCompareArrows size={16} />
                    Compare versions
                  </button>
                )}
                {draft.id && loaded?.draft && (
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() =>
                      void act(async () => {
                        await api(`/actions/${draft.id}/draft`, "DELETE");
                        await open(draft.id!);
                        setSaved("Draft discarded.");
                      })
                    }
                  >
                    <Undo2 size={16} />
                    Discard draft
                  </button>
                )}
                <button
                  type="button"
                  className="primary"
                  disabled={busy || !draft.name.trim()}
                  onClick={() => submit()}
                >
                  <Save size={16} />
                  {draft.id ? "Save draft" : "Save"}
                </button>
                {draft.id && (
                  <button
                    type="button"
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
                <button
                  type="button"
                  disabled={busy || !canRun || !draft.name.trim()}
                  onClick={() => void act(() => openDialog("run"))}
                >
                  <Play size={16} />
                  {draft.id ? "Run deployed" : "Save and run"}
                </button>
              </div>
            </header>
            {saved && (
              <p className="success" role="status">
                {saved}
              </p>
            )}
            {draft.id && live && (
              <p className="collab-status" role="status">
                {live === "connecting" && "Joining live editing…"}
                {live === "offline" &&
                  "Live editing disconnected. Your text stays here; reopen the Action to edit together again."}
                {live === "live" &&
                  (peers.length === 0 ? (
                    "Live: anyone who opens this Action edits it with you."
                  ) : (
                    <>
                      Editing with{" "}
                      {peers.map((p, i) => (
                        <span key={p.id} className="collab-peer">
                          <i style={{ background: p.color }} aria-hidden />
                          {p.name}
                          {i < peers.length - 1 ? ", " : ""}
                        </span>
                      ))}
                      . Changes appear for everyone; save the draft to keep
                      them.
                    </>
                  ))}
              </p>
            )}
            {!draft.id && (
              <section className="rpanel action-create" aria-label="New Action">
                <div className="rpanel-body">
                  <div className="form-grid">
                    <Field label="Name">
                      <input
                        value={draft.name}
                        maxLength={80}
                        required
                        onChange={(e) =>
                          setDraft({ ...draft, name: e.target.value })
                        }
                      />
                    </Field>
                    <Field label="Description">
                      <input
                        value={draft.description}
                        maxLength={500}
                        onChange={(e) =>
                          setDraft({ ...draft, description: e.target.value })
                        }
                      />
                    </Field>
                  </div>
                  {runtime && (
                    <RuntimeFields
                      runtime={draft.runtime}
                      runtimes={runtime.runtimes}
                      dialects={runtime.dialects}
                      settings={draft.settings}
                      servers={servers}
                      secrets={secrets}
                      onRuntime={chooseRuntime}
                      onSettings={(settings) =>
                        setDraft((d) => (d ? { ...d, settings } : d))
                      }
                    />
                  )}
                  <LanguageSummary language={languageInfo} />
                  {languages.length > 0 && (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => setMatrix(true)}
                    >
                      Compare languages
                    </button>
                  )}
                </div>
              </section>
            )}
            <div className="action-work">
              <form className="action-main" onSubmit={submit}>
                <Tabs
                  label="Action editor"
                  active={tab}
                  onChange={(id) => setTab(id as typeof tab)}
                  tabs={[
                    { id: "script", label: "Script" },
                    {
                      id: "inputs",
                      label: Object.keys(draft.schema?.properties ?? {}).length
                        ? `Inputs (${Object.keys(draft.schema!.properties!).length})`
                        : "Inputs",
                    },
                    { id: "dependencies", label: "Dependencies" },
                    ...(draft.id
                      ? [
                          { id: "settings", label: "Settings" },
                          { id: "compare", label: "Compare" },
                        ]
                      : []),
                  ]}
                >
                  <div hidden={tab !== "script"}>
                    <div className="actions-script-label">
                      <span id="script-label">Script</span>
                      {draft.runtime === "deno" ? (
                        <small>
                          <TerminalSquare size={14} /> Type <code>wmi.</code>{" "}
                          for API operations;{" "}
                          <code>export function main(…)</code> takes inputs and
                          its return value is the result.
                        </small>
                      ) : (
                        <small>
                          WMI_API_URL, WMI_TOKEN and WMI_ARGS are set for the
                          run; write a result to WMI_RESULT.
                        </small>
                      )}
                    </div>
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
                          label="Action script"
                          value={draft.script}
                          declarations={runtime.declarations}
                          workflow={runtime.workflow}
                          language={language}
                          onChange={(script) =>
                            setDraft((d) => (d ? { ...d, script } : d))
                          }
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
                                      `${by} moved this Action to the trash.`,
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
                  </div>
                  {tab === "inputs" && (
                    <>
                      <SchemaEditor
                        schema={draft.schema}
                        inferred={inferred}
                        onChange={(schema) =>
                          setDraft((d) => (d ? { ...d, schema } : d))
                        }
                      />
                      <Field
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
                    </>
                  )}
                  {tab === "dependencies" && (
                    <DependenciesTab
                      actionId={draft.id}
                      workspaceId={loaded?.workspaceId ?? workspace}
                      runtime={draft.runtime}
                      settings={draft.settings}
                      script={draft.script}
                      codebase={draft.codebase}
                      ecosystems={runtime?.ecosystems ?? []}
                      container={
                        runtime?.runtimes.find((r) => r.id === draft.runtime)
                          ?.kind === "container"
                      }
                      onCodebase={(codebase) =>
                        setDraft((d) => (d ? { ...d, codebase } : d))
                      }
                    />
                  )}
                  {tab === "compare" && draft.id && (
                    <section aria-label="Compare">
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
                                · {v.deployedBy},{" "}
                                {new Date(v.deployedAt).toLocaleString()}
                              </small>
                            </li>
                          ))}
                        </ol>
                      )}
                    </section>
                  )}
                  {tab === "settings" && draft.id && (
                    <section className="action-settings" aria-label="Settings">
                      <div className="form-grid">
                        <Field label="Name">
                          <input
                            value={draft.name}
                            maxLength={80}
                            required
                            onChange={(e) =>
                              setDraft({ ...draft, name: e.target.value })
                            }
                          />
                        </Field>
                        <Field label="Description">
                          <input
                            value={draft.description}
                            maxLength={500}
                            onChange={(e) =>
                              setDraft({
                                ...draft,
                                description: e.target.value,
                              })
                            }
                          />
                        </Field>
                      </div>
                      {runtime && (
                        <RuntimeFields
                          locked
                          runtime={draft.runtime}
                          runtimes={runtime.runtimes}
                          dialects={runtime.dialects}
                          settings={draft.settings}
                          servers={servers}
                          secrets={secrets}
                          onRuntime={() => undefined}
                          onSettings={(settings) =>
                            setDraft((d) => (d ? { ...d, settings } : d))
                          }
                        />
                      )}
                      <LanguageSummary language={languageInfo} />
                      <div className="button-row">
                        <button
                          type="button"
                          disabled={!languages.length}
                          onClick={() => setCopying(true)}
                        >
                          <Copy size={16} />
                          Copy in another language
                        </button>
                        {languages.length > 0 && (
                          <button
                            type="button"
                            className="text-button"
                            onClick={() => setMatrix(true)}
                          >
                            Compare languages
                          </button>
                        )}
                      </div>
                      <div className="action-danger">
                        <p className="muted">
                          Deleting moves the Action to its workspace&apos;s
                          trash.
                        </p>
                        <button
                          type="button"
                          className="danger"
                          onClick={() => setRemove(true)}
                        >
                          <Trash2 size={16} />
                          Delete
                        </button>
                      </div>
                    </section>
                  )}
                </Tabs>
              </form>
              <aside className="action-inspector" aria-label="Test inputs">
                <h2>Test inputs</h2>
                {!draft.id ? (
                  <p className="muted">
                    Save the Action to test its draft with inputs here.
                  </p>
                ) : (
                  <form onSubmit={testDraft}>
                    <SchemaForm
                      schema={draft.schema}
                      value={testValues}
                      onChange={setTestValues}
                    />
                    <Facts
                      items={[
                        [
                          "Runs as",
                          `${username || "You"}, with administrator permissions`,
                        ],
                        ["Where", where],
                        [
                          "Tests",
                          dirty
                            ? "Your changes, saved as the draft first"
                            : "The saved draft",
                        ],
                      ]}
                    />
                    <p className="muted small">
                      Tests can change things like any run. Each is kept in
                      Recent runs as a draft test; deploying is separate.
                    </p>
                    <button disabled={busy || !canRun || gaps.length > 0}>
                      <FlaskConical size={16} />
                      Test draft
                    </button>
                  </form>
                )}
              </aside>
            </div>
            {drawer && draft.id && (
              <RunDrawer
                actionId={draft.id}
                run={drawer}
                onOpen={setJob}
                onFinished={() => void loadRuns(draft.id!)}
              />
            )}
            {draft.id && workflowRuns.length > 0 && (
              <section className="actions-runs" aria-label="Workflow runs">
                <h3>Workflow runs</h3>
                <div className="table-wrap">
                  <table>
                    <thead>
                      <tr>
                        <th>STARTED</th>
                        <th>STATE</th>
                        <th>REPLAYS</th>
                        <th>BY</th>
                        <th aria-label="Open" />
                      </tr>
                    </thead>
                    <tbody>
                      {workflowRuns.map((w) => (
                        <tr key={w.id}>
                          <td>{new Date(w.createdAt).toLocaleString()}</td>
                          <td>
                            <Badge tone={workflowTone(w.state)}>
                              {w.state}
                            </Badge>{" "}
                            {w.test && <Badge tone="warn">test</Badge>}
                          </td>
                          <td>{w.replays}</td>
                          <td>{w.actor}</td>
                          <td>
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => setOpenRun(w.id)}
                            >
                              Open run
                            </button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </section>
            )}
            {draft.id && (
              <ItemSchedules
                workspace={workspace}
                target={"action:" + draft.id}
              />
            )}
            {draft.id && (
              <section className="actions-runs" aria-label="Recent runs">
                <h3>Recent runs</h3>
                {runs.length === 0 ? (
                  <p className="muted">This Action has not run yet.</p>
                ) : (
                  <div className="table-wrap">
                    <table>
                      <thead>
                        <tr>
                          <th>STARTED</th>
                          <th>STATE</th>
                          <th>OF</th>
                          <th>BY</th>
                          <th aria-label="Output" />
                        </tr>
                      </thead>
                      <tbody>
                        {runs.map((r) => (
                          <tr key={r.id}>
                            <td>{new Date(r.createdAt).toLocaleString()}</td>
                            <td>
                              <Badge tone={tone(r.state)}>
                                {r.cancelRequested && r.state === "running"
                                  ? "cancelling"
                                  : r.state}
                              </Badge>
                            </td>
                            <td>
                              {r.test ? (
                                <Badge tone="warn">draft test</Badge>
                              ) : r.version ? (
                                `version ${r.version}`
                              ) : (
                                ""
                              )}
                            </td>
                            <td>{r.actor}</td>
                            <td>
                              <span className="button-row">
                                <button
                                  type="button"
                                  className="text-button"
                                  onClick={() => setJob(r.id)}
                                >
                                  View output
                                </button>
                                {r.hasResult && (
                                  <button
                                    type="button"
                                    className="text-button"
                                    onClick={() =>
                                      void api<{ result: unknown }>(
                                        `/actions/${draft.id}/runs/${r.id}/result`,
                                      )
                                        .then((x) =>
                                          setResult({
                                            run: r,
                                            value: x.result,
                                          }),
                                        )
                                        .catch((e) => setError(message(e)))
                                    }
                                  >
                                    View result
                                  </button>
                                )}
                              </span>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </section>
            )}
          </div>
        )}
      </div>
      {dialog && draft && loaded && (
        <Modal
          title={
            (dialog === "test" ? "Test " : "Run ") +
            (loaded.draft?.name ?? draft.name)
          }
          onClose={() => setDialog(null)}
        >
          <form onSubmit={start}>
            <SchemaForm
              schema={
                dialog === "test" && loaded.draft
                  ? loaded.draft.schema
                  : loaded.schema
              }
              value={values}
              onChange={setValues}
            />
            <p className="muted small">
              {dialog === "test"
                ? "Runs the saved draft. Tests may change things like any run does."
                : `Runs deployed version ${loaded.version}.`}{" "}
              Actions run with your administrator permissions.{" "}
              {draft.runtime === "deno"
                ? "Commands run on Core."
                : draft.runtime === "sql"
                  ? "The SQL runs on Core against the connection's database."
                  : "A container runs on the chosen server and is removed afterwards."}{" "}
              Cancel from the run log at any time.
            </p>
            <div className="form-actions">
              <button type="button" onClick={() => setDialog(null)}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                {dialog === "test" ? (
                  <FlaskConical size={16} />
                ) : (
                  <Play size={16} />
                )}
                {dialog === "test" ? "Test" : "Run"}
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
              The draft becomes version {loaded.version + 1}. Runs, Procedures
              and calls use it from now on.
            </p>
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
                  setTab("compare");
                }}
              >
                <GitCompareArrows size={16} />
                Compare first
              </button>
              <button className="primary" disabled={busy}>
                <Rocket size={16} />
                Deploy version {loaded.version + 1}
              </button>
            </div>
          </form>
        </Modal>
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
      {result && (
        <Modal
          title={`Result of ${result.run.test ? "a draft test" : "version " + result.run.version}`}
          onClose={() => setResult(null)}
          wide
        >
          <ResultView result={result.value} />
        </Modal>
      )}
      {remove && draft && (
        <Modal
          title={"Delete " + draft.name + "?"}
          onClose={() => setRemove(false)}
        >
          <p>
            The Action moves to its workspace's trash, where an administrator
            can restore it. Its run history remains in Executions.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(false)}>Cancel</button>
            <button className="danger" disabled={busy} onClick={confirmRemove}>
              Delete Action
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
