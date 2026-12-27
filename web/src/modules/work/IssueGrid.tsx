// The issue list with the person's own columns: sorted by its headings, with
// rows to select and cells to change in place.
import { ChevronRight, GripVertical } from "lucide-react";
import {
  Fragment,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Button } from "../../components/Button";
import {
  Badge,
  ErrorBox,
  Field as FormField,
  Modal,
  TableWrap,
} from "../../components/ui";
import { Ago } from "../../components/workspace";
import { SortHeader } from "../resources/Resources";
import {
  boardApi,
  can,
  duration,
  issueHash,
  offered,
  priorities,
  priorityLabels,
  resolutionLabels,
  searchApi,
  sizeLabels,
  workApi,
  type Field,
  type IssuePage,
  type IssueRow,
  type Principal,
  type Project,
  type Transitions,
} from "./model";
import { BulkChange, bulkText } from "./Bulk";
import IssueView from "./IssueView";
import { PersonMark, PriorityMark, TypeMark } from "./marks";
import { besideOf } from "./panel";
import {
  savePreferences,
  usePreferences,
  useWorkHash,
  type Preferences,
} from "./store";
import { customText, StatusBadge } from "./ui";

export type Sort = { field: string; desc: boolean };

/** columnLabels are the columns beside Key and Summary. */
export const columnLabels: Record<string, string> = {
  type: "Type",
  status: "Status",
  resolution: "Resolution",
  priority: "Priority",
  assignee: "Assignee",
  reporter: "Reporter",
  labels: "Labels",
  components: "Components",
  fixVersions: "Fix Versions",
  sprint: "Sprint",
  parent: "Parent",
  start: "Start",
  due: "Due",
  storyPoints: "Story Points",
  size: "Size",
  estimate: "Estimate",
  spent: "Logged",
  created: "Created",
  updated: "Updated",
  resolved: "Resolved",
  rank: "Rank",
};
const sortable = [
  "type",
  "status",
  "priority",
  "assignee",
  "reporter",
  "start",
  "due",
  "storyPoints",
  "size",
  "created",
  "updated",
  "resolved",
  "labels",
  "components",
  "fixVersions",
  "sprint",
  "rank",
];
const editable = [
  "status",
  "priority",
  "assignee",
  "labels",
  "start",
  "due",
  "storyPoints",
  "size",
];

const projectOf = (r: IssueRow) => r.key.slice(0, r.key.lastIndexOf("-"));

/** listColumns is what a list asks Core for. */
export const listColumns = (p: Preferences) => p.columns.join(",");

const wideQuery = "(min-width: 1200px)";
/** useWide says whether the window is wide enough: by default, for an issue
 * beside its list. */
export function useWide(query = wideQuery) {
  const [wide, setWide] = useState(() => matchMedia(query).matches);
  useEffect(() => {
    const m = matchMedia(query);
    const changed = () => setWide(m.matches);
    m.addEventListener("change", changed);
    return () => m.removeEventListener("change", changed);
  }, [query]);
  return wide;
}

/** IssueBrowser is a page of a list in the person's columns: rows ticked for
 * Bulk Change, and in split view the chosen issue beside them. */
