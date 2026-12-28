import { useEffect, useState, type FormEvent } from "react";
import {
  ArrowLeft,
  Check,
  Copy,
  Database,
  KeyRound,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  createEnvironment,
  createProject,
  confirmWebhook,
  createVariable,
  loadImages,
  loadProject,
  loadProjects,
  loadReadme,
  removeEnvironment,
  removeProject,
  removeVariable,
  setWebhook,
  splitList,
  startPlan,
  startCheckOnHosts,
  stateLabel,
  summaryText,
  updateEnvironment,
  updateProject,
  updateVariable,
  type Environment,
  type EnvironmentInput,
  type Project,
  type ProjectInput,
  type Readme,
  type RunnerImage,
  type Variable,
  type VariableInput,
} from "./api";
import type { RunnerServer } from "./IacRunners";
import { runLink } from "./RunTable";
import { StateDialog } from "./IacState";
import SetupChecklist from "../../components/SetupChecklist";
import { iacProjectSteps } from "../../lib/setupsteps";
import "./iac.css";

/** ReadmeView shows the README the newest trusted plan read from the
 * project's folder, as plain text: it is repository content. */
function ReadmeView({ project }: { project: string }) {
  const [r, setR] = useState<Readme | null>(null);
  useEffect(() => {
    loadReadme(project)
      .then(setR)
      .catch(() => setR(null));
  }, [project]);
  if (!r?.text) return null;
  return (
    <details className="iac-section iac-readme">
      <summary>
        README
        <small className="iac-sub">
          From commit {r.commit.slice(0, 12)}
          {r.readAt && ", read " + formatDateTime(r.readAt)}
        </small>
      </summary>
      <pre className="iac-output">{r.text}</pre>
    </details>
  );
}

type Option = { id: string; name: string; type?: string };

/** list reads a picker's options; people who may not list them type an ID. */
async function list(path: string): Promise<Option[] | null> {
  try {
    return await api<Option[]>(path);
  } catch {
    return null;
  }
}

const lines = (s: string) =>
  s
    .split(/[\n,]/)
    .map((l) => l.trim())
    .filter(Boolean);

/** IacProjects lists infrastructure-as-code projects and opens one: its
 * environments (where and how plans run), variables and webhook. */
