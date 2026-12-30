// DbtProjects imports dbt projects from Git or a folder, draws the graph
// of their models with what the newest runs did, edits their files, and
// builds them on workers or Docker servers, by hand or on a schedule.
import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import {
  FileCode2,
  FolderInput,
  GitBranch,
  Play,
  RefreshCw,
  Settings2,
  Square,
} from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { formatDateTime, shownZone } from "../../../lib/datetime";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../../components/ui";
import { Ago, Facts, Panel, Status } from "../../../components/workspace";
import { HelpTip } from "../../../components/HelpTip";
import { confirmAction } from "../../../components/ConfirmDialog";
import type { Workspace } from "../../workspaces/shared";
import type { ConnectionResource } from "../Connections";
import { LogView } from "../../jobs/LogView";
import { ModelGraph, type GraphNode } from "./ModelGraph";
import {
  commandOf,
  kindOf,
  nodeState,
  outcome,
  projectPaths,
  seconds,
  testText,
  type DbtDetail,
  type DbtNode,
  type DbtProject,
  type DbtRun,
  type DbtSettings,
} from "./dbt";

const CodeEditor = lazy(() => import("../../actions/CodeEditor"));

const running = (r?: DbtRun | null) =>
  r?.state === "pending" || r?.state === "running";
const zones = () => {
  try {
    return Intl.supportedValuesOf("timeZone");
  } catch {
    return [];
  }
};

function graphNodes(d: DbtDetail): GraphNode[] {
  return d.graph.map((n) => {
    const state = nodeState(n);
    return {
      id: n.id,
      name: n.name,
      reads: n.reads ?? [],
      meta: kindOf(n),
      open: true,
      status: state && <Status tone={state.tone}>{state.text}</Status>,
    };
  });
}

