import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { BellPlus, Pencil, Send, Trash2, X } from "lucide-react";
import {
  api,
  message,
  type Environment,
  type Stack,
  type User,
} from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Status } from "../../components/workspace";
import { failingChannels } from "../notify/Notifications";
import { Deliveries } from "./Deliveries";
import { InstanceHealth } from "./HealthBanner";
import { useContributions } from "../marketplace/Contributions";
import { KindFields, KindSelect, type Kind } from "./KindFields";
import { poll } from "../../lib/poll";
import { currentEdition, serves } from "../../lib/edition";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { AIHelpButton, AIHelperButton } from "../ai/assistant/AIHelp";

type Delivery = {
  alerter: string;
  event: string;
  state: "pending" | "sent" | "failed";
  attempts: number;
  error: string;
  sentAt: string | null;
};
type Alert = {
  id: number;
  type: string;
  level: "info" | "warning" | "critical";
  environmentId: string;
  environment: string;
  resourceKind: string;
  resourceName: string;
  title: string;
  message: string;
  details?: Record<string, string>;
  startedAt: string;
  resolvedAt: string | null;
  deliveries: Delivery[];
};
type Ref = {
  kind: "environment" | "stack" | "container" | "monitor" | "monitor-tag";
  id: string;
  name: string;
};
type Destination = {
  url: string;
  token: string;
  chatId: string;
  secret: string;
  headers: Record<string, string> | null;
  targets: string;
  tag?: string;
  host: string;
  port: number;
  security: string;
  username: string;
  password: string;
  from: string;
  to: string[] | null;
  fields?: Record<string, string> | null;
};
type Named = { id: string; name: string };
type Alerter = {
  id: string;
  name: string;
  kind: string;
  enabled: boolean;
  destination: Destination;
  configured: string[];
  types: string[];
  minLevel: string;
  allow: Ref[];
  block: Ref[];
  sendResolved: boolean;
  uptimeDefault: boolean;
  aiDigests: boolean;
  version: number;
  lastSent: string | null;
  lastError: string;
};

export const alertTypes: [string, string][] = [
  ["server_usage", "Server resource usage"],
  ["server_unreachable", "Server offline or unreachable"],
  ["container_state", "Container stopped or unhealthy"],
  ["stack_state", "Stack unhealthy or down"],
  ["image_update", "Image update found"],
  ["vulnerability_report", "Vulnerability report"],
  ["backup_run", "Backup run"],
  ["backup_maintenance", "Repository maintenance"],
  ["identity", "Account security"],
  ["tenant_quota", "Tenant quota reached"],
  ["swarm_health", "Swarm degraded or down"],
  ["proxmox_health", "Proxmox cluster, node or storage problem"],
  ["proxmox_guest_stopped", "Proxmox guest stopped unexpectedly"],
  ["proxmox_backup_missing", "Proxmox guest without a recent backup"],
  ["proxmox_node_updates", "Proxmox node updates pending"],
  ["proxmox_disk_health", "Proxmox disk or ZFS pool failing"],
  ["proxmox_certificate", "Proxmox certificate near expiry"],
  ["proxmox_template_age", "Proxmox template out of date"],
  ["proxmox_capacity", "Proxmox capacity"],
  ["proxmox_snapshots", "Proxmox old snapshots"],
  ["proxmox_drift", "Proxmox guest drifted from its profile"],
  ["network_path", "Network path differs from its intent"],
  ["network_path_private_exposed", "Private service reachable without sign-in"],
  ["network_path_public_not_proxied", "Public service not behind the proxy"],
  ["network_path_public_no_route", "Open port with no proxy route"],
  ["network_path_docker_bypass", "Docker port bypasses the firewall"],
  ["network_path_class_mismatch", "Network path differs from its intent"],
  ["network_path_no_outbound", "Guest with no outbound path"],
  ["network_path_proxy_target_public", "Proxy target on a public address"],
  ["network_path_mesh_no_rules", "Mesh object with no access rules"],
  ["network_path_mesh_route_unused", "Unused mesh route"],
  [
    "network_path_egress_mismatch",
    "Guest outbound path differs from its profile",
  ],
  ["network_path_mesh_range_refused", "Mesh range refused"],
  ["uptime_monitor", "Uptime monitor down"],
  ["uptime_certificate", "Certificate or domain expiring"],
  ["instance_health", "Core or worker failure"],
  ["compliance", "Critical compliance findings"],
  ["incident_unrouted", "Incident nobody could be paged for"],
  ["observability_rule", "Observe alert rule"],
  ["observability_datasource", "Observe data source failing"],
  ["observability_report", "Scheduled dashboard report"],
  ["secret_backend", "OpenBao sealed or unreachable"],
  ["fail2ban", "Fail2ban ban spike or stopped"],
  ["crowdsec_decision_spike", "CrowdSec decision spike"],
  ["crowdsec_protected_banned", "CrowdSec banned a protected address"],
  ["crowdsec_lapi_unreachable", "CrowdSec Local API unreachable"],
  ["crowdsec_bouncer_stale", "CrowdSec bouncer not pulling"],
  ["crowdsec_machine_stale", "CrowdSec machine heartbeat stopped"],
  ["crowdsec_hub_updates", "CrowdSec hub updates available"],
  ["crowdsec_backup_failed", "CrowdSec backup failed"],
  ["crowdsec_held_updates", "CrowdSec held items have updates"],
  ["crowdsec_down", "CrowdSec stopped answering"],
  ["firewall_exposure", "Firewall exposure finding"],
  ["firewall_drift", "Firewall rules drifted"],
  ["firewall_threat_match", "Firewall threat intel match"],
  ["firewall_ids", "Firewall intrusion detection alert"],
  ["firewall_response", "Firewall active response problem"],
  ["database", "Database alert rule"],
  ["recovery_rpo_breach", "Recovery RPO missed"],
  ["recovery_untested", "Recovery not restore-tested"],
  ["remote_break_glass", "Remote Access break-glass"],
  ["recovery_drill_failed", "Recovery drill did not succeed"],
  ["iac_drift_detected", "Infrastructure drift detected"],
  ["change_freeze", "Change freeze started or overridden"],
  ["cost_budget", "Cost budget or cost source"],
  ["ai_usage", "AI usage limit"],
  ["run_blocked", "Unreviewed run blocked"],
  ["notify_source", "Notification source rejecting requests"],
  ["security_detection", "Detection rule hit"],
  ["security_case_overdue", "Security Case overdue"],
  ["security_secret_leak", "Secret seen in logs"],
  ["security_report", "Security report"],
];

