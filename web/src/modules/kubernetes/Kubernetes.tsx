import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import type { Detail } from "../../lib/workspaces";
import { Empty } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  bytes,
} from "../../components/workspace";
import { Protection } from "./Protection";

type Overview = {
  version: string;
  platform: string;
  nodes: {
    name: string;
    ready: boolean;
    roles: string[];
    kubeletVersion: string;
    osImage: string;
    architecture: string;
    runtime: string;
    cpus: number;
    memory: number;
  }[];
  namespaces: string[];
  pods: Record<string, number>;
  podTotal: number;
  truncated: boolean;
  snapshotAt: string | null;
};

export type KubeWorkload = {
  kind: "Deployment" | "StatefulSet" | "DaemonSet";
  name: string;
  namespace: string;
  desired: number;
  ready: number;
  updated: number;
  available: number;
  revision?: string;
  images: string[];
  selector: Record<string, string>;
  manager?: string;
  created: string;
  problems: string[];
};
export type KubePodRow = {
  name: string;
  phase: string;
  ready: string;
  restarts: number;
  node: string;
  owner?: string;
  reason?: string;
  created: string;
};
type Namespace = {
  name: string;
  workloads: KubeWorkload[];
  pods: KubePodRow[];
  services: {
    name: string;
    type: string;
    ports: string[];
    selector?: Record<string, string>;
  }[];
  ingresses: { name: string; hosts: string[]; class?: string }[];
  claims: {
    name: string;
    phase: string;
    capacity?: string;
    storageClass?: string;
  }[];
  readAt: string;
};

export const podTone = (p: KubePodRow) =>
  p.reason
    ? "bad"
    : p.phase === "Running"
      ? p.ready.startsWith("0/")
        ? "warn"
        : "good"
      : p.phase === "Succeeded"
        ? "neutral"
        : "warn";

export function rollout(w: KubeWorkload) {
  if (w.problems.length)
    return { tone: "bad" as const, text: "Rollout failing" };
  if (w.desired === 0)
    return { tone: "neutral" as const, text: "Scaled to zero" };
  if (w.ready === w.desired && w.updated >= w.desired)
    return { tone: "good" as const, text: `${w.ready}/${w.desired} ready` };
  if (w.updated < w.desired)
    return {
      tone: "warn" as const,
      text: `Rolling out · ${w.updated}/${w.desired} updated`,
    };
  return { tone: "warn" as const, text: `${w.ready}/${w.desired} ready` };
}

