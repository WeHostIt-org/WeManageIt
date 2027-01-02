import {
  ArrowRight,
  ChevronDown,
  ChevronRight,
  ChevronsLeftRight,
  ChevronsRightLeft,
  ListChecks,
  Maximize2,
  Minimize2,
  PanelLeft,
  Plus,
  Settings2,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
} from "../../components/ui";
import {
  boardApi,
  can,
  cardEstimate,
  estimationLabels,
  issueHash,
  cardColourLabels,
  priorities,
  priorityLabels,
  workApi,
  type Board,
  type BoardColumn,
  type BoardConfig,
  type BoardView,
  type Card,
  type CardBadge,
  type Epic,
  type Issue,
  type IssueType,
  type Project,
  type QuickFilter,
  type Status,
  type Transitions,
  searchApi,
  type IssueRow,
  type Outline,
} from "./model";
import {
  blockedColumns,
  dragLevel,
  epicLanes,
  isDoneColumn,
  laneFields,
  laneOf,
  neighbours,
  passes,
} from "./board";
import { InlineCreate } from "./InlineCreate";
import { workHash } from "../../lib/workroute";
import { besideNow, besideOf, hashWith } from "./panel";
import { BoardOutline, ScopeHead } from "./Outline";
import { useShortcuts } from "./shortcuts";
import { workPaneLeast } from "../../lib/workpane";
import { Panel } from "../../components/workspace";
import { ProjectScope } from "./ProjectScope";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import { ItemStar, MarkedOptions } from "./ProjectBadge";
import { EpicMark, PersonMark, PriorityMark, TypeMark } from "./marks";
import { StatusBadge } from "./ui";
import { useKeptList, useVisit, useWorkHash, useWorkProjects } from "./store";
import "./work.css";

type Swimlane = BoardConfig["swimlane"];
const swimlaneLabels: Record<Swimlane, string> = {
  none: "None",
  assignee: "Assignee",
  epic: "Epic",
  priority: "Priority",
  query: "Queries",
};
const cardFieldLabels: Record<string, string> = {
  type: "Type",
  priority: "Priority",
  assignee: "Assignee",
  labels: "Labels",
  dueDate: "Due Date",
  estimate: "Estimate",
  epic: "Epic",
  components: "Components",
};
const filterFieldLabels: Record<string, string> = {
  assignee: "Assignee (me, none or a person's ID)",
  label: "Label",
  priority: "Priority",
  type: "Issue Type (ID)",
  component: "Component (ID)",
  epic: "Epic (ID)",
  updated: "Updated in the Last Days",
};

/** boardFromHash reads the board a project's Board link names. */
function boardFromHash() {
  return (
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("board") ?? ""
  );
}

/** scopeOf is the level above the issues an address names: initiatives, none
 * or the key of an initiative or epic. */
const scopeOf = (hash: string) =>
  new URLSearchParams(hash.split("?")[1] ?? "").get("in") ?? "";

/** Scope is the level above its issues that a board shows: at is as the
 * address names it, level the cards' own (0 is an epic's issues). */
type Scope = { at: string; level: number; parent: string };

/** WorkBoards shows a project's issues in columns: a kanban board, or a
 * scrum board's active sprint. Cards move by dragging, by keyboard (Space
 * picks up, arrows move, Space drops) or with each card's Move To menu. */
