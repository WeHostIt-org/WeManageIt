import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { Compass, ExternalLink, Settings2 } from "lucide-react";
import {
  api,
  apiRead,
  message,
  type Container,
  type Environment,
  type Stack,
  type TerminalRequest,
} from "../../lib/api";
import type { Detail } from "../../lib/workspaces";
import { blockedReason, type HostConnection } from "../../lib/connection";
import { stateInfo } from "../../lib/pagecache";
import { HostState } from "../../components/HostState";
import { lastKnown, type Service } from "./stackstate";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  type Crumb,
  type Tone,
} from "../../components/workspace";
import Stacks from "../stacks/Stacks";
import StackControls from "../stacks/StackControls";
import GitInfo from "../stacks/GitInfo";
import { DriftNotice } from "../stacks/GitDrift";
import { RunbooksPanel } from "../runbooks/Panels";
import { FrozenChip } from "../changes/Gate";
import LogViewer from "../containers/LogViewer";
import SoftwareTab from "../software/SoftwareTab";
import type { FindingFocus } from "../vulnerabilities/Vulnerabilities";
import { exploreFor } from "../observe/inventory";
import ObserveTab from "./ObserveTab";
import { StackCostTab } from "../costs/Cost";
import { poll } from "../../lib/poll";
import { HelpTip } from "../../components/HelpTip";

export type StackSource = {
  mode: "editor" | "host" | "git";
  version: number;
  updated: string;
  files: string[];
  hostFiles: string[];
  owner?: {
    kind: "sync" | "repository";
    id: string;
    name: string;
    repository: string;
    url: string;
    branch: string;
    path: string;
    appliedCommit?: string;
    appliedAt?: string;
    gitOnly: boolean;
    drift: boolean;
  };
  // git is a Git Stack's repository and commits.
  git?: {
    repositoryId: string;
    repository: string;
    url: string;
    branch: string;
    pinned?: string;
    runDirectory: string;
    deployed?: string;
    latest?: string;
  };
};
const short = (commit?: string) => commit?.slice(0, 12) ?? "";

const healthTone: Record<string, Tone> = {
  healthy: "good",
  running: "good",
  degraded: "warn",
  partial: "warn",
  stopped: "neutral",
  down: "bad",
  unknown: "unknown",
};

export function sourceLabel(s?: StackSource | null) {
  if (!s) return "";
  if (s.owner)
    return s.owner.kind === "sync"
      ? "Git managed · Resource sync"
      : "Git managed · repository";
  if (s.mode === "git") return "Git Stack";
  return s.mode === "host" ? "Host files" : "Edited in WeManageIt";
}

