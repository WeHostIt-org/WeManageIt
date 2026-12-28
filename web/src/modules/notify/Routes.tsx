import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { GripVertical, MoreHorizontal, Plus, X } from "lucide-react";
import { api, message, type Environment, type User } from "../../lib/api";
import { leave, setLeaveGuard } from "../../lib/leave-guard";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import { type NotifyEvent } from "./Notifications";
import {
  actions,
  audienceGroup,
  audienceKindOrder,
  audienceLabel,
  clockOf,
  decisionTone,
  digestWindows,
  draftOf,
  joinChoices,
  onCallText,
  severityChoices,
  stepAllowed,
  kindLabel,
  levels,
  matchExtras,
  matchTypes,
  moveItem,
  newStep,
  newStepId,
  reachText,
  recipientCount,
  recipients,
  routeState,
  routeTones,
  splitTypes,
  stepChip,
  stepKinds,
  stepLabel,
  stepSummary,
  stepTag,
  weekdays,
  when,
  type Audience,
  type AudienceRef,
  type ChannelRef,
  type Policy,
  type Ref,
  type Route,
  type RouteDraft,
  type RouteTrace,
  type Step,
  type StepKind,
  type FlowChoice,
} from "./routesModel";
import "./notify.css";
import { poll } from "../../lib/poll";
import { currentEdition, serves } from "../../lib/edition";
import { inWeekOrder, shownZone } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

// Routes (docs/NOTIFICATIONS.md#routes): which events reach which Channels,
// and how. The list with Reorder and Trash, and the Route Editor with
// Simulate, as approved in the N7 mockups. #Routes?route=<id|new> opens one.

type Channel = { id: string; name: string; kind: string; enabled: boolean };
type SourceName = { id: string; name: string };

function routeFromHash() {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return q.get("route") ?? "";
}
function openRoute(id: string) {
  location.hash = "#Routes" + (id ? `?route=${encodeURIComponent(id)}` : "");
}

function useSources() {
  const [sources, setSources] = useState<Record<string, string>>({});
  useEffect(() => {
    api<SourceName[]>("/notify/sources")
      .then((l) => setSources(Object.fromEntries(l.map((s) => [s.id, s.name]))))
      .catch(() => setSources({}));
  }, []);
  return sources;
}

