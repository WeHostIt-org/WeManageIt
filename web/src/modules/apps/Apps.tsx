import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  lazy,
  Suspense,
  useEffect,
  useMemo,
  useState,
  type FormEvent,
} from "react";
import {
  AppWindow,
  ExternalLink,
  FilePlus,
  Play,
  Rocket,
  Save,
  Trash2,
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
import { useLive } from "../../lib/live";
import { poll } from "../../lib/poll";
import { JobDialog } from "../jobs/Executions";
import type { InputSchema } from "../actions/SchemaForm";
import { tabKeys } from "../../components/workspace";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

const CodeEditor = lazy(() => import("../actions/CodeEditor"));

type Table = {
  name: string;
  connection: string;
  dialect: string;
  table: string;
  operations: string[];
  columns: string[];
};
type Build = {
  id: string;
  version: number;
  preview: boolean;
  state: string;
  jobId: string | null;
  backends: string[];
  error?: string;
  createdBy: string;
  createdAt: string;
  finishedAt: string | null;
};
type App = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  path: string;
  framework: string;
  version: number;
  access: "members" | "anonymous" | "guests";
  runAs: "publisher" | "viewer";
  settings: {
    environmentId?: string;
    timeoutSeconds?: number;
    guestProviders?: string[];
    guestGroups?: string[];
  };
  tables: Table[];
  deployed?: Build;
  publisher: string;
  updatedAt: string;
  updatedBy: string;
  files?: Record<string, string>;
  backends?: {
    name: string;
    file: string;
    runtime: string;
    schema: InputSchema | null;
  }[];
};

// Apps compile against packages the editor cannot see; declare them
// loosely so only the app's own code is checked.
const ambient = `declare module "*.svelte" { const component: any; export default component; }
declare module "*.css";
declare module "react" { export const useState: any, useEffect: any, useMemo: any, useRef: any, useCallback: any, useReducer: any, useContext: any, createContext: any, Fragment: any; const React: any; export default React; }
declare module "react-dom/client" { export const createRoot: any; }
declare module "react/jsx-runtime" { export const jsx: any, jsxs: any, Fragment: any; }
declare module "svelte" { export const mount: any, onMount: any, tick: any; }
declare namespace JSX { interface IntrinsicElements { [name: string]: { [prop: string]: unknown; [handler: \`on\${string}\`]: ((event: any) => void) | undefined } } }
`;

const languageOf = (path: string) =>
  /\.(tsx?|mts)$/.test(path)
    ? "typescript"
    : /\.(jsx?|mjs)$/.test(path)
      ? "javascript"
      : /\.(html|svelte)$/.test(path)
        ? "html"
        : path.endsWith(".css")
          ? "css"
          : path.endsWith(".py")
            ? "python"
            : path.endsWith(".md")
              ? "markdown"
              : "plaintext";

const tone = (state?: string) =>
  state === "succeeded"
    ? "good"
    : state === "failed"
      ? "bad"
      : state === "building"
        ? "warn"
        : "neutral";

function NewApp({
  workspace,
  close,
  created,
}: {
  workspace?: string;
  close: () => void;
  created: (a: App) => void;
}) {
  const [name, setName] = useState(""),
    [path, setPath] = useState(""),
    [framework, setFramework] = useState("react"),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      created(
        await api<App>("/apps", "POST", {
          workspaceId: workspace ?? "",
          name,
          path:
            path ||
            name
              .toLowerCase()
              .replace(/[^a-z0-9]+/g, "-")
              .replace(/^-|-$/g, ""),
          framework,
        }),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="New App" onClose={close}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="App name">
          <input
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field
          label="Path"
          keepHint
          hint="Served at /apps/<path>. Lowercase letters, digits and dashes."
        >
          <input
            value={path}
            onChange={(e) => setPath(e.target.value)}
            placeholder="from the name"
            spellCheck={false}
          />
        </Field>
        <Field label="Framework">
          <select
            value={framework}
            onChange={(e) => setFramework(e.target.value)}
          >
            <option value="react">React</option>
            <option value="svelte">Svelte</option>
            <option value="vanilla">TypeScript, no framework</option>
          </select>
        </Field>
        <HelpTip doc="apps" className="muted small">
          Starts from a template with a frontend, a stylesheet and a backend in
          backend/hello.ts.
        </HelpTip>
        <div className="form-actions">
          <button type="button" onClick={close}>
            Cancel
          </button>
          <button className="primary">Create App</button>
        </div>
      </form>
    </Modal>
  );
}