// useAlertTypes adds the alert types installed plugins raise, such as
// Pangolin's sites and targets, to Core's own.
export function useAlertTypes(): [string, string][] {
  const plugins = useContributions("alert").list ?? [];
  return [
    ...alertTypes,
    ...plugins.map(
      (c) => [c.id!, `${c.label} (${c.name})`] as [string, string],
    ),
  ];
}
const kinds: [string, string][] = [
  ["slack", "Slack or Mattermost"],
  ["discord", "Discord"],
  ["telegram", "Telegram"],
  ["ntfy", "ntfy"],
  ["gotify", "Gotify"],
  ["apprise", "Apprise"],
  ["email", "Email (SMTP)"],
  ["webhook", "Custom webhook"],
];
const tones = { info: "neutral", warning: "warn", critical: "bad" };
const emptyDestination: Destination = {
  url: "",
  token: "",
  chatId: "",
  secret: "",
  headers: null,
  targets: "",
  host: "",
  port: 587,
  security: "starttls",
  username: "",
  password: "",
  from: "",
  to: [],
};

function since(from: string, to: string | null) {
  const ms = new Date(to ?? Date.now()).getTime() - new Date(from).getTime();
  const m = Math.round(ms / 60000);
  if (m < 1) return "under a minute";
  if (m < 60) return m + " min";
  if (m < 1440) return Math.round(m / 60) + " h";
  return Math.round(m / 1440) + " d";
}

// Alerts lists open and recent alerts. The Alerters that deliver them are
// the Notifications workspace's Channels, and their deliveries its
// Deliveries page; links to the old Alerts tabs land there.
export default function Alerts({
  user,
  environments,
}: {
  user: User;
  environments: Environment[];
}) {
  return <AlertsView user={user} environments={environments} tab="alerts" />;
}

// Channels lists the Alerters (shared destinations) for administrators,
// with their direct rules, and adds, edits, tests and deletes them.
export function Channels({
  user,
  environments,
}: {
  user: User;
  environments: Environment[];
}) {
  return <AlertsView user={user} environments={environments} tab="channels" />;
}

// ChannelDeliveries is the Notifications workspace's Deliveries page.
export function ChannelDeliveries() {
  return (
    <>
      <SectionTitle
        helpDoc="alerts"
        eyebrow="NOTIFICATIONS"
        title="Deliveries"
        description="Every message sent through a Channel, waiting, retrying or given up on, with its attempts."
      />
      <Deliveries />
    </>
  );
}

