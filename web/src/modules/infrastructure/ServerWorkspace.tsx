import { LoadingPlaceholder } from "../../components/Skeleton";
import { cachedRead, pageCache } from "../../lib/pagecache";
import { blockedReason, hostConnection } from "../../lib/connection";
import { ConnectionNow } from "../../components/HostState";
import { tileState } from "./tiles";
import { useEffect, useMemo, useState } from "react";
import { RefreshCw, SquareTerminal } from "lucide-react";
import type { FindingFocus } from "../vulnerabilities/Vulnerabilities";
import {
  api,
  message,
  type Container,
  type Environment,
  type Health,
  type HostDetails,
  type MetricHistory,
  type MonitoredServer,
  type Settings,
  type Stack,
  type TerminalRequest,
  type User,
} from "../../lib/api";
import type { Detail } from "../../lib/workspaces";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  bytes,
  type Crumb,
} from "../../components/workspace";
import LineChart from "../../components/LineChart";
import { EngineStatistics } from "../containers/Statistics";
import Containers from "../containers/Containers";
import Networks from "../containers/Networks";
import Volumes from "../containers/Volumes";
import Images from "../containers/Images";
import Hosts from "../hosts/Hosts";
import ObserveTab from "./ObserveTab";
import { ServerCostTab } from "../costs/Cost";
import SoftwareTab from "../software/SoftwareTab";
import { ServerFail2ban } from "../fail2ban/Fail2ban";
import { ServerCrowdSec } from "../crowdsec/CrowdSec";
import { RunbooksPanel } from "../runbooks/Panels";
import { FrozenChip } from "../changes/Gate";
import { poll } from "../../lib/poll";
import {
  pageServed,
  serverTabServed,
  serves,
  useEdition,
} from "../../lib/edition";

// Workload groups a server's containers by Compose project; a container
// outside any project is its own workload.
type Workload = {
  name: string;
  project?: string;
  stack?: Stack;
  containers: Container[];
};