// Editor edits one app: its files, settings, tables and builds.
// GuestAccess chooses the providers whose guests an app admits, and
// optionally the groups they must be in.
function GuestAccess({
  settings,
  onChange,
}: {
  settings: App["settings"];
  onChange: (s: Partial<App["settings"]>) => void;
}) {
  const [providers, setProviders] = useState<{ id: string; name: string }[]>(
      [],
    ),
    [loaded, setLoaded] = useState(false),
    [groups, setGroups] = useState((settings.guestGroups ?? []).join("\n"));
  useEffect(() => {
    void api<{ providers: { id: string; name: string; guests?: boolean }[] }>(
      "/auth/status",
    )
      .then((s) => setProviders(s.providers.filter((p) => p.guests)))
      .finally(() => setLoaded(true));
  }, []);
  const chosen = settings.guestProviders ?? [];
  return (
    <>
      <Field
        helpDoc="apps"
        label="Guest providers"
        hint="Turn on Guests in a provider's sign-in policy to list it here."
      >
        {loaded && providers.length === 0 ? (
          <p className="muted">No identity provider admits guests yet.</p>
        ) : (
          providers.map((p) => (
            <label className="check" key={p.id}>
              <input
                type="checkbox"
                checked={chosen.includes(p.id)}
                onChange={(e) =>
                  onChange({
                    guestProviders: e.target.checked
                      ? [...chosen, p.id]
                      : chosen.filter((id) => id !== p.id),
                  })
                }
              />{" "}
              {p.name}
            </label>
          ))
        )}
      </Field>
      <Field
        label="Only guests in these groups"
        keepHint
        hint="One group per line, as the provider reports it. Empty admits every guest."
      >
        <textarea
          rows={3}
          value={groups}
          onChange={(e) => {
            setGroups(e.target.value);
            onChange({
              guestGroups: e.target.value
                .split("\n")
                .map((g) => g.trim())
                .filter(Boolean),
            });
          }}
        />
      </Field>
    </>
  );
}

