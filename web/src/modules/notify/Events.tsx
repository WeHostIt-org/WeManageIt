import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useRef, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { useGrouping } from "../../lib/grouping";
import { useList } from "../../lib/liststate";
import {
  GroupSwitch,
  GroupToggle,
  many,
  toggled,
} from "../../components/Grouped";
import { ListState, ReadStatus } from "../../components/ListState";
import { ErrorBox, TableWrap } from "../../components/ui";
import { Pager } from "../resources/Resources";
import {
  Facts,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { eventStatus, type NotifyEvent } from "./Notifications";
import {
  attempts,
  decisionTone,
  eventState,
  incidentNumber,
  flowExecution,
  deliveryState,
  kindLabel,
  levels,
  runState,
  stepLabel,
  traceParts,
  when,
  type ChannelDelivery,
  type EventCount,
  type Run,
  type RouteTrace,
  type TraceEntry,
  type TraceSend,
} from "./routesModel";
import "./notify.css";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";

// Events (docs/NOTIFICATIONS.md#events): every event from every source,
// with what the routes did with it, as approved in the N7 mockups.
// #Notification%20events?event=<id>&tab=<tab> opens an event.

type EventPage = {
  events: NotifyEvent[];
  nextBefore: number;
  counts: Record<string, EventCount>;
};
type EventDetail = NotifyEvent & {
  runs: Run[];
  deliveries: ChannelDelivery[];
  unmatched: RouteTrace[];
};
type SourceName = { id: string; name: string };

const pageHash = "#" + encodeURIComponent("Notification events");
function eventFromHash() {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return {
    event: q.get("event") ?? "",
    tab: q.get("tab") ?? "",
    digest: q.get("digest") ?? "",
  };
}
export function eventHref(id: number | string, tab = "") {
  return `${pageHash}?event=${id}${tab ? "&tab=" + tab : ""}`;
}
const clock = (at: string) => when(at);

export function Events({ user }: { user: User }) {
  const [route, setRoute] = useState(eventFromHash);
  useEffect(() => {
    const on = () => setRoute(eventFromHash());
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  if (route.event)
    return (
      <EventView
        key={route.event}
        id={route.event}
        tab={route.tab}
        user={user}
      />
    );
  return <EventList key={route.digest} digest={route.digest} user={user} />;
}

// ---- list ------------------------------------------------------------------

// digest, from #Notification events?digest=<id> (a digest message's
// link), lists just the events one digest listed, never grouped.
function EventList({ digest, user }: { digest: string; user: User }) {
  const [choice, setChoice] = useGrouping("events", user.id);
  const grouped = choice && !digest;
  const [page, setPage] = useState<EventPage | null>(null),
    [sources, setSources] = useState<SourceName[]>([]),
    [typeText, setTypeText] = useState(""),
    [type, setType] = useState(""),
    [source, setSource] = useState(""),
    [level, setLevel] = useState(""),
    [more, setMore] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    api<SourceName[]>("/notify/sources")
      .then(setSources)
      .catch(() => setSources([]));
  }, []);
  // The type filter applies once typing pauses.
  useEffect(() => {
    const t = setTimeout(() => setType(typeText.trim()), 400);
    return () => clearTimeout(t);
  }, [typeText]);
  const query = (before = 0) => {
    const q = new URLSearchParams();
    if (type) q.set("type", type);
    if (source) q.set("source", source);
    if (level) q.set("severity", level);
    if (digest) q.set("digest", digest);
    if (before) q.set("before", String(before));
    const s = q.toString();
    return "/notify/events" + (s ? "?" + s : "");
  };
  useEffect(() => {
    if (grouped) return;
    let live = true;
    setPage(null);
    // Refreshing keeps the newest page current; older pages stay as loaded.
    const load = async () => {
      try {
        const p = await api<EventPage>(query());
        if (!live) return;
        setPage((cur) =>
          cur && cur.events.length > p.events.length
            ? {
                ...cur,
                events: [
                  ...p.events,
                  ...cur.events.filter(
                    (e) => !p.events.some((x) => x.id === e.id),
                  ),
                ],
                counts: { ...cur.counts, ...p.counts },
              }
            : p,
        );
        setError("");
      } catch (e) {
        if (live) setError(message(e));
      }
    };
    void load();
    const stopTimer = poll(load, 15000);
    return () => {
      live = false;
      stopTimer();
    };
  }, [type, source, level, grouped]);
  async function older() {
    if (!page?.nextBefore) return;
    setMore(true);
    try {
      const p = await api<EventPage>(query(page.nextBefore));
      setPage({
        events: [...page.events, ...p.events],
        nextBefore: p.nextBefore,
        counts: { ...page.counts, ...p.counts },
      });
    } catch (e) {
      setError(message(e));
    } finally {
      setMore(false);
    }
  }
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader title="Events" />
      <ErrorBox error={error} />
      {digest && (
        <p className="muted" role="status">
          Showing the events one digest listed.{" "}
          <a href={pageHash}>Show All Events</a>
        </p>
      )}
      <div className="toolbar notify-filters">
        <label>
          Event Type{" "}
          <input
            type="search"
            placeholder="Such as gitlab.*"
            value={typeText}
            onChange={(e) => setTypeText(e.target.value)}
          />
        </label>
        <label>
          Source{" "}
          <select value={source} onChange={(e) => setSource(e.target.value)}>
            <option value="">All</option>
            {sources.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          Level{" "}
          <select value={level} onChange={(e) => setLevel(e.target.value)}>
            <option value="">All</option>
            {levels.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        </label>
        {!digest && <GroupSwitch on={choice} onChange={setChoice} />}
      </div>
      <Panel title="Events" flush>
        {grouped ? (
          <EventGroups
            key={[type, source, level].join(" ")}
            type={type}
            source={source}
            level={level}
          />
        ) : !page ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : page.events.length === 0 ? (
          <p className="notify-pad">
            {type || source || level
              ? "No events match the filters."
              : "No events yet."}
          </p>
        ) : (
          <>
            <TableWrap>
              <table className="notify-table notify-rows" aria-label="Events">
                <thead>
                  <tr>
                    <th>When</th>
                    <th>Level</th>
                    <th>Title</th>
                    <th>Type</th>
                    <th>Source</th>
                    <th className="num">Routes</th>
                    <th className="num">Sent</th>
                  </tr>
                </thead>
                <tbody>
                  {page.events.map((e) => {
                    const c = page.counts[String(e.id)];
                    return <EventRow key={e.id} event={e} count={c} />;
                  })}
                </tbody>
              </table>
            </TableWrap>
            {page.nextBefore > 0 && (
              <div className="notify-more-row">
                <button disabled={more} onClick={() => void older()}>
                  {more ? "Loading…" : "Load Older"}
                </button>
              </div>
            )}
          </>
        )}
      </Panel>
    </div>
  );
}

function EventRow({
  event: e,
  count: c,
  inGroup = false,
}: {
  event: NotifyEvent;
  count: EventCount | undefined;
  inGroup?: boolean;
}) {
  return (
    <tr className={inGroup ? "group-row" : undefined}>
      <td className="muted">
        <Moment at={e.receivedAt} />
      </td>
      <td>{eventStatus(e)}</td>
      <td>
        <a href={eventHref(e.id)} className="notify-name">
          {e.title || e.type}
        </a>
      </td>
      <td>
        <code>{e.type}</code>
      </td>
      <td>{e.source}</td>
      <td className="num">
        <RouteCell c={c} />
      </td>
      <td className={"num" + (c?.sent ? "" : " muted")}>{c?.sent ?? 0}</td>
    </tr>
  );
}

function Moment({ at }: { at: string }) {
  return (
    <time dateTime={at} title={formatDateTime(at)}>
      {clock(at)}
    </time>
  );
}

export type EventGroup = {
  key: string;
  count: number;
  firstAt: string;
  lastAt: string;
  latest: NotifyEvent;
};
export type EventGroupPage = {
  groups: EventGroup[];
  total: number;
  matching: number;
  limit: number;
  offset: number;
  counts: Record<string, EventCount>;
};

/** eventsPath asks for events or, with groups, for the groups of them. */
export function eventsPath(
  path: "events" | "event-groups",
  filters: Record<string, string | number>,
) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(filters)) if (v) q.set(k, String(v));
  const s = q.toString();
  return "/notify/" + path + (s ? "?" + s : "");
}

