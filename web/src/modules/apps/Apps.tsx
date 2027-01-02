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
  Sparkles,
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
import { useLeaveGuard } from "../../components/useLeaveGuard";
import { poll } from "../../lib/poll";
import { JobDialog } from "../jobs/Executions";
import type { InputSchema } from "../actions/SchemaForm";
import { Tabs } from "../../components/workspace";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import {
  AIPanel,
  ProposedChange,
  useAIPanel,
  type Proposal,
} from "../aisessions/AIPanel";
import type { Draft } from "../aisessions/api";
import type { App, Build } from "./types";
import { Reports, WorkspaceStart } from "./Reports";
import { queueBuild } from "./builds";
import { Files } from "./Files";
import { AppSettings, Builds } from "./Settings";

const Builder = lazy(() =>
  import("./builder/Builder").then((m) => ({ default: m.Builder })),
);

const frameworks: Record<string, string> = {
  visual: "Drag and Drop",
  react: "React",
  svelte: "Svelte",
  vanilla: "TypeScript",
};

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
    [framework, setFramework] = useState("visual"),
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
        <Field label="Built With">
          <select
            value={framework}
            onChange={(e) => setFramework(e.target.value)}
          >
            <option value="visual">Drag and Drop</option>
            <option value="react">React</option>
            <option value="svelte">Svelte</option>
            <option value="vanilla">TypeScript, no framework</option>
          </select>
        </Field>
        <HelpTip doc="apps" className="muted small">
          {framework === "visual"
            ? "Drag components onto a page and fill them from your scripts, Flows and tables. Nothing to install."
            : "Starts from a template with a frontend, a stylesheet and a backend in backend/hello.ts."}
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
function Editor({
  initial,
  servers,
  secrets,
  onChanged,
  onDeleted,
  onOpenSession,
}: {
  initial: App;
  servers: Environment[];
  secrets: string[];
  onChanged: (a: App) => void;
  onDeleted: () => void;
  onOpenSession?: (id: string) => void;
}) {
  const aiShown = useAIPanel(initial.workspaceId),
    [aiOpen, setAiOpen] = useState(false),
    [proposal, setProposal] = useState<Proposal | null>(null);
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
    [tab, setTab] = useState<
      "code" | "settings" | "backends" | "reports" | "builds"
    >("code"),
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
  useLeaveGuard(dirty, "This App");
  const aiDraft: Draft = {
    name: app.name,
    description: app.description,
    files,
    framework: app.framework,
    path: app.path,
  };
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
      setWatch({ build: await queueBuild(path, body), preview });
      setNotice(preview ? "Building a preview…" : "Building and deploying…");
      void loadBuilds();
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
      <Tabs
        label="App sections"
        tabs={[
          { id: "code", label: "Code" },
          { id: "settings", label: "Settings" },
          { id: "backends", label: "Backends" },
          { id: "reports", label: "Reports" },
          { id: "builds", label: "Builds" },
        ]}
        active={tab}
        onChange={(id) => setTab(id as typeof tab)}
      >
        <ErrorBox error={error} />
        {notice && (
          <div className="notice" role="status">
            {notice}
          </div>
        )}
        {tab === "code" && aiShown && !aiOpen && (
          <div className="apps-ai-open">
            <button type="button" onClick={() => setAiOpen(true)}>
              <Sparkles size={16} aria-hidden="true" /> AI
            </button>
          </div>
        )}
        {tab === "code" && (
          <div
            className="apps-code"
            data-ai={aiOpen && aiShown ? "true" : undefined}
          >
            <Files
              files={files}
              file={file}
              types={types}
              setFiles={setFiles}
              setFile={setFile}
              instead={
                proposal && (
                  <ProposedChange
                    proposal={proposal}
                    draft={aiDraft}
                    onAccept={(p) => {
                      const next = p.files ?? {};
                      setProposal(null);
                      setFiles(next);
                      if (!(file in next)) setFile(Object.keys(next).sort()[0]);
                    }}
                  />
                )
              }
            />
            {aiOpen && aiShown && (
              <aside className="apps-ai" aria-label="AI">
                <AIPanel
                  workspaceId={app.workspaceId}
                  kind="app"
                  itemId={app.id}
                  draft={aiDraft}
                  onProposal={setProposal}
                  onOpenSession={onOpenSession}
                  onClose={() => setAiOpen(false)}
                />
              </aside>
            )}
          </div>
        )}
        {tab === "settings" && (
          <>
            <AppSettings
              app={app}
              setApp={setApp}
              servers={servers}
              secrets={secrets}
            />
            <WorkspaceStart app={app} onChanged={setApp} />
          </>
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
        {tab === "reports" && <Reports app={app} />}
        {tab === "builds" && (
          <Builds app={app} builds={builds} onOutput={setJob} />
        )}
      </Tabs>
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
  onOpenSession,
}: {
  workspace?: string;
  servers?: Environment[];
  // onOpenSession opens a session of the AI panel on its own page.
  onOpenSession?: (id: string) => void;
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
  if (open?.framework === "visual")
    return (
      <Suspense
        fallback={
          <LoadingPlaceholder label="Loading the app builder…" kind="detail" />
        }
      >
        <Builder
          key={open.id}
          initial={open}
          servers={servers}
          secrets={secrets}
          onBack={() => setOpen(null)}
          onChanged={() => void load()}
          onDeleted={() => {
            setOpen(null);
            void load();
          }}
          onOpenSession={onOpenSession}
        />
      </Suspense>
    );
  return (
    <>
      <SectionTitle
        helpDoc="apps"
        eyebrow="AUTOMATION"
        title="Apps"
        description="Internal apps you drag together from components, or write with React, Svelte or plain TypeScript."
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
                  {frameworks[a.framework] ?? a.framework} · /apps/{a.path}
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
              onOpenSession={onOpenSession}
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
