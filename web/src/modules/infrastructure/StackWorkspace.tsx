import { useEffect, useState } from "react";
import { ExternalLink, Settings2 } from "lucide-react";
import {
  api,
  message,
  type Container,
  type Environment,
  type Stack,
  type TerminalRequest,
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
  type Crumb,
  type Tone,
} from "../../components/workspace";
import Stacks from "../stacks/Stacks";
import LogViewer from "../containers/LogViewer";
import type { FindingFocus } from "../vulnerabilities/Vulnerabilities";

type Service = {
  name: string;
  state: string;
  ignored: boolean;
  containers: Container[];
};
export type StackSource = {
  mode: "editor" | "host";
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
};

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
  onBackups,
}: {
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
}) {
  const [services, setServices] = useState<Service[] | null>(null),
    [health, setHealth] = useState("unknown"),
    [serviceError, setServiceError] = useState(""),
    [source, setSource] = useState<StackSource | null>(null),
    [sourceError, setSourceError] = useState("");
  const environment = environments.find((e) => e.id === stack.environmentId);
  useEffect(() => {
    let live = true;
    const load = () => {
      api<{ services: Service[]; health: string }>(
        `/stacks/${stack.id}/services`,
      )
        .then(
          (r) =>
            live &&
            (setServices(r.services), setHealth(r.health), setServiceError("")),
        )
        .catch((e) => live && setServiceError(message(e)));
      api<StackSource>(`/stacks/${stack.id}/source`)
        .then((s) => live && (setSource(s), setSourceError("")))
        .catch((e) => live && setSourceError(message(e)));
    };
    load();
    const timer = setInterval(load, 15000);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [stack.id, stack.version]);

  const declared = stack.services ?? [];
  const instances = services?.flatMap((s) => s.containers) ?? [];
  const running = instances.filter((c) => c.State === "running").length;
  const nameOf = (c: Container) =>
    c.Names[0]?.replace(/^\//, "") || c.Id.slice(0, 12);
  const tabs = [
    { id: "overview", label: "Overview" },
    { id: "configuration", label: "Configuration" },
    { id: "logs", label: "Logs" },
  ];
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={crumbs}
        title={stack.name}
        kind={sourceLabel(source) || "Compose stack"}
        meta={
          <>
            {declared.length} service{declared.length === 1 ? "" : "s"} on{" "}
            {environment?.name ?? "an unknown environment"} ·{" "}
            <Status tone={healthTone[health] ?? "unknown"}>
              {health === "unknown"
                ? "Health unknown"
                : health[0].toUpperCase() + health.slice(1)}
            </Status>{" "}
            · version {stack.version} saved <Ago at={stack.updated} />
          </>
        }
        actions={
          <button
            type="button"
            className="primary"
            onClick={() => onTab("configuration")}
          >
            <Settings2 size={17} aria-hidden="true" />
            Review and deploy
          </button>
        }
      />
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
                      Running state unavailable: {serviceError}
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
                        <th scope="col">Service / container</th>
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
                                  Ignored for stack health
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
              <Panel title="Deployment source">
                {sourceError ? (
                  <Status tone="unknown">
                    Source unavailable: {sourceError}
                  </Status>
                ) : !source ? (
                  <p className="panel-text">Loading…</p>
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
                        ? "Git-only: manual saves are refused. Change the Compose file in Git, review it there, then the sync deploys the reviewed commit."
                        : "Changes made here are overwritten by the next sync. Prefer a reviewed change in Git."}
                    </p>
                    <button
                      type="button"
                      className="text-button"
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
                        ? "the resource sync"
                        : "the repository"}
                      <ExternalLink size={14} aria-hidden="true" />
                    </button>
                  </>
                ) : (
                  <>
                    <Facts
                      items={[
                        [
                          "Source",
                          source.mode === "host"
                            ? "Compose files on the server"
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
                    <p className="panel-text">
                      Edits are validated before saving and deploy only when you
                      choose Deploy. Each save keeps a new version.
                    </p>
                  </>
                )}
              </Panel>
            </div>
            <Panel title="Operational context">
              <ul className="context-links">
                <li>
                  <button
                    type="button"
                    className="row-link"
                    onClick={() => onBackups(environment?.name ?? "")}
                  >
                    Backup policies
                  </button>
                  <span>
                    Recovery points for {environment?.name ?? "this server"},
                    where this stack's volumes and databases are protected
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
                        label: `stack ${stack.name}`,
                      })
                    }
                  >
                    Vulnerabilities
                  </button>
                  <span>
                    Findings whose image or package matches {stack.name}, on its
                    server
                  </span>
                </li>
                <li>
                  <button
                    type="button"
                    className="row-link"
                    onClick={() => onPage("Executions")}
                  >
                    Deployment history
                  </button>
                  <span>Validation and deploy runs, with their output</span>
                </li>
              </ul>
            </Panel>
          </>
        )}
        {tab === "configuration" && (
          <div className="scoped-module">
            <Stacks
              environments={environments}
              onTerminal={onTerminal}
              only={stack.id}
            />
          </div>
        )}
        {tab === "logs" && (
          <Panel title="Logs" meta={`All services of ${stack.name}`}>
            <LogViewer
              title={`${stack.name} logs`}
              path={`/stacks/${stack.id}/logs`}
              services={declared.map((s) => s.name)}
            />
          </Panel>
        )}
      </Tabs>
    </div>
  );
}