// EventGroups lists events by rule and resource: what is still a problem
// first, critical first within it (docs/NOTIFICATIONS.md#events).
export function EventGroups({
  type,
  source,
  level,
}: {
  type: string;
  source: string;
  level: string;
}) {
  const filters = { type, source, severity: level };
  const [offset, setOffset] = useState(0),
    [open, setOpen] = useState<Set<string>>(new Set());
  const read = useList<EventGroupPage>(
    eventsPath("event-groups", { ...filters, offset }),
    { keep: "event-groups", maxAge: 15_000, isEmpty: (p) => p.total === 0 },
  );
  const page = read.data;
  return (
    <ListState
      read={read}
      loading={<LoadingPlaceholder label="Loading…" inset />}
      empty={
        <p className="notify-pad">
          {type || source || level
            ? "No events match the filters."
            : "No events yet."}
        </p>
      }
    >
      {page && (
        <>
          <TableWrap>
            <table
              className="notify-table notify-rows grouped-table"
              aria-label="Events by rule and resource"
            >
              <thead>
                <tr>
                  <th>Last Seen</th>
                  <th>Level</th>
                  <th>Title</th>
                  <th>Type</th>
                  <th>Source</th>
                  <th className="num">Routes</th>
                  <th className="num">Sent</th>
                </tr>
              </thead>
              {page.groups.map((g) => {
                const c = page.counts[String(g.latest.id)];
                if (g.count < 2)
                  return (
                    <tbody key={g.key}>
                      <EventRow event={g.latest} count={c} />
                    </tbody>
                  );
                return (
                  <tbody key={g.key}>
                    <tr>
                      <td className="muted">
                        <Moment at={g.lastAt} />
                      </td>
                      <td>{eventStatus(g.latest)}</td>
                      <td>
                        <GroupToggle
                          open={open.has(g.key)}
                          onToggle={() => setOpen(toggled(open, g.key))}
                          count={many(g.count, "event")}
                        >
                          {g.latest.title || g.latest.type}
                        </GroupToggle>
                        <span className="muted notify-small">
                          First seen <Moment at={g.firstAt} />
                        </span>
                      </td>
                      <td>
                        <code>{g.latest.type}</code>
                      </td>
                      <td>{g.latest.source}</td>
                      <td className="num">
                        <RouteCell c={c} />
                      </td>
                      <td className={"num" + (c?.sent ? "" : " muted")}>
                        {c?.sent ?? 0}
                      </td>
                    </tr>
                    {open.has(g.key) && (
                      <GroupEvents group={g} filters={filters} />
                    )}
                  </tbody>
                );
              })}
            </table>
          </TableWrap>
          <Pager
            offset={page.offset}
            limit={page.limit}
            total={page.total}
            label="Event groups"
            onChange={setOffset}
          />
        </>
      )}
    </ListState>
  );
}