export function Routes({
  user,
  environments,
}: {
  user: User;
  environments: Environment[];
}) {
  const [route, setRoute] = useState(routeFromHash);
  const current = useRef(route);
  current.current = route;
  useEffect(() => {
    // Moving between the list and a route asks first when the editor holds
    // unsaved changes; staying puts the address back. Leaving Routes
    // altogether is asked about by the app.
    const on = () => {
      if (!location.hash.startsWith("#Routes")) return;
      const next = routeFromHash(),
        back = current.current;
      if (next === back) return;
      leave(
        () => setRoute(next),
        () =>
          history.pushState(
            null,
            "",
            "#Routes" + (back ? `?route=${encodeURIComponent(back)}` : ""),
          ),
      );
    };
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  const sources = useSources();
  if (route)
    return (
      <RouteEditor
        key={route}
        id={route}
        user={user}
        sources={sources}
        environments={environments}
      />
    );
  return <RouteList user={user} sources={sources} />;
}

// ---- list ------------------------------------------------------------------

const stateFilters = ["All", "On", "Off", "Trash"] as const;

function RouteList({
  user,
  sources,
}: {
  user: User;
  sources: Record<string, string>;
}) {
  const admin = user.role === "admin";
  const [list, setList] = useState<Route[] | null>(null),
    [state, setState] = useState<(typeof stateFilters)[number]>("All"),
    [order, setOrder] = useState<Route[] | null>(null),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const trash = state === "Trash";
  async function load() {
    try {
      setList(
        await api<Route[]>("/notify/routes" + (trash ? "?trash=true" : "")),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setList(null);
    void load();
    return poll(load, 15000);
  }, [trash]);
  const shown = (list ?? []).filter(
    (r) => state === "All" || trash || routeState(r) === state,
  );
  async function restore(r: Route) {
    try {
      await api(`/notify/routes/${r.id}/restore`, "POST");
      setNotice(`${r.name} is restored, disabled. Enable it to take events.`);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function saveOrder() {
    if (!order) return;
    setBusy(true);
    try {
      setList(
        await api<Route[]>("/notify/routes/order", "POST", {
          ids: order.map((r) => r.id),
        }),
      );
      setOrder(null);
      setNotice("The new order is saved.");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        title="Routes"
        actions={
          admin &&
          !order && (
            <>
              <button
                disabled={!list || trash || list.length < 2}
                onClick={() => {
                  setNotice("");
                  setOrder(list);
                }}
              >
                Reorder
              </button>
              <button className="primary" onClick={() => openRoute("new")}>
                <Plus size={17} />
                Add Route
              </button>
            </>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {order ? (
        <Reorder
          order={order}
          setOrder={setOrder}
          busy={busy}
          onSave={() => void saveOrder()}
        />
      ) : (
        <>
          <div className="toolbar notify-filters">
            <label>
              State{" "}
              <select
                value={state}
                onChange={(e) =>
                  setState(e.target.value as (typeof stateFilters)[number])
                }
              >
                {stateFilters.map((s) => (
                  <option key={s}>{s}</option>
                ))}
              </select>
            </label>
            <span className="muted notify-count">
              {list
                ? `${shown.length} ${shown.length === 1 ? "route" : "routes"}`
                : ""}
            </span>
          </div>
          <Panel title={trash ? "Trash" : "Routes"} flush>
            {!list ? (
              <LoadingPlaceholder label="Loading…" inset />
            ) : shown.length === 0 ? (
              <p className="notify-pad">
                {trash
                  ? "Trash is empty."
                  : list.length === 0
                    ? "No routes yet. Until there are, Channels' direct rules deliver alerts as before."
                    : "No routes match the filter."}
              </p>
            ) : (
              <TableWrap>
                <table className="notify-table notify-rows" aria-label="Routes">
                  <thead>
                    <tr>
                      {!trash && <th>#</th>}
                      <th>Route</th>
                      <th>Matches</th>
                      <th>Steps</th>
                      <th>Recipients</th>
                      <th className="num">Sent, 7 D</th>
                      <th>State</th>
                      {trash && admin && (
                        <th>
                          <span className="notify-sr">Actions</span>
                        </th>
                      )}
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((r) => {
                      const st = routeState(r);
                      const extras = matchExtras(r.match, sources);
                      const to = recipients(r);
                      return (
                        <tr key={r.id}>
                          {!trash && (
                            <td className="muted">
                              {(list ?? []).indexOf(r) + 1}
                            </td>
                          )}
                          <td>
                            <a
                              href={`#Routes?route=${encodeURIComponent(r.id)}`}
                              className="notify-name"
                            >
                              {r.name}
                            </a>
                            {r.stop && (
                              <div className="muted notify-small">
                                Stop Here
                              </div>
                            )}
                          </td>
                          <td>
                            <span className="chips">
                              {matchTypes(r.match).map((t) => (
                                <span
                                  className={
                                    "update-chip" +
                                    (r.match.types.length ? " notify-mono" : "")
                                  }
                                  key={t}
                                >
                                  {t}
                                </span>
                              ))}
                            </span>
                            {extras && (
                              <div className="muted notify-small">{extras}</div>
                            )}
                          </td>
                          <td>
                            <span className="chips">
                              {r.steps.length === 0 ? (
                                <span className="muted">None</span>
                              ) : (
                                r.steps.map((s) => (
                                  <span className="update-chip" key={s.id}>
                                    {stepChip(s)}
                                  </span>
                                ))
                              )}
                            </span>
                          </td>
                          <td
                            title={
                              [...to.channels, ...to.audiences].join(", ") ||
                              undefined
                            }
                          >
                            {recipientCount(to) || (
                              <span className="muted">None</span>
                            )}
                          </td>
                          <td className="num">{r.sent7d}</td>
                          <td>
                            <Status tone={routeTones[st]}>{st}</Status>
                          </td>
                          {trash && admin && (
                            <td>
                              <Button
                                busyLabel="Restoring…"
                                className="small"
                                onClick={() => restore(r)}
                              >
                                Restore
                              </Button>
                            </td>
                          )}
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </Panel>
        </>
      )}
    </div>
  );
}

// Reorder turns the list into handles with Move Up and Move Down; the
// handles can also be dragged.
function Reorder({
  order,
  setOrder,
  busy,
  onSave,
}: {
  order: Route[];
  setOrder: (o: Route[] | null) => void;
  busy: boolean;
  onSave: () => void;
}) {
  const dragging = useRef(-1);
  return (
    <Panel
      title="Reordering Routes"
      flush
      action={
        <span className="notify-actions">
          <button disabled={busy} onClick={() => setOrder(null)}>
            Cancel
          </button>
          <button className="primary" disabled={busy} onClick={onSave}>
            Save Order
          </button>
        </span>
      }
    >
      <TableWrap>
        <table className="notify-table" aria-label="Route order">
          <thead>
            <tr>
              <th>#</th>
              <th>Route</th>
              <th>Matches</th>
            </tr>
          </thead>
          <tbody>
            {order.map((r, i) => (
              <tr
                key={r.id}
                draggable
                className="notify-drag"
                onDragStart={() => (dragging.current = i)}
                onDragOver={(e) => e.preventDefault()}
                onDrop={(e) => {
                  e.preventDefault();
                  if (dragging.current >= 0 && dragging.current !== i)
                    setOrder(
                      moveItem(order, dragging.current, i - dragging.current),
                    );
                  dragging.current = -1;
                }}
              >
                <td className="notify-handle">
                  <GripVertical
                    size={16}
                    aria-hidden="true"
                    className="muted"
                  />
                  <span>{i + 1}</span>
                  {i > 0 && (
                    <button
                      className="small ghost"
                      aria-label={`Move ${r.name} up`}
                      onClick={() => setOrder(moveItem(order, i, -1))}
                    >
                      ↑
                    </button>
                  )}
                  {i < order.length - 1 && (
                    <button
                      className="small ghost"
                      aria-label={`Move ${r.name} down`}
                      onClick={() => setOrder(moveItem(order, i, 1))}
                    >
                      ↓
                    </button>
                  )}
                </td>
                <td>
                  <strong>{r.name}</strong>
                </td>
                <td className="muted">
                  <code>{matchTypes(r.match).join(", ")}</code>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

// ---- editor ----------------------------------------------------------------

function RouteEditor({
  id,
  user,
  sources,
  environments,
}: {
  id: string;
  user: User;
  sources: Record<string, string>;
  environments: Environment[];
}) {
  const admin = user.role === "admin";
  const isNew = id === "new";
  const [route, setRoute] = useState<Route | null>(null),
    [draft, setDraft] = useState<RouteDraft>(() => draftOf(null)),
    [channels, setChannels] = useState<Channel[]>([]),
    [audiences, setAudiences] = useState<Audience[] | null>(null),
    [digestSeconds, setDigestSeconds] = useState(3600),
    [policies, setPolicies] = useState<Policy[]>([]),
    [flows, setFlows] = useState<FlowChoice[] | null>(null),
    [open, setOpen] = useState<string>(isNew ? "match" : ""),
    [adding, setAdding] = useState(-1),
    [trashing, setTrashing] = useState(false),
    [leaving, setLeaving] = useState<{
      proceed: () => void;
      stay: () => void;
    } | null>(null),
    [busy, setBusy] = useState(false),
    [loaded, setLoaded] = useState(isNew),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const r = await api<Route>(`/notify/routes/${id}`);
      setRoute(r);
      setDraft(draftOf(r));
      setLoaded(true);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    if (!isNew) void load();
    // Escalation policies and Flows only where the edition serves them.
    if (serves(currentEdition(), "incidents"))
      api<Policy[]>("/escalation-policies")
        .then(setPolicies)
        .catch(() => setPolicies([]));
    if (admin) {
      api<Channel[]>("/alerters")
        .then(setChannels)
        .catch(() => setChannels([]));
      api<Audience[]>("/notify/audiences")
        .then(setAudiences)
        .catch(() => setAudiences([]));
      if (serves(currentEdition(), "flows"))
        api<FlowChoice[]>("/flows")
          .then(setFlows)
          .catch(() => setFlows([]));
    }
    api<{ digestSeconds: number }>("/notify/settings")
      .then((s) => setDigestSeconds(s.digestSeconds))
      .catch(() => setDigestSeconds(3600));
  }, [id]);
  // Channel names for the cards: the route's own, then every Channel.
  const names = useMemo(() => {
    const out: Record<string, ChannelRef> = { ...(route?.channels ?? {}) };
    for (const c of channels) out[c.id] = { name: c.name, kind: c.kind };
    return out;
  }, [route, channels]);
  // Audience names likewise: the route's own, then every audience.
  const groups = useMemo(() => {
    const out: Record<string, AudienceRef> = { ...(route?.audiences ?? {}) };
    for (const a of audiences ?? [])
      out[a.id] = { name: a.name, kind: a.kind, trashed: !!a.deletedAt };
    return out;
  }, [route, audiences]);
  const policyNames = useMemo(
    () => Object.fromEntries(policies.map((p) => [p.id, p.name])),
    [policies],
  );
  const flowNames = useMemo(
    () => Object.fromEntries((flows ?? []).map((f) => [f.id, f.name])),
    [flows],
  );
  const runsAs = (s: Step) =>
    flows?.find((f) => f.id === s.flowId)?.updatedBy ?? "";
  const editable = admin && !route?.deletedAt;
  const dirty =
    loaded && JSON.stringify(draftOf(route)) !== JSON.stringify(draft);
  const dirtyRef = useRef(false);
  dirtyRef.current = dirty;
  // Leaving with unsaved changes asks first, here and from the rest of the
  // app (lib/leave-guard); the browser asks on reload or close.
  useEffect(
    () =>
      setLeaveGuard({
        dirty: () => (dirtyRef.current ? ["this route"] : []),
        ask: (_names, proceed, stay) => setLeaving({ proceed, stay }),
      }),
    [],
  );
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  }, [dirty]);

  if (!loaded)
    return (
      <div className="workspace-page notify-page">
        <ResourceHeader
          crumbs={[
            { label: "Routes", onClick: () => openRoute("") },
            { label: "Route" },
          ]}
          title="Route"
          meta={error ? "" : "Loading…"}
        />
        <ErrorBox error={error} />
      </div>
    );

  async function act(fn: () => Promise<void>) {
    setBusy(true);
    setNotice("");
    try {
      await fn();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const body = (d: RouteDraft, enabled: boolean) => ({
    ...d,
    enabled,
    priority: route?.priority ?? 0,
    version: route?.version ?? 0,
  });
  const save = () =>
    act(async () => {
      if (!route) {
        const r = await api<Route>("/notify/routes", "POST", body(draft, true));
        setRoute(r);
        setDraft(draftOf(r));
        dirtyRef.current = false;
        history.replaceState(
          null,
          "",
          `#Routes?route=${encodeURIComponent(r.id)}`,
        );
        setNotice(`${r.name} is saved and on.`);
        return;
      }
      const r = await api<Route>(
        `/notify/routes/${route.id}`,
        "PUT",
        body(draft, route.enabled),
      );
      setRoute(r);
      setDraft(draftOf(r));
      setOpen("");
      setNotice("Changes saved.");
    });
  const toggle = () =>
    act(async () => {
      if (!route) return;
      const r = await api<Route>(
        `/notify/routes/${route.id}`,
        "PUT",
        body(draftOf(route), !route.enabled),
      );
      setRoute(r);
      setNotice(r.enabled ? `${r.name} is on.` : `${r.name} is disabled.`);
    });
  const setStep = (i: number, s: Step) =>
    setDraft({ ...draft, steps: draft.steps.map((x, j) => (j === i ? s : x)) });
  const removeStep = (i: number) => {
    setDraft({ ...draft, steps: draft.steps.filter((_, j) => j !== i) });
    setOpen("");
  };
  const addStep = (at: number, kind: StepKind) => {
    const zone = shownZone() || "UTC";
    const s = newStep(
      kind,
      newStepId(draft.steps.map((x) => x.id)),
      zone,
      digestSeconds,
    );
    const steps = draft.steps.slice();
    steps.splice(at, 0, s);
    setDraft({ ...draft, steps });
    setAdding(-1);
    setOpen(s.id);
  };
  const title = route?.name || draft.name || "New Route";
  const position = route ? `Priority ${route.priority}` : "Not saved yet";
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        crumbs={[
          { label: "Routes", onClick: () => openRoute("") },
          { label: title },
        ]}
        title={title}
        meta={
          <>
            {position}
            {route && (
              <>
                {" · "}
                <Status tone={routeTones[routeState(route)]}>
                  {routeState(route)}
                </Status>
                {" · "}
                <Ago at={route.updatedAt} prefix="edited " />
              </>
            )}
          </>
        }
        actions={
          admin &&
          (route?.deletedAt ? (
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  await api(`/notify/routes/${route.id}/restore`, "POST");
                  await load();
                  setNotice(
                    `${route.name} is restored, disabled. Enable it to take events.`,
                  );
                })
              }
            >
              Restore
            </button>
          ) : (
            <>
              {route && (
                <>
                  <button
                    disabled={busy || dirty}
                    onClick={() => void toggle()}
                  >
                    {route.enabled ? "Disable" : "Enable"}
                  </button>
                  <button disabled={busy} onClick={() => setTrashing(true)}>
                    Move to Trash
                  </button>
                </>
              )}
              <Button
                busyLabel="Saving…"
                className="primary"
                disabled={busy || (!dirty && !!route) || !draft.name.trim()}
                onClick={() => save()}
              >
                Save Route
              </Button>
            </>
          ))
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {dirty && (
        <p className="muted notify-small" role="status">
          Unsaved changes. Nothing applies until Save Route.
        </p>
      )}
      <div className="notify-editor">
        <ol className="notify-steps" aria-label="Steps">
          <li>
            <Card
              num="M"
              title="Match"
              open={open === "match"}
              onOpen={editable ? () => setOpen("match") : undefined}
              summary={<MatchSummary draft={draft} sources={sources} />}
            >
              <MatchForm
                draft={draft}
                setDraft={setDraft}
                sources={sources}
                environments={environments}
                onDone={() => setOpen("")}
              />
            </Card>
          </li>
          {draft.steps.map((s, i) => (
            <StepItem key={s.id}>
              {editable && (
                <AddStep
                  open={adding === i}
                  onToggle={() => setAdding(adding === i ? -1 : i)}
                  onAdd={(k) => addStep(i, k)}
                  steps={draft.steps}
                />
              )}
              <Card
                num={String(i + 1)}
                title={stepLabel(s.kind)}
                tag={stepTag(s, policyNames, flows ? flowNames : undefined)}
                open={open === s.id}
                onOpen={editable ? () => setOpen(s.id) : undefined}
                summary={stepSummary(s, names, groups, runsAs(s))}
                menu={
                  editable && (
                    <StepMenu
                      first={i === 0}
                      last={i === draft.steps.length - 1}
                      onMove={(d) =>
                        setDraft({
                          ...draft,
                          steps: moveItem(draft.steps, i, d),
                        })
                      }
                      onRemove={() => removeStep(i)}
                    />
                  )
                }
              >
                <StepForm
                  step={s}
                  setStep={(x) => setStep(i, x)}
                  channels={channels}
                  names={names}
                  audiences={audiences}
                  groups={groups}
                  policies={policies}
                  flows={flows}
                  onRemove={() => removeStep(i)}
                  onDone={() => setOpen("")}
                />
              </Card>
            </StepItem>
          ))}
          {editable && (
            <li>
              <AddStep
                open={adding === draft.steps.length}
                onToggle={() =>
                  setAdding(
                    adding === draft.steps.length ? -1 : draft.steps.length,
                  )
                }
                onAdd={(k) => addStep(draft.steps.length, k)}
                steps={draft.steps}
              />
            </li>
          )}
        </ol>
        <Simulate draft={draft} />
      </div>
      {trashing && route && (
        <Modal title="Move to Trash?" onClose={() => setTrashing(false)}>
          <p>
            <strong>{route.name}</strong> takes no more events, and its waiting
            runs are cancelled. Restore in the Routes list's Trash brings it
            back, disabled.
          </p>
          <div className="form-actions">
            <button onClick={() => setTrashing(false)}>Cancel</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  await api(`/notify/routes/${route.id}`, "DELETE");
                  setTrashing(false);
                  dirtyRef.current = false;
                  openRoute("");
                })
              }
            >
              Move to Trash
            </button>
          </div>
        </Modal>
      )}
      {leaving && (
        <Modal
          title="Discard Changes?"
          onClose={() => {
            leaving.stay();
            setLeaving(null);
          }}
        >
          <p>This route has changes that are not saved.</p>
          <div className="form-actions">
            <button
              onClick={() => {
                leaving.stay();
                setLeaving(null);
              }}
            >
              Keep Editing
            </button>
            <button
              className="danger"
              onClick={() => {
                dirtyRef.current = false;
                const go = leaving.proceed;
                setLeaving(null);
                go();
              }}
            >
              Discard Changes
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

function StepItem({ children }: { children: ReactNode }) {
  return <li>{children}</li>;
}

function Card({
  num,
  title,
  tag,
  open,
  onOpen,
  summary,
  menu,
  children,
}: {
  num: string;
  title: string;
  tag?: string;
  open: boolean;
  onOpen?: () => void;
  summary: ReactNode;
  menu?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className={"notify-step" + (open ? " open" : "")}>
      <span className="notify-step-num" aria-hidden="true">
        {num}
      </span>
      <div className="notify-step-body">
        {open ? (
          <>
            <h3 className="notify-step-title">
              {title} {tag && <span className="kind-tag">{tag}</span>}
            </h3>
            {children}
          </>
        ) : (
          <button
            type="button"
            className="notify-step-open"
            disabled={!onOpen}
            onClick={onOpen}
            aria-label={onOpen ? `Edit ${title}` : undefined}
          >
            <span className="notify-step-title">
              {title} {tag && <span className="kind-tag">{tag}</span>}
            </span>
            <span className="notify-step-cfg">{summary}</span>
          </button>
        )}
      </div>
      {!open && menu}
    </div>
  );
}

function MatchSummary({
  draft,
  sources,
}: {
  draft: RouteDraft;
  sources: Record<string, string>;
}) {
  const m = draft.match;
  const extras = matchExtras({ ...m, filter: "" }, sources);
  return (
    <>
      Event type{" "}
      {matchTypes(m).map((t) => (
        <code key={t}>{t} </code>
      ))}
      {extras && ` · ${extras}`}
      {m.filter && (
        <>
          <br />
          Filter <code>{m.filter}</code>
        </>
      )}
      {draft.stop && (
        <>
          <br />
          Stop Here: later routes do not take what this one matched.
        </>
      )}
    </>
  );
}

function AddStep({
  open,
  onToggle,
  onAdd,
  steps,
}: {
  open: boolean;
  onToggle: () => void;
  onAdd: (k: StepKind) => void;
  steps: Step[];
}) {
  const full = steps.length >= 20;
  return (
    <div className="notify-link">
      <button
        type="button"
        className="notify-addstep"
        aria-expanded={open}
        disabled={full}
        title={full ? "A route has at most 20 steps" : undefined}
        onClick={onToggle}
      >
        + Add Step
      </button>
      {open && (
        <div className="notify-menu" role="menu">
          {stepKinds.map((k) => {
            const why = stepAllowed(k.kind, steps);
            return (
              <button
                type="button"
                role="menuitem"
                key={k.kind}
                disabled={!!why}
                title={why || undefined}
                onClick={() => onAdd(k.kind)}
              >
                <strong>{k.label}</strong>
                <HelpTip as="span" doc="notify" keep={!!why}>
                  {why || k.about}
                </HelpTip>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

// AddAudience is the Send step's searchable menu of audiences, grouped by
// kind, with how many each reaches now.
function AddAudience({
  audiences,
  taken,
  onAdd,
}: {
  audiences: Audience[] | null;
  taken: string[];
  onAdd: (id: string) => void;
}) {
  const [open, setOpen] = useState(false),
    [q, setQ] = useState("");
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) setOpen(false);
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);
  const live = (audiences ?? []).filter((a) => !a.deletedAt);
  const term = q.trim().toLowerCase();
  const shown = live.filter(
    (a) => !term || audienceLabel(a).toLowerCase().includes(term),
  );
  return (
    <div className="notify-add-audience" ref={ref}>
      <button
        type="button"
        className="small"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        + Add Audience
      </button>
      {open && (
        <div className="notify-menu notify-audience-menu" role="menu">
          {live.length > 0 && (
            <input
              autoFocus
              aria-label="Search audiences"
              placeholder="Search audiences"
              value={q}
              onChange={(e) => setQ(e.target.value)}
            />
          )}
          {audiences === null ? (
            <LoadingPlaceholder
              label="Loading audiences…"
              kind="list"
              rows={3}
              inset
            />
          ) : live.length === 0 ? (
            <p className="muted notify-small">No audiences yet.</p>
          ) : shown.length === 0 ? (
            <p className="muted notify-small">No audience matches.</p>
          ) : (
            audienceKindOrder.map((kind) => {
              const list = shown.filter((a) => a.kind === kind);
              if (!list.length) return null;
              return (
                <div key={kind} className="notify-audience-group">
                  <div className="notify-menu-head">{audienceGroup(kind)}</div>
                  {list.map((a) => {
                    const on = taken.includes(a.id);
                    return (
                      <button
                        type="button"
                        role="menuitem"
                        key={a.id}
                        disabled={on}
                        onClick={() => {
                          onAdd(a.id);
                          setOpen(false);
                          setQ("");
                        }}
                      >
                        <strong>
                          {audienceLabel(a)}
                          {on ? " ✓" : ""}
                        </strong>
                        <span>{reachText(a)}</span>
                      </button>
                    );
                  })}
                </div>
              );
            })
          )}
          <a className="notify-menu-foot" href="#Subscribers?tab=audiences">
            Manage Audiences in Subscribers
          </a>
        </div>
      )}
    </div>
  );
}

function StepMenu({
  first,
  last,
  onMove,
  onRemove,
}: {
  first: boolean;
  last: boolean;
  onMove: (d: number) => void;
  onRemove: () => void;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", close);
    return () => document.removeEventListener("mousedown", close);
  }, [open]);
  const pick = (fn: () => void) => () => {
    setOpen(false);
    fn();
  };
  return (
    <div className="notify-step-menu" ref={ref}>
      <button
        type="button"
        className="icon-button"
        aria-label="Step actions"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <MoreHorizontal size={16} />
      </button>
      {open && (
        <div className="notify-menu right" role="menu">
          <button
            type="button"
            role="menuitem"
            disabled={first}
            onClick={pick(() => onMove(-1))}
          >
            Move Up
          </button>
          <button
            type="button"
            role="menuitem"
            disabled={last}
            onClick={pick(() => onMove(1))}
          >
            Move Down
          </button>
          <button type="button" role="menuitem" onClick={pick(onRemove)}>
            Remove Step
          </button>
        </div>
      )}
    </div>
  );
}

// ---- match -----------------------------------------------------------------

function MatchForm({
  draft,
  setDraft,
  sources,
  environments,
  onDone,
}: {
  draft: RouteDraft;
  setDraft: (d: RouteDraft) => void;
  sources: Record<string, string>;
  environments: Environment[];
  onDone: () => void;
}) {
  const m = draft.match;
  const setMatch = (patch: Partial<RouteDraft["match"]>) =>
    setDraft({ ...draft, match: { ...m, ...patch } });
  const [typeText, setTypeText] = useState("");
  const addTypes = () => {
    const add = splitTypes(typeText).filter((t) => !m.types.includes(t));
    if (add.length) setMatch({ types: [...m.types, ...add] });
    setTypeText("");
  };
  // No action ticked selects every action, so every box shows ticked.
  const ticked = (a: string) => m.actions.length === 0 || m.actions.includes(a);
  const tick = (a: string, on: boolean) => {
    const cur = m.actions.length ? m.actions : actions.map(([v]) => v);
    const next = on ? [...cur, a] : cur.filter((x) => x !== a);
    setMatch({
      actions:
        next.length === actions.length
          ? []
          : actions.map(([v]) => v).filter((v) => next.includes(v)),
    });
  };
  const unused = Object.entries(sources).filter(
    ([id]) => !m.sources.includes(id),
  );
  return (
    <div className="notify-form notify-step-form">
      <div className="notify-two">
        <Field label="Name">
          <input
            value={draft.name}
            maxLength={80}
            onChange={(e) => setDraft({ ...draft, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            value={draft.description}
            placeholder="Optional"
            onChange={(e) =>
              setDraft({ ...draft, description: e.target.value })
            }
          />
        </Field>
      </div>
      <Field
        helpDoc="notify"
        label="Event Types"
        hint="Types or globs such as gitlab.*. None selects every type."
      >
        <div className="notify-chipline">
          <span className="chips">
            {m.types.map((t) => (
              <Chip
                key={t}
                label={t}
                mono
                onRemove={() =>
                  setMatch({ types: m.types.filter((x) => x !== t) })
                }
              />
            ))}
          </span>
          <input
            aria-label="Add event type"
            placeholder="+ Add"
            className="notify-mono"
            value={typeText}
            onChange={(e) => setTypeText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                addTypes();
              }
            }}
            onBlur={addTypes}
          />
        </div>
      </Field>
      <div className="notify-two">
        <Field label="Sources" hint="None selects every source.">
          <div className="notify-chipline">
            <span className="chips">
              {m.sources.map((id) => (
                <Chip
                  key={id}
                  label={sources[id] ?? id}
                  onRemove={() =>
                    setMatch({ sources: m.sources.filter((x) => x !== id) })
                  }
                />
              ))}
            </span>
            {unused.length > 0 && (
              <select
                aria-label="Add source"
                value=""
                onChange={(e) =>
                  e.target.value &&
                  setMatch({ sources: [...m.sources, e.target.value] })
                }
              >
                <option value="">
                  {m.sources.length ? "+ Add Source" : "All Sources"}
                </option>
                {unused.map(([id, name]) => (
                  <option key={id} value={id}>
                    {name}
                  </option>
                ))}
              </select>
            )}
          </div>
        </Field>
        <Field label="Minimum Level">
          <select
            value={m.minLevel}
            onChange={(e) =>
              setMatch({
                minLevel: e.target.value as RouteDraft["match"]["minLevel"],
              })
            }
          >
            <option value="">Any</option>
            {levels.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <fieldset className="notify-choice notify-inline">
        <legend>Actions</legend>
        {actions.map(([v, l]) => (
          <label key={v}>
            <input
              type="checkbox"
              checked={ticked(v)}
              onChange={(e) => tick(v, e.target.checked)}
            />{" "}
            {l}
          </label>
        ))}
      </fieldset>
      <Field
        label="Filter"
        keepHint
        hint={
          'Optional. A template that must render true, such as {{eq .fields.ref "main"}}.'
        }
      >
        <input
          className="notify-mono"
          value={m.filter}
          onChange={(e) => setMatch({ filter: e.target.value })}
        />
      </Field>
      <details
        className="notify-fold"
        open={m.allow.length + m.block.length > 0}
      >
        <summary>Allow and Block</summary>
        <HelpTip doc="notify" className="muted notify-small">
          Servers, Stacks and other subjects to take or leave out.
        </HelpTip>
        <RefList
          label="Only For"
          refs={m.allow}
          onChange={(allow) => setMatch({ allow })}
          environments={environments}
        />
        <RefList
          label="Never For"
          refs={m.block}
          onChange={(block) => setMatch({ block })}
          environments={environments}
        />
      </details>
      <fieldset className="notify-choice">
        <legend>Stop Here</legend>
        <label>
          <input
            type="checkbox"
            checked={draft.stop}
            onChange={(e) => setDraft({ ...draft, stop: e.target.checked })}
          />{" "}
          Routes after this one do not take events it matched
        </label>
      </fieldset>
      <div className="notify-form-end">
        <button type="button" onClick={onDone}>
          Done
        </button>
      </div>
    </div>
  );
}

function Chip({
  label,
  mono,
  struck,
  onRemove,
}: {
  label: string;
  mono?: boolean;
  struck?: boolean;
  onRemove: () => void;
}) {
  return (
    <span
      className={
        "update-chip" +
        (mono ? " notify-mono" : "") +
        (struck ? " notify-struck" : "")
      }
    >
      {label}
      <button
        type="button"
        className="icon-button"
        aria-label={"Remove " + label}
        onClick={onRemove}
      >
        <X size={12} />
      </button>
    </span>
  );
}

// RefList edits Allow or Block: a server by name, or any other subject by
// its kind and ID.
function RefList({
  label,
  refs,
  onChange,
  environments,
}: {
  label: string;
  refs: Ref[];
  onChange: (r: Ref[]) => void;
  environments: Environment[];
}) {
  const [kind, setKind] = useState("environment"),
    [server, setServer] = useState(""),
    [other, setOther] = useState(""),
    [otherId, setOtherId] = useState("");
  const name = (r: Ref) =>
    r.kind === "environment"
      ? `Server ${environments.find((e) => e.id === r.id)?.name ?? r.id}`
      : `${r.kind} ${r.id}`;
  function add() {
    const ref =
      kind === "environment"
        ? server && { kind, id: server }
        : other.trim() &&
          otherId.trim() && { kind: other.trim(), id: otherId.trim() };
    if (ref && !refs.some((r) => r.kind === ref.kind && r.id === ref.id)) {
      onChange([...refs, ref]);
      setServer("");
      setOtherId("");
    }
  }
  return (
    <fieldset className="notify-choice">
      <legend>{label}</legend>
      <span className="chips">
        {refs.length === 0 && <span className="muted">None</span>}
        {refs.map((r) => (
          <Chip
            key={r.kind + r.id}
            label={name(r)}
            onRemove={() => onChange(refs.filter((x) => x !== r))}
          />
        ))}
      </span>
      <div className="notify-copy">
        <select
          aria-label={label + " kind"}
          value={kind}
          onChange={(e) => setKind(e.target.value)}
        >
          <option value="environment">Server</option>
          <option value="other">Other Subject</option>
        </select>
        {kind === "environment" ? (
          <select
            aria-label={label + " server"}
            value={server}
            onChange={(e) => setServer(e.target.value)}
          >
            <option value="">Choose…</option>
            {environments.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        ) : (
          <>
            <input
              aria-label={label + " subject kind"}
              placeholder="Kind, such as stack"
              value={other}
              onChange={(e) => setOther(e.target.value)}
            />
            <input
              aria-label={label + " subject ID"}
              placeholder="ID"
              value={otherId}
              onChange={(e) => setOtherId(e.target.value)}
            />
          </>
        )}
        <button type="button" className="small" onClick={add}>
          Add
        </button>
      </div>
    </fieldset>
  );
}

// ---- steps -----------------------------------------------------------------

const units: [number, string][] = [
  [1, "seconds"],
  [60, "minutes"],
  [3600, "hours"],
];
function unitOf(seconds: number, min = 1) {
  for (const [u] of [...units].reverse())
    if (u >= min && seconds % u === 0 && seconds >= u) return u;
  return min;
}

// DurationInput edits a number of seconds as a count and a unit.
function DurationInput({
  label,
  seconds,
  onChange,
  min = 1,
}: {
  label: string;
  seconds: number;
  onChange: (s: number) => void;
  min?: number;
}) {
  const [unit, setUnit] = useState(() => unitOf(seconds, min));
  return (
    <div className="notify-copy">
      <input
        type="number"
        aria-label={label}
        min={1}
        value={Math.round(seconds / unit) || ""}
        onChange={(e) => onChange(Math.max(0, Number(e.target.value)) * unit)}
        className="notify-num"
      />
      <select
        aria-label={label + " unit"}
        value={unit}
        onChange={(e) => {
          const u = Number(e.target.value);
          onChange(Math.round(seconds / unit) * u);
          setUnit(u);
        }}
      >
        {units
          .filter(([u]) => u >= min)
          .map(([u, l]) => (
            <option key={u} value={u}>
              {l}
            </option>
          ))}
      </select>
    </div>
  );
}

function StepForm({
  step,
  setStep,
  channels,
  names,
  audiences,
  groups,
  policies,
  flows,
  onRemove,
  onDone,
}: {
  step: Step;
  setStep: (s: Step) => void;
  channels: Channel[];
  names: Record<string, ChannelRef>;
  audiences: Audience[] | null;
  groups: Record<string, AudienceRef>;
  policies: Policy[];
  flows: FlowChoice[] | null;
  onRemove: () => void;
  onDone: () => void;
}) {
  const set = (patch: Partial<Step>) => setStep({ ...step, ...patch });
  let fields: ReactNode = null;
  switch (step.kind) {
    case "filter":
      fields = (
        <Field
          label="Expression"
          keepHint
          hint={
            'Go on only when it renders true, such as {{eq .fields.ref "main"}}.'
          }
        >
          <textarea
            className="notify-mono"
            rows={3}
            value={step.expression ?? ""}
            onChange={(e) => set({ expression: e.target.value })}
          />
        </Field>
      );
      break;
    case "delay":
      fields = (
        <>
          <Field label="Wait" hint="5 seconds to 24 hours.">
            <DurationInput
              label="Wait"
              seconds={step.seconds ?? 0}
              onChange={(seconds) => set({ seconds })}
            />
          </Field>
          <label>
            <input
              type="checkbox"
              checked={!!step.cancelIfResolved}
              onChange={(e) => set({ cancelIfResolved: e.target.checked })}
            />{" "}
            Cancel If Resolved: a resolution meanwhile stops the run
          </label>
        </>
      );
      break;
    case "throttle":
      fields = (
        <>
          <div className="notify-two">
            <Field label="Limit" hint="1 to 1000 sends.">
              <input
                type="number"
                min={1}
                max={1000}
                className="notify-num"
                value={step.limit ?? ""}
                onChange={(e) => set({ limit: Number(e.target.value) })}
              />
            </Field>
            <Field label="Window" hint="1 minute to 24 hours.">
              <DurationInput
                label="Window"
                min={60}
                seconds={step.windowSeconds ?? 0}
                onChange={(windowSeconds) => set({ windowSeconds })}
              />
            </Field>
          </div>
          <Field
            helpDoc="notify"
            label="Group By"
            hint="Optional. A template; each value has its own limit. Default the event type and subject."
          >
            <input
              className="notify-mono"
              value={step.groupBy ?? ""}
              onChange={(e) => set({ groupBy: e.target.value })}
            />
          </Field>
        </>
      );
      break;
    case "quiet_hours": {
      const days = step.days ?? [];
      fields = (
        <>
          <Field label="Time Zone" hint="A zone name such as Europe/Amsterdam.">
            <input
              value={step.timezone ?? ""}
              list="notify-zones"
              onChange={(e) => set({ timezone: e.target.value })}
            />
          </Field>
          <Zones />
          <fieldset className="notify-choice notify-inline">
            <legend>Days</legend>
            {inWeekOrder(weekdays).map(([d, i]) => (
              <label key={d}>
                <input
                  type="checkbox"
                  checked={days.includes(i)}
                  onChange={(e) =>
                    set({
                      days: e.target.checked
                        ? [...days, i].sort()
                        : days.filter((x) => x !== i),
                    })
                  }
                />{" "}
                {d}
              </label>
            ))}
          </fieldset>
          <div className="notify-two">
            <Field label="Start">
              <input
                type="time"
                value={step.start ?? ""}
                onChange={(e) => set({ start: clockOf(e.target.value) })}
              />
            </Field>
            <Field label="End" hint="Before Start to cross midnight.">
              <input
                type="time"
                value={step.end ?? ""}
                onChange={(e) => set({ end: clockOf(e.target.value) })}
              />
            </Field>
          </div>
          <label>
            <input
              type="checkbox"
              checked={step.criticalOverrides !== false}
              onChange={(e) => set({ criticalOverrides: e.target.checked })}
            />{" "}
            Critical Overrides Quiet Hours
          </label>
        </>
      );
      break;
    }
    case "digest":
      fields = (
        <>
          <Field
            helpDoc="notify"
            label="Window"
            hint="Opens with the first event and closes on time. The steps after this one then run once, listing every event."
          >
            <select
              value={step.windowSeconds ?? 3600}
              onChange={(e) => set({ windowSeconds: Number(e.target.value) })}
            >
              {digestWindows.map(([s, l]) => (
                <option key={s} value={s}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <Field
            helpDoc="notify"
            label="Group By"
            hint="Empty: the event type and subject. Or a template such as {{.fields.project}}."
          >
            <input
              className="notify-mono"
              value={step.groupBy ?? ""}
              onChange={(e) => set({ groupBy: e.target.value })}
            />
          </Field>
          <Check
            checked={step.criticalOverrides !== false}
            onChange={(v) => set({ criticalOverrides: v })}
            label="Critical Events Skip the Digest"
            hint="A critical event goes on at once, on its own, and is not listed again in the digest."
          />
          <Check
            checked={!!step.cancelIfResolved}
            onChange={(v) => set({ cancelIfResolved: v })}
            label="Leave Out Resolved Events"
            hint="An event resolved before the digest goes out is left out of it. If all of them are resolved, nothing is sent."
          />
          <Check
            checked={!!step.perSubscriber}
            onChange={(v) => set({ perSubscriber: v })}
            label="Per Subscriber"
            hint="One digest for each person the next Send step reaches, using their own Digest preference. Channels keep the route's window."
          />
        </>
      );
      break;
    case "escalate":
      fields = <EscalateFields step={step} set={set} policies={policies} />;
      break;
    case "run_flow":
      fields = <RunFlowFields step={step} set={set} flows={flows} />;
      break;
    case "send": {
      const chosen = step.channels ?? [];
      const free = channels.filter((c) => !chosen.includes(c.id));
      const picked = step.audiences ?? [];
      fields = (
        <>
          <Field
            helpDoc="notify"
            label="Channels"
            hint="Shared places such as a team chat. Up to 20. A disabled Channel is skipped and the trace says so."
          >
            <div className="notify-chipline">
              <span className="chips">
                {chosen.map((id) => (
                  <Chip
                    key={id}
                    label={
                      names[id]
                        ? `${names[id].name} · ${kindLabel(names[id].kind)}`
                        : "Missing Channel"
                    }
                    onRemove={() =>
                      set({ channels: chosen.filter((x) => x !== id) })
                    }
                  />
                ))}
              </span>
              {chosen.length < 20 && free.length > 0 && (
                <select
                  aria-label="Add Channel"
                  value=""
                  onChange={(e) =>
                    e.target.value &&
                    set({ channels: [...chosen, e.target.value] })
                  }
                >
                  <option value="">+ Add Channel</option>
                  {free.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name} · {kindLabel(c.kind)}
                      {c.enabled ? "" : " (disabled)"}
                    </option>
                  ))}
                </select>
              )}
            </div>
          </Field>
          <Field
            helpDoc="notify"
            label="Audiences"
            hint="People reached through their own contact methods. Each person gets one message. Up to 20."
          >
            <div className="notify-chipline">
              <span className="chips">
                {picked.map((id) => {
                  const a = groups[id];
                  return (
                    <Chip
                      key={id}
                      label={
                        a
                          ? audienceLabel(a) + (a.trashed ? " · In Trash" : "")
                          : "Missing Audience"
                      }
                      struck={!a || a.trashed}
                      onRemove={() =>
                        set({ audiences: picked.filter((x) => x !== id) })
                      }
                    />
                  );
                })}
              </span>
              {picked.length < 20 && (
                <AddAudience
                  audiences={audiences}
                  taken={picked}
                  onAdd={(id) => set({ audiences: [...picked, id] })}
                />
              )}
            </div>
          </Field>
          <div>
            <label>
              <input
                type="checkbox"
                checked={!!step.required}
                onChange={(e) => set({ required: e.target.checked })}
              />{" "}
              Required
            </label>
            <HelpTip doc="notify" className="muted notify-small">
              Sends past subscribers' minimum level and mute, for notices such
              as security warnings.
            </HelpTip>
          </div>
          <details className="notify-fold" open={!!(step.subject || step.body)}>
            <summary>Message</summary>
            <HelpTip doc="notify" className="muted notify-small">
              Left empty, each format's template or the standard text is used.
            </HelpTip>
            <Field label="Subject">
              <input
                value={step.subject ?? ""}
                maxLength={1000}
                onChange={(e) => set({ subject: e.target.value })}
              />
            </Field>
            <Field label="Body">
              <textarea
                className="notify-mono"
                rows={5}
                value={step.body ?? ""}
                onChange={(e) => set({ body: e.target.value })}
              />
            </Field>
          </details>
        </>
      );
      break;
    }
  }
  return (
    <div className="notify-form notify-step-form">
      {fields}
      <div className="notify-form-end">
        <button type="button" onClick={onRemove}>
          Remove Step
        </button>
        <button type="button" onClick={onDone}>
          Done
        </button>
      </div>
    </div>
  );
}

// Check is a checkbox with its label and a hint under it.
function Check({
  checked,
  onChange,
  label,
  hint,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: string;
  hint: string;
}) {
  return (
    <div>
      <label>
        <input
          type="checkbox"
          checked={checked}
          onChange={(e) => onChange(e.target.checked)}
        />{" "}
        {label}
      </label>
      <HelpTip doc="notify" className="muted notify-small">
        {hint}
      </HelpTip>
    </div>
  );
}

// EscalateFields are the Escalate step's settings, with who the chosen
// policy pages now.
function EscalateFields({
  step,
  set,
  policies,
}: {
  step: Step;
  set: (patch: Partial<Step>) => void;
  policies: Policy[];
}) {
  const [detail, setDetail] = useState<Policy | undefined>();
  const id = step.policyId ?? "";
  useEffect(() => {
    setDetail(undefined);
    if (!id || !serves(currentEdition(), "incidents")) return;
    let live = true;
    api<Policy>(`/escalation-policies/${id}`)
      .then((p) => live && setDetail(p))
      .catch(() => live && setDetail(undefined));
    return () => {
      live = false;
    };
  }, [id]);
  const missing = !!id && !policies.some((p) => p.id === id);
  return (
    <>
      <Field
        label="Escalation Policy"
        keepHint={missing || (!!id && !!onCallText(detail))}
        hint={
          missing
            ? "This policy no longer exists: incidents open with none, and nobody is paged."
            : id
              ? onCallText(detail) || "Who it pages is set on the policy."
              : "Without a policy, nobody is paged."
        }
      >
        <div className="notify-copy">
          <select
            value={id}
            onChange={(e) => set({ policyId: e.target.value })}
          >
            <option value="">No Policy</option>
            {missing && <option value={id}>Missing Policy</option>}
            {policies.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
          {id && !missing && (
            <a href="#Escalation%20policies" className="notify-small">
              Open Policy
            </a>
          )}
        </div>
      </Field>
      <Field
        helpDoc="notify"
        label="Severity"
        hint="From the event's level: Critical opens SEV2, Warning SEV3, Info SEV4."
      >
        <select
          value={step.severity ?? 0}
          onChange={(e) => set({ severity: Number(e.target.value) })}
        >
          {severityChoices.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
      </Field>
      <Field
        helpDoc="notify"
        label="Incident Title"
        hint="A template over the event. Leave empty for the event's title."
      >
        <input
          className="notify-mono"
          placeholder="{{.title}}"
          value={step.title ?? ""}
          onChange={(e) => set({ title: e.target.value })}
        />
      </Field>
      <Field
        helpDoc="notify"
        label="Join an Open Incident Within"
        hint="Another event in the same group joins the open incident instead of opening a new one."
      >
        <select
          value={step.joinMinutes ?? 60}
          onChange={(e) => set({ joinMinutes: Number(e.target.value) })}
        >
          {joinChoices.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
      </Field>
      <Field
        helpDoc="notify"
        label="Group By"
        hint="Optional. A template; leave empty for the event type and subject."
      >
        <input
          className="notify-mono"
          value={step.groupBy ?? ""}
          onChange={(e) => set({ groupBy: e.target.value })}
        />
      </Field>
      <Check
        checked={!!step.resolveWithEvent}
        onChange={(v) => set({ resolveWithEvent: v })}
        label="Resolve the Incident When the Event Resolves"
        hint="Only when every event that joined it has resolved. Off, someone resolves it in Incidents."
      />
      <Check
        checked={!!step.waitForAck}
        onChange={(v) => set({ waitForAck: v })}
        label="Wait for Acknowledgement"
        hint="Holds the steps after this one until the incident is acknowledged. Off, they run at once."
      />
    </>
  );
}

// RunFlowFields are the Run Flow step's settings: the Flow, who it runs
// as, and whether it has the Notification Event trigger it starts at.
function RunFlowFields({
  step,
  set,
  flows,
}: {
  step: Step;
  set: (patch: Partial<Step>) => void;
  flows: FlowChoice[] | null;
}) {
  const id = step.flowId ?? "";
  const [ready, setReady] = useState<boolean | null>(null);
  useEffect(() => {
    setReady(null);
    if (!id || !serves(currentEdition(), "flows")) return;
    let live = true;
    api<{
      kind?: string;
      graph?: {
        nodes?: { type: string; settings?: { disabled?: boolean } }[];
      };
    }>(`/flows/${encodeURIComponent(id)}`)
      .then(
        (f) =>
          live &&
          setReady(
            !!f.graph?.nodes?.some(
              (n) => n.type === "trigger.notify" && !n.settings?.disabled,
            ),
          ),
      )
      .catch(() => live && setReady(null));
    return () => {
      live = false;
    };
  }, [id]);
  const flow = flows?.find((f) => f.id === id);
  const missing = !!id && flows !== null && !flow;
  const open = id && !missing && (
    <a href={`#Flows?flow=${encodeURIComponent(id)}`} className="notify-small">
      Open Flow
    </a>
  );
  const hint = missing
    ? "This Flow no longer exists: the step fails on each event."
    : flow?.updatedBy
      ? `Graph Flows with a Notification Event trigger. It runs as ${flow.updatedBy}, who last saved it.`
      : "Graph Flows with a Notification Event trigger. It runs as whoever last saved the Flow.";
  return (
    <>
      <Field label="Flow" keepHint hint={hint}>
        <div className="notify-copy">
          <select
            value={id}
            disabled={flows === null}
            onChange={(e) => set({ flowId: e.target.value })}
          >
            <option value="">{flows === null ? "Loading…" : "No Flow"}</option>
            {missing && <option value={id}>Missing Flow</option>}
            {(flows ?? []).map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
          {open}
        </div>
      </Field>
      {flow && ready === false && (
        <p className="notify-small">
          <Status tone="warn">No Notification Event Trigger</Status> Add one to
          the Flow and save it, or the step fails on each event.
        </p>
      )}
      <Field
        helpDoc="notify"
        label="The Flow Receives"
        hint="One item: the event as templates read it, such as $json.fields.policy."
      >
        <code className="notify-mono">
          type, severity, action, title, body, link, dedupKey, subject, fields,
          source, receivedAt
        </code>
      </Field>
    </>
  );
}

let zoneList: string[] | null = null;
function Zones() {
  if (!zoneList) {
    const intl = Intl as unknown as {
      supportedValuesOf?: (k: string) => string[];
    };
    zoneList = intl.supportedValuesOf?.("timeZone") ?? ["UTC"];
  }
  return (
    <datalist id="notify-zones">
      {zoneList.map((z) => (
        <option key={z} value={z} />
      ))}
    </datalist>
  );
}

// ---- simulate --------------------------------------------------------------

type Simulation = { routes: RouteTrace[] };

// Simulate runs a recorded event through the route as edited, without
// sending or recording anything.
function Simulate({ draft }: { draft: RouteDraft }) {
  const [events, setEvents] = useState<NotifyEvent[] | null>(null),
    [eventId, setEventId] = useState(0),
    [result, setResult] = useState<RouteTrace | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ events: NotifyEvent[] }>("/notify/events?limit=25")
      .then((p) => {
        setEvents(p.events);
        setEventId(p.events[0]?.id ?? 0);
      })
      .catch((e) => setError(message(e)));
  }, []);
  const input = JSON.stringify(draft);
  useEffect(() => {
    if (!eventId) return;
    let live = true;
    const t = setTimeout(async () => {
      try {
        const d = JSON.parse(input) as RouteDraft;
        const r = await api<Simulation>("/notify/routes/simulate", "POST", {
          eventId,
          route: {
            ...d,
            name: d.name.trim() || "Unsaved route",
            enabled: true,
          },
        });
        if (!live) return;
        setResult(r.routes[0] ?? null);
        setError("");
      } catch (e) {
        if (live) {
          setResult(null);
          setError(message(e));
        }
      }
    }, 500);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [eventId, input]);
  return (
    <Panel title="Simulate" className="notify-simulate">
      <div className="notify-form">
        <Field label="Event">
          <select
            value={eventId}
            disabled={!events?.length}
            onChange={(e) => setEventId(Number(e.target.value))}
          >
            {!events && <option value={0}>Loading…</option>}
            {events?.length === 0 && <option value={0}>No events yet</option>}
            {events?.map((e) => (
              <option key={e.id} value={e.id}>
                {when(e.receivedAt)} · {e.title || e.type}
              </option>
            ))}
          </select>
        </Field>
        <ErrorBox error={error} />
        {result && (
          <ul className="notify-trace compact">
            {!result.matched ? (
              <li>
                <Status tone="unknown">
                  Not matched: {result.reason || "no reason given"}
                </Status>
              </li>
            ) : (
              result.trace.map((t, i) => (
                <li key={i}>
                  <Status tone={decisionTone(t.decision)}>
                    {t.kind === "match"
                      ? t.detail.charAt(0).toUpperCase() + t.detail.slice(1)
                      : `${stepLabel(t.kind)}: ${t.detail}`}
                  </Status>
                </li>
              ))
            )}
          </ul>
        )}
        <HelpTip doc="notify" className="muted notify-small">
          Nothing is sent while simulating.
        </HelpTip>
      </div>
    </Panel>
  );
}
