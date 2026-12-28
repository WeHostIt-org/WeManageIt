import { useEffect, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Badge,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Panel } from "../../components/workspace";
import { ProjectScope } from "./ProjectScope";
import { RoleSettings } from "./Rights";
import { differs, SettingScope } from "../../components/SettingsSection";
import {
  categoryLabels,
  fieldTypeLabels,
  formulaFields,
  levelLabel,
  setWorkday,
  workApi,
  type Field as WorkField,
  type FieldType,
  type IssueType,
  type LinkType,
  type Option,
  type Project,
  type Screen,
  type Status,
  type WorkSettings as Settings,
  grantKinds,
  grantsFrom,
  grantsText,
} from "./model";
import { CannedResponses, CustomersPanel, SLACalendars } from "./ServiceDesk";
import { WorkRules } from "./Automation";
import { ChoiceSettings } from "./ChoiceSettings";
import { useWorkHash } from "./store";
import { SettingsNav } from "./ui";
import { ImportsPanel } from "./Imports";
import { Schemes } from "./Schemes";
import { Workflows } from "./Workflows";
import "./work.css";

const sections = [
  { id: "general", label: "General" },
  { id: "types", label: "Issue Types" },
  { id: "statuses", label: "Statuses" },
  { id: "choices", label: "Priorities and Resolutions" },
  { id: "links", label: "Link Types" },
  { id: "roles", label: "Project Roles" },
  { id: "fields", label: "Custom Fields" },
  { id: "screens", label: "Screens" },
  { id: "workflows", label: "Workflows" },
  { id: "schemes", label: "Shared Schemes" },
  { id: "automation", label: "Automation Rules" },
  { id: "calendars", label: "SLA Calendars" },
  { id: "customers", label: "Customers" },
  { id: "canned", label: "Canned Responses" },
  { id: "imports", label: "Imports" },
];

/** WorkSettings is what every project shares: the tenant's Work settings,
 * issue types, statuses, link types, custom fields, screens, workflows and
 * automation rules. Administrators change them; everyone may read them. One
 * project's own settings are in its Project Settings. */
export default function WorkSettings({ section }: { section?: string }) {
  const asked =
    new URLSearchParams(useWorkHash().split("?")[1] ?? "").get("section") ??
    section;
  const tab = sections.find((s) => s.id === asked)?.id ?? "general";
  const [settings, setSettings] = useState<Settings | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    workApi
      .settings()
      .then(setSettings)
      .catch((e) => setError(message(e)));
  }, []);
  const admin = !!settings?.canAdminister;
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Work Settings"
        description="Issue types, statuses, custom fields, screens, workflows and rules every project shares. A project's own settings are in its Project Settings."
      />
      <ErrorBox error={error} />
      {!settings ? (
        !error && <LoadingPlaceholder label="Loading settings" />
      ) : (
        <SettingsNav
          label="Work Settings"
          sections={sections}
          current={tab}
          hrefOf={(id) => "#Work settings?section=" + id}
        >
          {!admin && (
            <p className="help-text">
              Only administrators change these settings.
            </p>
          )}
          {tab === "general" && (
            <General settings={settings} admin={admin} onSaved={setSettings} />
          )}
          {tab === "types" && <Types admin={admin} max={settings.maxLevel} />}
          {tab === "statuses" && <Statuses admin={admin} />}
          {tab === "choices" && <ChoiceSettings admin={admin} />}
          {tab === "links" && <LinkTypes admin={admin} />}
          {tab === "roles" && <RoleSettings admin={admin} />}
          {tab === "fields" && <Fields admin={admin} />}
          {tab === "screens" && <Screens admin={admin} />}
          {tab === "workflows" && <Workflows admin={admin} />}
          {tab === "schemes" && <Schemes admin={admin} />}
          {tab === "calendars" && <SLACalendars admin={admin} />}
          {tab === "customers" && <CustomersPanel admin={admin} />}
          {tab === "canned" && <CannedResponses />}
          {tab === "automation" && <WorkRules />}
          {tab === "imports" && <ImportsPanel admin={admin} />}
        </SettingsNav>
      )}
    </div>
  );
}