// GroupEvents are a group's events, newest first, a page at a time.
function GroupEvents({
  group,
  filters,
}: {
  group: EventGroup;
  filters: Record<string, string>;
}) {
  // Where each page read so far starts; Newer goes back over them.
  const [starts, setStarts] = useState([0]);
  const read = useList<EventPage>(
    eventsPath("events", {
      ...filters,
      group: group.key,
      before: starts.at(-1)!,
      limit: 25,
    }),
    {
      keep: "event-group:" + group.key,
      maxAge: 15_000,
      isEmpty: (p) => p.events.length === 0,
    },
  );
  const page = read.data;
  return (
    <>
      {(!page || !!read.error) && (
        <tr className="group-row">
          <td colSpan={7}>
            {read.error ? <ReadStatus read={read} /> : "Loading…"}
          </td>
        </tr>
      )}
      {page?.events.map((e) => (
        <EventRow
          key={e.id}
          event={e}
          count={page.counts[String(e.id)]}
          inGroup
        />
      ))}
      {page && (page.nextBefore > 0 || starts.length > 1) && (
        <tr className="group-row">
          <td colSpan={7}>
            <div className="button-row">
              <button
                type="button"
                disabled={starts.length === 1}
                onClick={() => setStarts(starts.slice(0, -1))}
              >
                Newer
              </button>
              <button
                type="button"
                disabled={page.nextBefore === 0 || read.kept}
                onClick={() => setStarts([...starts, page.nextBefore])}
              >
                Older
              </button>
            </div>
          </td>
        </tr>
      )}
    </>
  );
}

