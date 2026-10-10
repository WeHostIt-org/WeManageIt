import { lazy, Suspense, useEffect, useState, type FormEvent } from "react";
import { Play, Plus, Save, Trash2, TerminalSquare } from "lucide-react";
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

const CodeEditor = lazy(() => import("./CodeEditor"));

type Run = {
  id: string;
  state: Job["state"];
  actor: string;
  cancelRequested: boolean;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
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
type Action = Omit<Summary, "lastRun"> & {
  settings: RuntimeSettings;
  script: string;
  arguments: Record<string, unknown>;
};
type Draft = {
  id?: string;
  version: number;
  runtime: string;
  settings: RuntimeSettings;
  name: string;
  description: string;
  script: string;
  arguments: string;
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
const blank: Draft = {
  version: 0,
  runtime: "deno",
  settings: {},
  name: "",
  description: "",
  script: template,
  arguments: "{}",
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
    [draft, setDraft] = useState<Draft | null>(null),
    [runs, setRuns] = useState<Run[]>([]),
    [runtime, setRuntime] = useState<{
      declarations: string;
      denoVersion: string;
      runtimes: RuntimeOption[];
      dialects: string[];
    } | null>(null),
    [secrets, setSecrets] = useState<string[]>([]),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(""),
    [busy, setBusy] = useState(false),
    [runDialog, setRunDialog] = useState(false),
    [remove, setRemove] = useState(false),
    [job, setJob] = useState(""),
    [peers, setPeers] = useState<Peer[]>([]),
    [live, setLive] = useState<CollabStatus | "">("");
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
      setRuns(await api<Run[]>("/actions/" + id + "/runs"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setDraft(null);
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
  async function open(id: string) {
    setSaved("");
    setError("");
    try {
      const a = await api<Action>("/actions/" + id);
      setDraft({
        id: a.id,
        version: a.version,
        name: a.name,
        description: a.description,
        script: a.script,
        arguments: JSON.stringify(a.arguments, null, 2),
        runtime: a.runtime || "deno",
        settings: a.settings ?? {},
      });
    } catch (e) {
      setError(message(e));
    }
  }
  async function save(e?: FormEvent) {
    e?.preventDefault();
    if (!draft) return;
    setBusy(true);
    setSaved("");
    try {
      const body = {
        name: draft.name,
        description: draft.description,
        script: draft.script,
        arguments: parseArguments(draft.arguments),
        version: draft.version,
        workspaceId: workspace,
        runtime: draft.runtime,
        settings: draft.settings,
      };
      const a = await api<Action>(
        draft.id ? "/actions/" + draft.id : "/actions",
        draft.id ? "PUT" : "POST",
        body,
      );
      setDraft({ ...draft, id: a.id, version: a.version });
      setSaved("Action saved.");
      setError("");
      await load();
      return a;
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function run(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!draft?.id) return;
    const text = String(new FormData(e.currentTarget).get("arguments") || "{}");
    setBusy(true);
    try {
      const started = await api<Job>("/actions/" + draft.id + "/run", "POST", {
        version: draft.version,
        arguments: parseArguments(text),
      });
      setRunDialog(false);
      setJob(started.id);
      setError("");
      await loadRuns(draft.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function confirmRemove() {
    if (!draft?.id) return;
    setBusy(true);
    try {
      await api("/actions/" + draft.id, "DELETE", { version: draft.version });
      setRemove(false);
      setDraft(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const dirtyName = draft && draft.name.trim() === "";
  return (
    <>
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
        description="TypeScript automation with an authenticated API client, run with Deno."
        action={
          <button
            className="primary"
            onClick={() => {
              setDraft({ ...blank });
              setRuns([]);
              setSaved("");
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
      <div className="actions-layout">
        <aside className="actions-list" aria-label="Actions">
          {actions.length === 0 && (
            <p className="muted">No Actions yet. Create one to get started.</p>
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
        {!draft ? (
          <Empty title="Write your first Action">
            Actions are TypeScript scripts with an authenticated API client and
            command execution. Select one or create a new Action.
          </Empty>
        ) : (
          <form className="panel actions-editor" onSubmit={save}>
            <div className="form-grid">
              <Field label="Name">
                <input
                  value={draft.name}
                  maxLength={80}
                  required
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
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
                onRuntime={(id) =>
                  setDraft((d) => {
                    if (!d) return d;
                    const from = runtime.runtimes.find(
                        (r) => r.id === d.runtime,
                      ),
                      to = runtime.runtimes.find((r) => r.id === id);
                    // Swap in the new template unless the script was edited.
                    const untouched =
                      d.script ===
                      (from?.id === "deno" ? template : from?.template);
                    return {
                      ...d,
                      runtime: id,
                      script: untouched
                        ? to?.id === "deno"
                          ? template
                          : to?.template || ""
                        : d.script,
                    };
                  })
                }
                onSettings={(settings) =>
                  setDraft((d) => (d ? { ...d, settings } : d))
                }
              />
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
                      . Changes appear for everyone; saving makes a version.
                    </>
                  ))}
              </p>
            )}
            <div className="actions-script-label">
              <span id="script-label">Script</span>
              {draft.runtime === "deno" ? (
                <small>
                  <TerminalSquare size={14} /> Type <code>wmi.</code> for API
                  operations with inline documentation.
                </small>
              ) : (
                <small>
                  WMI_API_URL, WMI_TOKEN and WMI_ARGS are set for the run.
                </small>
              )}
            </div>
            <Suspense
              fallback={
                <div className="code-editor-host loading">Loading editor…</div>
              }
            >
              {runtime && (
                <CodeEditor
                  key={draft.id || "new"}
                  label="Action script"
                  value={draft.script}
                  declarations={runtime.declarations}
                  language={
                    runtime.runtimes.find((r) => r.id === draft.runtime)
                      ?.language ?? "typescript"
                  }
                  onChange={(script) =>
                    setDraft((d) => (d ? { ...d, script } : d))
                  }
                  collaboration={
                    draft.id
                      ? {
                          actionId: draft.id,
                          onPeers: setPeers,
                          onStatus: setLive,
                          onSaved: (version, by) => {
                            setDraft((d) =>
                              d && d.version < version ? { ...d, version } : d,
                            );
                            if (by !== username)
                              setSaved(`${by} saved version ${version}.`);
                            void load();
                          },
                          onDeleted: (by) => {
                            setError(`${by} moved this Action to the trash.`);
                            setDraft(null);
                            void load();
                          },
                        }
                      : undefined
                  }
                />
              )}
            </Suspense>
            <Field
              label="Default arguments (JSON)"
              hint="Available to the script as args; values supplied when running override these."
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
            <div className="form-actions">
              {saved && <span className="success">{saved}</span>}
              {draft.id && (
                <button
                  type="button"
                  className="danger"
                  onClick={() => setRemove(true)}
                >
                  <Trash2 size={16} />
                  Delete
                </button>
              )}
              <button className="primary" disabled={busy || !!dirtyName}>
                <Save size={16} />
                Save
              </button>
              <button
                type="button"
                disabled={
                  busy || (draft.runtime === "deno" && !runtime?.denoVersion)
                }
                onClick={async () => {
                  const a = await save();
                  if (a) setRunDialog(true);
                }}
              >
                <Play size={16} />
                Save and run
              </button>
            </div>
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
                            <td>{r.actor}</td>
                            <td>
                              <button
                                type="button"
                                className="text-button"
                                onClick={() => setJob(r.id)}
                              >
                                View output
                              </button>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </section>
            )}
          </form>
        )}
      </div>
      {runDialog && draft && (
        <Modal title={"Run " + draft.name} onClose={() => setRunDialog(false)}>
          <form onSubmit={run}>
            <Field
              label="Arguments for this run (JSON)"
              hint="Merged over the default arguments."
            >
              <textarea
                name="arguments"
                className="actions-arguments"
                rows={5}
                defaultValue="{}"
              />
            </Field>
            <p className="muted small">
              Actions run with your administrator permissions.{" "}
              {draft.runtime === "deno"
                ? "Commands run on Core."
                : draft.runtime === "sql"
                  ? "The SQL runs on Core against the connection's database."
                  : "A container runs on the chosen server and is removed afterwards."}{" "}
              Cancel from the run log at any time.
            </p>
            <div className="form-actions">
              <button type="button" onClick={() => setRunDialog(false)}>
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
