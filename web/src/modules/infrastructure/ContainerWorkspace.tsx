import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { Compass, Eye, SquareTerminal } from "lucide-react";
import {
  allows,
  api,
  apiRead,
  message,
  type ContainerManager,
  type ContainerOrigin,
  type Environment,
  type Settings,
  type Stack,
  type TerminalRequest,
  type User,
} from "../../lib/api";
import type { Detail } from "../../lib/workspaces";
import { blockedReason, type HostConnection } from "../../lib/connection";
import { stateInfo } from "../../lib/pagecache";
import { HostState } from "../../components/HostState";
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
  type Tone,
} from "../../components/workspace";
import LineChart from "../../components/LineChart";
import ContainerActions from "../containers/ContainerActions";
import LogViewer from "../containers/LogViewer";
import { useLive } from "../../lib/live";
import { ContainerStatistics } from "../containers/Statistics";
import type { FindingFocus } from "../vulnerabilities/Vulnerabilities";
import { ContainerPanels } from "../marketplace/Contributions";
import { exploreFor } from "../observe/inventory";
import { serves, useEdition } from "../../lib/edition";
import ObserveTab from "./ObserveTab";
import { poll } from "../../lib/poll";
import { formatDateTime, formatTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { AICanReadLogs, AIHelpButton } from "../ai/assistant/AIHelp";
import { setPageExtra } from "../ai/assistant/store";

const ContainerHistory = lazy(() => import("../databases/ContainerHistory"));

export type ContainerSummary = {
  id: string;
  name: string;
  image: string;
  imageId: string;
  state: string;
  status: string;
  health?: string;
  created: string;
  startedAt?: string;
  finishedAt?: string;
  exitCode: number;
  error?: string;
  restartCount: number;
  restartPolicy: string;
  cpuLimit: number;
  memoryLimit: number;
  project?: string;
  service?: string;
  ports: {
    private: number;
    public?: number;
    hostIp?: string;
    protocol: string;
  }[];
  networks: { name: string; ip?: string }[];
  mounts: {
    type: string;
    name?: string;
    source?: string;
    destination: string;
    readOnly: boolean;
  }[];
  usage?: { at: string; cpu: number; memoryUsed: number; memoryLimit: number };
};

const tone = (s: ContainerSummary): Tone =>
  s.state === "running"
    ? s.health === "unhealthy"
      ? "warn"
      : "good"
    : s.state === "exited" && s.exitCode !== 0
      ? "bad"
      : "neutral";

export default function ContainerWorkspace({
  environment,
  name,
  tab,
  user,
  settings,
  environments,
  stacks,
  refreshSeconds,
  crumbs,
  onTab,
  onOpen,
  onTerminal,
  onFindings,
  onBackups,
  connection,
}: {
  /** The connection to the container's Server now. */
  connection?: HostConnection;
  onFindings: (focus: FindingFocus) => void;
  onBackups: (server: string) => void;
  environment: Environment;
  name: string;
  tab: string;
  user: User;
  settings: Settings;
  environments: Environment[];
  stacks: Stack[];
  refreshSeconds: number;
  crumbs: Crumb[];
  onTab: (tab: string) => void;
  onOpen: (detail: Detail) => void;
  onTerminal: (request: TerminalRequest) => void;
}) {
  const [summary, setSummary] = useState<ContainerSummary | null>(null),
    [summaryAt, setSummaryAt] = useState(0),
    // What Core's last read of the Server's containers said of this one,
    // for when the container itself cannot be read.
    [listed, setListed] = useState<{
      state: string;
      status: string;
      at: number;
    } | null>(null),
    [error, setError] = useState(""),
    [samples, setSamples] = useState<
      { at: string; cpu: number; memory: number }[]
    >([]),
    [inspect, setInspect] = useState<{
      text: string;
      revealed: boolean;
    } | null>(null),
    [replaced, setReplaced] = useState(false),
    // gone is set once the container no longer exists, as after a removal.
    [gone, setGone] = useState(false),
    [managedBy, setManagedBy] = useState<ContainerManager | undefined>(),
    [origin, setOrigin] = useState<ContainerOrigin | undefined>();
  const opened = useRef(Date.now()),
    instance = useRef("");
  const admin = user.role === "admin",
    canLogs = allows(user.role, settings.logsRole ?? "operator"),
    canInspect = allows(user.role, settings.inspectRole ?? "admin"),
    canReveal = admin && !settings.maskEnvironment,
    list = `/environments/${environment.id}/containers`;
  // The page follows the container by name; Compose and redeploys replace
  // the instance (and its ID) under the same name.
  const [cid, setCid] = useState("");
  const base = `${list}/${cid}`;
  // The assistant knows which container the page shows (WMI-1913).
  useEffect(() => {
    setPageExtra("infrastructure/containers", {
      item: { kind: "container", id: name, name },
    });
    return () => setPageExtra("infrastructure/containers", null);
  }, [name]);
  const load = () =>
    apiRead<
      {
        Id: string;
        Names: string[];
        State: string;
        Status: string;
        ManagedBy?: ContainerManager;
        Origin?: ContainerOrigin;
      }[]
    >(list)
      .then(({ data: all, headers }) => {
        const now = Date.now();
        const found = all.find((c) =>
          c.Names.some((n) => n.replace(/^\//, "") === name),
        );
        if (!found) {
          setGone(true);
          setSummary(null);
          setListed(null);
          setCid("");
          throw new Error("No such container");
        }
        setGone(false);
        setListed({
          state: found.State,
          status: found.Status,
          at: stateInfo(headers, now)?.at ?? now,
        });
        setManagedBy(found.ManagedBy);
        setOrigin(found.Origin);
        if (instance.current && instance.current !== found.Id) {
          setReplaced(true);
          setSamples([]);
        }
        instance.current = found.Id;
        setCid(found.Id);
        return api<ContainerSummary>(`${list}/${found.Id}/summary`);
      })
      .then((s) => {
        setSummary(s);
        setSummaryAt(Date.now());
        setError("");
        if (s.usage)
          setSamples((old) =>
            [
              ...old,
              {
                at: s.usage!.at,
                cpu: s.usage!.cpu,
                memory:
                  s.memoryLimit || s.usage!.memoryLimit
                    ? (s.usage!.memoryUsed /
                        (s.memoryLimit || s.usage!.memoryLimit)) *
                      100
                    : 0,
              },
            ].slice(-120),
          );
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    setSummary(null);
    setSummaryAt(0);
    setListed(null);
    setSamples([]);
    setReplaced(false);
    setGone(false);
    instance.current = "";
    opened.current = Date.now();
    void load();
    return poll(load, refreshSeconds * 1000);
  }, [environment.id, name, refreshSeconds]);
  // API changes to this Server's containers, such as a removal, reload it.
  useLive(["api:" + list], load, { poll: refreshSeconds * 1000 });
  async function view(reveal = false) {
    setInspect({ text: "Loading…", revealed: reveal });
    try {
      const data = await api(
        base + "/inspect" + (reveal ? "?reveal=true" : ""),
      );
      setInspect({ text: JSON.stringify(data, null, 2), revealed: reveal });
    } catch (e) {
      setInspect({ text: message(e), revealed: false });
    }
  }
  useEffect(() => {
    if (tab === "configuration" && canInspect && cid && !inspect) void view();
  }, [tab, cid]);

  const stack = summary?.project
    ? stacks.find(
        (s) => s.environmentId === environment.id && s.name === summary.project,
      )
    : undefined;
  const edition = useEdition();
  const running = summary?.state === "running";
  const blocked = blockedReason(connection);
  const limit = summary
    ? summary.memoryLimit || summary.usage?.memoryLimit || 0
    : 0;
  const tabs = [
    { id: "overview", label: "Overview" },
    ...(canLogs ? [{ id: "logs", label: "Logs" }] : []),
    ...(admin ? [{ id: "terminal", label: "Terminal" }] : []),
    ...(canInspect ? [{ id: "configuration", label: "Configuration" }] : []),
    { id: "statistics", label: "Statistics" },
    { id: "networking", label: "Networking" },
    { id: "storage", label: "Storage" },
    { id: "observe", label: "Observe" },
  ];
  const active = tabs.some((t) => t.id === tab) ? tab : "overview";
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={crumbs}
        title={name}
        kind="Container"
        meta={
          summary ? (
            <>
              <HostState connection={connection} readAt={summaryAt}>
                <Status tone={tone(summary)}>{summary.status}</Status>
              </HostState>
              {summary.service && ` · service ${summary.service}`}
              {summary.usage && (
                <>
                  {" · sampled "}
                  <Ago at={summary.usage.at} />
                </>
              )}
            </>
          ) : gone ? (
            <Status tone="neutral">Removed</Status>
          ) : error && listed ? (
            <HostState connection={connection} readAt={listed.at}>
              <Status
                tone={
                  listed.state !== "running"
                    ? "neutral"
                    : listed.status.includes("unhealthy")
                      ? "warn"
                      : "good"
                }
              >
                {listed.status || listed.state}
              </Status>
            </HostState>
          ) : error ? (
            <HostState connection={connection}>
              <Status tone="unknown">Unknown</Status>
            </HostState>
          ) : (
            "Loading…"
          )
        }
        actions={
          summary && (
            <ContainerActions
              target={{
                id: summary.id,
                name,
                state: summary.state,
                project: summary.project,
                managedBy,
                origin,
              }}
              environment={environment.id}
              environments={environments}
              user={user}
              settings={settings}
              variant="header"
              blocked={blocked}
              onTerminal={onTerminal}
              onChanged={load}
              onRemoved={() => {
                setGone(true);
                setSummary(null);
                setCid("");
                setError("");
              }}
              onLogs={() => onTab("logs")}
            />
          )
        }
      />
      {replaced && (
        <p className="notice" role="status">
          This container was replaced by a new instance with the same name. The
          page now shows the new instance; the earlier samples were cleared.
        </p>
      )}
      {gone ? (
        <div className="notice" role="status">
          <p>
            {name} was removed from {environment.name}, or no longer exists
            there.
          </p>
          <button
            type="button"
            onClick={() =>
              onOpen({
                kind: "server",
                environment: environment.id,
                tab: "containers",
              })
            }
          >
            Back to {environment.name} Containers
          </button>
        </div>
      ) : (
        error && (
          <p className="inline-error" role="alert">
            Could not read this container: {error}
          </p>
        )
      )}
      {summary && (
        <MetricStrip
          label={`${name} summary`}
          items={[
            {
              label: "CPU",
              value: summary.usage
                ? `${summary.usage.cpu.toFixed(1)}%`
                : running
                  ? "Unknown"
                  : "Not running",
              detail: summary.cpuLimit
                ? `Limit ${summary.cpuLimit} cores`
                : "No CPU limit",
            },
            {
              label: "Memory",
              value: summary.usage
                ? bytes(summary.usage.memoryUsed)
                : running
                  ? "Unknown"
                  : "Not running",
              detail: summary.memoryLimit
                ? `Limit ${bytes(summary.memoryLimit)}`
                : "No memory limit",
            },
            {
              label: "Restarts",
              value: String(summary.restartCount),
              detail: `Policy: ${summary.restartPolicy || "no"}`,
            },
            {
              label: running ? "Started" : "Finished",
              value:
                running && summary.startedAt ? (
                  <Ago at={summary.startedAt} />
                ) : summary.finishedAt ? (
                  <Ago at={summary.finishedAt} />
                ) : (
                  "—"
                ),
              detail: running
                ? `Created ${formatDateTime(summary.created)}`
                : `Exit code ${summary.exitCode}`,
            },
          ]}
        />
      )}
      <Tabs
        label={`${name} sections`}
        tabs={tabs}
        active={active}
        onChange={onTab}
      >
        {active === "overview" && summary && (
          <>
            <div className="workspace-columns">
              <Panel
                title="CPU & Memory"
                meta={`Sampled every ${refreshSeconds}s since you opened this page`}
              >
                {samples.length > 1 ? (
                  <LineChart
                    label={`${name} CPU and memory since ${formatTime(opened.current)}`}
                    from={opened.current}
                    to={Date.now()}
                    series={[
                      {
                        label: "CPU",
                        points: samples.map((s) => ({
                          at: s.at,
                          value: s.cpu,
                        })),
                      },
                      {
                        label: limit ? "Memory of limit" : "Memory",
                        points: samples.map((s) => ({
                          at: s.at,
                          value: s.memory,
                        })),
                      },
                    ]}
                  />
                ) : (
                  <p className="panel-text">
                    {running
                      ? "Collecting samples. The chart appears after the second one."
                      : "This container is not running, so it has no current usage."}
                  </p>
                )}
              </Panel>
              <Panel title="Runtime Identity">
                <Facts
                  items={[
                    ["Image", <code key="i">{summary.image}</code>],
                    [
                      "Image ID",
                      <code key="d" title={summary.imageId}>
                        {summary.imageId.replace(/^sha256:/, "").slice(0, 12)}
                      </code>,
                    ],
                    [
                      "Container ID",
                      <code key="c" title={summary.id}>
                        {summary.id.slice(0, 12)}
                      </code>,
                    ],
                    ["Health", summary.health || "No health check"],
                    [
                      "CPU limit",
                      summary.cpuLimit ? `${summary.cpuLimit} cores` : "None",
                    ],
                    [
                      "Memory limit",
                      summary.memoryLimit ? bytes(summary.memoryLimit) : "None",
                    ],
                    ["Last error", summary.error || undefined],
                  ]}
                />
              </Panel>
            </div>
            <Panel title="Risk & Recovery">
              <ul className="context-links">
                <li>
                  <button
                    type="button"
                    className="row-link"
                    onClick={() =>
                      onFindings({
                        environment: environment.id,
                        images: [summary.image],
                        label: `${summary.image} on ${environment.name}`,
                      })
                    }
                  >
                    Vulnerabilities
                  </button>
                  <span>
                    Findings for this container's image on {environment.name}
                  </span>
                </li>
                <li>
                  <button
                    type="button"
                    className="row-link"
                    onClick={() => onBackups(environment.name)}
                  >
                    Recovery Points
                  </button>
                  <span>
                    Backups of {environment.name}, including this container's
                    volumes
                  </span>
                </li>
              </ul>
            </Panel>
            <Panel title="Attached Resources">
              <Facts
                items={[
                  [
                    "Networks",
                    summary.networks.map((n) => n.name).join(", ") || "None",
                  ],
                  [
                    "Published ports",
                    summary.ports
                      .filter((p) => p.public)
                      .map(
                        (p) =>
                          `${p.hostIp || "0.0.0.0"}:${p.public} → ${p.private}/${p.protocol}`,
                      )
                      .join(", ") || "None",
                  ],
                  [
                    "Volumes",
                    summary.mounts
                      .filter((m) => m.type === "volume")
                      .map((m) => m.name)
                      .join(", ") || "None",
                  ],
                  [
                    "Managed by",
                    stack ? (
                      <button
                        key="s"
                        type="button"
                        className="row-link"
                        onClick={() =>
                          onOpen({
                            kind: "stack",
                            stack: stack.id,
                            tab: "overview",
                          })
                        }
                      >
                        Stack {stack.name}
                      </button>
                    ) : summary.project ? (
                      `Compose project ${summary.project} (not saved in WeManageIt)`
                    ) : (
                      "Standalone container"
                    ),
                  ],
                ]}
              />
            </Panel>
          </>
        )}
        {active === "logs" && canLogs && cid && (
          <Panel
            title="Logs"
            meta={
              <>
                {`${name} on ${environment.name}`}{" "}
                <AICanReadLogs item={{ kind: "container", id: name, name }} />
              </>
            }
            action={
              <span className="toolbar">
                <AIHelpButton
                  kind="logs"
                  node="infrastructure/containers"
                  title={name}
                  item={{ kind: "container", id: name, name }}
                  logs={{ server: environment.id, container: cid }}
                />
                <a
                  className="button ox-explore-link"
                  href={exploreFor(
                    { environment: environment.id, container: name },
                    "logs",
                  )}
                >
                  <Compass size={15} aria-hidden="true" />
                  Open in Explore
                </a>
              </span>
            }
          >
            <LogViewer title={`${name} Logs`} path={base + "/logs"} />
          </Panel>
        )}
        {active === "terminal" && admin && (
          <Panel title="Terminal">
            <div className="terminal-gate">
              <HelpTip doc="infrastructure">
                A terminal runs a shell inside <strong>{name}</strong> on{" "}
                <strong>{environment.name}</strong>. Nothing connects until you
                choose to; viewing this page sends no commands.
              </HelpTip>
              {running ? (
                <button
                  type="button"
                  className="primary"
                  disabled={!!blocked}
                  title={blocked || undefined}
                  onClick={() =>
                    onTerminal({
                      environmentId: environment.id,
                      target: "container",
                      container: name,
                    })
                  }
                >
                  <SquareTerminal size={17} aria-hidden="true" />
                  Connect to {name}
                </button>
              ) : blocked ? null : (
                <Status tone="neutral">
                  Start the container to open a terminal; a stopped container
                  has no processes to attach to.
                </Status>
              )}
              {blocked && <Status tone="bad">{blocked}</Status>}
            </div>
          </Panel>
        )}
        {active === "configuration" && canInspect && (
          <Panel
            title="Configuration"
            meta={
              inspect?.revealed
                ? "Environment values shown · recorded in Activity"
                : "Environment values masked"
            }
            action={
              canReveal && inspect && !inspect.revealed ? (
                <button type="button" onClick={() => view(true)}>
                  <Eye size={14} aria-hidden="true" /> Reveal Values
                </button>
              ) : undefined
            }
          >
            <pre
              className="log-output"
              tabIndex={0}
              aria-label="Container inspection"
            >
              {inspect?.text ?? "Loading…"}
            </pre>
          </Panel>
        )}
        {active === "networking" && summary && (
          <>
            <Panel title="Ports and Networks" flush>
              <div className="table-scroll" tabIndex={0} aria-label="Ports">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Container Port</th>
                      <th scope="col">Published On</th>
                      <th scope="col">Protocol</th>
                    </tr>
                  </thead>
                  <tbody>
                    {summary.ports.length === 0 && (
                      <tr>
                        <td colSpan={3}>No ports are exposed.</td>
                      </tr>
                    )}
                    {summary.ports.map((p, i) => (
                      <tr key={i}>
                        <th scope="row">{p.private}</th>
                        <td>
                          {p.public
                            ? `${p.hostIp || "0.0.0.0"}:${p.public}`
                            : "Not published"}
                        </td>
                        <td>{p.protocol}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <div className="rpanel-body">
                <Facts
                  items={summary.networks.map(
                    (n) => [n.name, n.ip || "No address"] as [string, string],
                  )}
                />
              </div>
            </Panel>
            <ContainerPanels
              environmentId={environment.id}
              container={name}
              inline
            />
          </>
        )}
        {active === "statistics" && summary && cid && (
          <ContainerStatistics
            path={base + "/stats"}
            name={name}
            running={running}
            refreshSeconds={refreshSeconds}
          />
        )}
        {active === "storage" && summary && (
          <Panel title="Mounts" flush>
            <div className="table-scroll" tabIndex={0} aria-label="Mounts">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Mounted At</th>
                    <th scope="col">Type</th>
                    <th scope="col">Source</th>
                    <th scope="col">Access</th>
                  </tr>
                </thead>
                <tbody>
                  {summary.mounts.length === 0 && (
                    <tr>
                      <td colSpan={4}>
                        No volumes or bind mounts. Data written inside the
                        container is lost when it is recreated.
                      </td>
                    </tr>
                  )}
                  {summary.mounts.map((m) => (
                    <tr key={m.destination}>
                      <th scope="row">
                        <code>{m.destination}</code>
                      </th>
                      <td>{m.type}</td>
                      <td>
                        {m.name ||
                          m.source ||
                          (m.type === "bind"
                            ? "Host path (administrators)"
                            : "—")}
                      </td>
                      <td>{m.readOnly ? "Read-only" : "Read-write"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
        )}
        {active === "observe" && (
          <ObserveTab
            object={{ environment: environment.id, container: name }}
            deploys={{
              environment: environment.id,
              container: name,
              ...(summary?.project ? { stack: summary.project } : {}),
            }}
            name={name}
            kind="Container"
            refreshSeconds={refreshSeconds}
          />
        )}
        {active === "observe" && serves(edition, "databases") && (
          <Suspense fallback={null}>
            <ContainerHistory environment={environment.id} container={name} />
          </Suspense>
        )}
      </Tabs>
    </div>
  );
}
