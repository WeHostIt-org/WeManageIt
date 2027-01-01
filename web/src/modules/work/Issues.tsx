import { useEffect, useRef, useState } from "react";
import { Plus, Save } from "lucide-react";
import { api, message } from "../../lib/api";
import { mayHoldText } from "../../lib/secret-check";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  issueHash,
  can,
  categoryLabels,
  openIssue,
  parseDuration,
  usualPriority,
  searchApi,
  type SavedFilter,
  type Field as WorkField,
  type Issue,
  type IssuePage,
  type IssueTemplate,
  type IssueType,
  type Project,
  type Screen,
} from "./model";
import { IssueBrowser, ListOptions, type Sort } from "./IssueGrid";
import { usePreferences } from "./store";
import RowMenu from "../../components/RowMenu";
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
import { PersonChoice, PriorityChoice, TypeChoice } from "./IssueChoices";
import { templatesPath } from "./Templates";
import { RichText } from "./RichText";
import { InlineCreate } from "./InlineCreate";
import { besideNow } from "./panel";
import { problemOf, SaveFilter, WQLEditor, type WQLProblem } from "./QueryBox";
import { inProject, listToWQL, queryStart, splitOrder } from "./wql";
import {
  NoneInWorkspace,
  WorkspaceScope,
  useWorkspace,
} from "../../components/WorkspaceScope";
import {
  areaIds,
  areaTitle,
  withWorkspace,
  type WorkspaceArea,
} from "../../lib/workspaces";
import "./work.css";

const pageSize = 50;

/** groupLabels are what a project's list groups by. Parent nests child
 * issues under their parents. */
const groupLabels: Record<string, string> = {
  parent: "Parent",
  status: "Status",
  assignee: "Assignee",
  priority: "Priority",
  type: "Type",
  sprint: "Sprint",
};

// A project's list, and a workspace's own tab, open on what is not done;
// every project's on it all. base is the status they open on.
function readFilters(key: string, text: string, base = key ? "open" : "") {
  const q = new URLSearchParams(text);
  const category = q.get("category") ?? base;
  return {
    project: key || (q.get("project") ?? ""),
    q: q.get("q") ?? "",
    assignee: q.get("assignee") ?? "",
    category: category === "any" ? "" : category,
    type: q.get("type") ?? "",
    trash: q.get("trash") === "true",
    archived: q.get("archived") === "true",
    // wql is the query in place of the filters above; null is none.
    wql: q.has("wql") ? q.get("wql")!.trim() : null,
    group: groupLabels[q.get("group") ?? ""] ? q.get("group")! : "",
    // columns are a saved view's own; none are the person's.
    columns: (q.get("columns") ?? "").split(",").filter(Boolean),
  };
}
const hashText = () => location.hash.split("?")[1] ?? "";

function readSort(text: string): Sort {
  const q = new URLSearchParams(text);
  const field = q.get("sort");
  if (field) return { field, desc: q.get("dir") === "desc" };
  // A query's own order counts until a heading is chosen.
  return q.has("wql")
    ? { field: "", desc: false }
    : { field: "updated", desc: true };
}

/** Issues is a project's List tab. */
export default function Issues({ project }: { project: Project }) {
  return <IssueList key={project.key} project={project.key} />;
}

/** IssueList lists and searches issues: one project's, or without a project
 * those of every project the person may browse (the All Issues filter). Its
 * filters are in the address, so a list can be linked and pinned. area is
 * the workspace whose own tab it is (#Issues?workspace=infrastructure). */
