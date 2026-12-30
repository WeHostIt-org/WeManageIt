// FW8: the Investigate, Logs, Reports and Alerts tabs (docs/FIREWALL.md).
// All of them read; notes, saved hunts and report schedules change nothing
// on any Server. Blocking an address from an investigation opens the
// guarded Cloudflare change dialog, with its preview and typed
// confirmation.
import { useCallback, useEffect, useState } from "react";
import { Download, Search } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { confirmAction } from "../../components/ConfirmDialog";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, MetricStrip, Panel, Status } from "../../components/workspace";
import { CloudflareChangeDialog } from "./CloudflareChanges";
import type { CloudflareChanges } from "./fw6";
import { FirstRows } from "./IDS";
import {
  eventAction,
  sourceLabel,
  sourceLabels,
  type CloudflareConnection,
  type Overview,
  type SecurityEvent,
} from "./model";
import {
  auditActionLabel,
  bytesText,
  cadenceLabel,
  emptyHunt,
  firewallAlert,
  sortAlerts,
  huntHours,
  huntParams,
  huntSummary,
  looksLikeAddress,
  reportDays,
  reportKindLabel,
  reportKinds,
  scheduleStateText,
  type AddressInvestigation,
  type Attacker,
  type HostInvestigation,
  type Hunt,
  type HuntQuery,
  type HuntResult,
  type NamedCount,
  type PersonInvestigation,
  type Report,
  type ReportKind,
  type ReportsView,
  type Schedule,
} from "./fw8";
import { titleCase } from "../../lib/workspaces";
import { LinkedPanels, TimelinePanel } from "./Timeline";
import { scoreTone } from "./insight";

/** download fetches a file from the API and saves it. */
async function download(path: string, name: string) {
  const response = await fetch("/api" + path, { credentials: "same-origin" });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw new Error(data.error || "Download failed");
  }
  const blob = await response.blob();
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
  URL.revokeObjectURL(url);
}