export default function StackWorkspace({
  stack,
  tab,
  environments,
  crumbs,
  onTab,
  onOpen,
  onTerminal,
  onPage,
  onFindings,
  admin = false,
  onBackups,
  connection,
}: {
  /** The connection to the Stack's Server now. */
  connection?: HostConnection;
  stack: Stack;
  tab: string;
  environments: Environment[];
  crumbs: Crumb[];
  onTab: (tab: string) => void;
  onOpen: (detail: Detail) => void;
  onTerminal: (request: TerminalRequest) => void;
  onPage: (page: string) => void;
  onFindings: (focus: FindingFocus) => void;
  onBackups: (server: string) => void;
  admin?: boolean;
}) {
  const [services, setServices] = useState<Service[] | null>(null),
    [health, setHealth] = useState("unknown"),
    [serviceError, setServiceError] = useState(""),
    // When the services were read from the Server.
    [readAt, setReadAt] = useState(0),
    [source, setSource] = useState<StackSource | null>(null),
    [sourceError, setSourceError] = useState(""),
    // Counted up to read the services again once an action has run.
    [changed, setChanged] = useState(0);
  const environment = environments.find((e) => e.id === stack.environmentId);
  useEffect(() => {
    let live = true,
      read = false;
    const load = () => {
      api<{ services: Service[]; health: string }>(
        `/stacks/${stack.id}/services`,
      )
        .then((r) => {
          if (!live) return;
          read = true;
          setServices(r.services);
          setHealth(r.health);
          setReadAt(Date.now());
          setServiceError("");
        })
        .catch((e) => {
          if (!live) return;
          setServiceError(message(e));
          if (read) return;
          // Never read on this page: show what Core last knew.
          apiRead<Container[]>(
            `/environments/${stack.environmentId}/containers`,
          )
            .then(({ data, headers }) => {
              if (!live || read) return;
              const now = Date.now(),
                known = lastKnown(data, stack.name);
              setServices(known.services);
              setHealth(known.health);
              setReadAt(stateInfo(headers, now)?.at ?? now);
            })
            .catch(() => {});
        });
      api<StackSource>(`/stacks/${stack.id}/source`)
        .then((s) => live && (setSource(s), setSourceError("")))
        .catch((e) => live && setSourceError(message(e)));
    };
    load();
    const stopTimer = poll(load, 15000);
    return () => {
      live = false;
      stopTimer();
    };
  }, [stack.id, stack.version, changed]);

  const declared = stack.services ?? [];
  const instances = services?.flatMap((s) => s.containers) ?? [];
  const running = instances.filter((c) => c.State === "running").length;
  const nameOf = (c: Container) =>
    c.Names[0]?.replace(/^\//, "") || c.Id.slice(0, 12);
  const git = stack.configuration.source === "git";
  const blocked = blockedReason(connection);
  const tabs = [
    { id: "overview", label: "Overview" },
    ...(git ? [{ id: "info", label: "Info" }] : []),
    { id: "configuration", label: "Configuration" },
    { id: "software", label: "Software" },
    { id: "logs", label: "Logs" },
    { id: "observe", label: "Observe" },
    { id: "cost", label: "Cost" },
  ];
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={crumbs}
        title={stack.name}
        kind={sourceLabel(source) || "Compose Stack"}
        meta={
          <>
            {declared.length} service{declared.length === 1 ? "" : "s"} on{" "}
            {environment?.name ?? "an unknown environment"} ·{" "}
            <HostState connection={connection} readAt={readAt}>
              <Status tone={healthTone[health] ?? "unknown"}>
                {health === "unknown"
                  ? "Health unknown"
                  : health[0].toUpperCase() + health.slice(1)}
              </Status>
            </HostState>{" "}
            · version {stack.version} saved <Ago at={stack.updated} />
            <FrozenChip stacks={[stack.id]} />
            {(stack.configuration.links ?? []).length > 0 && (
              <span className="stack-header-links">
                {(stack.configuration.links ?? []).map((l) => (
                  <a key={l.url} href={l.url} target="_blank" rel="noreferrer">
                    {l.label || l.url.replace(/^https?:\/\//, "")}
                    <ExternalLink size={13} aria-hidden="true" />
                  </a>
                ))}
              </span>
            )}
          </>
        }
        actions={
          <>
            <button
              type="button"
              className="primary"
              disabled={!!blocked}
              aria-describedby={blocked ? "stack-blocked" : undefined}
              onClick={() => onTab("configuration")}
            >
              <Settings2 size={17} aria-hidden="true" />
              Review and Deploy
            </button>
            {blocked && <small id="stack-blocked">{blocked}</small>}
          </>
        }
      />
      {/* Configuration has the same buttons in the editor's own bar. */}
      {admin && tab !== "configuration" && (
        <StackControls
          stack={stack}
          server={environment?.name ?? ""}
          services={serviceError ? [] : (services ?? [])}
          blocked={blocked}
          onChanged={() => setChanged((n) => n + 1)}
        />
      )}
      <MetricStrip
        label={`${stack.name} summary`}
        items={[
          {
            label: "Services",
            value: String(declared.length),
            detail: services
              ? `${services.filter((s) => s.ignored).length} ignored for health`
              : "Declared in the definition",
          },
          {
            label: "Instances",
            value: services ? String(instances.length) : "Unknown",
            detail: services
              ? `${running} running`
              : serviceError
                ? "Engine unreachable"
                : "Loading",
          },
          {
            label: "Source",
            value: source
              ? source.owner
                ? source.owner.name
                : source.git
                  ? source.git.repository || "Git"
                  : source.mode === "host"
                    ? "Host files"
                    : "WeManageIt"
              : "…",
            detail: source?.owner
              ? source.owner.drift
                ? "Changed here since the last sync"
                : source.owner.gitOnly
                  ? "Git-only: change it in Git"
                  : "Matches the last sync"
              : source?.git
                ? !source.git.deployed
                  ? "Not deployed yet"
                  : source.git.latest &&
                      source.git.latest !== source.git.deployed
                    ? `${short(source.git.latest)} available`
                    : `At ${short(source.git.deployed)}`
                : source
                  ? `${source.files.length} file${source.files.length === 1 ? "" : "s"}`
                  : "Loading",
          },
          {
            label: "Version",
            value: `v${stack.version}`,
            detail: <Ago at={stack.updated} prefix="saved " />,
          },
        ]}
      />
      {git && tab !== "info" && <DriftNotice stack={stack} />}
      <Tabs
        label={`${stack.name} sections`}
        tabs={tabs}
        active={tab}
        onChange={onTab}
      >
        {tab === "overview" && (
          <>
            <div className="workspace-columns">
              <Panel
                title="Services"
                flush
                meta={
                  services
                    ? `${instances.length} instance${instances.length === 1 ? "" : "s"}`
                    : undefined
                }
              >
                {serviceError && (
                  <p className="panel-note" role="alert">
                    <Status tone="unknown">
                      {services ? (
                        <>
                          Last known state, <Ago at={readAt} prefix="read " />:{" "}
                          {serviceError}
                        </>
                      ) : (
                        <>Running state unavailable: {serviceError}</>
                      )}
                    </Status>
                  </p>
                )}
                <div
                  className="table-scroll"
                  tabIndex={0}
                  aria-label="Services"
                >
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Service / Container</th>
                        <th scope="col">Image</th>
                        <th scope="col">State</th>
                      </tr>
                    </thead>
                    <tbody>
                      {declared.map((d) => {
                        const live = services?.find((s) => s.name === d.name);
                        const list = live?.containers ?? [];
                        return (
                          <tr key={d.name}>
                            <th scope="row">
                              {d.name}
                              {live?.ignored && (
                                <small className="row-detail">
                                  Ignored for Stack health
                                </small>
                              )}
                              {list.map((c) => (
                                <button
                                  key={c.Id}
                                  type="button"
                                  className="row-link instance-link"
                                  onClick={() =>
                                    onOpen({
                                      kind: "container",
                                      environment: stack.environmentId,
                                      container: nameOf(c),
                                      tab: "overview",
                                    })
                                  }
                                >
                                  {nameOf(c)}
                                </button>
                              ))}
                            </th>
                            <td className="mono-cell">
                              {d.build
                                ? "Built from source"
                                : d.image || list[0]?.Image || "—"}
                            </td>
                            <td>
                              {!services ? (
                                <Status tone="unknown">Unknown</Status>
                              ) : list.length === 0 ? (
                                <Status tone="neutral">No container</Status>
                              ) : (
                                list.map((c) => (
                                  <div key={c.Id}>
                                    <Status
                                      tone={
                                        c.State === "running"
                                          ? c.Status.includes("unhealthy")
                                            ? "warn"
                                            : "good"
                                          : c.State === "exited"
                                            ? "neutral"
                                            : "warn"
                                      }
                                    >
                                      {c.Status || c.State}
                                    </Status>
                                  </div>
                                ))
                              )}
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              </Panel>
              <Panel title="Deployment Source">
                {sourceError ? (
                  <Status tone="unknown">
                    Source unavailable: {sourceError}
                  </Status>
                ) : !source ? (
                  <LoadingPlaceholder label="Loading…" />
                ) : source.owner ? (
                  <>
                    <Facts
                      items={[
                        [
                          source.owner.kind === "sync"
                            ? "Resource sync"
                            : "Git repository",
                          source.owner.name,
                        ],
                        ["Repository", source.owner.repository],
                        ["Branch", source.owner.branch],
                        [
                          "Path",
                          <code key="p">
                            {source.owner.path || "repository root"}
                          </code>,
                        ],
                        [
                          "Applied commit",
                          source.owner.appliedCommit ? (
                            <code key="c">
                              {source.owner.appliedCommit.slice(0, 12)}
                            </code>
                          ) : undefined,
                        ],
                        [
                          "Applied",
                          source.owner.appliedAt ? (
                            <Ago key="a" at={source.owner.appliedAt} />
                          ) : undefined,
                        ],
                      ]}
                    />
                    <p className="panel-text">
                      {source.owner.drift ? (
                        <Status tone="warn">
                          The saved definition was changed in WeManageIt after
                          the sync applied it. The next sync will replace it
                          with Git.
                        </Status>
                      ) : (
                        <Status tone="good">
                          No configuration drift from the last sync
                        </Status>
                      )}
                    </p>
                    <p className="panel-text">
                      {source.owner.gitOnly
                        ? "Git-only: manual saves are refused. Change the Compose file in Git; the sync deploys it."
                        : "Changes made here are overwritten by the next sync. Prefer a reviewed change in Git."}
                    </p>
                    <button
                      type="button"
                      onClick={() =>
                        onPage(
                          source.owner!.kind === "sync"
                            ? "Resource syncs"
                            : "Git repositories",
                        )
                      }
                    >
                      Open{" "}
                      {source.owner.kind === "sync"
                        ? "the Resource Sync"
                        : "the Repository"}
                      <ExternalLink size={14} aria-hidden="true" />
                    </button>
                  </>
                ) : source.git ? (
                  <>
                    <Facts
                      items={[
                        ["Repository", source.git.repository],
                        [
                          "Branch",
                          source.git.pinned
                            ? `Pinned to ${short(source.git.pinned)}`
                            : source.git.branch,
                        ],
                        [
                          "Run directory",
                          <code key="d">
                            {source.git.runDirectory || "repository root"}
                          </code>,
                        ],
                        ["Files", source.files.join(", ")],
                        [
                          "Deployed commit",
                          source.git.deployed ? (
                            <code key="c">{short(source.git.deployed)}</code>
                          ) : (
                            "Not deployed yet"
                          ),
                        ],
                        [
                          "Latest fetched",
                          source.git.latest &&
                          source.git.latest !== source.git.deployed ? (
                            <code key="l">{short(source.git.latest)}</code>
                          ) : undefined,
                        ],
                      ]}
                    />
                    <HelpTip doc="infrastructure" className="panel-text">
                      Each deploy fetches the commit with its files and runs
                      Compose in a project directory on the Server. Change the
                      repository and file paths under Configuration.
                    </HelpTip>
                  </>
                ) : (
                  <>
                    <Facts
                      items={[
                        [
                          "Source",
                          source.mode === "host"
                            ? "Compose files on the Server"
                            : "Edited in WeManageIt",
                        ],
                        [
                          "Files",
                          source.mode === "host"
                            ? source.hostFiles.join(", ")
                            : source.files.join(", "),
                        ],
                        ["Version", `v${source.version}`],
                      ]}
                    />
                    <HelpTip doc="infrastructure" className="panel-text">
                      Edits are validated before saving and deploy only when you
                      choose Deploy. Each save keeps a new version.
                    </HelpTip>
                  </>
                )}
              </Panel>
            </div>
            <RunbooksPanel
              query={"stack=" + stack.id}
              subject={{ kind: "stack", id: stack.id }}
            />
            <Panel title="Operational Context">
              <ul className="context-links">
                <li>
                  <button
                    type="button"
                    className="row-link"
                    onClick={() => onBackups(environment?.name ?? "")}
                  >
                    Backup Policies
                  </button>
                  <span>
                    Recovery points for {environment?.name ?? "this Server"},
                    where this Stack's volumes and databases are protected
                  </span>
                </li>
                <li>
                  <button
                    type="button"
                    className="row-link"
                    onClick={() =>
                      onFindings({
                        environment: stack.environmentId,
                        images: [
                          ...new Set([
                            ...declared.map((d) => d.image).filter(Boolean),
                            ...instances.map((c) => c.Image),
                          ]),
                        ],
                        label: `Stack ${stack.name}`,
                      })
                    }
                  >
                    Vulnerabilities
                  </button>
                  <span>
                    Findings whose image or package matches {stack.name}, on its
                    Server
                  </span>
                </li>
                <li>
                  <button
                    type="button"
                    className="row-link"
                    onClick={() => onPage("Executions")}
                  >
                    Deployment History
                  </button>
                  <span>Validation and deploy runs, with their output</span>
                </li>
              </ul>
            </Panel>
          </>
        )}
        {tab === "info" && git && <GitInfo stack={stack} />}
        {tab === "configuration" && (
          <div className="scoped-module">
            <Stacks
              environments={environments}
              onTerminal={onTerminal}
              only={stack.id}
              blocked={blocked}
            />
          </div>
        )}
        {tab === "software" && (
          <SoftwareTab
            kind="stack"
            id={stack.id}
            serverId={stack.environmentId}
            name={stack.name}
            admin={admin}
          />
        )}
        {tab === "logs" && (
          <Panel
            title="Logs"
            meta={`All services of ${stack.name}`}
            action={
              <a
                className="button ox-explore-link"
                href={exploreFor(
                  { environment: stack.environmentId, stack: stack.name },
                  "logs",
                )}
              >
                <Compass size={15} aria-hidden="true" />
                Open in Explore
              </a>
            }
          >
            <LogViewer
              title={`${stack.name} Logs`}
              path={`/stacks/${stack.id}/logs`}
              services={declared.map((s) => s.name)}
            />
          </Panel>
        )}
        {tab === "observe" && (
          <ObserveTab
            object={{ environment: stack.environmentId, stack: stack.name }}
            name={stack.name}
            kind="Stack"
          />
        )}
        {tab === "cost" && <StackCostTab id={stack.id} />}
      </Tabs>
    </div>
  );
}