function AlertsView({
  user,
  environments,
  tab,
}: {
  user: User;
  environments: Environment[];
  tab: "alerts" | "channels";
}) {
  const admin = user.role === "admin",
    operator = user.role !== "viewer",
    types = useAlertTypes();
  const [state, setState] = useState<"open" | "all">("open"),
    [alerts, setAlerts] = useState<Alert[]>([]),
    [alerters, setAlerters] = useState<Alerter[]>([]),
    [stacks, setStacks] = useState<Stack[]>([]),
    [kindList, setKindList] = useState<Kind[]>([]),
    [editing, setEditing] = useState<Alerter | null>(null),
    [remove, setRemove] = useState<Alerter | null>(null),
    [failing, setFailing] = useState<Map<string, string>>(new Map()),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [loaded, setLoaded] = useState(false);
  async function load() {
    try {
      if (tab === "alerts")
        setAlerts(await api<Alert[]>("/alerts?state=" + state));
      else if (admin) {
        setAlerters(await api<Alerter[]>("/alerters"));
        const unsent = await api<{
          deliveries: { alerter: string; alerterId: string; state: string }[];
        }>("/alert-deliveries?state=unsent");
        setFailing(failingChannels(unsent.deliveries));
      }
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoaded(true);
    }
  }
  useEffect(() => {
    void load();
    return poll(load, 15000);
  }, [state, tab]);
  useEffect(() => {
    if (admin && tab === "channels") {
      // Stacks only where the edition serves them (docs/EDITIONS.md).
      if (serves(currentEdition(), "stacks"))
        api<Stack[]>("/stacks")
          .then(setStacks)
          .catch(() => setStacks([]));
      api<Kind[]>("/alerters/kinds")
        .then(setKindList)
        .catch(() => setKindList([]));
    }
  }, [admin, tab]);
  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true);
    setNotice("");
    try {
      await fn();
      setNotice(done);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function addChannel() {
    setEditing({
      id: "",
      name: "",
      kind: "slack",
      enabled: true,
      destination: { ...emptyDestination },
      configured: [],
      types: [],
      minLevel: "warning",
      allow: [],
      block: [],
      sendResolved: true,
      uptimeDefault: false,
      aiDigests: false,
      version: 0,
      lastSent: null,
      lastError: "",
    });
  }
  const open = alerts.filter((a) => !a.resolvedAt);
  return (
    <>
      <SectionTitle
        helpDoc="alerts"
        eyebrow={tab === "alerts" ? "STAY INFORMED" : "NOTIFICATIONS"}
        title={tab === "alerts" ? "Alerts" : "Channels"}
        description={
          tab === "alerts"
            ? "Problems with Servers, containers and Stacks, as they open and resolve."
            : "Shared destinations, such as chat, push, email and webhooks. Direct rules choose which alerts each one receives."
        }
        action={
          admin &&
          tab === "channels" && (
            <button className="primary" onClick={addChannel}>
              <BellPlus size={17} />
              Add Channel
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {tab === "alerts" ? (
        <>
          {admin && <InstanceHealth />}
          {admin && (
            <HelpTip doc="alerts" className="muted small">
              Where alerts are sent is set up under Notifications:{" "}
              <a href="#Channels">Channels</a> and{" "}
              <a href="#Deliveries">Deliveries</a>.
            </HelpTip>
          )}
          <div className="toolbar">
            <select
              aria-label="Alerts to show"
              value={state}
              onChange={(e) => setState(e.target.value as "open" | "all")}
            >
              <option value="open">Open alerts</option>
              <option value="all">Open and recent</option>
            </select>
            <span className="muted">
              {open.length} open
              {open.some((a) => a.level === "critical") &&
                ` · ${open.filter((a) => a.level === "critical").length} critical`}
            </span>
          </div>
          {!loaded ? (
            <LoadingPlaceholder label="Loading alerts…" />
          ) : alerts.length === 0 ? (
            <Empty title={state === "open" ? "All Clear" : "No Alerts Yet"}>
              <HelpTip as="span" doc="alerts">
                Alerts open when a Server goes offline, a container stops or a
                Stack becomes unhealthy.
              </HelpTip>
            </Empty>
          ) : (
            <TableWrap>
              <div className="ai-helpers">
                <AIHelperButton helper="alert_dedupe" node="overview/alerts" />
              </div>
              <table aria-label="Alerts">
                <thead>
                  <tr>
                    <th>ALERT</th>
                    <th>LEVEL</th>
                    <th>WHEN</th>
                    <th>NOTIFIED</th>
                    <th></th>
                  </tr>
                </thead>
                <tbody>
                  {alerts.map((a) => (
                    <tr key={a.id}>
                      <td>
                        <strong>{a.title}</strong>
                        {a.message && <small>{a.message}</small>}
                        {!a.resolvedAt && a.level !== "info" && (
                          <AIHelpButton
                            kind="error"
                            node="overview/alerts"
                            title={a.title}
                            item={{
                              kind: "alert",
                              id: String(a.id),
                              name: a.title,
                            }}
                            error={[a.title, a.message]
                              .filter(Boolean)
                              .join("\n")}
                            details={a.details}
                          />
                        )}
                        {a.details && Object.keys(a.details).length > 0 && (
                          <small aria-label={"Details of " + a.title}>
                            {Object.entries(a.details)
                              .sort(([x], [y]) => x.localeCompare(y))
                              .map(([k, v]) => `${k}: ${v}`)
                              .join(" · ")}
                          </small>
                        )}
                      </td>
                      <td>
                        <Badge tone={a.resolvedAt ? "good" : tones[a.level]}>
                          {a.resolvedAt
                            ? a.type === "image_update"
                              ? "notice"
                              : "resolved"
                            : a.level}
                        </Badge>
                      </td>
                      <td>
                        {formatDateTime(a.startedAt)}
                        <small>
                          {a.resolvedAt
                            ? a.type === "image_update"
                              ? "One-time event"
                              : "Lasted " + since(a.startedAt, a.resolvedAt)
                            : "Open for " + since(a.startedAt, null)}
                        </small>
                      </td>
                      <td>
                        {a.deliveries.length === 0 ? (
                          <small className="muted">
                            No Channel selected it
                          </small>
                        ) : (
                          a.deliveries.map((d, i) => (
                            <span
                              key={i}
                              className={
                                "update-chip" +
                                (d.state === "sent" ? "" : " outdated")
                              }
                              title={
                                d.error
                                  ? `${d.error} (${d.attempts} attempts)`
                                  : `${d.event} · ${d.state}`
                              }
                            >
                              {d.alerter}
                              {d.event === "resolve" ? " ✓" : ""}
                              {d.state !== "sent" ? " · " + d.state : ""}
                            </span>
                          ))
                        )}
                      </td>
                      <td>
                        {operator && !a.resolvedAt && (
                          <button
                            disabled={busy}
                            onClick={() =>
                              void act(
                                () => api(`/alerts/${a.id}/resolve`, "POST"),
                                "Alert resolved. It opens again if the problem is still there at the next check.",
                              )
                            }
                          >
                            Resolve
                          </button>
                        )}
                        {/^(security_detection|fail2ban|crowdsec_)/.test(
                          a.type,
                        ) && (
                          <a
                            className="button"
                            href={`#Cases?from=alert&id=${a.id}`}
                          >
                            Open Case
                          </a>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </>
      ) : !admin ? (
        <Empty title="Administrators Only">
          Only administrators set up where notifications are sent.
        </Empty>
      ) : !loaded ? (
        <LoadingPlaceholder label="Loading Channels…" />
      ) : alerters.length === 0 ? (
        <Empty
          title="No Channels Yet"
          action={
            <button type="button" onClick={addChannel}>
              Add Channel
            </button>
          }
        >
          <HelpTip as="span" doc="alerts">
            Add a Channel to send alerts to chat, email, webhooks and more.
          </HelpTip>
        </Empty>
      ) : (
        <TableWrap>
          <table aria-label="Channels">
            <thead>
              <tr>
                <th>CHANNEL</th>
                <th>STATE</th>
                <th>DIRECT RULES</th>
                <th>LAST DELIVERY</th>
                <th>ACTIONS</th>
              </tr>
            </thead>
            <tbody>
              {alerters.map((a) => (
                <tr key={a.id}>
                  <td>
                    <strong>{a.name}</strong>
                    <small>
                      {kindList.find((k) => k.name === a.kind)?.label ??
                        kinds.find(([k]) => k === a.kind)?.[1] ??
                        a.kind}
                    </small>
                  </td>
                  <td>
                    {!a.enabled ? (
                      <Status tone="neutral">Paused</Status>
                    ) : failing.has(a.id) ? (
                      <Status tone="bad">Failing</Status>
                    ) : (
                      <Status tone="good">Healthy</Status>
                    )}
                  </td>
                  <td>
                    <small>
                      {a.types.length === 0
                        ? "All alert types"
                        : a.types
                            .map((t) => types.find(([k]) => k === t)?.[1] ?? t)
                            .join(", ")}
                      {" · "}
                      {a.minLevel} and above
                      {a.allow.length > 0 &&
                        " · only " + a.allow.map((r) => r.name).join(", ")}
                      {a.block.length > 0 &&
                        " · except " + a.block.map((r) => r.name).join(", ")}
                    </small>
                  </td>
                  <td>
                    {a.lastSent ? (
                      formatDateTime(a.lastSent)
                    ) : (
                      <span className="muted">Never</span>
                    )}
                    {a.lastError && (
                      <small className="connection-error">{a.lastError}</small>
                    )}
                  </td>
                  <td>
                    <div className="button-row">
                      <button
                        className="icon-button"
                        title="Send a test"
                        aria-label={"Send a test through " + a.name}
                        disabled={busy}
                        onClick={() =>
                          void act(
                            () => api(`/alerters/${a.id}/test`, "POST"),
                            "Test notification sent through " + a.name + ".",
                          )
                        }
                      >
                        <Send size={16} />
                      </button>
                      <button
                        className="icon-button"
                        title="Edit"
                        aria-label={"Edit " + a.name}
                        onClick={() => setEditing(a)}
                      >
                        <Pencil size={16} />
                      </button>
                      <button
                        className="icon-button destructive"
                        title="Delete"
                        aria-label={"Delete " + a.name}
                        onClick={() => setRemove(a)}
                      >
                        <Trash2 size={16} />
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {editing && (
        <AlerterEditor
          alerter={editing}
          environments={environments}
          stacks={stacks}
          kinds={kindList}
          onClose={() => setEditing(null)}
          onSaved={(name) => {
            setEditing(null);
            setNotice(name + " saved. Send a test to check it.");
            void load();
          }}
        />
      )}
      {remove && (
        <Modal title="Delete Channel?" onClose={() => setRemove(null)}>
          <p>
            <strong>{remove.name}</strong> stops receiving alerts, and its
            delivery history is removed.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(null)}>Cancel</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  await api(`/alerters/${remove.id}`, "DELETE");
                  setRemove(null);
                }, "Channel deleted.")
              }
            >
              Delete Channel
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

const refKinds: Record<Ref["kind"], string> = {
  environment: "Environment",
  stack: "Stack",
  container: "Container",
  monitor: "Uptime monitor",
  "monitor-tag": "Monitor tag",
};

function RefPicker({
  label,
  refs,
  onChange,
  environments,
  stacks,
  monitors,
  tags,
}: {
  label: string;
  refs: Ref[];
  onChange: (refs: Ref[]) => void;
  environments: Environment[];
  stacks: Stack[];
  monitors: Named[];
  tags: Named[];
}) {
  const [kind, setKind] = useState<Ref["kind"]>("environment"),
    [choice, setChoice] = useState(""),
    [container, setContainer] = useState("");
  const docker = environments.filter((e) => e.kind !== "kubernetes");
  function add() {
    let ref: Ref | null = null;
    if (kind === "environment") {
      const e = docker.find((x) => x.id === choice);
      if (e) ref = { kind, id: e.id, name: e.name };
    } else if (kind === "stack") {
      const s = stacks.find((x) => x.id === choice);
      const env = environments.find((e) => e.id === s?.environmentId);
      if (s) ref = { kind, id: s.id, name: `${s.name} (${env?.name ?? "?"})` };
    } else if (kind === "monitor" || kind === "monitor-tag") {
      const x = (kind === "monitor" ? monitors : tags).find(
        (x) => x.id === choice,
      );
      if (x) ref = { kind, id: x.id, name: x.name };
    } else {
      const e = docker.find((x) => x.id === choice);
      if (e && container.trim())
        ref = {
          kind,
          id: e.id + "/" + container.trim(),
          name: `${container.trim()} (${e.name})`,
        };
    }
    if (ref && !refs.some((r) => r.kind === ref.kind && r.id === ref.id)) {
      onChange([...refs, ref]);
      setContainer("");
    }
  }
  return (
    <fieldset className="ref-picker">
      <legend>{label}</legend>
      <div className="chips">
        {refs.length === 0 && <span className="muted">None</span>}
        {refs.map((r) => (
          <span className="update-chip" key={r.kind + r.id}>
            {refKinds[r.kind] ?? r.kind}: {r.name}
            <button
              type="button"
              className="icon-button"
              aria-label={"Remove " + r.name}
              onClick={() => onChange(refs.filter((x) => x !== r))}
            >
              <X size={12} />
            </button>
          </span>
        ))}
      </div>
      <div className="button-row">
        <select
          aria-label={label + " kind"}
          value={kind}
          onChange={(e) => {
            setKind(e.target.value as Ref["kind"]);
            setChoice("");
          }}
        >
          {Object.entries(refKinds).map(([k, l]) => (
            <option key={k} value={k}>
              {l}
            </option>
          ))}
        </select>
        <select
          aria-label={label + " resource"}
          value={choice}
          onChange={(e) => setChoice(e.target.value)}
        >
          <option value="">Choose…</option>
          {(kind === "stack"
            ? stacks.map((s) => [s.id, s.name] as const)
            : kind === "monitor"
              ? monitors.map((x) => [x.id, x.name] as const)
              : kind === "monitor-tag"
                ? tags.map((x) => [x.id, x.name] as const)
                : docker.map((e) => [e.id, e.name] as const)
          ).map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </select>
        {kind === "container" && (
          <input
            aria-label={label + " container name"}
            placeholder="Container name"
            value={container}
            onChange={(e) => setContainer(e.target.value)}
          />
        )}
        <button type="button" onClick={add}>
          Add
        </button>
      </div>
    </fieldset>
  );
}

function AlerterEditor({
  alerter,
  environments,
  stacks,
  kinds: kindList,
  onClose,
  onSaved,
}: {
  alerter: Alerter;
  environments: Environment[];
  stacks: Stack[];
  kinds: Kind[];
  onClose: () => void;
  onSaved: (name: string) => void;
}) {
  const alertTypes = useAlertTypes();
  const [a, setA] = useState<Alerter>({
    ...alerter,
    destination: { ...emptyDestination, ...alerter.destination },
  });
  const [headers, setHeaders] = useState(""),
    [to, setTo] = useState((alerter.destination.to ?? []).join(", ")),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [monitors, setMonitors] = useState<Named[]>([]),
    [tags, setTags] = useState<Named[]>([]);
  useEffect(() => {
    api<Named[]>("/uptime/monitors")
      .then((l) => setMonitors(l.map((x) => ({ id: x.id, name: x.name }))))
      .catch(() => setMonitors([]));
    api<Named[]>("/uptime/tags")
      .then((l) => setTags(l.map((x) => ({ id: x.id, name: x.name }))))
      .catch(() => setTags([]));
  }, []);
  const d = a.destination;
  // Registered kinds come from the server; the eight built-in ones keep
  // their own forms below.
  const registered = kindList.find((k) => k.name === a.kind && !k.builtin);
  const selectable: Kind[] = kindList.length
    ? kindList
    : kinds.map(([name, label]) => ({
        name,
        label,
        group: "other",
        fields: [],
        builtin: true,
      }));
  const set = (patch: Partial<Destination>) =>
    setA({ ...a, destination: { ...d, ...patch } });
  // Saved secrets are not sent back; leaving the field empty keeps them.
  const kept = (field: string) =>
    alerter.id && alerter.kind === a.kind && alerter.configured.includes(field)
      ? "Saved; leave blank to keep"
      : undefined;
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const parsed: Record<string, string> = {};
    for (const line of headers.split("\n").filter((l) => l.trim())) {
      const i = line.indexOf(":");
      if (i < 1) {
        setError("Headers use Name: value, one per line.");
        setBusy(false);
        return;
      }
      parsed[line.slice(0, i).trim()] = line.slice(i + 1).trim();
    }
    const body = {
      ...a,
      destination: {
        ...d,
        headers: Object.keys(parsed).length ? parsed : null,
        fields: registered
          ? Object.fromEntries(
              Object.entries(d.fields ?? {}).filter(([, v]) => v !== ""),
            )
          : null,
        to: to
          .split(/[,\n]/)
          .map((s) => s.trim())
          .filter(Boolean),
      },
    };
    try {
      await api(
        a.id ? `/alerters/${a.id}` : "/alerters",
        a.id ? "PUT" : "POST",
        body,
      );
      onSaved(a.name);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const urlLabel: Record<string, [string, string]> = {
    slack: ["Incoming webhook URL", "https://hooks.slack.com/services/…"],
    discord: ["Webhook URL", "https://discord.com/api/webhooks/…"],
    ntfy: ["Topic URL", "https://ntfy.sh/my-alerts"],
    gotify: ["Server URL", "https://gotify.example.org"],
    apprise: ["Apprise API notify URL", "http://apprise:8000/notify/apprise"],
    webhook: ["URL", "https://example.org/hooks/wemanageit"],
    telegram: ["Bot API URL (optional)", "https://api.telegram.org"],
  };
  return (
    <Modal title={a.id ? "Edit Channel" : "Add Channel"} onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={a.name}
              onChange={(e) => setA({ ...a, name: e.target.value })}
              required
              maxLength={80}
            />
          </Field>
          <Field label="Destination">
            <div>
              <KindSelect
                kinds={selectable}
                value={a.kind}
                onChange={(kind) =>
                  setA({
                    ...a,
                    kind,
                    destination: {
                      ...d,
                      fields:
                        kind === alerter.kind ? alerter.destination.fields : {},
                    },
                  })
                }
              />
            </div>
          </Field>
        </div>
        {registered && (
          <KindFields
            kind={registered}
            values={d.fields ?? {}}
            configured={
              alerter.id && alerter.kind === a.kind ? alerter.configured : []
            }
            onChange={(fields) => set({ fields })}
          />
        )}
        {urlLabel[a.kind] && (
          <Field
            helpDoc="alerts"
            label={urlLabel[a.kind][0]}
            hint={
              a.kind === "webhook"
                ? "Receives the alert as JSON. With a signing secret, X-WMI-Signature carries sha256=<HMAC of the body>."
                : kept("url")
            }
          >
            <input
              type="url"
              value={d.url}
              placeholder={kept("url") ?? urlLabel[a.kind][1]}
              onChange={(e) => set({ url: e.target.value })}
            />
          </Field>
        )}
        {a.kind === "telegram" && (
          <div className="form-grid">
            <Field helpDoc="alerts" label="Bot token" hint={kept("token")}>
              <input
                type="password"
                autoComplete="off"
                value={d.token}
                onChange={(e) => set({ token: e.target.value })}
              />
            </Field>
            <Field
              label="Chat ID"
              hint="A number such as -1001234567890, or @channel"
            >
              <input
                value={d.chatId}
                onChange={(e) => set({ chatId: e.target.value })}
              />
            </Field>
          </div>
        )}
        {(a.kind === "ntfy" || a.kind === "gotify") && (
          <div className="form-grid">
            <Field
              helpDoc="alerts"
              label={a.kind === "gotify" ? "Application token" : "Access token"}
              hint={
                kept("token") ?? (a.kind === "ntfy" ? "Optional" : undefined)
              }
            >
              <input
                type="password"
                autoComplete="off"
                value={d.token}
                onChange={(e) => set({ token: e.target.value })}
              />
            </Field>
            {a.kind === "ntfy" && (
              <>
                <Field label="User name" hint="Optional, instead of a token">
                  <input
                    value={d.username}
                    onChange={(e) => set({ username: e.target.value })}
                  />
                </Field>
                <Field
                  helpDoc="alerts"
                  label="Password"
                  hint={kept("password")}
                >
                  <input
                    type="password"
                    autoComplete="off"
                    value={d.password}
                    onChange={(e) => set({ password: e.target.value })}
                  />
                </Field>
              </>
            )}
          </div>
        )}
        {a.kind === "apprise" && (
          <div className="form-grid">
            <Field
              label="Apprise URLs"
              keepHint
              hint={
                kept("targets") ??
                "Services such as matrix://… or signal://…, separated by spaces or commas."
              }
            >
              <input
                autoComplete="off"
                value={d.targets}
                onChange={(e) => set({ targets: e.target.value })}
              />
            </Field>
            <Field
              label="Tag"
              keepHint
              hint="Optional, with /notify/<key>: send to the saved URLs with this tag. Commas mean any, spaces all."
            >
              <input
                value={d.tag ?? ""}
                maxLength={200}
                onChange={(e) => set({ tag: e.target.value })}
              />
            </Field>
          </div>
        )}
        {a.kind === "webhook" && (
          <div className="form-grid">
            <Field
              helpDoc="alerts"
              label="Signing secret"
              hint={kept("secret") ?? "Optional"}
            >
              <input
                type="password"
                autoComplete="off"
                value={d.secret}
                onChange={(e) => set({ secret: e.target.value })}
              />
            </Field>
            <Field
              helpDoc="alerts"
              label="Headers"
              hint={kept("headers") ?? "Optional; Name: value, one per line"}
            >
              <textarea
                rows={2}
                value={headers}
                onChange={(e) => setHeaders(e.target.value)}
              />
            </Field>
          </div>
        )}
        {a.kind === "email" && (
          <>
            <div className="form-grid">
              <Field label="SMTP host">
                <input
                  value={d.host}
                  onChange={(e) => set({ host: e.target.value })}
                  placeholder="smtp.example.org"
                />
              </Field>
              <Field label="Port">
                <input
                  type="number"
                  min={1}
                  max={65535}
                  value={d.port}
                  onChange={(e) => set({ port: Number(e.target.value) })}
                />
              </Field>
              <Field label="Security">
                <select
                  value={d.security}
                  onChange={(e) => set({ security: e.target.value })}
                >
                  <option value="starttls">STARTTLS (usually 587)</option>
                  <option value="tls">TLS (usually 465)</option>
                  <option value="none">None (local relays only)</option>
                </select>
              </Field>
              <Field label="User name" hint="Optional">
                <input
                  value={d.username}
                  onChange={(e) => set({ username: e.target.value })}
                />
              </Field>
              <Field helpDoc="alerts" label="Password" hint={kept("password")}>
                <input
                  type="password"
                  autoComplete="off"
                  value={d.password}
                  onChange={(e) => set({ password: e.target.value })}
                />
              </Field>
              <Field label="From">
                <input
                  value={d.from}
                  onChange={(e) => set({ from: e.target.value })}
                  placeholder={`${currentEdition().product} <alerts@example.org>`}
                />
              </Field>
            </div>
            <Field label="To" hint="Addresses separated by commas">
              <input value={to} onChange={(e) => setTo(e.target.value)} />
            </Field>
          </>
        )}
        <fieldset>
          <legend>Direct Rules</legend>
          <div className="checks">
            {alertTypes.map(([t, label]) => (
              <label className="check" key={t}>
                <input
                  type="checkbox"
                  checked={a.types.length === 0 || a.types.includes(t)}
                  onChange={(e) => {
                    const all =
                      a.types.length === 0
                        ? alertTypes.map(([k]) => k)
                        : a.types;
                    const next = e.target.checked
                      ? [...all, t]
                      : all.filter((x) => x !== t);
                    setA({
                      ...a,
                      types: next.length === alertTypes.length ? [] : next,
                    });
                  }}
                />
                {label}
              </label>
            ))}
          </div>
          <div className="form-grid">
            <Field label="Minimum level">
              <select
                value={a.minLevel}
                onChange={(e) => setA({ ...a, minLevel: e.target.value })}
              >
                <option value="info">Info and above</option>
                <option value="warning">Warning and above</option>
                <option value="critical">Critical only</option>
              </select>
            </Field>
            <div>
              <label className="check">
                <input
                  type="checkbox"
                  checked={a.sendResolved}
                  onChange={(e) =>
                    setA({ ...a, sendResolved: e.target.checked })
                  }
                />
                Also send when an alert resolves
              </label>
              <label className="check">
                <input
                  type="checkbox"
                  checked={a.uptimeDefault}
                  onChange={(e) =>
                    setA({ ...a, uptimeDefault: e.target.checked })
                  }
                />
                Tick on new uptime monitors
              </label>
              <label className="check">
                <input
                  type="checkbox"
                  checked={a.aiDigests}
                  onChange={(e) => setA({ ...a, aiDigests: e.target.checked })}
                />
                Let everyone send their AI ops digests through it
              </label>
              <label className="check">
                <input
                  type="checkbox"
                  checked={a.enabled}
                  onChange={(e) => setA({ ...a, enabled: e.target.checked })}
                />
                Enabled
              </label>
            </div>
          </div>
          <RefPicker
            label="Only for these resources (allowlist)"
            refs={a.allow}
            onChange={(allow) => setA({ ...a, allow })}
            environments={environments}
            stacks={stacks}
            monitors={monitors}
            tags={tags}
          />
          <RefPicker
            label="Never for these resources (blocklist)"
            refs={a.block}
            onChange={(block) => setA({ ...a, block })}
            environments={environments}
            stacks={stacks}
            monitors={monitors}
            tags={tags}
          />
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Channel"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
