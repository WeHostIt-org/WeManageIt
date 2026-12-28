import { useEffect, useState, type DragEvent, type ReactNode } from "react";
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
import { Panel } from "../../components/workspace";
import {
  boardApi,
  can,
  duration,
  estimationLabels,
  issueHash,
  sizeLabels,
  workApi,
  type Backlog as BacklogData,
  type Board,
  type Issue,
  type IssueRow,
  type IssueType,
  type Project,
  type Sprint,
} from "./model";
import { perPerson } from "./board";
import { InlineCreate } from "./InlineCreate";
import { SplitIssue } from "./SplitIssue";
import { besideNow } from "./panel";
import { workHash } from "../../lib/workroute";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import { EpicMark, PersonMark, PriorityMark, TypeMark } from "./marks";
import { EditCell } from "./IssueGrid";
import { StatusBadge } from "./ui";
import "./work.css";

const pageSize = 100;

function boardFromHash() {
  return (
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("board") ?? ""
  );
}

/** estimateOf is an issue's estimate in a board's unit, as text. */
function estimateOf(
  i: IssueRow & { originalEstimate?: number | null },
  unit: string,
) {
  if (unit === "size") return i.size ? (sizeLabels[i.size] ?? i.size) : "";
  if (unit === "time") return duration(i.originalEstimate ?? null);
  if (unit === "count") return "";
  return i.storyPoints == null ? "" : String(i.storyPoints);
}

const total = (n: number) => Math.round(n * 10) / 10;

/** setVersion puts an issue in a version, or takes it out. */
async function setVersion(key: string, version: string, add: boolean) {
  const path = "/work/issues/" + encodeURIComponent(key);
  const is = await api<Issue>(path);
  const rest = (is.fixVersionIds ?? []).filter((x) => x !== version);
  await api(path, "PUT", {
    revision: is.revision,
    fixVersionIds: add ? [...rest, version] : rest,
  });
}

/** WorkBacklog plans a scrum board's sprints: the ranked backlog, the
 * sprints not closed with their totals against capacity, the epics, and
 * closed sprints with their reports and retrospectives. */