function General({
  settings,
  admin,
  onSaved,
}: {
  settings: Settings;
  admin: boolean;
  onSaved: (s: Settings) => void;
}) {
  const formOf = (s: Settings) => ({
    ...s,
    types: s.attachmentTypes.join(" "),
    panels: (s.panelPlugins ?? []).join(" "),
  });
  const [form, setForm] = useState(() => formOf(settings));
  const [grants, setGrants] = useState(grantsText(settings.pluginGrants));
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");
  async function save() {
    setError("");
    setSaved("");
    try {
      const s = await api<Settings>("/work/settings", "PUT", {
        createRole: form.createRole,
        maxAttachmentMb: Number(form.maxAttachmentMb),
        attachmentTypes: form.types
          .toLowerCase()
          .split(/[\s,.]+/)
          .filter(Boolean),
        maxLevel: Number(form.maxLevel),
        absenceVisibility: form.absenceVisibility,
        importKeepDays: Number(form.importKeepDays),
        hoursPerDay: Number(form.hoursPerDay),
        daysPerWeek: Number(form.daysPerWeek),
        aiInternalComments: form.aiInternalComments,
        panelPlugins: form.panels
          .toLowerCase()
          .split(/[\s,]+/)
          .filter(Boolean),
        pluginGrants: grantsFrom(grants),
        version: settings.version,
      });
      setGrants(grantsText(s.pluginGrants));
      setWorkday({ hours: s.hoursPerDay, days: s.daysPerWeek });
      onSaved(s);
      setForm(formOf(s));
      setSaved("Settings saved.");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="General">
      <SettingScope
        scope="workspace"
        detail="in every Work project"
        changed={
          differs(form, formOf(settings)) ||
          differs(grants, grantsText(settings.pluginGrants))
        }
      />
      <fieldset disabled={!admin}>
        <div className="work-form">
          <Field label="Who May Create Projects">
            <select
              value={form.createRole}
              onChange={(e) =>
                setForm({
                  ...form,
                  createRole: e.target.value as Settings["createRole"],
                })
              }
            >
              <option value="viewer">Everyone Signed In</option>
              <option value="operator">Operators and Administrators</option>
              <option value="admin">Administrators Only</option>
            </select>
          </Field>
          <Field label="Largest File (MB)" hint="1 to 100.">
            <input
              type="number"
              min={1}
              max={100}
              value={form.maxAttachmentMb}
              onChange={(e) =>
                setForm({ ...form, maxAttachmentMb: Number(e.target.value) })
              }
            />
          </Field>
          <Field
            label="Highest Issue Level"
            hint="1 is epics; raise it for levels above epics, up to 5."
          >
            <input
              type="number"
              min={1}
              max={5}
              value={form.maxLevel}
              onChange={(e) =>
                setForm({ ...form, maxLevel: Number(e.target.value) })
              }
            />
          </Field>
          <Field
            label="Who Sees Absence Dates"
            hint="Others see only capacity numbers, without names. Notes stay with the person and administrators."
          >
            <select
              value={form.absenceVisibility}
              onChange={(e) =>
                setForm({
                  ...form,
                  absenceVisibility: e.target
                    .value as Settings["absenceVisibility"],
                })
              }
            >
              <option value="team">Team and Administrators</option>
              <option value="everyone">Everyone</option>
            </select>
          </Field>
          <Field
            label="Keep Import Sources (Days)"
            hint="1 to 365. After this, an import's stored copy of its source is dropped; the issues stay."
          >
            <input
              type="number"
              min={1}
              max={365}
              value={form.importKeepDays}
              onChange={(e) =>
                setForm({ ...form, importKeepDays: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Hours in a Working Day" hint="What 1d means, 1 to 24.">
            <input
              type="number"
              min={1}
              max={24}
              value={form.hoursPerDay}
              onChange={(e) =>
                setForm({ ...form, hoursPerDay: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Days in a Working Week" hint="What 1w means, 1 to 7.">
            <input
              type="number"
              min={1}
              max={7}
              value={form.daysPerWeek}
              onChange={(e) =>
                setForm({ ...form, daysPerWeek: Number(e.target.value) })
              }
            />
          </Field>
        </div>
        <div className="work-form">
          <Field
            label="Plugins with Issue Panels"
            hint="Plugin IDs separated by spaces. Only these plugins show a panel on issues, and only in projects whose plugin panel switch is on. A panel reads issue keys, summaries, types, statuses and labels."
          >
            <input
              value={form.panels}
              maxLength={2000}
              spellCheck={false}
              onChange={(e) => setForm({ ...form, panels: e.target.value })}
            />
          </Field>
          {grantKinds.map((k) => (
            <Field
              key={k.key}
              label={k.label}
              hint={
                k.hint +
                " Plugin IDs separated by spaces; used only in projects whose plugin switch is on."
              }
            >
              <input
                value={grants[k.key]}
                maxLength={2000}
                spellCheck={false}
                onChange={(e) =>
                  setGrants({ ...grants, [k.key]: e.target.value })
                }
              />
            </Field>
          ))}
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={form.aiInternalComments}
            onChange={(e) =>
              setForm({ ...form, aiInternalComments: e.target.checked })
            }
          />
          Let Cloud Models Read Internal Comments
        </label>
        <p className="help-text">
          AI helpers on issues always send internal comments to local models.
          Tick this to send them to cloud models too; otherwise cloud models see
          only public comments.
        </p>
        <Field
          label="File Types Issues May Hold"
          hint="Extensions separated by spaces. Pages, scripts and programs are never allowed, whatever this says."
        >
          <input
            value={form.types}
            maxLength={600}
            spellCheck={false}
            onChange={(e) => setForm({ ...form, types: e.target.value })}
          />
        </Field>
      </fieldset>
      <ErrorBox error={error} />
      <p className="work-note" role="status">
        {saved}
      </p>
      {admin && (
        <div className="form-actions">
          <Button className="primary" onClick={save}>
            Save Settings
          </Button>
        </div>
      )}
    </Panel>
  );
}

/** useList loads one of the tenant's lists. */
function useList<T>(load: () => Promise<T[]>) {
  const [list, setList] = useState<T[] | null>(null);
  const [error, setError] = useState("");
  const reload = () =>
    load()
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void reload();
  }, []);
  return { list, error, setError, reload };
}

function Types({ admin, max }: { admin: boolean; max: number }) {
  const { list, error, setError, reload } = useList(workApi.types);
  const [edit, setEdit] = useState<Partial<IssueType> | null>(null);
  async function save() {
    if (!edit) return;
    setError("");
    try {
      await api(
        edit.id ? "/work/issue-types/" + edit.id : "/work/issue-types",
        edit.id ? "PUT" : "POST",
        {
          name: edit.name ?? "",
          description: edit.description ?? "",
          icon: edit.icon ?? "",
          level: edit.level ?? 0,
          position: edit.position ?? 0,
          archived: !!edit.archived,
        },
      );
      setEdit(null);
      await reload();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Issue Types"
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <button type="button" onClick={() => setEdit({ level: 0 })}>
            Add Issue Type
          </button>
        )
      }
    >
      <SettingScope scope="workspace" detail="in every Work project" />
      <p className="help-text">
        A type's level places it in the hierarchy: sub-tasks sit under standard
        issues, standard issues under epics, and epics under any higher levels.
      </p>
      <ErrorBox error={error} />
      {list && (
        <TableWrap label="Issue types">
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Level</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((t) => (
                <tr key={t.id}>
                  <td>
                    {t.name} {t.archived && <Badge>Archived</Badge>}
                    {t.description && (
                      <small className="work-sub">{t.description}</small>
                    )}
                  </td>
                  <td>{levelLabel(t.level)}</td>
                  <td className="work-cell-actions">
                    {admin && (
                      <button type="button" onClick={() => setEdit(t)}>
                        Edit
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {edit && (
        <Modal
          title={edit.id ? "Edit Issue Type" : "Add Issue Type"}
          onClose={() => setEdit(null)}
        >
          <div className="work-form">
            <Field label="Name" required>
              <input
                value={edit.name ?? ""}
                maxLength={60}
                onChange={(e) => setEdit({ ...edit, name: e.target.value })}
              />
            </Field>
            <Field label="Level">
              <select
                value={edit.level ?? 0}
                onChange={(e) =>
                  setEdit({ ...edit, level: Number(e.target.value) })
                }
              >
                {Array.from({ length: max + 2 }, (_, i) => i - 1).map((l) => (
                  <option key={l} value={l}>
                    {levelLabel(l)}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <Field label="Description">
            <input
              value={edit.description ?? ""}
              maxLength={500}
              onChange={(e) =>
                setEdit({ ...edit, description: e.target.value })
              }
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={!!edit.archived}
              onChange={(e) => setEdit({ ...edit, archived: e.target.checked })}
            />
            Archived (No New Issues of This Type)
          </label>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={() => setEdit(null)}>
              Cancel
            </button>
            <Button className="primary" onClick={save}>
              Save Issue Type
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

/** Statuses lists the shared statuses or, with a project, its own. */
export function Statuses({
  admin,
  project,
}: {
  admin: boolean;
  project?: Project;
}) {
  const owner = project?.id ?? "";
  const {
    list: all,
    error,
    setError,
    reload,
  } = useList(() => workApi.statuses());
  const list = all && all.filter((s) => s.ownerProjectId === owner);
  const [edit, setEdit] = useState<Partial<Status> | null>(null);
  async function save() {
    if (!edit) return;
    setError("");
    try {
      await api(
        edit.id ? "/work/statuses/" + edit.id : "/work/statuses",
        edit.id ? "PUT" : "POST",
        {
          name: edit.name ?? "",
          category: edit.category ?? "todo",
          position: edit.position ?? (list?.length ?? 0) + 1,
          archived: !!edit.archived,
          ownerProjectId: owner,
        },
      );
      setEdit(null);
      await reload();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title={project ? "This Project's Own Statuses" : "Statuses"}
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <button
            type="button"
            onClick={() => setEdit({ category: "in_progress" })}
          >
            Add Status
          </button>
        )
      }
    >
      {project ? (
        <ProjectScope project={project} />
      ) : (
        <SettingScope scope="workspace" detail="in every Work project" />
      )}
      <p className="help-text">
        {project &&
          "These are for this project alone, beside the shared ones: use them in a workflow of its own. "}
        Every status belongs to a category: to do, in progress or done. Moving
        an issue into a done status resolves it.
      </p>
      {project && list?.length === 0 && (
        <p className="muted">It uses shared statuses only.</p>
      )}
      <ErrorBox error={error} />
      {!!list?.length && (
        <ul className="work-list">
          {list.map((s) => (
            <li key={s.id}>
              <strong>{s.name}</strong>
              <Badge tone={s.category === "done" ? "good" : "neutral"}>
                {categoryLabels[s.category]}
              </Badge>
              {s.archived && <Badge>Archived</Badge>}
              {admin && (
                <button type="button" onClick={() => setEdit(s)}>
                  Edit
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {edit && (
        <Modal
          title={edit.id ? "Edit Status" : "Add Status"}
          onClose={() => setEdit(null)}
        >
          <div className="work-form">
            <Field label="Name" required>
              <input
                value={edit.name ?? ""}
                maxLength={60}
                onChange={(e) => setEdit({ ...edit, name: e.target.value })}
              />
            </Field>
            <Field label="Category">
              <select
                value={edit.category ?? "todo"}
                onChange={(e) =>
                  setEdit({
                    ...edit,
                    category: e.target.value as Status["category"],
                  })
                }
              >
                {Object.entries(categoryLabels).map(([id, l]) => (
                  <option key={id} value={id}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Position">
              <input
                type="number"
                min={0}
                value={edit.position ?? 0}
                onChange={(e) =>
                  setEdit({ ...edit, position: Number(e.target.value) })
                }
              />
            </Field>
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={!!edit.archived}
              onChange={(e) => setEdit({ ...edit, archived: e.target.checked })}
            />
            Archived
          </label>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={() => setEdit(null)}>
              Cancel
            </button>
            <Button className="primary" onClick={save}>
              Save Status
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

function LinkTypes({ admin }: { admin: boolean }) {
  const { list, error, setError, reload } = useList(workApi.linkTypes);
  const [edit, setEdit] = useState<Partial<LinkType> | null>(null);
  async function save() {
    if (!edit) return;
    setError("");
    try {
      await api(
        edit.id ? "/work/link-types/" + edit.id : "/work/link-types",
        edit.id ? "PUT" : "POST",
        {
          name: edit.name ?? "",
          outward: edit.outward ?? "",
          inward: edit.inward ?? "",
          archived: !!edit.archived,
        },
      );
      setEdit(null);
      await reload();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Link Types"
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <button type="button" onClick={() => setEdit({})}>
            Add Link Type
          </button>
        )
      }
    >
      <SettingScope scope="workspace" detail="in every Work project" />
      <ErrorBox error={error} />
      {list && (
        <ul className="work-list">
          {list.map((l) => (
            <li key={l.id}>
              <strong>{l.name}</strong>
              <span className="work-muted">
                {l.outward} / {l.inward}
              </span>
              {l.archived && <Badge>Archived</Badge>}
              {admin && (
                <button type="button" onClick={() => setEdit(l)}>
                  Edit
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {edit && (
        <Modal
          title={edit.id ? "Edit Link Type" : "Add Link Type"}
          onClose={() => setEdit(null)}
        >
          <div className="work-form">
            <Field label="Name" required>
              <input
                value={edit.name ?? ""}
                maxLength={60}
                onChange={(e) => setEdit({ ...edit, name: e.target.value })}
              />
            </Field>
            <Field label="Outward" hint="Such as blocks.">
              <input
                value={edit.outward ?? ""}
                maxLength={60}
                onChange={(e) => setEdit({ ...edit, outward: e.target.value })}
              />
            </Field>
            <Field label="Inward" hint="Such as is blocked by.">
              <input
                value={edit.inward ?? ""}
                maxLength={60}
                onChange={(e) => setEdit({ ...edit, inward: e.target.value })}
              />
            </Field>
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={!!edit.archived}
              onChange={(e) => setEdit({ ...edit, archived: e.target.checked })}
            />
            Archived
          </label>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={() => setEdit(null)}>
              Cancel
            </button>
            <Button className="primary" onClick={save}>
              Save Link Type
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

const optionTypes: FieldType[] = [
  "select",
  "multiselect",
  "cascading",
  "checkbox",
];

/** Formula writes what a calculated field works out. */
function Formula({
  value,
  fields,
  onChange,
}: {
  value: string;
  fields: WorkField[];
  onChange: (v: string) => void;
}) {
  const box = useRef<HTMLTextAreaElement>(null);
  const names = [
    ...formulaFields,
    ...fields
      .filter((f) =>
        ["number", "money", "duration", "date", "datetime"].includes(f.type),
      )
      .map((f) => f.name),
  ];
  return (
    <>
      <Field
        label="Formula"
        required
        hint="Numbers, + - * / and brackets, with fields in braces. Functions: if, min, max, first, abs, round, days, today, done, empty, and, or, not, and sum, average and count over the child issues."
      >
        <textarea
          ref={box}
          className="work-mono"
          rows={3}
          value={value}
          maxLength={1000}
          spellCheck={false}
          onChange={(e) => onChange(e.target.value)}
        />
      </Field>
      <Field label="Insert a Field">
        <select
          value=""
          onChange={(e) => {
            const at = box.current?.selectionStart ?? value.length;
            const to = box.current?.selectionEnd ?? at;
            onChange(
              value.slice(0, at) + `{${e.target.value}}` + value.slice(to),
            );
            box.current?.focus();
          }}
        >
          <option value="">Choose</option>
          {names.map((n, i) => (
            <option key={i} value={n}>
              {n}
            </option>
          ))}
        </select>
      </Field>
      <p className="work-note">
        For example: {"round({Story Points} * 1.5, 1)"}, or{" "}
        {"days({Start Date}, {Due Date})"}. Times are in hours.
      </p>
    </>
  );
}

/** Fields lists the shared custom fields or, with a project, its own. */
export function Fields({
  admin,
  project,
}: {
  admin: boolean;
  project?: Project;
}) {
  const owner = project?.id ?? "";
  const {
    list: all,
    error,
    setError,
    reload,
  } = useList(() => workApi.fields());
  const list = all && all.filter((f) => f.ownerProjectId === owner);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);
  const [edit, setEdit] = useState<Partial<WorkField> | null>(null);
  const [options, setOptions] = useState("");
  useEffect(() => {
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
    workApi
      .projects()
      .then(setProjects)
      .catch(() => {});
  }, []);
  function open(f: Partial<WorkField>) {
    setEdit(f);
    setOptions(
      (f.options ?? [])
        .map(
          (o) =>
            o.value +
            (o.children?.length
              ? ": " + o.children.map((c) => c.value).join(", ")
              : ""),
        )
        .join("\n"),
    );
  }
  function parsedOptions(): Option[] {
    const old = edit?.options ?? [];
    return options
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean)
      .map((l) => {
        const [value, rest] = l.split(/:(.*)/s);
        const prev = old.find((o) => o.value === value.trim());
        const children =
          edit?.type === "cascading" && rest
            ? rest
                .split(",")
                .map((c) => c.trim())
                .filter(Boolean)
                .map((c) => ({
                  id: prev?.children?.find((x) => x.value === c)?.id ?? "",
                  value: c,
                }))
            : undefined;
        return { id: prev?.id ?? "", value: value.trim(), children };
      });
  }
  async function save() {
    if (!edit) return;
    setError("");
    try {
      const body = {
        name: edit.name ?? "",
        description: edit.description ?? "",
        type: edit.type ?? "text",
        options: optionTypes.includes(edit.type ?? "text")
          ? parsedOptions()
          : [],
        projectIds: project ? [project.id] : (edit.projectIds ?? []),
        ownerProjectId: owner,
        typeIds: edit.typeIds ?? [],
        required: !!edit.required,
        validation: edit.validation ?? {},
        viewAccess: edit.viewAccess ?? "browse",
        editAccess: edit.editAccess ?? "edit",
        position: edit.position ?? 0,
        archived: !!edit.archived,
        version: edit.version ?? 0,
        formula: edit.type === "calculated" ? (edit.formula ?? "") : "",
        pluginType: edit.type === "plugin" ? (edit.pluginType ?? "") : "",
      };
      await api(
        edit.id ? "/work/fields/" + edit.id : "/work/fields",
        edit.id ? "PUT" : "POST",
        body,
      );
      setEdit(null);
      await reload();
    } catch (e) {
      setError(message(e));
    }
  }
  const pick = (key: "projectIds" | "typeIds", id: string, on: boolean) => {
    if (!edit) return;
    const cur = edit[key] ?? [];
    setEdit({
      ...edit,
      [key]: on ? [...cur, id] : cur.filter((x) => x !== id),
    });
  };
  return (
    <Panel
      title={project ? "This Project's Own Fields" : "Custom Fields"}
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <button
            type="button"
            onClick={() =>
              open({ type: "text", viewAccess: "browse", editAccess: "edit" })
            }
          >
            Add Field
          </button>
        )
      }
    >
      {project ? (
        <ProjectScope project={project} />
      ) : (
        <SettingScope
          scope="workspace"
          detail="in the projects each field names, or in all"
        />
      )}
      <p className="help-text">
        {project
          ? "These are for this project alone, beside the shared ones. A field applies to the issue types you choose, or to all of them."
          : "Fields add what your issues need to hold. A field applies to the projects and issue types you choose, or to all of them."}
      </p>
      <ErrorBox error={error} />
      {list && list.length === 0 && (
        <p className="muted">
          {project ? "It uses shared fields only." : "No custom fields yet."}
        </p>
      )}
      {list && list.length > 0 && (
        <TableWrap label="Custom fields">
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Type</th>
                <th scope="col">Applies To</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((f) => (
                <tr key={f.id}>
                  <td>
                    {f.name} {f.required && <Badge>Required</Badge>}
                    {f.archived && <Badge>Archived</Badge>}
                    {f.viewAccess === "administer" && (
                      <Badge tone="warn">Administrators Only</Badge>
                    )}
                  </td>
                  <td>{fieldTypeLabels[f.type] ?? f.type}</td>
                  <td>
                    {project
                      ? ""
                      : f.projectIds?.length
                        ? f.projectIds
                            .map(
                              (id) =>
                                projects.find((p) => p.id === id)?.key ??
                                "A project",
                            )
                            .join(", ")
                        : "All projects"}
                    <small className="work-sub">
                      {f.typeIds?.length
                        ? f.typeIds
                            .map((id) => types.find((t) => t.id === id)?.name)
                            .filter(Boolean)
                            .join(", ")
                        : "All issue types"}
                    </small>
                  </td>
                  <td className="work-cell-actions">
                    {admin && (
                      <button type="button" onClick={() => open(f)}>
                        Edit
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {edit && (
        <Modal
          title={edit.id ? "Edit Field" : "Add Field"}
          onClose={() => setEdit(null)}
          wide
        >
          <div className="work-form">
            <Field label="Name" required>
              <input
                value={edit.name ?? ""}
                maxLength={80}
                onChange={(e) => setEdit({ ...edit, name: e.target.value })}
              />
            </Field>
            <Field label="Type" hint="The type never changes once saved.">
              <select
                value={edit.type ?? "text"}
                disabled={!!edit.id}
                onChange={(e) =>
                  setEdit({ ...edit, type: e.target.value as FieldType })
                }
              >
                {Object.entries(fieldTypeLabels).map(([id, l]) => (
                  <option key={id} value={id}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            {edit.type === "plugin" && (
              <Field
                label="Plugin Field Type"
                hint="The plugin and its field type, such as example-plugin/serial. Values are checked by the plugin where an administrator granted it field types and the project shows plugin extensions."
              >
                <input
                  value={edit.pluginType ?? ""}
                  maxLength={140}
                  spellCheck={false}
                  disabled={!!edit.id}
                  onChange={(e) =>
                    setEdit({ ...edit, pluginType: e.target.value.trim() })
                  }
                />
              </Field>
            )}
            <Field label="Who May See It">
              <select
                value={edit.viewAccess ?? "browse"}
                onChange={(e) =>
                  setEdit({
                    ...edit,
                    viewAccess: e.target.value as WorkField["viewAccess"],
                  })
                }
              >
                <option value="browse">Everyone Who May Browse</option>
                <option value="administer">Project Administrators</option>
              </select>
            </Field>
            {edit.type !== "calculated" && (
              <Field label="Who May Change It">
                <select
                  value={edit.editAccess ?? "edit"}
                  onChange={(e) =>
                    setEdit({
                      ...edit,
                      editAccess: e.target.value as WorkField["editAccess"],
                    })
                  }
                >
                  <option value="edit">Everyone Who May Edit</option>
                  <option value="administer">Project Administrators</option>
                </select>
              </Field>
            )}
          </div>
          <Field label="Description">
            <input
              value={edit.description ?? ""}
              maxLength={500}
              onChange={(e) =>
                setEdit({ ...edit, description: e.target.value })
              }
            />
          </Field>
          {edit.type === "calculated" && (
            <Formula
              value={edit.formula ?? ""}
              fields={(all ?? []).filter(
                (f) =>
                  !f.archived &&
                  (!f.ownerProjectId || f.ownerProjectId === owner),
              )}
              onChange={(formula) => setEdit({ ...edit, formula })}
            />
          )}
          {optionTypes.includes(edit.type ?? "text") && (
            <Field
              label="Options"
              hint={
                edit.type === "cascading"
                  ? "One per line; add second-level options after a colon, such as Europe: France, Spain."
                  : "One per line."
              }
            >
              <textarea
                value={options}
                onChange={(e) => setOptions(e.target.value)}
              />
            </Field>
          )}
          {edit.type !== "calculated" && (
            <label className="check">
              <input
                type="checkbox"
                checked={!!edit.required}
                onChange={(e) =>
                  setEdit({ ...edit, required: e.target.checked })
                }
              />
              Required When an Issue Is Created
            </label>
          )}
          {!project && (
            <fieldset>
              <legend>Projects</legend>
              <p className="help-text">
                None chosen applies it to every project.
              </p>
              <div className="work-check-grid">
                {projects.map((p) => (
                  <label key={p.id} className="check">
                    <input
                      type="checkbox"
                      checked={(edit.projectIds ?? []).includes(p.id)}
                      onChange={(e) =>
                        pick("projectIds", p.id, e.target.checked)
                      }
                    />
                    {p.key}
                  </label>
                ))}
              </div>
            </fieldset>
          )}
          <fieldset>
            <legend>Issue Types</legend>
            <p className="help-text">None chosen applies it to every type.</p>
            <div className="work-check-grid">
              {types.map((t) => (
                <label key={t.id} className="check">
                  <input
                    type="checkbox"
                    checked={(edit.typeIds ?? []).includes(t.id)}
                    onChange={(e) => pick("typeIds", t.id, e.target.checked)}
                  />
                  {t.name}
                </label>
              ))}
            </div>
          </fieldset>
          {edit.id && (
            <label className="check">
              <input
                type="checkbox"
                checked={!!edit.archived}
                onChange={(e) =>
                  setEdit({ ...edit, archived: e.target.checked })
                }
              />
              Archived (Kept on Issues, Hidden From Forms)
            </label>
          )}
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={() => setEdit(null)}>
              Cancel
            </button>
            <Button className="primary" onClick={save}>
              Save Field
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

const systemNames: Record<string, string> = {
  summary: "Summary",
  type: "Type",
  status: "Status",
  priority: "Priority",
  assignee: "Assignee",
  reporter: "Reporter",
  description: "Description",
  labels: "Labels",
  components: "Components",
  fixVersions: "Fix Versions",
  affectedVersions: "Affected Versions",
  startDate: "Start Date",
  dueDate: "Due Date",
  storyPoints: "Story Points",
  sprint: "Sprint",
  originalEstimate: "Estimate",
  remainingEstimate: "Remaining",
  parent: "Parent",
  resolution: "Resolution",
};

function Screens({ admin }: { admin: boolean }) {
  const [projects, setProjects] = useState<Project[]>([]);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [fields, setFields] = useState<WorkField[]>([]);
  const [scope, setScope] = useState({ kind: "create", project: "", type: "" });
  const [screen, setScreen] = useState<Screen | null>(null);
  const [list, setList] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");
  useEffect(() => {
    workApi
      .projects()
      .then(setProjects)
      .catch(() => {});
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
    workApi
      .fields()
      .then(setFields)
      .catch(() => {});
  }, []);
  const load = () => {
    const q = new URLSearchParams({ kind: scope.kind });
    if (scope.project) q.set("project", scope.project);
    if (scope.type) q.set("type", scope.type);
    return api<Screen>("/work/screens?" + q.toString())
      .then((s) => {
        setScreen(s);
        setList(s.fields);
      })
      .catch((e) => setError(message(e)));
  };
  useEffect(() => {
    void load();
  }, [scope]);
  const name = (f: string) =>
    f.startsWith("cf:")
      ? (fields.find((x) => "cf:" + x.id === f)?.name ?? "A field")
      : (systemNames[f] ?? f);
  const all = [
    ...Object.keys(systemNames),
    ...fields
      .filter(
        (f) =>
          !f.archived &&
          (!f.ownerProjectId || f.ownerProjectId === scope.project),
      )
      .map((f) => "cf:" + f.id),
  ].filter((f) => !list.includes(f));
  const move = (i: number, d: number) => {
    const next = [...list];
    const [x] = next.splice(i, 1);
    next.splice(i + d, 0, x);
    setList(next);
    setSaved(`${name(x)} is now field ${i + d + 1} of ${next.length}.`);
  };
  async function save(fields: string[]) {
    setError("");
    setSaved("");
    try {
      const s = await api<Screen>("/work/screens", "PUT", {
        kind: scope.kind,
        projectId: scope.project,
        typeId: scope.type,
        fields,
      });
      setScreen(s);
      setList(s.fields);
      setSaved(
        fields.length
          ? "Screen saved."
          : "This scope uses the screen above it again.",
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Screens">
      <p className="help-text">
        A screen lists the fields a form shows, in order. The most specific
        screen applies: a project and type's, then a project's, then a type's,
        then the one for all projects.
      </p>
      <SettingScope
        scope="workspace"
        detail={
          scope.project
            ? "in " +
              (projects.find((p) => p.id === scope.project)?.name ??
                "one project")
            : "in every Work project"
        }
        changed={!!screen && differs({ list }, { list: screen.fields })}
      />
      <div className="work-filters">
        <Field label="Form">
          <select
            value={scope.kind}
            onChange={(e) => setScope({ ...scope, kind: e.target.value })}
          >
            <option value="create">Create</option>
            <option value="edit">Edit</option>
            <option value="view">View</option>
            <option value="transition">Status Change</option>
          </select>
        </Field>
        <Field label="Project">
          <select
            value={scope.project}
            onChange={(e) => setScope({ ...scope, project: e.target.value })}
          >
            <option value="">All Projects</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.key}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Issue Type">
          <select
            value={scope.type}
            onChange={(e) => setScope({ ...scope, type: e.target.value })}
          >
            <option value="">All Types</option>
            {types.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
        </Field>
      </div>
      {screen && !screen.explicit && (
        <p className="help-text">
          No screen is set for this scope: it uses the one shown, from the scope
          above it or built in.
        </p>
      )}
      <ol className="work-screen-fields">
        {list.map((f, i) => (
          <li key={f}>
            <span>{name(f)}</span>
            {admin && (
              <span className="work-actions">
                <button
                  type="button"
                  disabled={i === 0}
                  aria-label={`Move ${name(f)} up`}
                  onClick={() => move(i, -1)}
                >
                  Up
                </button>
                <button
                  type="button"
                  disabled={i === list.length - 1}
                  aria-label={`Move ${name(f)} down`}
                  onClick={() => move(i, 1)}
                >
                  Down
                </button>
                <button
                  type="button"
                  disabled={f === "summary" && scope.kind === "create"}
                  aria-label={`Remove ${name(f)}`}
                  onClick={() => setList(list.filter((x) => x !== f))}
                >
                  Remove
                </button>
              </span>
            )}
          </li>
        ))}
      </ol>
      {admin && all.length > 0 && (
        <Field label="Add a Field">
          <select
            value=""
            onChange={(e) =>
              e.target.value && setList([...list, e.target.value])
            }
          >
            <option value="">Choose</option>
            {all.map((f) => (
              <option key={f} value={f}>
                {name(f)}
              </option>
            ))}
          </select>
        </Field>
      )}
      <ErrorBox error={error} />
      <p className="work-note" role="status">
        {saved}
      </p>
      {admin && (
        <div className="form-actions">
          {screen?.explicit && (
            <Button onClick={() => save([])}>Use the Screen Above</Button>
          )}
          <Button className="primary" onClick={() => save(list)}>
            Save Screen
          </Button>
        </div>
      )}
    </Panel>
  );
}