function Editor({
  initial,
  servers,
  secrets,
  onChanged,
  onDeleted,
}: {
  initial: App;
  servers: Environment[];
  secrets: string[];
  onChanged: (a: App) => void;
  onDeleted: () => void;
}) {
  const [app, setApp] = useState(initial),
    [files, setFiles] = useState<Record<string, string>>(initial.files ?? {}),
    [file, setFile] = useState(
      () =>
        Object.keys(initial.files ?? {}).find((p) =>
          /src\/App\.(tsx|svelte)$|src\/main\.ts$/.test(p),
        ) ??
        Object.keys(initial.files ?? {}).sort()[0] ??
        "",
    ),
    [tab, setTab] = useState<"code" | "settings" | "backends" | "builds">(
      "code",
    ),
    [types, setTypes] = useState(""),
    [builds, setBuilds] = useState<Build[]>([]),
    [watch, setWatch] = useState<{ build: string; preview: boolean } | null>(
      null,
    ),
    [previewing, setPreviewing] = useState(""),
    [job, setJob] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const dirty = useMemo(
    () => JSON.stringify(files) !== JSON.stringify(app.files ?? {}),
    [files, app.files],
  );
  const paths = Object.keys(files).sort();
  const loadBuilds = () =>
    api<Build[]>(`/apps/${app.id}/builds`)
      .then(setBuilds)
      .catch(() => undefined);
  useEffect(() => void loadBuilds(), [app.id]);
  useLive([`api:/apps/${app.id}`, ...(job ? [`job:${job}`] : [])], loadBuilds);
  // The editor's types follow the backends and tables.
  useEffect(() => {
    const timer = setTimeout(() => {
      api<{ types: string }>("/apps/types", "POST", {
        files,
        tables: app.tables.map((t) => t.name),
      })
        .then((t) => setTypes(t.types))
        .catch(() => undefined);
      void import("../actions/CodeEditor").then((m) => m.syncModels(files));
    }, 500);
    return () => clearTimeout(timer);
  }, [files, app.tables]);
  // A build being watched: show it when it finishes.
  useEffect(() => {
    if (!watch) return;
    return poll(async () => {
      const list = await api<Build[]>(`/apps/${app.id}/builds`).catch(
        () => null,
      );
      if (!list) return;
      setBuilds(list);
      const b = list.find((x) => x.id === watch.build);
      if (!b || b.state === "building") return;
      setWatch(null);
      if (b.state === "failed") setError(b.error || "The build failed");
      else if (watch.preview) setPreviewing(b.id);
      else {
        setNotice(`Deployed version ${b.version}.`);
        const fresh = await api<App>(`/apps/${app.id}`);
        setApp(fresh);
        onChanged(fresh);
      }
    }, 1000);
  }, [watch]);
  async function act(work: () => Promise<void>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await work();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const save = () =>
    act(async () => {
      const out = await api<App>(`/apps/${app.id}`, "PUT", {
        name: app.name,
        description: app.description,
        path: app.path,
        files,
        access: app.access,
        runAs: app.runAs,
        settings: app.settings,
        tables: app.tables,
        version: app.version,
      });
      setApp(out);
      setFiles(out.files ?? files);
      onChanged(out);
      setNotice("App saved.");
    });
  const queue = (path: string, body: unknown, preview: boolean) =>
    act(async () => {
      const res = await fetch("/api" + path, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: JSON.stringify(body),
      });
      const out = await res.json();
      if (!res.ok) throw new Error(out.error ?? res.statusText);
      setWatch({ build: res.headers.get("X-WMI-Build") ?? "", preview });
      setNotice(preview ? "Building a preview…" : "Building and deploying…");
      void loadBuilds();
    });
  const setTable = (i: number, patch: Partial<Table>) =>
    setApp({
      ...app,
      tables: app.tables.map((t, j) => (j === i ? { ...t, ...patch } : t)),
    });
  return (
    <div className="panel apps-editor">
      <p className="muted small" aria-label="App status">
        Version {app.version}
        {app.deployed
          ? ` · deployed version ${app.deployed.version} by ${app.publisher}`
          : " · not deployed"}
        {dirty ? " · unsaved changes" : ""}
      </p>
      <div className="form-grid">
        <Field label="Name">
          <input
            value={app.name}
            onChange={(e) => setApp({ ...app, name: e.target.value })}
          />
        </Field>
        <Field helpDoc="apps" label="Path" hint={"/apps/" + app.path}>
          <input
            value={app.path}
            onChange={(e) => setApp({ ...app, path: e.target.value })}
            spellCheck={false}
          />
        </Field>
      </div>
      <Field label="Description">
        <input
          value={app.description}
          onChange={(e) => setApp({ ...app, description: e.target.value })}
        />
      </Field>
      <div className="tabs" role="tablist" aria-label="App sections">
        {(["code", "settings", "backends", "builds"] as const).map((t) => (
          <button
            key={t}
            type="button"
            role="tab"
            aria-selected={tab === t}
            tabIndex={tab === t ? 0 : -1}
            onKeyDown={tabKeys}
            className={tab === t ? "active" : ""}
            onClick={() => setTab(t)}
          >
            {t === "code"
              ? "Code"
              : t === "settings"
                ? "Settings"
                : t === "backends"
                  ? "Backends"
                  : "Builds"}
          </button>
        ))}
      </div>
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {tab === "code" && (
        <div className="apps-code">
          <nav className="apps-files" aria-label="Files">
            <ul>
              {paths.map((p) => (
                <li key={p}>
                  <button
                    type="button"
                    aria-current={p === file ? "true" : undefined}
                    onClick={() => setFile(p)}
                  >
                    {p}
                  </button>
                </li>
              ))}
            </ul>
            <div className="form-actions">
              <button
                type="button"
                onClick={() => {
                  const p = prompt(
                    "New file path, such as src/Chart.tsx or backend/orders.ts",
                  )?.trim();
                  if (!p) return;
                  setFiles({ ...files, [p]: files[p] ?? "" });
                  setFile(p);
                }}
              >
                <FilePlus size={15} /> New File
              </button>
              {file && (
                <button
                  type="button"
                  onClick={() => {
                    const p = prompt("Rename " + file + " to", file)?.trim();
                    if (!p || p === file) return;
                    const next = { ...files, [p]: files[file] };
                    delete next[file];
                    setFiles(next);
                    setFile(p);
                  }}
                >
                  Rename
                </button>
              )}
              {file && (
                <button
                  type="button"
                  className="danger"
                  onClick={() => {
                    const next = { ...files };
                    delete next[file];
                    setFiles(next);
                    setFile(Object.keys(next).sort()[0] ?? "");
                  }}
                >
                  Delete File
                </button>
              )}
            </div>
          </nav>
          <div className="apps-source">
            {file ? (
              <Suspense
                fallback={
                  <LoadingPlaceholder
                    label="Loading the editor…"
                    kind="detail"
                  />
                }
              >
                <CodeEditor
                  key={file}
                  path={file}
                  label={"Source of " + file}
                  value={files[file] ?? ""}
                  language={languageOf(file)}
                  declarations={ambient + types}
                  onChange={(v) => setFiles((f) => ({ ...f, [file]: v }))}
                />
              </Suspense>
            ) : (
              <p className="muted">Add a file.</p>
            )}
          </div>
        </div>
      )}
      {tab === "settings" && (
        <div className="apps-settings">
          <Field label="Who can use it">
            <select
              value={app.access}
              onChange={(e) =>
                setApp({ ...app, access: e.target.value as App["access"] })
              }
            >
              <option value="members">
                Signed-in members of the workspace
              </option>
              <option value="anonymous">
                Anyone, without signing in (when anonymous apps are allowed)
              </option>
              <option value="guests">
                Members, and guests from chosen identity providers
              </option>
            </select>
          </Field>
          {app.access === "guests" && (
            <GuestAccess
              settings={app.settings}
              onChange={(s) =>
                setApp({ ...app, settings: { ...app.settings, ...s } })
              }
            />
          )}
          <Field
            label="Backends run as"
            keepHint
            hint="The publisher is whoever deployed the app last; viewers must be administrators."
          >
            <select
              value={app.runAs}
              onChange={(e) =>
                setApp({ ...app, runAs: e.target.value as App["runAs"] })
              }
            >
              <option value="publisher">The publisher</option>
              <option value="viewer">The person using the app</option>
            </select>
          </Field>
          <Field label="Backend timeout (seconds)">
            <input
              type="number"
              min={1}
              max={300}
              value={app.settings.timeoutSeconds || 60}
              onChange={(e) =>
                setApp({
                  ...app,
                  settings: {
                    ...app.settings,
                    timeoutSeconds: Number(e.target.value),
                  },
                })
              }
            />
          </Field>
          <Field label="Server for Python backends">
            <select
              value={app.settings.environmentId ?? ""}
              onChange={(e) =>
                setApp({
                  ...app,
                  settings: {
                    ...app.settings,
                    environmentId: e.target.value || undefined,
                  },
                })
              }
            >
              <option value="">None</option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <section className="apps-tables" aria-label="Tables">
            <h3>Tables</h3>
            <HelpTip doc="apps" className="muted small">
              The app reads and writes these with table(name), only as allowed
              here.
            </HelpTip>
            {app.tables.map((t, i) => (
              <fieldset
                key={i}
                className="apps-table"
                aria-label={"Table " + (t.name || i + 1)}
              >
                <div className="form-grid">
                  <Field label="Name in the app">
                    <input
                      value={t.name}
                      onChange={(e) => setTable(i, { name: e.target.value })}
                    />
                  </Field>
                  <Field label="Table">
                    <input
                      value={t.table}
                      onChange={(e) => setTable(i, { table: e.target.value })}
                      placeholder="public.orders"
                    />
                  </Field>
                  <Field label="Connection">
                    <select
                      value={t.connection}
                      onChange={(e) =>
                        setTable(i, { connection: e.target.value })
                      }
                    >
                      <option value="">Choose a shared secret</option>
                      {secrets.map((s) => (
                        <option key={s}>{s}</option>
                      ))}
                    </select>
                  </Field>
                  <Field label="Database">
                    <select
                      value={t.dialect}
                      onChange={(e) => setTable(i, { dialect: e.target.value })}
                    >
                      <option value="postgresql">PostgreSQL</option>
                      <option value="mysql">MySQL</option>
                    </select>
                  </Field>
                </div>
                <div
                  className="apps-operations"
                  role="group"
                  aria-label="Allowed operations"
                >
                  {["select", "insert", "update", "delete"].map((op) => (
                    <label key={op} className="check">
                      <input
                        type="checkbox"
                        checked={t.operations.includes(op)}
                        onChange={(e) =>
                          setTable(i, {
                            operations: e.target.checked
                              ? [...t.operations, op]
                              : t.operations.filter((x) => x !== op),
                          })
                        }
                      />{" "}
                      {op}
                    </label>
                  ))}
                </div>
                <Field
                  label="Columns"
                  hint="Comma-separated; empty for every column."
                >
                  <input
                    value={t.columns.join(", ")}
                    onChange={(e) =>
                      setTable(i, {
                        columns: e.target.value
                          .split(",")
                          .map((x) => x.trim())
                          .filter(Boolean),
                      })
                    }
                  />
                </Field>
                <button
                  type="button"
                  className="danger"
                  onClick={() =>
                    setApp({
                      ...app,
                      tables: app.tables.filter((_, j) => j !== i),
                    })
                  }
                >
                  Remove Table
                </button>
              </fieldset>
            ))}
            <button
              type="button"
              onClick={() =>
                setApp({
                  ...app,
                  tables: [
                    ...app.tables,
                    {
                      name: "",
                      connection: "",
                      dialect: "postgresql",
                      table: "",
                      operations: ["select"],
                      columns: [],
                    },
                  ],
                })
              }
            >
              Add Table
            </button>
          </section>
        </div>
      )}
      {tab === "backends" && (
        <section aria-label="Backends">
          <HelpTip doc="apps" className="muted small">
            Files in backend/ are the app's backends: the frontend calls
            backend.&lt;name&gt;(args) from the wmi module, typed from each
            backend's main.
          </HelpTip>
          <ul className="apps-backends">
            {(app.backends ?? []).map((b) => (
              <li key={b.name}>
                <code>backend.{b.name}</code> · {b.runtime} ·{" "}
                {Object.keys(b.schema?.properties ?? {}).join(", ") ||
                  "no inputs"}
              </li>
            ))}
          </ul>
        </section>
      )}
      {tab === "builds" && (
        <TableWrap>
          <table aria-label="Builds">
            <thead>
              <tr>
                <th>STARTED</th>
                <th>STATE</th>
                <th>VERSION</th>
                <th>BY</th>
                <th aria-label="Execution" />
              </tr>
            </thead>
            <tbody>
              {builds.map((b) => (
                <tr key={b.id}>
                  <td>{formatDateTime(b.createdAt)}</td>
                  <td>
                    <Badge tone={tone(b.state)}>{b.state}</Badge>{" "}
                    {b.preview && <Badge>preview</Badge>}
                    {app.deployed?.id === b.id && (
                      <Badge tone="good">deployed</Badge>
                    )}
                  </td>
                  <td>{b.version}</td>
                  <td>{b.createdBy}</td>
                  <td>
                    {b.jobId && (
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => setJob(b.jobId!)}
                      >
                        View Output
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <div className="form-actions apps-actions">
        <button
          type="button"
          className="danger"
          disabled={busy}
          onClick={() =>
            act(async () => {
              await api(`/apps/${app.id}`, "DELETE", { version: app.version });
              onDeleted();
            })
          }
        >
          <Trash2 size={16} /> Delete
        </button>
        {app.deployed && (
          <a
            className="button"
            href={"/apps/" + app.path}
            target="_blank"
            rel="noreferrer"
          >
            <ExternalLink size={16} /> Open app
          </a>
        )}
        <button
          type="button"
          disabled={busy || !!watch}
          onClick={() => void queue(`/apps/${app.id}/preview`, { files }, true)}
        >
          <Play size={16} /> Preview
        </button>
        <Button
          busyLabel="Saving…"
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => save()}
        >
          <Save size={16} /> Save
        </Button>
        <button
          type="button"
          disabled={busy || dirty || !!watch}
          onClick={() =>
            void queue(
              `/apps/${app.id}/deploy`,
              { version: app.version },
              false,
            )
          }
        >
          <Rocket size={16} /> Deploy
        </button>
      </div>
      {previewing && (
        <Modal
          title={`Preview: ${app.name}`}
          onClose={() => setPreviewing("")}
          wide
        >
          <iframe
            className="apps-preview"
            title={"Preview of " + app.name}
            src={`/apps/${app.path}?preview=${previewing}`}
          />
        </Modal>
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </div>
  );
}

// Apps lists the workspace's full-code apps and edits one.
export default function Apps({
  workspace,
  servers = [],
}: {
  workspace?: string;
  servers?: Environment[];
}) {
  const [list, setList] = useState<App[]>([]),
    [open, setOpen] = useState<App | null>(null),
    [creating, setCreating] = useState(false),
    [secrets, setSecrets] = useState<string[]>([]),
    [anonymous, setAnonymous] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      const [apps, settings, values] = await Promise.all([
        api<App[]>("/apps" + (workspace ? "?workspace=" + workspace : "")),
        api<{ anonymous: boolean }>("/apps/settings"),
        api<{ name: string }[]>("/stack-values").catch(() => []),
      ]);
      setList(apps);
      setAnonymous(settings.anonymous);
      setSecrets(values.map((v) => v.name));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setOpen(null);
    void load();
  }, [workspace]);
  const show = async (id: string) => {
    try {
      setOpen(await api<App>("/apps/" + id));
    } catch (e) {
      setError(message(e));
    }
  };
  // #Apps?app=<id> (the desktop app's list) opens that app's editor.
  useEffect(() => {
    function fromHash() {
      const [page, query] = location.hash.slice(1).split("?");
      if (decodeURIComponent(page) !== "Apps" || !query) return;
      const id = new URLSearchParams(query).get("app");
      if (!id) return;
      history.replaceState(null, "", "#Apps");
      void show(id);
    }
    fromHash();
    window.addEventListener("hashchange", fromHash);
    return () => window.removeEventListener("hashchange", fromHash);
  }, []);
  return (
    <>
      <SectionTitle
        helpDoc="apps"
        eyebrow="AUTOMATION"
        title="Apps"
        description="Internal apps with React, Svelte or plain TypeScript frontends, backends that run on your workers, and permitted data tables."
        action={
          <button className="primary" onClick={() => setCreating(true)}>
            <AppWindow size={16} /> New App
          </button>
        }
      />
      <ErrorBox error={error} />
      <label className="check apps-anonymous">
        <input
          type="checkbox"
          checked={anonymous}
          onChange={(e) =>
            void api<{ anonymous: boolean }>("/apps/settings", "PUT", {
              anonymous: e.target.checked,
            })
              .then((s) => setAnonymous(s.anonymous))
              .catch((err) => setError(message(err)))
          }
        />{" "}
        Allow apps to be published to anyone, without signing in
      </label>
      {list.length === 0 && !open ? (
        <Empty
          title="No Apps Yet"
          action={
            <button type="button" onClick={() => setCreating(true)}>
              New App
            </button>
          }
        >
          <HelpTip as="span" doc="apps">
            Create one with New App, or push one with wmi apps push.
          </HelpTip>
        </Empty>
      ) : (
        <div className="flows-layout">
          <aside className="flows-list" aria-label="Apps">
            {list.map((a) => (
              <button
                key={a.id}
                type="button"
                className={"flows-item" + (open?.id === a.id ? " active" : "")}
                onClick={() => void show(a.id)}
              >
                <strong>{a.name}</strong>
                <span>
                  {a.framework} · /apps/{a.path}
                </span>
                {a.deployed ? (
                  <Badge tone="good">deployed v{a.deployed.version}</Badge>
                ) : (
                  <Badge>not deployed</Badge>
                )}
              </button>
            ))}
          </aside>
          {open ? (
            <Editor
              key={open.id}
              initial={open}
              servers={servers}
              secrets={secrets}
              onChanged={() => void load()}
              onDeleted={() => {
                setOpen(null);
                void load();
              }}
            />
          ) : (
            <Empty
              title="Choose or Create an App"
              action={
                <button type="button" onClick={() => setCreating(true)}>
                  New App
                </button>
              }
            >
              <HelpTip as="span" doc="apps">
                Apps are served at /apps/&lt;path&gt; in a sandbox.
              </HelpTip>
            </Empty>
          )}
        </div>
      )}
      {creating && (
        <NewApp
          workspace={workspace}
          close={() => setCreating(false)}
          created={(a) => {
            setCreating(false);
            setOpen(a);
            void load();
          }}
        />
      )}
    </>
  );
}
