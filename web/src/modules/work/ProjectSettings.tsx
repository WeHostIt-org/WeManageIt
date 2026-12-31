import { useContext, useEffect, useState } from "react";
import { WorkspacesField } from "../../components/WorkspaceScope";
import { InTenant } from "../../lib/in-tenant";
import { api, message } from "../../lib/api";
import { projectSettingsHash } from "../../lib/workroute";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field, TableWrap } from "../../components/ui";
import { Facts, Panel, Status } from "../../components/workspace";
import { differs } from "../../components/SettingsSection";
import { edited, ProjectScope } from "./ProjectScope";
import { SaveAsTemplate } from "./ProjectTemplates";
import { WorkRules } from "./Automation";
import { ProjectBoards } from "./Boards";
import {
  can,
  usable,
  workApi,
  planApi,
  importApi,
  type Component,
  type PluginPanelsSetting,
  type Team,
  type IssueType,
  type Principals,
  type Project,
  type ProjectWorkflows,
  type Version,
  type Workflow,
} from "./model";
import {
  AlertIntakePanel,
  BranchPanel,
  DevRulesPanel,
  EmailInPanel,
  HooksPanel,
  ChatPanel,
  ProjectNotificationsPanel,
  ReleaseNotesButton,
} from "./ProjectIntegrations";
import { SecurityLevels } from "./Security";
import { ServiceDeskPanel } from "./ServiceDesk";
import { IssueTemplates } from "./Templates";
import { Fields, Statuses } from "./WorkSettings";
import { Workflows } from "./Workflows";
import { ProjectRoles, ProjectRules } from "./Rights";
import { MergeVersion, ReleaseVersion, SharedReleases } from "./Releasing";
import { SettingsNav, TabHead, usePeople } from "./ui";
import "./work.css";

type Section = {
  id: string;
  label: string;
  admin?: boolean;
  advanced?: boolean;
};

/** Whether this browser lists the advanced sections. */
const advancedKey = "wmi.work.settings.advanced";

/** The sections of Project Settings. The ones marked admin are for project
 * administrators; the rest are read-only for everyone else. The ones marked
 * advanced are listed with the Advanced switch on, or while one is open. */
const sections: Section[] = [
  { id: "details", label: "Details", admin: true },
  { id: "access", label: "People and Access", admin: true },
  { id: "security", label: "Security Levels", admin: true, advanced: true },
  { id: "templates", label: "Issue Templates" },
  { id: "components", label: "Components" },
  { id: "versions", label: "Versions" },
  { id: "workflows", label: "Workflows" },
  { id: "statuses", label: "Statuses", admin: true, advanced: true },
  { id: "fields", label: "Fields", admin: true, advanced: true },
  { id: "boards", label: "Boards" },
  { id: "notifications", label: "Notifications" },
  { id: "desk", label: "Service Desk", admin: true },
  { id: "automation", label: "Automation", admin: true, advanced: true },
  { id: "integrations", label: "Integrations", admin: true, advanced: true },
];

/** ProjectSettings holds what belongs to one project; what every project
 * shares is in Work Settings. */