export default function WorkBacklog({ project }: { project: Project }) {
  const [boards, setBoards] = useState<Board[] | null>(null);
  const [id, setId] = useState(boardFromHash);
  const [data, setData] = useState<BacklogData | null>(null);
  const [closed, setClosed] = useState<Sprint[]>([]);
  const [limit, setLimit] = useState(pageSize);
  const [epic, setEpic] = useState("");
  const [version, setVersionShown] = useState("");
  // plan shows the epics and versions beside the lists.
  const [plan, setPlan] = useState(false);
  // The issue being dragged and the sprint it is in; over is where it is.
  const [dragged, setDragged] = useState<{ key: string; from: string } | null>(
    null,
  );
  const [over, setOver] = useState("");
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<Sprint | "new" | null>(null);
  const [completing, setCompleting] = useState<Sprint | null>(null);
  const [retro, setRetro] = useState<Sprint | null>(null);
  const [said, setSaid] = useState("");
  const [types, setTypes] = useState<IssueType[]>([]);
  const [splitting, setSplitting] = useState<{
    row: IssueRow;
    sprintId: string;
  } | null>(null);
  // The chosen issues, and the sprint each is in ("" is the backlog).
  const [chosen, setChosen] = useState<Record<string, string>>({});
  useEffect(() => setChosen({}), [id]);
  useEffect(() => {
    workApi
      .types()
      .then(setTypes)
      .catch(() => {});
    boardApi
      .list()
      .then((list) => {
        const scrum = list.filter(
          (b) =>
            b.projectKey === project.key &&
            (b.kind === "scrum" || (b.config.backlog ?? []).length > 0),
        );
        setBoards(scrum);
        if (!scrum.some((b) => b.id === id)) setId(scrum[0]?.id ?? "");
      })
      .catch((e) => setError(message(e)));
  }, []);
  const board = boards?.find((b) => b.id === id);
  const load = () =>
    id
      ? Promise.all([
          boardApi.backlog(id, { limit, epic, version, q: text }),
          boards?.find((b) => b.id === id)?.kind === "kanban"
            ? Promise.resolve([])
            : boardApi.sprints(id, "closed"),
        ])
          .then(([d, c]) => {
            setData(d);
            setClosed(c);
            setError("");
          })
          .catch((e) => setError(message(e)))
      : Promise.resolve();
  useEffect(() => {
    void load();
    if (id)
      history.replaceState(
        null,
        "",
        workHash(project.key, "backlog", { board: id, ...besideNow() }),
      );
  }, [id, limit, epic, version, text]);
  const live = useLive(
    ["api:/work/boards", "api:/work/sprints", "api:/work/issues"],
    load,
    {
      enabled: !!id,
    },
  );

  async function act(f: () => Promise<unknown>, done: string) {
    let refused = "";
    try {
      await f();
      setSaid(done);
    } catch (e) {
      refused = message(e);
    }
    // Loading clears the error, so what was refused is said after it.
    await load();
    if (refused) setError(refused);
  }
  const rank = (list: IssueRow[], i: number, dir: -1 | 1) => {
    const other = list[i + dir];
    if (!other) return;
    void act(
      () =>
        boardApi.rank(
          list[i].key,
          dir < 0 ? { before: other.key } : { after: other.key },
        ),
      `${list[i].key} moved ${dir < 0 ? "up" : "down"}.`,
    );
  };
  const moveTo = (key: string, from: string, to: string) =>
    act(async () => {
      if (to) await boardApi.sprintIssues(to, { add: [key] });
      else if (from) await boardApi.sprintIssues(from, { remove: [key] });
    }, `${key} moved.`);

  const keys = Object.keys(chosen);
  /** moveChosen moves the chosen issues to a sprint, or to the backlog. */
  const moveChosen = (to: string) =>
    act(async () => {
      if (to)
        await boardApi.sprintIssues(to, {
          add: keys.filter((k) => chosen[k] !== to),
        });
      else
        for (const from of new Set(Object.values(chosen).filter(Boolean)))
          await boardApi.sprintIssues(from, {
            remove: keys.filter((k) => chosen[k] === from),
          });
      setChosen({});
    }, `${keys.length} issues moved.`);

  /** toEnd ranks an issue before the first or after the last one shown. */
  const toEnd = (list: IssueRow[], i: number, top: boolean) =>
    act(
      () =>
        boardApi.rank(
          list[i].key,
          top ? { before: list[0].key } : { after: list[list.length - 1].key },
        ),
      `${list[i].key} moved to the ${top ? "top" : "bottom"}.`,
    );

  const toColumn = (i: IssueRow, column: number) =>
    act(
      () =>
        boardApi.move(id, { issue: i.key, column, revision: i.revision ?? 0 }),
      `${i.key} moved to ${board?.config.columns[column].name}.`,
    );
  /** zone lets the dragged issue be dropped on a sprint, the backlog or a
   * version; the menus beside each issue do the same. */
  const zone = (name: string, drop: (key: string, from: string) => void) => ({
    className: over === name ? "work-drop" : undefined,
    onDragOver: (e: DragEvent) => {
      if (!dragged) return;
      e.preventDefault();
      setOver(name);
    },
    onDragLeave: (e: DragEvent) =>
      !e.currentTarget.contains(e.relatedTarget as Node) && setOver(""),
    onDrop: (e: DragEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (dragged) drop(dragged.key, dragged.from);
      setDragged(null);
      setOver("");
    },
  });

  const unit = data?.unit ?? "points";
  const open = data?.sprints ?? [];
  // Changing an active sprint's scope needs Manage Sprints.
  const activeLocked = (sprintId: string) =>
    !board?.canPlan &&
    open.some((s) => s.id === sprintId && s.state === "active");
  const epicOf = new Map((data?.epics ?? []).map((e) => [e.id, e.summary]));
  /** actionsOf is what dragging does, as an issue's menu. */
  const actionsOf = (
    i: IssueRow,
    items: IssueRow[],
    n: number,
    sprintId: string,
  ): RowAction[] => [
    {
      label: "Move to Top",
      disabled: n === 0,
      reason: n === 0 ? "It is first." : undefined,
      onSelect: () => toEnd(items, n, true),
    },
    {
      label: "Move Up",
      disabled: n === 0,
      reason: n === 0 ? "It is first." : undefined,
      onSelect: () => rank(items, n, -1),
    },
    {
      label: "Move Down",
      disabled: n === items.length - 1,
      reason: n === items.length - 1 ? "It is last." : undefined,
      onSelect: () => rank(items, n, 1),
    },
    // A list that shows only its start has no bottom to move to.
    ...(sprintId || (data?.backlog.total ?? 0) <= items.length
      ? [
          {
            label: "Move to Bottom",
            disabled: n === items.length - 1,
            reason: n === items.length - 1 ? "It is last." : undefined,
            onSelect: () => toEnd(items, n, false),
          },
        ]
      : []),
    ...(board?.kind === "kanban"
      ? board.config.columns.map((c, x) => ({
          label: "Move to " + c.name,
          onSelect: () => toColumn(i, x),
        }))
      : activeLocked(sprintId)
        ? []
        : [
            ...(sprintId
              ? [
                  {
                    label: "Move to Backlog",
                    onSelect: () => moveTo(i.key, sprintId, ""),
                  },
                ]
              : []),
            ...open
              .filter(
                (s) =>
                  s.id !== sprintId && (s.state !== "active" || board?.canPlan),
              )
              .map((s) => ({
                label: "Move to " + s.name,
                onSelect: () => moveTo(i.key, sprintId, s.id),
              })),
          ]),
    ...(can(project, "create") && !activeLocked(sprintId)
      ? [
          {
            label: "Split Issue",
            onSelect: () => setSplitting({ row: i, sprintId }),
          },
        ]
      : []),
    ...(data?.versions ?? []).map((v) => ({
      label: `${version === v.id ? "Take Out of" : "Add to"} ${v.name}`,
      onSelect: () =>
        act(
          () => setVersion(i.key, v.id, version !== v.id),
          version === v.id
            ? `${i.key} taken out of the version.`
            : `${i.key} added to the version.`,
        ),
    })),
  ];
  /** cell is a value that is changed where it stands. */
  const cell = (row: IssueRow, column: string, shown: ReactNode) =>
    can(
      project,
      column === "due" || column === "start"
        ? "schedule"
        : column === "assignee"
          ? "assign"
          : column === "status"
            ? "transition"
            : "edit_fields",
    ) ? (
      <EditCell
        row={row}
        column={column}
        onError={setError}
        onChanged={() => void load()}
      >
        {shown}
      </EditCell>
    ) : (
      shown
    );
  const list = (items: IssueRow[], sprintId: string) => (
    <ol className="work-backlog-list">
      {items.map((i, n) => (
        <li
          key={i.id}
          draggable={!activeLocked(sprintId)}
          onDragStart={(e) => {
            // Firefox drags nothing without data.
            e.dataTransfer.setData("text/plain", i.key);
            e.dataTransfer.effectAllowed = "move";
            setDragged({ key: i.key, from: sprintId });
          }}
          onDragEnd={() => {
            setDragged(null);
            setOver("");
          }}
          {...zone("issue " + i.key, (key, from) => {
            if (key === i.key) return;
            void act(async () => {
              if (from !== sprintId) {
                if (sprintId)
                  await boardApi.sprintIssues(sprintId, { add: [key] });
                else await boardApi.sprintIssues(from, { remove: [key] });
              }
              await boardApi.rank(key, { before: i.key });
            }, `${key} moved before ${i.key}.`);
          })}
        >
          {board?.kind !== "kanban" && !activeLocked(sprintId) && (
            <label className="check">
              <input
                type="checkbox"
                checked={i.key in chosen}
                onChange={(e) =>
                  setChosen((c) => {
                    const { [i.key]: _, ...rest } = c;
                    return e.target.checked
                      ? { ...rest, [i.key]: sprintId }
                      : rest;
                  })
                }
              />
              <span className="sr-only">Select {i.key}</span>
            </label>
          )}
          <TypeMark icon={i.typeIcon} name={i.typeName} />
          <a className="work-key" href={issueHash(i.key)}>
            {i.key}
          </a>
          <span className="work-backlog-summary">
            {i.summary}
            {i.flagged && <Badge tone="warn">Flagged</Badge>}
          </span>
          {epicOf.has(i.parentId) && (
            <span className="work-backlog-epic">
              <EpicMark id={i.parentId} name={epicOf.get(i.parentId)!} />
            </span>
          )}
          {cell(i, "status", <StatusBadge row={i} />)}
          {estimateOf(i, unit) && (
            <span className="work-points" title="Estimate">
              {estimateOf(i, unit)}
            </span>
          )}
          {cell(i, "priority", <PriorityMark priority={i.priority} />)}
          {cell(
            i,
            "assignee",
            <PersonMark id={i.assigneeId} name={i.assigneeName} />,
          )}
          <RowMenu label={i.key} actions={actionsOf(i, items, n, sprintId)} />
        </li>
      ))}
    </ol>
  );

  const adder = (where: string, sprintId: string) => (
    <InlineCreate
      project={project}
      types={types}
      typeIds={board?.config.typeIds ?? []}
      where={where}
      place={
        sprintId
          ? (is) => boardApi.sprintIssues(sprintId, { add: [is.key] })
          : undefined
      }
      onCreated={() => {
        setSaid("Issue created.");
        return load();
      }}
      onError={(e) => setError(message(e))}
    />
  );

  return (
    <div className="work-page">
      <h2 className="sr-only">Backlog</h2>
      <ErrorBox error={error} />
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <p className="sr-only" role="status" aria-live="polite">
        {said}
      </p>
      {!boards ? (
        !error && <LoadingPlaceholder label="Loading boards" />
      ) : boards.length === 0 ? (
        <Empty
          title="No Backlog Yet"
          action={
            <a className="button" href={workHash(project.key, "board")}>
              Open Board
            </a>
          }
        >
          Create a scrum board in this project's Board tab, or choose Backlog
          Statuses in a kanban board's settings.
        </Empty>
      ) : (
        <>
          <div className="work-bar">
            <input
              type="search"
              aria-label="Search Backlog"
              value={text}
              maxLength={200}
              placeholder="Search Backlog"
              onChange={(e) => setText(e.target.value)}
            />
            {(data?.epics.length ?? 0) > 0 && (
              <select
                aria-label="Epic"
                value={epic}
                onChange={(e) => setEpic(e.target.value)}
              >
                <option value="">All Epics</option>
                {data?.epics.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.summary}
                  </option>
                ))}
              </select>
            )}
            <button
              type="button"
              className="work-toggle"
              aria-pressed={plan}
              onClick={() => setPlan(!plan)}
            >
              Epics and Versions
            </button>
            <div className="work-bar-end">
              {boards.length > 1 && (
                <select
                  aria-label="Board"
                  value={id}
                  onChange={(e) => setId(e.target.value)}
                >
                  {boards.map((b) => (
                    <option key={b.id} value={b.id}>
                      {b.name}
                    </option>
                  ))}
                </select>
              )}
              {board?.canPlan && (
                <Button onClick={() => setEditing("new")}>Create Sprint</Button>
              )}
            </div>
          </div>
          {keys.length > 0 && (
            <div
              className="work-bulk"
              role="group"
              aria-label="Selected Issues"
            >
              <span>{keys.length} selected</span>
              <select
                aria-label="Move Selected To"
                value=""
                onChange={(e) =>
                  e.target.value &&
                  void moveChosen(e.target.value === "-" ? "" : e.target.value)
                }
              >
                <option value="">Move Selected To</option>
                {Object.values(chosen).some(Boolean) && (
                  <option value="-">Backlog</option>
                )}
                {open
                  .filter((s) => !activeLocked(s.id))
                  .map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
              </select>
              <button type="button" onClick={() => setChosen({})}>
                Clear Selection
              </button>
            </div>
          )}
          {!data ? (
            !error && <LoadingPlaceholder label="Loading the backlog" />
          ) : (
            <div className="work-backlog" data-plan={plan || undefined}>
              <div className="work-backlog-main">
                {open.map((s) => {
                  const over = s.capacity != null && s.estimate > s.capacity;
                  return (
                    <div
                      key={s.id}
                      {...zone("sprint " + s.id, (key, from) => {
                        if (
                          from !== s.id &&
                          !activeLocked(s.id) &&
                          !activeLocked(from)
                        )
                          void moveTo(key, from, s.id);
                      })}
                    >
                      <Panel
                        title={s.name}
                        meta={
                          <>
                            <Badge
                              tone={s.state === "active" ? "good" : "neutral"}
                            >
                              {s.state === "active" ? "Active" : "Future"}
                            </Badge>{" "}
                            {s.startsOn && `${s.startsOn} to ${s.endsOn ?? ""}`}
                          </>
                        }
                        action={
                          board?.canPlan && (
                            <span className="work-actions">
                              <button
                                type="button"
                                onClick={() => setEditing(s)}
                              >
                                Edit Sprint
                              </button>
                              {s.state === "future" && (
                                <Button
                                  disabled={
                                    !board?.config.parallelSprints &&
                                    open.some((x) => x.state === "active")
                                  }
                                  onClick={() =>
                                    act(
                                      () =>
                                        api(
                                          `/work/sprints/${s.id}/start`,
                                          "POST",
                                          {
                                            version: s.version,
                                          },
                                        ),
                                      `${s.name} started.`,
                                    )
                                  }
                                >
                                  Start Sprint
                                </Button>
                              )}
                              {s.state === "active" && (
                                <Button onClick={() => setCompleting(s)}>
                                  Complete Sprint
                                </Button>
                              )}
                            </span>
                          )
                        }
                      >
                        {s.goal && <p>Goal: {s.goal}</p>}
                        <p className={over ? "work-warning" : "work-muted"}>
                          {s.issues} issues · {total(s.estimate)} estimated
                          {unit !== "points" &&
                            ` (${estimationLabels[unit as "points"] ?? unit})`}
                          {s.capacity != null && ` of ${s.capacity} capacity`} ·{" "}
                          {total(s.done)} done
                          {over && " · over capacity"}
                        </p>
                        {s.items.length > 0 && unit !== "size" && (
                          <WorkPerPerson items={s.items} unit={unit} />
                        )}
                        {s.items.length === 0 ? (
                          <p className="help-text">
                            Drag issues here, or choose Move to {s.name} in an
                            issue's menu.
                          </p>
                        ) : (
                          list(s.items, s.id)
                        )}
                        {!activeLocked(s.id) && adder(s.name, s.id)}
                      </Panel>
                    </div>
                  );
                })}
                <div
                  {...zone("backlog", (key, from) => {
                    if (from && !activeLocked(from)) void moveTo(key, from, "");
                  })}
                >
                  <Panel title="Backlog" meta={`${data.backlog.total} issues`}>
                    {data.backlog.items.length === 0 ? (
                      <p className="muted">Nothing waits in the backlog.</p>
                    ) : (
                      list(data.backlog.items, "")
                    )}
                    {board?.kind !== "kanban" && adder("Backlog", "")}
                    {data.backlog.total > data.backlog.items.length && (
                      <button
                        type="button"
                        disabled={limit >= 500}
                        onClick={() =>
                          setLimit(Math.min(500, limit + pageSize))
                        }
                      >
                        Show More
                      </button>
                    )}
                  </Panel>
                </div>
                {closed.length > 0 && (
                  <Panel title="Closed Sprints">
                    <ul className="work-backlog-list">
                      {closed.map((s) => (
                        <li key={s.id}>
                          <strong>{s.name}</strong>
                          <span className="work-muted">
                            {s.report
                              ? `${total(s.report.completed)} of ${total(s.report.committed + s.report.added - s.report.removed)} done`
                              : ""}
                          </span>
                          <span className="work-actions">
                            <button type="button" onClick={() => setRetro(s)}>
                              Retrospective
                            </button>
                            <a
                              className="button"
                              href={workHash(project.key, "reports", {
                                board: id,
                                kind: "sprint",
                                sprint: s.id,
                              })}
                            >
                              Sprint Report
                            </a>
                          </span>
                        </li>
                      ))}
                    </ul>
                  </Panel>
                )}
              </div>
              {plan && (
                <div className="work-backlog-epics">
                  <Panel title="Epics">
                    {data.epics.length === 0 ? (
                      <p className="muted">No open epics.</p>
                    ) : (
                      <ul className="work-backlog-list">
                        <li>
                          <button
                            type="button"
                            aria-pressed={epic === ""}
                            onClick={() => setEpic("")}
                          >
                            All Issues
                          </button>
                        </li>
                        {data.epics.map((e) => (
                          <li key={e.id}>
                            <button
                              type="button"
                              aria-pressed={epic === e.id}
                              onClick={() => setEpic(epic === e.id ? "" : e.id)}
                            >
                              {e.key} {e.summary}
                            </button>
                            <span className="work-muted">
                              {e.done} of {e.open + e.done} done
                            </span>
                          </li>
                        ))}
                      </ul>
                    )}
                  </Panel>
                  <Panel title="Versions">
                    {data.versions.length === 0 ? (
                      <p className="muted">No unreleased versions.</p>
                    ) : (
                      <ul className="work-backlog-list">
                        {data.versions.map((v) => (
                          <li
                            key={v.id}
                            {...zone("version " + v.id, (key) => {
                              void act(
                                () => setVersion(key, v.id, true),
                                `${key} added to ${v.name}.`,
                              );
                            })}
                          >
                            <button
                              type="button"
                              aria-pressed={version === v.id}
                              onClick={() =>
                                setVersionShown(version === v.id ? "" : v.id)
                              }
                            >
                              {v.name}
                            </button>
                            <span className="work-muted">
                              {v.releaseDate && `${v.releaseDate} · `}
                              {v.done} of {v.open + v.done} done
                            </span>
                          </li>
                        ))}
                      </ul>
                    )}
                  </Panel>
                </div>
              )}
            </div>
          )}
        </>
      )}
      {editing && board && (
        <SprintForm
          board={board}
          sprint={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {splitting && (
        <SplitIssue
          {...splitting}
          onClose={() => {
            setSplitting(null);
            void load();
          }}
          onDone={(made) => {
            setSplitting(null);
            setSaid(`Created ${made.join(", ")}.`);
            void load();
          }}
        />
      )}
      {completing && (
        <CompleteSprint
          sprint={completing}
          future={open.filter((s) => s.state === "future")}
          onClose={() => setCompleting(null)}
          onDone={() => {
            setCompleting(null);
            setSaid(`${completing.name} completed.`);
            void load();
          }}
        />
      )}
      {retro && (
        <RetroForm
          sprint={retro}
          onClose={() => setRetro(null)}
          onSaved={() => {
            setRetro(null);
            void load();
          }}
        />
      )}
    </div>
  );
}

/** WorkPerPerson is who has how much of a sprint, most first. */
function WorkPerPerson({ items, unit }: { items: IssueRow[]; unit: string }) {
  const people = perPerson(items, unit);
  const say = (n: number) =>
    unit === "count" ? "" : unit === "time" ? duration(n) || "0m" : total(n);
  return (
    <details className="work-per-person">
      <summary>Work per Person</summary>
      <ul className="work-lines">
        {people.map((p) => (
          <li key={p.id}>
            <span className="work-who work-line-main">
              <span className="work-who">
                <PersonMark id={p.id} name={p.name} />
                <span aria-hidden="true">{p.name || "Unassigned"}</span>
              </span>
            </span>
            <span className="work-muted">
              {p.issues} {p.issues === 1 ? "issue" : "issues"}
              {unit !== "count" && ` · ${say(p.estimate)} estimated`}
            </span>
          </li>
        ))}
      </ul>
    </details>
  );
}

function SprintForm({
  board,
  sprint,
  onClose,
  onSaved,
}: {
  board: Board;
  sprint: Sprint | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState({
    name: sprint?.name ?? "",
    goal: sprint?.goal ?? "",
    startsOn: sprint?.startsOn ?? "",
    endsOn: sprint?.endsOn ?? "",
    capacity: sprint?.capacity == null ? "" : String(sprint.capacity),
  });
  const [error, setError] = useState("");
  async function save() {
    setError("");
    const body = {
      name: form.name,
      goal: form.goal,
      startsOn: form.startsOn,
      endsOn: form.endsOn,
      capacity: form.capacity === "" ? null : Number(form.capacity),
      version: sprint?.version ?? 0,
    };
    try {
      if (sprint) await api(`/work/sprints/${sprint.id}`, "PUT", body);
      else await api(`/work/boards/${board.id}/sprints`, "POST", body);
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={sprint ? "Edit Sprint" : "Create Sprint"} onClose={onClose}>
      <div className="work-form">
        <Field label="Name" required>
          <input
            value={form.name}
            maxLength={120}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Sprint Goal">
          <textarea
            rows={2}
            value={form.goal}
            maxLength={1000}
            onChange={(e) => setForm({ ...form, goal: e.target.value })}
          />
        </Field>
        <Field label="Starts">
          <input
            type="date"
            value={form.startsOn}
            onChange={(e) => setForm({ ...form, startsOn: e.target.value })}
          />
        </Field>
        <Field label="Ends">
          <input
            type="date"
            value={form.endsOn}
            onChange={(e) => setForm({ ...form, endsOn: e.target.value })}
          />
        </Field>
        <Field
          label="Capacity"
          hint="In the board's estimation; planning warns past it."
        >
          <input
            inputMode="decimal"
            value={form.capacity}
            maxLength={8}
            onChange={(e) => setForm({ ...form, capacity: e.target.value })}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" onClick={save}>
            {sprint ? "Save Sprint" : "Create Sprint"}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function CompleteSprint({
  sprint,
  future,
  onClose,
  onDone,
}: {
  sprint: Sprint;
  future: Sprint[];
  onClose: () => void;
  onDone: () => void;
}) {
  const [carryTo, setCarryTo] = useState("backlog");
  const [error, setError] = useState("");
  const left = sprint.issues;
  async function complete() {
    setError("");
    try {
      await api(`/work/sprints/${sprint.id}/complete`, "POST", {
        carryTo,
        version: sprint.version,
      });
      onDone();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={`Complete ${sprint.name}`} onClose={onClose}>
      <div className="work-form">
        <p>
          {total(sprint.done)} of {total(sprint.estimate)} done across {left}{" "}
          issues. Issues not done move to:
        </p>
        <Field label="Issues Not Done Go To">
          <select value={carryTo} onChange={(e) => setCarryTo(e.target.value)}>
            <option value="backlog">The Backlog</option>
            <option value="new">A New Sprint</option>
            {future.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" onClick={complete}>
            Complete Sprint
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function RetroForm({
  sprint,
  onClose,
  onSaved,
}: {
  sprint: Sprint;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState({
    wentWell: sprint.retro.wentWell,
    toImprove: sprint.retro.toImprove,
    actions: sprint.retro.actions,
  });
  const [error, setError] = useState("");
  async function save() {
    setError("");
    try {
      await api(`/work/sprints/${sprint.id}/retro`, "PUT", {
        ...form,
        version: sprint.version,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  const rep = sprint.report;
  return (
    <Modal title={`Retrospective: ${sprint.name}`} onClose={onClose} wide>
      <div className="work-form">
        {rep && (
          <p className="work-muted">
            Committed {total(rep.committed)}, added {total(rep.added)}, removed{" "}
            {total(rep.removed)}, completed {total(rep.completed)}.
          </p>
        )}
        {(
          [
            ["wentWell", "What Went Well"],
            ["toImprove", "What to Improve"],
            ["actions", "Actions"],
          ] as const
        ).map(([k, l]) => (
          <Field key={k} label={l}>
            <textarea
              rows={4}
              maxLength={20000}
              value={form[k]}
              onChange={(e) => setForm({ ...form, [k]: e.target.value })}
            />
          </Field>
        ))}
        {sprint.retro.updatedBy && (
          <p className="help-text">Last changed by {sprint.retro.updatedBy}.</p>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button className="primary" onClick={save}>
            Save Retrospective
          </Button>
        </div>
      </div>
    </Modal>
  );
}