function Counts({
  list,
  label,
  name,
  format = (s) => s,
}: {
  list: NamedCount[];
  label: string;
  name: string;
  format?: (s: string) => string;
}) {
  if (!list.length) return <p className="panel-note">None.</p>;
  return (
    <div className="table-scroll">
      <table aria-label={label}>
        <thead>
          <tr>
            <th>{name}</th>
            <th>Events</th>
          </tr>
        </thead>
        <tbody>
          {list.map((c) => (
            <tr key={c.name}>
              <td>{format(c.name)}</td>
              <td>{c.count.toLocaleString()}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function EventTable({
  list,
  label,
  http = false,
}: {
  list: SecurityEvent[];
  label: string;
  http?: boolean;
}) {
  if (!list.length) return <p className="panel-note">No events.</p>;
  return (
    <FirstRows items={list} noun="Events">
      {(shown) => (
        <div className="table-scroll">
          <table aria-label={label}>
            <thead>
              <tr>
                <th>When</th>
                <th>What</th>
                <th>Source</th>
                <th>From</th>
                {http ? <th>Request</th> : <th>Port</th>}
                <th>Rule</th>
                <th>Server</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((e) => (
                <tr key={e.id}>
                  <td className="nowrap">{formatDateTime(e.at)}</td>
                  <td>{eventAction(e.action)}</td>
                  <td>{sourceLabel(e.source)}</td>
                  <td>
                    <code>{e.srcIp || "-"}</code>
                  </td>
                  {http ? (
                    <td>
                      {[e.method, e.host, e.path].filter(Boolean).join(" ") ||
                        "-"}
                      {e.status ? ` (${e.status})` : ""}
                    </td>
                  ) : (
                    <td>{e.port ? `${e.port}/${e.proto}` : "-"}</td>
                  )}
                  <td>{e.rule || "-"}</td>
                  <td>{e.server || "Cloudflare"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </FirstRows>
  );
}

function AttackersTable({
  list,
  onOpen,
}: {
  list: Attacker[];
  onOpen: (address: string) => void;
}) {
  if (!list.length)
    return <p className="panel-note">No blocked or refused addresses.</p>;
  return (
    <FirstRows items={list} noun="Addresses">
      {(shown) => (
        <div className="table-scroll">
          <table aria-label="Top attackers">
            <thead>
              <tr>
                <th>Address</th>
                <th>Events</th>
                <th>Servers</th>
                <th>Sources</th>
                <th>Country</th>
                <th>Last Seen</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((a) => (
                <tr key={a.address}>
                  <td>
                    <button
                      type="button"
                      className="link"
                      onClick={() => onOpen(a.address)}
                    >
                      {a.address}
                    </button>
                    {a.truncated && <div className="muted">Network only</div>}
                  </td>
                  <td>{a.events.toLocaleString()}</td>
                  <td>{a.servers}</td>
                  <td>{a.sources.map(sourceLabel).join(", ")}</td>
                  <td>
                    {a.geo || "-"}
                    {a.asOrg && <div className="muted">{a.asOrg}</div>}
                  </td>
                  <td>
                    <Ago at={a.lastSeen} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </FirstRows>
  );
}

function NoteDialog({
  address,
  onClose,
  onDone,
}: {
  address: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [text, setText] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    setError("");
    try {
      await api("/firewall/investigate/notes", "POST", { address, text });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Add a Note on ${address}`} onClose={onClose} medium>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <Field label="Note" hint="At most 2,000 characters." required>
          <textarea
            rows={5}
            maxLength={2000}
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </Field>
        <p className="help-text">
          After the full-address period the note keeps only the address's
          network, and addresses written in it become networks too.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !text.trim()}
          >
            Add Note
          </button>
        </div>
      </form>
    </Modal>
  );
}

function AddressPage({
  data,
  version,
  admin,
  onReload,
  onLogs,
}: {
  data: AddressInvestigation;
  version: string;
  admin: boolean;
  onReload: () => void;
  onLogs: (address: string) => void;
}) {
  const [noting, setNoting] = useState(false),
    [names, setNames] = useState<string[] | null>(null),
    [error, setError] = useState(""),
    [cf, setCf] = useState<{
      changes: CloudflareChanges;
      connections: CloudflareConnection[];
    } | null>(null),
    [blocking, setBlocking] = useState<CloudflareConnection | null>(null);
  useEffect(() => {
    if (!admin || !data.single) return;
    void Promise.all([
      api<CloudflareChanges>("/firewall/cloudflare/changes"),
      api<CloudflareConnection[]>("/firewall/cloudflare/connections"),
    ])
      .then(([changes, connections]) => setCf({ changes, connections }))
      .catch(() => setCf(null));
  }, [admin, data.single]);
  async function reverse() {
    setError("");
    try {
      const r = await api<{ names: string[]; error?: string }>(
        "/firewall/investigate/address/reverse-dns",
        "POST",
        { address: data.query },
      );
      setNames(r.names);
    } catch (e) {
      setError(message(e));
    }
  }
  async function archive(id: string) {
    if (
      !(await confirmAction({
        title: "Archive This Note?",
        body: "It is hidden from the address's page and kept, not deleted.",
        confirmLabel: "Archive Note",
      }))
    )
      return;
    try {
      await api(`/firewall/investigate/notes/${id}/archive`, "POST");
      onReload();
    } catch (e) {
      setError(message(e));
    }
  }
  const writable =
    cf?.changes.on && cf.connections.filter((c) => c.writes && c.zones.length);
  return (
    <>
      <ErrorBox error={error} />
      <Panel
        title={data.query}
        meta={data.single ? "Address" : "Range"}
        action={
          <div className="toolbar">
            <button type="button" onClick={() => onLogs(data.query)}>
              Open in Logs
            </button>
            {data.canReverseDns && (
              <button type="button" onClick={() => void reverse()}>
                Look Up Reverse DNS
              </button>
            )}
            {data.canNote && data.single && (
              <button type="button" onClick={() => setNoting(true)}>
                Add Note
              </button>
            )}
            {writable &&
              writable.map((c) => (
                <button type="button" key={c.id} onClick={() => setBlocking(c)}>
                  Block in {c.name}
                </button>
              ))}
          </div>
        }
      >
        <MetricStrip
          label="What WeManageIt saw"
          items={[
            { label: "Events", value: data.events.toLocaleString() },
            { label: "Servers", value: data.servers.length },
            { label: "Blocked Now", value: data.blocks.length },
            { label: "Feed Entries", value: data.feedHits.length },
            { label: "IDS Alerts", value: data.alerts.length },
          ]}
        />
        <dl className="facts">
          <dt>Country</dt>
          <dd>{data.geo || "Unknown"}</dd>
          <dt>Network</dt>
          <dd>
            {data.asn ? `AS${data.asn} ${data.asOrg}` : data.asOrg || "Unknown"}
          </dd>
          <dt>Seen</dt>
          <dd>
            {data.firstSeen && data.lastSeen
              ? `${formatDateTime(data.firstSeen)} to ${formatDateTime(data.lastSeen)}`
              : "Never in the kept events"}
          </dd>
          <dt>Names Seen in DNS</dt>
          <dd>{data.names.length ? data.names.join(", ") : "None"}</dd>
          {names && (
            <>
              <dt>Reverse DNS</dt>
              <dd>{names.length ? names.join(", ") : "No name"}</dd>
            </>
          )}
          {data.protected !== undefined && (
            <>
              <dt>Protected</dt>
              <dd>
                <Status tone={data.protected ? "good" : "neutral"}>
                  {data.protected
                    ? "Yes, never banned"
                    : "No, not on a protected list"}
                </Status>
              </dd>
            </>
          )}
        </dl>
        {data.truncated > 0 && (
          <p className="notice" role="note">
            {data.truncated.toLocaleString()} older events are kept only as the
            address's network (after {data.fullIpDays} days) and are not in
            these totals.
          </p>
        )}
      </Panel>
      <TimelinePanel about="address" value={data.query} version={version} />
      <LinkedPanels
        cases={data.cases}
        detections={data.detections}
        detectionDays={30}
      />
      <div className="panel-grid">
        <Panel title="By Source">
          <Counts
            list={data.bySource}
            label="Events by source"
            name="Source"
            format={sourceLabel}
          />
        </Panel>
        <Panel title="By Action">
          <Counts
            list={data.byAction}
            label="Events by action"
            name="Action"
            format={eventAction}
          />
        </Panel>
        <Panel title="Rules, Jails and Scenarios">
          <Counts list={data.rules} label="Events by rule" name="Rule" />
        </Panel>
        <Panel title="Ports">
          <Counts list={data.ports} label="Events by port" name="Port" />
        </Panel>
      </div>
      <Panel title="Servers Touched">
        {data.servers.length === 0 ? (
          <p className="panel-note">None of your Servers saw it.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Servers that saw the address">
              <thead>
                <tr>
                  <th>Server</th>
                  <th>Events</th>
                  <th>Last Seen</th>
                </tr>
              </thead>
              <tbody>
                {data.servers.map((s) => (
                  <tr key={s.environmentId}>
                    <td>{s.server}</td>
                    <td>{s.events.toLocaleString()}</td>
                    <td>
                      <Ago at={s.lastSeen} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="Blocks and Bans">
        {data.blocks.length === 0 &&
        data.responses.length === 0 &&
        data.cloudflare.length === 0 ? (
          <p className="panel-note">Nothing blocks it now.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Blocks and bans of the address">
              <thead>
                <tr>
                  <th>What</th>
                  <th>Where</th>
                  <th>State</th>
                </tr>
              </thead>
              <tbody>
                {data.blocks.map((b) => (
                  <tr key={"b" + b.address}>
                    <td>
                      <code>{b.address}</code>
                    </td>
                    <td>
                      {b.places
                        .map((p) => `${sourceLabel(p.source)} on ${p.server}`)
                        .join(", ")}
                    </td>
                    <td>Blocked</td>
                  </tr>
                ))}
                {data.responses.map((r) => (
                  <tr key={"r" + r.id}>
                    <td>
                      <code>{r.address}</code>
                    </td>
                    <td>Active response rule {r.rule}</td>
                    <td>
                      {r.state} until {formatDateTime(r.expiresAt)}
                    </td>
                  </tr>
                ))}
                {data.cloudflare.map((c) => (
                  <tr key={"c" + c.id}>
                    <td>
                      <code>{c.value}</code>
                    </td>
                    <td>Cloudflare {c.zone}</td>
                    <td>
                      {c.mode}, {c.state} until {formatDateTime(c.expiresAt)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="Threat Intel">
        {data.feedHits.length === 0 && data.matches.length === 0 ? (
          <p className="panel-note">No enabled feed lists it.</p>
        ) : (
          <ul className="plain-list">
            {data.feedHits.map((h) => (
              <li key={h.feed + h.network}>
                {h.feed} lists <code>{h.network}</code> ({h.action})
                {h.note && <span className="muted"> {h.note}</span>}
              </li>
            ))}
            {data.matches.map((m) => (
              <li key={"m" + m.feed}>
                Matched {m.feed} {m.hits.toLocaleString()} times, last{" "}
                <Ago at={m.lastSeen} />
              </li>
            ))}
          </ul>
        )}
      </Panel>
      <Panel title="Intrusion Detection Alerts">
        {data.alerts.length === 0 ? (
          <p className="panel-note">No alerts.</p>
        ) : (
          <FirstRows items={data.alerts} noun="Alerts">
            {(shown) => (
              <div className="table-scroll">
                <table aria-label="Intrusion detection alerts of the address">
                  <thead>
                    <tr>
                      <th>When</th>
                      <th>Signature</th>
                      <th>Severity</th>
                      <th>Server</th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((a) => (
                      <tr key={a.id}>
                        <td className="nowrap">{formatDateTime(a.at)}</td>
                        <td>{a.signature}</td>
                        <td>{a.severity}</td>
                        <td>{a.server}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </FirstRows>
        )}
      </Panel>
      <Panel title="Traffic">
        {data.flows.length === 0 ? (
          <p className="panel-note">No sampled traffic with it.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Traffic with the address">
              <thead>
                <tr>
                  <th>Server</th>
                  <th>Ports</th>
                  <th>In</th>
                  <th>Out</th>
                  <th>Connections</th>
                </tr>
              </thead>
              <tbody>
                {data.flows.map((f) => (
                  <tr key={f.environmentId}>
                    <td>{f.server}</td>
                    <td>{f.ports.join(", ") || "-"}</td>
                    <td>{bytesText(f.bytesIn)}</td>
                    <td>{bytesText(f.bytesOut)}</td>
                    <td>{f.connections.toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="HTTP Requests">
        <EventTable list={data.requests} label="HTTP requests" http />
      </Panel>
      <Panel title="Recent Events">
        <EventTable list={data.recent} label="Recent events" />
      </Panel>
      {data.canNote && (
        <Panel title="Notes">
          {data.notes.length === 0 ? (
            <p className="panel-note">No notes.</p>
          ) : (
            <ul className="plain-list">
              {data.notes.map((n) => (
                <li key={n.id}>
                  <p className="pre-wrap">{n.text}</p>
                  <div className="muted">
                    {n.author}, {formatDateTime(n.createdAt)}
                    {n.truncated && `, network ${n.address}`}
                  </div>
                  {(n.mine || admin) && (
                    <button type="button" onClick={() => void archive(n.id)}>
                      Archive Note
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Panel>
      )}
      {noting && (
        <NoteDialog
          address={data.query}
          onClose={() => setNoting(false)}
          onDone={() => {
            setNoting(false);
            onReload();
          }}
        />
      )}
      {blocking && cf && (
        <CloudflareChangeDialog
          kind="block"
          connection={blocking}
          maxHours={cf.changes.underAttackHours}
          initialValue={data.query}
          onClose={() => setBlocking(null)}
          onDone={() => {
            setBlocking(null);
            onReload();
          }}
        />
      )}
    </>
  );
}

function HostPage({ data }: { data: HostInvestigation }) {
  return (
    <>
      <Panel title={data.server} meta="Server">
        <MetricStrip
          label="The Server's firewall over 24 hours"
          items={[
            { label: "Events", value: data.events24h.toLocaleString() },
            { label: "Refused", value: data.blocked24h.toLocaleString() },
            { label: "Blocked Addresses", value: data.blocks },
            { label: "IDS Alerts", value: data.alerts24h },
            { label: "Active Bans", value: data.responses },
          ]}
        />
        <dl className="facts">
          <dt>Firewall</dt>
          <dd>
            {data.state
              ? `${data.state}, ${data.controlling || "no engine"} with ${data.rules} rules`
              : "Not read yet"}
          </dd>
          <dt>Managed Rule Set</dt>
          <dd>
            {data.ruleSet
              ? `${data.ruleSet}${data.drift ? ` (${data.drift.replace("_", " ")})` : ""}`
              : "None"}
          </dd>
          {data.posture && (
            <>
              <dt>Posture Score</dt>
              <dd>
                <Status tone={scoreTone(data.posture.score)}>
                  {data.posture.score} of 100
                </Status>
                {data.posture.reasons.map((r) => (
                  <div className="muted" key={r.kind}>
                    -{r.points}: {r.text}
                  </div>
                ))}
              </dd>
            </>
          )}
          <dt>Traffic</dt>
          <dd>
            {bytesText(data.flows24h.bytesIn)} in,{" "}
            {bytesText(data.flows24h.bytesOut)} out,{" "}
            {data.flows24h.remotes.toLocaleString()} remote addresses
          </dd>
        </dl>
      </Panel>
      <TimelinePanel
        about="server"
        value={data.environmentId}
        version={data.generatedAt}
      />
      <LinkedPanels
        cases={data.cases}
        detections={data.detections}
        files={data.fileChanges}
        detectionDays={7}
      />
      <div className="panel-grid">
        <Panel title="Open Exposure Findings">
          {data.findings.length === 0 ? (
            <p className="panel-note">None.</p>
          ) : (
            <ul className="plain-list">
              {data.findings.map((f) => (
                <li key={f.id}>
                  <Status
                    tone={
                      f.severity === "high"
                        ? "bad"
                        : f.severity === "medium"
                          ? "warn"
                          : "neutral"
                    }
                  >
                    {f.severity[0].toUpperCase() + f.severity.slice(1)}
                  </Status>{" "}
                  {f.title}
                </li>
              ))}
            </ul>
          )}
        </Panel>
        <Panel title="By Source">
          <Counts
            list={data.bySource}
            label="Events by source"
            name="Source"
            format={sourceLabel}
          />
        </Panel>
        <Panel title="Top Signatures">
          <Counts
            list={data.signatures}
            label="Top intrusion detection signatures"
            name="Signature"
          />
        </Panel>
      </div>
      <Panel title="Top Attackers">
        <AttackersTable list={data.attackers} onOpen={() => undefined} />
      </Panel>
      <Panel title="Recent Rule Changes">
        {data.changes.length === 0 ? (
          <p className="panel-note">No changes.</p>
        ) : (
          <ul className="plain-list">
            {data.changes.map((c) => (
              <li key={c.id}>
                {c.kind === "ids" ? "Intrusion detection" : "Firewall"}{" "}
                {c.ruleSet || "rules"}: {c.state.replace("_", " ")} by{" "}
                {c.by || "WeManageIt"}, {formatDateTime(c.createdAt)}
              </li>
            ))}
          </ul>
        )}
      </Panel>
    </>
  );
}

function PersonPage({ data }: { data: PersonInvestigation }) {
  const failed = data.actions.filter((a) => a.outcome !== "success").length;
  if (data.actions.length === 0)
    return (
      <Panel title={data.user} meta="Firewall actions over 30 days">
        <Empty title="No Firewall Actions">
          Nobody by this name or ID changed the firewall, CrowdSec or Fail2ban
          in the last 30 days.
        </Empty>
      </Panel>
    );
  return (
    <>
      <Panel title={data.user} meta="Firewall actions over 30 days">
        <MetricStrip
          label="Firewall actions over 30 days"
          items={[
            { label: "Actions", value: data.actions.length.toLocaleString() },
            { label: "Kinds", value: data.byAction.length },
            { label: "Not Successful", value: failed },
            {
              label: "Last",
              value: formatDateTime(
                data.actions.reduce(
                  (last, a) => (a.at > last ? a.at : last),
                  data.actions[0].at,
                ),
              ),
            },
          ]}
        />
      </Panel>
      <Panel title="By Kind">
        <Counts
          list={data.byAction}
          label="Actions by kind"
          name="Action"
          format={auditActionLabel}
        />
      </Panel>
      <Panel title="Actions">
        <FirstRows items={data.actions} noun="Actions">
          {(shown) => (
            <div className="table-scroll">
              <table aria-label="Firewall actions">
                <thead>
                  <tr>
                    <th>When</th>
                    <th>Action</th>
                    <th>On</th>
                    <th>Outcome</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((a, i) => (
                    <tr key={i}>
                      <td className="nowrap">{formatDateTime(a.at)}</td>
                      <td>
                        {auditActionLabel(a.action)}
                        <div className="muted">
                          <code>{a.action}</code>
                        </div>
                      </td>
                      <td>{a.resource || "-"}</td>
                      <td>
                        <Status tone={a.outcome === "success" ? "good" : "bad"}>
                          {a.outcome === "success"
                            ? "Done"
                            : a.outcome[0]?.toUpperCase() + a.outcome.slice(1)}
                        </Status>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </FirstRows>
      </Panel>
    </>
  );
}

type Target =
  | { kind: "address"; value: string }
  | { kind: "server"; value: string }
  | { kind: "person"; value: string };

/** InvestigateTab looks up an address, a Server or (administrators) a
 * person; with nothing chosen it shows the top attackers. */
export function InvestigateTab({
  admin,
  initial,
  onLogs,
}: {
  admin: boolean;
  initial: string;
  onLogs: (address: string) => void;
}) {
  const [kind, setKind] = useState<Target["kind"]>("address"),
    [input, setInput] = useState(initial),
    [target, setTarget] = useState<Target | null>(
      initial ? { kind: "address", value: initial } : null,
    ),
    [address, setAddress] = useState<AddressInvestigation | null>(null),
    [host, setHost] = useState<HostInvestigation | null>(null),
    [person, setPerson] = useState<PersonInvestigation | null>(null),
    [attackers, setAttackers] = useState<Attacker[] | null>(null),
    [servers, setServers] = useState<Overview["servers"]>([]),
    [hours, setHours] = useState(24),
    // reads counts the reads of an address, so its timeline follows.
    [reads, setReads] = useState(0),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    setError("");
    try {
      if (!target) {
        setAttackers(
          await api<Attacker[]>(`/firewall/attackers?hours=${hours}`),
        );
      } else if (target.kind === "address") {
        setAddress(
          await api<AddressInvestigation>(
            "/firewall/investigate/address?address=" +
              encodeURIComponent(target.value),
          ),
        );
        setReads((n) => n + 1);
      } else if (target.kind === "server") {
        setHost(
          await api<HostInvestigation>(
            `/environments/${target.value}/firewall/investigation`,
          ),
        );
      } else {
        setPerson(
          await api<PersonInvestigation>(
            "/firewall/investigate/people?user=" +
              encodeURIComponent(target.value),
          ),
        );
      }
    } catch (e) {
      setError(message(e));
    }
  }, [target, hours]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/investigate"], load);
  useEffect(() => {
    void api<Overview>("/firewall")
      .then((o) => setServers(o.servers))
      .catch(() => undefined);
  }, []);
  const open = (t: Target | null) => {
    setAddress(null);
    setHost(null);
    setPerson(null);
    setTarget(t);
  };
  const submit = () => {
    const v = input.trim();
    if (kind === "address" && !looksLikeAddress(v)) {
      setError("Give an IPv4 or IPv6 address or a range");
      return;
    }
    if (!v) return;
    open({ kind, value: v } as Target);
  };
  return (
    <>
      <form
        className="toolbar"
        role="search"
        aria-label="Investigate"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <label>
          <span className="sr-only">Investigate</span>
          <select
            value={kind}
            onChange={(e) => {
              setKind(e.target.value as Target["kind"]);
              setInput("");
            }}
          >
            <option value="address">Address or Range</option>
            <option value="server">Server</option>
            {admin && <option value="person">Person</option>}
          </select>
        </label>
        {kind === "server" ? (
          <label>
            <span className="sr-only">Server</span>
            <select value={input} onChange={(e) => setInput(e.target.value)}>
              <option value="">Choose a Server</option>
              {servers.map((s) => (
                <option key={s.environmentId} value={s.environmentId}>
                  {s.name}
                </option>
              ))}
            </select>
          </label>
        ) : (
          <label>
            <span className="sr-only">
              {kind === "person" ? "Person's name" : "Address or range"}
            </span>
            <input
              value={input}
              placeholder={
                kind === "person" ? "Name or ID" : "203.0.113.7 or a range"
              }
              onChange={(e) => setInput(e.target.value)}
            />
          </label>
        )}
        <button type="submit" className="primary" disabled={!input.trim()}>
          <Search size={16} aria-hidden="true" /> Investigate
        </button>
        {target && (
          <button type="button" onClick={() => open(null)}>
            Top Attackers
          </button>
        )}
      </form>
      <p className="help-text">
        Everything WeManageIt kept about an address, a Server or a person, from
        the Servers you may read. Nothing here changes a Server.
      </p>
      <ErrorBox error={error} />
      {!target &&
        (!attackers ? (
          !error && (
            <LoadingPlaceholder label="Loading top attackers…" kind="card" />
          )
        ) : (
          <Panel
            title="Top Attackers"
            action={
              <label>
                <span className="sr-only">Period</span>
                <select
                  value={hours}
                  onChange={(e) => setHours(Number(e.target.value))}
                >
                  <option value={1}>Last Hour</option>
                  <option value={24}>Last 24 Hours</option>
                  <option value={168}>Last 7 Days</option>
                </select>
              </label>
            }
          >
            {attackers.length === 0 ? (
              <Empty title="No Attackers">
                No blocked or refused addresses in this period.
              </Empty>
            ) : (
              <AttackersTable
                list={attackers}
                onOpen={(a) => {
                  setKind("address");
                  setInput(a);
                  open({ kind: "address", value: a });
                }}
              />
            )}
          </Panel>
        ))}
      {target?.kind === "address" &&
        (address ? (
          <AddressPage
            data={address}
            version={String(reads)}
            admin={admin}
            onReload={() => void load()}
            onLogs={onLogs}
          />
        ) : (
          !error && (
            <LoadingPlaceholder label="Investigating…" kind="overview" />
          )
        ))}
      {target?.kind === "server" &&
        (host ? (
          <HostPage data={host} />
        ) : (
          !error && (
            <LoadingPlaceholder label="Investigating…" kind="overview" />
          )
        ))}
      {target?.kind === "person" &&
        (person ? (
          <PersonPage data={person} />
        ) : (
          !error && <LoadingPlaceholder label="Investigating…" kind="card" />
        ))}
    </>
  );
}

function HuntDialog({
  hunt,
  query,
  canShare,
  onClose,
  onDone,
}: {
  hunt: Hunt | null;
  query: HuntQuery;
  canShare: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [name, setName] = useState(hunt?.name ?? ""),
    [description, setDescription] = useState(hunt?.description ?? ""),
    [shared, setShared] = useState(hunt?.shared ?? false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    setError("");
    const body = {
      name,
      description,
      shared,
      query,
      version: hunt?.version ?? 0,
    };
    try {
      if (hunt) await api(`/firewall/hunts/${hunt.id}`, "PUT", body);
      else await api("/firewall/hunts", "POST", body);
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={hunt ? "Change Saved Hunt" : "Save Hunt"}
      onClose={onClose}
      medium
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <Field label="Name" required>
          <input
            value={name}
            maxLength={120}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Description">
          <textarea
            rows={3}
            maxLength={500}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <p>{huntSummary(query, sourceLabel)}</p>
        {canShare && (
          <label className="check">
            <input
              type="checkbox"
              checked={shared}
              onChange={(e) => setShared(e.target.checked)}
            />{" "}
            Share with Everyone Who Sees the Firewall
          </label>
        )}
        <p className="help-text">
          Everyone who runs a shared hunt sees only the Servers they may read.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !name.trim()}
          >
            {hunt ? "Save Changes" : "Save Hunt"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** LogsTab hunts through the security events, with facets, export and
 * saved hunts. */
export function LogsTab({
  admin,
  initialAddress,
}: {
  admin: boolean;
  initialAddress: string;
}) {
  const [query, setQuery] = useState<HuntQuery>(() => ({
      ...emptyHunt(),
      address: initialAddress,
    })),
    [result, setResult] = useState<HuntResult | null>(null),
    [hunts, setHunts] = useState<Hunt[]>([]),
    [servers, setServers] = useState<Overview["servers"]>([]),
    [canShare, setCanShare] = useState(admin),
    [saving, setSaving] = useState<{ hunt: Hunt | null } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const run = useCallback(async (q: HuntQuery, before = 0) => {
    setBusy(true);
    setError("");
    try {
      const r = await api<HuntResult>(
        "/firewall/hunt?" +
          huntParams(q, before ? { before: String(before), limit: "200" } : {}),
      );
      setResult((old) =>
        before && old ? { ...r, events: [...old.events, ...r.events] } : r,
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }, []);
  const loadHunts = useCallback(async () => {
    try {
      setHunts(await api<Hunt[]>("/firewall/hunts"));
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void run(query);
    void loadHunts();
    void api<Overview>("/firewall")
      .then((o) => setServers(o.servers))
      .catch(() => undefined);
    void api<ReportsView>("/firewall/reports")
      .then((v) => setCanShare(v.canSchedule))
      .catch(() => undefined);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useLive(["api:/firewall/hunts"], loadHunts);
  const set = (p: Partial<HuntQuery>) => setQuery((q) => ({ ...q, ...p }));
  async function archive(h: Hunt) {
    if (
      !(await confirmAction({
        title: `Archive Saved Hunt “${h.name}”?`,
        body: "It leaves the list and is kept, not deleted.",
        confirmLabel: "Archive Hunt",
      }))
    )
      return;
    try {
      await api(`/firewall/hunts/${h.id}/archive`, "POST");
      void loadHunts();
    } catch (e) {
      setError(message(e));
    }
  }
  const sourceIds = Object.keys(sourceLabels);
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Hunt">
        <form
          className="form-grid"
          aria-label="Hunt filters"
          onSubmit={(e) => {
            e.preventDefault();
            void run(query);
          }}
        >
          <fieldset>
            <legend>Sources</legend>
            {sourceIds.map((s) => (
              <label className="check" key={s}>
                <input
                  type="checkbox"
                  checked={query.sources.includes(s)}
                  onChange={(e) =>
                    set({
                      sources: e.target.checked
                        ? [...query.sources, s]
                        : query.sources.filter((x) => x !== s),
                    })
                  }
                />{" "}
                {sourceLabel(s)}
              </label>
            ))}
          </fieldset>
          <Field label="Address or Range">
            <input
              value={query.address}
              onChange={(e) => set({ address: e.target.value })}
            />
          </Field>
          <Field label="Port">
            <input
              type="number"
              min={0}
              max={65535}
              value={query.port || ""}
              onChange={(e) => set({ port: Number(e.target.value) || 0 })}
            />
          </Field>
          <Field label="Server">
            <select
              value={query.server}
              onChange={(e) => set({ server: e.target.value })}
            >
              <option value="">Any Server</option>
              {servers.map((s) => (
                <option key={s.environmentId} value={s.environmentId}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Rule Contains">
            <input
              value={query.rule}
              maxLength={200}
              onChange={(e) => set({ rule: e.target.value })}
            />
          </Field>
          <Field label="Host, Path or User Agent Contains">
            <input
              value={query.text}
              maxLength={200}
              onChange={(e) => set({ text: e.target.value })}
            />
          </Field>
          <Field label="HTTP Status">
            <input
              type="number"
              min={0}
              max={599}
              value={query.status || ""}
              onChange={(e) => set({ status: Number(e.target.value) || 0 })}
            />
          </Field>
          <Field label="Period">
            <select
              value={query.hours}
              onChange={(e) => set({ hours: Number(e.target.value) })}
            >
              {huntHours.map(([h, label]) => (
                <option key={h} value={h}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <div className="form-actions">
            <button
              type="button"
              onClick={() => {
                const q = emptyHunt();
                setQuery(q);
                void run(q);
              }}
            >
              Clear
            </button>
            <button type="button" onClick={() => setSaving({ hunt: null })}>
              Save Hunt
            </button>
            <button type="submit" className="primary" disabled={busy}>
              <Search size={16} aria-hidden="true" /> Hunt
            </button>
          </div>
        </form>
      </Panel>
      {result && (
        <Panel
          title={`${result.total.toLocaleString()} Events`}
          action={
            <div className="toolbar">
              <button
                type="button"
                onClick={() =>
                  void download(
                    "/firewall/hunt?" + huntParams(query, { format: "csv" }),
                    "firewall-hunt.csv",
                  ).catch((e: unknown) => setError(message(e)))
                }
              >
                <Download size={16} aria-hidden="true" /> Export CSV
              </button>
              <button
                type="button"
                onClick={() =>
                  void download(
                    "/firewall/hunt?" + huntParams(query, { format: "json" }),
                    "firewall-hunt.json",
                  ).catch((e: unknown) => setError(message(e)))
                }
              >
                <Download size={16} aria-hidden="true" /> Export JSON
              </button>
            </div>
          }
        >
          {result.total > 0 && (
            <div className="panel-grid">
              <Counts
                list={result.facets.sources}
                label="Matching events by source"
                name="Source"
                format={sourceLabel}
              />
              <Counts
                list={result.facets.actions}
                label="Matching events by action"
                name="Action"
                format={eventAction}
              />
              <Counts
                list={result.facets.servers}
                label="Matching events by Server"
                name="Server"
              />
            </div>
          )}
          {result.events.length === 0 ? (
            <Empty title="No Events">Nothing matches these filters.</Empty>
          ) : (
            <EventTable
              list={result.events}
              label="Matching events"
              http={query.text !== "" || query.status > 0}
            />
          )}
          {result.more && (
            <div className="toolbar">
              <button
                type="button"
                disabled={busy}
                onClick={() =>
                  void run(query, result.events[result.events.length - 1].id)
                }
              >
                Load More
              </button>
            </div>
          )}
          <p className="help-text">
            Exports hold at most 10,000 events and are audited.
          </p>
        </Panel>
      )}
      <Panel title="Saved Hunts">
        {hunts.length === 0 ? (
          <p className="panel-note">No saved hunts.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Saved hunts">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Filters</th>
                  <th>Owner</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {hunts.map((h) => (
                  <tr key={h.id}>
                    <td>
                      {h.name}
                      {h.shared && <div className="muted">Shared</div>}
                    </td>
                    <td>{huntSummary(h.query, sourceLabel)}</td>
                    <td>{h.mine ? "You" : h.owner}</td>
                    <td>
                      <div className="toolbar">
                        <button
                          type="button"
                          onClick={() => {
                            setQuery(h.query);
                            void run(h.query);
                          }}
                        >
                          Run
                        </button>
                        {(h.mine || admin) && (
                          <>
                            <button
                              type="button"
                              onClick={() => {
                                setQuery(h.query);
                                setSaving({ hunt: h });
                              }}
                            >
                              Change
                            </button>
                            <button
                              type="button"
                              onClick={() => void archive(h)}
                            >
                              Archive
                            </button>
                          </>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {saving && (
        <HuntDialog
          hunt={saving.hunt}
          query={query}
          canShare={canShare}
          onClose={() => setSaving(null)}
          onDone={() => {
            setSaving(null);
            void loadHunts();
          }}
        />
      )}
    </>
  );
}

function ReportView({ report }: { report: Report }) {
  return (
    <>
      <p>
        {report.scope}, {formatDateTime(report.from)} to{" "}
        {formatDateTime(report.to)}
      </p>
      {report.notes.map((n) => (
        <p className="muted" key={n}>
          {n}
        </p>
      ))}
      <MetricStrip
        label={report.title}
        items={report.summary.map((s) => ({ label: s.label, value: s.value }))}
      />
      {report.tables.map((t) => (
        <section key={t.name} aria-label={t.name}>
          <h3>{t.name}</h3>
          {t.rows.length === 0 ? (
            <p className="panel-note">None.</p>
          ) : (
            <FirstRows items={t.rows} noun="Rows">
              {(shown) => (
                <div className="table-scroll">
                  <table aria-label={t.name}>
                    <thead>
                      <tr>
                        {t.columns.map((c) => (
                          <th key={c}>{titleCase(c)}</th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((r, i) => (
                        <tr key={i}>
                          {r.map((c, j) => (
                            <td key={j}>{c || "-"}</td>
                          ))}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </FirstRows>
          )}
          {t.more && (
            <p className="help-text">More rows were left out of this table.</p>
          )}
        </section>
      ))}
    </>
  );
}

function ScheduleDialog({
  schedule,
  hunts,
  onClose,
  onDone,
}: {
  schedule: Schedule | null;
  hunts: Hunt[];
  onClose: () => void;
  onDone: () => void;
}) {
  const [name, setName] = useState(schedule?.name ?? ""),
    [kind, setKind] = useState<ReportKind>(schedule?.kind ?? "attacks"),
    [huntId, setHuntId] = useState(schedule?.huntId ?? ""),
    [cadence, setCadence] = useState(schedule?.cadence ?? "weekly"),
    [enabled, setEnabled] = useState(schedule?.enabled ?? true),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save() {
    setBusy(true);
    setError("");
    const body = {
      name,
      kind,
      huntId: kind === "hunt" ? huntId : "",
      cadence,
      enabled,
      version: schedule?.version ?? 0,
    };
    try {
      if (schedule)
        await api(`/firewall/reports/schedules/${schedule.id}`, "PUT", body);
      else await api("/firewall/reports/schedules", "POST", body);
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={schedule ? "Change Report Schedule" : "Schedule a Report"}
      onClose={onClose}
      medium
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <Field label="Name" required>
          <input
            value={name}
            maxLength={120}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Report">
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as ReportKind)}
          >
            {reportKinds.map((k) => (
              <option key={k.id} value={k.id}>
                {k.label}
              </option>
            ))}
          </select>
        </Field>
        {kind === "hunt" && (
          <Field label="Saved Hunt" required>
            <select value={huntId} onChange={(e) => setHuntId(e.target.value)}>
              <option value="">Choose a saved hunt</option>
              {hunts.map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field
          label="How Often"
          hint="Daily, Mondays or the first of the month, at 06:00 UTC."
        >
          <select
            value={cadence}
            onChange={(e) => setCadence(e.target.value as Schedule["cadence"])}
          >
            <option value="daily">Daily</option>
            <option value="weekly">Weekly</option>
            <option value="monthly">Monthly</option>
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />{" "}
          On
        </label>
        <p className="notice" role="note">
          Each run is built with your access at the time it runs and kept 90
          days. Its notification carries counts only, never addresses.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !name.trim() || (kind === "hunt" && !huntId)}
          >
            {schedule ? "Save Changes" : "Schedule Report"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** ReportsTab builds reports now, schedules them and lists kept runs. */
export function ReportsTab({ admin }: { admin: boolean }) {
  const [view, setView] = useState<ReportsView | null>(null),
    [hunts, setHunts] = useState<Hunt[]>([]),
    [kind, setKind] = useState<ReportKind>("attacks"),
    [days, setDays] = useState(7),
    [huntId, setHuntId] = useState(""),
    [report, setReport] = useState<Report | null>(null),
    [editing, setEditing] = useState<{ schedule: Schedule | null } | null>(
      null,
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    try {
      const [v, h] = await Promise.all([
        api<ReportsView>("/firewall/reports"),
        api<Hunt[]>("/firewall/hunts"),
      ]);
      setView(v);
      setHunts(h);
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/reports"], load);
  const params = (format = "") => {
    const p = new URLSearchParams({ days: String(days) });
    if (kind === "hunt") p.set("hunt", huntId);
    if (format) p.set("format", format);
    return `/firewall/reports/${kind}?${p}`;
  };
  async function build() {
    setBusy(true);
    setError("");
    try {
      setReport(await api<Report>(params()));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function runNow(s: Schedule) {
    try {
      await api(`/firewall/reports/schedules/${s.id}/run`, "POST");
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function archive(s: Schedule) {
    if (
      !(await confirmAction({
        title: `Archive Report Schedule “${s.name}”?`,
        body: "It stops running and is kept, not deleted.",
        confirmLabel: "Archive Schedule",
      }))
    )
      return;
    try {
      await api(`/firewall/reports/schedules/${s.id}/archive`, "POST");
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  const save = (format: string) =>
    void download(params(format), `firewall-${kind}.${format}`).catch(
      (e: unknown) => setError(message(e)),
    );
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading reports…" kind="card" />
    );
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Build a Report">
        <form
          className="toolbar"
          aria-label="Build a report"
          onSubmit={(e) => {
            e.preventDefault();
            void build();
          }}
        >
          <Field label="Report">
            <select
              value={kind}
              onChange={(e) => setKind(e.target.value as ReportKind)}
            >
              {reportKinds.map((k) => (
                <option key={k.id} value={k.id}>
                  {k.label}
                </option>
              ))}
            </select>
          </Field>
          {kind === "hunt" && (
            <Field label="Saved Hunt">
              <select
                value={huntId}
                onChange={(e) => setHuntId(e.target.value)}
              >
                <option value="">Choose a saved hunt</option>
                {hunts.map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Period">
            <select
              value={days}
              onChange={(e) => setDays(Number(e.target.value))}
            >
              {reportDays.map(([d, label]) => (
                <option key={d} value={d}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <div className="form-actions">
            <button
              type="submit"
              className="primary"
              disabled={busy || (kind === "hunt" && !huntId)}
            >
              Build Report
            </button>
            {["csv", "pdf", "html"].map((f) => (
              <button
                type="button"
                key={f}
                disabled={kind === "hunt" && !huntId}
                onClick={() => save(f)}
              >
                <Download size={16} aria-hidden="true" /> {f.toUpperCase()}
              </button>
            ))}
          </div>
        </form>
        <p className="help-text">
          Built with your access and audited. Periods longer than the event
          retention come from hourly counts, which hold no addresses.
        </p>
      </Panel>
      {report && (
        <Panel title={report.title}>
          <ReportView report={report} />
        </Panel>
      )}
      <Panel
        title="Scheduled Reports"
        action={
          view.canSchedule && (
            <button
              type="button"
              onClick={() => setEditing({ schedule: null })}
            >
              Schedule a Report
            </button>
          )
        }
      >
        {view.schedules.length === 0 ? (
          <p className="panel-note">
            {view.canSchedule
              ? "No schedules."
              : "No schedules. Scheduling needs the Firewall Investigations right."}
          </p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Report schedules">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Report</th>
                  <th>How Often</th>
                  <th>Next</th>
                  <th>State</th>
                  {admin && <th>Owner</th>}
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {view.schedules.map((s) => {
                  const st = scheduleStateText(s);
                  return (
                    <tr key={s.id}>
                      <td>{s.name}</td>
                      <td>{reportKindLabel(s.kind)}</td>
                      <td>{cadenceLabel(s.cadence)}</td>
                      <td className="nowrap">
                        {s.enabled ? formatDateTime(s.nextAt) : "-"}
                      </td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                        {s.lastMessage && (
                          <div className="muted">{s.lastMessage}</div>
                        )}
                      </td>
                      {admin && <td>{s.owner}</td>}
                      <td>
                        {view.canSchedule && (
                          <div className="toolbar">
                            <button
                              type="button"
                              onClick={() => void runNow(s)}
                            >
                              Run Now
                            </button>
                            <button
                              type="button"
                              onClick={() => setEditing({ schedule: s })}
                            >
                              Change
                            </button>
                            <button
                              type="button"
                              onClick={() => void archive(s)}
                            >
                              Archive
                            </button>
                          </div>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="Kept Reports">
        {view.runs.length === 0 ? (
          <p className="panel-note">No kept reports yet.</p>
        ) : (
          <FirstRows items={view.runs} noun="Reports">
            {(shown) => (
              <div className="table-scroll">
                <table aria-label="Kept reports">
                  <thead>
                    <tr>
                      <th>Report</th>
                      <th>Built</th>
                      <th>Size</th>
                      <th>
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((r) => (
                      <tr key={r.id}>
                        <td>
                          {r.title}
                          {r.redacted && (
                            <div className="muted">Addresses as networks</div>
                          )}
                        </td>
                        <td className="nowrap">
                          {formatDateTime(r.createdAt)}
                        </td>
                        <td>{bytesText(r.size)}</td>
                        <td>
                          <div className="toolbar">
                            <button
                              type="button"
                              onClick={() =>
                                void api<Report>(
                                  `/firewall/reports/runs/${r.id}`,
                                )
                                  .then(setReport)
                                  .catch((e: unknown) => setError(message(e)))
                              }
                            >
                              View
                            </button>
                            {["csv", "pdf"].map((f) => (
                              <button
                                type="button"
                                key={f}
                                onClick={() =>
                                  void download(
                                    `/firewall/reports/runs/${r.id}?format=${f}`,
                                    `firewall-${r.kind}.${f}`,
                                  ).catch((e: unknown) => setError(message(e)))
                                }
                              >
                                <Download size={16} aria-hidden="true" />{" "}
                                {f.toUpperCase()}
                              </button>
                            ))}
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </FirstRows>
        )}
      </Panel>
      {editing && (
        <ScheduleDialog
          schedule={editing.schedule}
          hunts={hunts}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </>
  );
}

type FirewallAlertRow = {
  id: number;
  type: string;
  level: "info" | "warning" | "critical";
  environment: string;
  title: string;
  message: string;
  startedAt: string;
};

/** AlertsTab lists open firewall, CrowdSec and Fail2ban alerts. */
export function AlertsTab() {
  const [list, setList] = useState<FirewallAlertRow[] | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const all = await api<FirewallAlertRow[]>(
        "/alerts?state=open&limit=1000",
      );
      setList(sortAlerts(all.filter((a) => firewallAlert(a.type))));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/alerts"], load);
  if (!list)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading alerts…" kind="card" />
    );
  return (
    <>
      <ErrorBox error={error} />
      {list.length === 0 ? (
        <Empty
          title="No Open Alerts"
          action={
            <a className="button" href="#Alerts">
              Go to Alerts
            </a>
          }
        >
          No firewall, CrowdSec or Fail2ban alert is open.
        </Empty>
      ) : (
        <Panel
          title="Open Alerts"
          meta={`${list.length.toLocaleString()} open`}
          action={
            <a className="button" href="#Alerts">
              Acknowledge in Alerts
            </a>
          }
        >
          <MetricStrip
            label="Open alerts by level"
            items={[
              {
                label: "Critical",
                value: list.filter((a) => a.level === "critical").length,
              },
              {
                label: "Warning",
                value: list.filter((a) => a.level === "warning").length,
              },
              {
                label: "Info",
                value: list.filter((a) => a.level === "info").length,
              },
              {
                label: "Servers",
                value: new Set(list.map((a) => a.environment).filter(Boolean))
                  .size,
              },
            ]}
          />
          <FirstRows items={list} noun="Alerts">
            {(shown) => (
              <div className="table-scroll">
                <table aria-label="Open firewall alerts">
                  <thead>
                    <tr>
                      <th>Level</th>
                      <th>Alert</th>
                      <th>Server</th>
                      <th>Since</th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((a) => (
                      <tr key={a.id}>
                        <td>
                          <Status
                            tone={
                              a.level === "critical"
                                ? "bad"
                                : a.level === "warning"
                                  ? "warn"
                                  : "neutral"
                            }
                          >
                            {a.level[0].toUpperCase() + a.level.slice(1)}
                          </Status>
                        </td>
                        <td>
                          {a.title}
                          {a.message && (
                            <div className="muted">{a.message}</div>
                          )}
                        </td>
                        <td>{a.environment || "Core"}</td>
                        <td className="nowrap">
                          <Ago at={a.startedAt} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </FirstRows>
        </Panel>
      )}
    </>
  );
}
