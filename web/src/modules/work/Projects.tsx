import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Facts, Panel, Tabs } from "../../components/workspace";
import {
  can,
  permissionLabels,
  presets,
  templates,
  workApi,
  planApi,
  importApi,
  type Component,
  type PluginPanelsSetting,
  type Team,
  type IssueType,
  type Permission,
  type Principals,
  type Project,
  type ProjectWorkflows,
  type Rule,
  type Rules,
  type Version,
  type Workflow,
  type WorkSettings,
} from "./model";
import {
  AlertIntakePanel,
  EmailInPanel,
  HooksPanel,
  ChatPanel,
  ProjectNotificationsPanel,
  ReleaseNotesButton,
} from "./ProjectIntegrations";
import { ServiceDeskPanel } from "./ServiceDesk";
import "./work.css";

/** WorkProjects lists the projects the person may browse, creates projects
 * and lets project administrators change one. */
export default function WorkProjects() {
  const [projects, setProjects] = useState<Project[] | null>(null);
  const [archived, setArchived] = useState(false);
  const [settings, setSettings] = useState<WorkSettings | null>(null);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [open, setOpen] = useState<Project | null>(null);
  const load = () =>
    workApi
      .projects(archived)
      .then(setProjects)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [archived]);
  useEffect(() => {
    workApi
      .settings()
      .then(setSettings)
      .catch(() => {});
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
  }, []);
  if (open)
    return (
      <ProjectDetail
        project={open}
        types={types}
        onBack={() => {
          setOpen(null);
          void load();
        }}
        onChange={setOpen}
      />
    );
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Work Projects"
        description="Projects you may browse. Each project has a key, a lead and its own rights; nobody else sees it until its rules say so."
        action={
          settings?.canCreateProjects && (
            <Button className="primary" onClick={() => setCreating(true)}>
              Create Project
            </Button>
          )
        }
      />
      <ErrorBox error={error} />
      <label className="check">
        <input
          type="checkbox"
          checked={archived}
          onChange={(e) => setArchived(e.target.checked)}
        />
        Show Archived Projects
      </label>
      {!projects ? (
        !error && <LoadingPlaceholder label="Loading projects" />
      ) : projects.length === 0 ? (
        <Empty
          title={archived ? "No Archived Projects" : "No Projects Yet"}
          action={
            !archived &&
            settings?.canCreateProjects && (
              <Button className="primary" onClick={() => setCreating(true)}>
                Create Project
              </Button>
            )
          }
        >
          {archived
            ? "Projects you archive show here, read-only, ready to restore."
            : "Projects you create or are given rights in show here."}
        </Empty>
      ) : (
        <ul className="work-grid">
          {projects.map((p) => (
            <li key={p.id} className="work-card">
              <h3>
                <span className="work-key">{p.key}</span> {p.name}
              </h3>
              {p.description && <p>{p.description}</p>}
              <p>
                {templates[p.template]?.label ?? p.template} · Lead{" "}
                {p.leadName || "nobody"} · {p.open} open of {p.total}
              </p>
              <div className="work-actions">
                <a className="button" href={"#Issues?project=" + p.key}>
                  View Issues
                </a>
                {can(p, "administer") && (
                  <button type="button" onClick={() => setOpen(p)}>
                    Manage
                  </button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {creating && (
        <CreateProject
          onClose={() => setCreating(false)}
          onCreated={(p) => {
            setCreating(false);
            setOpen(p);
          }}
        />
      )}
    </div>
  );
}

function CreateProject({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (p: Project) => void;
}) {
  const [form, setForm] = useState({
    key: "",
    name: "",
    template: "software",
    description: "",
  });
  const [error, setError] = useState("");
  async function create() {
    setError("");
    try {
      onCreated(await api<Project>("/work/projects", "POST", form));
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Create Project" onClose={onClose}>
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={form.name}
            maxLength={120}
            onChange={(e) => {
              const name = e.target.value;
              const auto = name
                .toUpperCase()
                .replace(/[^A-Z0-9]/g, "")
                .slice(0, 6);
              setForm({
                ...form,
                name,
                key:
                  form.key === "" || form.key === suggest(form.name)
                    ? auto
                    : form.key,
              });
            }}
          />
        </Field>
        <Field
          label="Key"
          required
          hint="2 to 10 capital letters and digits, starting with a letter. Issue keys start with it, and it never changes."
        >
          <input
            value={form.key}
            maxLength={10}
            spellCheck={false}
            onChange={(e) =>
              setForm({ ...form, key: e.target.value.toUpperCase() })
            }
          />
        </Field>
        <Field label="Template">
          <select
            value={form.template}
            onChange={(e) => setForm({ ...form, template: e.target.value })}
          >
            {Object.entries(templates).map(([id, t]) => (
              <option key={id} value={id}>
                {t.label}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <p className="help-text">{templates[form.template]?.hint}</p>
      <Field label="Description">
        <textarea
          value={form.description}
          maxLength={4000}
          onChange={(e) => setForm({ ...form, description: e.target.value })}
        />
      </Field>
      <p className="help-text">
        You lead the project and hold every right in it. Add rules to share it.
      </p>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" onClick={create}>
          Create Project
        </Button>
      </div>
    </Modal>
  );
}

const suggest = (name: string) =>
  name
    .toUpperCase()
    .replace(/[^A-Z0-9]/g, "")
    .slice(0, 6);

function ProjectDetail({
  project,
  types,
  onBack,
  onChange,
}: {
  project: Project;
  types: IssueType[];
  onBack: () => void;
  onChange: (p: Project) => void;
}) {
  const [tab, setTab] = useState("details");
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK PROJECT"
        title={`${project.key} · ${project.name}`}
        keepDescription
        description={
          project.archivedAt
            ? "Archived: its issues are read-only."
            : `${project.open} open of ${project.total} issues`
        }
        action={
          <div className="work-actions">
            <a className="button" href={"#Issues?project=" + project.key}>
              View Issues
            </a>
            <button type="button" onClick={onBack}>
              All Projects
            </button>
          </div>
        }
      />
      <Tabs
        label="Project"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "details", label: "Details" },
          { id: "rights", label: "Rights" },
          { id: "components", label: "Components" },
          { id: "versions", label: "Versions" },
          { id: "workflows", label: "Workflows" },
          { id: "notifications", label: "Notifications" },
          { id: "desk", label: "Service Desk" },
          ...(can(project, "administer")
            ? [
                { id: "automation", label: "Alert Intake" },
                { id: "integrations", label: "Integrations" },
              ]
            : []),
        ]}
      >
        {tab === "details" && (
          <ProjectForm project={project} types={types} onSaved={onChange} />
        )}
        {tab === "rights" && <ProjectRules project={project} />}
        {tab === "components" && <Components project={project} />}
        {tab === "versions" && <Versions project={project} />}
        {tab === "workflows" && (
          <ProjectWorkflowsPanel project={project} types={types} />
        )}
        {tab === "notifications" && (
          <ProjectNotificationsPanel project={project} />
        )}
        {tab === "desk" && <ServiceDeskPanel project={project} types={types} />}
        {tab === "automation" && (
          <AlertIntakePanel project={project} types={types} />
        )}
        {tab === "integrations" && (
          <>
            <HooksPanel project={project} />
            <ChatPanel project={project} />
            <EmailInPanel project={project} types={types} />
            <PluginPanelsSwitch project={project} />
          </>
        )}
      </Tabs>
    </div>
  );
}

function ProjectForm({
  project,
  types,
  onSaved,
}: {
  project: Project;
  types: IssueType[];
  onSaved: (p: Project) => void;
}) {
  const [form, setForm] = useState(project);
  const [people, setPeople] = useState<Principals>({ people: [], groups: [] });
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");
  useEffect(() => {
    workApi
      .principals("", project.key)
      .then(setPeople)
      .catch(() => {});
  }, [project.key]);
  const path = "/work/projects/" + encodeURIComponent(project.key);
  async function save() {
    setError("");
    setSaved("");
    try {
      const p = await api<Project>(path, "PUT", {
        name: form.name,
        description: form.description,
        category: form.category,
        icon: form.icon,
        leadId: form.leadId,
        issueTypeIds: form.issueTypeIds,
        version: project.version,
      });
      setForm(p);
      onSaved(p);
      setSaved("Saved.");
    } catch (e) {
      setError(message(e));
    }
  }
  async function archive(restore: boolean) {
    setError("");
    try {
      onSaved(
        await api<Project>(path + (restore ? "/restore" : "/archive"), "POST"),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Details">
      <Facts
        items={[
          ["Key", <span className="work-key">{project.key}</span>],
          ["Template", templates[project.template]?.label ?? project.template],
        ]}
      />
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={form.name}
            maxLength={120}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Category">
          <input
            value={form.category}
            maxLength={60}
            onChange={(e) => setForm({ ...form, category: e.target.value })}
          />
        </Field>
        <Field label="Lead" hint="The lead holds every right in the project.">
          <select
            value={form.leadId}
            onChange={(e) => setForm({ ...form, leadId: e.target.value })}
          >
            {!people.people.some((p) => p.id === form.leadId) && (
              <option value={form.leadId}>{form.leadName || "Current"}</option>
            )}
            {people.people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <Field label="Description">
        <textarea
          value={form.description}
          maxLength={4000}
          onChange={(e) => setForm({ ...form, description: e.target.value })}
        />
      </Field>
      <fieldset>
        <legend>Issue Types</legend>
        <div className="work-check-grid">
          {types
            .filter((t) => !t.archived)
            .map((t) => (
              <label key={t.id} className="check">
                <input
                  type="checkbox"
                  checked={form.issueTypeIds.includes(t.id)}
                  onChange={(e) =>
                    setForm({
                      ...form,
                      issueTypeIds: e.target.checked
                        ? [...form.issueTypeIds, t.id]
                        : form.issueTypeIds.filter((x) => x !== t.id),
                    })
                  }
                />
                {t.name}
              </label>
            ))}
        </div>
      </fieldset>
      <ErrorBox error={error} />
      {saved && <p className="help-text">{saved}</p>}
      <div className="form-actions">
        {project.archivedAt ? (
          <Button onClick={() => archive(true)}>Restore Project</Button>
        ) : (
          <Button onClick={() => archive(false)}>Archive Project</Button>
        )}
        <a
          className="button"
          href={
            "/api/work/projects/" + encodeURIComponent(project.key) + "/config"
          }
          download={project.key.toLowerCase() + ".project.yaml"}
        >
          Export Configuration
        </a>
        <Button className="primary" onClick={save}>
          Save Project
        </Button>
      </div>
    </Panel>
  );
}

function ProjectRules({ project }: { project: Project }) {
  const [rules, setRules] = useState<Rules | null>(null);
  const [list, setList] = useState<Rule[]>([]);
  const [who, setWho] = useState<Principals>({ people: [], groups: [] });
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");
  const path = `/work/projects/${encodeURIComponent(project.key)}/rules`;
  const load = () =>
    api<Rules>(path)
      .then((r) => {
        setRules(r);
        setList(r.rules);
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    workApi
      .principals()
      .then(setWho)
      .catch(() => {});
  }, [project.key]);
  async function save() {
    setError("");
    setSaved("");
    try {
      const r = await api<Rules>(path, "PUT", {
        rules: list,
        fingerprint: rules?.fingerprint,
      });
      setRules(r);
      setList(r.rules);
      setSaved("Rights saved.");
    } catch (e) {
      setError(message(e));
    }
  }
  const set = (i: number, r: Rule) =>
    setList(list.map((x, n) => (n === i ? r : x)));
  if (!rules) return <ErrorBox error={error} />;
  return (
    <Panel title="Rights" meta={String(list.length)}>
      <p className="help-text">
        The lead and administrators hold every right. A rule gives people,
        groups or everyone signed in a set of rights; a deny rule takes every
        right away from whoever it names, whatever other rules say.
      </p>
      {list.length === 0 ? (
        <p className="help-text">
          No rules: only the lead and administrators see this project.
        </p>
      ) : (
        <TableWrap label="Rules">
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">Applies To</th>
                <th scope="col">Rights</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((r, i) => (
                <tr key={i}>
                  <td>
                    {r.principalKind === "everyone"
                      ? "Everyone signed in"
                      : (r.principalName ?? r.principalId)}
                    <small className="work-sub">
                      {r.principalKind === "group"
                        ? "Group"
                        : r.principalKind === "user"
                          ? "Person"
                          : ""}
                    </small>
                  </td>
                  <td>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={r.deny}
                        onChange={(e) =>
                          set(i, {
                            ...r,
                            deny: e.target.checked,
                            permissions: e.target.checked ? [] : ["browse"],
                          })
                        }
                      />
                      Deny Every Right
                    </label>
                    {!r.deny && (
                      <div className="work-check-grid">
                        {rules.permissions.map((p) => (
                          <label key={p} className="check">
                            <input
                              type="checkbox"
                              checked={r.permissions.includes(p)}
                              onChange={(e) =>
                                set(i, {
                                  ...r,
                                  permissions: e.target.checked
                                    ? [...r.permissions, p]
                                    : r.permissions.filter((x) => x !== p),
                                })
                              }
                            />
                            {permissionLabels[p] ?? p}
                          </label>
                        ))}
                      </div>
                    )}
                  </td>
                  <td className="work-cell-actions">
                    <button
                      type="button"
                      onClick={() => setList(list.filter((_, n) => n !== i))}
                    >
                      Remove
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <AddRule who={who} onAdd={(r) => setList([...list, r])} />
      <ErrorBox error={error} />
      {saved && <p className="help-text">{saved}</p>}
      <div className="form-actions">
        <button type="button" onClick={() => setList(rules.rules)}>
          Undo Changes
        </button>
        <Button className="primary" onClick={save}>
          Save Rights
        </Button>
      </div>
    </Panel>
  );
}

function AddRule({
  who,
  onAdd,
}: {
  who: Principals;
  onAdd: (r: Rule) => void;
}) {
  const [kind, setKind] = useState<Rule["principalKind"]>("user");
  const [id, setId] = useState("");
  const [preset, setPreset] = useState("Member");
  const choices = kind === "group" ? who.groups : who.people;
  return (
    <div className="work-filters">
      <Field label="Applies To">
        <select
          value={kind}
          onChange={(e) => {
            setKind(e.target.value as Rule["principalKind"]);
            setId("");
          }}
        >
          <option value="user">A Person</option>
          <option value="group">A Group</option>
          <option value="everyone">Everyone Signed In</option>
        </select>
      </Field>
      {kind !== "everyone" && (
        <Field label={kind === "group" ? "Group" : "Person"}>
          <select value={id} onChange={(e) => setId(e.target.value)}>
            <option value="">Choose</option>
            {choices.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      <Field label="Rights">
        <select value={preset} onChange={(e) => setPreset(e.target.value)}>
          {Object.keys(presets).map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
          <option value="Deny">Deny</option>
        </select>
      </Field>
      <div>
        <button
          type="button"
          disabled={kind !== "everyone" && !id}
          onClick={() => {
            onAdd({
              principalKind: kind,
              principalId: kind === "everyone" ? "" : id,
              principalName:
                kind === "everyone"
                  ? "Everyone signed in"
                  : choices.find((c) => c.id === id)?.name,
              permissions:
                preset === "Deny" ? [] : ([...presets[preset]] as Permission[]),
              deny: preset === "Deny",
            });
            setId("");
          }}
        >
          Add Rule
        </button>
      </div>
    </div>
  );
}

function Components({ project }: { project: Project }) {
  const [list, setList] = useState<Component[] | null>(null);
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const path = `/work/projects/${encodeURIComponent(project.key)}/components`;
  const load = () =>
    api<Component[]>(path)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [project.key]);
  async function add() {
    setError("");
    try {
      await api(path, "POST", { name });
      setName("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const [teams, setTeams] = useState<Team[]>([]);
  useEffect(() => {
    planApi
      .teams()
      .then(setTeams)
      .catch(() => {});
  }, []);
  async function update(c: Component, change: Partial<Component>) {
    setError("");
    try {
      await api("/work/components/" + c.id, "PUT", {
        name: c.name,
        description: c.description,
        leadId: c.leadId,
        teamId: c.teamId ?? "",
        archived: c.archived,
        ...change,
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function toggle(c: Component) {
    setError("");
    try {
      await api("/work/components/" + c.id, "PUT", {
        name: c.name,
        description: c.description,
        leadId: c.leadId,
        teamId: c.teamId ?? "",
        archived: !c.archived,
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Components" meta={list ? String(list.length) : undefined}>
      <p className="help-text">
        Parts of what the project looks after; issues name the components they
        touch.
      </p>
      {list && list.length > 0 && (
        <ul className="work-list">
          {list.map((c) => (
            <li key={c.id}>
              <strong>{c.name}</strong>
              {c.archived && <Badge>Archived</Badge>}
              {teams.length > 0 && (
                <select
                  aria-label={`Team for ${c.name}`}
                  value={c.teamId ?? ""}
                  onChange={(e) => update(c, { teamId: e.target.value })}
                >
                  <option value="">No Team</option>
                  {teams.map((t) => (
                    <option key={t.id} value={t.id}>
                      {t.name}
                    </option>
                  ))}
                </select>
              )}
              <button type="button" onClick={() => toggle(c)}>
                {c.archived ? "Restore" : "Archive"}
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="work-filters">
        <Field label="New Component">
          <input
            value={name}
            maxLength={120}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <div>
          <Button disabled={!name.trim()} onClick={add}>
            Add Component
          </Button>
        </div>
      </div>
      <ErrorBox error={error} />
    </Panel>
  );
}

/** ProjectWorkflowsPanel chooses the workflow the project's issues follow,
 * with a different one for some issue types. */
function ProjectWorkflowsPanel({
  project,
  types,
}: {
  project: Project;
  types: IssueType[];
}) {
  const [current, setCurrent] = useState<ProjectWorkflows | null>(null);
  const [form, setForm] = useState<ProjectWorkflows | null>(null);
  const [workflows, setWorkflows] = useState<Workflow[]>([]);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const path = `/work/projects/${encodeURIComponent(project.key)}/workflows`;
  useEffect(() => {
    api<ProjectWorkflows>(path)
      .then((w) => {
        setCurrent(w);
        setForm(w);
      })
      .catch((e) => setError(message(e)));
    api<Workflow[]>("/work/workflows")
      .then(setWorkflows)
      .catch(() => {});
  }, [project.key]);
  const admin = can(project, "administer");
  const usable = workflows.filter((w) => w.published > 0 && !w.archived);
  const nameOf = (id: string) =>
    workflows.find((w) => w.id === id)?.name ?? "Unknown workflow";
  async function save() {
    if (!form) return;
    setError("");
    setSaved(false);
    try {
      const w = await api<ProjectWorkflows>(path, "PUT", form);
      setCurrent(w);
      setForm(w);
      setSaved(true);
    } catch (e) {
      setError(message(e));
    }
  }
  const typeOf = (id: string) =>
    form?.types.find((t) => t.typeId === id)?.workflowId ?? "";
  return (
    <Panel title="Workflows">
      <p className="help-text">
        The statuses and transitions this project's issues follow. Changing a
        workflow moves the issues onto it at once; an issue whose status the new
        workflow lacks goes to its first status.
      </p>
      <ErrorBox error={error} />
      {!form || !current ? (
        !error && <LoadingPlaceholder label="Loading workflows" />
      ) : !admin ? (
        <Facts
          items={[
            ["Default", nameOf(current.default)],
            ...current.types.map(
              (t) =>
                [
                  types.find((x) => x.id === t.typeId)?.name ?? "A type",
                  nameOf(t.workflowId),
                ] as [string, string],
            ),
          ]}
        />
      ) : (
        <>
          <div className="work-form">
            <Field label="Default Workflow">
              <select
                value={form.default}
                onChange={(e) => setForm({ ...form, default: e.target.value })}
              >
                {usable.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                  </option>
                ))}
              </select>
            </Field>
            {types
              .filter((t) => !t.archived)
              .map((t) => (
                <Field key={t.id} label={t.name}>
                  <select
                    value={typeOf(t.id)}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        types: [
                          ...form.types.filter((x) => x.typeId !== t.id),
                          ...(e.target.value
                            ? [{ typeId: t.id, workflowId: e.target.value }]
                            : []),
                        ],
                      })
                    }
                  >
                    <option value="">The Default Workflow</option>
                    {usable.map((w) => (
                      <option key={w.id} value={w.id}>
                        {w.name}
                      </option>
                    ))}
                  </select>
                </Field>
              ))}
          </div>
          <div className="form-actions">
            {saved && <span role="status">Saved</span>}
            <Button className="primary" onClick={save}>
              Save Workflows
            </Button>
          </div>
        </>
      )}
    </Panel>
  );
}

function Versions({ project }: { project: Project }) {
  const [list, setList] = useState<Version[] | null>(null);
  const [form, setForm] = useState({ name: "", releaseDate: "" });
  const [error, setError] = useState("");
  const path = `/work/projects/${encodeURIComponent(project.key)}/versions`;
  const load = () =>
    api<Version[]>(path)
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [project.key]);
  async function add() {
    setError("");
    try {
      await api(path, "POST", {
        name: form.name,
        releaseDate: form.releaseDate || null,
      });
      setForm({ name: "", releaseDate: "" });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function update(v: Version, change: Partial<Version>) {
    setError("");
    try {
      await api("/work/versions/" + v.id, "PUT", { ...v, ...change });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Versions" meta={list ? String(list.length) : undefined}>
      <p className="help-text">Releases issues are fixed in or found in.</p>
      {list && list.length > 0 && (
        <ul className="work-list">
          {list.map((v) => (
            <li key={v.id}>
              <strong>{v.name}</strong>
              {v.releaseDate && (
                <span className="work-muted">{v.releaseDate}</span>
              )}
              {v.released && <Badge tone="good">Released</Badge>}
              {v.archived && <Badge>Archived</Badge>}
              <button
                type="button"
                onClick={() => update(v, { released: !v.released })}
              >
                {v.released ? "Mark Unreleased" : "Mark Released"}
              </button>
              <button
                type="button"
                onClick={() => update(v, { archived: !v.archived })}
              >
                {v.archived ? "Restore" : "Archive"}
              </button>
              <ReleaseNotesButton version={v} />
            </li>
          ))}
        </ul>
      )}
      <div className="work-filters">
        <Field label="New Version">
          <input
            value={form.name}
            maxLength={120}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Release Date">
          <input
            type="date"
            value={form.releaseDate}
            onChange={(e) => setForm({ ...form, releaseDate: e.target.value })}
          />
        </Field>
        <div>
          <Button disabled={!form.name.trim()} onClick={add}>
            Add Version
          </Button>
        </div>
      </div>
      <ErrorBox error={error} />
    </Panel>
  );
}

/** PluginPanelsSwitch says whether the project's issues show the panels
 * of plugins an administrator granted in Work Settings. */
function PluginPanelsSwitch({ project }: { project: Project }) {
  const [state, setState] = useState<PluginPanelsSetting | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    importApi
      .pluginPanels(project.key)
      .then(setState)
      .catch((e) => setError(message(e)));
  }, [project.key]);
  return (
    <Panel
      title="Plugin Panels"
      meta={state ? (state.effective ? "Shown" : "Hidden") : undefined}
    >
      <p className="help-text">
        Plugins granted an issue panel in Work Settings read issue keys,
        summaries, types, statuses and labels. By default they are shown when
        everyone signed in may browse the project, and hidden in restricted
        projects.
      </p>
      <ErrorBox error={error} />
      {state && (
        <Field label="Show Plugin Panels">
          <select
            value={state.mode}
            onChange={async (e) => {
              setError("");
              try {
                setState(
                  await importApi.setPluginPanels(
                    project.key,
                    e.target.value as PluginPanelsSetting["mode"],
                  ),
                );
              } catch (err) {
                setError(message(err));
              }
            }}
          >
            <option value="default">Default (Only In Open Projects)</option>
            <option value="on">Always</option>
            <option value="off">Never</option>
          </select>
        </Field>
      )}
    </Panel>
  );
}
