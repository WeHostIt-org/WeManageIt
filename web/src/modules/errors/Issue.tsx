// One issue of Errors: how often it happens, an event with its stack trace,
// and what to do about it. Everything an application sent is shown as text.
import { useState } from "react";
import { api, message, type User } from "../../lib/api";
import { formatDate, formatDateTime, formatTime } from "../../lib/datetime";
import { currentEdition, serves } from "../../lib/edition";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import ActionGroup from "../../components/ActionGroup";
import BarChart from "../../components/BarChart";
import { ListState } from "../../components/ListState";
import { Badge, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
} from "../../components/workspace";
import WhatChanged from "../changes/WhatChanged";
import type { Go } from "./Errors";
import {
  asText,
  blocks,
  capital,
  count,
  levelTone,
  routeHash,
  stateText,
  type ErrorEvent,
  type EventRow,
  type Frame,
  type Issue,
  type IssueDetail,
  type IssueList,
  type Route,
  type Share,
} from "./model";

const editionServes = (module: string) => serves(currentEdition(), module);

type Change = {
  status?: string;
  resolvedIn?: string;
  nextRelease?: boolean;
  ignoreHours?: number;
  ignoreEvents?: number;
  assignee?: string;
};

export function IssuePage({
  id,
  route,
  go,
  user,
  manage,
  triage,
  tenant,
  onChanged,
}: {
  id: string;
  route: Route;
  go: Go;
  user: User;
  manage: boolean;
  triage: boolean;
  tenant: boolean;
  onChanged: () => void;
}) {
  const base = "/errors/issues/" + id;
  const read = useList<IssueDetail>(`${base}?days=${route.days}`, {
    isEmpty: () => false,
  });
  const [error, setError] = useState(""),
    [dialog, setDialog] = useState("");
  const x = read.data;
  const run = async (work: () => Promise<unknown>) => {
    try {
      await work();
      setError("");
    } catch (e) {
      setError(message(e));
    }
    onChanged();
    void read.reload();
  };
  const change = (next: Change) =>
    run(() =>
      api(base, "PUT", {
        status: x?.status,
        assignee: x?.assignee,
        resolvedIn: "",
        nextRelease: false,
        ignoreHours: 0,
        ignoreEvents: 0,
        ...next,
        revision: x?.revision,
      }),
    );
  const back = () => go({ issue: "", event: "" });
  const open = x?.status === "unresolved";
  return (
    <>
      <ErrorBox error={error} />
      <ListState read={read} loading="Loading the issue…" empty={null}>
        {x && (
          <>
            <ResourceHeader
              crumbs={[
                { label: "Errors", onClick: back },
                { label: `${x.project} #${x.number}` },
              ]}
              title={x.title}
              kind="Issue"
              meta={
                <>
                  <Badge tone={levelTone(x.level)}>{capital(x.level)}</Badge>{" "}
                  {[x.culprit, stateText(x)].filter(Boolean).join(" · ")}
                  {x.ignoredUntil && ` until ${formatDateTime(x.ignoredUntil)}`}
                </>
              }
              actions={
                triage && (
                  <ActionGroup
                    target={`${x.project} #${x.number}`}
                    variant="header"
                    main={[
                      open
                        ? {
                            label: "Resolve",
                            primary: true,
                            onSelect: () => change({ status: "resolved" }),
                          }
                        : {
                            label: "Reopen",
                            primary: true,
                            onSelect: () => change({ status: "unresolved" }),
                          },
                      {
                        label: "Assign",
                        onSelect: () => setDialog("assign"),
                      },
                    ]}
                    more={[
                      {
                        label: "Resolve in Next Release",
                        onSelect: () =>
                          change({ status: "resolved", nextRelease: true }),
                      },
                      ...(x.lastRelease
                        ? [
                            {
                              label: `Resolve in ${x.lastRelease}`,
                              onSelect: () =>
                                change({
                                  status: "resolved",
                                  resolvedIn: x.lastRelease,
                                }),
                            },
                          ]
                        : []),
                      { label: "Ignore", onSelect: () => setDialog("ignore") },
                      {
                        label: "Merge Issues Into This",
                        onSelect: () => setDialog("merge"),
                      },
                      ...(!tenant &&
                      editionServes("incidents") &&
                      user.role !== "viewer"
                        ? [
                            {
                              label: "Open Incident",
                              onSelect: () => setDialog("incident"),
                            },
                          ]
                        : []),
                      ...(!tenant && editionServes("work")
                        ? [
                            {
                              label: "Create Work Issue",
                              onSelect: () => setDialog("work"),
                            },
                          ]
                        : []),
                      ...(manage
                        ? [
                            {
                              label: "Delete Issue",
                              danger: true,
                              onSelect: async () => {
                                if (
                                  !(await confirmAction({
                                    title: "Delete this issue?",
                                    body: "Its events are deleted with it. If the error happens again, it is a new issue. To stop hearing of it, ignore it instead.",
                                    confirmLabel: "Delete Issue",
                                    danger: true,
                                  }))
                                )
                                  return;
                                try {
                                  await api(base, "DELETE");
                                  onChanged();
                                  back();
                                } catch (e) {
                                  setError(message(e));
                                }
                              },
                            },
                          ]
                        : []),
                    ]}
                  />
                )
              }
            />
            <div className="er-stack">
              <Body x={x} base={base} route={route} go={go} />
              {triage && x.groups.length > 1 && (
                <Groups x={x} base={base} go={go} run={run} />
              )}
            </div>
            {dialog === "assign" && (
              <Assign
                assignee={x.assignee}
                me={user.username}
                onClose={() => setDialog("")}
                onSave={async (assignee) => {
                  await change({ assignee });
                  setDialog("");
                }}
              />
            )}
            {dialog === "ignore" && (
              <Ignore
                onClose={() => setDialog("")}
                onSave={async (body) => {
                  await change({ status: "ignored", ...body });
                  setDialog("");
                }}
              />
            )}
            {dialog === "merge" && (
              <Merge
                x={x}
                onClose={() => setDialog("")}
                onSave={async (issues) => {
                  await api(base + "/merge", "POST", { issues });
                  setDialog("");
                  await run(async () => {});
                }}
              />
            )}
            {dialog === "incident" && (
              <OpenIncident x={x} onClose={() => setDialog("")} />
            )}
            {dialog === "work" && (
              <CreateWork x={x} onClose={() => setDialog("")} />
            )}
          </>
        )}
      </ListState>
    </>
  );
}