export function IssueBrowser({
  page,
  label,
  empty,
  fields,
  projects,
  sort,
  onSort,
  beside = false,
  columns,
  group = "",
  groupLabel = "",
  onChanged,
}: {
  page: IssuePage;
  label: string;
  empty: ReactNode;
  fields: Field[];
  projects: Project[];
  sort: Sort;
  onSort: (s: Sort) => void;
  /** beside: the page around the list opens issues beside it itself. */
  beside?: boolean;
  /** columns are the list's own, in place of the person's. */
  columns?: string[];
  /** group is what the page's issues come together by; parent nests them. */
  group?: string;
  groupLabel?: string;
  onChanged: () => void;
}) {
  const shown = besideOf(useWorkHash());
  const prefs = usePreferences();
  const wide = useWide();
  const [ticked, setTicked] = useState<string[]>([]);
  const [chosen, setChosen] = useState("");
  const [bulk, setBulk] = useState(false);
  const [notice, setNotice] = useState("");
  // Only what is on screen can be ticked.
  const selected = ticked.filter((k) => page.items.some((r) => r.key === k));
  const split =
    !beside && wide && prefs.view === "split" && page.items.length > 0;
  const open = chosen || page.items[0]?.key;
  const usual = columns ?? prefs.columns;
  const grid = (
    <IssueGrid
      rows={page.items}
      label={label}
      empty={empty}
      columns={
        split
          ? ["status"]
          : beside && shown
            ? usual
                .filter((c) => ["status", "assignee", "priority"].includes(c))
                .slice(0, 2)
            : usual
      }
      group={group}
      groupLabel={groupLabel}
      fields={fields}
      projects={projects}
      sort={sort}
      onSort={onSort}
      selected={selected}
      onSelect={setTicked}
      current={split ? open : beside ? shown : undefined}
      onOpen={split ? setChosen : undefined}
      onChanged={onChanged}
    />
  );
  return (
    <div className="work-browser">
      <p className="sr-only" role="status">
        {selected.length > 0 && `${selected.length} selected`}
      </p>
      {notice && (
        <p className="work-note" role="status">
          {notice}
        </p>
      )}
      {selected.length > 0 && (
        <div className="work-actions">
          <span className="work-muted">{selected.length} selected</span>
          <button type="button" onClick={() => setBulk(true)}>
            Change Selected
          </button>
          <button type="button" onClick={() => setTicked([])}>
            Clear Selection
          </button>
        </div>
      )}
      {split ? (
        <div className="work-split">
          <div>{grid}</div>
          <section className="work-split-pane" aria-label={`Issue ${open}`}>
            <IssueView issueKey={open} pane onChanged={onChanged} />
          </section>
        </div>
      ) : (
        grid
      )}
      {bulk && (
        <BulkChange
          wql=""
          keys={selected}
          page={page}
          onClose={() => setBulk(false)}
          onDone={(r) => {
            setBulk(false);
            setTicked([]);
            setNotice(bulkText(r));
            onChanged();
          }}
        />
      )}
    </div>
  );
}