// ---- event page ------------------------------------------------------------

function EventView({ id, tab, user }: { id: string; tab: string; user: User }) {
  const [shown, setShown] = useState(tab);
  useEffect(() => setShown(tab), [tab]);
  const [event, setEvent] = useState<EventDetail | null>(null),
    [busy, setBusy] = useState(0),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const live = useRef(true);
  async function load() {
    try {
      const e = await api<EventDetail>(`/notify/events/${id}`);
      if (!live.current) return;
      setEvent(e);
      setError("");
    } catch (e) {
      if (live.current) setError(message(e));
    }
  }
  useEffect(() => {
    live.current = true;
    void load();
    const stopTimer = poll(load, 15000);
    return () => {
      live.current = false;
      stopTimer();
    };
  }, [id]);
  const tabs = [
    { id: "trace", label: "Trace" },
    { id: "payload", label: "Payload" },
    {
      id: "deliveries",
      label: "Deliveries",
      badge: event ? event.deliveries.length : undefined,
    },
  ];
  const active = tabs.some((t) => t.id === shown) ? shown : "trace";
  const crumbs = [
    { label: "Events", onClick: () => (location.hash = pageHash) },
    { label: "#" + id },
  ];
  if (!event)
    return (
      <div className="workspace-page notify-page">
        <ResourceHeader
          crumbs={crumbs}
          title="Event"
          meta={error ? "" : "Loading…"}
        />
        <ErrorBox error={error} />
      </div>
    );
  async function cancel(run: Run) {
    setBusy(run.id);
    setNotice("");
    try {
      await api(`/notify/runs/${run.id}/cancel`, "POST");
      setNotice(`The ${run.route} run is cancelled.`);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(0);
    }
  }
  const canCancel = user.role !== "viewer";
  const facts = (
    <Panel title="Facts">
      <Facts
        items={[
          ["Event Type", <code key="t">{event.type}</code>],
          [
            "Source",
            <a
              key="s"
              href={`#Sources?source=${encodeURIComponent(event.sourceId)}`}
            >
              {event.source}
            </a>,
          ],
          [
            "Subject",
            event.subject.name
              ? `${event.subject.kind ? cap(event.subject.kind) + " " : ""}${event.subject.name}`
              : "",
          ],
          [
            "Dedup Key",
            event.dedupKey ? <code key="d">{event.dedupKey}</code> : "",
          ],
          [
            "Alert",
            event.alertId ? (
              <a key="a" href="#Alerts">
                Alert {event.alertId}
              </a>
            ) : (
              ""
            ),
          ],
          [
            "Link",
            event.link ? (
              <a key="l" href={event.link} target="_blank" rel="noreferrer">
                Open
              </a>
            ) : (
              ""
            ),
          ],
        ]}
      />
    </Panel>
  );
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        crumbs={crumbs}
        title={event.title || event.type}
        meta={
          <>
            {eventStatus(event)} · {event.source} ·{" "}
            <time
              dateTime={event.receivedAt}
              title={formatDateTime(event.receivedAt)}
            >
              {clock(event.receivedAt)}
            </time>
          </>
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <Tabs
        label="Event"
        tabs={tabs}
        active={active}
        onChange={(t) => {
          setShown(t);
          history.replaceState(null, "", eventHref(id, t));
        }}
      >
        <div className="notify-cols notify-side">
          {active === "trace" && (
            <Panel title="Trace" flush>
              <p className="notify-trace-from">
                <strong>Event #{id}</strong> <code>{event.type}</code> from{" "}
                {event.source}, {clock(event.receivedAt)}
              </p>
              <ul className="notify-trace">
                {event.runs.map((run) => (
                  <RunRow
                    key={run.id}
                    run={run}
                    deliveries={event.deliveries.filter(
                      (d) => d.runId === run.id,
                    )}
                    cancel={
                      canCancel && run.state === "waiting"
                        ? () => void cancel(run)
                        : undefined
                    }
                    busy={busy === run.id}
                  />
                ))}
                {event.unmatched.map((u) => (
                  <li key={u.routeId}>
                    <Status tone="unknown">
                      <span>
                        <a
                          className="notify-name"
                          href={`#Routes?route=${encodeURIComponent(u.routeId)}`}
                        >
                          {u.route}
                        </a>{" "}
                        · not matched: {u.reason || "no reason given"}
                      </span>
                    </Status>
                  </li>
                ))}
                {event.runs.length === 0 && event.unmatched.length === 0 && (
                  <li className="muted">
                    No enabled routes. Channels' direct rules still deliver
                    alerts as before.
                  </li>
                )}
              </ul>
            </Panel>
          )}
          {active === "payload" && (
            <Panel title="Event">
              <Facts
                items={[
                  ["Title", event.title],
                  ["Body", event.body],
                  ["Action", cap(event.action)],
                  [
                    "Subject",
                    event.subject.name || event.subject.id ? (
                      <span key="s">
                        {event.subject.kind
                          ? cap(event.subject.kind) + " · "
                          : ""}
                        {event.subject.name}
                        {event.subject.id && (
                          <span className="muted">
                            {" "}
                            (<code>{event.subject.id}</code>)
                          </span>
                        )}
                      </span>
                    ) : (
                      ""
                    ),
                  ],
                  [
                    "Received",
                    formatDateTime(event.receivedAt, {
                      day: "numeric",
                      month: "short",
                      hour: "2-digit",
                      minute: "2-digit",
                      second: "2-digit",
                    }),
                  ],
                ]}
              />
              <h3 className="notify-subhead">Fields</h3>
              <pre className="notify-code">
                {JSON.stringify(event.fields ?? {}, null, 2)}
              </pre>
            </Panel>
          )}
          {active === "deliveries" && (
            <Panel title="Deliveries" flush>
              {event.deliveries.length === 0 ? (
                <p className="notify-pad">
                  Nothing was sent for this event through routes.
                </p>
              ) : (
                <TableWrap>
                  <table
                    className="notify-table"
                    aria-label="Deliveries for this event"
                  >
                    <thead>
                      <tr>
                        <th>Channel</th>
                        <th>Route</th>
                        <th>State</th>
                        <th className="num">Attempts</th>
                        <th>Last Try</th>
                      </tr>
                    </thead>
                    <tbody>
                      {event.deliveries.map((d) => {
                        const st = deliveryState(d, clock);
                        const run = event.runs.find((r) => r.id === d.runId);
                        return (
                          <tr key={d.id}>
                            <td>
                              <strong>{d.channel || "Deleted Channel"}</strong>{" "}
                              {d.kind && (
                                <span className="kind-tag">
                                  {kindLabel(d.kind)}
                                </span>
                              )}
                            </td>
                            <td>{run?.route ?? ""}</td>
                            <td>
                              <Status tone={st.tone}>{st.text}</Status>
                              {d.lastError && d.state !== "sent" && (
                                <div className="muted notify-small">
                                  {d.lastError}
                                </div>
                              )}
                            </td>
                            <td className="num">{attempts(d)}</td>
                            <td className="muted">
                              {d.sentAt
                                ? clock(d.sentAt)
                                : d.attempts > 0
                                  ? "Tried"
                                  : "Not yet"}
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </TableWrap>
              )}
            </Panel>
          )}
          {facts}
        </div>
      </Tabs>
    </div>
  );
}

function cap(s: string) {
  return s ? s[0].toUpperCase() + s.slice(1) : s;
}

// RouteCell is the Events list's Routes: how many took the event, or its
// state while a digest or an incident waits.
function RouteCell({ c }: { c: EventPage["counts"][string] | undefined }) {
  const st = eventState(c, clock);
  if (!st) return <>{c?.routes ?? 0}</>;
  return (
    <span title={`${c?.routes ?? 0} route${c?.routes === 1 ? "" : "s"}`}>
      <Status tone={st.tone}>{st.text}</Status>
    </span>
  );
}

// RunRow is a route that took the event: each step's decision, with the
// deliveries its Send steps queued.
function RunRow({
  run,
  deliveries,
  cancel,
  busy,
}: {
  run: Run;
  deliveries: ChannelDelivery[];
  cancel?: () => void;
  busy: boolean;
}) {
  const parts = traceParts(run, deliveries);
  const incident = incidentNumber(run.trace);
  return (
    <li>
      <div className="notify-trace-head">
        <Status
          tone={
            run.state === "failed"
              ? "bad"
              : run.state === "cancelled"
                ? "unknown"
                : run.state === "waiting"
                  ? "neutral"
                  : "good"
          }
        >
          <span>
            <a
              className="notify-name"
              href={`#Routes?route=${encodeURIComponent(run.routeId)}`}
            >
              {run.route}
            </a>{" "}
            · matched · {runState(run, clock)}
          </span>
        </Status>
        {run.acknowledgedAt && (
          <Status tone="good">
            Acknowledged by {run.acknowledgedBy || "someone"},{" "}
            {clock(run.acknowledgedAt)}
          </Status>
        )}
        {incident > 0 && (
          <a className="notify-small" href={`#incident/${incident}`}>
            Open Incident #{incident}
          </a>
        )}
        <span className="muted">{clock(run.createdAt)}</span>
        {cancel && (
          <button className="small" disabled={busy} onClick={cancel}>
            Cancel Run
          </button>
        )}
      </div>
      {parts.length > 0 && (
        <ol className="notify-steps-trace">
          {parts.map((p, i) => (
            <li key={i}>
              {p.kind === "step" ? (
                <StepLine t={p.entry} />
              ) : (
                <SendLine send={p.send} />
              )}
            </li>
          ))}
        </ol>
      )}
    </li>
  );
}

function StepLine({ t }: { t: TraceEntry }) {
  return (
    <Status tone={decisionTone(t.decision)}>
      <span>
        {t.kind === "run" ? "Run" : stepLabel(t.kind)}: {t.detail}
        {flowExecution(t) && (
          <>
            {" "}
            <a
              className="notify-small"
              href={`#Executions?job=${flowExecution(t)}`}
            >
              Open Execution
            </a>
          </>
        )}
      </span>
    </Status>
  );
}

// SendLine is a Send step: what wrote the text, then each recipient with
// where its delivery stands, and those that got none, with why.
function SendLine({ send }: { send: TraceSend }) {
  return (
    <div className="notify-send">
      <strong>{stepLabel("send")}</strong>
      <div className="muted">
        Text:{" "}
        {send.templates.length ? send.templates.join(". ") : "Standard text"}
      </div>
      <ul>
        {send.deliveries.map((d) => {
          const st = deliveryState(d, clock);
          return (
            <li key={d.id}>
              <span>
                {d.channel || "Deleted Channel"}{" "}
                {d.kind && (
                  <span className="kind-tag">{kindLabel(d.kind)}</span>
                )}
              </span>
              <span className="notify-send-result">
                <Status tone={st.tone}>
                  {d.state === "sent" && d.sentAt
                    ? `${st.text} ${clock(d.sentAt)}`
                    : d.state === "failed"
                      ? `${st.text} (${attempts(d)})`
                      : st.text}
                </Status>
                {d.lastError && d.state !== "sent" && (
                  <span className="muted notify-small">{d.lastError}</span>
                )}
              </span>
            </li>
          );
        })}
        {send.others.map((t, i) => (
          <li key={"o" + i}>
            <Status tone={decisionTone(t.decision)}>{t.detail}</Status>
          </li>
        ))}
      </ul>
    </div>
  );
}
