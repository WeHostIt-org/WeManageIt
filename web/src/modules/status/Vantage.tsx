import { useEffect, useState, type FormEvent } from "react";
import { ArrowDown, ArrowUp, X } from "lucide-react";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import {
  quorumLabel,
  type Quorum,
  type VantageAgent,
  type VantagePoints,
  type Watcher,
} from "./model";
import { poll } from "../../lib/poll";
import { currentEdition } from "../../lib/edition";

type AlerterRow = { id: string; name: string; kind: string; enabled: boolean };

const agentState: Record<VantageAgent["state"], [Tone, string]> = {
  fresh: ["good", "Fresh"],
  stale: ["warn", "Stale"],
  offline: ["bad", "Offline"],
  revoked: ["neutral", "Revoked"],
};

// VantagePoints shows who checks monitors: Core with its canaries and
// network state, the agents running uptime checks, and the watchers that
// tell people when Core cannot be reached.
export default function Vantage({ role }: { role: Role }) {
  const admin = allows(role, "admin");
  const [v, setV] = useState<VantagePoints | null>(null);
  const [alerters, setAlerters] = useState<AlerterRow[]>([]);
  const [kinds, setKinds] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState(false);
  const load = () => {
    api<VantagePoints>("/uptime/vantage")
      .then((x) => {
        setV(x);
        setError("");
      })
      .catch((e) => setError(message(e)));
  };
  useEffect(() => {
    load();
    const stopT = poll(load, 15000);
    if (admin) {
      api<AlerterRow[]>("/alerters")
        .then(setAlerters)
        .catch(() => {});
      api<{ kinds: string[] }>("/uptime/watchers")
        .then((x) => setKinds(x.kinds))
        .catch(() => {});
    }
    return () => stopT();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  // setAgent approves, trusts or withdraws a vantage point.
  const setAgent = async (
    id: string,
    name: string,
    enabled: boolean,
    trusted: boolean,
  ) => {
    if (
      trusted &&
      !(await confirmAction({
        title: `Trust “${name}”?`,
        body: "It will receive the credentials of the monitors it checks and can be a watcher holding copies of Alerters’ addresses and tokens, which anyone who controls that Server can read.",
        confirmLabel: "Trust Vantage Point",
      }))
    )
      return;
    api(`/uptime/vantage/agents/${id}`, "PUT", { enabled, trusted })
      .then(load)
      .catch((e) => setError(message(e)));
  };
  const dismiss = (id: string) =>
    api(`/uptime/vantage/requests/${id}`, "DELETE")
      .then(load)
      .catch((e) => setError(message(e)));
  if (!v)
    return (
      <div className="workspace-page st-page">
        <ResourceHeader title="Vantage Points" meta="Loading…" />
        <ErrorBox error={error} />
      </div>
    );
  const fresh = v.agents.filter((a) => a.enabled && a.state === "fresh").length;
  const counted = v.core.canaries.filter((c) => !c.skipped);
  const canariesUp = counted.filter((c) => c.up).length;
  const alerterName = (id: string) =>
    alerters.find((a) => a.id === id)?.name ?? "An Alerter";
  return (
    <div className="workspace-page st-page">
      <ResourceHeader
        title="Vantage Points"
        meta={`${currentEdition().product} and the agents that check monitors`}
      />
      <ErrorBox error={error} />
      <p className="st-verdict">
        {v.core.degraded ? (
          <Status tone="bad">
            {currentEdition().product}'s network is degraded
            {v.core.since && <Ago at={v.core.since} prefix=" since " />}
          </Status>
        ) : (
          <Status tone="good">
            {currentEdition().product}'s network is healthy
          </Status>
        )}
      </p>
      {v.core.degraded && (
        <p className="st-note" role="note">
          <span>
            Downs resting only on {currentEdition().product}'s own checks are
            held back; monitors agents confirm down still go down. It ends after
            two clean minutes
            {v.core.cleanSince ? (
              <>
                {" "}
                (clean <Ago at={v.core.cleanSince} prefix="since " />)
              </>
            ) : (
              ""
            )}
            .
          </span>
        </p>
      )}
      {v.core.degraded && v.core.canariesOnly && (
        <p className="st-note" role="alert">
          <span>
            Only {currentEdition().product}'s canaries say so; no agent confirms
            it.{" "}
            {v.core.capped ? (
              <>
                The hold has ended: {currentEdition().product}'s own downs count
                again.
              </>
            ) : (
              v.core.holdUntil && (
                <>
                  Its own downs count again{" "}
                  <Ago at={v.core.holdUntil} prefix="" /> at the latest.
                </>
              )
            )}
          </span>
        </p>
      )}
      {admin && v.requests.length > 0 && (
        <Panel
          title="Waiting for Approval"
          flush
          meta={String(v.requests.length)}
        >
          <ul className="st-list">
            {v.requests.map((q) => (
              <li key={q.id}>
                <span>
                  <strong>{q.name}</strong>
                  <small>
                    Asked to check monitors <Ago at={q.firstAt} />; last{" "}
                    <Ago at={q.lastAt} />
                    {q.tags.length ? ` · ${q.tags.join(", ")}` : ""}
                  </small>
                </span>
                <span>
                  <button
                    type="button"
                    onClick={() => setAgent(q.id, q.name, true, false)}
                  >
                    Approve
                  </button>{" "}
                  <button type="button" onClick={() => dismiss(q.id)}>
                    Dismiss
                  </button>
                </span>
              </li>
            ))}
          </ul>
          <p className="st-quiet st-pad">
            These Servers' agents run uptime checks but are not vantage points:
            their results are ignored until you approve them. Approve only
            Servers you control; an approved agent's answers count toward
            whether monitors are up.
          </p>
        </Panel>
      )}
      <MetricStrip
        label="Vantage points"
        items={[
          {
            label: "Uptime agents",
            value: v.agents.filter((a) => a.enabled).length,
            detail: `${fresh} fresh`,
          },
          {
            label: "Canaries up",
            value: counted.length ? `${canariesUp} of ${counted.length}` : "—",
            detail: "checked every 30 seconds",
          },
          {
            label: "Core's checks",
            value: v.core.checks,
            detail: `in the last minute; ${v.core.failing} failed while agents saw up`,
          },
          {
            label: "Watchers",
            value: v.watchers.length,
            detail: `tell people when ${currentEdition().product} is unreachable`,
          },
        ]}
      />
      <Panel
        title="Agents"
        flush
        meta={v.agents.length ? String(v.agents.length) : undefined}
      >
        {v.agents.length === 0 ? (
          <Empty title="No Agent Runs Uptime Checks Yet">
            Start an agent with <code>-uptime</code>, or tick{" "}
            <strong>Run uptime checks</strong> in its install command (Add
            Environment, at the top of every page), then approve it here.
            Monitors then check from {currentEdition().product} and the agents,
            and an outage is confirmed before anyone is told.
          </Empty>
        ) : (
          <div className="table-scroll">
            <table className="st-table">
              <thead>
                <tr>
                  <th scope="col">Server</th>
                  <th scope="col">State</th>
                  <th scope="col">Last results</th>
                  <th scope="col">Checks</th>
                  <th scope="col">Plan</th>
                  <th scope="col" className="num">
                    Late results
                  </th>
                  <th scope="col">Access</th>
                </tr>
              </thead>
              <tbody>
                {v.agents.map((a) => {
                  const [tone, word] = agentState[a.state];
                  return (
                    <tr key={a.id}>
                      <th scope="row">
                        {a.name}
                        <span className="st-target">
                          {[
                            a.mode === "async"
                              ? "checks in on an interval"
                              : "",
                            a.watcher ? `watcher ${a.watcher}` : "",
                            a.tags.join(", "),
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </span>
                      </th>
                      <td>
                        <Status tone={tone}>{word}</Status>
                      </td>
                      <td>
                        {a.lastResults ? (
                          <Ago at={a.lastResults} />
                        ) : (
                          "None yet"
                        )}
                      </td>
                      <td>
                        {a.monitors} {a.monitors === 1 ? "monitor" : "monitors"}
                        {a.names.length > 0 && (
                          <span className="st-target st-vantage-names">
                            {a.names.join(", ")}
                            {a.monitors > a.names.length ? ", …" : ""}
                          </span>
                        )}
                      </td>
                      <td>
                        {a.plan === 0 ? (
                          "Not built yet"
                        ) : a.runningPlan === a.plan ? (
                          <>Version {a.plan}</>
                        ) : (
                          <Status tone="warn">
                            Runs {a.runningPlan || "none"}; sending {a.plan}
                          </Status>
                        )}
                        {a.planError && (
                          <span className="st-target">{a.planError}</span>
                        )}
                      </td>
                      <td className="num">{a.late.toLocaleString()}</td>
                      <td>
                        {!a.enabled ? (
                          <Status tone="warn">Awaiting approval</Status>
                        ) : a.trusted ? (
                          <Status tone="neutral">Trusted</Status>
                        ) : (
                          "Approved"
                        )}
                        {admin && a.state !== "revoked" && (
                          <span className="st-target">
                            {!a.enabled ? (
                              <button
                                type="button"
                                onClick={() =>
                                  setAgent(a.id, a.name, true, false)
                                }
                              >
                                Approve
                              </button>
                            ) : (
                              <>
                                <button
                                  type="button"
                                  onClick={() =>
                                    setAgent(a.id, a.name, true, !a.trusted)
                                  }
                                >
                                  {a.trusted ? "Untrust" : "Trust"}
                                </button>{" "}
                                <button
                                  type="button"
                                  onClick={() =>
                                    setAgent(a.id, a.name, false, false)
                                  }
                                >
                                  Withdraw
                                </button>
                              </>
                            )}
                          </span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        <p className="st-quiet st-pad">
          Fresh agents posted results in the last 90 seconds. A stale agent is
          connected but sends none; an offline one does not reach{" "}
          {currentEdition().product}. Neither counts toward agreement, and their
          buffered results arrive, marked late, once they reconnect. Only
          approved agents get monitors to check; trusted ones also get the
          credentials of monitors that have them and can be watchers.
        </p>
      </Panel>
      <div className="workspace-columns st-even">
        <Panel
          title={`${currentEdition().product}'s Canaries`}
          flush
          meta="Set in Status settings"
        >
          {v.core.canaries.length === 0 ? (
            <p className="st-quiet st-pad">
              {v.scheduler
                ? "Checking the canaries…"
                : "Canaries are checked where the scheduler runs."}
            </p>
          ) : (
            <ul className="st-list st-canaries">
              {v.core.canaries.map((c) => (
                <li key={c.target}>
                  <span>
                    <strong>{c.target}</strong>
                    <small>{c.message}</small>
                  </span>
                  {c.skipped ? (
                    <Status tone="neutral">Not counted</Status>
                  ) : c.up ? (
                    <Status tone="good">Answers</Status>
                  ) : (
                    <Status tone="bad">Fails</Status>
                  )}
                  <small>{c.skipped ? "" : `${c.latencyMs} ms`}</small>
                </li>
              ))}
            </ul>
          )}
          <p className="st-quiet st-pad">
            When most canaries fail, or 30 % of {currentEdition().product}'s
            checks (5 at least) fail within a minute while agents see those
            services up, its network counts as degraded and one alert says so.
          </p>
        </Panel>
        <Panel
          title="Watchers"
          flush
          action={
            admin && (
              <button
                type="button"
                onClick={() => setEditing(true)}
                disabled={!v.agents.some((a) => a.enabled && a.trusted)}
              >
                Edit Watchers
              </button>
            )
          }
        >
          {v.watchers.length === 0 ? (
            <p className="st-quiet st-pad">
              No watchers. When {currentEdition().product} itself is down, only
              the dead-man's switch in Status settings tells anyone.
            </p>
          ) : (
            <ol className="st-list st-watchers">
              {v.watchers.map((w) => (
                <li key={w.agentId}>
                  <span>
                    <strong>
                      {w.priority}. {w.name}
                    </strong>
                    <small>
                      {admin
                        ? w.alerters.map(alerterName).join(", ")
                        : `${w.alerters.length} Alerters`}
                    </small>
                  </span>
                  <small>
                    {w.priority === 1
                      ? "after 3 minutes"
                      : `after ${3 + (w.priority - 1) * 2} minutes`}
                  </small>
                </li>
              ))}
            </ol>
          )}
          <p className="st-quiet st-pad">
            A watcher that cannot reach {currentEdition().product} for 3 minutes
            tells its Alerters directly; watcher 2 and 3 wait 2 minutes more
            each and stay quiet when {currentEdition().product} answers the
            other watchers. Watchers keep sealed copies of those Alerters'
            addresses and tokens.
          </p>
        </Panel>
      </div>
      <Defaults v={v} admin={admin} onSaved={load} />
      {editing && (
        <WatchersEditor
          agents={v.agents.filter(
            (a) => a.state !== "revoked" && a.enabled && a.trusted,
          )}
          watchers={v.watchers}
          alerters={alerters.filter((a) => kinds.includes(a.kind))}
          kinds={kinds}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            load();
          }}
        />
      )}
    </div>
  );
}

function Defaults({
  v,
  admin,
  onSaved,
}: {
  v: VantagePoints;
  admin: boolean;
  onSaved: () => void;
}) {
  const [any, setAny] = useState(v.defaults.any);
  const [quorum, setQuorum] = useState<Exclude<Quorum, "">>(v.defaults.quorum);
  const [tag, setTag] = useState(v.defaults.tag);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      await api("/uptime/vantage", "PUT", { any, quorum, tag: tag.trim() });
      setSaved(true);
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Panel title="Defaults" meta="For monitors left at the default">
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <fieldset disabled={!admin} className="st-fieldset">
          <p className="st-quiet">
            Once an agent runs uptime checks, monitors left at the default are
            checked from {currentEdition().product} and some of the agents. Each
            monitor keeps the same agents while they last, and monitors are
            spread over them.
          </p>
          <div className="form-grid">
            <Field label="Agents per monitor" hint="1–10.">
              <input
                type="number"
                min={1}
                max={10}
                value={any}
                onChange={(e) => {
                  setSaved(false);
                  setAny(Number(e.target.value));
                }}
              />
            </Field>
            <Field label="Only agents tagged" hint="Empty uses every agent.">
              <input
                value={tag}
                maxLength={40}
                placeholder="europe"
                onChange={(e) => {
                  setSaved(false);
                  setTag(e.target.value);
                }}
              />
            </Field>
            <Field label="Agreement">
              <select
                value={quorum}
                onChange={(e) => {
                  setSaved(false);
                  setQuorum(e.target.value as Exclude<Quorum, "">);
                }}
              >
                {Object.entries(quorumLabel).map(([k, l]) => (
                  <option key={k} value={k}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
          </div>
        </fieldset>
        {admin && (
          <div className="form-actions">
            <span className="st-quiet" role="status">
              {saved ? "Saved" : ""}
            </span>
            <button type="submit" className="primary">
              Save Defaults
            </button>
          </div>
        )}
      </form>
    </Panel>
  );
}

function WatchersEditor({
  agents,
  watchers,
  alerters,
  kinds,
  onClose,
  onSaved,
}: {
  agents: VantageAgent[];
  watchers: Watcher[];
  alerters: AlerterRow[];
  kinds: string[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [list, setList] = useState<Watcher[]>(watchers);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const update = (i: number, patch: Partial<Watcher>) =>
    setList((l) => l.map((w, j) => (j === i ? { ...w, ...patch } : w)));
  const move = (i: number, by: number) =>
    setList((l) => {
      const next = [...l];
      [next[i], next[i + by]] = [next[i + by], next[i]];
      return next;
    });
  const unused = agents.filter((a) => !list.some((w) => w.agentId === a.id));
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/uptime/watchers", "PUT", {
        watchers: list.map((w) => ({
          agentId: w.agentId,
          alerters: w.alerters,
        })),
      });
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title="Watchers" onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <p className="st-quiet">
          Up to three trusted agents, first to last. Each tells the Alerters you
          tick when it cannot reach {currentEdition().product}. Only Alerters
          that are one HTTPS request qualify ({kinds.join(", ")}).
        </p>
        <p className="st-note" role="note">
          <span>
            The Alerters' addresses and tokens are copied, sealed, to the
            watcher, and anyone who controls that Server can send through them.
            Give watchers Alerters made only for outage notices (a dedicated
            webhook or topic), not your main channels. Withdrawing or revoking
            the agent removes them.
          </span>
        </p>
        <ol className="st-watch-edit">
          {list.map((w, i) => (
            <li key={w.agentId}>
              <div className="st-watch-head">
                <strong>
                  {i + 1}.{" "}
                  {agents.find((a) => a.id === w.agentId)?.name ?? w.name}
                </strong>
                <span>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label="Move up"
                    disabled={i === 0}
                    onClick={() => move(i, -1)}
                  >
                    <ArrowUp size={16} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label="Move down"
                    disabled={i === list.length - 1}
                    onClick={() => move(i, 1)}
                  >
                    <ArrowDown size={16} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label="Remove watcher"
                    onClick={() => setList((l) => l.filter((_, j) => j !== i))}
                  >
                    <X size={16} aria-hidden="true" />
                  </button>
                </span>
              </div>
              {alerters.length === 0 ? (
                <p className="st-quiet">
                  No Alerter of these kinds yet. Add one under Overview →
                  Alerts.
                </p>
              ) : (
                <fieldset className="st-tag-pick">
                  <legend className="sr-only">
                    Alerters for watcher {i + 1}
                  </legend>
                  {alerters.map((a) => (
                    <label key={a.id} className="check st-alerter">
                      <input
                        type="checkbox"
                        checked={w.alerters.includes(a.id)}
                        onChange={(e) =>
                          update(i, {
                            alerters: e.target.checked
                              ? [...w.alerters, a.id]
                              : w.alerters.filter((x) => x !== a.id),
                          })
                        }
                      />
                      <span>
                        {a.name}
                        <small>
                          {a.kind}
                          {a.enabled ? "" : " · paused"}
                        </small>
                      </span>
                    </label>
                  ))}
                </fieldset>
              )}
            </li>
          ))}
        </ol>
        {list.length < 3 && unused.length > 0 && (
          <Field label="Add a watcher">
            <select
              value=""
              onChange={(e) =>
                e.target.value &&
                setList((l) => [
                  ...l,
                  {
                    agentId: e.target.value,
                    priority: l.length + 1,
                    alerters: [],
                  },
                ])
              }
            >
              <option value="">Choose an uptime agent…</option>
              {unused.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Watchers"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
