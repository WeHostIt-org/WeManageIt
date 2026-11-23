import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import {
  ArrowRight,
  BadgeCheck,
  DatabaseBackup,
  History,
  KeyRound,
  Layers3,
  RefreshCw,
  Server,
  ShieldAlert,
  Siren,
  Waypoints,
  Box,
} from "lucide-react";
import {
  api,
  message,
  type Environment,
  type Health,
  type Summary,
  type User,
} from "../../lib/api";
import { recentVisits, type Visit } from "../../lib/recent";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../components/workspace";
import { Empty } from "../../components/ui";

export type AttentionItem = {
  source: string;
  id: string;
  level: "critical" | "warning";
  title: string;
  detail: string;
  reason: string;
  page: string;
  environmentId?: string;
  resourceKind?: string;
  resourceId?: string;
  resourceName?: string;
  at: string;
};
type Attention = {
  items: AttentionItem[];
  unavailable: string[];
  generatedAt: string;
};

const sourceIcons: Record<string, typeof Server> = {
  approval: BadgeCheck,
  vulnerabilities: ShieldAlert,
  executions: History,
  certificates: KeyRound,
};
const alertIcons: Record<string, typeof Server> = {
  Monitoring: Server,
  Servers: Server,
  Containers: Box,
  "Compose stacks": Layers3,
  Backups: DatabaseBackup,
};
const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

// Overview puts what needs action first, then where you were, then the
// estate's health. Every number comes from a real source; sources that
// cannot be read say so instead of reading as zero.
// failureSummary turns an engine error into one readable line.
function failureSummary(error: string) {
  if (/connection refused|actively refused|connectex/i.test(error))
    return "Connection refused";
  if (/timeout|deadline exceeded/i.test(error)) return "Timed out";
  if (/no such host|lookup/i.test(error)) return "Host not found";
  if (/x509|certificate|tls/i.test(error)) return "TLS certificate problem";
  if (/forbidden|unauthori[sz]ed|401|403/i.test(error)) return "Access denied";
  return error.length > 80 ? error.slice(0, 77) + "…" : error;
}