export default function ProjectSettings({
  project,
  section,
  onChange,
}: {
  project: Project;
  section: string;
  onChange: () => void;
}) {
  const admin = can(project, "administer");
  const [types, setTypes] = useState<IssueType[]>([]);
  useEffect(() => {
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
  }, []);
  const [advanced, setAdvanced] = useState(
    () => localStorage.getItem(advancedKey) === "1",
  );
  const allowed = sections.filter((s) => admin || !s.admin);
  const shown = allowed.filter(
    (s) => advanced || !s.advanced || s.id === section,
  );
  const current = shown.find((s) => s.id === section) ?? shown[0];
  return (
    <>
      <TabHead title="Project Settings">
        <a className="button" href="#Work settings">
          Work Settings
        </a>
      </TabHead>
      {!admin && (
        <p className="help-text">
          Only project administrators change these settings.
        </p>
      )}
      <SettingsNav
        label="Project Settings"
        sections={shown}
        current={current.id}
        hrefOf={(id) => projectSettingsHash(project.key, id)}
        footer={
          <label className="check work-advanced">
            <input
              type="checkbox"
              role="switch"
              checked={advanced}
              onChange={(e) => {
                setAdvanced(e.target.checked);
                localStorage.setItem(advancedKey, e.target.checked ? "1" : "0");
              }}
            />
            Advanced
          </label>
        }
      >
        {current.id === "details" && (
          <ProjectForm project={project} types={types} onSaved={onChange} />
        )}
        {current.id === "access" && (
          <>
            <ProjectRules project={project} />
            <ProjectRoles project={project} />
          </>
        )}
        {current.id === "security" && <SecurityLevels project={project} />}
        {current.id === "templates" && (
          <IssueTemplates project={project} types={types} />
        )}
        {current.id === "components" && <Components project={project} />}
        {current.id === "versions" && <Versions project={project} />}
        {current.id === "workflows" && (
          <ProjectWorkflowsPanel
            project={project}
            types={types}
            onChange={onChange}
          />
        )}
        {current.id === "statuses" && <Statuses admin project={project} />}
        {current.id === "fields" && <Fields admin project={project} />}
        {current.id === "boards" && <ProjectBoards project={project} />}
        {current.id === "notifications" && (
          <ProjectNotificationsPanel project={project} />
        )}
        {current.id === "desk" && (
          <ServiceDeskPanel
            project={project}
            types={types}
            onChange={onChange}
          />
        )}
        {current.id === "automation" && (
          <>
            <AlertIntakePanel project={project} types={types} />
            <WorkRules project={project.key} />
          </>
        )}
        {current.id === "integrations" && (
          <>
            <HooksPanel project={project} />
            <BranchPanel project={project} />
            <DevRulesPanel project={project} />
            <ChatPanel project={project} />
            <EmailInPanel project={project} types={types} />
            <PluginPanelsSwitch project={project} />
          </>
        )}
      </SettingsNav>
    </>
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
  const inTenant = useContext(InTenant);
  const [form, setForm] = useState(project);
  const [people, setPeople] = useState<Principals>({
    people: [],
    groups: [],
    roles: [],
  });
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
        workspaces: form.workspaces,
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
      <ProjectScope
        project={project}
        changed={differs(form, project, [
          "name",
          "description",
          "category",
          "icon",
          "leadId",
          "issueTypeIds",
          "workspaces",
        ])}
      />
      <Facts
        items={[
          ["Key", <span className="work-key">{project.key}</span>],
          ["Template", project.templateName],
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
      {!inTenant && (
        <WorkspacesField
          page="Issues"
          value={form.workspaces ?? []}
          onChange={(workspaces) => setForm({ ...form, workspaces })}
        >
          This project's issues show in these workspaces' Issues tabs too, for
          people who may see them.
        </WorkspacesField>
      )}
      <ErrorBox error={error} />
      <p className="work-note" role="status">
        {saved}
      </p>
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
        <SaveAsTemplate project={project} />
        <Button className="primary" onClick={save}>
          Save Project
        </Button>
      </div>
    </Panel>
  );
}

function Components({ project }: { project: Project }) {
  const [list, setList] = useState<Component[] | null>(null);
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const admin = can(project, "components");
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
  const people = usePeople(project.key);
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
      <ProjectScope project={project} />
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
              {!admin && c.leadName && (
                <span className="work-muted">Led by {c.leadName}</span>
              )}
              {admin && (
                <>
                  <select
                    aria-label={`Lead of ${c.name}`}
                    value={c.leadId}
                    onChange={(e) =>
                      update(c, {
                        leadId: e.target.value,
                        ...(e.target.value ? {} : { assignLead: false }),
                      })
                    }
                  >
                    <option value="">No Lead</option>
                    {c.leadId && !people.some((p) => p.id === c.leadId) && (
                      <option value={c.leadId}>{c.leadName}</option>
                    )}
                    {people.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                  {c.leadId && (
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={!!c.assignLead}
                        onChange={(e) =>
                          update(c, { assignLead: e.target.checked })
                        }
                      />
                      <span>
                        Assign New Issues to the Lead
                        <span className="sr-only"> of {c.name}</span>
                      </span>
                    </label>
                  )}
                </>
              )}
              {admin && teams.length > 0 && (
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
              {admin && (
                <button type="button" onClick={() => toggle(c)}>
                  {c.archived ? "Restore" : "Archive"}
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {list?.length === 0 && <p className="muted">No components yet.</p>}
      {admin && (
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
      )}
      <ErrorBox error={error} />
    </Panel>
  );
}

/** ProjectWorkflowsPanel chooses the workflow the project's issues follow,
 * with a different one for some issue types. */
function ProjectWorkflowsPanel({
  project,
  types,
  onChange,
}: {
  project: Project;
  types: IssueType[];
  onChange: () => void;
}) {
  const [current, setCurrent] = useState<ProjectWorkflows | null>(null);
  const [form, setForm] = useState<ProjectWorkflows | null>(null);
  const [workflows, setWorkflows] = useState<Workflow[]>([]);
  const list = () =>
    api<Workflow[]>("/work/workflows")
      .then(setWorkflows)
      .catch(() => {});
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
    void list();
  }, [project.key]);
  const admin = can(project, "administer");
  const choices = usable(workflows, project.id).filter(
    (w) => w.published > 0 && !w.archived,
  );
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
      onChange();
    } catch (e) {
      setError(message(e));
    }
  }
  const typeOf = (id: string) =>
    form?.types.find((t) => t.typeId === id)?.workflowId ?? "";
  return (
    <>
      <Panel title="Workflows">
        <ProjectScope
          project={project}
          changed={admin && edited(form, current)}
        />
        <p className="help-text">
          The statuses and transitions this project's issues follow. Changing a
          workflow moves the issues onto it at once; an issue whose status the
          new workflow lacks goes to its first status.
        </p>
        <ErrorBox error={error} />
        {!form || !current ? (
          !error && <LoadingPlaceholder label="Loading workflows" />
        ) : !admin ? (
          <Facts
            items={[
              ["Move Freely", current.free ? "On" : "Off"],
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
            <div className="work-free">
              <label className="check">
                <input
                  type="checkbox"
                  checked={!!form.free}
                  aria-describedby="work-free-moves"
                  onChange={(e) => setForm({ ...form, free: e.target.checked })}
                />
                Move Freely
              </label>
              <p className="work-muted" id="work-free-moves">
                {current.free && !form.free
                  ? "The workflows below apply again once you save. An issue whose status its workflow lacks goes to the workflow's first status."
                  : "Issues move to any status this project uses, its own included, and change to any type. The rules, required fields and approvals of the workflows below are not checked. People still need the right to change an issue."}
              </p>
            </div>
            <div className="work-form">
              <Field label="Default Workflow">
                <select
                  value={form.default}
                  onChange={(e) =>
                    setForm({ ...form, default: e.target.value })
                  }
                >
                  {choices.map((w) => (
                    <option key={w.id} value={w.id}>
                      {w.name}
                      {w.ownerProjectId && " (this project's own)"}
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
                      {choices.map((w) => (
                        <option key={w.id} value={w.id}>
                          {w.name}
                          {w.ownerProjectId && " (this project's own)"}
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
      {admin && <Workflows admin project={project} onChange={list} />}
    </>
  );
}

function Versions({ project }: { project: Project }) {
  const [list, setList] = useState<Version[] | null>(null);
  const [form, setForm] = useState({ name: "", releaseDate: "" });
  const [error, setError] = useState("");
  const [releasing, setReleasing] = useState<Version | null>(null);
  const [merging, setMerging] = useState<Version | null>(null);
  const [said, setSaid] = useState("");
  const finished = (text: string) => {
    setReleasing(null);
    setMerging(null);
    setSaid(text);
    void load();
  };
  const admin = can(project, "versions");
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
    <>
      <Panel title="Versions" meta={list ? String(list.length) : undefined}>
        <ProjectScope project={project} />
        <p className="help-text">Releases issues are fixed in or found in.</p>
        <p className="work-note" role="status">
          {said}
        </p>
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
                {admin && (
                  <>
                    {v.released ? (
                      <button
                        type="button"
                        onClick={() => update(v, { released: false })}
                      >
                        Mark Unreleased
                      </button>
                    ) : (
                      !v.archived && (
                        <button type="button" onClick={() => setReleasing(v)}>
                          Release
                          <span className="sr-only"> {v.name}</span>
                        </button>
                      )
                    )}
                    {!v.released &&
                      !v.archived &&
                      list.some(
                        (x) => x.id !== v.id && !x.released && !x.archived,
                      ) && (
                        <button type="button" onClick={() => setMerging(v)}>
                          Merge Into
                          <span className="sr-only"> another: {v.name}</span>
                        </button>
                      )}
                    <button
                      type="button"
                      onClick={() => update(v, { archived: !v.archived })}
                    >
                      {v.archived ? "Restore" : "Archive"}
                    </button>
                  </>
                )}
                <ReleaseNotesButton version={v} />
              </li>
            ))}
          </ul>
        )}
        {list?.length === 0 && <p className="muted">No versions yet.</p>}
        {admin && (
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
                onChange={(e) =>
                  setForm({ ...form, releaseDate: e.target.value })
                }
              />
            </Field>
            <div>
              <Button disabled={!form.name.trim()} onClick={add}>
                Add Version
              </Button>
            </div>
          </div>
        )}
        <ErrorBox error={error} />
        {releasing && list && (
          <ReleaseVersion
            version={releasing}
            versions={list}
            onClose={() => setReleasing(null)}
            onDone={finished}
          />
        )}
        {merging && list && (
          <MergeVersion
            version={merging}
            versions={list}
            onClose={() => setMerging(null)}
            onDone={finished}
          />
        )}
      </Panel>
      <SharedReleases project={project} />
    </>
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
      <ProjectScope project={project} />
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
            <option value="default">Default (Only in Open Projects)</option>
            <option value="on">Always</option>
            <option value="off">Never</option>
          </select>
        </Field>
      )}
    </Panel>
  );
}