function Shares({ title, rows }: { title: string; rows: Share[] }) {
  if (!rows.length) return null;
  const all = rows.reduce((a, b) => a + b.count, 0);
  return (
    <Panel title={title} flush>
      <TableWrap label={title}>
        <table>
          <tbody>
            {rows.map((r) => (
              <tr key={r.value}>
                <th scope="row" className="er-issue">
                  {r.value}
                </th>
                <td>{count(r.count)}</td>
                <td>{Math.round((r.count / all) * 100)}%</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

function Body({
  x,
  base,
  route,
  go,
}: {
  x: IssueDetail;
  base: string;
  route: Route;
  go: Go;
}) {
  const from = Date.parse(x.from);
  const at = (i: number) => new Date(from + i * x.hours * 3_600_000);
  return (
    <div className="er-stack">
      <MetricStrip
        label="Issue"
        items={[
          { label: "Events", value: count(x.events) },
          { label: "Users", value: count(x.users) },
          {
            label: "First Seen",
            value: <Ago at={x.firstAt} />,
            detail: x.firstRelease && `In ${x.firstRelease}`,
          },
          {
            label: "Last Seen",
            value: <Ago at={x.lastAt} />,
            detail: x.lastRelease && `In ${x.lastRelease}`,
          },
          { label: "Assignee", value: x.assignee || "Nobody" },
        ]}
      />
      <Panel title="Events Over Time">
        <BarChart
          label="Events over time"
          categories={x.trend.map((_, i) =>
            x.hours === 1 ? formatTime(at(i)) : formatDate(at(i)),
          )}
          series={[{ label: "Events", values: x.trend }]}
        />
        {x.deployed.length > 0 && (
          <p className="small">
            New in this time:{" "}
            {x.deployed
              .slice(0, 5)
              .map(
                (r) =>
                  `${r.version} (${r.deployedAt ? "deployed" : "first seen"} ${formatDateTime(r.deployedAt ?? r.createdAt)})`,
              )
              .join(", ")}
          </p>
        )}
      </Panel>
      <EventView base={base} id={route.event || "latest"} go={go} />
      <div className="er-panels">
        <Shares title="Environments" rows={x.environments} />
        <Shares title="Releases" rows={x.releases} />
        {x.tags.map((t) => (
          <Shares key={t.name} title={t.name} rows={t.values} />
        ))}
      </div>
      {x.stack && (
        <WhatChanged
          objects={["stack:" + x.stack]}
          at={x.regressedAt ?? x.firstAt}
        />
      )}
      <Events base={base} total={x.events} go={go} />
    </div>
  );
}

const entries = (m?: Record<string, string>) =>
  Object.entries(m ?? {}).sort(([a], [b]) => a.localeCompare(b)) as [
    string,
    string,
  ][];

function Call({ f }: { f: Frame }) {
  const has = !!f.code;
  const first = f.line - (f.before?.length ?? 0);
  const where = (
    <>
      <strong>{f.function || "Unnamed"}</strong>{" "}
      <span className="muted">
        {f.file}:{f.line}
        {f.column ? ":" + f.column : ""}
      </span>
    </>
  );
  if (!has && !entries(f.vars).length) return <li>{where}</li>;
  return (
    <li>
      {where}
      {has && (
        <pre
          className="er-source"
          tabIndex={0}
          aria-label={`Code around line ${f.line} of ${f.file}`}
        >
          {f.before?.map((l, i) => `${first + i}  ${l}\n`)}
          <mark>{`${f.line}  ${f.code}`}</mark>
          {f.after?.map((l, i) => `${f.line + 1 + i}  ${l}\n`)}
        </pre>
      )}
      {entries(f.vars).length > 0 && <Facts items={entries(f.vars)} />}
    </li>
  );
}

function EventView({ base, id, go }: { base: string; id: string; go: Go }) {
  const read = useList<ErrorEvent>(`${base}/events/${id}`, {
    keep: base + "/event",
    isEmpty: () => false,
  });
  const [all, setAll] = useState(false),
    [copied, setCopied] = useState("");
  const e = read.data;
  return (
    <ListState read={read} loading="Loading the event…" empty={null}>
      {e && (
        <Panel
          title={id === "latest" ? "Latest Event" : "Event"}
          meta={formatDateTime(e.at)}
          action={
            <>
              <button
                type="button"
                disabled={!e.older}
                onClick={() => go({ event: e.older })}
              >
                Older
              </button>
              <button
                type="button"
                disabled={!e.newer}
                onClick={() => go({ event: e.newer })}
              >
                Newer
              </button>
            </>
          }
        >
          <div className="er-stack">
            <Facts
              items={[
                ["Release", e.release || undefined],
                ["Environment", e.environment],
                ["Transaction", e.transaction || undefined],
                ["Server", e.server || undefined],
                [
                  "Trace",
                  e.traceId && editionServes("observability") ? (
                    <a
                      href={`#observe/traces/${encodeURIComponent(e.traceId)}`}
                    >
                      {e.traceId}
                    </a>
                  ) : (
                    e.traceId || undefined
                  ),
                ],
                [
                  "Handled",
                  e.exceptions.some((x) => x.handled === false)
                    ? "No, it ended the work it happened in"
                    : undefined,
                ],
                ["Client Library", e.library || undefined],
              ]}
            />
            {e.message && <p className="er-code">{e.message}</p>}
            {e.exceptions.some((x) => x.frames.length > 0) && (
              <div className="er-bar">
                <button
                  type="button"
                  aria-pressed={all}
                  onClick={() => setAll(!all)}
                >
                  Show Library Calls
                </button>
                <button
                  type="button"
                  onClick={() =>
                    navigator.clipboard.writeText(asText(e)).then(
                      () => setCopied("Copied."),
                      () => setCopied("Copying was not allowed."),
                    )
                  }
                >
                  Copy as Text
                </button>
                <span role="status">{copied}</span>
              </div>
            )}
            {[...e.exceptions].reverse().map((x, i) => (
              <section key={i}>
                <h3 className="er-code">
                  {i > 0 && "Caused by "}
                  {[x.type, x.value].filter(Boolean).join(": ")}
                </h3>
                <ol className="er-frames">
                  {blocks(x.frames, all).map((b, n) =>
                    b.own ? (
                      b.frames.map((f, k) => <Call key={`${n}.${k}`} f={f} />)
                    ) : (
                      <li key={n} className="muted small">
                        {b.frames.length === 1
                          ? "1 library call"
                          : `${b.frames.length} library calls`}
                      </li>
                    ),
                  )}
                </ol>
              </section>
            ))}
            {e.crumbs.length > 0 && (
              <section>
                <h3>What Happened Before</h3>
                <TableWrap label="What happened before">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Time</th>
                        <th scope="col">Kind</th>
                        <th scope="col">Message</th>
                      </tr>
                    </thead>
                    <tbody>
                      {[...e.crumbs].reverse().map((c, i) => (
                        <tr key={i}>
                          <td>{c.at ? formatTime(c.at) : "Unknown"}</td>
                          <td>{c.category}</td>
                          <td className="er-issue">
                            {[
                              c.message,
                              ...entries(c.data).map(([k, v]) => `${k}: ${v}`),
                            ]
                              .filter(Boolean)
                              .join(", ")}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              </section>
            )}
            {e.request && (
              <section>
                <h3>Request</h3>
                <Facts
                  items={[
                    ["Address", `${e.request.method} ${e.request.url}`.trim()],
                    ...entries(e.request.headers),
                    ["Sent", e.request.data || undefined],
                  ]}
                />
              </section>
            )}
            {(
              [
                ["User", e.user],
                ["Context", e.contexts],
                ["More Data", e.extra],
              ] as const
            ).map(
              ([title, m]) =>
                entries(m).length > 0 && (
                  <section key={title}>
                    <h3>{title}</h3>
                    <Facts items={entries(m)} />
                  </section>
                ),
            )}
          </div>
        </Panel>
      )}
    </ListState>
  );
}

function Events({ base, total, go }: { base: string; total: number; go: Go }) {
  const read = useList<EventRow[]>(base + "/events");
  return (
    <ListState
      read={read}
      loading="Loading events…"
      empty={<p className="chart-empty">No event of this issue is kept.</p>}
    >
      <Panel
        title="Kept Events"
        meta={`${count(read.data?.length ?? 0)} shown of ${count(total)} that happened`}
        flush
      >
        <TableWrap label="Kept events">
          <table>
            <thead>
              <tr>
                <th scope="col">Time</th>
                <th scope="col">Environment</th>
                <th scope="col">Release</th>
              </tr>
            </thead>
            <tbody>
              {read.data?.map((e) => (
                <tr key={e.id}>
                  <th scope="row">
                    <button
                      type="button"
                      className="link"
                      onClick={() => go({ event: e.id })}
                    >
                      {formatDateTime(e.at)}
                    </button>
                  </th>
                  <td>{e.environment}</td>
                  <td>{e.release || "None"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
    </ListState>
  );
}

function Groups({
  x,
  base,
  go,
  run,
}: {
  x: IssueDetail;
  base: string;
  go: Go;
  run: (work: () => Promise<unknown>) => Promise<void>;
}) {
  return (
    <Panel title="Merged Errors" flush>
      <TableWrap label="Merged errors">
        <table>
          <thead>
            <tr>
              <th scope="col">Error</th>
              <th scope="col">Kept Events</th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {x.groups.map((g) => (
              <tr key={g.hash}>
                <th scope="row" className="er-issue">
                  {g.title}
                </th>
                <td>{count(g.kept)}</td>
                <td>
                  <button
                    type="button"
                    disabled={!g.kept}
                    aria-label={`Split Off ${g.title}`}
                    onClick={() =>
                      run(async () => {
                        const made = await api<Issue>(base + "/split", "POST", {
                          hash: g.hash,
                        });
                        go({ issue: made.id, event: "" }, true);
                      })
                    }
                  >
                    Split Off
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

function Assign({
  assignee,
  me,
  onClose,
  onSave,
}: {
  assignee: string;
  me: string;
  onClose: () => void;
  onSave: (name: string) => Promise<void>;
}) {
  const [name, setName] = useState(assignee || me);
  return (
    <Modal title="Assign Issue" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void onSave(name.trim());
        }}
      >
        <Field label="Username" hint="Who takes care of it. Empty is nobody.">
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Assign
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Ignore({
  onClose,
  onSave,
}: {
  onClose: () => void;
  onSave: (body: Change) => Promise<void>;
}) {
  const [until, setUntil] = useState("ever"),
    [events, setEvents] = useState(100);
  return (
    <Modal title="Ignore Issue" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void onSave(
            until === "events"
              ? { ignoreEvents: events }
              : { ignoreHours: until === "ever" ? 0 : Number(until) },
          );
        }}
      >
        <Field label="Until" hint="Its events still count, without alerts.">
          <select value={until} onChange={(e) => setUntil(e.target.value)}>
            <option value="ever">Someone Reopens It</option>
            <option value="24">Tomorrow</option>
            <option value="168">In a Week</option>
            <option value="720">In 30 Days</option>
            <option value="events">It Happens More Often</option>
          </select>
        </Field>
        {until === "events" && (
          <Field label="Further Events">
            <input
              type="number"
              min={1}
              required
              value={events}
              onChange={(e) => setEvents(Number(e.target.value))}
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Ignore
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Merge({
  x,
  onClose,
  onSave,
}: {
  x: Issue;
  onClose: () => void;
  onSave: (ids: string[]) => Promise<void>;
}) {
  const read = useList<IssueList>(
    `/errors/issues?project=${x.projectId}&status=all&days=90&limit=100`,
    { isEmpty: (l) => l.items.every((i) => i.id === x.id) },
  );
  const [chosen, setChosen] = useState<string[]>([]),
    [error, setError] = useState("");
  return (
    <Modal title="Merge Issues Into This" onClose={onClose} medium>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          try {
            await onSave(chosen);
          } catch (err) {
            setError(message(err));
          }
        }}
      >
        <p>
          The chosen issues become part of “{x.title}”, and so do their later
          events. You can split them off again.
        </p>
        <ListState
          read={read}
          loading="Loading issues…"
          empty={<p>The project has no other issue.</p>}
        >
          <fieldset className="pick-list">
            <legend>Issues</legend>
            {read.data?.items
              .filter((i) => i.id !== x.id)
              .map((i) => (
                <label className="check" key={i.id}>
                  <input
                    type="checkbox"
                    checked={chosen.includes(i.id)}
                    onChange={(e) =>
                      setChosen(
                        e.target.checked
                          ? [...chosen, i.id]
                          : chosen.filter((c) => c !== i.id),
                      )
                    }
                  />
                  #{i.number} {i.title}
                </label>
              ))}
          </fieldset>
        </ListState>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={!chosen.length}>
            Merge
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** about is what an incident or a Work issue says of the error. */
const about = (x: Issue) =>
  [
    `${x.title}`,
    x.culprit && `In ${x.culprit}`,
    `${count(x.events)} events, ${count(x.users)} users. Project ${x.project}, issue #${x.number}.`,
    `${location.origin}/${routeHash({ issue: x.id })}`,
  ]
    .filter(Boolean)
    .join("\n\n");

function OpenIncident({ x, onClose }: { x: Issue; onClose: () => void }) {
  const [severity, setSeverity] = useState(3),
    [made, setMade] = useState(0),
    [error, setError] = useState("");
  return (
    <Modal title="Open Incident" onClose={onClose}>
      {made ? (
        <p role="status">
          <a href={"#incident/" + made}>INC-{made}</a> is open.
        </p>
      ) : (
        <form
          onSubmit={async (e) => {
            e.preventDefault();
            try {
              const r = await api<{ number: number }>("/incidents", "POST", {
                title: x.title.slice(0, 200),
                summary: about(x),
                severity,
              });
              setMade(r.number);
            } catch (err) {
              setError(message(err));
            }
          }}
        >
          <p>
            The incident starts with this error&apos;s name, place and link.
          </p>
          <Field label="Severity">
            <select
              value={severity}
              onChange={(e) => setSeverity(Number(e.target.value))}
            >
              {[1, 2, 3, 4].map((n) => (
                <option key={n} value={n}>
                  Severity {n}
                </option>
              ))}
            </select>
          </Field>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button type="submit" className="primary">
              Open Incident
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

type WorkProject = {
  id: string;
  key: string;
  name: string;
  issueTypeIds: string[];
  can: string[];
};
type WorkType = { id: string; name: string; level: number; archived: boolean };

function CreateWork({ x, onClose }: { x: Issue; onClose: () => void }) {
  const projects = useList<WorkProject[]>("/work/projects", {
    isEmpty: (l) => !l.some((p) => p.can.includes("create")),
  });
  const types = useList<WorkType[]>("/work/issue-types");
  const [chosen, setChosen] = useState(""),
    [made, setMade] = useState(""),
    [error, setError] = useState("");
  const list = (projects.data ?? []).filter((p) => p.can.includes("create"));
  const project = list.find((p) => p.id === chosen) ?? list[0];
  const usable = (types.data ?? []).filter(
    (t) => t.level === 0 && !t.archived && project?.issueTypeIds.includes(t.id),
  );
  const type = usable.find((t) => /bug/i.test(t.name)) ?? usable[0];
  return (
    <Modal title="Create Work Issue" onClose={onClose}>
      {made ? (
        <p role="status">
          <a href={"#work/" + encodeURIComponent(made)}>{made}</a> was created.
        </p>
      ) : (
        <ListState
          read={projects}
          loading="Loading Work projects…"
          empty={<p>There is no Work project you may create issues in.</p>}
        >
          <form
            onSubmit={async (e) => {
              e.preventDefault();
              if (!project || !type) return;
              try {
                const r = await api<{ key: string }>("/work/issues", "POST", {
                  projectId: project.key,
                  typeId: type.id,
                  summary: x.title.slice(0, 200),
                  description: about(x),
                });
                setMade(r.key);
              } catch (err) {
                setError(message(err));
              }
            }}
          >
            <Field
              label="Project"
              hint={type ? `It is created as a ${type.name}.` : undefined}
            >
              <select
                value={project?.id ?? ""}
                onChange={(e) => setChosen(e.target.value)}
              >
                {list.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </Field>
            <ErrorBox error={error} />
            <div className="form-actions">
              <button type="button" onClick={onClose}>
                Cancel
              </button>
              <button type="submit" className="primary" disabled={!type}>
                Create Issue
              </button>
            </div>
          </form>
        </ListState>
      )}
    </Modal>
  );
}
