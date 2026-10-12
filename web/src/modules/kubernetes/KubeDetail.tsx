import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import {
  allows,
  api,
  message,
  type Environment,
  type Settings,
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
  type Crumb,
} from "../../components/workspace";
import LogViewer from "../containers/LogViewer";
import {
  PodTable,
  rollout,
  podTone,
  type KubePodRow,
  type KubeWorkload,
} from "./Kubernetes";

type Event = {
  type: string;
  reason: string;
  message: string;
  count: number;
  last: string;
};

function Events({ events }: { events: Event[] }) {
  return (
    <Panel
      title="Events"
      flush
      meta={events.length ? "Newest first" : undefined}
    >
      {events.length === 0 ? (
        <p className="panel-note">
          No recent events. Kubernetes keeps events for about an hour.
        </p>
      ) : (
        <ul className="attention-list">
          {events.map((e, i) => (
            <li key={i}>
              <span />
              <div>
                <strong>{e.reason}</strong>
                <span>{e.message}</span>
                <small>
                  <Status tone={e.type === "Warning" ? "warn" : "neutral"}>
                    {e.type}
                  </Status>
                  {e.count > 1 && `${e.count} times · `}
                  <Ago at={e.last} />
                </small>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

export function WorkloadWorkspace({
  environment,
  namespace,
  kind,
  name,
  crumbs,
  onOpen,
}: {
  environment: Environment;
  namespace: string;
  kind: string;
  name: string;
  crumbs: Crumb[];
  onOpen: (d: Detail) => void;
}) {
  const [data, setData] = useState<{
      workload: KubeWorkload;
      pods: KubePodRow[];
      events: Event[];
    } | null>(null),
    [error, setError] = useState(""),
    [at, setAt] = useState<number>();
  const load = () =>
    api<{ workload: KubeWorkload; pods: KubePodRow[]; events: Event[] }>(
      `/environments/${environment.id}/kubernetes/namespaces/${namespace}/workloads/${kind}/${encodeURIComponent(name)}`,
    )
      .then((d) => {
        setData(d);
        setAt(Date.now());
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    const t = setInterval(load, 15000);
    return () => clearInterval(t);
  }, [environment.id, namespace, kind, name]);
  const w = data?.workload;
  const r = w ? rollout(w) : null;
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={crumbs}
        title={name}
        kind={kind}
        meta={
          <>
            Namespace {namespace} on {environment.name}
            {r && (
              <>
                {" · "}
                <Status tone={r.tone}>{r.text}</Status>
              </>
            )}
            {at && (
              <>
                {" · "}
                <Ago at={at} prefix="read " />
              </>
            )}
          </>
        }
        actions={
          <button type="button" onClick={() => void load()}>
            <RefreshCw size={17} aria-hidden="true" />
            Refresh
          </button>
        }
      />
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      {w && (
        <>
          <MetricStrip
            label={`${name} rollout`}
            items={[
              { label: "Desired", value: String(w.desired) },
              {
                label: "Ready",
                value: String(w.ready),
                detail: `${w.available} available`,
              },
              {
                label: "Updated",
                value: String(w.updated),
                detail: "Running the current template",
              },
              { label: "Revision", value: w.revision || "—" },
            ]}
          />
          {w.manager && (
            <p className="notice" role="note">
              Managed by {w.manager}. Change its manifest there; edits made
              directly in the cluster are reverted by the controller or drift
              from its source.
            </p>
          )}
          {w.problems.map((p) => (
            <p className="inline-error" role="alert" key={p}>
              {p}
            </p>
          ))}
          <div className="workspace-columns">
            <PodTable
              title="Pods"
              pods={data!.pods}
              onOpen={(pod) =>
                onOpen({
                  kind: "pod",
                  environment: environment.id,
                  namespace,
                  pod,
                  tab: "overview",
                })
              }
            />
            <Panel title="Template">
              <Facts
                items={[
                  ["Images", <code key="i">{w.images.join(", ")}</code>],
                  [
                    "Selector",
                    <code key="s">
                      {Object.entries(w.selector)
                        .map(([k, v]) => `${k}=${v}`)
                        .join(", ") || "—"}
                    </code>,
                  ],
                  ["Created", <Ago key="c" at={w.created} />],
                ]}
              />
            </Panel>
          </div>
          <Events events={data!.events} />
        </>
      )}
    </div>
  );
}

type Pod = KubePodRow & {
  namespace: string;
  ip?: string;
  qos?: string;
  conditions: {
    type: string;
    status: string;
    reason?: string;
    message?: string;
  }[];
  containers: {
    name: string;
    image: string;
    imageId: string;
    ready: boolean;
    restartCount: number;
    state: string;
    reason?: string;
    lastState?: string;
    lastReason?: string;
    lastExitCode?: number;
    requests: Record<string, string>;
    limits: Record<string, string>;
    init: boolean;
  }[];
  events: Event[];
};

export function PodWorkspace({
  environment,
  namespace,
  pod,
  tab,
  user,
  settings,
  crumbs,
  onTab,
}: {
  environment: Environment;
  namespace: string;
  pod: string;
  tab: string;
  user: User;
  settings: Settings;
  crumbs: Crumb[];
  onTab: (tab: string) => void;
}) {
  const [data, setData] = useState<Pod | null>(null),
    [error, setError] = useState(""),
    [container, setContainer] = useState(""),
    [previous, setPrevious] = useState(false);
  const canLogs = allows(user.role, settings.logsRole ?? "operator");
  const base = `/environments/${environment.id}/kubernetes/namespaces/${namespace}/pods/${encodeURIComponent(pod)}`;
  const load = () =>
    api<Pod>(base)
      .then((p) => {
        setData(p);
        setError("");
        setContainer(
          (c) =>
            c ||
            p.containers.find((x) => !x.init)?.name ||
            p.containers[0]?.name ||
            "",
        );
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    const t = setInterval(load, 15000);
    return () => clearInterval(t);
  }, [base]);
  const selected = data?.containers.find((c) => c.name === container);
  const tabs = [
    { id: "overview", label: "Overview" },
    ...(canLogs ? [{ id: "logs", label: "Logs" }] : []),
  ];
  const active = tabs.some((t) => t.id === tab) ? tab : "overview";
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={crumbs}
        title={pod}
        kind="Pod"
        meta={
          data ? (
            <>
              <Status tone={podTone(data)}>{data.reason || data.phase}</Status>
              {` · ${data.ready} containers ready · node ${data.node || "unscheduled"} · namespace ${namespace}`}
            </>
          ) : (
            `Namespace ${namespace} on ${environment.name}`
          )
        }
      />
      {error && (
        <p className="inline-error" role="alert">
          {error.includes("not found")
            ? `${pod} no longer exists. Pods are replaced on every rollout; open its workload to see the current ones.`
            : error}
        </p>
      )}
      {data && (
        <Tabs
          label={`${pod} sections`}
          tabs={tabs}
          active={active}
          onChange={onTab}
        >
          {active === "overview" && (
            <>
              <MetricStrip
                label={`${pod} summary`}
                items={[
                  { label: "Restarts", value: String(data.restarts) },
                  { label: "QoS class", value: data.qos || "—" },
                  { label: "Pod IP", value: data.ip || "None yet" },
                  { label: "Created", value: <Ago at={data.created} /> },
                ]}
              />
              <Panel title="Containers" flush>
                <div
                  className="table-scroll"
                  tabIndex={0}
                  aria-label="Containers"
                >
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Container</th>
                        <th scope="col">State</th>
                        <th scope="col">Restarts</th>
                        <th scope="col">Last exit</th>
                        <th scope="col">Requests / limits</th>
                      </tr>
                    </thead>
                    <tbody>
                      {data.containers.map((c) => (
                        <tr key={c.name}>
                          <th scope="row">
                            {c.name}
                            {c.init && (
                              <small className="row-detail">
                                Init container
                              </small>
                            )}
                            <small className="row-detail mono-cell">
                              {c.image}
                            </small>
                            {c.imageId && (
                              <small
                                className="row-detail mono-cell"
                                title={c.imageId}
                              >
                                {c.imageId.split("@").pop()?.slice(0, 19)}
                              </small>
                            )}
                          </th>
                          <td>
                            <Status
                              tone={
                                c.state === "running"
                                  ? c.ready
                                    ? "good"
                                    : "warn"
                                  : c.state === "waiting"
                                    ? "bad"
                                    : "neutral"
                              }
                            >
                              {c.reason || c.state || "Unknown"}
                            </Status>
                          </td>
                          <td>{c.restartCount}</td>
                          <td>
                            {c.lastState
                              ? `${c.lastReason || c.lastState}${c.lastExitCode !== undefined ? `, exit ${c.lastExitCode}` : ""}`
                              : "—"}
                          </td>
                          <td>
                            {Object.entries(c.requests)
                              .map(([k, v]) => `${k} ${v}`)
                              .join(", ") || "No requests"}
                            {" / "}
                            {Object.entries(c.limits)
                              .map(([k, v]) => `${k} ${v}`)
                              .join(", ") || "no limits"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </Panel>
              <div className="workspace-columns">
                <Events events={data.events} />
                <Panel title="Conditions">
                  <Facts
                    items={data.conditions.map(
                      (c) =>
                        [
                          c.type,
                          c.status === "True"
                            ? "Yes"
                            : c.reason
                              ? `No · ${c.reason}`
                              : "No",
                        ] as [string, string],
                    )}
                  />
                </Panel>
              </div>
            </>
          )}
          {active === "logs" && canLogs && (
            <Panel
              title="Logs"
              meta={`${namespace} / ${pod} / ${container}${previous ? " · previous instance" : ""}`}
            >
              <div className="toolbar">
                <label className="inline-field">
                  Container
                  <select
                    value={container}
                    onChange={(e) => setContainer(e.target.value)}
                  >
                    {data.containers.map((c) => (
                      <option key={c.name} value={c.name}>
                        {c.name}
                        {c.init ? " (init)" : ""}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={previous}
                    disabled={!selected?.restartCount}
                    onChange={(e) => setPrevious(e.target.checked)}
                  />
                  Previous instance
                  {!selected?.restartCount && " (none: no restarts)"}
                </label>
              </div>
              {container && (
                <LogViewer
                  key={container + previous}
                  title={`${pod} ${container} logs`}
                  streams={false}
                  path={`${base}/logs?container=${encodeURIComponent(container)}${previous ? "&previous=true" : ""}`}
                />
              )}
            </Panel>
          )}
        </Tabs>
      )}
    </div>
  );
}
