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
  SectionTitle,
} from "../../components/ui";
import {
  boardApi,
  can,
  cardEstimate,
  estimationLabels,
  issueHash,
  priorityLabels,
  workApi,
  type Board,
  type BoardColumn,
  type BoardConfig,
  type BoardView,
  type Card,
  type CardBadge,
  type IssueType,
  type Project,
  type QuickFilter,
  type Status,
} from "./model";
import { laneOf, passes } from "./board";
import { workPaneLeast } from "../../lib/workpane";
import "./work.css";

const swimlaneLabels: Record<BoardConfig["swimlane"], string> = {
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

/** boardFromHash reads #Work boards?board=<id>. */
function boardFromHash() {
  return (
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("board") ?? ""
  );
}

/** WorkBoards shows a project's issues in columns: a kanban board, or a
 * scrum board's active sprint. Cards move by dragging, by keyboard (Space
 * picks up, arrows move, Space drops) or with each card's Move To menu. */
export default function WorkBoards() {
  const [boards, setBoards] = useState<Board[] | null>(null);
  const [id, setId] = useState(boardFromHash);
  const [view, setView] = useState<BoardView | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState("");
  const [filters, setFilters] = useState<string[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [said, setSaid] = useState("");
  useEffect(() => {
    boardApi
      .list()
      .then((list) => {
        setBoards(list);
        if (!id && list.length) setId(list[0].id);
      })
      .catch((e) => setError(message(e)));
    workApi
      .projects()
      .then(setProjects)
      .catch(() => {});
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
    workApi
      .statuses()
      .then(setStatuses)
      .catch(() => {});
  }, []);
  const load = () =>
    id
      ? boardApi
          .cards(id)
          .then((v) => {
            setView(v);
            setError("");
          })
          .catch((e) => setError(message(e)))
      : Promise.resolve();
  useEffect(() => {
    setView(null);
    setSelected([]);
    setFilters([]);
    void load();
    if (id) history.replaceState(null, "", "#Work boards?board=" + id);
  }, [id]);
  // Other people's moves show within seconds.
  const live = useLive(["api:/work/boards", "api:/work/issues"], load, {
    enabled: !!id,
  });

  // Plugin badges, asked for again only when the cards shown change.
  const [badges, setBadges] = useState<Record<string, CardBadge[]>>({});
  const badgeKeys = (view?.cards ?? [])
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

  const board = view?.board;
  const shown = useMemo(() => {
    if (!view) return [];
    const active = view.board.config.quickFilters.filter((f) =>
      filters.includes(f.name),
    );
    const t = text.trim().toLowerCase();
    return view.cards.filter(
      (c) =>
        active.every((f) => passes(c, f, view.me)) &&
        (!t ||
          c.key.toLowerCase().includes(t) ||
          c.summary.toLowerCase().includes(t)),
    );
  }, [view, filters, text]);

  async function move(c: Card, column: number, before = "", after = "") {
    if (!view) return;
    const target = view.columns[column];
    // Optimistic: the card shows in its new column at once.
    setView({
      ...view,
      cards: view.cards.map((x) =>
        x.id === c.id && !target.statusIds.includes(x.statusId)
          ? { ...x, statusId: target.statusIds[0] }
          : x,
      ),
    });
    try {
      await boardApi.move(view.board.id, {
        issue: c.key,
        column,
        before,
        after,
        revision: c.revision,
      });
      setSaid(`${c.key} moved to ${target.name}.`);
    } catch (e) {
      setError(message(e));
      setSaid(`${c.key} did not move.`);
    }
    void load();
  }

  async function moveSelected(column: number) {
    if (!view) return;
    for (const key of selected) {
      const c = view.cards.find((x) => x.key === key);
      if (c) await move(c, column);
    }
    setSelected([]);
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

  const mayCreateBoards = projects.some((p) => can(p, "administer"));
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Work Boards"
        description="Boards show a project's issues in columns of statuses. A scrum board shows its active sprint; plan sprints in Backlog."
        action={
          mayCreateBoards && (
            <Button className="primary" onClick={() => setCreating(true)}>
              Create Board
            </Button>
          )
        }
      />
      <ErrorBox error={error} />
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
          Boards of projects you may browse show here.
        </Empty>
      ) : (
        <>
          <div className="work-toolbar">
            <Field label="Board">
              <select value={id} onChange={(e) => setId(e.target.value)}>
                {boards.map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.projectKey}: {b.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Filter Cards">
              <input
                type="search"
                value={text}
                maxLength={200}
                placeholder="Key or words"
                onChange={(e) => setText(e.target.value)}
              />
            </Field>
            {board?.canEdit && (
              <button type="button" onClick={() => setEditing(true)}>
                Board Settings
              </button>
            )}
            {board?.kind === "scrum" && (
              <a className="button" href={"#Backlog?board=" + board.id}>
                Open Backlog
              </a>
            )}
            <a
              className="button"
              href={"#Work reports?board=" + (board?.id ?? "")}
            >
              Reports
            </a>
          </div>
          {board && board.config.quickFilters.length > 0 && (
            <div className="work-chips" role="group" aria-label="Quick Filters">
              {board.config.quickFilters.map((f) => (
                <button
                  key={f.name}
                  type="button"
                  aria-pressed={filters.includes(f.name)}
                  className={filters.includes(f.name) ? "primary" : ""}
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
            </div>
          )}
          {view && selected.length > 0 && (
            <div className="work-bulk" role="group" aria-label="Selected Cards">
              <span>{selected.length} selected</span>
              <select
                aria-label="Move Selected To"
                value=""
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
                <button type="button" onClick={() => void removeSelected()}>
                  Remove From Sprint
                </button>
              )}
              <button type="button" onClick={() => setSelected([])}>
                Clear Selection
              </button>
            </div>
          )}
          <p className="sr-only" role="status" aria-live="polite">
            {said}
          </p>
          {!view ? (
            !error && <LoadingPlaceholder label="Loading cards" />
          ) : view.board.kind === "scrum" && !view.sprint ? (
            <Empty
              title="No Active Sprint"
              action={
                <a className="button" href={"#Backlog?board=" + view.board.id}>
                  Plan a Sprint
                </a>
              }
            >
              Start a sprint in Backlog to see its issues here.
            </Empty>
          ) : (
            <BoardGrid
              view={view}
              cards={shown}
              badges={badges}
              types={types}
              projects={projects}
              selected={selected}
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
        </>
      )}
      {creating && (
        <CreateBoard
          projects={projects.filter((p) => can(p, "administer"))}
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

/** BoardGrid draws the columns, in swimlanes when the board has them. */
function BoardGrid({
  view,
  cards,
  badges,
  types,
  projects,
  selected,
  onSelect,
  onMove,
  onCreated,
  onError,
  onSay,
}: {
  view: BoardView;
  cards: Card[];
  badges: Record<string, CardBadge[]>;
  types: IssueType[];
  projects: Project[];
  selected: string[];
  onSelect: (keys: string[]) => void;
  onMove: (c: Card, column: number, before?: string, after?: string) => void;
  onCreated: () => void;
  onError: (e: string) => void;
  onSay: (s: string) => void;
}) {
  const { board } = view;
  const columnOf = (c: Card) =>
    view.columns.findIndex((col) => col.statusIds.includes(c.statusId));
  const lanes = useMemo(() => {
    const out = new Map<string, Card[]>();
    const queries = board.config.lanes ?? [];
    // Query swimlanes keep their own order, Everything Else last.
    if (board.config.swimlane === "query")
      for (const l of queries) out.set(l.name, []);
    for (const c of cards) {
      const lane = laneOf(c, board.config.swimlane, queries);
      out.set(lane, [...(out.get(lane) ?? []), c]);
    }
    if (out.size === 0) out.set("", []);
    return [...out.entries()];
  }, [cards, board.config.swimlane, board.config.lanes]);
  // Keyboard dragging: the picked card and where it would go.
  const [picked, setPicked] = useState<{
    card: Card;
    column: number;
    index: number;
  } | null>(null);
  const [dragging, setDragging] = useState<Card | null>(null);

  function drop(column: number, target: Card[], index: number, c: Card) {
    const rest = target.filter((x) => x.id !== c.id);
    const before = rest[index]?.key ?? "";
    const after = before ? "" : (rest[rest.length - 1]?.key ?? "");
    onMove(c, column, before, after);
  }

  function keyDown(e: React.KeyboardEvent, c: Card, lane: Card[]) {
    const inColumn = (col: number) => lane.filter((x) => columnOf(x) === col);
    if (!picked) {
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
    onSay(`${view.columns[column].name}, position ${index + 1}.`);
  }

  return (
    <div className="work-board" aria-describedby="work-board-help">
      <p id="work-board-help" className="help-text">
        Drag a card, or focus it and press Space, move it with the arrow keys
        and press Space again. Each card's Move To menu does the same.
      </p>
      {lanes.map(([lane, laneCards]) => (
        <section
          key={lane || "all"}
          className="work-lane"
          aria-label={lane || undefined}
        >
          {lane && <h3 className="work-lane-title">{lane}</h3>}
          <div
            className="work-columns"
            // One lane is the board; several share the page's scroll.
            ref={lanes.length === 1 ? workPaneLeast : undefined}
            style={{ "--cols": view.columns.length } as React.CSSProperties}
          >
            {view.columns.map((col, i) => {
              const here = laneCards.filter((c) => columnOf(c) === i);
              return (
                <div
                  key={i}
                  role="group"
                  aria-label={`${col.name}: ${here.length} cards`}
                  className={
                    "work-column" +
                    (picked?.column === i ? " work-column-target" : "")
                  }
                  onDragOver={(e) => dragging && e.preventDefault()}
                  onDrop={(e) => {
                    e.preventDefault();
                    if (dragging) drop(i, here, here.length, dragging);
                    setDragging(null);
                  }}
                >
                  <header className="work-column-head">
                    <h4>{col.name}</h4>
                    <span>
                      {col.count}
                      {col.max > 0 && ` of ${col.max}`}
                    </span>
                    {col.over && <Badge tone="warn">Over Limit</Badge>}
                    {col.under && <Badge tone="warn">Under Minimum</Badge>}
                  </header>
                  <ul className="work-column-cards">
                    {here.map((c, n) => (
                      <li
                        key={c.id}
                        className={
                          "work-board-card" +
                          (picked?.card.id === c.id ? " picked" : "") +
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
                        onDragStart={() => setDragging(c)}
                        onDragEnd={() => setDragging(null)}
                        onDrop={(e) => {
                          e.preventDefault();
                          e.stopPropagation();
                          if (dragging && dragging.id !== c.id)
                            drop(i, here, n, dragging);
                          setDragging(null);
                        }}
                        onKeyDown={(e) => keyDown(e, c, laneCards)}
                        onBlur={() =>
                          picked?.card.id === c.id && setPicked(null)
                        }
                      >
                        <CardBody
                          card={c}
                          badges={badges[c.key]}
                          config={board.config}
                          columns={view.columns}
                          column={i}
                          selected={selected.includes(c.key)}
                          onSelect={(on) =>
                            onSelect(
                              on
                                ? [...selected, c.key]
                                : selected.filter((k) => k !== c.key),
                            )
                          }
                          onMove={(to) => onMove(c, to)}
                        />
                      </li>
                    ))}
                  </ul>
                  {i === 0 && (
                    <InlineCreate
                      view={view}
                      types={types}
                      projects={projects}
                      onCreated={onCreated}
                      onError={onError}
                    />
                  )}
                </div>
              );
            })}
          </div>
        </section>
      ))}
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
  columns,
  column,
  selected,
  onSelect,
  onMove,
}: {
  card: Card;
  badges?: CardBadge[];
  config: BoardConfig;
  columns: BoardColumn[];
  column: number;
  selected: boolean;
  onSelect: (on: boolean) => void;
  onMove: (column: number) => void;
}) {
  const show = (f: string) => config.cardFields.includes(f);
  const estimate = cardEstimate(c, config.estimation);
  return (
    <>
      <div className="work-board-card-top">
        <label className="check">
          <input
            type="checkbox"
            checked={selected}
            onChange={(e) => onSelect(e.target.checked)}
          />
          <span className="sr-only">Select {c.key}</span>
        </label>
        <a className="work-key" href={issueHash(c.key)}>
          {c.key}
        </a>
        {show("type") && <span className="work-muted">{c.typeName}</span>}
      </div>
      <p className="work-board-card-summary">{c.summary}</p>
      <div className="work-board-card-facts">
        {show("priority") && (
          <span>{priorityLabels[c.priority] ?? c.priority}</span>
        )}
        {show("assignee") && <span>{c.assigneeName || "Unassigned"}</span>}
        {show("estimate") && estimate && <span>{estimate}</span>}
        {show("dueDate") && c.dueDate && <span>Due {c.dueDate}</span>}
        {show("epic") && c.epicKey && <span>{c.epicKey}</span>}
        {show("labels") &&
          c.labels.map((l) => (
            <span key={l} className="work-label">
              {l}
            </span>
          ))}
        {(badges ?? []).map((b, i) => (
          <Badge key={b.plugin + i} tone={badgeTone[b.tone]}>
            {b.text}
          </Badge>
        ))}
      </div>
      {columns.length > 1 && (
        <select
          className="work-move-to"
          aria-label={`Move ${c.key} To`}
          value=""
          onChange={(e) =>
            e.target.value !== "" && onMove(Number(e.target.value))
          }
        >
          <option value="">Move To</option>
          {columns.map((col, i) =>
            i === column ? null : (
              <option key={i} value={i}>
                {col.name}
              </option>
            ),
          )}
        </select>
      )}
    </>
  );
}

/** InlineCreate adds an issue to the board's first column (and to the
 * active sprint on a scrum board). */
function InlineCreate({
  view,
  types,
  projects,
  onCreated,
  onError,
}: {
  view: BoardView;
  types: IssueType[];
  projects: Project[];
  onCreated: () => void;
  onError: (e: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [summary, setSummary] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const project = projects.find((p) => p.id === view.board.projectId);
  const type = types.find(
    (t) =>
      t.level === 0 &&
      !t.archived &&
      (project?.issueTypeIds ?? []).includes(t.id) &&
      (view.board.config.typeIds.length === 0 ||
        view.board.config.typeIds.includes(t.id)),
  );
  if (!project || !can(project, "create") || !type) return null;
  async function create() {
    if (!summary.trim() || !type) return;
    try {
      const is = await api<{ key: string }>("/work/issues", "POST", {
        projectId: view.board.projectKey,
        typeId: type.id,
        summary: summary.trim(),
      });
      if (view.sprint && view.board.canPlan)
        await boardApi.sprintIssues(view.sprint.id, { add: [is.key] });
      setSummary("");
      input.current?.focus();
      onCreated();
    } catch (e) {
      onError(message(e));
    }
  }
  return open ? (
    <form
      className="work-inline-create"
      onSubmit={(e) => {
        e.preventDefault();
        void create();
      }}
    >
      <input
        ref={input}
        autoFocus
        aria-label={`Summary of the New ${type.name}`}
        value={summary}
        maxLength={255}
        onChange={(e) => setSummary(e.target.value)}
        onKeyDown={(e) => e.key === "Escape" && setOpen(false)}
      />
      <div className="form-actions">
        <button type="button" onClick={() => setOpen(false)}>
          Cancel
        </button>
        <Button className="primary" onClick={create}>
          Create {type.name}
        </Button>
      </div>
    </form>
  ) : (
    <button
      type="button"
      className="work-inline-open"
      onClick={() => setOpen(true)}
    >
      Create Issue
    </button>
  );
}

function CreateBoard({
  projects,
  onClose,
  onCreated,
}: {
  projects: Project[];
  onClose: () => void;
  onCreated: (b: Board) => void;
}) {
  const [form, setForm] = useState({
    projectId: projects[0]?.key ?? "",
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
        <Field label="Project" required>
          <select
            value={form.projectId}
            onChange={(e) => setForm({ ...form, projectId: e.target.value })}
          >
            {projects.map((p) => (
              <option key={p.id} value={p.key}>
                {p.key}: {p.name}
              </option>
            ))}
          </select>
        </Field>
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
  return (
    <Modal title="Board Settings" onClose={onClose} wide>
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={name}
            maxLength={120}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <h3>Columns</h3>
        <p className="help-text">
          Each column holds one or more statuses. Limits warn when a column
          holds more or fewer cards; they never stop a move. 0 means no limit.
        </p>
        {config.columns.map((c, i) => (
          <fieldset key={i} className="work-step">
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
        {config.swimlane === "query" && (
          <fieldset className="work-fieldset">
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
        <fieldset className="work-step">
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
        <Field label="Issue Types" hint="None chosen shows every type.">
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
        <h3>Quick Filters</h3>
        {config.quickFilters.map((f, i) => (
          <fieldset key={i} className="work-step">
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
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" onClick={save}>
            Save Board
          </Button>
        </div>
      </div>
    </Modal>
  );
}