export function IssueList({
  project: key = "",
  area,
}: {
  project?: string;
  area?: WorkspaceArea;
}) {
  const base = key || area ? "open" : "";
  const scope = useWorkspace(
    area,
    area ? /^#Issues(\?|$)/ : /^#Work(%20| )filters\?/,
  );
  const listHash = (query: Record<string, string>) =>
    withWorkspace(
      area
        ? "#Issues?" +
            new URLSearchParams(Object.entries(query).filter(([, v]) => v))
        : allIssuesHash(query),
      scope.id,
    );
  const catalog = useCatalog();
  const people = usePeople(key);
  const [filters, setFilters] = useState(() =>
    readFilters(key, hashText(), base),
  );
  const [sort, setSort] = useState<Sort>(() => readSort(hashText()));
  /** address is the list as its address holds it, and a saved view too. */
  const address = () => {
    const { q, assignee, type, trash, archived, group, wql } = filters;
    const usual = wql === null && sort.field === "updated" && sort.desc;
    return {
      q,
      assignee,
      type,
      category: filters.category === base ? "" : filters.category || "any",
      trash: trash ? "true" : "",
      archived: archived ? "true" : "",
      ...(key && {
        ...(wql !== null && { wql: wql || " " }),
        group,
        columns: filters.columns.join(","),
        sort: usual ? "" : sort.field,
        dir: usual || !sort.field ? "" : sort.desc ? "desc" : "asc",
      }),
    };
  };
  const [viewId, setViewId] = useState(
    () => new URLSearchParams(hashText()).get("view") ?? "",
  );
  const written = useRef("");
  useEffect(() => {
    history.replaceState(
      null,
      "",
      key
        ? workHash(key, "list", { ...address(), view: viewId, ...besideNow() })
        : listHash({ project: filters.project, ...address() }),
    );
    written.current = hashText();
  }, [filters, sort, viewId, key, scope.id]);
  // Another address of this same list, from Back or a link, is followed. An
  // issue opening beside the list changes the address too, but not the list.
  useEffect(() => {
    const read = (text: string) => ({
      filters: readFilters(key, text, base),
      sort: readSort(text),
      view: new URLSearchParams(text).get("view") ?? "",
    });
    const follow = () => {
      const home = key ? workHash(key, "list") : listHash({});
      if (location.hash.split("?")[0] !== home.split("?")[0]) return;
      const next = read(hashText());
      if (JSON.stringify(next) === JSON.stringify(read(written.current)))
        return;
      setViewId(next.view);
      setOffset(0);
      setSort(next.sort);
      setFilters(next.filters);
      setDraft(next.filters.wql ?? "");
      setProblem(null);
    };
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, [key]);
  const [page, setPage] = useState<IssuePage | null>(null);
  const [offset, setOffset] = useState(0);
  const [again, setAgain] = useState(0);
  const prefs = usePreferences();
  const chosen = filters.columns.length ? filters.columns : prefs.columns;
  const columns = [
    ...new Set([...chosen, ...(filters.group === "sprint" ? ["sprint"] : [])]),
  ].join(",");
  const [error, setError] = useState("");
  const [problem, setProblem] = useState<WQLProblem | null>(null);
  const [creating, setCreating] = useState(false);
  const [views, setViews] = useState<SavedFilter[]>([]);
  const [saving, setSaving] = useState<"new" | "change" | null>(null);
  // draft is the query as it is being written; filters.wql the one shown.
  const [draft, setDraft] = useState(filters.wql ?? "");
  const loadViews = () =>
    searchApi
      .filters()
      .then((f) => setViews(f.filter((x) => x.view?.project === key)))
      .catch(() => {});
  useEffect(() => {
    if (key) void loadViews();
  }, [key]);
  const view = views.find((v) => v.id === viewId);
  function openView(id: string) {
    const text = views.find((v) => v.id === id)?.view?.query ?? "";
    const next = readFilters(key, text);
    setViewId(id);
    setOffset(0);
    setSort(readSort(text));
    setFilters(next);
    setDraft(next.wql ?? "");
    setProblem(null);
  }
  const typeName = catalog.types.find((t) => t.id === filters.type)?.name ?? "";
  // group is what Core keeps together; a parent's children nest under it here.
  const group = filters.group === "parent" ? "" : filters.group;
  useEffect(() => {
    if (key && filters.wql !== null) {
      let live = true;
      searchApi
        .search(
          inProject(key, filters.wql),
          offset,
          pageSize,
          sort,
          columns,
          group,
        )
        .then((r) => {
          if (!live) return;
          setPage(r);
          setProblem(null);
          setError("");
        })
        .catch((e) => {
          if (!live) return;
          const p = problemOf(e);
          setProblem(
            p && {
              ...p,
              pos: Math.max(0, p.pos - queryStart(key, filters.wql ?? "")),
            },
          );
          setError(p ? "" : message(e));
        });
      return () => {
        live = false;
      };
    }
    const p = new URLSearchParams({
      limit: String(pageSize),
      offset: String(offset),
      sort: sort.field,
      dir: sort.desc ? "desc" : "asc",
      columns,
      group,
    });
    if (filters.project) p.set("project", filters.project);
    if (filters.q) p.set("q", filters.q);
    if (filters.assignee) p.set("assignee", filters.assignee);
    if (filters.category && !filters.trash && !filters.archived)
      p.set("category", filters.category);
    if (filters.archived) p.set("archived", "true");
    if (filters.type) p.set("type", filters.type);
    if (filters.trash) p.set("trash", "true");
    if (scope.id) p.set("workspace", scope.id);
    let live = true;
    const t = setTimeout(
      () =>
        api<IssuePage>("/work/issues?" + p.toString())
          .then((r) => {
            if (!live) return;
            setPage(r);
            setError("");
          })
          .catch((e) => live && setError(message(e))),
      filters.q ? 250 : 0,
    );
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [filters, offset, sort, columns, again, scope.id]);
  const set = (change: Partial<typeof filters>) => {
    setOffset(0);
    setFilters({ ...filters, ...change });
  };
  const creatable = (catalog.projects ?? []).filter(
    (p) => can(p, "create") && !p.archivedAt && (!key || p.key === key),
  );
  const own = (catalog.projects ?? []).find((p) => p.key === key);
  const reload = () => setAgain((n) => n + 1);
  const basic = filters.wql === null;
  function search() {
    setOffset(0);
    if (draft === filters.wql) reload();
    // The query's own order counts again.
    else {
      setSort({ field: "", desc: false });
      setFilters({ ...filters, wql: draft });
    }
  }
  /** savedQuery is the list as WQL, for Filters, dashboards and boards. */
  function savedQuery() {
    const [where, order] = splitOrder(
      filters.wql ?? listToWQL({ ...filters, type: typeName }),
    );
    const by = [
      group && `${group} ASC`,
      sort.field
        ? `${sort.field} ${sort.desc ? "DESC" : "ASC"}`
        : order.replace(/^order\s+by\s+/i, ""),
    ].filter(Boolean);
    return (
      inProject(key, where) + (by.length ? " ORDER BY " + by.join(", ") : "")
    );
  }
  const filtered =
    filters.wql ||
    filters.q ||
    filters.assignee ||
    filters.type ||
    filters.trash ||
    filters.archived ||
    (!key && filters.project) ||
    filters.category !== base;
  return (
    <div className="work-page">
      {area ? (
        <SectionTitle
          helpDoc="work"
          eyebrow={areaTitle(area)}
          title="Issues"
          description="The issues of Work that belong to this workspace."
        />
      ) : key ? (
        <h2 className="sr-only">List</h2>
      ) : (
        <TabHead title="All Issues" />
      )}
      <ErrorBox error={error || catalog.error} />
      {scope.own && (
        <WorkspaceScope
          area={scope.own}
          all={scope.all}
          onChange={(all) => {
            setOffset(0);
            scope.show(all);
          }}
        />
      )}
      <div className="work-bar">
        {key && views.length > 0 && (
          <select
            aria-label="View"
            value={view?.id ?? ""}
            onChange={(e) => openView(e.target.value)}
          >
            <option value="">Default View</option>
            {views.map((v) => (
              <option key={v.id} value={v.id}>
                {v.name + (v.mine ? "" : ` (${v.ownerName})`)}
              </option>
            ))}
          </select>
        )}
        {basic && (
          <>
            <input
              type="search"
              aria-label="Search"
              value={filters.q}
              maxLength={200}
              placeholder={
                key ? "Search Issues" : "A key such as OPS-12, or words"
              }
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
          </>
        )}
        {key && (
          <select
            aria-label="Group By"
            value={filters.group}
            onChange={(e) => set({ group: e.target.value })}
          >
            <option value="">No Groups</option>
            {Object.entries(groupLabels).map(([id, l]) => (
              <option key={id} value={id}>
                Group by {l}
              </option>
            ))}
          </select>
        )}
        {page && (
          <span className="work-muted">
            {page.total} {page.total === 1 ? "issue" : "issues"}
          </span>
        )}
        <div className="work-bar-end">
          {key && (
            <button
              type="button"
              className="work-toggle"
              aria-pressed={!basic}
              onClick={() => {
                const wql = listToWQL({ ...filters, type: typeName });
                setDraft(basic ? wql : "");
                setProblem(null);
                setSort(
                  basic && sort.field ? sort : { field: "updated", desc: true },
                );
                set({ wql: basic ? wql : null, trash: false, archived: false });
              }}
            >
              Query
            </button>
          )}
          <ListOptions
            fields={catalog.fields}
            beside={!!key}
            columns={filters.columns.length ? filters.columns : undefined}
            onColumns={(c) => set({ columns: c })}
          />
          {key && !filters.trash && !filters.archived && (
            <RowMenu
              label={view?.name ?? "List"}
              name="View Actions"
              actions={[
                ...(view?.mine
                  ? [
                      {
                        label: "Save View",
                        icon: Save,
                        onSelect: () => setSaving("change"),
                      },
                    ]
                  : []),
                {
                  label: "Save as New View",
                  icon: Plus,
                  onSelect: () => setSaving("new"),
                },
              ]}
            />
          )}
          {!key && creatable.length > 0 && (
            <Button className="primary" onClick={() => setCreating(true)}>
              Create Issue
            </Button>
          )}
        </div>
      </div>
      {!basic && (
        <div className="work-list-query">
          <WQLEditor
            value={draft}
            onChange={setDraft}
            onRun={() => search()}
            problem={problem}
          />
          <Button className="primary" onClick={search}>
            Search
          </Button>
        </div>
      )}
      {!page ? (
        !error && !problem && <LoadingPlaceholder label="Loading issues" />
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
            columns={chosen}
            group={filters.group}
            groupLabel={groupLabels[filters.group]}
            sort={sort}
            onSort={(s) => {
              setOffset(0);
              setSort(s);
            }}
            onChanged={reload}
            empty={
              scope.id && !filtered ? (
                <NoneInWorkspace of="Open Issues" view={scope}>
                  An issue shows here when its project is set to show in this
                  workspace, when it was created here, or when it links to an
                  asset or alert of it.
                </NoneInWorkspace>
              ) : (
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
                            category: base,
                            project: key,
                            wql: null,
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
              )
            }
          />
          {own && !filters.trash && !filters.archived && (
            <InlineCreate
              project={own}
              types={catalog.types}
              typeIds={[]}
              where="the List"
              onCreated={async () => reload()}
              onError={(e) => setError(message(e))}
            />
          )}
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
      {saving && (
        <SaveFilter
          wql={savedQuery()}
          view={{
            project: key,
            query: new URLSearchParams(
              Object.entries(address()).filter(([, v]) => v),
            ).toString(),
          }}
          filter={saving === "change" ? (view ?? null) : null}
          onClose={() => setSaving(null)}
          onSaved={(f) => {
            setSaving(null);
            void loadViews().then(() => setViewId(f.id));
          }}
          onRemoved={() => {
            setSaving(null);
            setViewId("");
            void loadViews();
          }}
        />
      )}
      {creating && (
        <CreateIssue
          projects={creatable}
          types={catalog.types}
          fields={catalog.fields}
          project={
            filters.project ||
            (area &&
              creatable.find((p) => p.workspaces?.includes(areaIds[area]))?.key)
          }
          workspace={area && areaIds[area]}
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
  dueDate = "",
  workspace,
  onClose,
  onCreated,
}: {
  projects: Project[];
  types: IssueType[];
  fields: WorkField[];
  project?: string;
  parent?: { key: string; level: number };
  /** dueDate fills in the due date, for an issue made on a day. */
  dueDate?: string;
  /** workspace is the id of the one it is made in, which keeps listing it. */
  workspace?: string;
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
    dueDate,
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
  const sprints = can(p, "schedule")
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
  // The person chooses the type, unless there is only one.
  const typeId = allowed.some((t) => t.id === form.typeId)
    ? form.typeId
    : allowed.length === 1
      ? allowed[0].id
      : "";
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
  const offered = templates.filter(
    (t) => !t.typeId || !typeId || t.typeId === typeId,
  );
  /** fill puts a template's parts in the form; parts it leaves empty stay. */
  function fill(id: string) {
    setTemplate(id);
    const chosen = templates.find((t) => t.id === id);
    const c = chosen?.content;
    if (!c) return;
    setForm((f) => ({
      ...f,
      // A template for one type chooses it.
      typeId: chosen.typeId || f.typeId,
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
      f.type !== "calculated" &&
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
        workspace,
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
          <TypeChoice
            value={typeId}
            types={allowed}
            placeholder="Choose a Type"
            onChange={(next) =>
              setForm({
                ...form,
                typeId: next,
                parentId:
                  parent || allowed.find((t) => t.id === next)?.level === level
                    ? form.parentId
                    : "",
              })
            }
          />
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
            <PriorityChoice
              value={form.priority}
              onChange={(priority) => setForm({ ...form, priority })}
            />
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
            <PersonChoice
              value={form.assigneeId}
              people={people}
              nobody="Unassigned"
              onChange={(assigneeId) => setForm({ ...form, assigneeId })}
            />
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
        {can(p, "edit_fields") && (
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
      {can(p, "attach") && <FilePicker files={files} onChange={setFiles} />}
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