const nameOf = (c: Container) =>
  c.Names[0]?.replace(/^\//, "") || c.Id.slice(0, 12);

export function workloads(
  containers: Container[],
  stacks: Stack[],
  environment: string,
) {
  const out = new Map<string, Workload>();
  for (const c of containers) {
    const project = c.Labels?.["com.docker.compose.project"];
    const key = project ? "p:" + project : "c:" + nameOf(c);
    const w = out.get(key) ?? {
      name: project || nameOf(c),
      project,
      stack: project
        ? stacks.find(
            (s) => s.environmentId === environment && s.name === project,
          )
        : undefined,
      containers: [],
    };
    w.containers.push(c);
    out.set(key, w);
  }
  // Saved stacks with nothing running still belong to the server.
  for (const s of stacks.filter((s) => s.environmentId === environment))
    if (!out.has("p:" + s.name))
      out.set("p:" + s.name, {
        name: s.name,
        project: s.name,
        stack: s,
        containers: [],
      });
  return [...out.values()].sort((a, b) => a.name.localeCompare(b.name));
}

export default function ServerWorkspace({
  environment,
  health,
  failure,
  checkedAt,
  healthAt,
  tab,
  user,
  settings,
  environments,
  refreshSeconds,
  crumbs,
  onTab,
  onOpen,
  onTerminal,
  onRefresh,
  onFindings,
  onBackups,
}: {
  onFindings: (focus: FindingFocus) => void;
  onBackups: (server: string) => void;
  environment: Environment;
  health?: Health;
  failure?: string;
  checkedAt?: number;
  /** When health was read from the Server; it is older than checkedAt while
   * the Server cannot be reached. */
  healthAt?: number;
  tab: string;
  user: User;
  settings: Settings;
  environments: Environment[];
  refreshSeconds: number;
  crumbs: Crumb[];
  onTab: (tab: string) => void;
  onOpen: (detail: Detail) => void;
  onTerminal: (request: TerminalRequest) => void;
  onRefresh: () => void;
}) {
  const id = environment.id,
    admin = user.role === "admin",
    agent = environment.endpoint.startsWith("agent://");
  // A standalone app (docs/EDITIONS.md) shows only what its modules serve:
  // WeMonitorIt keeps the Server and its agent, not its containers, host
  // or telemetry.
  const edition = useEdition(),
    has = (module: string) => serves(edition, module);
  const [containers, setContainers] = useState<Container[] | null>(null),
    // When Core read the containers from the Server.
    [containersAt, setContainersAt] = useState(0),
    [containerError, setContainerError] = useState(""),
    [stacks, setStacks] = useState<Stack[]>([]),
    [monitored, setMonitored] = useState<MonitoredServer | null>(null),
    [history, setHistory] = useState<MetricHistory | null>(null),
    [host, setHost] = useState<HostDetails | null>(null),
    [selected, setSelected] = useState(id),
    [search, setSearch] = useState("");
  useEffect(() => {
    let live = true;
    const load = () => {
      if (has("containers"))
        // Through the page cache: a read only after the Server's containers
        // changed (lib/pagecache.ts).
        cachedRead<Container[]>(`/environments/${id}/containers`)
          .then((c) => {
            if (!live) return;
            const { state, fetchedAt } = pageCache().snapshot(
              `/environments/${id}/containers`,
            );
            setContainers(c);
            setContainersAt(state?.at ?? fetchedAt);
            setContainerError("");
          })
          .catch((e) => {
            if (!live) return;
            // The last known containers stay, unless they may no longer be
            // seen.
            if (
              [401, 403, 404].includes((e as { status?: number }).status ?? 0)
            )
              setContainers(null);
            setContainerError(message(e));
          });
      if (admin && has("stacks"))
        api<Stack[]>("/stacks")
          .then((s) => live && setStacks(s))
          .catch(() => {});
      if (!has("monitoring")) return;
      api<MonitoredServer[]>("/monitoring")
        .then(
          (list) =>
            live &&
            setMonitored(list.find((m) => m.environmentId === id) ?? null),
        )
        .catch(() => {});
      api<MetricHistory>(
        `/monitoring/history?range=1h&environment=${encodeURIComponent(id)}`,
      )
        .then((h) => live && setHistory(h))
        .catch(() => {});
    };
    load();
    if (has("hosts"))
      cachedRead<HostDetails>(`/environments/${id}/host`)
        .then((h) => live && setHost(h))
        .catch(() => {});
    const stopTimer = poll(load, refreshSeconds * 1000);
    return () => {
      live = false;
      stopTimer();
    };
  }, [id, refreshSeconds, admin, edition]);

  const groups = useMemo(
    () => workloads(containers ?? [], stacks, id),
    [containers, stacks, id],
  );
  const latest = monitored?.supported ? monitored.latest : null;
  const series = history?.series.find((s) => s.environmentId === id);
  const running = containers?.filter((c) => c.State === "running").length ?? 0;
  const link = hostConnection(environment.name, {
    health,
    healthAt,
    failure,
    checkedAt,
  });
  // Why what needs the Server cannot run now.
  const blocked = has("containers") ? blockedReason(link) : "";
  const engine = health?.engine === "Podman" ? "Podman" : "Docker";
  const kind = agent ? "Agent · " + engine : engine;
  const allMetrics = [
    {
      label: "CPU",
      value: latest ? `${latest.cpu.toFixed(0)}%` : "Unknown",
      ...tileState(monitored, "cpu", latest?.cpu ?? null),
      detail: health
        ? `${health.cpus} logical cores`
        : agent
          ? "Waiting for the agent"
          : "Engine not reporting",
    },
    {
      label: "Memory",
      ...tileState(
        monitored,
        "memory",
        latest ? (latest.memoryUsed / latest.memoryTotal) * 100 : null,
      ),
      value: latest
        ? `${bytes(latest.memoryUsed)} / ${bytes(latest.memoryTotal)}`
        : health
          ? `${bytes(health.memory)} total`
          : "Unknown",
      detail: latest
        ? `${Math.round((latest.memoryUsed / latest.memoryTotal) * 100)}% used`
        : "Usage needs an agent-managed Server",
    },
    {
      label: "Storage",
      ...tileState(
        monitored,
        "disk",
        latest ? (latest.diskUsed / latest.diskTotal) * 100 : null,
      ),
      value: latest
        ? `${bytes(latest.diskUsed)} / ${bytes(latest.diskTotal)}`
        : "Unknown",
      detail: latest
        ? `${Math.round((latest.diskUsed / latest.diskTotal) * 100)}% used`
        : "Usage needs an agent-managed Server",
    },
    {
      label: "Workloads",
      value: containers ? `${containers.length} containers` : "Unknown",
      detail: containers
        ? `${failure ? "Last known: " : ""}${groups.filter((g) => g.project).length} Compose projects · ${running} running`
        : failure
          ? "Engine unreachable"
          : "Loading",
    },
  ];
  // Workloads are the Server's containers.
  const metrics = has("containers")
    ? allMetrics
    : allMetrics.filter((m) => m.label !== "Workloads");
  // A standalone app leaves out the tabs of modules it does not serve
  // (lib/edition serverTabServed).
  const tabs = [
    { id: "overview", label: "Overview" },
    { id: "containers", label: "Containers", badge: containers?.length },
    ...(environment.kind === "docker"
      ? [{ id: "statistics", label: "Statistics" }]
      : []),
    { id: "networks", label: "Networking" },
    { id: "volumes", label: "Storage" },
    { id: "images", label: "Images" },
    { id: "software", label: "Software" },
    { id: "host", label: "Host" },
    { id: "observe", label: "Observe" },
    ...(agent ? [{ id: "fail2ban", label: "Fail2ban" }] : []),
    ...(agent ? [{ id: "crowdsec", label: "CrowdSec" }] : []),
    { id: "cost", label: "Cost" },
  ].filter((t) => serverTabServed(edition, t.id));
  // A tab the edition leaves out (an old link) opens on the overview.
  const shown = tabs.some((t) => t.id === tab) ? tab : "overview";
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={crumbs}
        title={environment.name}
        kind={kind}
        meta={
          <>
            {environment.tags.length
              ? environment.tags.join(" · ") + " · "
              : ""}
            {/* The connection comes from the engine's health, which
                containers reads. */}
            {has("containers") && <ConnectionNow connection={link} />}
            {has("changes") && <FrozenChip servers={[environment.id]} />}
            {has("containers") && containers && containersAt > 0 && (
              <>
                {failure ? " · last known workloads " : " · workloads "}
                <Ago at={containersAt} prefix="read " />
              </>
            )}
            {latest && (
              <>
                {" · telemetry "}
                <Ago at={latest.at} />
              </>
            )}
          </>
        }
        actions={
          <>
            {admin && agent && pageServed(edition, "Terminals") && (
              <button
                type="button"
                disabled={!!blocked}
                aria-describedby={blocked ? "server-blocked" : undefined}
                onClick={() =>
                  onTerminal({
                    environmentId: id,
                    target: "server",
                    name: environment.name,
                  })
                }
              >
                <SquareTerminal size={17} aria-hidden="true" />
                Open Host Terminal
              </button>
            )}
            {blocked && <small id="server-blocked">{blocked}</small>}
            <button type="button" onClick={onRefresh}>
              <RefreshCw size={17} aria-hidden="true" />
              Refresh
            </button>
          </>
        }
      />
      {failure && (
        <p className="inline-error" role="alert">
          The engine could not be reached: {failure}. Containers may still be
          running; the last known state is not shown as stopped.
          {health && healthAt && (
            <>
              {" "}
              <Ago at={healthAt} prefix="Last answer: " />.
            </>
          )}
        </p>
      )}
      <MetricStrip label={`${environment.name} summary`} items={metrics} />
      <Tabs
        label={`${environment.name} sections`}
        tabs={tabs}
        active={shown}
        onChange={onTab}
      >
        {shown === "overview" && (
          <>
            <div className="workspace-columns">
              <Panel
                title="Resource Use"
                meta={
                  series
                    ? `Last hour · ${Math.round((history?.bucketSeconds ?? 60) / 60)}-minute averages`
                    : undefined
                }
              >
                {monitored?.supported && series ? (
                  <LineChart
                    label={`${environment.name} CPU and memory, last hour`}
                    from={Date.now() - 3600_000}
                    to={Date.now()}
                    series={[
                      {
                        label: "CPU",
                        points: series.points.map((p) => ({
                          at: p.at,
                          value: p.cpu,
                        })),
                      },
                      {
                        label: "Memory",
                        points: series.points.map((p) => ({
                          at: p.at,
                          value: p.memory,
                        })),
                      },
                    ]}
                  />
                ) : (
                  <p className="panel-text">
                    {agent
                      ? monitored?.lastError
                        ? `Metrics could not be collected: ${monitored.lastError}`
                        : "No samples in the last hour yet. The agent reports on the monitoring interval."
                      : "CPU, memory and disk history come from agent-managed Servers. This engine is connected directly, so only its capacity is known."}
                  </p>
                )}
              </Panel>
              <Panel title="Server Facts">
                <Facts
                  items={[
                    ["Address", <code key="a">{environment.endpoint}</code>],
                    [
                      "Runtime",
                      health ? `Docker ${health.version}` : "Unknown",
                    ],
                    [
                      "Operating system",
                      host?.operatingSystem || health?.os || "Unknown",
                    ],
                    [
                      "Capacity",
                      health
                        ? `${health.cpus} cores · ${bytes(health.memory)}`
                        : "Unknown",
                    ],
                    [
                      "Connection",
                      agent
                        ? environment.connection?.mode === "async"
                          ? `Agent, checks in every ${environment.connection.checkinSeconds}s`
                          : "Agent, live"
                        : environment.hasTLS
                          ? "Mutual TLS"
                          : "Local socket",
                    ],
                    [
                      "Uptime",
                      host?.status
                        ? `${Math.round(host.status.uptimeSeconds / 86400)} days`
                        : undefined,
                    ],
                    [
                      "Restart needed",
                      host?.status
                        ? host.status.rebootRequired
                          ? "Yes"
                          : "No"
                        : undefined,
                    ],
                  ]}
                />
              </Panel>
            </div>
            {has("runbooks") && (
              <RunbooksPanel
                query={"environment=" + id}
                subject={{ kind: "environment", id }}
              />
            )}
            {(has("backuppolicies") || has("vulnerabilities")) && (
              <Panel title="Operational Context">
                <ul className="context-links">
                  {has("backuppolicies") && (
                    <li>
                      <button
                        type="button"
                        className="row-link"
                        onClick={() => onBackups(environment.name)}
                      >
                        Recovery Points
                      </button>
                      <span>
                        Backup policies and copies for {environment.name}, with
                        their freshness and restore tests
                      </span>
                    </li>
                  )}
                  {has("vulnerabilities") && (
                    <li>
                      <button
                        type="button"
                        className="row-link"
                        onClick={() =>
                          onFindings({
                            environment: environment.id,
                            label: `Server ${environment.name}`,
                          })
                        }
                      >
                        Vulnerabilities
                      </button>
                      <span>
                        Findings in images running on {environment.name}
                      </span>
                    </li>
                  )}
                </ul>
              </Panel>
            )}
            {has("containers") && (
              <Panel
                title="Workloads"
                meta={
                  containers ? `${groups.length} on this Server` : undefined
                }
                flush
              >
                {containers && (failure || containerError) && (
                  <p className="panel-note" role="status">
                    <Status tone="unknown">
                      Last known state, <Ago at={containersAt} prefix="read " />
                      . {environment.name} cannot be read now, so this may have
                      changed.
                    </Status>
                  </p>
                )}
                {containerError && !containers ? (
                  <p className="panel-note" role="alert">
                    <Status tone="unknown">
                      Inventory unavailable: {containerError}
                    </Status>
                  </p>
                ) : containers === null ? (
                  <LoadingPlaceholder label="Loading workloads…" inset />
                ) : groups.length === 0 ? (
                  <p className="panel-note">
                    No containers or saved Stacks on this Server yet.
                  </p>
                ) : (
                  <div
                    className="table-scroll"
                    tabIndex={0}
                    aria-label="Workloads"
                  >
                    <table>
                      <thead>
                        <tr>
                          <th scope="col">Workload</th>
                          <th scope="col">State</th>
                          <th scope="col">Images</th>
                        </tr>
                      </thead>
                      <tbody>
                        {groups.map((g) => {
                          const up = g.containers.filter(
                            (c) => c.State === "running",
                          ).length;
                          const unhealthy = g.containers.filter((c) =>
                            c.Status.includes("unhealthy"),
                          ).length;
                          const single = !g.project && g.containers[0];
                          return (
                            <tr key={(g.project ? "p:" : "c:") + g.name}>
                              <th scope="row">
                                <button
                                  type="button"
                                  className="row-link"
                                  onClick={() =>
                                    single
                                      ? onOpen({
                                          kind: "container",
                                          environment: id,
                                          container: g.name,
                                          tab: "overview",
                                        })
                                      : g.stack
                                        ? onOpen({
                                            kind: "stack",
                                            stack: g.stack.id,
                                            tab: "overview",
                                          })
                                        : onOpen({
                                            kind: "container",
                                            environment: id,
                                            container: nameOf(g.containers[0]),
                                            tab: "overview",
                                          })
                                  }
                                >
                                  {g.name}
                                </button>
                                <small className="row-detail">
                                  {g.project
                                    ? g.stack
                                      ? `Compose Stack · ${g.containers.length} container${g.containers.length === 1 ? "" : "s"}`
                                      : `Compose project, not saved in ${edition.product}`
                                    : "Container"}
                                </small>
                              </th>
                              <td>
                                {g.containers.length === 0 ? (
                                  <Status tone="neutral">Not running</Status>
                                ) : unhealthy ? (
                                  <Status tone="warn">
                                    {unhealthy} unhealthy
                                  </Status>
                                ) : up === g.containers.length ? (
                                  <Status tone="good">{up} running</Status>
                                ) : (
                                  <Status tone={up ? "warn" : "neutral"}>
                                    {up} of {g.containers.length} running
                                  </Status>
                                )}
                              </td>
                              <td className="mono-cell">
                                {[
                                  ...new Set(g.containers.map((c) => c.Image)),
                                ].join(", ") || "—"}
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </div>
                )}
              </Panel>
            )}
          </>
        )}
        {shown === "containers" && (
          <div className="scoped-module">
            <Containers
              environments={[environment]}
              selected={id}
              onSelect={() => {}}
              user={user}
              refreshSeconds={refreshSeconds}
              settings={settings}
              onTerminal={onTerminal}
              blocked={blocked}
              search={search}
              onSearch={setSearch}
              scoped
              onOpen={(environmentId, container) =>
                onOpen({
                  kind: "container",
                  environment: environmentId,
                  container,
                  tab: "overview",
                })
              }
            />
          </div>
        )}
        {shown === "networks" && (
          <div className="scoped-module">
            <Networks
              environments={[environment]}
              selected={id}
              onSelect={setSelected}
              user={user}
            />
          </div>
        )}
        {shown === "volumes" && (
          <div className="scoped-module">
            <Volumes
              environments={[environment]}
              selected={id}
              onSelect={setSelected}
              user={user}
            />
          </div>
        )}
        {shown === "images" && (
          <div className="scoped-module">
            <Images
              environments={[environment]}
              selected={id}
              onSelect={setSelected}
              user={user}
            />
          </div>
        )}
        {shown === "software" && (
          <SoftwareTab
            kind="server"
            id={id}
            serverId={id}
            name={environment.name}
            admin={admin}
          />
        )}
        {shown === "statistics" && environment.kind === "docker" && (
          <EngineStatistics
            environmentId={id}
            refreshSeconds={refreshSeconds}
            onOpen={(container) =>
              onOpen({
                kind: "container",
                environment: id,
                container,
                tab: "statistics",
              })
            }
          />
        )}
        {shown === "host" && (
          <div className="scoped-module">
            <Hosts
              environments={environments.filter((e) => e.id === id)}
              selected={selected}
              onSelect={setSelected}
              admin={admin}
            />
          </div>
        )}
        {shown === "observe" && (
          <ObserveTab
            object={{ environment: id }}
            name={environment.name}
            kind="Server"
            refreshSeconds={refreshSeconds}
          />
        )}
        {shown === "fail2ban" && agent && (
          <ServerFail2ban environment={environment} user={user} />
        )}
        {shown === "crowdsec" && agent && (
          <ServerCrowdSec environment={environment} user={user} />
        )}
        {shown === "cost" && (
          <ServerCostTab
            id={environment.id}
            onOpenStack={(stack) =>
              onOpen({ kind: "stack", stack, tab: "cost" })
            }
          />
        )}
      </Tabs>
    </div>
  );
}
