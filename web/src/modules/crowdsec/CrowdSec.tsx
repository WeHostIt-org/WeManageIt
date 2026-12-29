import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Ban, Plug, RefreshCw, Settings2, ShieldCheck } from "lucide-react";
import { api, message, type Environment, type User } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  tabKeys,
  Ago,
  MetricStrip,
  Panel,
  Status,
} from "../../components/workspace";
import BarChart from "../../components/BarChart";
import { oldestRead } from "../../components/ScoreBasis";
import { HelpTip } from "../../components/HelpTip";
import { CrowdSecManage } from "./Manage";
import {
  decisionPoints,
  eventText,
  filterDecisions,
  hourlyBars,
  isTarget,
  opText,
  originText,
  requestText,
  stateText,
  type Connection,
  type CrowdSecEvent,
  type CrowdSecRequest,
  type Decision,
  type Fleet,
  type ServerCrowdSec,
  type Settings,
  type Tally,
  broadRange,
} from "./model";
import { SettingScope } from "../../components/SettingsSection";

const canAct = (u: User) => u.role === "admin" || u.role === "operator";

/** DecisionChart shows new decisions per day over a week. */
export function DecisionChart({
  points,
  label,
  at,
}: {
  points: { at: string; decisions: number }[];
  label: string;
  at?: string;
}) {
  const bars = hourlyBars(decisionPoints(points));
  if (!bars.values.some((v) => v > 0))
    return <p className="panel-text">No new decisions in the last 7 days.</p>;
  return (
    <BarChart
      label={label}
      categories={bars.categories}
      series={[{ label: "New decisions", values: bars.values }]}
      at={at}
    />
  );
}

