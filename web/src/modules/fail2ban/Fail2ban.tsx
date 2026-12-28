import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Ban, RefreshCw, Settings2, ShieldCheck } from "lucide-react";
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
import {
  filterBans,
  hourlyBars,
  isAddress,
  protectedLines,
  requestText,
  seconds,
  stateText,
  type Fail2banEvent,
  type Fail2banRequest,
  type Fail2banSettings,
  type Fleet,
  type FleetAddress,
  type Point,
  type ServerFail2ban,
} from "./model";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

const canAct = (u: User) => u.role === "admin" || u.role === "operator";

/** BanChart shows bans per hour, or per day over a week. */
function BanChart({
  points,
  label,
  at,
}: {
  points: Point[];
  label: string;
  at?: string;
}) {
  const bars = hourlyBars(points);
  if (!bars.values.some((v) => v > 0))
    return <p className="panel-text">No bans in the last 7 days.</p>;
  return (
    <BarChart
      label={label}
      categories={bars.categories}
      series={[{ label: "Bans", values: bars.values }]}
      at={at}
    />
  );
}

/** Requests lists Ban and Unban requests with their state. */
function Requests({ list }: { list: Fail2banRequest[] }) {
  if (!list.length)
    return <p className="panel-note">No Ban or Unban requests yet.</p>;
  return (
    <div className="table-scroll">
      <table aria-label="Ban and Unban requests">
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
            const servers = [...new Set(r.steps.map((s) => s.server))];
            const failed = r.steps.filter((s) => s.state === "failed");
            return (
              <tr key={r.id}>
                <td>
                  {r.op === "ban" ? "Ban" : "Unban"} <code>{r.address}</code>
                </td>
                <td>
                  {servers.length === 1
                    ? `${servers[0]} · ${[...new Set(r.steps.map((s) => s.jail))].join(", ")}`
                    : `${servers.length} Servers`}
                </td>
                <td>{r.requestedBy}</td>
                <td>
                  <Ago at={r.createdAt} />
                </td>
                <td
                  title={
                    failed
                      .map((s) => `${s.server} ${s.jail}: ${s.message ?? ""}`)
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
function requested(r: Fail2banRequest) {
  const verb = r.op === "ban" ? "Ban" : "Unban";
  return r.state === "approval"
    ? `${verb} of ${r.address} is waiting for approval in Approvals.`
    : `${verb} of ${r.address} is running; the result appears below.`;
}

/** BanDialog bans an address in a jail on one Server, or on several. */
export function BanDialog({
  environment,
  address: initial,
  jails,
  servers,
  onClose,
  onDone,
}: {
  environment?: string;
  address?: string;
  jails: string[];
  servers?: { id: string; name: string }[];
  onClose: () => void;
  onDone: (r: Fail2banRequest) => void;
}) {
  const [address, setAddress] = useState(initial ?? ""),
    [jail, setJail] = useState(
      jails.includes("sshd") ? "sshd" : (jails[0] ?? ""),
    ),
    [chosen, setChosen] = useState<string[]>(servers?.map((s) => s.id) ?? []),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const valid =
    isAddress(address) && jail.trim() !== "" && (!servers || chosen.length > 0);
  async function submit() {
    setBusy(true);
    setError("");
    try {
      const r = environment
        ? await api<Fail2banRequest>(
            `/environments/${environment}/fail2ban/ban`,
            "POST",
            { address: address.trim(), jail },
          )
        : await api<Fail2banRequest>("/fail2ban/ban", "POST", {
            address: address.trim(),
            jail: jail.trim(),
            servers: chosen,
          });
      onDone(r);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={servers ? "Ban Everywhere" : "Ban Address"} onClose={onClose}>
      <p>
        Fail2ban blocks the address in the jail at once, for the jail's ban
        time. WeManageIt's own address, yours and the Never Ban list are
        refused.
      </p>
      <ErrorBox error={error} />
      <div className="form-grid">
        <Field
          helpDoc="fail2ban"
          label="Address"
          hint="One IPv4 or IPv6 address, not a range."
        >
          <input
            value={address}
            autoFocus
            placeholder="203.0.113.5"
            onChange={(e) => setAddress(e.target.value)}
          />
        </Field>
        <Field label="Jail">
          {servers ? (
            <input
              value={jail}
              list="fail2ban-jails"
              onChange={(e) => setJail(e.target.value)}
            />
          ) : (
            <select value={jail} onChange={(e) => setJail(e.target.value)}>
              {jails.map((j) => (
                <option key={j}>{j}</option>
              ))}
            </select>
          )}
        </Field>
      </div>
      {servers && (
        <>
          <datalist id="fail2ban-jails">
            {jails.map((j) => (
              <option key={j} value={j} />
            ))}
          </datalist>
          <fieldset>
            <legend>Servers</legend>
            {servers.map((s) => (
              <label key={s.id} className="check">
                <input
                  type="checkbox"
                  checked={chosen.includes(s.id)}
                  onChange={(e) =>
                    setChosen(
                      e.target.checked
                        ? [...chosen, s.id]
                        : chosen.filter((c) => c !== s.id),
                    )
                  }
                />
                {s.name}
              </label>
            ))}
          </fieldset>
          <p className="muted">
            Servers without this jail are skipped. Banning on several Servers
            asks you to confirm it's you.
          </p>
        </>
      )}
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="danger"
          disabled={!valid || busy}
          onClick={() => void submit()}
        >
          {busy ? "Banning…" : servers ? "Ban Everywhere" : "Ban Address"}
        </button>
      </div>
    </Modal>
  );
}

/** UnbanDialog confirms lifting an address's ban. */
function UnbanDialog({
  address,
  where,
  path,
  body,
  onClose,
  onDone,
}: {
  address: string;
  where: string;
  path: string;
  body: Record<string, unknown>;
  onClose: () => void;
  onDone: (r: Fail2banRequest) => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit() {
    setBusy(true);
    setError("");
    try {
      onDone(await api<Fail2banRequest>(path, "POST", body));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Unban Address?" onClose={onClose}>
      <p>
        <code>{address}</code> can reach {where} again until Fail2ban bans it
        anew. The request may wait for an approval.
      </p>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className="primary"
          disabled={busy}
          onClick={() => void submit()}
        >
          {busy ? "Unbanning…" : "Unban"}
        </button>
      </div>
    </Modal>
  );
}

/** ServerFail2ban is a Server's Fail2ban tab: jails, banned addresses,
 * history, and Ban and Unban. */
export function ServerFail2ban({
  environment,
  user,
}: {
  environment: Environment;
  user: User;
}) {
  const id = environment.id;
  const [data, setData] = useState<ServerFail2ban | null>(null),
    [events, setEvents] = useState<Fail2banEvent[] | null>(null),
    [view, setView] = useState<"banned" | "history">("banned"),
    [query, setQuery] = useState(""),
    [jail, setJail] = useState(""),
    [banning, setBanning] = useState(false),
    [unban, setUnban] = useState<{ address: string; jail: string } | null>(
      null,
    ),
    [refreshing, setRefreshing] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setData(await api<ServerFail2ban>(`/environments/${id}/fail2ban`));
      if (view === "history")
        setEvents(
          await api<Fail2banEvent[]>(
            `/environments/${id}/fail2ban/events?limit=500`,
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
    [`api:/environments/${id}/fail2ban`, "api:/fail2ban/requests"],
    load,
    { dirty: () => banning || !!unban },
  );
  async function refresh() {
    setRefreshing(true);
    try {
      setData(
        await api<ServerFail2ban>(
          `/environments/${id}/fail2ban/refresh`,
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
  const bans = useMemo(
    () => filterBans(data?.bans ?? [], query, jail),
    [data, query, jail],
  );
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading Fail2ban…" />
    );
  const state = stateText(data.state, data.message);
  const act = canAct(user) && data.state === "ok";
  const empty =
    !data.hostManagement && data.state === "unknown"
      ? "Turn on host management on the Host tab: WeManageIt reads Fail2ban through the agent."
      : data.state === "not_installed"
        ? "Fail2ban is not installed on this Server, on the host or in a container."
        : data.state === "unavailable"
          ? data.message
          : data.state === "unknown"
            ? "Fail2ban has not been read yet. It is read every 5 minutes; Refresh reads it now."
            : "";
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
        label="Fail2ban summary"
        items={[
          {
            label: "Fail2ban",
            value: <Status tone={state.tone}>{state.text}</Status>,
            detail: data.version
              ? `Version ${data.version}${data.mode.startsWith("container:") ? " · in " + data.mode.slice(10) : ""}`
              : undefined,
          },
          {
            label: "Jails",
            value: data.state === "ok" ? data.jails.length : "Unknown",
          },
          {
            label: "Currently Banned",
            value:
              data.state === "ok" || data.bans.length
                ? data.bans.length + (data.more ? "+" : "")
                : "Unknown",
          },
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
            onClick={() => setBanning(true)}
          >
            <Ban size={16} aria-hidden="true" /> Ban Address
          </button>
        )}
      </div>
      {empty ? (
        <Empty title="No Fail2ban Status">{empty}</Empty>
      ) : (
        <>
          {data.state !== "ok" && (
            <p className="inline-error" role="alert">
              {state.text}. The jails and bans below are from the last
              successful read{data.okAt ? ", " : ""}
              {data.okAt && <Ago at={data.okAt} />}.
            </p>
          )}
          <div className="workspace-columns">
            <Panel title="Jails" flush>
              {data.jails.length === 0 ? (
                <p className="panel-note">Fail2ban runs no jails.</p>
              ) : (
                <div className="table-scroll">
                  <table aria-label="Jails">
                    <thead>
                      <tr>
                        <th>Jail</th>
                        <th>Banned</th>
                        <th>Total Banned</th>
                        <th>Failed</th>
                        <th>Ban Time</th>
                        <th>Find Time</th>
                        <th>Max Retry</th>
                      </tr>
                    </thead>
                    <tbody>
                      {data.jails.map((j) => (
                        <tr key={j.name}>
                          <td>
                            <button
                              type="button"
                              className="link-button row-link"
                              onClick={() =>
                                setJail(jail === j.name ? "" : j.name)
                              }
                            >
                              {j.name}
                            </button>
                          </td>
                          <td>{j.currentBanned}</td>
                          <td>{j.totalBanned}</td>
                          <td>
                            {j.currentFailed}{" "}
                            <span className="muted">/ {j.totalFailed}</span>
                          </td>
                          <td>{seconds(j.banTime)}</td>
                          <td>{seconds(j.findTime)}</td>
                          <td>{j.maxRetry ?? "Unknown"}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Panel>
            <Panel title="Bans" meta="Last 7 days">
              <BanChart
                points={data.hourly}
                label={`Bans on ${environment.name}, last 7 days`}
                at={data.checkedAt ?? undefined}
              />
            </Panel>
          </div>
          <div className="host-tabs" role="tablist" aria-label="Fail2ban views">
            {(
              [
                ["banned", "Banned Addresses"],
                ["history", "History"],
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
          {view === "banned" ? (
            <Panel
              title="Banned Addresses"
              meta={
                data.truncated
                  ? "Fail2ban listed more than WeManageIt keeps"
                  : undefined
              }
              flush
            >
              <div className="toolbar">
                <input
                  aria-label="Search banned addresses"
                  placeholder="Search addresses"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
                <select
                  aria-label="Jail"
                  value={jail}
                  onChange={(e) => setJail(e.target.value)}
                >
                  <option value="">All jails</option>
                  {data.jails.map((j) => (
                    <option key={j.name}>{j.name}</option>
                  ))}
                </select>
              </div>
              {bans.length === 0 ? (
                <p className="panel-note">
                  {data.bans.length
                    ? "No banned address matches."
                    : "Nothing is banned."}
                </p>
              ) : (
                <div className="table-scroll">
                  <table aria-label="Banned addresses">
                    <thead>
                      <tr>
                        <th>Address</th>
                        <th>Jail</th>
                        <th>Banned</th>
                        <th>Ends</th>
                        {act && <th aria-label="Actions" />}
                      </tr>
                    </thead>
                    <tbody>
                      {bans.slice(0, 2000).map((b) => (
                        <tr key={b.jail + " " + b.address}>
                          <td>
                            <code>{b.address}</code>
                          </td>
                          <td>{b.jail}</td>
                          <td>
                            <Ago at={b.bannedAt ?? b.firstSeen} />
                          </td>
                          <td>
                            {b.endsAt ? (
                              <Ago at={b.endsAt} />
                            ) : b.bannedAt ? (
                              "Permanent"
                            ) : (
                              "Unknown"
                            )}
                          </td>
                          {act && (
                            <td>
                              <button
                                type="button"
                                onClick={() =>
                                  setUnban({ address: b.address, jail: b.jail })
                                }
                              >
                                Unban
                              </button>
                            </td>
                          )}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  {bans.length > 2000 && (
                    <p className="panel-note">
                      Showing 2,000 of {bans.length}; search to narrow them.
                    </p>
                  )}
                </div>
              )}
            </Panel>
          ) : (
            <Panel title="History" meta="Bans, unbans and expiries" flush>
              {!events ? (
                <LoadingPlaceholder label="Loading history…" inset />
              ) : events.length === 0 ? (
                <p className="panel-note">No history yet.</p>
              ) : (
                <div className="table-scroll">
                  <table aria-label="Fail2ban history">
                    <thead>
                      <tr>
                        <th>When</th>
                        <th>Event</th>
                        <th>Address</th>
                        <th>Jail</th>
                        <th>By</th>
                      </tr>
                    </thead>
                    <tbody>
                      {events.map((e) => (
                        <tr key={e.id}>
                          <td>
                            <Ago at={e.at} />
                          </td>
                          <td>
                            {e.kind === "ban"
                              ? "Banned"
                              : e.kind === "unban"
                                ? "Unbanned"
                                : "Ban ended"}
                          </td>
                          <td>
                            <code>{e.address}</code>
                          </td>
                          <td>{e.jail}</td>
                          <td>
                            {e.source === "wemanageit"
                              ? e.actor || "WeManageIt"
                              : "Fail2ban"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Panel>
          )}
        </>
      )}
      <Panel title="Ban and Unban Requests" flush>
        <Requests list={data.requests} />
      </Panel>
      {banning && (
        <BanDialog
          environment={id}
          jails={data.jails.map((j) => j.name)}
          onClose={() => setBanning(false)}
          onDone={(r) => {
            setBanning(false);
            setNotice(requested(r));
            void load();
          }}
        />
      )}
      {unban && (
        <UnbanDialog
          address={unban.address}
          where={`${environment.name} (${unban.jail})`}
          path={`/environments/${id}/fail2ban/unban`}
          body={{ address: unban.address, jail: unban.jail }}
          onClose={() => setUnban(null)}
          onDone={(r) => {
            setUnban(null);
            setNotice(requested(r));
            void load();
          }}
        />
      )}
    </div>
  );
}

/** SettingsDialog edits retention, spike thresholds, the Never Ban list
 * and the approval policy. */
function SettingsDialog({ onClose }: { onClose: () => void }) {
  const [s, setS] = useState<Fail2banSettings | null>(null),
    [protectedText, setProtectedText] = useState(""),
    [edited, setEdited] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const v = await api<Fail2banSettings>("/fail2ban/settings");
      setS(v);
      setProtectedText(v.protected.join("\n"));
      setEdited(false);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/fail2ban/settings"], load, {
    dirty: () => edited,
  });
  const set = (v: Fail2banSettings) => {
    setS(v);
    setEdited(true);
  };
  async function save() {
    if (!s) return;
    setBusy(true);
    setError("");
    try {
      await api<Fail2banSettings>("/fail2ban/settings", "PUT", {
        ...s,
        protected: protectedLines(protectedText),
      });
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Fail2ban Settings" onClose={onClose} wide>
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {!s ? (
        <LoadingPlaceholder label="Loading…" />
      ) : (
        <>
          <SettingScope scope="instance" changed={edited} />
          <Field
            label="Never ban"
            keepHint
            hint="Addresses and ranges, one per line. WeManageIt's own address and yours are always protected."
          >
            <textarea
              rows={5}
              value={protectedText}
              placeholder={"203.0.113.10\n10.0.0.0/8"}
              onChange={(e) => {
                setProtectedText(e.target.value);
                setEdited(true);
              }}
            />
          </Field>
          <div className="form-grid">
            <Field label="Ban spike: at least this many bans in 15 minutes">
              <input
                type="number"
                min={1}
                value={s.spikeMinimum}
                onChange={(e) =>
                  set({ ...s, spikeMinimum: Number(e.target.value) })
                }
              />
            </Field>
            <Field
              helpDoc="fail2ban"
              label="Ban spike: and this many times the usual"
              hint="The usual is the jail's median over 7 days."
            >
              <input
                type="number"
                min={1}
                step={0.5}
                value={s.spikeFactor}
                onChange={(e) =>
                  set({ ...s, spikeFactor: Number(e.target.value) })
                }
              />
            </Field>
            <Field
              helpDoc="fail2ban"
              label="Keep history (days)"
              hint="Ban history holds addresses, which are personal data."
            >
              <input
                type="number"
                min={7}
                max={365}
                value={s.eventDays}
                onChange={(e) =>
                  set({ ...s, eventDays: Number(e.target.value) })
                }
              />
            </Field>
            <Field label="Keep ban counts (days)">
              <input
                type="number"
                min={7}
                max={730}
                value={s.countDays}
                onChange={(e) =>
                  set({ ...s, countDays: Number(e.target.value) })
                }
              />
            </Field>
            <Field label="Approval needed for">
              <select
                value={s.approval.mode}
                onChange={(e) =>
                  set({
                    ...s,
                    approval: {
                      ...s.approval,
                      mode: e.target
                        .value as Fail2banSettings["approval"]["mode"],
                    },
                  })
                }
              >
                <option value="none">No request</option>
                <option value="unban">Unban requests</option>
                <option value="all">Ban and Unban requests</option>
              </select>
            </Field>
            <Field label="Approvals wait (hours)">
              <input
                type="number"
                min={1}
                max={720}
                value={s.approval.expiresHours}
                disabled={s.approval.mode === "none"}
                onChange={(e) =>
                  set({
                    ...s,
                    approval: {
                      ...s.approval,
                      expiresHours: Number(e.target.value),
                    },
                  })
                }
              />
            </Field>
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={s.approval.noSelfApproval}
              disabled={s.approval.mode === "none"}
              onChange={(e) =>
                set({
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
              onChange={(e) => set({ ...s, stepUpFleet: e.target.checked })}
            />
            Confirm who you are before banning or unbanning on several Servers
            at once
          </label>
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

/** Fail2banPage is the fleet's Fail2ban: Servers, addresses banned across
 * them, Ban Everywhere and Unban Everywhere. */
export default function Fail2banPage({
  user,
  onOpenServer,
}: {
  user: User;
  onOpenServer: (id: string) => void;
}) {
  const [fleet, setFleet] = useState<Fleet | null>(null),
    [addresses, setAddresses] = useState<FleetAddress[] | null>(null),
    [requests, setRequests] = useState<Fail2banRequest[]>([]),
    [query, setQuery] = useState(""),
    [search, setSearch] = useState(""),
    [banning, setBanning] = useState(false),
    [unban, setUnban] = useState<FleetAddress | null>(null),
    [settings, setSettings] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const [f, a, r] = await Promise.all([
        api<Fleet>("/fail2ban"),
        api<FleetAddress[]>(
          "/fail2ban/addresses" +
            (search ? "?q=" + encodeURIComponent(search) : ""),
        ),
        api<Fail2banRequest[]>("/fail2ban/requests"),
      ]);
      setFleet(f);
      setAddresses(a);
      setRequests(r.slice(0, 20));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [search]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/fail2ban"], load, {
    dirty: () => banning || !!unban || settings,
  });
  const running = fleet?.servers.filter((s) => s.state === "ok") ?? [];
  const act = canAct(user);
  return (
    <>
      <SectionTitle
        helpDoc="fail2ban"
        eyebrow="SECURITY"
        title="Fail2ban"
        description="Jails and banned addresses on your Servers, read through their agents every 5 minutes."
        action={
          <span className="inv-actions">
            {act && running.length > 0 && (
              <button className="danger" onClick={() => setBanning(true)}>
                <Ban size={16} aria-hidden="true" /> Ban Everywhere
              </button>
            )}
            {user.role === "admin" && (
              <button onClick={() => setSettings(true)}>
                <Settings2 size={16} aria-hidden="true" /> Fail2ban Settings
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
        <LoadingPlaceholder label="Loading Fail2ban…" kind="overview" />
      )}
      {fleet && fleet.servers.length === 0 ? (
        <Empty title="No Fail2ban Yet">
          WeManageIt reads Fail2ban on agent-managed Servers with host
          management turned on.{" "}
          <HelpTip as="span" doc="fail2ban">
            The agent needs -host-root, or Fail2ban running in a container.
          </HelpTip>
        </Empty>
      ) : (
        fleet && (
          <>
            <MetricStrip
              label="Fail2ban across the fleet"
              items={[
                {
                  label: "Servers Running Fail2ban",
                  value: fleet.running,
                  detail: `of ${fleet.servers.length} read`,
                },
                { label: "Currently Banned", value: fleet.banned },
                { label: "Bans in 24 Hours", value: fleet.bans24h },
                { label: "Servers with a Ban Spike", value: fleet.spiking },
              ]}
            />
            <div className="workspace-columns">
              <Panel title="Servers" flush>
                <div className="table-scroll">
                  <table aria-label="Servers">
                    <thead>
                      <tr>
                        <th>Server</th>
                        <th>Fail2ban</th>
                        <th>Jails</th>
                        <th>Banned</th>
                        <th>Bans in 24 h</th>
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
                              {s.spiking ? (
                                <Status tone="warn">
                                  Ban spike: {s.recent} in 15 min
                                </Status>
                              ) : (
                                <Status tone={st.tone}>{st.text}</Status>
                              )}
                            </td>
                            <td>{s.jails}</td>
                            <td>{s.banned}</td>
                            <td>{s.bans24h}</td>
                            <td>
                              {s.checkedAt ? <Ago at={s.checkedAt} /> : "Never"}
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              </Panel>
              <Panel title="Bans" meta="Last 7 days">
                <BanChart
                  points={fleet.hourly}
                  label="Bans across the fleet, last 7 days"
                  at={oldestRead(fleet.servers.map((s) => s.checkedAt))}
                />
              </Panel>
            </div>
          </>
        )
      )}
      <Panel title="Banned Addresses" meta="Most widely banned first" flush>
        <form
          className="toolbar"
          onSubmit={(e) => {
            e.preventDefault();
            setSearch(query.trim());
          }}
        >
          <input
            aria-label="Search for an address or range"
            placeholder="Address or range, such as 203.0.113.0/24"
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
        {!addresses ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : addresses.length === 0 ? (
          <p className="panel-note">
            {search ? "No banned address matches." : "Nothing is banned."}
          </p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Banned addresses across the fleet">
              <thead>
                <tr>
                  <th>Address</th>
                  <th>Servers</th>
                  <th>Where</th>
                  <th>Last Banned</th>
                  {act && <th aria-label="Actions" />}
                </tr>
              </thead>
              <tbody>
                {addresses.map((a) => (
                  <tr key={a.address}>
                    <td>
                      <code>{a.address}</code>
                    </td>
                    <td>{a.servers}</td>
                    <td>
                      {a.places
                        .slice(0, 4)
                        .map((p) => `${p.server} (${p.jail})`)
                        .join(", ")}
                      {a.places.length > 4 &&
                        ` and ${a.places.length - 4} more`}
                    </td>
                    <td>
                      <Ago at={a.lastSeen} />
                    </td>
                    {act && (
                      <td>
                        <button type="button" onClick={() => setUnban(a)}>
                          {a.servers > 1 ? "Unban Everywhere" : "Unban"}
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
      <Panel title="Ban and Unban Requests" flush>
        <Requests list={requests} />
      </Panel>
      <HelpTip doc="fail2ban" className="muted">
        <ShieldCheck size={14} aria-hidden="true" /> Ban spikes, protected
        addresses banned and Fail2ban stopping raise Fail2ban alerts, delivered
        by your Alerters' rules.
      </HelpTip>
      {banning && fleet && (
        <BanDialog
          jails={["sshd"]}
          servers={running.map((s) => ({ id: s.environmentId, name: s.name }))}
          onClose={() => setBanning(false)}
          onDone={(r) => {
            setBanning(false);
            setNotice(requested(r));
            void load();
          }}
        />
      )}
      {unban && (
        <UnbanDialog
          address={unban.address}
          where={
            unban.servers === 1
              ? unban.places[0].server
              : `${unban.servers} Servers`
          }
          path="/fail2ban/unban"
          body={{
            address: unban.address,
            servers: [...new Set(unban.places.map((p) => p.environmentId))],
          }}
          onClose={() => setUnban(null)}
          onDone={(r) => {
            setUnban(null);
            setNotice(requested(r));
            void load();
          }}
        />
      )}
      {settings && <SettingsDialog onClose={() => setSettings(false)} />}
    </>
  );
}