export default function WorkBoards({ project }: { project: Project }) {
  const [boards, setBoards] = useState<Board[] | null>(null);
  const [id, setId] = useState(boardFromHash);
  const [view, setView] = useState<BoardView | null>(null);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [error, setError] = useState("");
  // Why cards did not move; it stays until the next move, whatever loads.
  const [refused, setRefused] = useState<string[]>([]);
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState("");
  const [filters, setFilters] = useState<string[]>([]);
  // Whose cards show ("" is nobody's) and of which epic; none chosen is all.
  const [who, setWho] = useState<string[]>([]);
  const [epic, setEpic] = useState("");
  // How this person groups the cards; "" is as the board does.
  const [group, setGroup] = useState<"" | Swimlane>("");
  // The cards ticked, and whether cards can be ticked at all.
  const [selected, setSelected] = useState<string[]>([]);
  const [selecting, setSelecting] = useState(false);
  function turnSelecting(on: boolean) {
    setSelected([]);
    setSelecting(on);
  }
  const [full, setFull] = useFullBoard();
  const [said, setSaid] = useState("");
  useEffect(() => {
    boardApi
      .list()
      .then((all) => {
        const list = all.filter((b) => b.projectKey === project.key);
        setBoards(list);
        if (!list.some((b) => b.id === id)) setId(list[0]?.id ?? "");
      })
      .catch((e) => setError(message(e)));
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
    workApi
      .statuses(project.id)
      .then(setStatuses)
      .catch(() => {});
  }, []);
  const [sprint, setSprint] = useState("");
  const at = scopeOf(useWorkHash());
  const [outline, setOutline] = useState<Outline | null>(null);
  // The last board asked for: an answer about another one is not shown.
  const asked = useRef("");
  const load = () => {
    boardApi
      .outline(project.key)
      .then(setOutline)
      .catch(() => {});
    if (!id) return Promise.resolve();
    const wanted = (asked.current = [id, sprint, at].join(" "));
    const current = () => asked.current === wanted;
    return boardApi
      .cards(id, sprint, at)
      .then((v) => {
        if (!current()) return;
        setView(v);
        setError("");
      })
      .catch((e) => current() && setError(message(e)));
  };
  useEffect(() => {
    setView(null);
    setSelected([]);
    setFilters([]);
    setWho([]);
    setEpic("");
    setGroup("");
    void load();
    setRefused([]);
    if (id)
      history.replaceState(
        null,
        "",
        workHash(project.key, "board", { board: id, in: at, ...besideNow() }),
      );
  }, [id, sprint, at]);
  // Other people's moves show within seconds.
  const live = useLive(["api:/work/boards", "api:/work/issues"], load, {
    enabled: !!id,
  });

  // Plugin badges, asked for again only when the cards shown change.
  const [badges, setBadges] = useState<Record<string, CardBadge[]>>({});
  const badgeKeys = (view?.cards ?? [])
    .filter((c) => c.key.startsWith(view?.board.projectKey + "-"))
    .slice(0, 200)
    .map((c) => c.key)
    .join(" ");
  useEffect(() => {
    setBadges({});
    if (!view || !badgeKeys) return;
    api<{ badges: Record<string, CardBadge[]> }>(
      "/work/projects/" +
        encodeURIComponent(view.board.projectKey) +
        "/card-badges",
      "POST",
      { keys: badgeKeys.split(" ") },
    )
      .then((r) => setBadges(r.badges ?? {}))
      .catch(() => setBadges({}));
  }, [badgeKeys, view?.board.projectKey]);

  // The levels above the issues. A project whose types include one above
  // epics opens with them beside its board; others can show them too.
  const levels = types
    .filter((t) => !t.archived && project.issueTypeIds.includes(t.id))
    .map((t) => t.level);
  const highest = Math.max(
    0,
    ...levels,
    ...(outline?.items ?? []).map((x) => x.level),
  );
  const [wanted, setWanted] = useState<boolean | null>(null);
  const roomy = window.matchMedia("(min-width: 1101px)").matches;
  const outlined = highest > 0 && (wanted ?? (highest > 1 && roomy));
  const item = outline?.items.find((x) => x.key === at);
  const scope: Scope | null = at
    ? {
        at,
        level:
          at === "initiatives" ? 2 : at === "none" ? 1 : (item?.level ?? 1) - 1,
        parent: item?.key ?? "",
      }
    : null;
  // An epic of another project gets its new issues there.
  const all = useWorkProjects();
  const home =
    (item?.level === 1 && all?.find((p) => p.key === item.projectKey)) ||
    project;

  /** setParent puts an issue in another initiative or epic, or in none. */
  async function setParent(key: string, parent: string) {
    const c =
      outline?.items.find((x) => x.key === key) ??
      view?.cards.find((x) => x.key === key);
    if (!c) return;
    setRefused([]);
    const to = outline?.items.find((x) => x.key === parent);
    try {
      await api("/work/issues/" + encodeURIComponent(key), "PUT", {
        revision: c.revision,
        parentId: parent,
      });
      setSaid(`${key} moved to ${to?.summary ?? "No Initiative"}.`);
    } catch (e) {
      setRefused([
        `${key} did not move to ${to?.summary ?? "No Initiative"}. ${message(e)}`,
      ]);
    }
    void load();
  }

  /** parentActions are a card's menu for moving an epic to another
   * initiative, as dragging it there does. */
  function parentActions(c: Card): RowAction[] {
    const epic = outline?.items.find((x) => x.key === c.key);
    if (!scope || scope.level !== 1 || !epic?.canEdit) return [];
    const up = outline?.items.find((x) => x.id === epic.parentId);
    return [
      ...(outline?.items ?? [])
        .filter(
          (x) =>
            x.level === 2 && x.id !== up?.id && x.statusCategory !== "done",
        )
        .slice(0, 12)
        .map((x) => ({
          label: `Put in ${x.summary}`,
          onSelect: () => setParent(c.key, x.key),
        })),
      ...(up
        ? [
            {
              label: `Take Out of ${up.summary}`,
              onSelect: () => setParent(c.key, ""),
            },
          ]
        : []),
    ];
  }

  const board = view?.board;
  // Grouping by epic or by the board's queries is about its issues.
  const lanes = group || board?.config.swimlane || "none";
  const swimlane: Swimlane =
    scope && (lanes === "epic" || lanes === "query") ? "none" : lanes;
  useVisit("board", board?.id);
  const shown = useMemo(() => {
    if (!view) return [];
    const active = view.board.config.quickFilters.filter((f) =>
      filters.includes(f.name),
    );
    const t = text.trim().toLowerCase();
    return view.cards.filter(
      (c) =>
        active.every((f) => passes(c, f, view.me)) &&
        (who.length === 0 || who.includes(c.assigneeId)) &&
        (!epic || c.epicId === epic) &&
        (!t ||
          c.key.toLowerCase().includes(t) ||
          c.summary.toLowerCase().includes(t)),
    );
  }, [view, filters, text, who, epic]);
  // The people and epics on the board, for its filters.
  const { people, epics } = useMemo(() => {
    const people = new Map<string, string>(),
      epics = new Map<string, string>();
    for (const c of view?.cards ?? []) {
      people.set(c.assigneeId, c.assigneeName);
      if (c.epicId) epics.set(c.epicId, c.epicSummary || c.epicKey);
    }
    for (const e of view?.epics ?? []) epics.set(e.id, e.summary || e.key);
    const byName = (a: [string, string], b: [string, string]) =>
      a[1].localeCompare(b[1]);
    return {
      // Nobody stands last.
      people: [...people].sort(
        (a, b) => Number(!a[0]) - Number(!b[0]) || byName(a, b),
      ),
      epics: [...epics].sort(byName),
    };
  }, [view?.cards, view?.epics]);
  const filtered =
    filters.length > 0 || who.length > 0 || !!epic || !!text.trim();

  async function move(c: Card, column: number, before = "", after = "") {
    setRefused([]);
    await moveCard(c, column, before, after);
    void load();
  }

  // moveCard asks Core to move a card. Core decides: the project's workflow
  // and the person's rights may refuse the new status.
  async function moveCard(
    c: Card,
    column: number,
    before = "",
    after = "",
  ): Promise<boolean> {
    if (!view) return false;
    const target = view.columns[column];
    // Optimistic: the card shows in its new column at once.
    setView(
      (v) =>
        v && {
          ...v,
          cards: v.cards.map((x) =>
            x.id === c.id && !target.statusIds.includes(x.statusId)
              ? { ...x, statusId: target.statusIds[0] }
              : x,
          ),
        },
    );
    try {
      await boardApi.move(view.board.id, {
        issue: c.key,
        column,
        before,
        after,
        revision: c.revision,
        in: at || undefined,
      });
      setSaid(`${c.key} moved to ${target.name}.`);
      return true;
    } catch (e) {
      // The card goes back to where it was.
      setView(
        (v) =>
          v && {
            ...v,
            cards: v.cards.map((x) =>
              x.id === c.id ? { ...x, statusId: c.statusId } : x,
            ),
          },
      );
      const why = `${c.key} did not move to ${target.name}. ${message(e)}`;
      setRefused((r) => [...r, why]);
      return false;
    }
  }

  async function moveSelected(column: number) {
    if (!view) return;
    setRefused([]);
    // The cards that could not move stay selected.
    const left: string[] = [];
    for (const key of selected) {
      const c = view.cards.find((x) => x.key === key);
      if (c && !(await moveCard(c, column))) left.push(key);
    }
    setSelected(left);
    void load();
  }

  async function removeSelected() {
    if (!view?.sprint) return;
    try {
      await boardApi.sprintIssues(view.sprint.id, { remove: selected });
      setSelected([]);
    } catch (e) {
      setError(message(e));
    }
    void load();
  }

  const mayCreateBoards = can(project, "boards") && !project.archivedAt;
  return (
    <div className="work-page">
      <h2 className="sr-only">Board</h2>
      <ErrorBox error={error} />
      {refused.length > 0 && (
        <div className="work-refused" role="alert">
          <ul>
            {refused.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
          <button type="button" onClick={() => setRefused([])}>
            Dismiss
          </button>
        </div>
      )}
      <LiveNotice stale={live.stale} onReload={live.reload} />
      {!boards ? (
        !error && <LoadingPlaceholder label="Loading boards" />
      ) : boards.length === 0 ? (
        <Empty
          title="No Boards Yet"
          action={
            mayCreateBoards && (
              <Button className="primary" onClick={() => setCreating(true)}>
                Create Board
              </Button>
            )
          }
        >
          A board shows this project's issues in columns of statuses.
        </Empty>
      ) : (
        <div className="work-levels">
          {outlined && outline && (
            <BoardOutline
              items={outline.items}
              truncated={outline.truncated}
              projectKey={project.key}
              at={at}
              onParent={(key, parent) => void setParent(key, parent)}
            />
          )}
          <div className="work-page">
            <div className="work-bar">
              <input
                type="search"
                aria-label="Search Board"
                value={text}
                maxLength={200}
                placeholder="Search Board"
                onChange={(e) => setText(e.target.value)}
              />
              {people.length > 0 && (
                <div
                  className="work-people"
                  role="group"
                  aria-label="Filter by Assignee"
                >
                  {people.map(([pid, name]) => (
                    <button
                      key={pid}
                      type="button"
                      aria-pressed={who.includes(pid)}
                      title={name || "Unassigned"}
                      onClick={() =>
                        setWho(
                          who.includes(pid)
                            ? who.filter((x) => x !== pid)
                            : [...who, pid],
                        )
                      }
                    >
                      <PersonMark id={pid} name={name} />
                    </button>
                  ))}
                </div>
              )}
              {!scope && epics.length > 0 && (
                <select
                  aria-label="Epic"
                  value={epic}
                  onChange={(e) => setEpic(e.target.value)}
                >
                  <option value="">All Epics</option>
                  {epics.map(([eid, name]) => (
                    <option key={eid} value={eid}>
                      {name}
                    </option>
                  ))}
                </select>
              )}
              {board && (
                <select
                  aria-label="Group By"
                  value={swimlane}
                  onChange={(e) => setGroup(e.target.value as Swimlane)}
                >
                  {Object.entries(swimlaneLabels)
                    // Core sorts cards into queries only where the board does.
                    .filter(
                      ([k]) =>
                        (k !== "query" || board.config.swimlane === "query") &&
                        (!scope || (k !== "epic" && k !== "query")),
                    )
                    .map(([k, l]) => (
                      <option key={k} value={k}>
                        {k === "none" ? "No Groups" : `Group by ${l}`}
                      </option>
                    ))}
                </select>
              )}
              {board?.config.quickFilters.map((f) => (
                <button
                  key={f.name}
                  type="button"
                  className="work-toggle"
                  aria-pressed={filters.includes(f.name)}
                  onClick={() =>
                    setFilters(
                      filters.includes(f.name)
                        ? filters.filter((x) => x !== f.name)
                        : [...filters, f.name],
                    )
                  }
                >
                  {f.name}
                </button>
              ))}
              {filtered && (
                <button
                  type="button"
                  className="work-quiet"
                  onClick={() => {
                    setText("");
                    setWho([]);
                    setEpic("");
                    setFilters([]);
                  }}
                >
                  Clear Filters
                </button>
              )}
              <div className="work-bar-end">
                {(selecting || (view?.cards.length ?? 0) > 0) && (
                  <button
                    type="button"
                    className="work-toggle"
                    aria-pressed={selecting}
                    onClick={() => turnSelecting(!selecting)}
                  >
                    <ListChecks size={18} aria-hidden="true" />
                    Select
                  </button>
                )}
                {(view?.sprints ?? []).length > 1 ? (
                  <select
                    aria-label="Sprint"
                    value={view?.sprint?.id ?? ""}
                    onChange={(e) => setSprint(e.target.value)}
                  >
                    {view?.sprints?.map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name}
                      </option>
                    ))}
                  </select>
                ) : (
                  view?.sprint && (
                    <span className="work-muted">{view.sprint.name}</span>
                  )
                )}
                {boards.length > 1 && (
                  <select
                    aria-label="Board"
                    value={id}
                    onChange={(e) => {
                      setSprint("");
                      setId(e.target.value);
                    }}
                  >
                    <MarkedOptions
                      kind="board"
                      items={boards.map((b) => ({ id: b.id, label: b.name }))}
                    />
                  </select>
                )}
                {highest > 0 && (
                  <button
                    type="button"
                    className="icon-button"
                    aria-pressed={outlined}
                    aria-label="Initiatives and Epics"
                    title={
                      outlined
                        ? "Hide Initiatives and Epics"
                        : "Show Initiatives and Epics"
                    }
                    onClick={() => setWanted(!outlined)}
                  >
                    <PanelLeft size={18} aria-hidden="true" />
                  </button>
                )}
                <button
                  type="button"
                  className="icon-button"
                  aria-pressed={full}
                  aria-label="Full Screen"
                  title={full ? "Leave Full Screen" : "Full Screen"}
                  onClick={() => setFull(!full)}
                >
                  {full ? (
                    <Minimize2 size={18} aria-hidden="true" />
                  ) : (
                    <Maximize2 size={18} aria-hidden="true" />
                  )}
                </button>
                {board && (
                  <ItemStar kind="board" id={board.id} name={board.name} />
                )}
                {(board || mayCreateBoards) && (
                  <RowMenu
                    label={board?.name ?? "Boards"}
                    name="Board Actions"
                    actions={[
                      ...(board?.canEdit
                        ? [
                            {
                              label: "Board Settings",
                              icon: Settings2,
                              onSelect: () => setEditing(true),
                            },
                          ]
                        : []),
                      ...(mayCreateBoards
                        ? [
                            {
                              label: "Create Board",
                              icon: Plus,
                              onSelect: () => setCreating(true),
                            },
                          ]
                        : []),
                    ]}
                  />
                )}
              </div>
            </div>
            {view && selecting && (
              <div
                className="work-bulk"
                role="group"
                aria-label="Selected Cards"
              >
                <span>{selected.length} selected</span>
                <select
                  aria-label="Move Selected To"
                  value=""
                  disabled={selected.length === 0}
                  onChange={(e) =>
                    e.target.value !== "" &&
                    void moveSelected(Number(e.target.value))
                  }
                >
                  <option value="">Move Selected To</option>
                  {view.columns.map((c, i) => (
                    <option key={i} value={i}>
                      {c.name}
                    </option>
                  ))}
                </select>
                {view.sprint && board?.canPlan && (
                  <button
                    type="button"
                    disabled={selected.length === 0}
                    onClick={() => void removeSelected()}
                  >
                    Remove From Sprint
                  </button>
                )}
                <button
                  type="button"
                  disabled={selected.length === 0}
                  onClick={() => setSelected([])}
                >
                  Clear Selection
                </button>
                <button type="button" onClick={() => turnSelecting(false)}>
                  Done
                </button>
              </div>
            )}
            <p className="sr-only" role="status" aria-live="polite">
              {said}
            </p>
            {scope && outline && (
              <ScopeHead
                items={outline.items}
                item={item}
                at={at}
                projectKey={project.key}
              />
            )}
            {!view ? (
              !error && <LoadingPlaceholder label="Loading cards" />
            ) : !scope && view.board.kind === "scrum" && !view.sprint ? (
              <Empty
                title="No Active Sprint"
                action={
                  <a
                    className="button"
                    href={workHash(project.key, "backlog", {
                      board: view.board.id,
                    })}
                  >
                    Plan a Sprint
                  </a>
                }
              >
                Start a sprint in Backlog to see its issues here.
              </Empty>
            ) : (
              <BoardGrid
                key={view.board.id}
                view={view}
                statuses={statuses}
                cards={shown}
                swimlane={swimlane}
                scope={scope}
                parentActions={parentActions}
                badges={badges}
                filtered={filtered}
                types={types}
                project={home}
                selected={selecting ? selected : null}
                onSelect={setSelected}
                onMove={move}
                onCreated={load}
                onError={setError}
                onSay={setSaid}
              />
            )}
            {view?.broken?.map((b) => (
              <p key={b} className="work-note" role="status">
                {b}. The board shows its cards without it until you fix it in
                Board Settings.
              </p>
            ))}
            {view?.truncated && (
              <p className="help-text">
                This board shows its first 5,000 cards. Narrow it with a quick
                filter or fewer issue types.
              </p>
            )}
          </div>
        </div>
      )}
      {creating && (
        <CreateBoard
          project={project}
          onClose={() => setCreating(false)}
          onCreated={(b) => {
            setCreating(false);
            setBoards([...(boards ?? []), b]);
            setId(b.id);
          }}
        />
      )}
      {editing && board && (
        <BoardSettings
          board={board}
          statuses={statuses}
          types={types}
          onClose={() => setEditing(false)}
          onSaved={(b) => {
            setEditing(false);
            setBoards((boards ?? []).map((x) => (x.id === b.id ? b : x)));
            void load();
          }}
        />
      )}
    </div>
  );
}