function IssueGrid({
  rows,
  label,
  empty,
  columns,
  group,
  groupLabel,
  fields,
  projects,
  sort,
  onSort,
  selected,
  onSelect,
  current,
  onOpen,
  onChanged,
}: {
  rows: IssueRow[];
  label: string;
  empty: ReactNode;
  columns: string[];
  group: string;
  groupLabel: string;
  fields: Field[];
  projects: Project[];
  sort: Sort;
  onSort: (s: Sort) => void;
  selected: string[];
  onSelect: (keys: string[]) => void;
  /** current is the issue open beside the list. */
  current?: string;
  /** onOpen shows an issue beside the list; without it the key is a link. */
  onOpen?: (key: string) => void;
  onChanged: () => void;
}) {
  const [error, setError] = useState("");
  const tree = useTree(rows, group === "parent", columns.join(","), setError);
  const [folded, setFolded] = useState<string[]>([]);
  useEffect(() => setFolded([]), [group]);
  const [dragged, setDragged] = useState("");
  const [over, setOver] = useState("");
  if (rows.length === 0) return <>{empty}</>;
  // Rows move only while they stand in the order they are moved in.
  const ranked =
    sort.field === "rank" &&
    !sort.desc &&
    !group &&
    rows.every((r) => r.projectId === rows[0].projectId);
  async function rank(key: string, to: number) {
    const from = rows.findIndex((r) => r.key === key);
    const next = rows[to];
    if (from < 0 || !next || from === to) return;
    setError("");
    try {
      await boardApi.rank(
        key,
        from < to ? { after: next.key } : { before: next.key },
      );
      onChanged();
    } catch (e) {
      setError(`${key} was not moved. ${message(e)}`);
    }
  }
  const shown = columns.filter(
    (c) => columnLabels[c] || fields.some((f) => "cf:" + f.id === c),
  );
  const all = rows.every((r) => selected.includes(r.key));
  const name = (c: string) =>
    columnLabels[c] ?? fields.find((f) => "cf:" + f.id === c)?.name ?? c;
  return (
    <>
      <ErrorBox error={error} />
      <TableWrap label={label}>
        <table className="work-table">
          <thead>
            <tr>
              <th scope="col" className="work-pick">
                <input
                  type="checkbox"
                  aria-label="Select All Issues Shown"
                  checked={all}
                  onChange={() =>
                    onSelect(
                      all
                        ? selected.filter((k) => !rows.some((r) => r.key === k))
                        : [
                            ...new Set([
                              ...selected,
                              ...rows.map((r) => r.key),
                            ]),
                          ],
                    )
                  }
                />
              </th>
              <SortHeader label="Key" field="key" sort={sort} onSort={onSort} />
              <SortHeader
                label="Summary"
                field="summary"
                sort={sort}
                onSort={onSort}
              />
              {shown.map((c) =>
                sortable.includes(c) ? (
                  <SortHeader
                    key={c}
                    label={name(c)}
                    field={c}
                    sort={sort}
                    onSort={onSort}
                  />
                ) : (
                  <th key={c} scope="col">
                    {name(c)}
                  </th>
                ),
              )}
            </tr>
          </thead>
          <tbody>
            {tree.shown.map(({ row: r, depth, open }, n) => {
              const p = projects.find((x) => x.id === r.projectId);
              const mayEdit =
                !r.deletedAt && !!p && !p.archivedAt && can(p, "edit_fields");
              const listed = rows.indexOf(r);
              const of = group && group !== "parent" ? groupOf(r, group) : null;
              const before =
                n > 0 ? groupOf(tree.shown[n - 1].row, group) : null;
              const head = of && of.id !== before?.id && (
                <tr className="work-group">
                  <th colSpan={shown.length + 3} scope="rowgroup">
                    <button
                      type="button"
                      className="work-fold"
                      aria-expanded={!folded.includes(of.id)}
                      onClick={() =>
                        setFolded(
                          folded.includes(of.id)
                            ? folded.filter((x) => x !== of.id)
                            : [...folded, of.id],
                        )
                      }
                    >
                      <ChevronRight size={16} aria-hidden="true" />
                      <span className="sr-only">{groupLabel}: </span>
                      {of.name}{" "}
                      <span className="work-muted">
                        {
                          rows.filter((x) => groupOf(x, group).id === of.id)
                            .length
                        }
                      </span>
                    </button>
                  </th>
                </tr>
              );
              if (of && folded.includes(of.id))
                return <Fragment key={r.id}>{head}</Fragment>;
              return (
                <Fragment key={r.id}>
                  {head}
                  <tr
                    data-issue={r.key}
                    className={
                      [
                        r.key === current && "work-row-current",
                        over === r.key && "drop-before",
                      ]
                        .filter(Boolean)
                        .join(" ") || undefined
                    }
                    onDragOver={(e) => {
                      if (!dragged || !ranked) return;
                      e.preventDefault();
                      setOver(r.key);
                    }}
                    onDrop={(e) => {
                      if (!dragged || !ranked) return;
                      e.preventDefault();
                      setOver("");
                      setDragged("");
                      void rank(dragged, listed);
                    }}
                  >
                    <td className="work-pick">
                      {listed >= 0 && (
                        <input
                          type="checkbox"
                          aria-label={`Select ${r.key}`}
                          checked={selected.includes(r.key)}
                          onChange={(e) =>
                            onSelect(
                              e.target.checked
                                ? [...selected, r.key]
                                : selected.filter((k) => k !== r.key),
                            )
                          }
                        />
                      )}
                    </td>
                    <td
                      className="work-key-cell"
                      style={
                        depth
                          ? { paddingInlineStart: `${depth * 1.5 + 0.75}rem` }
                          : undefined
                      }
                    >
                      {group === "parent" &&
                        (tree.kids[r.id]?.length ? (
                          <button
                            type="button"
                            className="work-fold"
                            aria-expanded={open}
                            aria-label={`Child Issues of ${r.key}`}
                            onClick={() => tree.toggle(r.id, !open)}
                          >
                            <ChevronRight size={16} aria-hidden="true" />
                          </button>
                        ) : (
                          <span className="work-fold" />
                        ))}
                      <TypeMark icon={r.typeIcon} name={r.typeName} />
                      <a
                        className="work-key"
                        href={issueHash(r.key)}
                        aria-current={r.key === current || undefined}
                        onClick={(e) => {
                          if (!onOpen || e.ctrlKey || e.metaKey || e.shiftKey)
                            return;
                          e.preventDefault();
                          onOpen(r.key);
                        }}
                      >
                        {r.key}
                      </a>
                    </td>
                    <td className="work-summary">
                      {mayEdit ? (
                        <EditCell
                          row={r}
                          column="summary"
                          onError={setError}
                          onChanged={onChanged}
                        >
                          {r.summary}
                        </EditCell>
                      ) : (
                        r.summary
                      )}{" "}
                      {r.flagged && <Badge tone="warn">Flagged</Badge>}
                    </td>
                    {shown.map((c) => (
                      <td key={c}>
                        {c === "rank" ? (
                          ranked &&
                          mayEdit && (
                            <button
                              type="button"
                              className="icon-button work-grip"
                              draggable
                              aria-label={`Move ${r.key}`}
                              aria-keyshortcuts="ArrowUp ArrowDown"
                              title="Drag, or press the up and down arrow keys"
                              onDragStart={(e) => {
                                // Firefox drags nothing without data.
                                e.dataTransfer.setData("text/plain", r.key);
                                e.dataTransfer.effectAllowed = "move";
                                setDragged(r.key);
                              }}
                              onDragEnd={() => {
                                setDragged("");
                                setOver("");
                              }}
                              onKeyDown={(e) => {
                                const by =
                                  e.key === "ArrowUp"
                                    ? -1
                                    : e.key === "ArrowDown"
                                      ? 1
                                      : 0;
                                if (!by) return;
                                e.preventDefault();
                                void rank(r.key, listed + by);
                              }}
                            >
                              <GripVertical size={16} aria-hidden="true" />
                            </button>
                          )
                        ) : editable.includes(c) &&
                          !r.deletedAt &&
                          p &&
                          !p.archivedAt &&
                          can(
                            p,
                            c === "status"
                              ? "transition"
                              : c === "assignee"
                                ? "assign"
                                : c === "due" || c === "start"
                                  ? "schedule"
                                  : "edit_fields",
                          ) ? (
                          <EditCell
                            row={r}
                            column={c}
                            onError={setError}
                            onChanged={onChanged}
                          >
                            {cell(r, c, fields)}
                          </EditCell>
                        ) : (
                          cell(r, c, fields)
                        )}
                      </td>
                    ))}
                  </tr>
                </Fragment>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
    </>
  );
}

/** groupOf is the group a row stands in: what tells it apart, and its name. */
function groupOf(r: IssueRow, group: string): { id: string; name: string } {
  switch (group) {
    case "status":
      return { id: r.statusName, name: r.statusName };
    case "assignee":
      return { id: r.assigneeId, name: r.assigneeName || "Unassigned" };
    case "priority":
      return {
        id: r.priority,
        name: priorityLabels[r.priority] ?? r.priority,
      };
    case "type":
      return { id: r.typeName, name: r.typeName };
    case "sprint":
      return { id: r.sprintId ?? "", name: r.extra?.sprint || "No Sprint" };
  }
  return { id: "", name: "" };
}

type TreeRow = { row: IssueRow; depth: number; open: boolean };

/** useTree nests child issues under their parents. A row whose parent is
 * listed too stands under it, and such a parent starts open. */
function useTree(
  rows: IssueRow[],
  on: boolean,
  columns: string,
  onError: (e: string) => void,
) {
  const [kids, setKids] = useState<Record<string, IssueRow[]>>({});
  const [toggled, setToggled] = useState<Record<string, boolean>>({});
  const ids = new Set(rows.map((r) => r.id));
  const holds = new Set(rows.map((r) => r.parentId));
  const shown: TreeRow[] = [];
  const add = (row: IssueRow, depth: number) => {
    const open = on && !!kids[row.id] && (toggled[row.id] ?? holds.has(row.id));
    shown.push({ row, depth, open });
    // Issues are at most a few levels deep; a loop would be a fault.
    if (open && depth < 8) for (const k of kids[row.id]) add(k, depth + 1);
  };
  for (const r of rows)
    if (!on || !ids.has(r.parentId) || !kids[r.parentId]) add(r, 0);
  // Children are read a level ahead, to say which rows have any.
  const keys = shown.map((x) => x.row.key).join(",");
  useEffect(() => {
    if (!on || !keys) return;
    let live = true;
    searchApi
      .children(keys.split(","), columns)
      .then((by) => live && setKids(by))
      .catch((e) => live && onError(message(e)));
    return () => {
      live = false;
    };
  }, [on, keys, rows, columns]);
  return {
    shown,
    kids,
    toggle: (id: string, open: boolean) =>
      setToggled({ ...toggled, [id]: open }),
  };
}

function cell(r: IssueRow, c: string, fields: Field[]): ReactNode {
  const extra = r.extra?.[c] ?? "";
  switch (c) {
    case "type":
      return r.typeName;
    case "status":
      return <StatusBadge row={r} />;
    case "resolution":
      return resolutionLabels[r.resolution] ?? r.resolution;
    case "priority":
      return (
        <span className="work-who">
          <PriorityMark priority={r.priority} />
          <span aria-hidden="true">
            {priorityLabels[r.priority] ?? r.priority}
          </span>
        </span>
      );
    case "assignee":
      return (
        <span className="work-who">
          <PersonMark id={r.assigneeId} name={r.assigneeName} />
          <span aria-hidden="true">{r.assigneeName || "Unassigned"}</span>
        </span>
      );
    case "labels":
      return r.labels.join(", ");
    case "due":
      return r.dueDate ?? "";
    case "storyPoints":
      return r.storyPoints ?? "";
    case "size":
      return sizeLabels[r.size ?? ""] ?? "";
    case "created":
      return <Ago at={r.createdAt} />;
    case "updated":
      return <Ago at={r.updatedAt} />;
    case "resolved":
      return extra && formatDateTime(extra);
    case "estimate":
    case "spent":
      return extra && duration(Number(extra));
    case "parent":
      return extra && <a href={issueHash(extra)}>{extra}</a>;
  }
  const f = fields.find((x) => "cf:" + x.id === c);
  return f ? customText(f, r.custom?.[f.id], []) : extra;
}

/** EditCell shows a value as a button; choosing it opens the control. Enter
 * or leaving it saves, Escape keeps the old value. */
export function EditCell({
  row: r,
  column,
  children,
  onError,
  onChanged,
}: {
  row: IssueRow;
  column: string;
  children: ReactNode;
  onError: (e: string) => void;
  onChanged: () => void;
}) {
  const was: string =
    {
      summary: r.summary,
      priority: r.priority as string,
      assignee: r.assigneeId,
      labels: r.labels.join(" "),
      start: r.extra?.start ?? "",
      due: r.dueDate ?? "",
      storyPoints: r.storyPoints == null ? "" : String(r.storyPoints),
      size: r.size ?? "",
    }[column] ?? "";
  const [open, setOpen] = useState(false);
  const [value, setValue] = useState(was);
  const [people, setPeople] = useState<Principal[]>([]);
  const [moves, setMoves] = useState<Transitions | null>(null);
  const [busy, setBusy] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  // Closing by keyboard gives the focus back; leaving the cell does not.
  const back = useRef(false);
  const name = columnLabels[column] ?? "Summary";
  useEffect(() => {
    if (open || !back.current) return;
    back.current = false;
    button.current?.focus();
  }, [open]);
  const path = "/work/issues/" + encodeURIComponent(r.key);
  function start() {
    setValue(was);
    setOpen(true);
    onError("");
    if (column === "assignee")
      workApi
        .principals("", projectOf(r))
        .then((p) => setPeople(p.people))
        .catch((e) => onError(message(e)));
    if (column === "status")
      api<Transitions>(path + "/transitions")
        .then(setMoves)
        .catch((e) => onError(message(e)));
  }
  async function save(focus: boolean) {
    if (busy) return;
    back.current = focus;
    if (value === was) return setOpen(false);
    setBusy(true);
    try {
      if (column === "status") {
        const t = moves?.transitions.find((x) => x.id === value);
        if (!t || t.approval || t.missing.length > 0)
          throw new Error(
            `${t?.name ?? "This change"} needs more than a new status. Open ${r.key} to make it.`,
          );
        await api(path + "/transition", "POST", {
          transition: t.id,
          resolution: t.toCategory === "done" ? "done" : "",
          revision: r.revision,
        });
      } else {
        const points = value.trim() === "" ? -1 : Number(value);
        if (column === "storyPoints" && !Number.isFinite(points))
          throw new Error("Story points are a number from 0 to 10,000.");
        if (column === "summary" && !value.trim())
          throw new Error("An issue needs a summary.");
        const change = {
          summary: { summary: value.trim() },
          priority: { priority: value },
          assignee: { assigneeId: value },
          labels: { labels: value.split(/[\s,]+/).filter(Boolean) },
          start: { startDate: value },
          due: { dueDate: value },
          storyPoints: { storyPoints: points },
          size: { size: value },
        }[column];
        await api(path, "PUT", { revision: r.revision, ...change });
      }
      onChanged();
    } catch (e) {
      onError(`${r.key} was not changed. ${message(e)}`);
    } finally {
      setBusy(false);
      setOpen(false);
    }
  }
  if (!open)
    return (
      <button
        ref={button}
        type="button"
        className="work-cell-edit"
        onClick={start}
      >
        {children || <span className="work-muted">None</span>}
        <span className="sr-only">
          , change {name} of {r.key}
        </span>
      </button>
    );
  const control = {
    autoFocus: true,
    "aria-label": `${name} of ${r.key}`,
    "aria-busy": busy || undefined,
    value,
    onChange: (e: { target: { value: string } }) => setValue(e.target.value),
    onBlur: () => void save(false),
    onKeyDown: (e: KeyboardEvent) => {
      if (e.key === "Enter") {
        e.preventDefault();
        void save(true);
      } else if (e.key === "Escape") {
        e.stopPropagation();
        back.current = true;
        setOpen(false);
      }
    },
  };
  switch (column) {
    case "status":
      return (
        <select {...control}>
          <option value="">{r.statusName}</option>
          {(moves?.transitions ?? []).map((t) => (
            <option key={t.id} value={t.id}>
              {t.name === t.toName ? t.name : `${t.name} (${t.toName})`}
            </option>
          ))}
        </select>
      );
    case "priority":
      return (
        <select {...control}>
          {offered(priorities, r.priority).map((x) => (
            <option key={x} value={x}>
              {priorityLabels[x]}
            </option>
          ))}
        </select>
      );
    case "size":
      return (
        <select {...control}>
          <option value="">None</option>
          {Object.entries(sizeLabels).map(([k, l]) => (
            <option key={k} value={k}>
              {l}
            </option>
          ))}
        </select>
      );
    case "assignee":
      return (
        <select {...control}>
          <option value="">Unassigned</option>
          {was && !people.some((p) => p.id === was) && (
            <option value={was}>{r.assigneeName}</option>
          )}
          {people.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
      );
  }
  return (
    <input
      {...control}
      type={column === "start" || column === "due" ? "date" : "text"}
      inputMode={column === "storyPoints" ? "decimal" : undefined}
      maxLength={column === "summary" ? 255 : 600}
    />
  );
}

/** ListOptions are the buttons beside a list: its columns, and the chosen
 * issue beside it. */
export function ListOptions({
  fields,
  beside = false,
  columns,
  onColumns,
}: {
  fields: Field[];
  /** beside: issues open beside the list without a split view. */
  beside?: boolean;
  /** columns are a saved view's own; choosing others changes only it. */
  columns?: string[];
  onColumns?: (c: string[]) => void;
}) {
  const wide = useWide();
  const prefs = usePreferences();
  const [choosing, setChoosing] = useState(false);
  return (
    <>
      {wide && !beside && (
        <button
          type="button"
          aria-pressed={prefs.view === "split"}
          onClick={() =>
            void savePreferences({
              ...prefs,
              view: prefs.view === "split" ? "list" : "split",
            })
          }
        >
          Split View
        </button>
      )}
      <button type="button" onClick={() => setChoosing(true)}>
        Columns
      </button>
      {choosing && (
        <ColumnChooser
          columns={columns ?? prefs.columns}
          onSave={async (c) =>
            columns && onColumns
              ? onColumns(c)
              : savePreferences({ ...prefs, columns: c })
          }
          fields={fields}
          onClose={() => setChoosing(false)}
        />
      )}
    </>
  );
}

function ColumnChooser({
  columns: saved,
  onSave,
  fields,
  onClose,
}: {
  columns: string[];
  onSave: (columns: string[]) => Promise<void>;
  fields: Field[];
  onClose: () => void;
}) {
  const [columns, setColumns] = useState(saved);
  const [error, setError] = useState("");
  const names: Record<string, string> = {
    ...columnLabels,
    ...Object.fromEntries(
      fields.filter((f) => !f.archived).map((f) => ["cf:" + f.id, f.name]),
    ),
  };
  const shown = columns.filter((c) => names[c]);
  const swap = (i: number, j: number) => {
    const next = [...shown];
    [next[i], next[j]] = [next[j], next[i]];
    setColumns(next);
  };
  return (
    <Modal title="Columns" onClose={onClose}>
      <p className="help-text">
        Key and Summary always show. Your choice is used by every issue list.
      </p>
      <ul className="work-screen-fields">
        {shown.map((c, i) => (
          <li key={c}>
            <span>{names[c]}</span>
            <span className="work-actions">
              <button
                type="button"
                disabled={i === 0}
                aria-label={`Move ${names[c]} Up`}
                onClick={() => swap(i, i - 1)}
              >
                Up
              </button>
              <button
                type="button"
                disabled={i === shown.length - 1}
                aria-label={`Move ${names[c]} Down`}
                onClick={() => swap(i, i + 1)}
              >
                Down
              </button>
              <button
                type="button"
                aria-label={`Remove ${names[c]}`}
                onClick={() => setColumns(shown.filter((x) => x !== c))}
              >
                Remove
              </button>
            </span>
          </li>
        ))}
      </ul>
      <FormField label="Add Column">
        <select
          value=""
          disabled={shown.length >= 30}
          onChange={(e) =>
            e.target.value && setColumns([...shown, e.target.value])
          }
        >
          <option value="">Choose a column</option>
          {Object.entries(names)
            .filter(([c]) => !shown.includes(c))
            .map(([c, l]) => (
              <option key={c} value={c}>
                {l}
              </option>
            ))}
        </select>
      </FormField>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          onClick={async () => {
            try {
              await onSave(shown);
              onClose();
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Save Columns
        </Button>
      </div>
    </Modal>
  );
}