export default function IacProjects({ servers }: { servers: RunnerServer[] }) {
  const [projects, setProjects] = useState<Project[] | null>(null),
    [open, setOpen] = useState(
      () =>
        new URLSearchParams(location.hash.split("?")[1] ?? "").get("project") ??
        "",
    ),
    [creating, setCreating] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      setProjects(await loadProjects());
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    return poll(load, 20000);
  }, []);
  if (open)
    return (
      <ProjectView
        id={open}
        servers={servers}
        onBack={() => {
          setOpen("");
          void load();
        }}
      />
    );
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow="INFRASTRUCTURE AS CODE"
        title="IaC Projects"
        description="A Git repository, the folder of its configuration and the environments its plans run in."
        action={
          <span className="iac-actions">
            <button onClick={() => void load()}>
              <RefreshCw size={16} />
              Refresh
            </button>
            <button className="primary" onClick={() => setCreating(true)}>
              <Plus size={16} />
              New Project
            </button>
          </span>
        }
      />
      <ErrorBox error={error} />
      {projects === null ? (
        !error && <p className="muted">Loading projects…</p>
      ) : projects.length === 0 ? (
        <Empty
          title="No Projects"
          action={
            <button className="primary" onClick={() => setCreating(true)}>
              <Plus size={16} />
              New Project
            </button>
          }
        >
          A project plans the OpenTofu or Terraform configuration in a folder of
          a Git repository. Add a runner image on IaC Runners first.
        </Empty>
      ) : (
        <TableWrap label="Projects">
          <table className="iac-table">
            <thead>
              <tr>
                <th scope="col">Project</th>
                <th scope="col">Environments</th>
                <th scope="col">Newest Run</th>
              </tr>
            </thead>
            <tbody>
              {projects.map((p) => (
                <tr key={p.id}>
                  <td>
                    <button
                      className="link-button iac-name"
                      onClick={() => setOpen(p.id)}
                    >
                      {p.name}
                    </button>
                    <small className="iac-sub">
                      {p.repository} · {p.branch || "default branch"} · {p.path}
                    </small>
                  </td>
                  <td>
                    <span className="iac-tags">
                      {(p.environments ?? []).map((e) => (
                        <Badge key={e.id}>{e.name}</Badge>
                      ))}
                      {(p.environments ?? []).length === 0 && "None yet"}
                    </span>
                  </td>
                  <td>
                    {p.lastRun ? (
                      <a href={runLink(p.lastRun.id)}>
                        {stateLabel(p.lastRun.state, p.lastRun.tool)[0]}
                        {p.lastRun.state === "planned" &&
                          " · " + summaryText(p.lastRun.summary)}
                      </a>
                    ) : (
                      "—"
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {creating && (
        <ProjectForm
          project={null}
          onClose={() => setCreating(false)}
          onSaved={(p) => {
            setCreating(false);
            setOpen(p.id);
          }}
        />
      )}
    </section>
  );
}

function ProjectView({
  id,
  servers,
  onBack,
}: {
  id: string;
  servers: RunnerServer[];
  onBack: () => void;
}) {
  const [p, setP] = useState<Project | null>(null),
    [editing, setEditing] = useState(false),
    [env, setEnv] = useState<Environment | "new" | null>(null),
    [variable, setVariable] = useState<Variable | "new" | null>(null),
    [stateOf, setStateOf] = useState<Environment | null>(null),
    [checking, setChecking] = useState<Environment | null>(null),
    [secret, setSecret] = useState<{ secret: string; path: string } | null>(
      null,
    ),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setP(await loadProject(id));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);
  async function act(f: () => Promise<unknown>, done = "") {
    try {
      await f();
      setNotice(done);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function plan(e: Environment) {
    if (p?.tool === "ansible") {
      setChecking(e);
      return;
    }
    try {
      const run = await startPlan(e.id);
      location.hash = runLink(run.id).slice(1);
    } catch (err) {
      setError(message(err));
    }
  }
  async function remove() {
    if (
      !p ||
      !(await confirmAction({
        title: `Remove Project “${p.name}”?`,
        body: "Its environments, variables, runs and plan files are removed. Infrastructure is not touched.",
        confirmLabel: "Remove Project",
        danger: true,
      }))
    )
      return;
    try {
      await removeProject(p.id);
      onBack();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!p)
    return (
      <section className="iac-page">
        <button onClick={onBack}>
          <ArrowLeft size={16} />
          All Projects
        </button>
        <ErrorBox error={error} />
        {!error && <p className="muted">Loading project…</p>}
      </section>
    );
  const envName = (envId: string) =>
    envId ? (p.environments ?? []).find((e) => e.id === envId)?.name : "";
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow="IAC PROJECT"
        title={p.name}
        description={
          p.description ||
          `${p.repository} · ${p.branch || "default branch"} · ${p.path}`
        }
        action={
          <span className="iac-actions">
            <button onClick={onBack}>
              <ArrowLeft size={16} />
              All Projects
            </button>
            <button
              onClick={() =>
                void navigator.clipboard
                  ?.writeText("```live\niac-project " + p.id + "\n```\n")
                  .then(() =>
                    setNotice(
                      "Copied. Paste it into a Docs page to show this project and its README there.",
                    ),
                  )
              }
            >
              <Copy size={16} />
              Copy Docs Live Block
            </button>
            <button onClick={() => setEditing(true)}>
              <Pencil size={16} />
              Edit Project
            </button>
            <button onClick={() => void remove()}>
              <Trash2 size={16} />
              Remove
            </button>
          </span>
        }
      />
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      <SetupChecklist
        id={"iac-project." + p.id}
        steps={iacProjectSteps(p, {
          edit: () => setEditing(true),
          environment: () => setEnv("new"),
          // The environments' table has the credential and Start Plan.
          plan: () => {
            const at = document.getElementById("iac-environments");
            at?.scrollIntoView({ block: "start" });
            at?.focus({ preventScroll: true });
          },
        })}
      />
      <ReadmeView project={p.id} />
      <div className="iac-section" id="iac-environments" tabIndex={-1}>
        <header>
          <h3>Environments</h3>
          <button onClick={() => setEnv("new")}>
            <Plus size={16} />
            Add Environment
          </button>
        </header>
        {(p.environments ?? []).length === 0 ? (
          <p>
            Add an environment to choose the runner, network, limits and
            Credential its plans use.
          </p>
        ) : (
          <TableWrap label="Environments">
            <table className="iac-table">
              <thead>
                <tr>
                  <th scope="col">Environment</th>
                  <th scope="col">Runner</th>
                  <th scope="col">Limits</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {(p.environments ?? []).map((e) => (
                  <tr key={e.id}>
                    <td>
                      <strong className="iac-name">{e.name}</strong>
                      <small className="iac-sub">
                        {e.credentialId ? "Credential set" : "No Credential"}
                        {e.workspaceName
                          ? " · workspace " + e.workspaceName
                          : ""}
                        {e.backend === "builtin" ? " · Built-in state" : ""}
                        {p.tool === "ansible"
                          ? ` · ${(e.servers ?? []).length} Servers, tags ${(e.serverTags ?? []).join(", ") || "none"}`
                          : ""}
                        {e.scheduleHours > 0
                          ? e.scheduleNote
                            ? " · Schedule paused"
                            : ` · Every ${e.scheduleHours} h as ${e.scheduleOwner}`
                          : ""}
                        {" · " +
                          (e.approvals > 1 ? "Two approvals" : "One approval")}
                        {e.safe ? ", safe" : ""}
                      </small>
                    </td>
                    <td>
                      {e.runnerName || e.runnerId}
                      <small className="iac-sub">
                        {e.network === "none"
                          ? "No network"
                          : "Network " + e.network}
                      </small>
                    </td>
                    <td>
                      <small className="iac-sub">
                        {e.cpus} CPU · {e.memoryMb} MB · {e.timeoutMinutes} min
                      </small>
                    </td>
                    <td>
                      <span className="iac-actions">
                        <button
                          className="primary"
                          onClick={() => void plan(e)}
                          aria-label={`${p.tool === "ansible" ? "Start Check" : "Start Plan"} in ${e.name}`}
                        >
                          <Play size={16} />
                          {p.tool === "ansible" ? "Start Check" : "Start Plan"}
                        </button>
                        {p.tool !== "ansible" && (
                          <button
                            onClick={() => setStateOf(e)}
                            aria-label={`State and Outputs of ${e.name}`}
                          >
                            <Database size={16} />
                            State
                          </button>
                        )}
                        <button
                          onClick={() => setEnv(e)}
                          aria-label={`Edit ${e.name}`}
                        >
                          <Pencil size={16} />
                          Edit
                        </button>
                        <button
                          aria-label={`Remove ${e.name}`}
                          onClick={async () => {
                            if (
                              await confirmAction({
                                title: `Remove Environment “${e.name}”?`,
                                body: "Its runs stay in the run list until the project is removed.",
                                confirmLabel: "Remove Environment",
                                danger: true,
                              })
                            )
                              void act(() => removeEnvironment(e.id));
                          }}
                        >
                          <Trash2 size={16} />
                          Remove
                        </button>
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </div>
      <div className="iac-section">
        <header>
          <h3>Variables</h3>
          <button onClick={() => setVariable("new")}>
            <Plus size={16} />
            Add Variable
          </button>
        </header>
        {(p.variables ?? []).length === 0 ? (
          <p>
            {p.tool === "ansible"
              ? "Ansible variables reach the playbook as extra variables; vault passwords open encrypted files; environment variables reach the run. Sensitive values are write-only and masked in output."
              : "Terraform variables reach the plan as TF_VAR_name; environment variables configure providers. Sensitive values are write-only and masked in output."}
          </p>
        ) : (
          <TableWrap label="Variables">
            <table className="iac-table">
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Value</th>
                  <th scope="col">Applies To</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {(p.variables ?? []).map((v) => (
                  <tr key={v.id}>
                    <td>
                      <code className="iac-name">{v.name}</code>
                      <small className="iac-sub">{kindLabel[v.kind]}</small>
                    </td>
                    <td>
                      {v.source === "reference" ? (
                        <code className="iac-name">{v.reference}</code>
                      ) : v.sensitive ? (
                        <Badge tone="neutral">
                          {v.hasValue ? "Sensitive, Saved" : "Sensitive, Empty"}
                        </Badge>
                      ) : (
                        <code className="iac-name">{v.value}</code>
                      )}
                    </td>
                    <td>{envName(v.environmentId) || "All environments"}</td>
                    <td>
                      <span className="iac-actions">
                        <button
                          aria-label={`Edit ${v.name}`}
                          onClick={() => setVariable(v)}
                        >
                          <Pencil size={16} />
                          Edit
                        </button>
                        <button
                          aria-label={`Remove ${v.name}`}
                          onClick={async () => {
                            if (
                              await confirmAction({
                                title: `Remove Variable “${v.name}”?`,
                                confirmLabel: "Remove Variable",
                                danger: true,
                              })
                            )
                              void act(() => removeVariable(v.id));
                          }}
                        >
                          <Trash2 size={16} />
                          Remove
                        </button>
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </div>
      <div className="iac-section">
        <header>
          <h3>Webhook</h3>
          <span className="iac-actions">
            <button
              onClick={async () => {
                try {
                  setSecret(await setWebhook(p.id));
                  await load();
                } catch (e) {
                  setError(message(e));
                }
              }}
            >
              <KeyRound size={16} />
              {p.webhook ? "Set a New Secret" : "Set Webhook"}
            </button>
            {p.webhook && !p.webhookOwner && (
              <button
                className="primary"
                onClick={() =>
                  void act(() => confirmWebhook(p.id), "Webhook confirmed.")
                }
              >
                <Check size={16} />
                Confirm Webhook
              </button>
            )}
            {p.webhook && (
              <button
                onClick={() =>
                  void act(() => setWebhook(p.id, true), "Webhook turned off.")
                }
              >
                Turn Off
              </button>
            )}
          </span>
        </header>
        <p>
          {!p.webhook
            ? "Off."
            : p.webhookOwner
              ? `On. Plans it starts act as ${p.webhookOwner}, checked again at each delivery.`
              : "Paused: the project changed since the webhook was confirmed. Confirm it to plan as you."}{" "}
          {p.pushPlans ? "Pushes to the branch start plans. " : ""}
          {p.mergeRequestPlans
            ? "Merge requests to the branch start plans" +
              (p.forkPlans ? ", forks included" : "") +
              "; they run without Credentials or secrets until someone reviews and approves the commit."
            : ""}
        </p>
      </div>
      {secret && (
        <Modal title="Webhook Secret" onClose={() => setSecret(null)}>
          <div className="iac-secret">
            <p>
              Add a webhook to the repository with this address and secret. The
              secret is shown only now.
            </p>
            <Field label="Address">
              <code>{location.origin + secret.path}</code>
            </Field>
            <Field label="Secret">
              <code>{secret.secret}</code>
            </Field>
            <div className="iac-actions">
              <button className="primary" onClick={() => setSecret(null)}>
                Done
              </button>
            </div>
          </div>
        </Modal>
      )}
      {editing && (
        <ProjectForm
          project={p}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            void load();
          }}
        />
      )}
      {stateOf && (
        <StateDialog env={stateOf} onClose={() => setStateOf(null)} />
      )}
      {checking && (
        <CheckDialog env={checking} onClose={() => setChecking(null)} />
      )}
      {env && (
        <EnvironmentForm
          project={p}
          env={env === "new" ? null : env}
          servers={servers}
          onClose={() => setEnv(null)}
          onSaved={() => {
            setEnv(null);
            void load();
          }}
        />
      )}
      {variable && (
        <VariableForm
          project={p}
          variable={variable === "new" ? null : variable}
          onClose={() => setVariable(null)}
          onSaved={() => {
            setVariable(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

function ProjectForm({
  project,
  onClose,
  onSaved,
}: {
  project: Project | null;
  onClose: () => void;
  onSaved: (p: Project) => void;
}) {
  const [form, setForm] = useState<ProjectInput>({
      name: project?.name ?? "",
      description: project?.description ?? "",
      repositoryId: project?.repositoryId ?? "",
      branch: project?.branch ?? "",
      path: project?.path ?? ".",
      playbook: project?.playbook ?? "",
      imageId: project?.imageId ?? "",
      workspaceId: project?.workspaceId ?? "",
      access: project?.access ?? [],
      pushPlans: project?.pushPlans ?? true,
      mergeRequestPlans: project?.mergeRequestPlans ?? true,
      forkPlans: project?.forkPlans ?? false,
      requestComments: project?.requestComments ?? false,
      version: project?.version ?? 0,
    }),
    [repos, setRepos] = useState<Option[] | null>([]),
    [images, setImages] = useState<RunnerImage[]>([]),
    [workspaces, setWorkspaces] = useState<Option[] | null>([]),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    void list("/git/repositories").then(setRepos);
    void list("/workspaces").then(setWorkspaces);
    loadImages()
      .then((i) => {
        setImages(i);
        setForm((f) => (f.imageId || !i[0] ? f : { ...f, imageId: i[0].id }));
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      onSaved(
        project
          ? await updateProject(project.id, form)
          : await createProject(form),
      );
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const set = (patch: Partial<ProjectInput>) => setForm({ ...form, ...patch });
  const ansible = images.find((i) => i.id === form.imageId)?.tool === "ansible";
  return (
    <Modal
      title={project ? "Edit Project" : "New Project"}
      onClose={onClose}
      wide
    >
      <form className="iac-form" onSubmit={submit}>
        <ErrorBox error={error} />
        <div className="iac-form-row">
          <Field label="Name" required>
            <input
              required
              maxLength={100}
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Runner Image" required>
            <select
              required
              value={form.imageId}
              onChange={(e) => set({ imageId: e.target.value })}
            >
              {images.length === 0 && <option value="">No images yet</option>}
              {images.map((i) => (
                <option key={i.id} value={i.id}>
                  {i.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Field label="Description">
          <input
            maxLength={500}
            value={form.description}
            onChange={(e) => set({ description: e.target.value })}
          />
        </Field>
        <div className="iac-form-row">
          <Field
            label="Repository"
            required
            hint="A saved Git repository; plans fetch it with its own account."
          >
            {repos === null ? (
              <input
                required
                placeholder="Repository ID"
                value={form.repositoryId}
                onChange={(e) => set({ repositoryId: e.target.value.trim() })}
              />
            ) : (
              <select
                required
                value={form.repositoryId}
                onChange={(e) => set({ repositoryId: e.target.value })}
              >
                <option value="">Choose a repository</option>
                {repos.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name}
                  </option>
                ))}
              </select>
            )}
          </Field>
          <Field label="Branch" hint="Empty for the repository's own branch.">
            <input
              maxLength={200}
              value={form.branch}
              onChange={(e) => set({ branch: e.target.value.trim() })}
            />
          </Field>
          <Field
            label="Folder"
            hint={
              ansible
                ? "The folder with the playbook, its roles and group variables; . for the top."
                : "The folder with the configuration and its .terraform.lock.hcl; . for the top."
            }
          >
            <input
              maxLength={300}
              value={form.path}
              onChange={(e) => set({ path: e.target.value.trim() })}
            />
          </Field>
          {ansible && (
            <Field
              label="Playbook"
              required
              hint="The playbook file in the folder, such as site.yml."
            >
              <input
                required
                maxLength={200}
                spellCheck={false}
                value={form.playbook}
                onChange={(e) => set({ playbook: e.target.value.trim() })}
              />
            </Field>
          )}
        </div>
        <div className="iac-form-row">
          <Field
            label="Credentials Workspace"
            hint="Environments use Credentials and Shared Values of this workspace."
          >
            {workspaces === null ? (
              <input
                placeholder="Workspace ID"
                value={form.workspaceId}
                onChange={(e) => set({ workspaceId: e.target.value.trim() })}
              />
            ) : (
              <select
                value={form.workspaceId}
                onChange={(e) => set({ workspaceId: e.target.value })}
              >
                <option value="">None</option>
                {workspaces.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                  </option>
                ))}
              </select>
            )}
          </Field>
          <Field
            label="Access"
            hint="user:<id> or group:<id>, one per line. Empty: everyone with an IaC right sees it."
          >
            <textarea
              rows={3}
              value={form.access.join("\n")}
              onChange={(e) => set({ access: lines(e.target.value) })}
            />
          </Field>
        </div>
        <fieldset className="iac-form">
          <legend>Webhook Plans</legend>
          <label className="iac-check">
            <input
              type="checkbox"
              checked={form.pushPlans}
              onChange={(e) => set({ pushPlans: e.target.checked })}
            />
            <span>Plan Pushes to the Branch</span>
          </label>
          <label className="iac-check">
            <input
              type="checkbox"
              checked={form.mergeRequestPlans}
              onChange={(e) => set({ mergeRequestPlans: e.target.checked })}
            />
            <span>Plan Merge Requests to the Branch</span>
          </label>
          <label className="iac-check">
            <input
              type="checkbox"
              checked={form.forkPlans}
              onChange={(e) => set({ forkPlans: e.target.checked })}
            />
            <span>
              Plan Merge Requests From Forks (Always Without Credentials)
            </span>
          </label>
          <label className="iac-check">
            <input
              type="checkbox"
              checked={form.requestComments}
              onChange={(e) => set({ requestComments: e.target.checked })}
            />
            <span>Post Each Plan's Summary on Its Merge Request</span>
          </label>
          <p>
            Merge request plans always run without Credentials or secrets. To
            plan one with them, review its commit on the run and approve it.
          </p>
        </fieldset>
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            {project ? "Save Project" : "Create Project"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function EnvironmentForm({
  project,
  env,
  servers,
  onClose,
  onSaved,
}: {
  project: Project;
  env: Environment | null;
  servers: RunnerServer[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState<EnvironmentInput>(
      env ?? {
        name: "",
        runnerKind: "server",
        runnerId: servers[0]?.id ?? "",
        network: "none",
        proxyUrl: "",
        cpus: 1,
        memoryMb: 2048,
        diskMb: 4096,
        pids: 512,
        timeoutMinutes: 30,
        diskQuota: false,
        backend: "repository",
        workspaceName: "",
        credentialId: "",
        approvals: 1,
        approverGroups: [],
        safe: false,
        applyOnMerge: false,
        serverTags: [],
        servers: [],
        sshLogin: "",
        checkLogin: "",
        autoHostChecks: false,
        showDiff: false,
        costEstimate: false,
        scanImages: [],
        scanFailAt: "",
        scheduleHours: 0,
        version: 0,
      },
    ),
    [builders, setBuilders] = useState<Option[] | null>([]),
    [credentials, setCredentials] = useState<Option[] | null>([]),
    [scanImages, setScanImages] = useState<RunnerImage[]>([]),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    void list("/builders").then(setBuilders);
    void loadImages()
      .then((l) => setScanImages(l.filter((i) => isScanImage(i.tool))))
      .catch(() => setScanImages([]));
    if (project.workspaceId)
      void list(
        "/connection-resources?workspaceId=" +
          encodeURIComponent(project.workspaceId),
      ).then((l) => setCredentials(l && l.filter((c) => c.type === "iac_env")));
  }, [project.workspaceId]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const input: EnvironmentInput = {
        ...form,
        backend: ansible ? "none" : pulumi ? "repository" : form.backend,
        costEstimate: pulumi ? false : form.costEstimate,
        scanImages: pulumi ? [] : form.scanImages,
      };
      for (const k of ["scheduleOwner", "scheduleNext", "scheduleNote"])
        delete (input as Record<string, unknown>)[k];
      if (env) await updateEnvironment(env.id, input);
      else await createEnvironment(project.id, input);
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const set = (patch: Partial<EnvironmentInput>) =>
    setForm({ ...form, ...patch });
  const runners = form.runnerKind === "server" ? servers : builders;
  const ansible = project.tool === "ansible";
  const pulumi = project.tool === "pulumi";
  const chosen = new Set(form.servers ?? []);
  const num =
    (key: keyof EnvironmentInput) => (e: { target: { value: string } }) =>
      set({ [key]: Number(e.target.value) });
  return (
    <Modal
      title={env ? "Edit Environment" : "Add Environment"}
      onClose={onClose}
      wide
    >
      <form className="iac-form" onSubmit={submit}>
        <ErrorBox error={error} />
        <div className="iac-form-row">
          <Field label="Name" required hint="Such as staging or production.">
            <input
              required
              maxLength={60}
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Runs On" required>
            <select
              value={form.runnerKind}
              onChange={(e) =>
                set({
                  runnerKind: e.target.value as EnvironmentInput["runnerKind"],
                  runnerId: "",
                })
              }
            >
              <option value="server">A Docker Server</option>
              <option value="builder">A Build Runner Pool</option>
            </select>
          </Field>
          <Field
            label="Runner"
            required
            hint="Reached through its agent or over TLS. Core's own Docker is never used."
          >
            {runners === null ? (
              <input
                required
                placeholder="Runner ID"
                value={form.runnerId}
                onChange={(e) => set({ runnerId: e.target.value.trim() })}
              />
            ) : (
              <select
                required
                value={form.runnerId}
                onChange={(e) => set({ runnerId: e.target.value })}
              >
                <option value="">Choose a runner</option>
                {runners.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name}
                  </option>
                ))}
              </select>
            )}
          </Field>
        </div>
        <div className="iac-form-row">
          <Field
            label="Network"
            hint="none (no outside access; providers and modules must be in the commit) or a network an administrator allowed for plans on the runner, under Runners. Untrusted plans get none unless the network is allowed for them."
          >
            <input
              maxLength={64}
              value={form.network}
              onChange={(e) => set({ network: e.target.value.trim() })}
            />
          </Field>
          <Field
            label="Proxy"
            hint="Optional http(s)://host:port the plan's downloads and provider calls go through."
          >
            <input
              maxLength={300}
              value={form.proxyUrl}
              disabled={form.network === "none"}
              onChange={(e) => set({ proxyUrl: e.target.value.trim() })}
            />
          </Field>
        </div>
        <div className="iac-form-row">
          <Field label="CPUs" hint="0.25 to 16.">
            <input
              type="number"
              min={0.25}
              max={16}
              step={0.25}
              value={form.cpus}
              onChange={num("cpus")}
            />
          </Field>
          <Field label="Memory (MB)" hint="256 to 16,384.">
            <input
              type="number"
              min={256}
              max={16384}
              value={form.memoryMb}
              onChange={num("memoryMb")}
            />
          </Field>
          <Field
            label="Disk (MB)"
            hint="256 to 51,200; the largest file a run writes."
          >
            <input
              type="number"
              min={256}
              max={51200}
              value={form.diskMb}
              onChange={num("diskMb")}
            />
          </Field>
          <Field label="Processes" hint="64 to 4,096.">
            <input
              type="number"
              min={64}
              max={4096}
              value={form.pids}
              onChange={num("pids")}
            />
          </Field>
          <Field label="Time Limit (Minutes)" hint="1 to 240.">
            <input
              type="number"
              min={1}
              max={240}
              value={form.timeoutMinutes}
              onChange={num("timeoutMinutes")}
            />
          </Field>
        </div>
        <label className="iac-check">
          <input
            type="checkbox"
            checked={form.diskQuota}
            onChange={(e) => set({ diskQuota: e.target.checked })}
          />
          <span>
            The Runner's Docker Supports Disk Quotas (overlay2 on XFS with
            project quotas)
          </span>
        </label>
        {ansible && (
          <fieldset className="iac-form">
            <legend>Hosts</legend>
            <p>
              The playbook runs on these Servers, reached over SSH with a
              certificate made for each run. Servers you may not run commands
              on, or without SSH certificates, are left out.
            </p>
            <div className="iac-form-row">
              <Field
                label="Server Tags"
                hint="Servers with any of these tags, separated by commas. Each tag is also an inventory group."
              >
                <input
                  maxLength={800}
                  value={(form.serverTags ?? []).join(", ")}
                  onChange={(e) =>
                    set({ serverTags: splitList(e.target.value) })
                  }
                />
              </Field>
              <Field
                label="SSH Login"
                required
                hint="The account the playbook logs in as, such as deploy."
              >
                <input
                  required
                  maxLength={32}
                  spellCheck={false}
                  value={form.sshLogin}
                  onChange={(e) => set({ sshLogin: e.target.value.trim() })}
                />
              </Field>
              <Field
                label="Check Login"
                hint="Optional, meant to be an unprivileged account checks connect as, such as ansible-check. Without it a check connects to no host."
              >
                <input
                  maxLength={32}
                  spellCheck={false}
                  value={form.checkLogin}
                  onChange={(e) =>
                    set({
                      checkLogin: e.target.value.trim(),
                      autoHostChecks:
                        e.target.value.trim() === ""
                          ? false
                          : form.autoHostChecks,
                    })
                  }
                />
              </Field>
            </div>
            <p>
              A check is not read-only: it connects to the hosts, gathers facts
              and runs tasks the playbook marks to run in check mode. A check
              you start connects as the Check Login; webhooks, schedules and
              Flows do so only with Automatic Checks On Hosts. Without a Check
              Login, ask for a Check On Hosts, which waits for Approvals as a
              playbook run does. Repository variables can try to change
              connection settings; Core forces the login, key, host key checks
              and SSH connection for every host.
            </p>
            <label className="iac-check">
              <input
                type="checkbox"
                checked={form.autoHostChecks}
                disabled={!form.checkLogin}
                onChange={(e) => set({ autoHostChecks: e.target.checked })}
              />
              <span>Automatic Checks on Hosts (Administrators Only)</span>
            </label>
            <label className="iac-check">
              <input
                type="checkbox"
                checked={form.showDiff}
                onChange={(e) => set({ showDiff: e.target.checked })}
              />
              <span>Show Diffs in the Output</span>
            </label>
            {form.showDiff && (
              <p className="iac-unknown" role="note">
                Diffs can print the contents of files and templates, secrets
                included, into the run&apos;s output, which everyone who sees
                the project can read.
              </p>
            )}
            <div className="iac-server-list" role="group" aria-label="Servers">
              {servers.map((s) => (
                <label key={s.id} className="iac-check">
                  <input
                    type="checkbox"
                    checked={chosen.has(s.id)}
                    onChange={(e) => {
                      const next = new Set(chosen);
                      if (e.target.checked) next.add(s.id);
                      else next.delete(s.id);
                      set({ servers: [...next] });
                    }}
                  />
                  <span>{s.name}</span>
                </label>
              ))}
            </div>
          </fieldset>
        )}
        <div className="iac-form-row">
          {!ansible && !pulumi && (
            <Field
              label="State"
              hint="Use the repository's backend settings, keep the state in WeManageIt (encrypted, with versions, lock and rollback), or plan without a backend."
            >
              <select
                value={form.backend}
                onChange={(e) =>
                  set({
                    backend: e.target.value as EnvironmentInput["backend"],
                  })
                }
              >
                <option value="repository">Repository's Backend</option>
                <option value="builtin">Built-In State</option>
                <option value="none">No Backend</option>
              </select>
            </Field>
          )}
          {pulumi && (
            <Field
              label="Stack"
              required
              hint="The Pulumi stack this environment previews and updates, in the backend the project or its variables name (PULUMI_BACKEND_URL)."
            >
              <input
                maxLength={90}
                required
                value={form.workspaceName}
                onChange={(e) => set({ workspaceName: e.target.value.trim() })}
              />
            </Field>
          )}
          {!ansible && !pulumi && (
            <Field
              label="Tool Workspace"
              hint="Optional OpenTofu or Terraform workspace."
            >
              <input
                maxLength={90}
                disabled={form.backend === "builtin"}
                value={form.workspaceName}
                onChange={(e) => set({ workspaceName: e.target.value.trim() })}
              />
            </Field>
          )}
          <Field
            label="Credential"
            hint="A Runner Environment Variables Credential of the project's workspace; used as the person who starts the plan."
          >
            {credentials === null || !project.workspaceId ? (
              <input
                placeholder={
                  project.workspaceId
                    ? "Credential ID"
                    : "Set the project's workspace first"
                }
                disabled={!project.workspaceId}
                value={form.credentialId}
                onChange={(e) => set({ credentialId: e.target.value.trim() })}
              />
            ) : (
              <select
                value={form.credentialId}
                onChange={(e) => set({ credentialId: e.target.value })}
              >
                <option value="">None</option>
                {credentials.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
            )}
          </Field>
        </div>
        <fieldset className="iac-form">
          <legend>Applies</legend>
          <div className="iac-form-row">
            <Field
              label="Approvals"
              hint="How many people approve each apply. With two, they are two different people and neither is the person who asked."
            >
              <select
                value={form.approvals}
                onChange={(e) =>
                  set({
                    approvals: Number(e.target.value),
                    safe: Number(e.target.value) > 1 ? false : form.safe,
                  })
                }
              >
                <option value={1}>One Approval</option>
                <option value={2}>Two Approvals</option>
              </select>
            </Field>
            <Field
              label="Approver Groups"
              hint="Optional groups of the project's workspace, separated by commas. Empty: anyone with the apply right who sees the project."
            >
              <input
                maxLength={800}
                value={(form.approverGroups ?? []).join(", ")}
                onChange={(e) =>
                  set({
                    approverGroups: e.target.value
                      .split(",")
                      .map((g) => g.trim())
                      .filter(Boolean),
                  })
                }
              />
            </Field>
          </div>
          <label className="iac-check">
            <input
              type="checkbox"
              checked={form.safe}
              disabled={form.approvals > 1}
              onChange={(e) => set({ safe: e.target.checked })}
            />
            <span>
              Safe Environment: the Person Who Asks May Approve Their Own Apply
            </span>
          </label>
          <label className="iac-check">
            <input
              type="checkbox"
              checked={form.applyOnMerge}
              onChange={(e) => set({ applyOnMerge: e.target.checked })}
            />
            <span>Ask for an Apply When a Plan of the Branch Has Changes</span>
          </label>
          {!ansible && !pulumi && (
            <>
              <label className="iac-check">
                <input
                  type="checkbox"
                  checked={form.costEstimate}
                  onChange={(e) => set({ costEstimate: e.target.checked })}
                />
                <span>Estimate Costs After Each Plan</span>
              </label>
              <ScanChoice
                images={scanImages}
                chosen={form.scanImages ?? []}
                failAt={form.scanFailAt ?? ""}
                onChange={(scanImages, scanFailAt) =>
                  set({ scanImages, scanFailAt })
                }
              />
              {form.costEstimate && (
                <p role="note">
                  Runs infracost breakdown on the plan, inside the same
                  container, when the runner image has infracost. Give its
                  pricing settings (an API key or your own pricing endpoint) as
                  environment variables, and a network that reaches them. A
                  missing estimate never fails the plan.
                </p>
              )}
            </>
          )}
          <p>
            Only administrators lower approvals, change approver groups or mark
            an environment safe. Applies on merge are only asked for: each still
            waits for its Approvals, and plans that destroy are asked for by
            hand.
          </p>
        </fieldset>
        <fieldset className="iac-form">
          <legend>Schedule</legend>
          <Field
            label={ansible ? "Check Every (Hours)" : "Plan Every (Hours)"}
            hint="0 to 168; 0 turns it off. Scheduled runs only plan or check, never apply, and run as the person who saves this. When one finds changes, the environment has drifted: see IaC Drift."
          >
            <input
              type="number"
              min={0}
              max={168}
              value={form.scheduleHours}
              onChange={num("scheduleHours")}
            />
          </Field>
          {env && env.scheduleHours > 0 && (
            <p role="status">
              {env.scheduleNote
                ? env.scheduleNote + " Save the environment to set it again."
                : `Runs as ${env.scheduleOwner}` +
                  (env.scheduleNext
                    ? `, next ${formatDateTime(env.scheduleNext)}.`
                    : ".")}
            </p>
          )}
        </fieldset>
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            {env ? "Save Environment" : "Add Environment"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

const kindLabel: Record<Variable["kind"], string> = {
  terraform: "Terraform variable",
  env: "Environment variable",
  ansible: "Ansible variable",
  vault: "Vault password",
};
const kindHint: Record<Variable["kind"], string> = {
  terraform: "Reaches the plan as TF_VAR_name.",
  env: "Names starting TF_, WMI_, ANSIBLE_, LD_ or GIT_, PATH, HOME and proxies are refused.",
  ansible:
    "Reaches the playbook as an extra variable. Connection settings such as ansible_user are refused.",
  vault:
    "The vault ID; default for files encrypted without one. Always sensitive.",
};

/** CheckDialog starts an Ansible check, optionally on some hosts and tags
 * only. Running the playbook later uses the same hosts and tags. */
function CheckDialog({
  env,
  onClose,
}: {
  env: Environment;
  onClose: () => void;
}) {
  const [limit, setLimit] = useState(""),
    [tags, setTags] = useState(""),
    [onHosts, setOnHosts] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const run = onHosts
        ? await startCheckOnHosts(env.id, limit, tags)
        : await startPlan(env.id, "", limit, tags);
      location.hash = runLink(run.id).slice(1);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Start Check in ${env.name}`} onClose={onClose} medium>
      <form className="iac-form" onSubmit={submit}>
        <ErrorBox error={error} />
        {env.checkLogin ? (
          <p>
            The check connects to the hosts as {env.checkLogin}. A check is not
            read-only: it gathers facts and runs tasks marked to run in check
            mode. Leave both empty to check every host and task.
          </p>
        ) : (
          <p>
            Without a Check Login this check connects to no host: it checks the
            syntax and lists the hosts and tasks. A Check On Hosts connects as{" "}
            {env.sshLogin} after its Approvals.
          </p>
        )}
        <label className="iac-check">
          <input
            type="checkbox"
            checked={onHosts}
            onChange={(e) => setOnHosts(e.target.checked)}
          />
          <span>Check on Hosts As {env.sshLogin}, After Approval</span>
        </label>
        <Field
          label="Hosts"
          hint="Optional host or group names, separated by commas, such as web-1, tag_db."
        >
          <input
            maxLength={500}
            spellCheck={false}
            value={limit}
            onChange={(e) => setLimit(e.target.value)}
          />
        </Field>
        <Field label="Tags" hint="Optional playbook tags, separated by commas.">
          <input
            maxLength={500}
            spellCheck={false}
            value={tags}
            onChange={(e) => setTags(e.target.value)}
          />
        </Field>
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            <Play size={16} />
            {onHosts ? "Ask for Check on Hosts" : "Start Check"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function VariableForm({
  project,
  variable,
  onClose,
  onSaved,
}: {
  project: Project;
  variable: Variable | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState<VariableInput>({
      environmentId: variable?.environmentId ?? "",
      name: variable?.name ?? "",
      kind:
        variable?.kind ??
        (project.tool === "ansible" ? "ansible" : "terraform"),
      source: variable?.source ?? "value",
      sensitive: variable?.sensitive ?? false,
      value: variable && !variable.sensitive ? variable.value : "",
      reference: variable?.reference ?? "",
    }),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      if (variable) await updateVariable(variable.id, form);
      else await createVariable(project.id, form);
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const set = (patch: Partial<VariableInput>) => setForm({ ...form, ...patch });
  return (
    <Modal
      title={variable ? "Edit Variable" : "Add Variable"}
      onClose={onClose}
    >
      <form className="iac-form" onSubmit={submit}>
        <ErrorBox error={error} />
        <div className="iac-form-row">
          <Field label="Kind">
            <select
              value={form.kind}
              onChange={(e) =>
                set({ kind: e.target.value as VariableInput["kind"] })
              }
            >
              {project.tool === "ansible" ? (
                <>
                  <option value="ansible">Ansible Variable</option>
                  <option value="vault">Vault Password</option>
                </>
              ) : (
                <option value="terraform">Terraform Variable</option>
              )}
              <option value="env">Environment Variable</option>
            </select>
          </Field>
          <Field label="Name" required hint={kindHint[form.kind]}>
            <input
              required
              maxLength={128}
              spellCheck={false}
              value={form.name}
              onChange={(e) => set({ name: e.target.value.trim() })}
            />
          </Field>
        </div>
        <div className="iac-form-row">
          <Field label="Applies To">
            <select
              value={form.environmentId}
              onChange={(e) => set({ environmentId: e.target.value })}
            >
              <option value="">All Environments</option>
              {(project.environments ?? []).map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Source">
            <select
              value={form.source}
              onChange={(e) =>
                set({ source: e.target.value as VariableInput["source"] })
              }
            >
              <option value="value">A Value</option>
              <option value="reference">
                A Shared Value or Secret Reference
              </option>
            </select>
          </Field>
        </div>
        {form.source === "value" ? (
          <Field
            label="Value"
            hint={
              variable?.sensitive && variable.hasValue
                ? "Leave empty to keep the saved value."
                : undefined
            }
          >
            <input
              type={form.sensitive ? "password" : "text"}
              autoComplete="off"
              maxLength={65536}
              value={form.value}
              onChange={(e) => set({ value: e.target.value })}
            />
          </Field>
        ) : (
          <Field
            label="Reference"
            required
            hint="A Shared Value's name or a secret reference (bao://, azurekv:// or awssm://) the project's workspace may use; read each run."
          >
            <input
              required
              maxLength={500}
              spellCheck={false}
              value={form.reference}
              onChange={(e) => set({ reference: e.target.value.trim() })}
            />
          </Field>
        )}
        <label className="iac-check">
          <input
            type="checkbox"
            checked={form.sensitive}
            onChange={(e) => set({ sensitive: e.target.checked })}
          />
          <span>
            Sensitive: Write-Only, Masked in Output, Never Given to Untrusted
            Plans
          </span>
        </label>
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            {variable ? "Save Variable" : "Add Variable"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

const isScanImage = (tool: string) =>
  tool === "tflint" || tool === "checkov" || tool === "trivy";

/** ScanChoice picks an environment's configuration scans (one image per
 * scanner) and the severity from which their findings fail a plan. */
function ScanChoice({
  images,
  chosen,
  failAt,
  onChange,
}: {
  images: RunnerImage[];
  chosen: string[];
  failAt: EnvironmentInput["scanFailAt"];
  onChange: (images: string[], failAt: EnvironmentInput["scanFailAt"]) => void;
}) {
  if (images.length === 0)
    return (
      <p role="note">
        Configuration scans (tflint, Checkov, Trivy) need a scan image in
        Runners first.
      </p>
    );
  const toolOf = (id: string) => images.find((i) => i.id === id)?.tool;
  return (
    <fieldset className="iac-form">
      <legend>Configuration Scans</legend>
      {images.map((i) => (
        <label className="iac-check" key={i.id}>
          <input
            type="checkbox"
            checked={chosen.includes(i.id)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? [...chosen.filter((c) => toolOf(c) !== i.tool), i.id]
                  : chosen.filter((c) => c !== i.id),
                failAt,
              )
            }
          />
          <span>
            {i.name} ({i.tool})
          </span>
        </label>
      ))}
      <Field label="Findings Fail the Plan From">
        <select
          value={failAt}
          onChange={(e) =>
            onChange(chosen, e.target.value as EnvironmentInput["scanFailAt"])
          }
        >
          <option value="">Never (Findings Only Warn)</option>
          <option value="low">Low</option>
          <option value="medium">Medium</option>
          <option value="high">High</option>
          <option value="critical">Critical</option>
        </select>
      </Field>
      <p role="note">
        Each scan runs after the plan in its own container, with the commit
        only. Its findings show with the policy results; failing ones stop an
        apply and cannot be waived.
      </p>
    </fieldset>
  );
}