/** ProjectBoards lists a project's boards in Project Settings, to add one
 * or change its columns, limits and filters. */
export function ProjectBoards({ project }: { project: Project }) {
  const [boards, setBoards] = useState<Board[] | null>(null);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<Board | null>(null);
  const load = () =>
    boardApi
      .list()
      .then((l) => setBoards(l.filter((b) => b.projectKey === project.key)))
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
    workApi
      .statuses(project.id)
      .then(setStatuses)
      .catch(() => {});
  }, [project.key]);
  const done = () => {
    setCreating(false);
    setEditing(null);
    void load();
  };
  return (
    <Panel
      title="Boards"
      meta={boards ? String(boards.length) : undefined}
      action={
        can(project, "boards") &&
        !project.archivedAt && (
          <Button onClick={() => setCreating(true)}>Create Board</Button>
        )
      }
    >
      <ProjectScope project={project} />
      <ErrorBox error={error} />
      {!boards ? (
        !error && <LoadingPlaceholder label="Loading boards" />
      ) : boards.length === 0 ? (
        <p className="muted">No boards yet.</p>
      ) : (
        <ul className="work-rows">
          {boards.map((b) => (
            <li key={b.id}>
              <a
                className="work-rows-main"
                href={workHash(project.key, "board", { board: b.id })}
              >
                {b.name}
              </a>
              <span className="work-muted">
                {b.kind === "scrum" ? "Scrum" : "Kanban"}
                {b.archived && " · archived"}
              </span>
              {b.canEdit && (
                <button
                  type="button"
                  aria-label={`Board Settings: ${b.name}`}
                  onClick={() => setEditing(b)}
                >
                  Board Settings
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {creating && (
        <CreateBoard
          project={project}
          onClose={() => setCreating(false)}
          onCreated={done}
        />
      )}
      {editing && (
        <BoardSettings
          board={editing}
          statuses={statuses}
          types={types}
          onClose={() => setEditing(null)}
          onSaved={done}
        />
      )}
    </Panel>
  );
}

/** useFullBoard gives the board the whole window, without the header and the
 * sidebar, until it is left with the button, Z or the page. */
function useFullBoard() {
  const [full, setFull] = useState(false);
  useEffect(() => {
    const root = document.documentElement;
    root.toggleAttribute("data-work-full", full);
    return () => root.removeAttribute("data-work-full");
  }, [full]);
  useShortcuts({ z: () => setFull(!full) });
  return [full, setFull] as const;
}

/** colourOf is the board's rule that colours a card. */
const colourOf = (c: Card, config: BoardConfig) =>
  config.colours?.[c.colour ?? -1];

/** Lane is a row of the board: its cards and, grouped by epic, its epic. */
type Lane = { name: string; cards: Card[]; epic?: Epic };

/** BoardGrid draws the columns, in swimlanes when the board has them. */
function BoardGrid({
  view,
  statuses,
  cards,
  swimlane,
  scope,
  parentActions,
  badges,
  filtered,
  types,
  project,
  selected,
  onSelect,
  onMove,
  onCreated,
  onError,
  onSay,
}: {
  view: BoardView;
  statuses: Status[];
  cards: Card[];
  swimlane: Swimlane;
  /** scope is the level above its issues the board shows, if it does. */
  scope: Scope | null;
  /** parentActions are more entries for a card's menu. */
  parentActions: (c: Card) => RowAction[];
  badges: Record<string, CardBadge[]>;
  /** filtered says that filters leave cards out. */
  filtered: boolean;
  types: IssueType[];
  project: Project;
  /** selected are the cards ticked, or null while none can be. */
  selected: string[] | null;
  onSelect: (keys: string[]) => void;
  onMove: (c: Card, column: number, before?: string, after?: string) => void;
  onCreated: () => Promise<unknown>;
  onError: (e: string) => void;
  onSay: (s: string) => void;
}) {
  const { board } = view;
  const beside = besideOf(useWorkHash());
  const columnOf = (c: Card) =>
    view.columns.findIndex((col) => col.statusIds.includes(c.statusId));
  const lanes = useMemo(() => {
    const out = new Map<string, Card[]>();
    const queries = board.config.lanes ?? [];
    // Query swimlanes keep their own order, Everything Else last.
    if (swimlane === "query") for (const l of queries) out.set(l.name, []);
    for (const c of cards) {
      const lane = laneOf(c, swimlane, queries);
      out.set(lane, [...(out.get(lane) ?? []), c]);
    }
    // A sprint is about its own issues; a kanban board shows every open epic.
    if (swimlane === "epic")
      return epicLanes(
        out,
        view.epics ?? [],
        board.kind === "kanban" && !filtered,
      );
    if (out.size === 0) out.set("", []);
    return [...out].map(([name, cards]): Lane => ({ name, cards }));
  }, [cards, swimlane, board, view.epics, filtered]);
  // The swimlanes folded away, or opened when they start folded: an epic
  // without cards takes one line until someone opens it.
  const [turned, setTurned] = useState<string[]>([]);
  useEffect(() => setTurned([]), [swimlane]);
  const isFolded = (l: Lane) =>
    turned.includes(l.name) !== (!!l.epic && l.cards.length === 0);
  // The columns of finished work collapsed to a strip, by their first status:
  // a column has no ID. Cards can still be dropped on one.
  const [collapsed, setCollapsed] = useKeptList(
    "wmi.work.collapsed." + board.id,
  );
  const canCollapse = view.columns.map((col) =>
    isDoneColumn(col, statuses, view.cards),
  );
  const isCollapsed = (i: number) =>
    canCollapse[i] && collapsed.includes(view.columns[i].statusIds[0]);
  const turnColumn = (i: number) => {
    const id = view.columns[i].statusIds[0];
    setCollapsed(
      collapsed.includes(id)
        ? collapsed.filter((x) => x !== id)
        : [...collapsed, id],
    );
  };
  // Keyboard dragging: the picked card and where it would go.
  const [picked, setPicked] = useState<{
    card: Card;
    column: number;
    index: number;
  } | null>(null);
  const [dragging, setDragging] = useState<Card | null>(null);
  // The column a dragged card is over, so the drop is shown before it is made.
  const [over, setOver] = useState("");

  // The columns the held card cannot move to. They grey out as soon as Core
  // says which; a drop there still asks Core, which says why not.
  const held = dragging ?? picked?.card;
  const [blocked, setBlocked] = useState<number[]>([]);
  useEffect(() => {
    setBlocked([]);
    if (!held) return;
    let current = true;
    api<Transitions>(
      "/work/issues/" + encodeURIComponent(held.key) + "/transitions",
    )
      .then(
        (t) =>
          current &&
          setBlocked(
            blockedColumns(view.columns, held.statusId, t.transitions),
          ),
      )
      .catch(() => {});
    return () => {
      current = false;
    };
  }, [held?.id]);

  function drop(column: number, target: Card[], index: number, c: Card) {
    const rest = target.filter((x) => x.id !== c.id);
    const { before, after } = neighbours(c.key, rest, index);
    onMove(c, column, before, after);
  }

  const toggle = (c: Card) =>
    selected &&
    onSelect(
      selected.includes(c.key)
        ? selected.filter((k) => k !== c.key)
        : [...selected, c.key],
    );
  const openCard = (card: Element) =>
    card.querySelector<HTMLElement>("a.work-key")?.click();

  function keyDown(e: React.KeyboardEvent, c: Card, lane: Card[]) {
    const inColumn = (col: number) => lane.filter((x) => columnOf(x) === col);
    if (selected) {
      if ([" ", "Enter"].includes(e.key) && e.target === e.currentTarget) {
        e.preventDefault();
        toggle(c);
      }
      return;
    }
    if (!picked) {
      if (e.key === "Enter" && e.target === e.currentTarget) {
        e.preventDefault();
        openCard(e.currentTarget);
      }
      if (e.key === " " && e.target === e.currentTarget) {
        e.preventDefault();
        const col = columnOf(c);
        setPicked({
          card: c,
          column: col,
          index: inColumn(col).findIndex((x) => x.id === c.id),
        });
        onSay(
          `${c.key} picked up in ${view.columns[col]?.name}. Use the arrow keys to move it, Space to drop it, Escape to cancel.`,
        );
      }
      return;
    }
    if (picked.card.id !== c.id) return;
    const last = view.columns.length - 1;
    let { column, index } = picked;
    switch (e.key) {
      case "ArrowLeft":
        column = Math.max(0, column - 1);
        index = 0;
        break;
      case "ArrowRight":
        column = Math.min(last, column + 1);
        index = 0;
        break;
      case "ArrowUp":
        index = Math.max(0, index - 1);
        break;
      case "ArrowDown":
        index = Math.min(inColumn(column).length, index + 1);
        break;
      case " ":
      case "Enter":
        e.preventDefault();
        setPicked(null);
        drop(column, inColumn(column), index, c);
        return;
      case "Escape":
        e.preventDefault();
        setPicked(null);
        onSay(`${c.key} was not moved.`);
        return;
      default:
        return;
    }
    e.preventDefault();
    setPicked({ card: c, column, index });
    onSay(
      `${view.columns[column].name}, position ${index + 1}.` +
        (blocked.includes(column) ? ` ${c.key} cannot move here.` : ""),
    );
  }

  return (
    <div className="work-board" aria-describedby="work-board-help">
      <p id="work-board-help" className="sr-only">
        Drag a card, or focus it and press Space, move it with the arrow keys
        and press Space again. Each card's Move To menu does the same. Enter
        opens the issue.
      </p>
      {lanes.map((l) => {
        const { name: lane, cards: laneCards, epic } = l;
        const folded = isFolded(l);
        return (
          <section
            key={lane || "all"}
            className="work-lane"
            aria-label={lane || undefined}
          >
            {lane && (
              <div className="work-lane-head">
                <h3 className="work-lane-title">
                  <button
                    type="button"
                    aria-expanded={!folded}
                    onClick={() =>
                      setTurned(
                        turned.includes(lane)
                          ? turned.filter((x) => x !== lane)
                          : [...turned, lane],
                      )
                    }
                  >
                    {folded ? (
                      <ChevronRight size={18} aria-hidden="true" />
                    ) : (
                      <ChevronDown size={18} aria-hidden="true" />
                    )}
                    {epic ? (
                      <EpicMark id={epic.id} name={epic.summary} />
                    ) : (
                      lane
                    )}
                    <span className="work-muted">
                      {laneCards.length}
                      <span className="sr-only"> cards</span>
                    </span>
                  </button>
                </h3>
                {epic && <EpicProgress epic={epic} />}
              </div>
            )}
            <div
              className="work-columns"
              hidden={!!lane && folded}
              // One lane is the board; several share the page's scroll.
              ref={lanes.length === 1 ? workPaneLeast : undefined}
              style={
                {
                  "--cols": view.columns.length,
                  gridTemplateColumns: view.columns
                    .map((_, i) =>
                      isCollapsed(i) ? "3rem" : "var(--work-column-width)",
                    )
                    .join(" "),
                } as React.CSSProperties
              }
            >
              {view.columns.map((col, i) => {
                const here = laneCards.filter((c) => columnOf(c) === i);
                const strip = isCollapsed(i);
                return (
                  <div
                    key={i}
                    role="group"
                    aria-label={`${col.name}: ${here.length} cards`}
                    className={
                      "work-column" +
                      (col.colour ? " work-tint-" + col.colour : "") +
                      (picked?.column === i || (dragging && over === lane + i)
                        ? " work-column-target"
                        : "") +
                      (held && blocked.includes(i)
                        ? " work-column-blocked"
                        : "") +
                      (strip ? " is-collapsed" : "")
                    }
                    // The whole strip opens it, as its button does.
                    onClick={strip ? () => turnColumn(i) : undefined}
                    onDragOver={(e) => {
                      if (!dragging) return;
                      e.preventDefault();
                      setOver(lane + i);
                    }}
                    onDragLeave={(e) =>
                      !e.currentTarget.contains(e.relatedTarget as Node) &&
                      setOver("")
                    }
                    onDrop={(e) => {
                      e.preventDefault();
                      if (dragging) drop(i, here, here.length, dragging);
                      setDragging(null);
                      setOver("");
                    }}
                  >
                    <header className="work-column-head">
                      {col.colour && (
                        <span className="work-tint-swatch" aria-hidden="true" />
                      )}
                      {lane ? <h4>{col.name}</h4> : <h3>{col.name}</h3>}
                      <span>
                        {/* A limit is for the whole column, not for a lane. */}
                        {lane ? here.length : col.count}
                        {!lane && col.max > 0 && ` of ${col.max}`}
                      </span>
                      {col.over && <Badge tone="warn">Over Limit</Badge>}
                      {col.under && <Badge tone="warn">Under Minimum</Badge>}
                      {canCollapse[i] && (
                        <button
                          type="button"
                          className="icon-button"
                          aria-expanded={!strip}
                          aria-label={`${strip ? "Expand" : "Collapse"} ${col.name}`}
                          title={`${strip ? "Expand" : "Collapse"} ${col.name}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            turnColumn(i);
                          }}
                        >
                          {strip ? (
                            <ChevronsLeftRight size={16} aria-hidden="true" />
                          ) : (
                            <ChevronsRightLeft size={16} aria-hidden="true" />
                          )}
                        </button>
                      )}
                    </header>
                    {!strip && (
                      <>
                        <ul className="work-column-cards">
                          {here.map((c, n) => (
                            <li
                              key={c.id}
                              className={
                                "work-board-card" +
                                (colourOf(c, board.config)
                                  ? " work-tint-" +
                                    colourOf(c, board.config)?.colour
                                  : "") +
                                (picked?.card.id === c.id ? " picked" : "") +
                                (beside === c.key ? " is-open" : "") +
                                (selected?.includes(c.key)
                                  ? " is-selected"
                                  : "") +
                                (picked &&
                                picked.card.id !== c.id &&
                                picked.column === i &&
                                picked.index === n
                                  ? " drop-before"
                                  : "")
                              }
                              tabIndex={0}
                              draggable={board.config.columns.length > 1}
                              aria-roledescription="Draggable card"
                              aria-label={`${c.key} ${c.summary}`}
                              onDragStart={(e) => {
                                // Firefox drags nothing without data.
                                e.dataTransfer.setData("text/plain", c.key);
                                // The outline takes what is one level below.
                                const level = types.find(
                                  (t) => t.id === c.typeId,
                                )?.level;
                                if (level !== undefined)
                                  e.dataTransfer.setData(
                                    dragLevel(level),
                                    c.key,
                                  );
                                e.dataTransfer.effectAllowed = "move";
                                setDragging(c);
                              }}
                              onDragEnd={() => {
                                setDragging(null);
                                setOver("");
                              }}
                              onDrop={(e) => {
                                e.preventDefault();
                                e.stopPropagation();
                                if (dragging && dragging.id !== c.id)
                                  drop(i, here, n, dragging);
                                setDragging(null);
                                setOver("");
                              }}
                              // The key is the link; a click anywhere opens it,
                              // or ticks it while cards are being selected.
                              onClick={(e) =>
                                !(e.target as Element).closest(
                                  "a,button,input,label,summary,[role=menu]",
                                ) &&
                                (selected
                                  ? toggle(c)
                                  : openCard(e.currentTarget))
                              }
                              onKeyDown={(e) => keyDown(e, c, laneCards)}
                              onBlur={() =>
                                picked?.card.id === c.id && setPicked(null)
                              }
                            >
                              <CardBody
                                card={c}
                                badges={badges[c.key]}
                                config={board.config}
                                inEpic={!!epic || !!scope}
                                level={scope?.level ?? 0}
                                more={parentActions(c)}
                                columns={view.columns}
                                column={i}
                                selected={selected && selected.includes(c.key)}
                                onSelect={() => toggle(c)}
                                onMove={(to) => onMove(c, to)}
                              />
                            </li>
                          ))}
                        </ul>
                        <InlineCreate
                          project={project}
                          types={types}
                          typeIds={scope ? [] : board.config.typeIds}
                          level={scope?.level}
                          where={lane ? `${col.name}, ${lane}` : col.name}
                          fields={{
                            ...(epic
                              ? { parentId: epic.key }
                              : laneFields(
                                  laneCards[0],
                                  swimlane,
                                  project.can,
                                )),
                            ...(scope?.parent
                              ? { parentId: scope.parent }
                              : {}),
                          }}
                          place={async (is) => {
                            if (view.sprint && board.canPlan)
                              await boardApi.sprintIssues(view.sprint.id, {
                                add: [is.key],
                              });
                            if (col.statusIds.includes(is.statusId)) return;
                            // Joining the sprint changed the issue.
                            const now = await api<Issue>(
                              "/work/issues/" + encodeURIComponent(is.key),
                            );
                            await boardApi.move(board.id, {
                              issue: is.key,
                              column: i,
                              revision: now.revision,
                              in: scope?.at,
                            });
                          }}
                          onCreated={onCreated}
                          onError={(e) => onError(message(e))}
                        />
                      </>
                    )}
                  </div>
                );
              })}
            </div>
          </section>
        );
      })}
    </div>
  );
}

/** EpicProgress is how many of an epic's issues are done, on the board or
 * not, with the way to the epic itself. */
function EpicProgress({ epic: e }: { epic: Epic }) {
  const all = e.open + e.done;
  return (
    <div className="work-lane-epic">
      {all > 0 && (
        <progress
          className="work-done-bar"
          aria-label={`${e.key} progress`}
          max={all}
          value={e.done}
        />
      )}
      <span className="work-muted">
        {all > 0 ? `${e.done} of ${all} done` : "No issues yet"}
      </span>
      <a className="work-key" href={issueHash(e.key)}>
        {e.key}
      </a>
    </div>
  );
}

// Plugin badge tones, as the design system's badge tones.
const badgeTone: Record<CardBadge["tone"], string> = {
  neutral: "neutral",
  info: "neutral",
  success: "good",
  warning: "warn",
  danger: "bad",
};

function CardBody({
  card: c,
  badges,
  config,
  inEpic,
  level,
  more,
  columns,
  column,
  selected,
  onSelect,
  onMove,
}: {
  card: Card;
  badges?: CardBadge[];
  config: BoardConfig;
  /** inEpic says the card stands in its epic's row, which names the epic. */
  inEpic: boolean;
  /** level is 1 or more where the cards are epics or above, each with a
   * board of its own. */
  level: number;
  /** more are entries the card's menu has after the columns. */
  more: RowAction[];
  columns: BoardColumn[];
  column: number;
  /** selected says whether the card is ticked; null has no box to tick. */
  selected: boolean | null;
  onSelect: () => void;
  onMove: (column: number) => void;
}) {
  const show = (f: string) => config.cardFields.includes(f);
  const estimate = cardEstimate(c, config.estimation);
  const colour = colourOf(c, config);
  const named = show("epic") && c.epicId && !inEpic;
  const labels = show("labels") ? c.labels : [];
  const facts =
    !!colour || c.flagged || (show("dueDate") && c.dueDate) || !!badges?.length;
  return (
    <>
      <div className="work-board-card-top">
        <p className="work-board-card-summary">{c.summary}</p>
        {selected !== null && (
          <label className="work-card-tick">
            <input type="checkbox" checked={selected} onChange={onSelect} />
            <span className="sr-only">Select {c.key}</span>
          </label>
        )}
        {selected === null && columns.length + more.length > 1 && (
          <RowMenu
            label={c.key}
            name={`Move To: ${c.key}`}
            actions={[
              ...columns.flatMap((col, i) =>
                i === column
                  ? []
                  : [
                      {
                        label: "Move to " + col.name,
                        onSelect: () => onMove(i),
                      },
                    ],
              ),
              ...more,
            ]}
          />
        )}
      </div>
      {(named || labels.length > 0) && (
        <div className="work-board-card-labels">
          {named && (
            <EpicMark id={c.epicId} name={c.epicSummary || c.epicKey} />
          )}
          {labels.map((l) => (
            <span key={l} className="work-label">
              {l}
            </span>
          ))}
        </div>
      )}
      {facts && (
        <div className="work-board-card-facts">
          {c.flagged && <Badge tone="warn">Flagged</Badge>}
          {colour && (
            <span className="work-tint-name">
              <span className="work-tint-swatch" aria-hidden="true" />
              {colour.name}
            </span>
          )}
          {show("dueDate") && c.dueDate && <span>Due {c.dueDate}</span>}
          {(badges ?? []).map((b, i) => (
            <Badge key={b.plugin + i} tone={badgeTone[b.tone]}>
              {b.text}
            </Badge>
          ))}
        </div>
      )}
      <div className="work-board-card-foot">
        {show("type") && <TypeMark icon={c.typeIcon} name={c.typeName} />}
        <a className="work-key" href={issueHash(c.key)}>
          {c.key}
        </a>
        {show("estimate") && estimate && (
          <span className="work-points">{estimate}</span>
        )}
        {show("priority") && <PriorityMark priority={c.priority} />}
        {show("assignee") && (
          <PersonMark id={c.assigneeId} name={c.assigneeName} />
        )}
      </div>
      {level > 0 ? (
        <>
          <div className="work-lane-epic">
            {c.children > 0 && (
              <progress
                className="work-done-bar"
                aria-label={`${c.key} progress`}
                max={c.children}
                value={c.childrenDone}
              />
            )}
            <span className="work-muted">
              {c.children > 0
                ? `${c.childrenDone} of ${c.children} done`
                : level > 1
                  ? "No epics yet"
                  : "No issues yet"}
            </span>
          </div>
          <a
            className="work-card-into"
            href={hashWith(location.hash, { in: c.key })}
          >
            Open {level > 1 ? "Epic" : "Issue"} Board
            <span className="sr-only"> of {c.summary}</span>
            <ArrowRight size={16} aria-hidden="true" />
          </a>
        </>
      ) : (
        c.children > 0 && <CardChildren card={c} />
      )}
    </>
  );
}

/** CardChildren is the card's sub-tasks as a checklist, read once it is
 * opened and again whenever the card's count of them changes. */
function CardChildren({ card: c }: { card: Card }) {
  const [open, setOpen] = useState(false);
  const [rows, setRows] = useState<IssueRow[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!open) return;
    let live = true;
    searchApi
      .children([c.key])
      .then((by) => {
        if (!live) return;
        setRows(by[c.id] ?? []);
        setError("");
      })
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [open, c.key, c.children, c.childrenDone]);
  return (
    <details
      className="work-card-children"
      onToggle={(e) => setOpen(e.currentTarget.open)}
    >
      <summary>
        {c.childrenDone} of {c.children} child issues done
      </summary>
      <ErrorBox error={error} />
      {!rows && !error && <p className="work-muted">Loading child issues…</p>}
      <ul>
        {rows?.map((x) => (
          <li key={x.id}>
            <a href={issueHash(x.key)}>{x.summary}</a>
            <StatusBadge row={x} />
          </li>
        ))}
      </ul>
    </details>
  );
}

function CreateBoard({
  project,
  onClose,
  onCreated,
}: {
  project: Project;
  onClose: () => void;
  onCreated: (b: Board) => void;
}) {
  const [form, setForm] = useState({
    projectId: project.key,
    name: "",
    kind: "kanban",
  });
  const [error, setError] = useState("");
  async function create() {
    setError("");
    try {
      onCreated(await api<Board>("/work/boards", "POST", form));
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Create Board" onClose={onClose}>
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={form.name}
            maxLength={120}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Kind">
          <select
            value={form.kind}
            onChange={(e) => setForm({ ...form, kind: e.target.value })}
          >
            <option value="kanban">Kanban: a continuous flow of work</option>
            <option value="scrum">
              Scrum: work in sprints, with a backlog
            </option>
          </select>
        </Field>
        <p className="help-text">
          Columns start from the project's workflow statuses; change them in
          Board Settings.
        </p>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" onClick={create}>
            Create Board
          </Button>
        </div>
      </div>
    </Modal>
  );
}

/** BoardSettings changes a board's columns, limits, swimlanes, quick
 * filters, card fields and estimation (project administrators). */
function BoardSettings({
  board,
  statuses,
  types,
  onClose,
  onSaved,
}: {
  board: Board;
  statuses: Status[];
  types: IssueType[];
  onClose: () => void;
  onSaved: (b: Board) => void;
}) {
  const [name, setName] = useState(board.name);
  const [archived, setArchived] = useState(board.archived);
  const [config, setConfig] = useState<BoardConfig>(board.config);
  const [error, setError] = useState("");
  const set = (p: Partial<BoardConfig>) => setConfig({ ...config, ...p });
  const setColumn = (i: number, p: Partial<BoardColumn>) =>
    set({
      columns: config.columns.map((c, n) => (n === i ? { ...c, ...p } : c)),
    });
  const setFilter = (i: number, p: Partial<QuickFilter>) =>
    set({
      quickFilters: config.quickFilters.map((f, n) =>
        n === i ? { ...f, ...p } : f,
      ),
    });
  async function save() {
    setError("");
    try {
      onSaved(
        await api<Board>(
          `/work/boards/${encodeURIComponent(board.id)}`,
          "PUT",
          {
            name,
            kind: board.kind,
            config,
            archived,
            version: board.version,
          },
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  const live = statuses.filter((s) => !s.archived);
  const others = (useWorkProjects() ?? []).filter(
    (p) => p.id !== board.projectId && !p.archivedAt,
  );
  const chosen = config.projectIds ?? [];
  return (
    <Modal title="Board Settings" onClose={onClose} wide>
      <div className="work-form work-board-settings">
        <Field label="Name" required>
          <input
            value={name}
            maxLength={120}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <h3 className="work-wide">Columns</h3>
        <p className="help-text work-wide">
          Each column holds one or more statuses. Limits warn when a column
          holds more or fewer cards; they never stop a move. 0 means no limit.
        </p>
        {config.columns.map((c, i) => (
          <fieldset key={i} className="work-fieldset work-board-column">
            <legend>Column {i + 1}</legend>
            <Field label="Column Name">
              <input
                value={c.name}
                maxLength={60}
                onChange={(e) => setColumn(i, { name: e.target.value })}
              />
            </Field>
            <Field label="Statuses">
              <select
                multiple
                value={c.statusIds}
                onChange={(e) =>
                  setColumn(i, {
                    statusIds: Array.from(
                      e.target.selectedOptions,
                      (o) => o.value,
                    ),
                  })
                }
              >
                {live.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Minimum Cards">
              <input
                type="number"
                min={0}
                max={1000}
                value={c.min}
                onChange={(e) => setColumn(i, { min: Number(e.target.value) })}
              />
            </Field>
            <Field label="Maximum Cards">
              <input
                type="number"
                min={0}
                max={1000}
                value={c.max}
                onChange={(e) => setColumn(i, { max: Number(e.target.value) })}
              />
            </Field>
            <Field label="Column Colour">
              <select
                value={c.colour ?? ""}
                onChange={(e) => setColumn(i, { colour: e.target.value })}
              >
                <option value="">None</option>
                {Object.entries(cardColourLabels).map(([k, l]) => (
                  <option key={k} value={k}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            <div className="work-actions">
              <button
                type="button"
                disabled={i === 0}
                onClick={() => {
                  const cols = [...config.columns];
                  [cols[i - 1], cols[i]] = [cols[i], cols[i - 1]];
                  set({ columns: cols });
                }}
              >
                Move Left
              </button>
              <button
                type="button"
                disabled={config.columns.length < 2}
                onClick={() =>
                  set({ columns: config.columns.filter((_, n) => n !== i) })
                }
              >
                Remove Column
              </button>
            </div>
          </fieldset>
        ))}
        <button
          type="button"
          disabled={config.columns.length >= 20}
          onClick={() =>
            set({
              columns: [
                ...config.columns,
                { name: "New Column", statusIds: [], min: 0, max: 0 },
              ],
            })
          }
        >
          Add Column
        </button>
        <h3 className="work-wide">Cards and Swimlanes</h3>
        <Field label="Swimlanes">
          <select
            value={config.swimlane}
            onChange={(e) =>
              set({ swimlane: e.target.value as BoardConfig["swimlane"] })
            }
          >
            {Object.entries(swimlaneLabels).map(([k, l]) => (
              <option key={k} value={k}>
                {l}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Estimation">
          <select
            value={config.estimation}
            onChange={(e) =>
              set({ estimation: e.target.value as BoardConfig["estimation"] })
            }
          >
            {Object.entries(estimationLabels).map(([k, l]) => (
              <option key={k} value={k}>
                {l}
              </option>
            ))}
          </select>
        </Field>
        {board.kind === "kanban" && (
          <Field
            label="Days Done Cards Stay"
            hint="Cards resolved longer ago leave the board."
          >
            <input
              type="number"
              min={1}
              max={365}
              value={config.doneDays}
              onChange={(e) => set({ doneDays: Number(e.target.value) })}
            />
          </Field>
        )}
        {board.kind === "scrum" && (
          <label className="check">
            <input
              type="checkbox"
              checked={!!config.parallelSprints}
              onChange={(e) => set({ parallelSprints: e.target.checked })}
            />
            Run more than one sprint at once
          </label>
        )}
        {config.swimlane === "query" && (
          <fieldset className="work-fieldset work-wide">
            <legend>Query Swimlanes</legend>
            <p className="help-text">
              Each card goes in the first swimlane whose WQL query it matches;
              the rest go in Everything Else. At most 10.
            </p>
            {(config.lanes ?? []).map((l, i) => (
              <div key={i} className="work-lane-row">
                <Field label={`Swimlane ${i + 1} Name`}>
                  <input
                    value={l.name}
                    maxLength={40}
                    onChange={(e) =>
                      set({
                        lanes: (config.lanes ?? []).map((x, j) =>
                          j === i ? { ...x, name: e.target.value } : x,
                        ),
                      })
                    }
                  />
                </Field>
                <Field label={`Swimlane ${i + 1} Query`}>
                  <input
                    value={l.wql}
                    maxLength={2000}
                    spellCheck={false}
                    onChange={(e) =>
                      set({
                        lanes: (config.lanes ?? []).map((x, j) =>
                          j === i ? { ...x, wql: e.target.value } : x,
                        ),
                      })
                    }
                  />
                </Field>
                <button
                  type="button"
                  onClick={() =>
                    set({
                      lanes: (config.lanes ?? []).filter((_, j) => j !== i),
                    })
                  }
                >
                  Remove Swimlane
                </button>
              </div>
            ))}
            {(config.lanes ?? []).length < 10 && (
              <button
                type="button"
                onClick={() =>
                  set({
                    lanes: [...(config.lanes ?? []), { name: "", wql: "" }],
                  })
                }
              >
                Add Swimlane
              </button>
            )}
          </fieldset>
        )}
        <fieldset className="work-fieldset work-board-checks work-wide">
          <legend>Card Fields</legend>
          {Object.entries(cardFieldLabels).map(([k, l]) => (
            <label key={k} className="check">
              <input
                type="checkbox"
                checked={config.cardFields.includes(k)}
                onChange={(e) =>
                  set({
                    cardFields: e.target.checked
                      ? [...config.cardFields, k]
                      : config.cardFields.filter((x) => x !== k),
                  })
                }
              />
              {l}
            </label>
          ))}
        </fieldset>
        <fieldset className="work-fieldset work-wide">
          <legend>Card Colours</legend>
          <p className="help-text">
            Each card takes the colour of the first WQL query it matches, and
            shows that rule's name. At most 10.
          </p>
          {(config.colours ?? []).map((x, i) => {
            const put = (p: Partial<typeof x>) =>
              set({
                colours: (config.colours ?? []).map((y, j) =>
                  j === i ? { ...y, ...p } : y,
                ),
              });
            return (
              <div key={i} className="work-lane-row">
                <Field label={`Rule ${i + 1} Name`}>
                  <input
                    value={x.name}
                    maxLength={40}
                    onChange={(e) => put({ name: e.target.value })}
                  />
                </Field>
                <Field label={`Rule ${i + 1} Colour`}>
                  <select
                    value={x.colour}
                    onChange={(e) => put({ colour: e.target.value })}
                  >
                    {Object.entries(cardColourLabels).map(([k, l]) => (
                      <option key={k} value={k}>
                        {l}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field label={`Rule ${i + 1} Query`}>
                  <input
                    value={x.wql}
                    maxLength={2000}
                    spellCheck={false}
                    onChange={(e) => put({ wql: e.target.value })}
                  />
                </Field>
                <button
                  type="button"
                  onClick={() =>
                    set({
                      colours: (config.colours ?? []).filter((_, j) => j !== i),
                    })
                  }
                >
                  Remove Rule
                </button>
              </div>
            );
          })}
          {(config.colours ?? []).length < 10 && (
            <button
              type="button"
              onClick={() =>
                set({
                  colours: [
                    ...(config.colours ?? []),
                    {
                      name: priorityLabels[priorities[0]],
                      wql: "priority = " + priorities[0],
                      colour: "red",
                    },
                  ],
                })
              }
            >
              Add Card Colour
            </button>
          )}
        </fieldset>
        <h3 className="work-wide">Issues on the Board</h3>
        <Field
          label="Board Filter"
          hint="A WQL query the cards must also match, such as labels = frontend. Empty shows every card."
        >
          <input
            value={config.filter ?? ""}
            maxLength={2000}
            spellCheck={false}
            onChange={(e) => set({ filter: e.target.value })}
          />
        </Field>
        <Field
          label="Issue Types"
          hint="None chosen shows every type but epics, which group the cards, and sub-tasks, which are listed in their parent's card. Choose those to make cards of them too."
        >
          <select
            multiple
            value={config.typeIds}
            onChange={(e) =>
              set({
                typeIds: Array.from(e.target.selectedOptions, (o) => o.value),
              })
            }
          >
            {types
              .filter((t) => !t.archived)
              .map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
          </select>
        </Field>
        {board.kind === "kanban" && (
          <Field
            label="Backlog Statuses"
            hint="Issues in these statuses stay off the board, in its Backlog tab, until someone moves them to a column."
          >
            <select
              multiple
              value={config.backlog ?? []}
              onChange={(e) => {
                const backlog = Array.from(
                  e.target.selectedOptions,
                  (o) => o.value,
                );
                // A status is in the backlog or in a column, not in both.
                set({
                  backlog,
                  columns: config.columns.map((c) => ({
                    ...c,
                    statusIds: c.statusIds.filter((s) => !backlog.includes(s)),
                  })),
                });
              }}
            >
              {live.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {board.kind === "kanban" && others.length > 0 && (
          <Field
            label="Other Projects"
            hint="Their issues show too, to people who may browse them."
          >
            <select
              multiple
              value={chosen}
              onChange={(e) => {
                const picked = Array.from(
                  e.target.selectedOptions,
                  (o) => o.value,
                );
                // Projects this person cannot see stay as they are.
                const unseen = chosen.filter(
                  (id) => !others.some((p) => p.id === id),
                );
                set({ projectIds: [...unseen, ...picked] });
              }}
            >
              {others.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.key} · {p.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <h3 className="work-wide">Quick Filters</h3>
        {config.quickFilters.map((f, i) => (
          <fieldset key={i} className="work-fieldset work-board-column">
            <legend>Quick Filter {i + 1}</legend>
            <Field label="Filter Name">
              <input
                value={f.name}
                maxLength={40}
                onChange={(e) => setFilter(i, { name: e.target.value })}
              />
            </Field>
            <Field label="Field">
              <select
                value={f.field}
                onChange={(e) => setFilter(i, { field: e.target.value })}
              >
                {Object.entries(filterFieldLabels).map(([k, l]) => (
                  <option key={k} value={k}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Value">
              <input
                value={f.value}
                maxLength={100}
                onChange={(e) => setFilter(i, { value: e.target.value })}
              />
            </Field>
            <button
              type="button"
              onClick={() =>
                set({
                  quickFilters: config.quickFilters.filter((_, n) => n !== i),
                })
              }
            >
              Remove Filter
            </button>
          </fieldset>
        ))}
        <button
          type="button"
          disabled={config.quickFilters.length >= 20}
          onClick={() =>
            set({
              quickFilters: [
                ...config.quickFilters,
                { name: "My Issues", field: "assignee", value: "me" },
              ],
            })
          }
        >
          Add Quick Filter
        </button>
        <label className="check">
          <input
            type="checkbox"
            checked={archived}
            onChange={(e) => setArchived(e.target.checked)}
          />
          Archive This Board
        </label>
      </div>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" onClick={save}>
          Save Board
        </Button>
      </div>
    </Modal>
  );
}
