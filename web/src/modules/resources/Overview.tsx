import { LoadingPlaceholder } from "../../components/Skeleton";
import { useState } from "react";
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
  type Environment,
  type Health,
  type Summary,
  type User,
} from "../../lib/api";
import { shownVisits, type Visit } from "../../lib/recent";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../components/workspace";
import { Empty } from "../../components/ui";
import { ListState, ReadStatus, knownCount } from "../../components/ListState";
import { useKnownList, useList, type Phase } from "../../lib/liststate";
import { usePoll } from "../../lib/poll";
import { CustomizeButton } from "../dashboard/Home";
import type { EnvironmentHealth } from "../../lib/healthpoll";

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

// pending is a tile's detail while its number is not known.
const pending = (phase: Phase) =>
  phase === "error" ? "Could not be loaded" : "Loading";

export default function Overview({
  user,
  environments,
  health,
  failures,
  checks,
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
  checks: Record<string, EnvironmentHealth>;
  refreshing: boolean;
  refreshSeconds: number;
  onRefresh: () => void;
  onAttention: (item: AttentionItem) => void;
  onEnvironment: (environment: Environment) => void;
  onVisit: (visit: Visit) => void;
  onConnect?: () => void;
}) {
  const [recent] = useState(() => shownVisits(user.id));
  // Each part shows on its own: one that fails or is slow leaves the others.
  // The page cache keeps them between visits; the timer reads what changes
  // without a signal.
  const summaryRead = useList<Summary>("/summary"),
    attentionRead = useList<Attention>("/attention", { isEmpty: () => false }),
    // No environments here may only mean the app has not read them yet.
    estate = useKnownList(environments, "/environments");
  const summary = summaryRead.data,
    attention = attentionRead.data;
  const load = () =>
    Promise.all([summaryRead.reload(), attentionRead.reload()]);
  usePoll(load, refreshSeconds * 1000);

  // Engines the browser could not reach are attention items too: the
  // queue never reads clear while one is down.
  const offline = environments.filter(
    (e) => e.kind !== "kubernetes" && failures[e.id],
  );
  const open = (attention?.items.length ?? 0) + offline.length;
  // The last known health of an unreachable engine shows in its row, not in
  // the totals.
  const reporting = environments.filter((e) => health[e.id] && !failures[e.id]);
  const connected = reporting.length,
    unreachable = environments.filter((e) => failures[e.id]).length,
    running = reporting.reduce((n, e) => n + health[e.id].running, 0),
    total = reporting.reduce((n, e) => n + health[e.id].containers, 0);
  // Engines are asked once the list of them has arrived.
  const checking =
    estate.phase === "loading" ||
    environments.some(
      (e) => e.kind !== "kubernetes" && !health[e.id] && !failures[e.id],
    );
  const critical = attention?.items.filter(
      (i) => i.level === "critical",
    ).length,
    approvals = attention?.items.filter((i) => i.source === "approval").length;
  const metrics = [
    {
      label: "Environments",
      value: knownCount(estate, estate.data?.length),
      detail:
        estate.phase === "empty"
          ? "None connected yet"
          : estate.phase !== "loaded"
            ? pending(estate.phase)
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
      value: connected ? String(total) : checking ? "…" : "Unknown",
      detail: connected
        ? `${running} running · ${total - running} stopped` +
          (unreachable ? " · excludes unreachable engines" : "")
        : checking
          ? "Loading"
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
          value: knownCount(summaryRead, summary?.servers.total),
          detail: summary
            ? summary.servers.offline
              ? `${summary.servers.offline} offline`
              : summary.servers.total
                ? "All online"
                : "No agent-managed Servers"
            : pending(summaryRead.phase),
        },
    {
      label: "Needs Attention",
      value: knownCount(attentionRead, attention && open),
      detail: attention
        ? [
            critical ? `${critical} critical` : "",
            offline.length ? `${offline.length} unreachable` : "",
            approvals ? `${approvals} awaiting your answer` : "",
          ]
            .filter(Boolean)
            .join(" · ") || (open ? "None critical" : "Nothing open")
        : pending(attentionRead.phase),
    },
  ];

  return (
    <div className="workspace-page">
      <ResourceHeader
        title="Operations Overview"
        meta={
          <>
            {estate.phase === "loaded"
              ? plural(environments.length, "environment")
              : estate.phase === "empty"
                ? "No environments yet"
                : estate.phase === "error"
                  ? "Environments could not be loaded"
                  : "Loading environments…"}
            {attention && (
              <>
                {" · "}
                <Ago at={attention.generatedAt} prefix="updated " />
              </>
            )}
          </>
        }
        actions={
          <>
            <CustomizeButton user={user} />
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
          </>
        }
      />
      {summaryRead.error ? <ReadStatus read={summaryRead} /> : null}
      <MetricStrip label="Estate Summary" items={metrics} />
      <div className="workspace-columns">
        <Panel
          title="Needs Attention"
          meta={attention ? "Critical first, then newest" : undefined}
          flush
        >
          {(!attention || attentionRead.stale) && (
            <div className="read-inset">
              <ListState
                read={attentionRead}
                loading={
                  <LoadingPlaceholder
                    label="Loading what needs attention…"
                    kind="stats"
                    inset
                  />
                }
                empty={null}
              />
            </div>
          )}
          {!attention ? null : open === 0 ? (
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
            <p className="panel-note">Nothing opened yet.</p>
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
        {estate.phase !== "loaded" ? (
          <div className="read-inset">
            <ListState
              read={estate}
              loading={
                <LoadingPlaceholder
                  label="Loading environments…"
                  headers={[
                    "Resource",
                    "State",
                    "Workloads",
                    "Runtime",
                    "Tags",
                  ]}
                  inset
                />
              }
              empty={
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
                  Connect a Docker engine, an agent-managed Server or a
                  Kubernetes cluster.
                </Empty>
              }
            />
          </div>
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
                      : failures[e.id]
                        ? ["bad", "Unreachable"]
                        : h
                          ? ["good", "Connected"]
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
                        {h && failures[e.id] && checks[e.id]?.healthAt && (
                          <small className="row-detail">
                            <Ago at={checks[e.id].healthAt!} prefix="as of " />
                          </small>
                        )}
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
