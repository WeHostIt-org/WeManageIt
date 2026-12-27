// Issue templates (docs/WORK.md): what a project's new issues start with.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import ActionGroup from "../../components/ActionGroup";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { ProjectScope } from "./ProjectScope";
import {
  can,
  priorities,
  priorityLabels,
  workApi,
  type IssueTemplate,
  type IssueType,
  type Project,
  type Field as WorkField,
} from "./model";
import { RichText } from "./RichText";
import { CustomInput } from "./ui";

export const templatesPath = (project: string) =>
  `/work/projects/${encodeURIComponent(project)}/templates`;

/** IssueTemplates is the Issue Templates section of Project Settings. */
export function IssueTemplates({
  project,
  types,
}: {
  project: Project;
  types: IssueType[];
}) {
  const [list, setList] = useState<IssueTemplate[] | null>(null);
  const [editing, setEditing] = useState<IssueTemplate | "new" | null>(null);
  const [error, setError] = useState("");
  const admin = can(project, "administer");
  const load = () =>
    api<IssueTemplate[]>(templatesPath(project.key))
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [project.key]);
  async function archive(t: IssueTemplate) {
    setError("");
    try {
      await api("/work/templates/" + t.id, "PUT", {
        ...t,
        archived: !t.archived,
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const mine = types.filter(
    (t) => !t.archived && project.issueTypeIds.includes(t.id),
  );
  return (
    <Panel
      title="Issue Templates"
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <Button onClick={() => setEditing("new")}>Add Issue Template</Button>
        )
      }
    >
      <ProjectScope project={project} />
      {!list && !error && (
        <LoadingPlaceholder label="Loading issue templates" />
      )}
      {list?.length === 0 && (
        <p className="muted">
          No templates. New issues of this project start empty.
        </p>
      )}
      {list && list.length > 0 && (
        <ul className="work-list">
          {list.map((t) => (
            <li key={t.id}>
              <span className="work-summary">
                <strong>{t.name}</strong>
                <small className="work-sub">
                  {types.find((x) => x.id === t.typeId)?.name ?? "Every type"}
                </small>
              </span>
              {t.archived && <Badge>Archived</Badge>}
              {admin && (
                <ActionGroup
                  target={t.name}
                  main={[{ label: "Edit", onSelect: () => setEditing(t) }]}
                  more={[
                    {
                      label: t.archived ? "Restore" : "Archive",
                      onSelect: () => archive(t),
                    },
                  ]}
                />
              )}
            </li>
          ))}
        </ul>
      )}
      <ErrorBox error={error} />
      {editing && (
        <TemplateForm
          project={project}
          types={mine}
          template={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

function TemplateForm({
  project,
  types,
  template,
  onClose,
  onSaved,
}: {
  project: Project;
  types: IssueType[];
  template: IssueTemplate | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(template?.name ?? "");
  const [typeId, setType] = useState(template?.typeId ?? "");
  const [form, setForm] = useState({
    summary: template?.content.summary ?? "",
    description: template?.content.description ?? "",
    priority: template?.content.priority ?? "",
    labels: template?.content.labels.join(" ") ?? "",
  });
  const [values, setValues] = useState<Record<string, unknown>>(
    template?.content.fields ?? {},
  );
  const [fields, setFields] = useState<WorkField[]>([]);
  const [error, setError] = useState("");
  useEffect(() => {
    workApi
      .fields()
      .then(setFields)
      .catch(() => {});
  }, []);
  const custom = fields.filter(
    (f) =>
      !f.archived &&
      f.type !== "calculated" &&
      (!f.projectIds?.length || f.projectIds.includes(project.id)) &&
      (!typeId || !f.typeIds?.length || f.typeIds.includes(typeId)),
  );
  async function save() {
    setError("");
    const body = {
      name,
      typeId,
      content: {
        summary: form.summary,
        description: form.description,
        priority: form.priority,
        labels: form.labels.split(/[\s,]+/).filter(Boolean),
        fields: Object.fromEntries(
          Object.entries(values).filter(
            ([, v]) => v !== null && v !== undefined && v !== "",
          ),
        ),
      },
      archived: template?.archived ?? false,
      version: template?.version ?? 0,
    };
    try {
      if (template) await api("/work/templates/" + template.id, "PUT", body);
      else await api(templatesPath(project.key), "POST", body);
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal
      title={template ? `Edit ${template.name}` : "Add Issue Template"}
      onClose={onClose}
      wide
    >
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={name}
            maxLength={80}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Type">
          <select value={typeId} onChange={(e) => setType(e.target.value)}>
            <option value="">Every Type</option>
            {types.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Priority">
          <select
            value={form.priority}
            onChange={(e) => setForm({ ...form, priority: e.target.value })}
          >
            <option value="">Not Set</option>
            {priorities.map((p) => (
              <option key={p} value={p}>
                {priorityLabels[p]}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Summary">
          <input
            value={form.summary}
            maxLength={255}
            onChange={(e) => setForm({ ...form, summary: e.target.value })}
          />
        </Field>
        <Field label="Labels" hint="Separate labels with spaces.">
          <input
            value={form.labels}
            maxLength={600}
            spellCheck={false}
            onChange={(e) => setForm({ ...form, labels: e.target.value })}
          />
        </Field>
        {custom.map((f) => (
          <Field key={f.id} label={f.name}>
            <CustomInput
              field={{ ...f, required: false }}
              value={values[f.id] ?? null}
              people={[]}
              onChange={(v) => setValues({ ...values, [f.id]: v })}
            />
          </Field>
        ))}
      </div>
      <RichText
        label="Description"
        value={form.description}
        onChange={(description) => setForm((f) => ({ ...f, description }))}
      />
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" disabled={!name.trim()} onClick={save}>
          Save Issue Template
        </Button>
      </div>
    </Modal>
  );
}
