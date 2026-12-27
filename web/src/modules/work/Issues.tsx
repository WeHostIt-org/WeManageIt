import { useEffect, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { mayHoldText } from "../../lib/secret-check";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import {
  issueHash,
  can,
  categoryLabels,
  openIssue,
  parseDuration,
  priorities,
  priorityLabels,
  usualPriority,
  type Field as WorkField,
  type Issue,
  type IssuePage,
  type IssueTemplate,
  type IssueType,
  type Project,
  type Screen,
} from "./model";
import { IssueBrowser, ListOptions, listColumns, type Sort } from "./IssueGrid";
import { usePreferences } from "./store";
import { CustomInput, TabHead, useCatalog, usePeople } from "./ui";
import { allIssuesHash, workHash } from "../../lib/workroute";
import { ThreadDraft } from "./AIHelpers";
import {
  FilePicker,
  LabelPicker,
  ParentPicker,
  PickMany,
  SprintPicker,
  useParts,
} from "./FieldPickers";
import { joinable, parentTypes } from "./issueFields";
import { SecurityField } from "./Security";
import { templatesPath } from "./Templates";
import { RichText } from "./RichText";
import { besideNow } from "./panel";
import "./work.css";

const pageSize = 50;

// A project's list opens on what is not done; every project's on it all.
function hashFilters(key: string) {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  const category = q.get("category") ?? (key ? "open" : "");
  return {
    project: key || (q.get("project") ?? ""),
    q: q.get("q") ?? "",
    assignee: q.get("assignee") ?? "",
    category: category === "any" ? "" : category,
    type: q.get("type") ?? "",
    trash: q.get("trash") === "true",
    archived: q.get("archived") === "true",
  };
}

/** Issues is a project's List tab. */
export default function Issues({ project }: { project: Project }) {
  return <IssueList key={project.key} project={project.key} />;
}

/** IssueList lists and searches issues: one project's, or without a project
 * those of every project the person may browse (the All Issues filter). Its
 * filters are in the address, so a list can be linked and pinned. */
export function IssueList({ project: key = "" }: { project?: string }) {
  const catalog = useCatalog();
  const people = usePeople(key);
  const [filters, setFilters] = useState(() => hashFilters(key));
  useEffect(() => {
    const { project, q, assignee, type, trash, archived } = filters;
    const base = key ? "open" : "";
    const query = {
      q,
      assignee,
      type,
      category: filters.category === base ? "" : filters.category || "any",
      trash: trash ? "true" : "",
      archived: archived ? "true" : "",
    };
    history.replaceState(
      null,
      "",
      key
        ? workHash(key, "list", { ...query, ...besideNow() })
        : allIssuesHash({ project, ...query }),
    );
  }, [filters, key]);
  const [page, setPage] = useState<IssuePage | null>(null);
  const [offset, setOffset] = useState(0);
  const [sort, setSort] = useState<Sort>({ field: "updated", desc: true });
  const [again, setAgain] = useState(0);
  const columns = listColumns(usePreferences());
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  useEffect(() => {
    const p = new URLSearchParams({
      limit: String(pageSize),
      offset: String(offset),
      sort: sort.field,
      dir: sort.desc ? "desc" : "asc",
      columns,
    });
    if (filters.project) p.set("project", filters.project);
    if (filters.q) p.set("q", filters.q);
    if (filters.assignee) p.set("assignee", filters.assignee);
    if (filters.category && !filters.trash && !filters.archived)
      p.set("category", filters.category);
    if (filters.archived) p.set("archived", "true");
    if (filters.type) p.set("type", filters.type);
    if (filters.trash) p.set("trash", "true");
    const t = setTimeout(
      () =>
        api<IssuePage>("/work/issues?" + p.toString())
          .then((r) => {
            setPage(r);
            setError("");
          })
          .catch((e) => setError(message(e))),
      filters.q ? 250 : 0,
    );
    return () => clearTimeout(t);
  }, [filters, offset, sort, columns, again]);
  const set = (change: Partial<typeof filters>) => {
    setOffset(0);
    setFilters({ ...filters, ...change });
  };
  const creatable = (catalog.projects ?? []).filter(
    (p) => can(p, "create") && !p.archivedAt && (!key || p.key === key),
  );
  const filtered =
    filters.q ||
    filters.assignee ||
    filters.type ||
    filters.trash ||
    filters.archived ||
    (!key && filters.project) ||
    filters.category !== (key ? "open" : "");
  return (
    <div className="work-page">
      {key ? <h2 className="sr-only">List</h2> : <TabHead title="All Issues" />}
      <ErrorBox error={error || catalog.error} />
      <div className="work-bar">
        <input
          type="search"
          aria-label="Search"
          value={filters.q}
          maxLength={200}
          placeholder={key ? "Search Issues" : "A key such as OPS-12, or words"}
          onChange={(e) => set({ q: e.target.value })}
        />
        {!key && (
          <select
            aria-label="Project"
            value={filters.project}
            onChange={(e) => set({ project: e.target.value })}
          >
            <option value="">All Projects</option>
            {(catalog.projects ?? []).map((p) => (
              <option key={p.id} value={p.key}>
                {p.key} · {p.name}
              </option>
            ))}
          </select>
        )}
        <select
          aria-label="Assignee"
          value={filters.assignee}
          onChange={(e) => set({ assignee: e.target.value })}
        >
          <option value="">Anyone</option>
          <option value="me">Me</option>
          <option value="none">Unassigned</option>
          {people.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
          {filters.assignee.length > 4 &&
            !people.some((p) => p.id === filters.assignee) && (
              <option value={filters.assignee}>Chosen Person</option>
            )}
        </select>
        <select
          aria-label="Status"
          value={
            filters.trash
              ? "trash"
              : filters.archived
                ? "archived"
                : filters.category
          }
          onChange={(e) => {
            const v = e.target.value;
            set({
              trash: v === "trash",
              archived: v === "archived",
              ...(v === "trash" || v === "archived" ? {} : { category: v }),
            });
          }}
        >
          <option value="open">Not Done</option>
          <option value="">Any Status</option>
          {Object.entries(categoryLabels).map(([id, l]) => (
            <option key={id} value={id}>
              {l}
            </option>
          ))}
          <option value="archived">Archived</option>
          <option value="trash">In the Trash</option>
        </select>
        <select
          aria-label="Type"
          value={filters.type}
          onChange={(e) => set({ type: e.target.value })}
        >
          <option value="">Any Type</option>
          {catalog.types.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name}
            </option>
          ))}
        </select>
        {page && (
          <span className="work-muted">
            {page.total} {page.total === 1 ? "issue" : "issues"}
          </span>
        )}
        <div className="work-bar-end">
          <ListOptions fields={catalog.fields} beside={!!key} />
          {!key && creatable.length > 0 && (
            <Button className="primary" onClick={() => setCreating(true)}>
              Create Issue
            </Button>
          )}
        </div>
      </div>
      {!page ? (
        !error && <LoadingPlaceholder label="Loading issues" />
      ) : (
        <section
          className="work-page"
          aria-label={
            filters.trash
              ? "Issues in the Trash"
              : filters.archived
                ? "Archived Issues"
                : "Issues"
          }
        >
          <IssueBrowser
            page={page}
            label="Issues"
            fields={catalog.fields}
            projects={catalog.projects ?? []}
            beside={!!key}
            sort={sort}
            onSort={(s) => {
              setOffset(0);
              setSort(s);
            }}
            onChanged={() => setAgain((n) => n + 1)}
            empty={
              <Empty
                title={filtered ? "No Issues Match" : "No Issues Yet"}
                action={
                  filtered ? (
                    <button
                      type="button"
                      onClick={() =>
                        set({
                          q: "",
                          assignee: "",
                          type: "",
                          trash: false,
                          archived: false,
                          category: key ? "open" : "",
                          project: key,
                        })
                      }
                    >
                      Clear Filters
                    </button>
                  ) : (
                    creatable.length > 0 && (
                      <Button
                        className="primary"
                        onClick={() => setCreating(true)}
                      >
                        Create Issue
                      </Button>
                    )
                  )
                }
              >
                {filtered
                  ? "No issue you may browse matches these filters."
                  : (catalog.projects ?? []).length === 0
                    ? "Create a project first, or ask a project lead to share theirs."
                    : "Issues created in your projects show here."}
              </Empty>
            }
          />
          {page.total > pageSize && (
            <div className="work-actions">
              <button
                type="button"
                disabled={offset === 0}
                onClick={() => setOffset(Math.max(0, offset - pageSize))}
              >
                Previous
              </button>
              <span className="work-muted">
                {offset + 1} to {Math.min(offset + pageSize, page.total)} of{" "}
                {page.total}
              </span>
              <button
                type="button"
                disabled={offset + pageSize >= page.total}
                onClick={() => setOffset(offset + pageSize)}
              >
                Next
              </button>
            </div>
          )}
        </section>
      )}
      {creating && (
        <CreateIssue
          projects={creatable}
          types={catalog.types}
          fields={catalog.fields}
          project={filters.project}
          onClose={() => setCreating(false)}
          onCreated={(i) => {
            setCreating(false);
            openIssue(i.key);
          }}
        />
      )}
    </div>
  );
}

