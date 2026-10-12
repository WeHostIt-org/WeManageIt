import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { Badge, Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { Protection } from "./Protection";
import { bytes } from "../containers/Images";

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

export default function Kubernetes({
  clusters,
  selected,
  onSelect,
}: {
  clusters: Environment[];
  selected: string;
  onSelect: (id: string) => void;
}) {
  const current = clusters.find((c) => c.id === selected) ?? clusters[0];
  const [overview, setOverview] = useState<Overview | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false);
  async function load() {
    if (!current) return;
    setLoading(true);
    try {
      setOverview(
        await api<Overview>(`/environments/${current.id}/kubernetes`),
      );
      setError("");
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
  const ready = overview?.nodes.filter((n) => n.ready).length ?? 0;
  return (
    <>
      <SectionTitle
        eyebrow="CLUSTERS"
        title="Kubernetes"
        description="Connected clusters at a glance: version, nodes, namespaces and pods."
      />
      {clusters.length === 0 ? (
        <Empty title="No clusters connected">
          Connect a cluster from Environments with its API address and a token,
          by importing a kubeconfig, or by running the WeManageIt agent inside
          the cluster.
        </Empty>
      ) : (
        <>
          <div className="toolbar">
            <select
              aria-label="Cluster"
              value={current?.id}
              onChange={(e) => onSelect(e.target.value)}
            >
              {clusters.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
            <button
              aria-label="Refresh cluster"
              onClick={() => void load()}
              disabled={loading}
            >
              <RefreshCw size={17} />
            </button>
          </div>
          <ErrorBox error={error} />
          {overview && (
            <>
              {overview.snapshotAt && (
                <p className="notice" role="status">
                  This cluster's agent is asleep. Showing its snapshot from{" "}
                  {new Date(overview.snapshotAt).toLocaleString()}.
                </p>
              )}
              <div className="cluster-facts" aria-label="Cluster summary">
                <div>
                  <span>Version</span>
                  <strong>{overview.version}</strong>
                  <small>{overview.platform}</small>
                </div>
                <div>
                  <span>Nodes ready</span>
                  <strong>
                    {ready} / {overview.nodes.length}
                  </strong>
                </div>
                <div>
                  <span>Namespaces</span>
                  <strong>{overview.namespaces.length}</strong>
                </div>
                <div>
                  <span>Pods</span>
                  <strong>
                    {overview.podTotal}
                    {overview.truncated && "+"}
                  </strong>
                  <small>
                    {Object.entries(overview.pods)
                      .sort((a, b) => b[1] - a[1])
                      .map(([phase, n]) => `${n} ${phase.toLowerCase()}`)
                      .join(" · ")}
                  </small>
                </div>
              </div>
              <div className="table-wrap">
                <table aria-label="Nodes">
                  <thead>
                    <tr>
                      <th>NODE</th>
                      <th>STATUS</th>
                      <th>ROLES</th>
                      <th>VERSION</th>
                      <th>CAPACITY</th>
                    </tr>
                  </thead>
                  <tbody>
                    {overview.nodes.map((n) => (
                      <tr key={n.name}>
                        <td>
                          <strong>{n.name}</strong>
                          <small>
                            {[n.osImage, n.architecture, n.runtime]
                              .filter(Boolean)
                              .join(" · ")}
                          </small>
                        </td>
                        <td>
                          <Badge tone={n.ready ? "good" : "bad"}>
                            {n.ready ? "Ready" : "Not ready"}
                          </Badge>
                        </td>
                        <td>{n.roles.join(", ") || "—"}</td>
                        <td className="mono">{n.kubeletVersion}</td>
                        <td>
                          {n.cpus} CPU · {bytes(n.memory)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <section className="cluster-namespaces" aria-label="Namespaces">
                <h3>Namespaces</h3>
                <div className="tags">
                  {overview.namespaces.map((n) => (
                    <span key={n}>{n}</span>
                  ))}
                </div>
              </section>
              <Protection
                cluster={current.id}
                namespaces={overview.namespaces}
                direct={!current.endpoint.startsWith("agent://")}
              />
            </>
          )}
        </>
      )}
    </>
  );
}
