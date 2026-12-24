import { useEffect, useState, type DragEvent } from "react";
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
  duration,
  estimationLabels,
  issueHash,
  sizeLabels,
  type Backlog as BacklogData,
  type Board,
  type Issue,
  type IssueRow,
  type Project,
  type Sprint,
} from "./model";
import { workHash } from "../../lib/workroute";
import { TabHead } from "./ui";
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
  useEffect(() => {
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
        workHash(project.key, "backlog", { board: id }),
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
    setError("");
    try {
      await f();
      setSaid(done);
    } catch (e) {
      setError(message(e));
    }
    void load();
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
          <a className="work-key" href={issueHash(i.key)}>
            {i.key}
          </a>
          <span className="work-backlog-summary">{i.summary}</span>
          <span className="work-muted">{i.statusName}</span>
          <span className="work-muted">{estimateOf(i, unit)}</span>
          <span className="work-actions">
            <button
              type="button"
              aria-label={`Move ${i.key} Up`}
              disabled={n === 0}
              onClick={() => rank(items, n, -1)}
            >
              Up
            </button>
            <button
              type="button"
              aria-label={`Move ${i.key} Down`}
              disabled={n === items.length - 1}
              onClick={() => rank(items, n, 1)}
            >
              Down
            </button>
            {(data?.versions ?? []).length > 0 && (
              <select
                aria-label={`Add ${i.key} to a Version`}
                value=""
                onChange={(e) => {
                  const [how, to] = e.target.value.split(":");
                  if (to)
                    void act(
                      () => setVersion(i.key, to, how === "add"),
                      how === "add"
                        ? `${i.key} added to the version.`
                        : `${i.key} taken out of the version.`,
                    );
                }}
              >
                <option value="">Version</option>
                {data?.versions.map((v) => (
                  <option
                    key={v.id}
                    value={(version === v.id ? "remove:" : "add:") + v.id}
                  >
                    {version === v.id ? "Take Out of" : "Add to"} {v.name}
                  </option>
                ))}
              </select>
            )}
            {board?.kind === "kanban" && (
              <select
                aria-label={`Move ${i.key} to a Column`}
                value=""
                onChange={(e) =>
                  e.target.value !== "" &&
                  void toColumn(i, Number(e.target.value))
                }
              >
                <option value="">Move To</option>
                {board.config.columns.map((c, x) => (
                  <option key={x} value={x}>
                    {c.name}
                  </option>
                ))}
              </select>
            )}
            <select
              hidden={board?.kind === "kanban" || activeLocked(sprintId)}
              aria-label={`Move ${i.key} To`}
              value=""
              onChange={(e) =>
                e.target.value !== "" &&
                void moveTo(
                  i.key,
                  sprintId,
                  e.target.value === "-" ? "" : e.target.value,
                )
              }
            >
              <option value="">Move To</option>
              {sprintId && <option value="-">Backlog</option>}
              {open
                .filter(
                  (s) =>
                    s.id !== sprintId &&
                    (s.state !== "active" || board?.canPlan),
                )
                .map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
            </select>
          </span>
        </li>
      ))}
    </ol>
  );

  return (
    <div className="work-page">
      <TabHead title="Backlog">
        {board?.canPlan && (
          <Button className="primary" onClick={() => setEditing("new")}>
            Create Sprint
          </Button>
        )}
      </TabHead>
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
          <div className="work-toolbar">
            <Field label="Board">
              <select value={id} onChange={(e) => setId(e.target.value)}>
                {boards.map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Find">
              <input
                type="search"
                value={text}
                maxLength={200}
                placeholder="Key or words"
                onChange={(e) => setText(e.target.value)}
              />
            </Field>
            <span className="work-muted">
              Estimates in {estimationLabels[unit as "points"] ?? unit}
            </span>
          </div>
          {!data ? (
            !error && <LoadingPlaceholder label="Loading the backlog" />
          ) : (
            <div className="work-backlog">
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
                          {s.capacity != null &&
                            ` of ${s.capacity} capacity`} · {total(s.done)} done
                          {over && " · over capacity"}
                        </p>
                        {s.items.length === 0 ? (
                          <p className="help-text">
                            Move issues here from the backlog with their Move To
                            menu.
                          </p>
                        ) : (
                          list(s.items, s.id)
                        )}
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
            ["toImprove", "What To Improve"],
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