/** CreateIssue asks for what the project's create screen lists. */
export function CreateIssue({
  projects,
  types,
  fields,
  project,
  parent,
  onClose,
  onCreated,
}: {
  projects: Project[];
  types: IssueType[];
  fields: WorkField[];
  project?: string;
  parent?: { key: string; level: number };
  onClose: () => void;
  onCreated: (i: Issue) => void;
}) {
  const first =
    projects.find((p) => p.key === project)?.key ?? projects[0]?.key ?? "";
  const [form, setForm] = useState({
    projectId: first,
    typeId: "",
    summary: "",
    description: "",
    priority: usualPriority(),
    assigneeId: "",
    labels: [] as string[],
    componentIds: [] as string[],
    fixVersionIds: [] as string[],
    affectedVersionIds: [] as string[],
    startDate: "",
    dueDate: "",
    points: "",
    sprintId: "",
    estimate: "",
    parentId: parent?.key ?? "",
    securityId: "",
  });
  const [values, setValues] = useState<Record<string, unknown>>({});
  const [screen, setScreen] = useState<Screen | null>(null);
  const [error, setError] = useState("");
  const [files, setFiles] = useState<File[]>([]);
  // another keeps the form open after an issue; last is the one just made.
  const [another, setAnother] = useState(false);
  const [last, setLast] = useState<Issue | null>(null);
  // partly is a created issue some of whose files were refused.
  const [partly, setPartly] = useState<{
    issue: Issue;
    failed: string[];
  } | null>(null);
  const summary = useRef<HTMLInputElement>(null);
  const p = projects.find((x) => x.key === form.projectId);
  const parts = useParts(form.projectId);
  const sprints = can(p, "edit")
    ? joinable(parts.sprints, can(p, "sprints"))
    : [];
  const people = usePeople(form.projectId);
  const allowed = types.filter(
    (t) =>
      !t.archived &&
      p?.issueTypeIds.includes(t.id) &&
      (parent
        ? t.level === parent.level - 1 || (parent.level === 0 && t.level === -1)
        : t.level >= 0),
  );
  // A bug tracking project starts on a bug, others on a task.
  const usual = p?.template === "bugs" ? "Bug" : "Task";
  const typeId = allowed.some((t) => t.id === form.typeId)
    ? form.typeId
    : ((allowed.find((t) => t.name === usual) ?? allowed[0])?.id ?? "");
  const level = allowed.find((t) => t.id === typeId)?.level ?? 0;
  const parents = parentTypes(types, level, p?.issueTypeIds ?? []);
  useEffect(() => {
    if (!p || !typeId) return;
    api<Screen>(
      `/work/screens?kind=create&project=${encodeURIComponent(p.id)}&type=${encodeURIComponent(typeId)}`,
    )
      .then(setScreen)
      .catch(() => setScreen(null));
  }, [p?.id, typeId]);
  const [templates, setTemplates] = useState<IssueTemplate[]>([]);
  const [template, setTemplate] = useState("");
  useEffect(() => {
    setTemplate("");
    if (!p) return;
    api<IssueTemplate[]>(templatesPath(p.id))
      .then((l) => setTemplates(l.filter((t) => !t.archived)))
      .catch(() => setTemplates([]));
  }, [p?.id]);
  const offered = templates.filter((t) => !t.typeId || t.typeId === typeId);
  /** fill puts a template's parts in the form; parts it leaves empty stay. */
  function fill(id: string) {
    setTemplate(id);
    const c = templates.find((t) => t.id === id)?.content;
    if (!c) return;
    setForm((f) => ({
      ...f,
      summary: c.summary || f.summary,
      description: c.description || f.description,
      priority: c.priority || f.priority,
      labels: c.labels.length ? c.labels : f.labels,
    }));
    setValues((v) => ({ ...v, ...c.fields }));
  }
  const shown = (f: string) => !screen || screen.fields.includes(f);
  const custom = fields.filter(
    (f) =>
      !f.archived &&
      (screen
        ? screen.fields.includes("cf:" + f.id)
        : (!f.projectIds?.length || f.projectIds.includes(p?.id ?? "")) &&
          (!f.typeIds?.length || f.typeIds.includes(typeId))),
  );
  async function create() {
    setError("");
    const estimate = form.estimate ? parseDuration(form.estimate) : null;
    if (estimate !== null && Number.isNaN(estimate)) {
      setError("Write the estimate as 1d 2h 30m, 90m or 1.5h.");
      return;
    }
    const points = form.points.trim() ? Number(form.points) : null;
    if (points !== null && !(points >= 0 && points <= 10000)) {
      setError("Story points are a number from 0 to 10,000.");
      return;
    }
    if (!(await mayHoldText(form.summary + "\n" + form.description))) return;
    let made: Issue;
    try {
      made = await api<Issue>("/work/issues", "POST", {
        projectId: form.projectId,
        typeId,
        summary: form.summary,
        description: form.description,
        priority: form.priority,
        assigneeId: form.assigneeId,
        labels: form.labels,
        componentIds: form.componentIds,
        fixVersionIds: form.fixVersionIds,
        affectedVersionIds: form.affectedVersionIds,
        startDate: form.startDate || null,
        dueDate: form.dueDate || null,
        storyPoints: points,
        sprintId: level === 0 ? form.sprintId : "",
        originalEstimate: estimate,
        parentId: form.parentId,
        securityId: form.securityId,
        fields: Object.fromEntries(
          Object.entries(values).filter(([, v]) => v !== null),
        ),
      });
    } catch (e) {
      setError(message(e));
      return;
    }
    // The issue exists now, so a file that fails must not make another.
    const failed: string[] = [];
    for (const f of files)
      try {
        await api(
          `/work/issues/${encodeURIComponent(made.key)}/attachments?name=${encodeURIComponent(f.name || "file")}`,
          "POST",
          f,
        );
      } catch (e) {
        failed.push(`${f.name}: ${message(e)}`);
      }
    if (failed.length) setPartly({ issue: made, failed });
    else if (another) {
      // The next one is alike but for its words and files.
      setLast(made);
      setForm((f) => ({ ...f, summary: "", description: "" }));
      setFiles([]);
      setTemplate("");
      summary.current?.focus();
    } else onCreated(made);
  }
  if (partly)
    return (
      <Modal
        title={`${partly.issue.key} Created`}
        onClose={() => onCreated(partly.issue)}
      >
        <p>
          The issue was created, but these files could not be attached. You can
          add them again on the issue.
        </p>
        <ul>
          {partly.failed.map((f) => (
            <li key={f}>{f}</li>
          ))}
        </ul>
        <div className="form-actions">
          <Button className="primary" onClick={() => onCreated(partly.issue)}>
            Open Issue
          </Button>
        </div>
      </Modal>
    );
  return (
    <Modal
      title={parent ? "Add Child Issue" : "Create Issue"}
      onClose={onClose}
      wide
    >
      {!parent && (
        <ThreadDraft
          project={form.projectId}
          onDraft={(summary, description) =>
            setForm((f) => ({ ...f, summary, description }))
          }
        />
      )}
      <div className="work-form">
        <Field label="Project" required>
          <select
            value={form.projectId}
            disabled={!!parent}
            onChange={(e) =>
              // What belongs to a project does not go along to another.
              setForm({
                ...form,
                projectId: e.target.value,
                componentIds: [],
                fixVersionIds: [],
                affectedVersionIds: [],
                sprintId: "",
                parentId: "",
                assigneeId: "",
                securityId: "",
              })
            }
          >
            {projects.map((x) => (
              <option key={x.id} value={x.key}>
                {x.key} · {x.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Type" required>
          <select
            value={typeId}
            onChange={(e) =>
              setForm({
                ...form,
                typeId: e.target.value,
                parentId:
                  parent ||
                  allowed.find((t) => t.id === e.target.value)?.level === level
                    ? form.parentId
                    : "",
              })
            }
          >
            {allowed.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
        </Field>
        {offered.length > 0 && (
          <Field label="Template">
            <select value={template} onChange={(e) => fill(e.target.value)}>
              <option value="">None</option>
              {offered.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {shown("priority") && (
          <Field label="Priority">
            <select
              value={form.priority}
              onChange={(e) => setForm({ ...form, priority: e.target.value })}
            >
              {priorities.map((x) => (
                <option key={x} value={x}>
                  {priorityLabels[x]}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Summary" required>
          <input
            ref={summary}
            className="work-wide"
            value={form.summary}
            maxLength={255}
            onChange={(e) => setForm({ ...form, summary: e.target.value })}
          />
        </Field>
        {shown("assignee") && can(p, "assign") && (
          <Field label="Assignee">
            <select
              value={form.assigneeId}
              onChange={(e) => setForm({ ...form, assigneeId: e.target.value })}
            >
              <option value="">Unassigned</option>
              {people.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {shown("labels") && (
          <Field label="Labels" hint="Separate labels with spaces.">
            <LabelPicker
              value={form.labels}
              onChange={(labels) => setForm((f) => ({ ...f, labels }))}
            />
          </Field>
        )}
        {shown("components") && parts.components.some((c) => !c.archived) && (
          <Field label="Components">
            <PickMany
              options={parts.components}
              value={form.componentIds}
              onChange={(componentIds) => setForm({ ...form, componentIds })}
            />
          </Field>
        )}
        {shown("fixVersions") && parts.versions.some((v) => !v.archived) && (
          <Field label="Fix Versions">
            <PickMany
              options={parts.versions}
              value={form.fixVersionIds}
              onChange={(fixVersionIds) => setForm({ ...form, fixVersionIds })}
            />
          </Field>
        )}
        {shown("affectedVersions") &&
          parts.versions.some((v) => !v.archived) && (
            <Field label="Affected Versions">
              <PickMany
                options={parts.versions}
                value={form.affectedVersionIds}
                onChange={(affectedVersionIds) =>
                  setForm({ ...form, affectedVersionIds })
                }
              />
            </Field>
          )}
        {shown("startDate") && (
          <Field label="Start Date">
            <input
              type="date"
              value={form.startDate}
              max={form.dueDate || undefined}
              onChange={(e) => setForm({ ...form, startDate: e.target.value })}
            />
          </Field>
        )}
        {shown("dueDate") && (
          <Field label="Due Date">
            <input
              type="date"
              value={form.dueDate}
              min={form.startDate || undefined}
              onChange={(e) => setForm({ ...form, dueDate: e.target.value })}
            />
          </Field>
        )}
        {shown("originalEstimate") && (
          <Field label="Estimate" hint="Such as 2h 30m or 1d.">
            <input
              value={form.estimate}
              maxLength={20}
              onChange={(e) => setForm({ ...form, estimate: e.target.value })}
            />
          </Field>
        )}
        {shown("storyPoints") && level >= 0 && (
          <Field label="Story Points">
            <input
              inputMode="decimal"
              value={form.points}
              maxLength={8}
              onChange={(e) => setForm({ ...form, points: e.target.value })}
            />
          </Field>
        )}
        {shown("sprint") && level === 0 && sprints.length > 0 && (
          <Field label="Sprint">
            <SprintPicker
              sprints={sprints}
              value={form.sprintId}
              onChange={(sprintId) => setForm({ ...form, sprintId })}
            />
          </Field>
        )}
        {shown("parent") && !parent && parents.length > 0 && (
          <Field
            label="Parent"
            hint={
              "One of type " + parents.map((t) => t.name).join(" or ") + "."
            }
          >
            <ParentPicker
              project={form.projectId}
              types={parents}
              value={form.parentId}
              onChange={(parentId) => setForm((f) => ({ ...f, parentId }))}
            />
          </Field>
        )}
        {can(p, "edit") && (
          <SecurityField
            creating
            project={form.projectId}
            value={form.securityId}
            onChange={(securityId) => setForm({ ...form, securityId })}
          />
        )}
        {custom.map((f) => (
          <Field
            key={f.id}
            label={f.name}
            required={f.required && f.default === undefined}
            hint={f.description || undefined}
          >
            <CustomInput
              field={f}
              value={values[f.id] ?? null}
              people={people}
              onChange={(v) => setValues({ ...values, [f.id]: v })}
            />
          </Field>
        ))}
      </div>
      {shown("description") && (
        <RichText
          label="Description"
          hint="Mention someone with @username."
          value={form.description}
          onChange={(description) => setForm((f) => ({ ...f, description }))}
        />
      )}
      {can(p, "edit") && <FilePicker files={files} onChange={setFiles} />}
      <ErrorBox error={error} />
      <p role="status" className={last ? undefined : "sr-only"}>
        {last && (
          <>
            Created <a href={issueHash(last.key)}>{last.key}</a> {last.summary}
          </>
        )}
      </p>
      <div className="form-actions">
        <label className="check">
          <input
            type="checkbox"
            checked={another}
            onChange={(e) => setAnother(e.target.checked)}
          />
          Create Another
        </label>
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          disabled={!form.summary.trim() || !typeId}
          onClick={create}
        >
          Create Issue
        </Button>
      </div>
    </Modal>
  );
}