function ProjectForm({
  workspace,
  project,
  onSaved,
  onDeleted,
  onClose,
}: {
  workspace: Workspace;
  project: DbtDetail | null;
  onSaved: (d: DbtDetail) => void;
  onDeleted: () => void;
  onClose: () => void;
}) {
  const [source, setSource] = useState<"git" | "files">(
      project && !project.url ? "files" : "git",
    ),
    [v, setV] = useState<DbtSettings>({
      name: project?.name ?? "",
      description: project?.description ?? "",
      url: project?.url ?? "",
      branch: project?.branch || "main",
      folder: project?.folder ?? "",
      gitUser: project?.gitUser ?? "",
      connection: project?.connection ?? "",
      schema: project?.schema ?? "analytics",
      threads: project?.threads ?? 4,
      timeoutMinutes: project?.timeoutMinutes ?? 60,
      tag: project?.tag ?? "",
      environmentId: project?.environmentId ?? "",
      schedule: project?.schedule ?? "",
      timezone: project?.timezone || shownZone() || "UTC",
      scheduleSelect: project?.scheduleSelect ?? "",
      pullFirst: project?.pullFirst ?? true,
    }),
    [token, setToken] = useState(""),
    [files, setFiles] = useState<Record<string, string> | null>(null),
    [runsOn, setRunsOn] = useState<"default" | "tag" | "server">(
      project?.tag ? "tag" : project?.environmentId ? "server" : "default",
    ),
    [resources, setResources] = useState<ConnectionResource[]>([]),
    [servers, setServers] = useState<Environment[]>([]),
    [tags, setTags] = useState<string[]>([]),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const set = (patch: Partial<DbtSettings>) =>
    setV((x) => ({ ...x, ...patch }));
  useEffect(() => {
    void api<ConnectionResource[]>(
      `/connection-resources?workspaceId=${workspace.id}`,
    )
      .then((l) => setResources(l.filter((r) => r.type === "postgresql")))
      .catch((e) => setError(message(e)));
    void api<Environment[]>("/environments")
      .then((l) => setServers(l.filter((s) => s.kind !== "kubernetes")))
      .catch(() => {});
    void api<{ tags: string[] }[]>("/worker-groups")
      .then((l) => setTags([...new Set(l.flatMap((g) => g.tags))]))
      .catch(() => {});
    if (!project)
      // A project usually builds where the workspace's data tables are.
      void api<{ resource?: string }>(`/workspaces/${workspace.id}/datatables`)
        .then((d) => d.resource && set({ connection: d.resource }))
        .catch(() => {});
  }, [workspace.id]);
  const choose = async (list: File[]) => {
    const byPath = new Map(
      list.map((f) => [f.webkitRelativePath || f.name, f] as const),
    );
    const wanted = projectPaths([...byPath.keys()]);
    if (Object.keys(wanted).length === 0) {
      setFiles(null);
      setError("This folder has no dbt_project.yml.");
      return;
    }
    const out: Record<string, string> = {};
    for (const [path, name] of Object.entries(wanted)) {
      const f = byPath.get(path)!;
      if (f.size <= 1 << 20) out[name] = await f.text();
    }
    setError("");
    setFiles(out);
  };
  const save = () => {
    setBusy(true);
    const path = `/workspaces/${workspace.id}/dbt-projects`;
    api<DbtDetail>(
      project ? `${path}/${project.id}` : path,
      project ? "PUT" : "POST",
      {
        ...v,
        url: source === "git" ? v.url : "",
        tag: runsOn === "tag" ? v.tag : "",
        environmentId: runsOn === "server" ? v.environmentId : "",
        ...(source === "git" && token ? { gitToken: token } : {}),
        ...(source === "files" && files ? { files } : {}),
        version: project?.version ?? 0,
      },
    )
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      title={project ? `${project.name} Settings` : "Import dbt Project"}
      onClose={onClose}
      wide
    >
      <form
        className="cn-form"
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <ErrorBox error={error} />
        <div className="cn-row">
          <Field label="Name">
            <input
              value={v.name}
              required
              maxLength={80}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Files Come From">
            <select
              value={source}
              onChange={(e) => setSource(e.target.value as "git" | "files")}
            >
              <option value="git">A Git repository</option>
              <option value="files">A folder on this computer</option>
            </select>
          </Field>
        </div>
        {source === "git" ? (
          <>
            <Field label="Repository">
              <input
                type="url"
                value={v.url}
                required
                placeholder="https://git.example.com/data/shop.git"
                onChange={(e) => set({ url: e.target.value })}
              />
            </Field>
            <div className="cn-row">
              <Field label="Branch">
                <input
                  value={v.branch}
                  required
                  onChange={(e) => set({ branch: e.target.value })}
                />
              </Field>
              <Field
                label="Folder"
                hint="Where dbt_project.yml is. Empty for the top."
              >
                <input
                  value={v.folder}
                  onChange={(e) => set({ folder: e.target.value })}
                />
              </Field>
            </div>
            <div className="cn-row">
              <Field label="User" hint="Only for a private repository.">
                <input
                  value={v.gitUser}
                  autoComplete="off"
                  onChange={(e) => set({ gitUser: e.target.value })}
                />
              </Field>
              <Field
                label="Access Token"
                hint={
                  project?.hasGitToken
                    ? "One is saved. Enter another to replace it."
                    : undefined
                }
              >
                <input
                  type="password"
                  value={token}
                  autoComplete="new-password"
                  onChange={(e) => setToken(e.target.value)}
                />
              </Field>
            </div>
          </>
        ) : (
          <Field
            label="Project Folder"
            hint={
              files
                ? `${Object.keys(files).length} files, ready to upload.`
                : project
                  ? "Choose a folder to replace the project's files."
                  : "The folder that holds dbt_project.yml."
            }
          >
            <input
              type="file"
              {...({ webkitdirectory: "" } as object)}
              multiple
              onChange={(e) => void choose([...(e.target.files ?? [])])}
            />
          </Field>
        )}
        <div className="cn-row">
          <Field
            label="Database"
            hint="A PostgreSQL connection of this workspace."
          >
            <select
              value={v.connection}
              required
              onChange={(e) => set({ connection: e.target.value })}
            >
              <option value="">Choose a connection</option>
              {resources.map((r) => (
                <option key={r.id} value={r.name}>
                  {r.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Schema" hint="dbt creates its tables here.">
            <input
              value={v.schema}
              required
              onChange={(e) => set({ schema: e.target.value })}
            />
          </Field>
        </div>
        <div className="cn-row">
          <Field label="Runs On" helpDoc="dbt">
            <select
              value={runsOn}
              onChange={(e) =>
                setRunsOn(e.target.value as "default" | "tag" | "server")
              }
            >
              <option value="default">The Default Docker Server</option>
              <option value="server">A Docker server</option>
              <option value="tag">Workers</option>
            </select>
          </Field>
          {runsOn === "tag" && (
            <Field label="Worker Tag">
              {tags.length > 0 ? (
                <select
                  value={v.tag}
                  required
                  onChange={(e) => set({ tag: e.target.value })}
                >
                  <option value="">Choose a tag</option>
                  {[...new Set([...tags, v.tag])].filter(Boolean).map((t) => (
                    <option key={t}>{t}</option>
                  ))}
                </select>
              ) : (
                <input
                  value={v.tag}
                  required
                  onChange={(e) => set({ tag: e.target.value })}
                />
              )}
            </Field>
          )}
          {runsOn === "server" && (
            <Field label="Server">
              <select
                value={v.environmentId}
                required
                onChange={(e) => set({ environmentId: e.target.value })}
              >
                <option value="">Choose a server</option>
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Threads">
            <input
              type="number"
              min={1}
              max={16}
              value={v.threads}
              onChange={(e) => set({ threads: Number(e.target.value) })}
            />
          </Field>
          <Field label="Stop After (Minutes)">
            <input
              type="number"
              min={1}
              max={720}
              value={v.timeoutMinutes}
              onChange={(e) => set({ timeoutMinutes: Number(e.target.value) })}
            />
          </Field>
        </div>
        <div className="cn-row">
          <Field
            label="Build on a Schedule"
            hint="A cron expression, such as 0 6 * * *. Empty for by hand only."
          >
            <input
              value={v.schedule}
              onChange={(e) => set({ schedule: e.target.value })}
            />
          </Field>
          {v.schedule && (
            <>
              <Field label="Time Zone">
                <select
                  value={v.timezone}
                  onChange={(e) => set({ timezone: e.target.value })}
                >
                  {[...new Set([v.timezone, "UTC", ...zones()])].map((z) => (
                    <option key={z}>{z}</option>
                  ))}
                </select>
              </Field>
              <Field label="Only These" hint="A dbt selection. Empty for all.">
                <input
                  value={v.scheduleSelect}
                  placeholder="tag:daily"
                  onChange={(e) => set({ scheduleSelect: e.target.value })}
                />
              </Field>
            </>
          )}
        </div>
        {v.schedule && source === "git" && (
          <label className="check">
            <input
              type="checkbox"
              checked={v.pullFirst}
              onChange={(e) => set({ pullFirst: e.target.checked })}
            />
            Pull the repository before a scheduled build
          </label>
        )}
        {v.schedule && (
          <p className="muted small">
            Scheduled builds run as you, the last person to save the project.
          </p>
        )}
        <div className="form-actions">
          {project && (
            <button
              type="button"
              className="danger"
              onClick={async () => {
                if (
                  !(await confirmAction({
                    title: `Delete dbt Project “${project.name}”?`,
                    body: "Its files, changes and runs are deleted here. The repository and the tables dbt built stay.",
                    confirmLabel: "Delete Project",
                    danger: true,
                  }))
                )
                  return;
                api(
                  `/workspaces/${workspace.id}/dbt-projects/${project.id}`,
                  "DELETE",
                )
                  .then(onDeleted)
                  .catch((e) => setError(message(e)));
              }}
            >
              Delete Project
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || (source === "files" && !files && !project)}
          >
            {busy ? "Saving…" : project ? "Save Project" : "Import Project"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

const languages: Record<string, string> = {
  sql: "sql",
  yml: "yaml",
  yaml: "yaml",
  md: "markdown",
  py: "python",
};

function FileEditor({
  base,
  path,
  canEdit,
  busy,
  onSaved,
  onRefresh,
  onClose,
}: {
  base: string;
  path: string;
  canEdit: boolean;
  busy: boolean;
  onSaved: () => void;
  onRefresh: () => void;
  onClose: () => void;
}) {
  type Body = { body: string; saved: string; change: string };
  const [file, setFile] = useState<Body | null>(null),
    [text, setText] = useState(""),
    [replace, setReplace] = useState<{ text: string } | undefined>(),
    [error, setError] = useState("");
  useEffect(() => {
    api<Body>(`${base}/file?path=${encodeURIComponent(path)}`)
      .then((f) => {
        setFile(f);
        setText(f.body);
      })
      .catch((e) => setError(message(e)));
  }, [base, path]);
  const write = (body: Record<string, unknown>) =>
    api<Body>(`${base}/file`, "PUT", { path, ...body }).then((f) => {
      setFile(f);
      setError("");
      onSaved();
      return f;
    });
  const dirty = !!file && (text !== file.body || file.change === "removed");
  const save = () =>
    dirty ? write({ body: text }) : Promise.resolve(undefined);
  return (
    <Modal title={path} onClose={onClose} wide>
      <ErrorBox error={error} />
      {file && (
        <>
          <div className="pl-editor tall">
            <Suspense fallback={<p className="muted">Loading the editor…</p>}>
              <CodeEditor
                key={path}
                label={path}
                language={languages[path.split(".").pop() ?? ""] ?? "plaintext"}
                declarations=""
                value={text}
                replace={replace}
                readOnly={!canEdit}
                onChange={setText}
                shortcuts={{
                  save: () => void save().catch((e) => setError(message(e))),
                }}
              />
            </Suspense>
          </div>
          <p className="muted small" role="status">
            {file.change === "edited"
              ? "Changed here. The repository keeps its own version until you change it there too."
              : file.change === "added"
                ? "Added here. The repository does not have it."
                : file.change === "removed"
                  ? "Removed here. Save it to bring it back."
                  : "As it was last pulled or uploaded."}
          </p>
          {canEdit && (
            <div className="form-actions">
              {file.change && (
                <button
                  type="button"
                  onClick={() =>
                    void write({ body: "", discard: true })
                      .then((f) => {
                        if (!f.saved && !f.body) onClose();
                        setReplace({ text: f.body });
                        setText(f.body);
                      })
                      .catch((e) => setError(message(e)))
                  }
                >
                  Discard Change
                </button>
              )}
              <button
                type="button"
                disabled={!dirty}
                onClick={() => void save().catch((e) => setError(message(e)))}
              >
                Save
              </button>
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={() =>
                  void save()
                    .then(onRefresh)
                    .catch((e) => setError(message(e)))
                }
              >
                <RefreshCw size={16} /> Save and Refresh Graph
              </button>
            </div>
          )}
        </>
      )}
    </Modal>
  );
}

function RunDialog({
  base,
  id,
  names,
  canRun,
  onClose,
}: {
  base: string;
  id: string;
  names: Record<string, string>;
  canRun: boolean;
  onClose: () => void;
}) {
  const [run, setRun] = useState<DbtRun | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    let timer = 0,
      gone = false;
    const load = () =>
      api<DbtRun>(`${base}/runs/${id}`)
        .then((r) => {
          if (gone) return;
          setRun(r);
          if (running(r)) timer = window.setTimeout(load, 1500);
        })
        .catch((e) => !gone && setError(message(e)));
    void load();
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  }, [base, id]);
  return (
    <Modal title={run ? commandOf(run) : "Run"} onClose={onClose} wide>
      <ErrorBox error={error} />
      {run && (
        <>
          <p className="pl-run-line">
            <Status tone={outcome(run).tone}>{outcome(run).text}</Status>
            {running(run) && canRun && (
              <button
                type="button"
                onClick={() =>
                  void api(`${base}/runs/${id}/cancel`, "POST").catch((e) =>
                    setError(message(e)),
                  )
                }
              >
                <Square size={14} /> Stop
              </button>
            )}
          </p>
          {run.results.length > 0 && (
            <TableWrap>
              <table aria-label="What the run did" className="cn-files">
                <thead>
                  <tr>
                    <th>Model or Test</th>
                    <th>Result</th>
                    <th className="numeric">Took</th>
                  </tr>
                </thead>
                <tbody>
                  {run.results.map((r) => {
                    const bad = r.status === "error" || r.status === "fail";
                    return (
                      <tr key={r.id}>
                        <th scope="row">
                          {names[r.id] ?? r.id.split(".")[2] ?? r.id}
                        </th>
                        <td>
                          <Status
                            tone={
                              bad
                                ? "bad"
                                : r.status === "skipped" || r.status === "warn"
                                  ? "warn"
                                  : "good"
                            }
                          >
                            {r.id.startsWith("test.")
                              ? testText(r)
                              : r.status === "success"
                                ? "built"
                                : r.status}
                          </Status>
                          {bad && r.message && (
                            <small className="muted pl-under">
                              {r.message}
                            </small>
                          )}
                        </td>
                        <td className="numeric">{seconds(r.seconds)}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </TableWrap>
          )}
          <LogView
            text={run.log}
            live={running(run)}
            name={"dbt-" + run.id}
            placeholder="Waiting to start."
          />
        </>
      )}
    </Modal>
  );
}

export function DbtProjects({ workspace }: { workspace: Workspace }) {
  const base = `/workspaces/${workspace.id}/dbt-projects`;
  const [list, setList] = useState<DbtProject[] | null>(null),
    [d, setD] = useState<DbtDetail | null>(null),
    [node, setNode] = useState(""),
    [form, setForm] = useState<"" | "new" | "settings">(""),
    [file, setFile] = useState(""),
    [run, setRun] = useState(""),
    [files, setFiles] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const develop = ["owner", "admin", "developer"].includes(workspace.role);
  const canRun = develop || workspace.role === "operator";
  const show = (id: string) =>
    api<DbtDetail>(`${base}/${id}`)
      .then((x) => {
        setD(x);
        setError("");
      })
      .catch((e) => setError(message(e)));
  const load = (select?: string) =>
    api<DbtProject[]>(base)
      .then((l) => {
        setList(l);
        const id = l.find((p) => p.id === select)?.id ?? l[0]?.id;
        if (id) return show(id);
        setD(null);
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    setD(null);
    setNode("");
    void load();
  }, [base]);
  // Follow what is running until it ends.
  useEffect(() => {
    if (!d?.reading) return;
    const t = setTimeout(() => void show(d.id), 1500);
    return () => clearTimeout(t);
  }, [d]);
  const nodes = useMemo(() => (d ? graphNodes(d) : []), [d]);
  const names = useMemo(() => {
    const out: Record<string, string> = {};
    for (const n of d?.graph ?? []) {
      out[n.id] = n.name;
      for (const t of n.tests ?? []) out[t.id] = t.name;
    }
    return out;
  }, [d]);
  const start = (body: Record<string, unknown>, open = false) => {
    if (!d) return;
    setBusy(true);
    return api<DbtRun>(`${base}/${d.id}/runs`, "POST", body)
      .then((r) => {
        if (open) setRun(r.id);
        return show(d.id);
      })
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  const chosen = d?.graph.find((n) => n.id === node);
  const active = busy || !!d?.reading;
  const changed = d?.files.filter((f) => f.change).length ?? 0;
  const importer = develop && (
    <button type="button" onClick={() => setForm("new")}>
      <GitBranch size={18} /> Import dbt Project
    </button>
  );
  return (
    <>
      <ErrorBox error={error} />
      {list?.length === 0 && (
        <Empty title="No dbt Projects Yet" action={importer || undefined}>
          Import a dbt project from Git or a folder to see its models and build
          them on your workers.
        </Empty>
      )}
      {list && list.length > 0 && (
        <div className="pl-bar">
          <label className="field">
            <span className="field-label">Project</span>
            <select
              value={d?.id ?? ""}
              onChange={(e) => {
                setNode("");
                void show(e.target.value);
              }}
            >
              {list.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
          {importer}
        </div>
      )}
      {d && (
        <>
          <div className={"cn-layout" + (chosen ? " with-inspector" : "")}>
            <Panel
              title={d.name}
              meta={
                d.commit
                  ? `${d.branch} at ${d.commit.slice(0, 8)}`
                  : "Uploaded files"
              }
              flush
              action={
                <span className="button-row pl-actions">
                  {develop && (
                    <button onClick={() => setForm("settings")}>
                      <Settings2 size={16} /> Settings
                    </button>
                  )}
                  {develop && d.url && (
                    <button
                      disabled={active}
                      onClick={() => {
                        setBusy(true);
                        api<DbtDetail>(`${base}/${d.id}/pull`, "POST")
                          .then(setD)
                          .catch((e) => setError(message(e)))
                          .finally(() => setBusy(false));
                      }}
                    >
                      <FolderInput size={16} /> Pull
                    </button>
                  )}
                  {canRun && (
                    <button
                      disabled={active}
                      onClick={() => void start({ command: "parse" })}
                    >
                      <RefreshCw size={16} /> Refresh Graph
                    </button>
                  )}
                  {canRun && (
                    <button
                      className="primary"
                      disabled={active}
                      onClick={() => void start({ command: "build" })}
                    >
                      <Play size={16} /> Build
                    </button>
                  )}
                </span>
              }
            >
              {(d.reading || d.graphError || d.graphStale) && (
                <p className="pl-note" role="status">
                  {d.reading ? (
                    <Status tone="warn">dbt is running…</Status>
                  ) : d.graphError ? (
                    <Status tone="bad">{d.graphError}</Status>
                  ) : (
                    <Status tone="warn">
                      The files changed since this graph was read.
                    </Status>
                  )}
                </p>
              )}
              {d.graph.length === 0 ? (
                <Empty title="No Graph Yet">
                  {d.reading
                    ? "dbt is reading the project."
                    : "Refresh the graph to see the project's models."}
                </Empty>
              ) : (
                <ModelGraph
                  label="dbt model graph"
                  nodes={nodes}
                  selected={node}
                  onSelect={setNode}
                />
              )}
            </Panel>
            {chosen && (
              <NodePanel
                node={chosen}
                names={names}
                canRun={canRun}
                canEdit={develop}
                busy={active}
                hasFile={d.files.some((f) => f.path === chosen.path)}
                onBuild={() =>
                  void start({ command: "build", select: chosen.name + "+" })
                }
                onEdit={() => setFile(chosen.path)}
              />
            )}
          </div>
          {d.scheduleError && <ErrorBox error={d.scheduleError} />}
          <Panel title="Runs" flush className="cn-storage-files">
            {d.runs.length === 0 ? (
              <Empty title="No Runs Yet">
                Build the project to create its tables and test them.
              </Empty>
            ) : (
              <TableWrap className="flush">
                <table aria-label="dbt runs" className="cn-files">
                  <thead>
                    <tr>
                      <th>Command</th>
                      <th>Started</th>
                      <th>Result</th>
                      <th className="numeric">Took</th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.runs.map((r) => (
                      <tr key={r.id}>
                        <th scope="row">
                          <button
                            className="text-button row-link"
                            onClick={() => setRun(r.id)}
                          >
                            <code>{commandOf(r)}</code>
                          </button>
                        </th>
                        <td>
                          {r.reason === "schedule" ? "Schedule" : r.actor},{" "}
                          <Ago at={r.createdAt} />
                        </td>
                        <td>
                          <Status tone={outcome(r).tone}>
                            {outcome(r).text}
                          </Status>
                        </td>
                        <td className="numeric">
                          {r.startedAt && r.finishedAt
                            ? seconds(
                                (Date.parse(r.finishedAt) -
                                  Date.parse(r.startedAt)) /
                                  1000,
                              )
                            : "—"}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </Panel>
          <Panel
            title="Project"
            className="cn-storage-files"
            action={
              <button onClick={() => setFiles(true)}>
                <FileCode2 size={16} /> Files
              </button>
            }
          >
            <Facts
              items={[
                ["Builds in", `${d.schema}, with ${d.connection}`],
                [
                  "Runs on",
                  d.tag
                    ? `Workers tagged ${d.tag}`
                    : d.environmentId
                      ? "A Docker server"
                      : "The Default Docker Server",
                ],
                [
                  "Next build",
                  d.nextRun
                    ? `${formatDateTime(d.nextRun)}, as ${d.owner}`
                    : "By hand",
                ],
                [
                  "Files",
                  `${d.files.length}${changed ? `, ${changed} changed here` : ""}`,
                ],
                ...(d.pulledAt
                  ? ([["Pulled", <Ago key="p" at={d.pulledAt} />]] as [
                      string,
                      React.ReactNode,
                    ][])
                  : []),
              ]}
            />
          </Panel>
        </>
      )}
      {form && (
        <ProjectForm
          workspace={workspace}
          project={form === "settings" ? d : null}
          onClose={() => setForm("")}
          onSaved={(x) => {
            setForm("");
            setNode("");
            void load(x.id);
          }}
          onDeleted={() => {
            setForm("");
            setNode("");
            void load();
          }}
        />
      )}
      {files && d && (
        <Modal title={`${d.name} Files`} onClose={() => setFiles(false)} wide>
          <TableWrap>
            <table aria-label="Project files" className="cn-files">
              <thead>
                <tr>
                  <th>File</th>
                  <th>Changed Here</th>
                  <th className="numeric">Size</th>
                </tr>
              </thead>
              <tbody>
                {d.files.map((f) => (
                  <tr key={f.path}>
                    <th scope="row">
                      <button
                        className="text-button row-link"
                        onClick={() => {
                          setFiles(false);
                          setFile(f.path);
                        }}
                      >
                        {f.path}
                      </button>
                    </th>
                    <td>
                      {f.change
                        ? f.change.charAt(0).toUpperCase() + f.change.slice(1)
                        : "—"}
                    </td>
                    <td className="numeric">{f.size.toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Modal>
      )}
      {file && d && (
        <FileEditor
          key={file}
          base={`${base}/${d.id}`}
          path={file}
          canEdit={develop}
          busy={active}
          onSaved={() => void show(d.id)}
          onRefresh={() => {
            setFile("");
            void start({ command: "parse" });
          }}
          onClose={() => setFile("")}
        />
      )}
      {run && d && (
        <RunDialog
          base={`${base}/${d.id}`}
          id={run}
          names={names}
          canRun={canRun}
          onClose={() => {
            setRun("");
            void show(d.id);
          }}
        />
      )}
    </>
  );
}

function NodePanel({
  node,
  names,
  canRun,
  canEdit,
  busy,
  hasFile,
  onBuild,
  onEdit,
}: {
  node: DbtNode;
  names: Record<string, string>;
  canRun: boolean;
  canEdit: boolean;
  busy: boolean;
  hasFile: boolean;
  onBuild: () => void;
  onEdit: () => void;
}) {
  const state = nodeState(node);
  const results = new Map(node.testResults.map((r) => [r.id, r]));
  return (
    <Panel
      title={node.name}
      meta={<span className="kind-tag">{kindOf(node)}</span>}
      className="cn-inspector pl-inspector"
    >
      {node.description && <p className="muted">{node.description}</p>}
      <Facts
        items={[
          ...(node.path
            ? ([["File", <code key="f">{node.path}</code>]] as [
                string,
                React.ReactNode,
              ][])
            : []),
          ["Table", <code key="t">{node.relation}</code>],
          [
            "Reads",
            (node.reads ?? []).map((r) => names[r] ?? r).join(", ") ||
              "Nothing",
          ],
          [
            "Last build",
            node.lastAt && state ? (
              <span key="l">
                <Status tone={state.tone}>{state.text}</Status>{" "}
                <Ago at={node.lastAt} />
              </span>
            ) : node.kind === "source" ? (
              "Not built by dbt"
            ) : (
              "Never"
            ),
          ],
          ...(node.tags?.length
            ? ([["Tags", node.tags.join(", ")]] as [string, string][])
            : []),
        ]}
      />
      {node.last?.message && node.last.status === "error" && (
        <p className="pl-error">{node.last.message}</p>
      )}
      <h3>Tests</h3>
      {(node.tests ?? []).length === 0 ? (
        <p className="muted small">No data tests.</p>
      ) : (
        <ul className="plain-list">
          {node.tests!.map((t) => {
            const r = results.get(t.id);
            return (
              <li key={t.id}>
                {r ? (
                  <Status
                    tone={
                      r.status === "pass"
                        ? "good"
                        : r.status === "warn" || r.status === "skipped"
                          ? "warn"
                          : "bad"
                    }
                  >
                    {t.name} {testText(r)}
                  </Status>
                ) : (
                  <span>
                    {t.name} <span className="muted">not run yet</span>
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}
      <div className="form-actions pl-node-actions">
        {hasFile && (
          <button onClick={onEdit}>
            <FileCode2 size={16} />{" "}
            {canEdit
              ? node.path.endsWith(".sql")
                ? "Edit SQL"
                : "Edit File"
              : "View File"}
          </button>
        )}
        {canRun && node.kind !== "source" && node.kind !== "exposure" && (
          <button disabled={busy} onClick={onBuild}>
            <Play size={16} /> Build This and Downstream
          </button>
        )}
      </div>
      <HelpTip as="p" doc="dbt" className="muted small">
        Builds this node, then everything that reads it, and runs their tests.
      </HelpTip>
    </Panel>
  );
}