/** Requests lists Ban, Unban and reviewed changes with their state. */
export function Requests({ list }: { list: CrowdSecRequest[] }) {
  const [cancelError, setCancelError] = useState("");
  if (!list.length) return <p className="panel-note">No requests yet.</p>;
  // A plan waiting for approval or in the queue can be cancelled by whoever
  // asked for it or an administrator.
  async function cancelPlan(r: CrowdSecRequest) {
    setCancelError("");
    try {
      await api(
        `/environments/${String(r.params.server)}/crowdsec/plans/${String(r.params.plan)}/cancel`,
        "POST",
      );
    } catch (e) {
      setCancelError(message(e));
    }
  }
  return (
    <div className="table-scroll">
      <ErrorBox error={cancelError} />
      <table aria-label="CrowdSec requests">
        <thead>
          <tr>
            <th>Request</th>
            <th>Where</th>
            <th>By</th>
            <th>When</th>
            <th>State</th>
          </tr>
        </thead>
        <tbody>
          {list.map((r) => {
            const failed = r.steps.filter((s) => s.state === "failed");
            const what = r.value || String(r.params.name ?? "");
            return (
              <tr key={r.id}>
                <td>
                  {opText(r.op)} {what && <code>{what}</code>}
                </td>
                <td>
                  {r.steps.length === 1
                    ? r.steps[0].name
                    : `${r.steps.length} places`}
                </td>
                <td>{r.requestedBy}</td>
                <td>
                  <Ago at={r.createdAt} />
                </td>
                <td
                  title={
                    failed
                      .map((s) => `${s.name}: ${s.message ?? ""}`)
                      .join("\n") || undefined
                  }
                >
                  <Status
                    tone={
                      r.state === "done"
                        ? "good"
                        : r.state === "failed" || r.state === "partial"
                          ? "bad"
                          : r.state === "rejected"
                            ? "neutral"
                            : "warn"
                    }
                  >
                    {requestText(r)}
                  </Status>
                  {r.op === "plan-apply" &&
                    (r.state === "approval" || r.state === "queued") && (
                      <button
                        type="button"
                        className="link-button"
                        onClick={() => void cancelPlan(r)}
                      >
                        Cancel Plan
                      </button>
                    )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** requested says what happened to a request just made. */
export function requested(r: CrowdSecRequest) {
  const what =
    `${opText(r.op)} ${r.value || String(r.params.name ?? "")}`.trim();
  return r.state === "approval"
    ? `${what} is waiting for approval in Approvals.`
    : `${what} is running; the result appears below.`;
}

type Place = { kind: "server" | "connection"; id: string; name: string };

/** ActionDialog bans or unbans an address or range, after a confirmation
 * naming the target and where. */
export function ActionDialog({
  op,
  path,
  value: fixed,
  places,
  onClose,
  onDone,
}: {
  op: "ban" | "unban";
  path: string;
  value?: string;
  places?: Place[];
  onClose: () => void;
  onDone: (r: CrowdSecRequest) => void;
}) {
  const [value, setValue] = useState(fixed ?? ""),
    [duration, setDuration] = useState("4h"),
    [type, setType] = useState("ban"),
    [reason, setReason] = useState(""),
    [chosen, setChosen] = useState<string[]>(places?.map((p) => p.id) ?? []),
    [confirming, setConfirming] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const target = value.trim();
  const valid = isTarget(target) && (!places || chosen.length > 0);
  const where = places
    ? chosen.length === 1
      ? (places.find((p) => p.id === chosen[0])?.name ?? "1 place")
      : `${chosen.length} places`
    : "this Server";
  const verb = op === "ban" ? "Ban" : "Unban";
  async function submit() {
    setBusy(true);
    setError("");
    try {
      const body: Record<string, unknown> = { value: target, confirm: target };
      if (op === "ban") Object.assign(body, { duration, type, reason });
      if (places) {
        body.servers = chosen.filter((id) =>
          places.some((p) => p.id === id && p.kind === "server"),
        );
        body.connections = chosen.filter((id) =>
          places.some((p) => p.id === id && p.kind === "connection"),
        );
      }
      onDone(await api<CrowdSecRequest>(path, "POST", body));
    } catch (e) {
      setError(message(e));
      setConfirming(false);
    } finally {
      setBusy(false);
    }
  }
  if (confirming)
    return (
      <Modal title={`${verb} ${target}?`} onClose={onClose}>
        <p>
          {op === "ban" ? (
            <>
              CrowdSec will {type === "ban" ? "block" : `apply ${type} to`}{" "}
              <code>{target}</code> on {where} for {duration}.
            </>
          ) : (
            <>
              <code>{target}</code> can reach {where} again until CrowdSec
              decides on it anew.
            </>
          )}{" "}
          The request may wait for an approval.
        </p>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button onClick={() => setConfirming(false)}>Back</button>
          <button
            className={op === "ban" ? "danger" : "primary"}
            disabled={busy}
            onClick={() => void submit()}
          >
            {busy ? "Sending…" : `${verb} ${target}`}
          </button>
        </div>
      </Modal>
    );
  return (
    <Modal
      title={op === "ban" ? "Ban Address" : "Unban Address"}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      <div className="form-grid">
        <Field
          helpDoc="crowdsec"
          label="Address or Range"
          hint="Such as 203.0.113.5 or 203.0.113.0/24."
        >
          <input
            value={value}
            autoFocus={!fixed}
            readOnly={!!fixed}
            placeholder="203.0.113.5"
            onChange={(e) => setValue(e.target.value)}
          />
        </Field>
        {op === "ban" && (
          <>
            <Field label="Duration" hint="Such as 30m, 4h or 7d.">
              <input
                value={duration}
                onChange={(e) => setDuration(e.target.value)}
              />
            </Field>
            <Field label="Remedy">
              <select value={type} onChange={(e) => setType(e.target.value)}>
                <option value="ban">Ban</option>
                <option value="captcha">Captcha</option>
                <option value="throttle">Throttle</option>
              </select>
            </Field>
            <Field label="Reason">
              <input
                value={reason}
                maxLength={200}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
          </>
        )}
      </div>
      {places && (
        <fieldset>
          <legend>Where</legend>
          {places.map((p) => (
            <label key={p.id} className="check">
              <input
                type="checkbox"
                checked={chosen.includes(p.id)}
                onChange={(e) =>
                  setChosen(
                    e.target.checked
                      ? [...chosen, p.id]
                      : chosen.filter((c) => c !== p.id),
                  )
                }
              />
              {p.name}
              {p.kind === "connection" ? " (Local API)" : ""}
            </label>
          ))}
        </fieldset>
      )}
      <p>
        WeManageIt's own addresses, yours and the Never Ban list are refused.
      </p>
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className={op === "ban" ? "danger" : "primary"}
          disabled={!valid}
          onClick={() => setConfirming(true)}
        >
          Continue
        </button>
      </div>
    </Modal>
  );
}

/** DecisionTable lists active decisions, with Unban when allowed. */
function DecisionTable({
  list,
  showPlace,
  onUnban,
}: {
  list: Decision[];
  showPlace?: boolean;
  onUnban?: (d: Decision) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="Active decisions">
        <thead>
          <tr>
            <th>Value</th>
            {showPlace && <th>Where</th>}
            <th>Remedy</th>
            <th>Scenario</th>
            <th>Origin</th>
            <th>Country</th>
            <th>Ends</th>
            {onUnban && <th aria-label="Actions" />}
          </tr>
        </thead>
        <tbody>
          {list.slice(0, 2000).map((d) => (
            <tr key={d.source + d.id}>
              <td>
                <code>{d.value}</code>
                {d.simulated && <span className="muted"> (simulated)</span>}
              </td>
              {showPlace && <td>{d.place}</td>}
              <td>{d.type}</td>
              <td>{d.scenario}</td>
              <td>{originText(d.origin)}</td>
              <td>{d.country || "Unknown"}</td>
              <td>{d.until ? <Ago at={d.until} /> : "Unknown"}</td>
              {onUnban && (
                <td>
                  <button type="button" onClick={() => onUnban(d)}>
                    Unban
                  </button>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
      {list.length > 2000 && (
        <p className="panel-note">
          Showing 2,000 of {list.length}; search to narrow them.
        </p>
      )}
    </div>
  );
}

/** ChangeDialog asks for a reviewed change on a Server, confirmed by
 * naming what it changes. */
function ChangeDialog({
  environment,
  serverName,
  op,
  name,
  allowlists,
  onClose,
  onDone,
}: {
  environment: string;
  serverName: string;
  op:
    | "allowlist-add"
    | "allowlist-remove"
    | "hub-upgrade"
    | "bouncer-delete"
    | "machine-delete";
  name?: string;
  allowlists: string[];
  onClose: () => void;
  onDone: (r: CrowdSecRequest) => void;
}) {
  const [list, setList] = useState(name ?? allowlists[0] ?? ""),
    [value, setValue] = useState(""),
    [comment, setComment] = useState(""),
    [confirm, setConfirm] = useState(""),
    [broadOK, setBroadOK] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const allow = op === "allowlist-add" || op === "allowlist-remove";
  const broad = op === "allowlist-add" && broadRange(value);
  const want = allow
    ? value.trim()
    : op === "hub-upgrade"
      ? serverName
      : (name ?? "");
  async function submit() {
    setBusy(true);
    setError("");
    try {
      onDone(
        await api<CrowdSecRequest>(
          `/environments/${environment}/crowdsec/changes`,
          "POST",
          {
            op,
            name: allow ? list : name,
            value: value.trim(),
            comment,
            confirm: confirm.trim(),
            acknowledgeBroad: broadOK,
          },
        ),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={opText(op).replace(/\b\w/g, (c) => c.toUpperCase())}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      <div className="form-grid">
        {allow && (
          <>
            <Field label="Allowlist">
              <select value={list} onChange={(e) => setList(e.target.value)}>
                {allowlists.map((a) => (
                  <option key={a}>{a}</option>
                ))}
              </select>
            </Field>
            <Field label="Address or Range">
              <input value={value} onChange={(e) => setValue(e.target.value)} />
            </Field>
            {op === "allowlist-add" && (
              <Field label="Why" hint="Kept with the entry as a record.">
                <input
                  value={comment}
                  maxLength={200}
                  onChange={(e) => setComment(e.target.value)}
                />
              </Field>
            )}
          </>
        )}
        <Field label={`Type ${want || "the value"} to confirm`}>
          <input value={confirm} onChange={(e) => setConfirm(e.target.value)} />
        </Field>
      </div>
      {broad && (
        <>
          <p className="inline-error" role="alert">
            This range is very broad: CrowdSec never acts on any address in it.
          </p>
          <label className="check">
            <input
              type="checkbox"
              checked={broadOK}
              onChange={(e) => setBroadOK(e.target.checked)}
            />{" "}
            Allow the Broad Range
          </label>
        </>
      )}
      <p>
        {op === "hub-upgrade"
          ? "Updating hub items can change detections. The Change Calendar is asked first."
          : "The change waits for an approval unless reviews are turned off."}
      </p>
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={
            busy ||
            !want ||
            confirm.trim() !== want ||
            (op === "allowlist-add" && (!comment.trim() || (broad && !broadOK)))
          }
          onClick={() => void submit()}
        >
          {busy ? "Sending…" : "Ask for Change"}
        </button>
      </div>
    </Modal>
  );
}

/** BouncerDialog adds a bouncer and shows its key once. */
function BouncerDialog({
  environment,
  onClose,
}: {
  environment: string;
  onClose: () => void;
}) {
  const [name, setName] = useState(""),
    [key, setKey] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit() {
    setBusy(true);
    setError("");
    try {
      const r = await api<{ name: string; key: string }>(
        `/environments/${environment}/crowdsec/bouncers`,
        "POST",
        { name: name.trim() },
      );
      setKey(r.key);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal closeOnBackdrop={false} title="Add Bouncer" onClose={onClose}>
      <ErrorBox error={error} />
      {key ? (
        <>
          <p>
            Copy this key now: WeManageIt keeps no copy and cannot show it
            again.
          </p>
          <Field label="Bouncer API Key">
            <input value={key} readOnly onFocus={(e) => e.target.select()} />
          </Field>
          <div className="form-actions">
            <button className="primary" onClick={onClose}>
              Done
            </button>
          </div>
        </>
      ) : (
        <>
          <Field
            label="Name"
            hint="Letters, digits, dots, dashes and underscores."
          >
            <input
              value={name}
              autoFocus
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <button onClick={onClose}>Cancel</button>
            <button
              className="primary"
              disabled={busy || !/^[A-Za-z0-9_.@-]{1,128}$/.test(name.trim())}
              onClick={() => void submit()}
            >
              {busy ? "Adding…" : "Add Bouncer"}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}

/** ServerCrowdSec is a Server's CrowdSec tab: decisions, alerts, bouncers,
 * machines, hub and allowlists, with Ban, Unban and reviewed changes. */
export function ServerCrowdSec({
  environment,
  user,
}: {
  environment: Environment;
  user: User;
}) {
  const id = environment.id;
  const [data, setData] = useState<ServerCrowdSec | null>(null),
    [events, setEvents] = useState<CrowdSecEvent[] | null>(null),
    [view, setView] = useState<
      "decisions" | "alerts" | "components" | "history" | "manage"
    >("decisions"),
    [query, setQuery] = useState(""),
    [action, setAction] = useState<{
      op: "ban" | "unban";
      value?: string;
    } | null>(null),
    [change, setChange] = useState<{
      op: Parameters<typeof ChangeDialog>[0]["op"];
      name?: string;
    } | null>(null),
    [bouncer, setBouncer] = useState(false),
    [refreshing, setRefreshing] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setData(await api<ServerCrowdSec>(`/environments/${id}/crowdsec`));
      if (view === "history")
        setEvents(
          await api<CrowdSecEvent[]>(
            `/environments/${id}/crowdsec/events?limit=500`,
          ),
        );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [id, view]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(
    [`api:/environments/${id}/crowdsec`, "api:/crowdsec/requests"],
    load,
    {
      dirty: () => !!action || !!change || bouncer,
    },
  );
  async function refresh() {
    setRefreshing(true);
    try {
      setData(
        await api<ServerCrowdSec>(
          `/environments/${id}/crowdsec/refresh`,
          "POST",
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setRefreshing(false);
    }
  }
  const decisions = useMemo(
    () => filterDecisions(data?.decisions ?? [], query, ""),
    [data, query],
  );
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading CrowdSec…" />
    );
  const state = stateText(data.state, data.message);
  const act = canAct(user) && data.state === "ok";
  const admin = user.role === "admin" && data.state === "ok";
  const empty =
    !data.hostManagement && data.state === "unknown"
      ? "Turn on host management on the Host tab: WeManageIt reads CrowdSec through the agent."
      : data.state === "not_installed"
        ? "CrowdSec is not installed on this Server, on the host or in a container."
        : data.state === "unavailable"
          ? data.message
          : data.state === "unknown"
            ? "CrowdSec has not been read yet. Refresh reads it now."
            : "";
  const done = (r: CrowdSecRequest) => {
    setAction(null);
    setChange(null);
    setNotice(requested(r));
    void load();
  };
  return (
    <div className="scoped-module">
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <MetricStrip
        label="CrowdSec summary"
        items={[
          {
            label: "CrowdSec",
            value: <Status tone={state.tone}>{state.text}</Status>,
            detail: data.version
              ? `Version ${data.version}${data.lapi ? " · Local API here" : ""}`
              : undefined,
          },
          {
            label: "Active Decisions",
            value: data.decisions.length + (data.more ? "+" : ""),
          },
          { label: "Alerts in 24 Hours", value: data.alerts.length },
          {
            label: "Last Read",
            value: data.checkedAt ? <Ago at={data.checkedAt} /> : "Never",
          },
        ]}
      />
      <div className="toolbar">
        <button
          type="button"
          onClick={() => void refresh()}
          disabled={refreshing || !data.hostManagement}
        >
          <RefreshCw size={16} aria-hidden="true" />
          {refreshing ? "Reading…" : "Refresh"}
        </button>
        {act && (
          <button
            type="button"
            className="danger"
            onClick={() => setAction({ op: "ban" })}
          >
            <Ban size={16} aria-hidden="true" /> Ban Address
          </button>
        )}
        {admin && data.hub.some((h) => h.updateAvailable) && (
          <button
            type="button"
            onClick={() => setChange({ op: "hub-upgrade" })}
          >
            Update Hub
          </button>
        )}
        {admin && data.lapi && (
          <button type="button" onClick={() => setBouncer(true)}>
            Add Bouncer
          </button>
        )}
      </div>
      {empty ? (
        <Empty title="No CrowdSec Status">{empty}</Empty>
      ) : (
        <>
          {data.state !== "ok" && (
            <p className="inline-error" role="alert">
              {state.text}. What is shown is from the last successful read
              {data.okAt ? ", " : ""}
              {data.okAt && <Ago at={data.okAt} />}.
            </p>
          )}
          <div className="host-tabs" role="tablist" aria-label="CrowdSec views">
            {(
              [
                ["decisions", "Decisions"],
                ["alerts", "Alerts"],
                ["components", "Bouncers, Machines and Hub"],
                ["history", "History"],
                ...(admin
                  ? ([["manage", "Hub and Configuration"]] as const)
                  : []),
              ] as const
            ).map(([v, label]) => (
              <button
                key={v}
                type="button"
                role="tab"
                aria-selected={view === v}
                tabIndex={view === v ? 0 : -1}
                onKeyDown={tabKeys}
                className={view === v ? "active" : ""}
                onClick={() => setView(v)}
              >
                {label}
              </button>
            ))}
          </div>
          {view === "decisions" && (
            <Panel title="Active Decisions" flush>
              <div className="toolbar">
                <input
                  aria-label="Search decisions"
                  placeholder="Search addresses and scenarios"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
              </div>
              {decisions.length === 0 ? (
                <p className="panel-note">
                  {data.decisions.length
                    ? "No decision matches."
                    : "CrowdSec holds no decisions."}
                </p>
              ) : (
                <DecisionTable
                  list={decisions}
                  onUnban={
                    act
                      ? (d) => setAction({ op: "unban", value: d.value })
                      : undefined
                  }
                />
              )}
            </Panel>
          )}
          {view === "alerts" && (
            <Panel title="Alerts" meta="Last 24 hours" flush>
              {data.alerts.length === 0 ? (
                <p className="panel-note">No alerts in the last 24 hours.</p>
              ) : (
                <div className="table-scroll">
                  <table aria-label="CrowdSec alerts">
                    <thead>
                      <tr>
                        <th>When</th>
                        <th>Scenario</th>
                        <th>Source</th>
                        <th>Country</th>
                        <th>Network</th>
                        <th>Events</th>
                        <th>Decisions</th>
                      </tr>
                    </thead>
                    <tbody>
                      {data.alerts.map((a) => (
                        <tr key={a.source + a.id}>
                          <td>
                            <Ago at={a.createdAt} />
                          </td>
                          <td>{a.scenario}</td>
                          <td>
                            <code>{a.sourceValue}</code>
                          </td>
                          <td>{a.country || "Unknown"}</td>
                          <td>{a.asName || "Unknown"}</td>
                          <td>{a.eventsCount}</td>
                          <td>{a.decisions}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Panel>
          )}
          {view === "components" && (
            <>
              <Panel title="Bouncers" flush>
                {data.bouncers.length === 0 ? (
                  <p className="panel-note">
                    {data.lapi
                      ? "No bouncer is registered."
                      : "The Local API runs elsewhere."}
                  </p>
                ) : (
                  <div className="table-scroll">
                    <table aria-label="Bouncers">
                      <thead>
                        <tr>
                          <th>Name</th>
                          <th>State</th>
                          <th>Type</th>
                          <th>Version</th>
                          <th>Address</th>
                          <th>Last Pull</th>
                          {admin && <th aria-label="Actions" />}
                        </tr>
                      </thead>
                      <tbody>
                        {data.bouncers.map((b) => (
                          <tr key={b.name}>
                            <td>{b.name}</td>
                            <td>
                              <Status
                                tone={
                                  !b.valid
                                    ? "neutral"
                                    : b.stale
                                      ? "bad"
                                      : "good"
                                }
                              >
                                {!b.valid
                                  ? "Revoked"
                                  : b.stale
                                    ? "Not pulling"
                                    : "Pulling"}
                              </Status>
                            </td>
                            <td>{b.type || "Unknown"}</td>
                            <td>{b.version || "Unknown"}</td>
                            <td>{b.ipAddress || "Unknown"}</td>
                            <td>
                              {b.lastPull ? <Ago at={b.lastPull} /> : "Never"}
                            </td>
                            {admin && (
                              <td>
                                <button
                                  type="button"
                                  onClick={() =>
                                    setChange({
                                      op: "bouncer-delete",
                                      name: b.name,
                                    })
                                  }
                                >
                                  Remove
                                </button>
                              </td>
                            )}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </Panel>
              <Panel title="Machines" flush>
                {data.machines.length === 0 ? (
                  <p className="panel-note">No machine is registered here.</p>
                ) : (
                  <div className="table-scroll">
                    <table aria-label="Machines">
                      <thead>
                        <tr>
                          <th>Machine</th>
                          <th>State</th>
                          <th>Version</th>
                          <th>Address</th>
                          <th>Last Heartbeat</th>
                          {admin && <th aria-label="Actions" />}
                        </tr>
                      </thead>
                      <tbody>
                        {data.machines.map((x) => (
                          <tr key={x.machineId}>
                            <td>{x.machineId}</td>
                            <td>
                              <Status
                                tone={
                                  !x.validated
                                    ? "warn"
                                    : x.stale
                                      ? "bad"
                                      : "good"
                                }
                              >
                                {!x.validated
                                  ? "Not validated"
                                  : x.stale
                                    ? "Heartbeat stopped"
                                    : "Running"}
                              </Status>
                            </td>
                            <td>{x.version || "Unknown"}</td>
                            <td>{x.ipAddress || "Unknown"}</td>
                            <td>
                              {x.lastHeartbeat ? (
                                <Ago at={x.lastHeartbeat} />
                              ) : (
                                "Never"
                              )}
                            </td>
                            {admin && (
                              <td>
                                <button
                                  type="button"
                                  onClick={() =>
                                    setChange({
                                      op: "machine-delete",
                                      name: x.machineId,
                                    })
                                  }
                                >
                                  Remove
                                </button>
                              </td>
                            )}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </Panel>
              <Panel title="Hub" flush>
                {data.hub.length === 0 ? (
                  <p className="panel-note">No hub item is installed.</p>
                ) : (
                  <div className="table-scroll">
                    <table aria-label="Hub items">
                      <thead>
                        <tr>
                          <th>Item</th>
                          <th>Kind</th>
                          <th>Version</th>
                          <th>State</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.hub.map((h) => (
                          <tr key={h.kind + h.name}>
                            <td>{h.name}</td>
                            <td>{h.kind}</td>
                            <td>
                              {h.localVersion || "Unknown"}
                              {h.updateAvailable && h.latestVersion
                                ? ` → ${h.latestVersion}`
                                : ""}
                            </td>
                            <td>
                              <Status
                                tone={
                                  h.tainted
                                    ? "warn"
                                    : h.updateAvailable
                                      ? "warn"
                                      : "good"
                                }
                              >
                                {h.tainted
                                  ? "Changed locally"
                                  : h.updateAvailable
                                    ? "Update available"
                                    : "Up to date"}
                              </Status>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </Panel>
              <Panel title="Allowlists" flush>
                {data.allowlists.length === 0 ? (
                  <p className="panel-note">
                    {data.lapi
                      ? "No allowlist exists."
                      : "Allowlists are kept where the Local API runs."}
                  </p>
                ) : (
                  <>
                    {admin && (
                      <div className="toolbar">
                        <button
                          type="button"
                          onClick={() => setChange({ op: "allowlist-add" })}
                        >
                          Allow Address
                        </button>
                        <button
                          type="button"
                          onClick={() => setChange({ op: "allowlist-remove" })}
                        >
                          Stop Allowing
                        </button>
                      </div>
                    )}
                    <div className="table-scroll">
                      <table aria-label="Allowlist entries">
                        <thead>
                          <tr>
                            <th>Allowlist</th>
                            <th>Value</th>
                            <th>Comment</th>
                            <th>Expires</th>
                          </tr>
                        </thead>
                        <tbody>
                          {data.allowlists.flatMap((a) =>
                            a.items.map((i) => (
                              <tr key={a.name + i.value}>
                                <td>{a.name}</td>
                                <td>
                                  <code>{i.value}</code>
                                </td>
                                <td>{i.comment}</td>
                                <td>{i.expiration || "Never"}</td>
                              </tr>
                            )),
                          )}
                        </tbody>
                      </table>
                    </div>
                  </>
                )}
              </Panel>
            </>
          )}
          {view === "manage" && admin && (
            <CrowdSecManage
              environment={id}
              serverName={environment.name}
              lapi={data.lapi}
              onRequest={done}
            />
          )}
          {view === "history" && (
            <Panel title="History" meta="Decisions, bans and unbans" flush>
              {!events ? (
                <LoadingPlaceholder label="Loading history…" inset />
              ) : events.length === 0 ? (
                <p className="panel-note">No history yet.</p>
              ) : (
                <HistoryTable list={events} />
              )}
            </Panel>
          )}
        </>
      )}
      <Panel title="Requests" flush>
        <Requests list={data.requests} />
      </Panel>
      {action && (
        <ActionDialog
          op={action.op}
          value={action.value}
          path={`/environments/${id}/crowdsec/${action.op}`}
          onClose={() => setAction(null)}
          onDone={done}
        />
      )}
      {change && (
        <ChangeDialog
          environment={id}
          serverName={environment.name}
          op={change.op}
          name={change.name}
          allowlists={data.allowlists.map((a) => a.name)}
          onClose={() => setChange(null)}
          onDone={done}
        />
      )}
      {bouncer && (
        <BouncerDialog
          environment={id}
          onClose={() => {
            setBouncer(false);
            void load();
          }}
        />
      )}
    </div>
  );
}

/** HistoryTable lists history entries, from one engine or both. */
export function HistoryTable({
  list,
  showEngine,
}: {
  list: CrowdSecEvent[];
  showEngine?: boolean;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="History">
        <thead>
          <tr>
            <th>When</th>
            <th>Event</th>
            <th>Value</th>
            {showEngine && <th>Engine</th>}
            <th>Where</th>
            <th>Reason</th>
            <th>By</th>
          </tr>
        </thead>
        <tbody>
          {list.map((e) => (
            <tr key={(e.engine ?? "") + e.id}>
              <td>
                <Ago at={e.at} />
              </td>
              <td>{eventText(e)}</td>
              <td>
                <code>{e.value}</code>
                {e.truncated && <span className="muted"> (network only)</span>}
              </td>
              {showEngine && (
                <td>{e.engine === "fail2ban" ? "Fail2ban" : "CrowdSec"}</td>
              )}
              <td>{e.place || "Unknown"}</td>
              <td>{e.scenario}</td>
              <td>{e.actor || originText(e.origin)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Tallies lists the top names of a count. */
function Tallies({ title, list }: { title: string; list: Tally[] }) {
  return (
    <Panel title={title} flush>
      {list.length === 0 ? (
        <p className="panel-note">Nothing yet.</p>
      ) : (
        <table aria-label={title}>
          <tbody>
            {list.map((t) => (
              <tr key={t.name}>
                <td>{t.name}</td>
                <td>{t.count}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Panel>
  );
}

/** ConnectionDialog adds or changes a CrowdSec connection; the credential
 * is never shown again. */
function ConnectionDialog({
  existing,
  onClose,
}: {
  existing?: Connection;
  onClose: () => void;
}) {
  const [name, setName] = useState(existing?.name ?? ""),
    [url, setUrl] = useState(existing?.url ?? ""),
    [auth, setAuth] = useState<"bouncer" | "machine">(
      existing?.auth ?? "machine",
    ),
    [machineId, setMachineId] = useState(existing?.machineId ?? ""),
    [secret, setSecret] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function save() {
    setBusy(true);
    setError("");
    try {
      const body = {
        name,
        url,
        auth,
        machineId,
        secret,
        revision: existing?.revision ?? 0,
      };
      if (existing)
        await api(`/crowdsec/connections/${existing.id}`, "PUT", body);
      else await api("/crowdsec/connections", "POST", body);
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={existing ? "Edit Connection" : "Add Connection"}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      <div className="form-grid">
        <Field label="Name">
          <input
            value={name}
            autoFocus
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field
          helpDoc="crowdsec"
          label="Local API Address"
          hint="Such as https://lapi.example.com:8080."
        >
          <input value={url} onChange={(e) => setUrl(e.target.value)} />
        </Field>
        <Field label="Credential">
          <select
            value={auth}
            onChange={(e) => setAuth(e.target.value as "bouncer" | "machine")}
          >
            <option value="machine">Machine login (read, Ban and Unban)</option>
            <option value="bouncer">Bouncer API key (decisions only)</option>
          </select>
        </Field>
        {auth === "machine" && (
          <Field label="Machine Name">
            <input
              value={machineId}
              onChange={(e) => setMachineId(e.target.value)}
            />
          </Field>
        )}
        <Field
          label={auth === "machine" ? "Machine Password" : "API Key"}
          hint={existing ? "Leave empty to keep the saved one." : undefined}
        >
          <input
            type="password"
            autoComplete="new-password"
            value={secret}
            onChange={(e) => setSecret(e.target.value)}
          />
        </Field>
      </div>
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={busy || !name || !url}
          onClick={() => void save()}
        >
          {busy ? "Saving…" : "Save Connection"}
        </button>
      </div>
    </Modal>
  );
}

/** SettingsDialog edits how CrowdSec is read, alerts and approvals. */
function SettingsDialog({ onClose }: { onClose: () => void }) {
  const [s, setS] = useState<Settings | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [repos, setRepos] = useState<
      { id: string; name: string; bucket: string }[]
    >([]),
    [secrets, setSecrets] = useState<string[]>([]);
  useEffect(() => {
    api<Settings>("/crowdsec/settings").then(setS, (e) => setError(message(e)));
    api<string[]>("/crowdsec/notify-values").then(setSecrets, () =>
      setSecrets([]),
    );
    api<{ id: string; name: string; bucket: string }[]>(
      "/crowdsec/backup-repositories",
    ).then(setRepos, () => setRepos([]));
  }, []);
  async function save() {
    if (!s) return;
    setBusy(true);
    setError("");
    try {
      await api<Settings>("/crowdsec/settings", "PUT", s);
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const num = (
    k: keyof Settings,
    label: string,
    min: number,
    max: number,
    hint?: string,
  ) =>
    s && (
      <Field label={label} hint={hint}>
        <input
          type="number"
          min={min}
          max={max}
          value={s[k] as number}
          onChange={(e) => setS({ ...s, [k]: Number(e.target.value) })}
        />
      </Field>
    );
  return (
    <Modal title="CrowdSec Settings" onClose={onClose} wide>
      <ErrorBox error={error} />
      {!s ? (
        <LoadingPlaceholder label="Loading…" />
      ) : (
        <>
          <SettingScope scope="instance" value={s} />
          <div className="form-grid">
            {num("pollMinutes", "Read every (minutes)", 1, 60)}
            {num(
              "eventDays",
              "Keep history (days)",
              7,
              365,
              "Addresses are kept as their network after 30 days.",
            )}
            {num(
              "spikeMinimum",
              "Decision spike: at least this many in 15 minutes",
              1,
              100000,
            )}
            {num(
              "spikeFactor",
              "Decision spike: and this many times the usual",
              1,
              1000,
            )}
            {num(
              "bouncerStaleMinutes",
              "Bouncer not pulling after (minutes)",
              5,
              10080,
            )}
            {num(
              "machineStaleMinutes",
              "Machine heartbeat stopped after (minutes)",
              5,
              10080,
            )}
            <Field label="Approval needed for">
              <select
                value={s.approval.mode}
                onChange={(e) =>
                  setS({
                    ...s,
                    approval: {
                      ...s.approval,
                      mode: e.target.value as Settings["approval"]["mode"],
                    },
                  })
                }
              >
                <option value="none">No request</option>
                <option value="unban">Unban requests</option>
                <option value="all">Ban and Unban requests</option>
              </select>
            </Field>
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={s.hubAlerts}
              onChange={(e) => setS({ ...s, hubAlerts: e.target.checked })}
            />
            Alert when hub updates are available
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={s.reviewChanges}
              onChange={(e) => setS({ ...s, reviewChanges: e.target.checked })}
            />
            Allowlist changes, hub updates and removals wait for an approval
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={s.approval.noSelfApproval}
              onChange={(e) =>
                setS({
                  ...s,
                  approval: { ...s.approval, noSelfApproval: e.target.checked },
                })
              }
            />
            Whoever asks may not approve their own request
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={s.stepUpFleet}
              onChange={(e) => setS({ ...s, stepUpFleet: e.target.checked })}
            />
            Confirm who you are before acting in several places at once
          </label>
          <h3>Hub and Configuration</h3>
          <label className="check">
            <input
              type="checkbox"
              checked={s.configApproval}
              onChange={(e) => setS({ ...s, configApproval: e.target.checked })}
            />
            A Second Administrator Approves Every Plan
          </label>
          <div className="form-grid">
            {num("planHours", "Plans Can Be Applied For (Hours)", 1, 72)}
            {num("holdDays", "Hold Hub Items For (Days)", 1, 365)}
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={s.backupSchedule}
              onChange={(e) => setS({ ...s, backupSchedule: e.target.checked })}
            />
            Back Up on a Schedule
          </label>
          <div className="form-grid">
            {num("backupHours", "Back Up Every (Hours)", 1, 168)}
            {num("backupKeep", "Keep Backups per Server", 1, 100)}
            {num(
              "beforeChangeKeep",
              "Keep Backups Taken Before Changes",
              1,
              200,
            )}
            {num(
              "backupFailAlert",
              "Alert After Failed Backups in a Row",
              1,
              50,
            )}
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={s.backupDatabase}
              onChange={(e) => setS({ ...s, backupDatabase: e.target.checked })}
            />
            Include the Local API Database
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={s.backupLists}
              onChange={(e) => setS({ ...s, backupLists: e.target.checked })}
            />
            Include Decisions, Allowlists and Registration Names
          </label>
          <div className="form-grid">
            <Field
              label="Copy Backups To"
              hint="An S3 Backup Repository. Copies stay sealed: only this WeManageIt opens them, for the Server they came from."
            >
              <select
                value={s.backupRepository}
                onChange={(e) =>
                  setS({ ...s, backupRepository: e.target.value })
                }
              >
                <option value="">Nowhere</option>
                {repos.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name} ({r.bucket})
                  </option>
                ))}
              </select>
            </Field>
            {num(
              "externalKeep",
              "Copies Kept per Server Past Keep Backups",
              1,
              1000,
            )}
          </div>
          <fieldset className="check-list">
            <legend>Notification Shared Values</legend>
            <p className="muted">
              Secret Shared Values a notification template may use as its
              webhook address or Authorization header. Turn on only the ones
              meant for CrowdSec alerts.
            </p>
            {secrets.length === 0 && (
              <p className="muted">There are no secret Shared Values yet.</p>
            )}
            {secrets.map((n) => (
              <label key={n} className="check">
                <input
                  type="checkbox"
                  checked={s.notifyValues.includes(n)}
                  onChange={(e) =>
                    setS({
                      ...s,
                      notifyValues: e.target.checked
                        ? [...s.notifyValues, n]
                        : s.notifyValues.filter((x) => x !== n),
                    })
                  }
                />
                {n}: May Be Used By CrowdSec Notifications
              </label>
            ))}
          </fieldset>
          <div className="form-actions">
            <button onClick={onClose}>Cancel</button>
            <button
              className="primary"
              disabled={busy}
              onClick={() => void save()}
            >
              {busy ? "Saving…" : "Save Settings"}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}

/** CrowdSecPage is the fleet's CrowdSec: Servers and Local APIs, active
 * decisions, alerts, bouncers and machines. */
export default function CrowdSecPage({
  user,
  onOpenServer,
}: {
  user: User;
  onOpenServer: (id: string) => void;
}) {
  const [fleet, setFleet] = useState<Fleet | null>(null),
    [decisions, setDecisions] = useState<Decision[] | null>(null),
    [requests, setRequests] = useState<CrowdSecRequest[]>([]),
    [query, setQuery] = useState(""),
    [search, setSearch] = useState(""),
    [action, setAction] = useState<{
      op: "ban" | "unban";
      value?: string;
    } | null>(null),
    [connection, setConnection] = useState<Connection | "new" | null>(null),
    [settings, setSettings] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const [f, d, r] = await Promise.all([
        api<Fleet>("/crowdsec"),
        api<Decision[]>(
          "/crowdsec/decisions" +
            (search ? "?q=" + encodeURIComponent(search) : ""),
        ),
        api<CrowdSecRequest[]>("/crowdsec/requests"),
      ]);
      setFleet(f);
      setDecisions(d);
      setRequests(r.slice(0, 20));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [search]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/crowdsec"], load, {
    dirty: () => !!action || !!connection || settings,
  });
  const act = canAct(user);
  const admin = user.role === "admin";
  const places: Place[] = [
    ...(fleet?.servers
      .filter((s) => s.state === "ok")
      .map((s) => ({
        kind: "server" as const,
        id: s.environmentId,
        name: s.name,
      })) ?? []),
    ...(fleet?.connections
      .filter((c) => c.auth === "machine")
      .map((c) => ({ kind: "connection" as const, id: c.id, name: c.name })) ??
      []),
  ];
  const nothing =
    fleet && fleet.servers.length === 0 && fleet.connections.length === 0;
  return (
    <>
      <SectionTitle
        helpDoc="crowdsec"
        eyebrow="SECURITY"
        title="CrowdSec"
        description="Decisions, alerts, bouncers and machines on your Servers and Local APIs."
        action={
          <span className="inv-actions">
            {act && places.length > 0 && (
              <button
                className="danger"
                onClick={() => setAction({ op: "ban" })}
              >
                <Ban size={16} aria-hidden="true" /> Ban Address
              </button>
            )}
            {admin && (
              <button onClick={() => setConnection("new")}>
                <Plug size={16} aria-hidden="true" /> Add Connection
              </button>
            )}
            {admin && (
              <button onClick={() => setSettings(true)}>
                <Settings2 size={16} aria-hidden="true" /> CrowdSec Settings
              </button>
            )}
          </span>
        }
      />
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {!fleet && !error && (
        <LoadingPlaceholder label="Loading CrowdSec…" kind="overview" />
      )}
      {fleet && fleet.plugins.length > 0 && (
        <p className="help-text">
          The {fleet.plugins.join(", ")} plugin is installed too. CrowdSec is
          built into WeManageIt, so the plugin is no longer needed: add its
          Local API here with Add Connection, then uninstall the plugin under
          Integrations → Marketplace. This page leaves the plugin as it is.
        </p>
      )}
      {nothing ? (
        <Empty title="No CrowdSec Yet">
          WeManageIt reads CrowdSec on Servers with the agent, and on Local APIs
          you connect.{" "}
          <HelpTip as="span" doc="crowdsec">
            The agent needs -host-root, or CrowdSec running in a container.
          </HelpTip>
        </Empty>
      ) : (
        fleet && (
          <>
            <MetricStrip
              label="CrowdSec across the fleet"
              items={[
                {
                  label: "Servers Running CrowdSec",
                  value: fleet.running,
                  detail: `of ${fleet.servers.length} read`,
                },
                { label: "Local APIs", value: fleet.connections.length },
                { label: "Active Decisions", value: fleet.decisions },
                { label: "Alerts in 24 Hours", value: fleet.alerts24h },
              ]}
            />
            <div className="workspace-columns">
              <Panel title="Servers and Local APIs" flush>
                <div className="table-scroll">
                  <table aria-label="Servers and Local APIs">
                    <thead>
                      <tr>
                        <th>Name</th>
                        <th>CrowdSec</th>
                        <th>Decisions</th>
                        <th>Alerts in 24 h</th>
                        <th>Bouncers</th>
                        <th>Last Read</th>
                      </tr>
                    </thead>
                    <tbody>
                      {fleet.servers.map((s) => {
                        const st = stateText(s.state, s.message);
                        return (
                          <tr key={s.environmentId}>
                            <td>
                              <button
                                type="button"
                                className="link-button row-link"
                                onClick={() => onOpenServer(s.environmentId)}
                              >
                                {s.name}
                              </button>
                            </td>
                            <td>
                              <Status tone={st.tone}>{st.text}</Status>
                            </td>
                            <td>{s.decisions}</td>
                            <td>{s.alerts24h}</td>
                            <td>
                              {s.bouncers}
                              {s.staleBouncers > 0 && (
                                <span className="muted">
                                  {" "}
                                  ({s.staleBouncers} not pulling)
                                </span>
                              )}
                            </td>
                            <td>
                              {s.checkedAt ? <Ago at={s.checkedAt} /> : "Never"}
                            </td>
                          </tr>
                        );
                      })}
                      {fleet.connections.map((c) => (
                        <tr key={c.id}>
                          <td>
                            {admin ? (
                              <button
                                type="button"
                                className="link-button row-link"
                                onClick={() => setConnection(c)}
                              >
                                {c.name}
                              </button>
                            ) : (
                              c.name
                            )}{" "}
                            <span className="muted">(Local API)</span>
                          </td>
                          <td>
                            <Status
                              tone={
                                c.state === "ok"
                                  ? "good"
                                  : c.state === "error"
                                    ? "bad"
                                    : "unknown"
                              }
                            >
                              {c.state === "ok"
                                ? "Answering"
                                : c.state === "error"
                                  ? c.message || "Unreachable"
                                  : "Not read yet"}
                            </Status>
                          </td>
                          <td>{c.decisions}</td>
                          <td>
                            {c.auth === "machine"
                              ? c.alerts24h
                              : "Not readable"}
                          </td>
                          <td>Not readable</td>
                          <td>
                            {c.checkedAt ? <Ago at={c.checkedAt} /> : "Never"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </Panel>
              <Panel title="New Decisions" meta="Last 7 days">
                <DecisionChart
                  points={fleet.hourly}
                  label="New decisions across the fleet, last 7 days"
                  at={oldestRead(
                    [...fleet.servers, ...fleet.connections].map(
                      (s) => s.checkedAt,
                    ),
                  )}
                />
              </Panel>
            </div>
            <div className="workspace-columns">
              <Tallies
                title="Top Scenarios in 24 Hours"
                list={fleet.scenarios}
              />
              <Tallies
                title="Top Countries in 24 Hours"
                list={fleet.countries}
              />
              <Tallies
                title="Decisions by Origin"
                list={fleet.byOrigin.map((t) => ({
                  ...t,
                  name: originText(t.name),
                }))}
              />
            </div>
            <Panel title="Active Decisions" flush>
              <form
                className="toolbar"
                onSubmit={(e) => {
                  e.preventDefault();
                  setSearch(query.trim());
                }}
              >
                <input
                  aria-label="Search decisions"
                  placeholder="Address, range or scenario"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
                <button type="submit">Search</button>
                {search && (
                  <button
                    type="button"
                    onClick={() => {
                      setQuery("");
                      setSearch("");
                    }}
                  >
                    Clear
                  </button>
                )}
              </form>
              {!decisions ? (
                <LoadingPlaceholder label="Loading…" inset />
              ) : decisions.length === 0 ? (
                <p className="panel-note">
                  {search
                    ? "No decision matches."
                    : "CrowdSec holds no decisions."}
                </p>
              ) : (
                <DecisionTable
                  list={decisions}
                  showPlace
                  onUnban={
                    act
                      ? (d) => setAction({ op: "unban", value: d.value })
                      : undefined
                  }
                />
              )}
            </Panel>
            <Panel title="Bouncers" flush>
              {fleet.bouncers.length === 0 ? (
                <p className="panel-note">
                  No bouncer is registered on a Server read here.
                </p>
              ) : (
                <div className="table-scroll">
                  <table aria-label="Bouncers across the fleet">
                    <thead>
                      <tr>
                        <th>Bouncer</th>
                        <th>Server</th>
                        <th>State</th>
                        <th>Last Pull</th>
                      </tr>
                    </thead>
                    <tbody>
                      {fleet.bouncers.map((b) => (
                        <tr key={b.environmentId + b.name}>
                          <td>{b.name}</td>
                          <td>{b.server}</td>
                          <td>
                            <Status
                              tone={
                                !b.valid ? "neutral" : b.stale ? "bad" : "good"
                              }
                            >
                              {!b.valid
                                ? "Revoked"
                                : b.stale
                                  ? "Not pulling"
                                  : "Pulling"}
                            </Status>
                          </td>
                          <td>
                            {b.lastPull ? <Ago at={b.lastPull} /> : "Never"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Panel>
          </>
        )
      )}
      <Panel title="Requests" flush>
        <Requests list={requests} />
      </Panel>
      <HelpTip doc="crowdsec" className="muted">
        <ShieldCheck size={14} aria-hidden="true" /> Decision spikes, protected
        addresses banned, stale bouncers and unreachable Local APIs raise
        CrowdSec alerts.
      </HelpTip>
      {action && (
        <ActionDialog
          op={action.op}
          value={action.value}
          path={`/crowdsec/${action.op}`}
          places={action.op === "ban" ? places : undefined}
          onClose={() => setAction(null)}
          onDone={(r) => {
            setAction(null);
            setNotice(requested(r));
            void load();
          }}
        />
      )}
      {connection && (
        <ConnectionDialog
          existing={connection === "new" ? undefined : connection}
          onClose={() => {
            setConnection(null);
            void load();
          }}
        />
      )}
      {settings && <SettingsDialog onClose={() => setSettings(false)} />}
    </>
  );
}
