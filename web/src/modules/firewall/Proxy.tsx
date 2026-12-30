// Firewall Management, phase FW2 (docs/FIREWALL.md): the Pangolin and
// Proxy tab, which reads Traefik's access logs (Pangolin's included)
// through each Server's agent, and the Cloudflare tab, which reads zones and
// security events through Cloudflare's API. Both are read-only: nothing is
// changed in a proxy, a firewall or Cloudflare.
import { CloudflareAuditPanels } from "./CloudflareAudit";
import { CloudflareChangesPanel } from "./CloudflareChanges";
import { useCallback, useEffect, useRef, useState } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message } from "../../lib/api";
import { formatTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { inBackground } from "../../lib/loading";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import BarChart from "../../components/BarChart";
import { HelpTip } from "../../components/HelpTip";
import {
  cloudflareStateText,
  collectChanges,
  eventAction,
  freshness,
  proxyStateText,
  share,
  sourceLabel,
  validProxyPath,
  type CloudflareConnection,
  type CloudflareView,
  type Collect,
  type KeyCount,
  type ProxyHost,
  type ProxyView,
  type SecurityEvent,
} from "./model";
import { titleCase } from "../../lib/workspaces";

/** usePoll calls read every seconds while the page is visible. */
function usePoll(read: () => unknown, seconds: number) {
  const latest = useRef(read);
  latest.current = read;
  useEffect(() => {
    let running = false;
    const t = setInterval(() => {
      if (running || document.visibilityState !== "visible") return;
      running = true;
      Promise.resolve(inBackground(() => latest.current())).finally(() => {
        running = false;
      });
    }, seconds * 1000);
    return () => clearInterval(t);
  }, [seconds]);
}

function TopList({
  title,
  list,
  label,
  code,
  empty,
}: {
  title: string;
  list: KeyCount[];
  label: string;
  code?: boolean;
  empty: string;
}) {
  return (
    <Panel title={title} flush>
      {list.length ? (
        <div className="table-scroll">
          <table aria-label={label}>
            <thead>
              <tr>
                <th>{titleCase(label)}</th>
                <th>Count</th>
              </tr>
            </thead>
            <tbody>
              {list.map((k) => (
                <tr key={k.key}>
                  <td className="wrap-anywhere">
                    {code ? <code>{k.key}</code> : k.key}
                    {k.geo && <span className="muted"> {k.geo}</span>}
                  </td>
                  <td>{k.count.toLocaleString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="panel-note">{empty}</p>
      )}
    </Panel>
  );
}

/** Requests lists refused requests and Cloudflare events with what was
 * asked. */
function Requests({ list, label }: { list: SecurityEvent[]; label: string }) {
  if (!list.length) return <p className="panel-note">Nothing refused yet.</p>;
  return (
    <div className="table-scroll">
      <table aria-label={label}>
        <thead>
          <tr>
            <th>When</th>
            <th>What</th>
            <th>From</th>
            <th>Request</th>
            <th>Rule</th>
            <th>Where</th>
          </tr>
        </thead>
        <tbody>
          {list.map((e) => (
            <tr key={e.id}>
              <td>
                <Ago at={e.at} />
              </td>
              <td>
                <Status
                  tone={
                    e.action === "allow" || e.action === "log"
                      ? "neutral"
                      : "bad"
                  }
                >
                  {eventAction(e.action)}
                </Status>
                {e.status ? <span className="muted"> {e.status}</span> : null}
                {e.weight > 1 && <span className="muted"> ×{e.weight}</span>}
              </td>
              <td>
                {e.srcIp ? <code>{e.srcIp}</code> : "-"}
                {e.geo && <span className="muted"> {e.geo}</span>}
              </td>
              <td className="wrap-anywhere">
                {[e.method, e.host, e.path].filter(Boolean).join(" ") || "-"}
                {e.userAgent && <div className="muted">{e.userAgent}</div>}
              </td>
              <td>{e.rule || "-"}</td>
              <td>{e.server || sourceLabel(e.source)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** CollectDialog changes what is collected on a Server, after a preview of
 * the change. */
export function CollectDialog({
  host,
  onClose,
  onSaved,
}: {
  host: { environmentId: string; name: string; collect: Collect };
  onClose: () => void;
  onSaved: () => void;
}) {
  const [c, setC] = useState<Collect>(host.collect),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const pathOK = validProxyPath(c.proxyPath);
  const secondsOK =
    Number.isInteger(c.trafficSeconds) &&
    c.trafficSeconds >= 5 &&
    c.trafficSeconds <= 60;
  const changes = collectChanges(host.collect, c);
  async function save() {
    const ok = await confirmAction({
      title: `Change Collection on “${host.name}”?`,
      body: changes.join(". ") + ". Nothing changes in any firewall or proxy.",
      confirmLabel: "Save Collection",
    });
    if (!ok) return;
    setBusy(true);
    try {
      await api<Collect>(
        `/environments/${host.environmentId}/firewall/collect`,
        "PUT",
        { ...c, proxyPath: c.proxyPath.trim() },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Collection on ${host.name}`} onClose={onClose}>
      <ErrorBox error={error} />
      <label className="check">
        <input
          type="checkbox"
          checked={c.proxyLog}
          onChange={(e) => setC({ ...c, proxyLog: e.target.checked })}
        />{" "}
        Read the Proxy Access Log
        <small className="help-text">
          The agent reads new lines of Traefik's access log (Pangolin runs
          Traefik) and sends counts and refused requests, never whole logs.
        </small>
      </label>
      <Field
        label="Access Log File"
        hint="Optional. A file below /var/log, /opt or /srv ending in .log or .json. Empty looks in the usual places, then at a running Traefik container."
        keepHint
        error={
          pathOK ? "" : "Use a .log or .json file below /var/log, /opt or /srv."
        }
      >
        <input
          value={c.proxyPath}
          placeholder="/var/log/traefik/access.log"
          onChange={(e) => setC({ ...c, proxyPath: e.target.value })}
        />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={c.traffic}
          onChange={(e) =>
            setC({
              ...c,
              traffic: e.target.checked,
              idsFlows: !e.target.checked && c.idsFlows,
            })
          }
          aria-describedby="collect-traffic-help"
        />{" "}
        Sample Traffic
      </label>
      <p className="help-text" id="collect-traffic-help">
        The agent reads the connection tracking and socket tables and sends
        per-minute totals per address, port and process. No packet contents.
      </p>
      <Field
        label="Sample Every (Seconds)"
        hint="5 to 60. Every 5 seconds while someone watches the Traffic tab."
        keepHint
        error={secondsOK ? "" : "Use 5 to 60 seconds."}
      >
        <input
          type="number"
          min={5}
          max={60}
          value={c.trafficSeconds}
          disabled={!c.traffic}
          onChange={(e) =>
            setC({ ...c, trafficSeconds: Number(e.target.value) })
          }
        />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={c.trafficDns}
          disabled={!c.traffic}
          onChange={(e) => setC({ ...c, trafficDns: e.target.checked })}
          aria-describedby="collect-dns-help"
        />{" "}
        Note Names From DNS Answers
      </label>
      <p className="help-text" id="collect-dns-help">
        The agent watches DNS answers the Server receives and keeps only name
        and address pairs. Needs CAP_NET_RAW.
      </p>
      <label className="check">
        <input
          type="checkbox"
          checked={c.ids}
          onChange={(e) =>
            setC({
              ...c,
              ids: e.target.checked,
              idsFlows: e.target.checked && c.idsFlows,
              idsPackets: e.target.checked && c.idsPackets,
            })
          }
          aria-describedby="collect-ids-help"
        />{" "}
        Read Intrusion Detection
      </label>
      <p className="help-text" id="collect-ids-help">
        The agent reads the logs of the Suricata and Zeek add-ons on the Server:
        alerts, and DNS, TLS and HTTP records. They watch and block nothing.
      </p>
      <label className="check">
        <input
          type="checkbox"
          checked={c.idsFlows}
          disabled={!c.ids || c.traffic}
          onChange={(e) => setC({ ...c, idsFlows: e.target.checked })}
          aria-describedby="collect-idsflows-help"
        />{" "}
        Use Suricata's Flows for Traffic
      </label>
      <p className="help-text" id="collect-idsflows-help">
        Fills the Traffic tab from Suricata instead of sampling. Not together
        with Sample Traffic.
      </p>
      <label className="check">
        <input
          type="checkbox"
          checked={c.idsPackets}
          disabled={!c.ids}
          onChange={(e) => setC({ ...c, idsPackets: e.target.checked })}
          aria-describedby="collect-idspackets-help"
        />{" "}
        Keep the Packet Behind Each Alert
      </label>
      <p className="help-text" id="collect-idspackets-help">
        Up to 16 KiB each, for the packet retention in the settings. Packets may
        hold payloads; downloading one needs the Intrusion Detection Evidence
        right and is audited.
      </p>
      {c.traffic && !host.collect.traffic && (
        <p className="notice warning" role="note">
          Sampling uses up to 250 ms of agent time per sample on the Server.
          Addresses are personal data in some places; they are kept whole for
          the full-address period, then truncated.
        </p>
      )}
      {changes.length > 0 && (
        <div className="notice" role="status">
          <strong>What Changes</strong>
          <ul className="plain-list">
            {changes.map((t) => (
              <li key={t}>{t}</li>
            ))}
          </ul>
        </div>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={
            busy ||
            !pathOK ||
            !secondsOK ||
            (c.traffic && c.idsFlows) ||
            changes.length === 0
          }
          onClick={() => void save()}
        >
          {busy ? "Saving…" : "Review and Save"}
        </button>
      </div>
    </Modal>
  );
}

export function ProxyTab() {
  const [view, setView] = useState<ProxyView | null>(null),
    [hours, setHours] = useState(1),
    [server, setServer] = useState(""),
    [error, setError] = useState(""),
    [editing, setEditing] = useState<ProxyHost | null>(null);
  const load = useCallback(async () => {
    try {
      const q = new URLSearchParams({
        hours: String(hours),
        live: "1",
        max: "5",
      });
      if (server) q.set("server", server);
      setView(await api<ProxyView>("/firewall/proxy?" + q.toString()));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [hours, server]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall"], load);
  usePoll(load, 5);
  const now = Date.now();
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the proxies…" kind="overview" />
    );
  const t = view.totals;
  const refused = t.denied + t.authFailed + t.rateLimited;
  const reading = view.servers.filter(
    (s) => s.state === "ok" && s.collect.proxyLog,
  );
  return (
    <>
      <ErrorBox error={error} />
      <div className="toolbar" role="group" aria-label="Proxy view">
        <label className="inline-field">
          Period{" "}
          <select
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          >
            <option value={1}>Last hour</option>
            <option value={24}>Last 24 hours</option>
            <option value={168}>Last 7 days</option>
          </select>
        </label>
        <label className="inline-field">
          Server{" "}
          <select value={server} onChange={(e) => setServer(e.target.value)}>
            <option value="">All</option>
            {view.servers.map((s) => (
              <option key={s.environmentId} value={s.environmentId}>
                {s.name}
              </option>
            ))}
          </select>
        </label>
        <span className="help-text">
          Read every {view.live.backgroundSeconds} s in the background
          {view.live.on ? ", and again while you watch" : ""}.
        </span>
      </div>
      {view.spikes.map((s) => (
        <div className="notice warning" role="status" key={s}>
          {s}
        </div>
      ))}
      {!view.servers.length ? (
        <Empty title="No Proxies Read Yet">
          WeManageIt reads Traefik's access log, and Pangolin's, on
          agent-managed Servers with host management turned on.{" "}
          <HelpTip as="span" doc="firewall">
            Turn on Traefik's access log; JSON is read best.
          </HelpTip>
        </Empty>
      ) : (
        <>
          <MetricStrip
            label="Proxy requests"
            items={[
              {
                label: "Proxies Read",
                value: reading.length,
                detail: `of ${view.servers.length}`,
              },
              { label: "Requests", value: t.requests.toLocaleString() },
              {
                label: "Server Errors (5xx)",
                value: t.s5xx.toLocaleString(),
                detail: share(t.s5xx, t.requests),
              },
              {
                label: "Refused",
                value: refused.toLocaleString(),
                detail: share(refused, t.requests),
              },
              { label: "Mean Response", value: `${t.avgMs} ms` },
            ]}
          />
          <Panel title="Servers" flush>
            <div className="table-scroll">
              <table aria-label="Servers and their proxies">
                <thead>
                  <tr>
                    <th>Server</th>
                    <th>State</th>
                    <th>Log</th>
                    <th>Requests</th>
                    <th>Refused</th>
                    <th>Freshness</th>
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {view.servers.map((s) => {
                    const st = proxyStateText(s);
                    const f = freshness(s.checkedAt, now, 60, s.staleReason);
                    const r =
                      s.totals.denied +
                      s.totals.authFailed +
                      s.totals.rateLimited;
                    return (
                      <tr key={s.environmentId}>
                        <td>{s.name}</td>
                        <td>
                          <Status tone={st.tone}>{st.text}</Status>
                          {s.state !== "ok" && s.message && (
                            <div className="muted">{s.message}</div>
                          )}
                        </td>
                        <td className="wrap-anywhere">
                          {s.source || "-"}
                          {s.format && (
                            <div className="muted">
                              {s.format === "json"
                                ? "JSON"
                                : "Common log format"}
                            </div>
                          )}
                        </td>
                        <td>{s.totals.requests.toLocaleString()}</td>
                        <td>{r.toLocaleString()}</td>
                        <td>
                          {s.checkedAt ? (
                            <>
                              <Status tone={f.fresh ? "good" : "warn"}>
                                {f.fresh ? "Current" : "Stale"}
                              </Status>
                              <div className="muted">{f.text}</div>
                            </>
                          ) : (
                            <span className="muted">{s.staleReason}</span>
                          )}
                        </td>
                        <td>
                          {s.mayCollect && (
                            <button
                              type="button"
                              onClick={() => setEditing(s)}
                              aria-label={`Change collection on ${s.name}`}
                            >
                              Collection
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </Panel>
          <Panel
            title="Requests"
            meta={view.step === "minute" ? "Per minute" : "Per hour"}
          >
            {view.series.some((p) => p.requests > 0) ? (
              <BarChart
                at={view.generatedAt}
                label={`Proxy requests ${view.step === "minute" ? "per minute" : "per hour"}, answered and refused`}
                categories={view.series.map((p) =>
                  formatTime(
                    p.at,
                    view.hours > 24
                      ? { weekday: "short", hour: "2-digit" }
                      : { hour: "2-digit", minute: "2-digit" },
                  ),
                )}
                series={[
                  {
                    label: "Answered",
                    values: view.series.map(
                      (p) =>
                        p.requests - p.denied - p.authFailed - p.rateLimited,
                    ),
                  },
                  {
                    label: "Refused",
                    values: view.series.map(
                      (p) => p.denied + p.authFailed + p.rateLimited,
                    ),
                  },
                ]}
              />
            ) : (
              <p className="panel-text">No requests in this period.</p>
            )}
            <ul className="plain-list">
              <li>Denied (403): {t.denied.toLocaleString()}</li>
              <li>Sign-ins refused (401): {t.authFailed.toLocaleString()}</li>
              <li>Rate limited (429): {t.rateLimited.toLocaleString()}</li>
            </ul>
          </Panel>
          <Panel
            title="Routers"
            meta="Pangolin resources and Traefik routers"
            flush
          >
            {view.routers.length ? (
              <div className="table-scroll">
                <table aria-label="Routers and their requests">
                  <thead>
                    <tr>
                      <th>Router</th>
                      <th>Server</th>
                      <th>Requests</th>
                      <th>Per Minute</th>
                      <th>5xx</th>
                      <th>Refused</th>
                      <th>Mean Response</th>
                    </tr>
                  </thead>
                  <tbody>
                    {view.routers.map((r) => (
                      <tr key={r.server + r.router}>
                        <td className="wrap-anywhere">
                          <code>{r.router}</code>
                        </td>
                        <td>{r.server}</td>
                        <td>{r.requests.toLocaleString()}</td>
                        <td>{r.perMinute.toFixed(1)}</td>
                        <td>{share(r.s5xx, r.requests)}</td>
                        <td>
                          {(
                            r.denied +
                            r.authFailed +
                            r.rateLimited
                          ).toLocaleString()}
                        </td>
                        <td>{r.avgMs} ms</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <p className="panel-note">No requests in this period.</p>
            )}
          </Panel>
          <div className="workspace-columns">
            <TopList
              title="Top Paths"
              label="Path"
              list={view.topPaths}
              code
              empty="No paths yet."
            />
            <TopList
              title="Top User Agents"
              label="User agent"
              list={view.topAgents}
              empty="No user agents yet."
            />
          </div>
          <TopList
            title="Most Refused Clients"
            label="Client"
            list={view.topClients}
            code
            empty="No client was refused in this period."
          />
          <Panel title="Refused Requests" meta="Latest" flush>
            <Requests list={view.recent} label="Refused proxy requests" />
          </Panel>
        </>
      )}
      {editing && (
        <CollectDialog
          host={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </>
  );
}

/** ConnectionDialog adds a Cloudflare connection or changes one. */
function ConnectionDialog({
  connection,
  onClose,
  onSaved,
}: {
  connection: CloudflareConnection | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(connection?.name ?? ""),
    [token, setToken] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const nameOK = /^[\p{L}\p{N} ._-]{1,80}$/u.test(name.trim());
  async function save() {
    setBusy(true);
    try {
      if (connection)
        await api(`/firewall/cloudflare/connections/${connection.id}`, "PUT", {
          name: name.trim(),
          token: token.trim(),
          revision: connection.revision,
        });
      else
        await api("/firewall/cloudflare/connections", "POST", {
          name: name.trim(),
          token: token.trim(),
        });
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={
        connection ? `Change ${connection.name}` : "Add Cloudflare Connection"
      }
      onClose={onClose}
    >
      <ErrorBox error={error} />
      <p className="help-text">
        WeManageIt only reads Cloudflare: zones, their security level and
        security events. Create an API token with Zone Read and Analytics Read
        on the zones to watch.
      </p>
      <Field label="Name">
        <input
          value={name}
          autoFocus
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <Field
        label="API Token"
        hint={
          connection
            ? "Leave empty to keep the saved token. It is stored encrypted and never shown again."
            : "Stored encrypted and never shown again."
        }
        keepHint
      >
        <input
          type="password"
          autoComplete="off"
          value={token}
          onChange={(e) => setToken(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || !nameOK || (!connection && !token.trim())}
          onClick={() => void save()}
        >
          {busy ? "Saving…" : connection ? "Save Connection" : "Add Connection"}
        </button>
      </div>
    </Modal>
  );
}

export function CloudflareTab() {
  const [view, setView] = useState<CloudflareView | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(""),
    [editing, setEditing] = useState<CloudflareConnection | "new" | null>(null);
  const load = useCallback(async () => {
    try {
      setView(await api<CloudflareView>("/firewall/cloudflare"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall"], load);
  async function readNow(c: CloudflareConnection) {
    setBusy(c.id);
    try {
      await api(`/firewall/cloudflare/connections/${c.id}/refresh`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function remove(c: CloudflareConnection) {
    const ok = await confirmAction({
      title: `Remove Connection “${c.name}”?`,
      body: "WeManageIt forgets its token and zones. Events already read stay until they expire. Nothing changes in Cloudflare.",
      confirmLabel: "Remove Connection",
      danger: true,
    });
    if (!ok) return;
    try {
      await api(`/firewall/cloudflare/connections/${c.id}`, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading Cloudflare…" kind="overview" />
    );
  const a = view.actions;
  const add = (
    <button type="button" className="primary" onClick={() => setEditing("new")}>
      <Plus size={16} aria-hidden="true" /> Add Connection
    </button>
  );
  return (
    <>
      <ErrorBox error={error} />
      {!view.connections.length ? (
        <Empty title="No Cloudflare Connection" action={add}>
          Add an API token with Zone Read and Analytics Read to see your zones'
          security level and the requests Cloudflare blocked or challenged.
          WeManageIt changes nothing in Cloudflare unless you allow it.
        </Empty>
      ) : (
        <>
          <MetricStrip
            label="Cloudflare security events, last 24 hours"
            items={[
              { label: "Blocked", value: (a.block ?? 0).toLocaleString() },
              {
                label: "Challenged",
                value: (a.challenge ?? 0).toLocaleString(),
              },
              {
                label: "Rate Limited",
                value: (a.rate_limited ?? 0).toLocaleString(),
              },
              {
                label: "Zones",
                value: view.connections.reduce((n, c) => n + c.zones.length, 0),
              },
            ]}
          />
          <Panel
            title="Connections"
            meta={`Read every ${Math.round(view.seconds / 60)} min`}
            action={add}
            flush
          >
            {view.connections.map((c) => {
              const st = cloudflareStateText(c.state);
              return (
                <section
                  key={c.id}

                  aria-label={c.name}
                >
                  <div className="toolbar">
                    <strong>{c.name}</strong>
                    <Status tone={st.tone}>{st.text}</Status>
                    {c.checkedAt && <Ago at={c.checkedAt} prefix="read " />}
                    <button
                      type="button"
                      onClick={() => void readNow(c)}
                      disabled={busy === c.id}
                    >
                      <RefreshCw size={16} aria-hidden="true" /> Read Now
                    </button>
                    <button type="button" onClick={() => setEditing(c)}>
                      Change
                    </button>
                    <button type="button" onClick={() => void remove(c)}>
                      Remove
                    </button>
                  </div>
                  {c.message && <p className="panel-note">{c.message}</p>}
                  {c.zones.length ? (
                    <div className="table-scroll">
                      <table aria-label={`Zones of ${c.name}`}>
                        <thead>
                          <tr>
                            <th>Zone</th>
                            <th>Status</th>
                            <th>Plan</th>
                            <th>Security Level</th>
                            <th>Events Read</th>
                          </tr>
                        </thead>
                        <tbody>
                          {c.zones.map((z) => (
                            <tr key={z.id}>
                              <td>{z.name}</td>
                              <td>
                                <Status
                                  tone={
                                    z.paused
                                      ? "warn"
                                      : z.status === "active"
                                        ? "good"
                                        : "neutral"
                                  }
                                >
                                  {z.paused ? "Paused" : z.status || "-"}
                                </Status>
                                {z.message && (
                                  <div className="muted">{z.message}</div>
                                )}
                              </td>
                              <td>{z.plan || "-"}</td>
                              <td>{z.securityLevel || "-"}</td>
                              <td>{z.events.toLocaleString()}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  ) : (
                    <p className="panel-note">No zones read yet.</p>
                  )}
                </section>
              );
            })}
          </Panel>
          <CloudflareChangesPanel connections={view.connections} />
          <CloudflareAuditPanels connections={view.connections} />
          <Panel title="Security Events" meta="Last 24 hours">
            {view.hourly.some((h) => h.blocked + h.challenged + h.other > 0) ? (
              <BarChart
                label="Cloudflare security events per hour, last 24 hours"
                at={view.generatedAt}
                categories={view.hourly.map((h) =>
                  formatTime(h.at, { hour: "2-digit", minute: "2-digit" }),
                )}
                series={[
                  {
                    label: "Blocked",
                    values: view.hourly.map((h) => h.blocked),
                  },
                  {
                    label: "Challenged",
                    values: view.hourly.map((h) => h.challenged),
                  },
                  { label: "Other", values: view.hourly.map((h) => h.other) },
                ]}
              />
            ) : (
              <p className="panel-text">No security events in 24 hours.</p>
            )}
          </Panel>
          <div className="workspace-columns">
            <TopList
              title="Top Rules"
              label="Rule"
              list={view.topRules}
              empty="No rule matched."
            />
            <TopList
              title="Top Countries"
              label="Country"
              list={view.topCountries}
              empty="No countries yet."
            />
          </div>
          <div className="workspace-columns">
            <TopList
              title="Top Hosts"
              label="Host"
              list={view.topHosts}
              empty="No hosts yet."
            />
            <TopList
              title="Top Paths"
              label="Path"
              list={view.topPaths}
              code
              empty="No paths yet."
            />
          </div>
          <TopList
            title="Top Sources"
            label="Address"
            list={view.topSources}
            code
            empty="No sources yet."
          />
          <Panel title="Latest Events" flush>
            <Requests list={view.recent} label="Cloudflare security events" />
          </Panel>
        </>
      )}
      {editing && (
        <ConnectionDialog
          connection={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </>
  );
}