// Kubernetes keeps its own hierarchy: cluster, namespace, workload, pod,
// container. Nothing here borrows Compose terms.
export default function Kubernetes({
  clusters,
  selected,
  onSelect,
  onOpen,
}: {
  clusters: Environment[];
  selected: string;
  onSelect: (id: string) => void;
  onOpen: (detail: Detail) => void;
}) {
  const current = clusters.find((c) => c.id === selected) ?? clusters[0];
  const [overview, setOverview] = useState<Overview | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false),
    [checked, setChecked] = useState<number>(),
    [tab, setTab] = useState("overview"),
    [namespace, setNamespace] = useState(""),
    [inventory, setInventory] = useState<Namespace | null>(null),
    [nsError, setNsError] = useState("");
  async function load() {
    if (!current) return;
    setLoading(true);
    try {
      const o = await api<Overview>(`/environments/${current.id}/kubernetes`);
      setOverview(o);
      setChecked(Date.now());
      setError("");
      setNamespace((n) =>
        n && o.namespaces.includes(n)
          ? n
          : (o.namespaces.find((x) => x === "default") ??
            o.namespaces[0] ??
            ""),
      );
    } catch (e) {
      setOverview(null);
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
  }, [current?.id]);
  useEffect(() => {
    if (!current || !namespace || tab !== "workloads") return;
    setInventory(null);
    api<Namespace>(
      `/environments/${current.id}/kubernetes/namespaces/${namespace}`,
    )
      .then((n) => {
        setInventory(n);
        setNsError("");
      })
      .catch((e) => setNsError(message(e)));
  }, [current?.id, namespace, tab]);

  if (!current)
    return (
      <Empty title="No clusters connected">
        Connect a cluster from Environments with its API address and a token, by
        importing a kubeconfig, or by running the WeManageIt agent inside the
        cluster.
      </Empty>
    );
  const ready = overview?.nodes.filter((n) => n.ready).length ?? 0;
  const agent = current.endpoint.startsWith("agent://");
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[
          { label: "Infrastructure" },
          { label: "Kubernetes" },
          { label: current.name },
        ]}
        title={current.name}
        kind={agent ? "Kubernetes · agent" : "Kubernetes"}
        meta={
          <>
            {current.tags.length ? current.tags.join(" · ") + " · " : ""}
            {error ? (
              <Status tone="bad">API unreachable</Status>
            ) : overview ? (
              <Status tone="good">API reachable</Status>
            ) : (
              <Status tone="unknown">Checking</Status>
            )}
            {checked && (
              <>
                {" · "}
                <Ago at={checked} prefix="read " />
              </>
            )}
          </>
        }
        actions={
          <>
            {clusters.length > 1 && (
              <select
                aria-label="Cluster"
                value={current.id}
                onChange={(e) => onSelect(e.target.value)}
              >
                {clusters.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
            )}
            <button
              type="button"
              onClick={() => void load()}
              disabled={loading}
            >
              <RefreshCw size={17} aria-hidden="true" />
              Refresh
            </button>
          </>
        }
      />
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      {overview?.snapshotAt && (
        <p className="notice" role="status">
          This cluster's agent is asleep. Showing its snapshot from{" "}
          {new Date(overview.snapshotAt).toLocaleString()}.
        </p>
      )}
      {overview && (
        <MetricStrip
          label="Cluster summary"
          items={[
            {
              label: "Version",
              value: overview.version,
              detail: overview.platform,
            },
            {
              label: "Nodes ready",
              value: `${ready} / ${overview.nodes.length}`,
              detail:
                ready < overview.nodes.length
                  ? `${overview.nodes.length - ready} not ready`
                  : "All schedulable nodes ready",
            },
            { label: "Namespaces", value: String(overview.namespaces.length) },
            {
              label: "Pods",
              value: overview.podTotal + (overview.truncated ? "+" : ""),
              detail:
                Object.entries(overview.pods)
                  .sort((a, b) => b[1] - a[1])
                  .map(([phase, n]) => `${n} ${phase.toLowerCase()}`)
                  .join(" · ") || "None",
            },
          ]}
        />
      )}
      <Tabs
        label={`${current.name} sections`}
        tabs={[
          { id: "overview", label: "Nodes" },
          { id: "workloads", label: "Workloads" },
          { id: "protection", label: "Volume protection" },
        ]}
        active={tab}
        onChange={setTab}
      >
        {tab === "overview" && overview && (
          <>
            <Panel title="Nodes" flush meta={`${overview.nodes.length} total`}>
              <div className="table-scroll" tabIndex={0} aria-label="Nodes">
                <table aria-label="Nodes">
                  <thead>
                    <tr>
                      <th scope="col">Node</th>
                      <th scope="col">Status</th>
                      <th scope="col">Roles</th>
                      <th scope="col">Kubelet</th>
                      <th scope="col">Capacity</th>
                    </tr>
                  </thead>
                  <tbody>
                    {overview.nodes.map((n) => (
                      <tr key={n.name}>
                        <th scope="row">
                          {n.name}
                          <small className="row-detail">
                            {[n.osImage, n.architecture, n.runtime]
                              .filter(Boolean)
                              .join(" · ")}
                          </small>
                        </th>
                        <td>
                          <Status tone={n.ready ? "good" : "bad"}>
                            {n.ready ? "Ready" : "Not ready"}
                          </Status>
                        </td>
                        <td>{n.roles.join(", ") || "—"}</td>
                        <td className="mono-cell">{n.kubeletVersion}</td>
                        <td>
                          {n.cpus} CPU · {bytes(n.memory)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Panel>
            <Panel title="Namespaces" meta="Open one to see its workloads">
              <ul className="chip-list">
                {overview.namespaces.map((n) => (
                  <li key={n}>
                    <button
                      type="button"
                      onClick={() => {
                        setNamespace(n);
                        setTab("workloads");
                      }}
                    >
                      {n}
                    </button>
                  </li>
                ))}
              </ul>
            </Panel>
          </>
        )}
        {tab === "workloads" && overview && (
          <>
            <div className="toolbar">
              <label className="inline-field">
                Namespace
                <select
                  value={namespace}
                  onChange={(e) => setNamespace(e.target.value)}
                >
                  {overview.namespaces.map((n) => (
                    <option key={n}>{n}</option>
                  ))}
                </select>
              </label>
              {inventory && (
                <span className="muted">
                  <Ago at={inventory.readAt} prefix="read " />
                </span>
              )}
            </div>
            {nsError && (
              <p className="inline-error" role="alert">
                {nsError}
              </p>
            )}
            {!inventory && !nsError && (
              <p className="panel-note">Reading {namespace}…</p>
            )}
            {inventory && (
              <>
                <Panel
                  title="Workloads"
                  flush
                  meta={`${inventory.workloads.length} in ${namespace}`}
                >
                  {inventory.workloads.length === 0 ? (
                    <p className="panel-note">
                      No Deployments, StatefulSets or DaemonSets in this
                      namespace.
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
                            <th scope="col">Rollout</th>
                            <th scope="col">Revision</th>
                            <th scope="col">Images</th>
                            <th scope="col">Managed by</th>
                          </tr>
                        </thead>
                        <tbody>
                          {inventory.workloads.map((w) => {
                            const r = rollout(w);
                            return (
                              <tr key={w.kind + w.name}>
                                <th scope="row">
                                  <button
                                    type="button"
                                    className="row-link"
                                    onClick={() =>
                                      onOpen({
                                        kind: "workload",
                                        environment: current.id,
                                        namespace,
                                        workloadKind: w.kind,
                                        name: w.name,
                                        tab: "overview",
                                      })
                                    }
                                  >
                                    {w.name}
                                  </button>
                                  <small className="row-detail">{w.kind}</small>
                                </th>
                                <td>
                                  <Status tone={r.tone}>{r.text}</Status>
                                </td>
                                <td>{w.revision || "—"}</td>
                                <td className="mono-cell">
                                  {w.images.join(", ")}
                                </td>
                                <td>{w.manager || "Applied directly"}</td>
                              </tr>
                            );
                          })}
                        </tbody>
                      </table>
                    </div>
                  )}
                </Panel>
                <PodTable
                  pods={inventory.pods}
                  onOpen={(pod) =>
                    onOpen({
                      kind: "pod",
                      environment: current.id,
                      namespace,
                      pod,
                      tab: "overview",
                    })
                  }
                />
                <div className="workspace-columns">
                  <Panel title="Services and ingress">
                    <Facts
                      items={[
                        ...inventory.services.map(
                          (s) =>
                            [
                              s.name,
                              `${s.type} · ${s.ports.join(", ") || "no ports"}`,
                            ] as [string, string],
                        ),
                        ...inventory.ingresses.map(
                          (i) =>
                            [
                              `Ingress ${i.name}`,
                              i.hosts.join(", ") || "No hosts",
                            ] as [string, string],
                        ),
                      ]}
                    />
                    {inventory.services.length + inventory.ingresses.length ===
                      0 && (
                      <p className="panel-text">No services or ingresses.</p>
                    )}
                  </Panel>
                  <Panel title="Volume claims">
                    {inventory.claims.length === 0 ? (
                      <p className="panel-text">
                        No persistent volume claims, or the cluster role cannot
                        list them.
                      </p>
                    ) : (
                      <Facts
                        items={inventory.claims.map(
                          (c) =>
                            [
                              c.name,
                              [c.phase, c.capacity, c.storageClass]
                                .filter(Boolean)
                                .join(" · "),
                            ] as [string, string],
                        )}
                      />
                    )}
                  </Panel>
                </div>
              </>
            )}
          </>
        )}
        {tab === "protection" && overview && (
          <Protection
            cluster={current.id}
            namespaces={overview.namespaces}
            direct={!agent}
          />
        )}
      </Tabs>
    </div>
  );
}

export function PodTable({
  pods,
  onOpen,
  title = "Pods",
}: {
  pods: KubePodRow[];
  onOpen: (pod: string) => void;
  title?: string;
}) {
  return (
    <Panel title={title} flush meta={`${pods.length}`}>
      {pods.length === 0 ? (
        <p className="panel-note">No pods.</p>
      ) : (
        <div className="table-scroll" tabIndex={0} aria-label={title}>
          <table>
            <thead>
              <tr>
                <th scope="col">Pod</th>
                <th scope="col">State</th>
                <th scope="col">Ready</th>
                <th scope="col">Restarts</th>
                <th scope="col">Node</th>
              </tr>
            </thead>
            <tbody>
              {pods.map((p) => (
                <tr key={p.name}>
                  <th scope="row">
                    <button
                      type="button"
                      className="row-link"
                      onClick={() => onOpen(p.name)}
                    >
                      {p.name}
                    </button>
                    {p.owner && <small className="row-detail">{p.owner}</small>}
                  </th>
                  <td>
                    <Status tone={podTone(p)}>{p.reason || p.phase}</Status>
                  </td>
                  <td>{p.ready}</td>
                  <td>{p.restarts}</td>
                  <td>{p.node || "Unscheduled"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}