export default function Overview({
  user,
  environments,
  health,
  failures,
  refreshing,
  refreshSeconds,
  onRefresh,
  onAttention,
  onEnvironment,
  onVisit,
  onConnect,
}: {
  user: User;
  environments: Environment[];
  health: Record<string, Health>;
  failures: Record<string, string>;
  refreshing: boolean;
  refreshSeconds: number;
  onRefresh: () => void;
  onAttention: (item: AttentionItem) => void;
  onEnvironment: (environment: Environment) => void;
  onVisit: (visit: Visit) => void;
  onConnect?: () => void;
}) {
  const [summary, setSummary] = useState<Summary | null>(null),
    [attention, setAttention] = useState<Attention | null>(null),
    [error, setError] = useState(""),
    [recent] = useState(() => recentVisits(user.id));
  const load = () =>
    Promise.allSettled([
      api<Summary>("/summary").then(setSummary),
      api<Attention>("/attention").then(setAttention),
    ]).then((results) => {
      const failed = results.find((r) => r.status === "rejected") as
        PromiseRejectedResult | undefined;
      setError(failed ? message(failed.reason) : "");
    });
  useEffect(() => {
    void load();
    const timer = setInterval(load, refreshSeconds * 1000);
    return () => clearInterval(timer);
  }, [refreshSeconds]);

  // Engines the browser could not reach are attention items too: the
  // queue never reads clear while one is down.
  const offline = environments.filter(
    (e) => e.kind !== "kubernetes" && failures[e.id],
  );
  const open = (attention?.items.length ?? 0) + offline.length;
  const connected = environments.filter((e) => health[e.id]).length,
    unreachable = environments.filter((e) => failures[e.id]).length,
    running = Object.values(health).reduce((n, h) => n + h.running, 0),
    total = Object.values(health).reduce((n, h) => n + h.containers, 0);
  const critical = attention?.items.filter(
      (i) => i.level === "critical",
    ).length,
    approvals = attention?.items.filter((i) => i.source === "approval").length;
  const metrics = [
    {
      label: "Environments",
      value: String(environments.length),
      detail:
        environments.length === 0
          ? "None connected yet"
          : [
              `${connected} connected`,
              unreachable ? `${unreachable} unreachable` : "",
              environments.length - connected - unreachable > 0
                ? `${environments.length - connected - unreachable} checking`
                : "",
            ]
              .filter(Boolean)
              .join(" · "),
    },
    {
      label: "Workloads",
      value: connected ? String(total) : "Unknown",
      detail: connected
        ? `${running} running · ${total - running} stopped` +
          (unreachable ? " · excludes unreachable engines" : "")
        : "No engine is reporting",
    },
    summary?.backups
      ? {
          label: "Backups",
          value: summary.backups.policies
            ? `${summary.backups.policies} ${summary.backups.policies === 1 ? "policy" : "policies"}`
            : "None",
          detail: !summary.backups.policies
            ? "Nothing is protected yet"
            : summary.backups.attention
              ? `${summary.backups.attention} need attention`
              : "No policy needs attention",
        }
      : {
          label: "Servers",
          value: summary ? String(summary.servers.total) : "…",
          detail: summary
            ? summary.servers.offline
              ? `${summary.servers.offline} offline`
              : summary.servers.total
                ? "All online"
                : "No agent-managed Servers"
            : "Loading",
        },
    {
      label: "Needs attention",
      value: attention ? String(open) : "…",
      detail: attention
        ? [
            critical ? `${critical} critical` : "",
            offline.length ? `${offline.length} unreachable` : "",
            approvals ? `${approvals} awaiting your answer` : "",
          ]
            .filter(Boolean)
            .join(" · ") || "Nothing open"
        : "Loading",
    },
  ];

  return (
    <div className="workspace-page">
      <ResourceHeader
        title="Operations Overview"
        meta={
          <>
            {environments.length
              ? plural(environments.length, "environment")
              : "No environments yet"}
            {attention && (
              <>
                {" · "}
                <Ago at={attention.generatedAt} prefix="updated " />
              </>
            )}
          </>
        }
        actions={
          <button
            type="button"
            disabled={refreshing}
            onClick={() => {
              onRefresh();
              void load();
            }}
          >
            <RefreshCw size={17} className={refreshing ? "spin" : ""} />
            Refresh
          </button>
        }
      />
      {error && (
        <p className="inline-error" role="alert">
          Part of the overview could not be loaded: {error}
        </p>
      )}
      <MetricStrip label="Estate summary" items={metrics} />
      <div className="workspace-columns">
        <Panel
          title="Needs Attention"
          meta={attention ? "Critical first, then newest" : undefined}
          flush
        >
          {!attention ? (
            <LoadingPlaceholder
              label="Loading what needs attention…"
              kind="stats"
              inset
            />
          ) : open === 0 ? (
            <div className="quiet-state">
              <Status tone="good">No issues requiring attention</Status>
              <p>
                Checked <Ago at={attention.generatedAt} />: no open warnings or
                critical alerts, approvals, actionable vulnerabilities
                {user.role === "admin"
                  ? ", failed executions or expiring certificates"
                  : ""}
                .
              </p>
            </div>
          ) : (
            <ul className="attention-list">
              {offline.map((e) => (
                <li key={"offline-" + e.id}>
                  <Server size={19} aria-hidden="true" />
                  <div>
                    <strong>{e.name} is unreachable</strong>
                    <span title={failures[e.id]}>
                      {failureSummary(failures[e.id])}
                    </span>
                    <small>
                      <Status tone="bad">Engine not responding</Status>
                    </small>
                  </div>
                  <button
                    type="button"
                    aria-label={`Review: ${e.name} is unreachable`}
                    onClick={() => onEnvironment(e)}
                  >
                    Review <ArrowRight size={15} aria-hidden="true" />
                  </button>
                </li>
              ))}
              {attention.items.slice(0, 12).map((i) => {
                const Icon =
                  sourceIcons[i.source] ?? alertIcons[i.page] ?? Siren;
                return (
                  <li key={i.id}>
                    <Icon size={19} aria-hidden="true" />
                    <div>
                      <strong>{i.title}</strong>
                      <span>
                        {[i.resourceName, i.detail].filter(Boolean).join(" · ")}
                      </span>
                      <small>
                        <Status tone={i.level === "critical" ? "bad" : "warn"}>
                          {i.reason}
                        </Status>
                        <Ago at={i.at} />
                      </small>
                    </div>
                    <button
                      type="button"
                      aria-label={`Review: ${i.title}`}
                      onClick={() => onAttention(i)}
                    >
                      Review <ArrowRight size={15} aria-hidden="true" />
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
          {attention && attention.items.length > 12 && (
            <p className="panel-note">
              {attention.items.length - 12} more are on their pages.
            </p>
          )}
          {attention && attention.unavailable.length > 0 && (
            <p className="panel-note" role="status">
              <Status tone="unknown">
                Not checked: {attention.unavailable.join(", ")}
              </Status>
            </p>
          )}
        </Panel>
        <Panel title="Continue Working" meta="In this browser" flush>
          {recent.length === 0 ? (
            <p className="panel-note">
              Pages and resources you open appear here, so you can pick up where
              you left off.
            </p>
          ) : (
            <ul className="recent-list">
              {recent.slice(0, 6).map((v) => (
                <li key={v.hash}>
                  <button type="button" onClick={() => onVisit(v)}>
                    <strong>{v.title}</strong>
                    <span>
                      {[v.kind, v.context].filter(Boolean).join(" · ")} ·{" "}
                      <Ago at={v.at} />
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Panel>
      </div>
      <Panel
        title="Estate Health"
        meta={
          environments.length
            ? `Engines checked every ${refreshSeconds}s`
            : undefined
        }
        flush
      >
        {environments.length === 0 ? (
          <Empty
            title="Every Fleet Starts with One"
            action={
              onConnect && (
                <button className="primary" onClick={onConnect}>
                  Connect Your First Engine
                </button>
              )
            }
          >
            Add a local or remote Docker engine, an agent-managed Server or a
            Kubernetes cluster to start managing your workloads.
          </Empty>
        ) : (
          <div className="table-scroll" tabIndex={0} aria-label="Estate health">
            <table>
              <thead>
                <tr>
                  <th scope="col">Resource</th>
                  <th scope="col">State</th>
                  <th scope="col">Workloads</th>
                  <th scope="col">Runtime</th>
                  <th scope="col">Tags</th>
                </tr>
              </thead>
              <tbody>
                {environments.map((e) => {
                  const h = health[e.id];
                  const [tone, state]: [Tone, string] =
                    e.kind === "kubernetes"
                      ? ["neutral", "See cluster"]
                      : h
                        ? ["good", "Connected"]
                        : failures[e.id]
                          ? ["bad", "Unreachable"]
                          : ["unknown", "Checking"];
                  return (
                    <tr key={e.id}>
                      <th scope="row">
                        <button
                          type="button"
                          className="row-link"
                          onClick={() => onEnvironment(e)}
                        >
                          {e.name}
                        </button>
                        {failures[e.id] && (
                          <small className="row-detail" title={failures[e.id]}>
                            {failureSummary(failures[e.id])}
                          </small>
                        )}
                      </th>
                      <td>
                        <Status tone={tone}>{state}</Status>
                      </td>
                      <td>
                        {h
                          ? `${h.running} running of ${h.containers}`
                          : "Unknown"}
                      </td>
                      <td>
                        {e.kind === "kubernetes"
                          ? "Kubernetes"
                          : h
                            ? `Docker ${h.version}`
                            : e.endpoint.startsWith("agent://")
                              ? "Agent"
                              : "Docker"}
                      </td>
                      <td>{e.tags.join(", ") || "—"}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </div>
  );
}
