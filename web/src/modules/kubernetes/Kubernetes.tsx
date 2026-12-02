import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { api, message, type Environment, type User } from "../../lib/api";
import type { Detail } from "../../lib/workspaces";
import { AddEnvironment, Empty } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  bytes,
} from "../../components/workspace";
import { Protection } from "./Protection";
import { AccessTab, type AccessView } from "./Access";
import { NamespacesTab } from "./Namespaces";
import { ConfigSection } from "./Config";
import { NetworkingTab } from "./Networking";
import { StorageTab } from "./Storage";
import { ApplicationsTab } from "./Applications";
import { HelmTab } from "./Helm";
import { GitOpsTab } from "./GitOps";
import { MetricsTab } from "./Metrics";
import { KubectlTab } from "./Kubectl";
import { PoliciesTab } from "./Policies";
import { LifecyclePanel, NodeMenu } from "./Cloud";
import type { Me } from "./Access";
import "./kubernetes.css";
import {
  ClaimTable,
  ConfigTable,
  IngressTable,
  Loading,
  Section,
  ServiceTable,
  VolumeTable,
  WorkloadTable,
  stateTone,
  useKube,
  withNamespace,
  type ConfigRow,
  type IngressRow,
  type ServiceRow,
  type Storage,
  type WorkloadList,
  type WorkloadState,
} from "./Dashboard";

type Overview = {
  version: string;
  platform: string;
  nodes: {
    name: string;
    ready: boolean;
    unschedulable: boolean;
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
  kind: "Deployment" | "StatefulSet" | "DaemonSet" | "Job" | "CronJob";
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
  state?: WorkloadState;
  schedule?: string;
  suspended?: boolean;
  active?: number;
  succeeded?: number;
  failed?: number;
  lastRun?: string;
  lastSuccess?: string;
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

const STATES: WorkloadState[] = ["failing", "progressing", "healthy", "idle"];

// Kubernetes keeps its own hierarchy: cluster, namespace, workload, pod,
// container. Nothing here borrows Compose terms.
export default function Kubernetes({
  clusters,
  selected,
  onSelect,
  onOpen,
  onConnect,
}: {
  clusters: Environment[];
  selected: string;
  onSelect: (id: string) => void;
  onOpen: (detail: Detail) => void;
  user?: User;
  // onConnect opens Add Environment on a cluster's choice, for those who
  // may add one.
  onConnect?: () => void;
}) {
  const current = clusters.find((c) => c.id === selected) ?? clusters[0];
  const [overview, setOverview] = useState<Overview | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false),
    [checked, setChecked] = useState<number>(),
    [tab, setTab] = useState("overview"),
    [namespace, setNamespace] = useState(""),
    [stateFilter, setStateFilter] = useState<WorkloadState | "">(""),
    [generation, setGeneration] = useState(0);
  async function load() {
    if (!current) return;
    setLoading(true);
    try {
      const o = await api<Overview>(`/environments/${current.id}/kubernetes`);
      setOverview(o);
      setChecked(Date.now());
      setError("");
      setNamespace((n) => (n && o.namespaces.includes(n) ? n : ""));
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
  const base = current ? `/environments/${current.id}/kubernetes` : "";
  const deps = [generation];
  const access = useKube<AccessView>(
    current && overview ? `${base}/access` : null,
    deps,
  );
  const me = access.data?.me;
  const workloads = useKube<WorkloadList>(
    current && overview ? withNamespace(`${base}/workloads`, namespace) : null,
    deps,
  );

  if (!current)
    return (
      <div className="workspace-page">
        <ResourceHeader
          crumbs={[{ label: "Infrastructure" }, { label: "Kubernetes" }]}
          title="Kubernetes"
          meta="Clusters reached through their API or the WeManageIt agent"
        />
        <Empty
          title="No Clusters Connected"
          action={
            onConnect && (
              <AddEnvironment
                onClick={onConnect}
                label="Connect Cluster"
                primary
              />
            )
          }
        >
          Connect a cluster from Environments with its API address and a token,
          by importing a kubeconfig, or by running the WeManageIt agent inside
          the cluster.
        </Empty>
      </div>
    );
  const ready = overview?.nodes.filter((n) => n.ready).length ?? 0;
  const agent = current.endpoint.startsWith("agent://");
  const all = namespace === "";
  const health = workloads.data?.health;
  const openWorkload = (w: { kind: string; name: string; namespace: string }) =>
    onOpen({
      kind: "workload",
      environment: current.id,
      namespace: w.namespace,
      workloadKind: w.kind,
      name: w.name,
      tab: "overview",
    });
  const scopeBar = overview && (
    <div className="toolbar kube-scope">
      <label className="inline-field">
        Namespace
        <select
          value={namespace}
          onChange={(e) => setNamespace(e.target.value)}
        >
          <option value="">All namespaces</option>
          {overview.namespaces.map((n) => (
            <option key={n}>{n}</option>
          ))}
        </select>
      </label>
    </div>
  );
  const filtered = (workloads.data?.workloads ?? []).filter(
    (w) => !stateFilter || w.state === stateFilter,
  );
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
              onClick={() => {
                void load();
                setGeneration((g) => g + 1);
              }}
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
            {
              label: "Workloads",
              value: health
                ? String(
                    health.healthy +
                      health.progressing +
                      health.failing +
                      health.idle,
                  )
                : "Unknown",
              detail: health
                ? health.failing
                  ? `${health.failing} failing · ${health.progressing} progressing`
                  : health.progressing
                    ? `${health.progressing} progressing`
                    : "None failing"
                : workloads.error || "Reading",
            },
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
          { id: "overview", label: "Cluster" },
          { id: "metrics", label: "Metrics" },
          { id: "namespaces", label: "Namespaces" },
          { id: "applications", label: "Applications" },
          { id: "helm", label: "Helm" },
          { id: "gitops", label: "GitOps" },
          {
            id: "workloads",
            label: "Workloads",
            badge: health?.failing ? `${health.failing} failing` : undefined,
          },
          { id: "networking", label: "Networking" },
          { id: "config", label: "Configuration" },
          { id: "storage", label: "Storage" },
          { id: "policies", label: "Policies" },
          { id: "kubectl", label: "kubectl" },
          { id: "access", label: "Access" },
          { id: "protection", label: "Volume Protection" },
        ]}
        active={tab}
        onChange={setTab}
      >
        {tab === "overview" && overview && (
          <ClusterTab
            cluster={current.id}
            admin={!!me?.admin && !agent}
            onReload={() => void load()}
            overview={overview}
            workloads={workloads.data}
            onNamespace={(n) => {
              setNamespace(n);
              setTab("workloads");
            }}
            onApp={(ns, state) => {
              setNamespace(ns);
              setStateFilter(state);
              setTab("workloads");
            }}
          />
        )}
        {tab === "applications" && overview && (
          <>
            {scopeBar}
            <ApplicationsTab
              cluster={current.id}
              namespace={namespace}
              namespaces={overview.namespaces}
              me={me}
              settings={access.data?.settings}
              generation={generation}
              onOpen={onOpen}
            />
          </>
        )}
        {tab === "helm" && overview && (
          <>
            {scopeBar}
            <HelmTab
              cluster={current.id}
              namespace={namespace}
              namespaces={overview.namespaces}
              me={me}
              settings={access.data?.settings}
              generation={generation}
            />
          </>
        )}
        {tab === "gitops" && overview && (
          <>
            {scopeBar}
            <GitOpsTab
              cluster={current.id}
              namespace={namespace}
              namespaces={overview.namespaces}
              me={me}
              generation={generation}
            />
          </>
        )}
        {tab === "metrics" && overview && (
          <MetricsTab cluster={current.id} me={me} generation={generation} />
        )}
        {tab === "workloads" && overview && (
          <>
            {scopeBar}
            {workloads.data && workloads.data.missing.length > 0 && (
              <p className="notice" role="note">
                This connection cannot list {workloads.data.missing.join(", ")};
                they are left out.
              </p>
            )}
            <Section
              title="Workloads"
              count={workloads.data ? filtered.length : null}
              at={workloads.at}
              empty={
                stateFilter
                  ? `No ${stateFilter} workloads ${all ? "" : "in " + namespace}.`
                  : `No workloads ${all ? "in this cluster" : "in " + namespace}.`
              }
              action={
                <label className="inline-field">
                  <span className="sr-only">Show</span>
                  <select
                    aria-label="Workload state"
                    value={stateFilter}
                    onChange={(e) =>
                      setStateFilter(e.target.value as WorkloadState | "")
                    }
                  >
                    <option value="">Every state</option>
                    {STATES.map((s) => (
                      <option key={s} value={s}>
                        {s[0].toUpperCase() + s.slice(1)}
                        {health ? ` (${health[s]})` : ""}
                      </option>
                    ))}
                  </select>
                </label>
              }
            >
              <Loading
                error={workloads.error}
                ready={!!workloads.data}
                what="workloads"
              >
                <WorkloadTable
                  rows={filtered}
                  all={all}
                  onOpen={openWorkload}
                />
              </Loading>
            </Section>
            {!all && (
              <NamespacePods
                cluster={current.id}
                namespace={namespace}
                generation={generation}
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
            )}
          </>
        )}
        {tab === "networking" && overview && (
          <>
            {scopeBar}
            <NetworkingTab
              cluster={current.id}
              namespace={namespace}
              namespaces={overview.namespaces}
              me={me}
              settings={access.data?.settings}
              generation={generation}
              onSettings={() => setGeneration((g) => g + 1)}
            />
          </>
        )}
        {tab === "config" && overview && (
          <>
            {scopeBar}
            <ConfigTab
              base={base}
              cluster={current.id}
              namespace={namespace}
              namespaces={overview.namespaces}
              me={me}
              generation={generation}
            />
          </>
        )}
        {tab === "storage" && overview && (
          <>
            {scopeBar}
            <StorageTab
              cluster={current.id}
              namespace={namespace}
              namespaces={overview.namespaces}
              me={me}
              settings={access.data?.settings}
              generation={generation}
              onSettings={() => setGeneration((g) => g + 1)}
            />
          </>
        )}
        {tab === "namespaces" && overview && (
          <NamespacesTab
            cluster={current.id}
            me={me}
            settings={access.data?.settings}
            generation={generation}
            onOpen={(n) => {
              setNamespace(n);
              setTab("workloads");
            }}
            onChanged={() => {
              void load();
              setGeneration((g) => g + 1);
            }}
          />
        )}
        {tab === "policies" && overview && (
          <PoliciesTab
            cluster={current.id}
            namespaces={overview.namespaces}
            me={me}
            settings={access.data?.settings}
            direct={!agent}
            onChanged={() => setGeneration((g) => g + 1)}
          />
        )}
        {tab === "kubectl" && overview && (
          <KubectlTab
            cluster={current.id}
            name={current.name}
            me={me}
            settings={access.data?.settings}
            direct={!agent}
            onAccess={() => setTab("access")}
          />
        )}
        {tab === "access" && overview && (
          <AccessTab
            cluster={current.id}
            namespaces={overview.namespaces}
            direct={!agent}
            onChanged={() => setGeneration((g) => g + 1)}
          />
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

function ClusterTab({
  cluster,
  admin,
  onReload,
  overview,
  workloads,
  onNamespace,
  onApp,
}: {
  cluster: string;
  admin: boolean;
  onReload: () => void;
  overview: Overview;
  workloads: WorkloadList | null;
  onNamespace: (n: string) => void;
  onApp: (namespace: string, state: WorkloadState | "") => void;
}) {
  return (
    <>
      <LifecyclePanel cluster={cluster} admin={admin} />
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
                {admin && (
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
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
                    {n.unschedulable && (
                      <small className="row-detail">
                        Cordoned: no new pods
                      </small>
                    )}
                  </td>
                  <td>{n.roles.join(", ") || "—"}</td>
                  <td className="mono-cell">{n.kubeletVersion}</td>
                  <td>
                    {n.cpus} CPU · {bytes(n.memory)}
                  </td>
                  {admin && (
                    <td>
                      <NodeMenu
                        cluster={cluster}
                        node={n.name}
                        unschedulable={n.unschedulable}
                        onDone={onReload}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      <div className="workspace-columns">
        <Panel
          title="Applications"
          flush
          meta={workloads ? `${workloads.apps.length}` : undefined}
        >
          {!workloads ? (
            <LoadingPlaceholder label="Reading workloads…" inset />
          ) : workloads.apps.length === 0 ? (
            <p className="panel-note">
              No workloads carry app.kubernetes.io labels, so none are grouped
              into applications.
            </p>
          ) : (
            <ul className="kube-apps">
              {workloads.apps.map((a) => (
                <li key={a.namespace + a.name}>
                  <button
                    type="button"
                    className="row-link"
                    onClick={() =>
                      onApp(a.namespace, a.state === "healthy" ? "" : a.state)
                    }
                  >
                    {a.name}
                  </button>
                  <small className="row-detail">
                    {a.namespace} · {a.workloads.length} workload
                    {a.workloads.length === 1 ? "" : "s"}
                  </small>
                  <Status tone={stateTone[a.state]}>
                    {a.state[0].toUpperCase() + a.state.slice(1)}
                  </Status>
                </li>
              ))}
            </ul>
          )}
        </Panel>
        <Panel title="Namespaces" meta="Open one to see its workloads">
          <ul className="chip-list">
            {overview.namespaces.map((n) => (
              <li key={n}>
                <button type="button" onClick={() => onNamespace(n)}>
                  {n}
                </button>
              </li>
            ))}
          </ul>
        </Panel>
      </div>
    </>
  );
}

function NamespacePods({
  cluster,
  namespace,
  generation,
  onOpen,
}: {
  cluster: string;
  namespace: string;
  generation: number;
  onOpen: (pod: string) => void;
}) {
  const ns = useKube<{ pods: KubePodRow[] }>(
    `/environments/${cluster}/kubernetes/namespaces/${namespace}`,
    [generation],
  );
  if (ns.error)
    return (
      <p className="inline-error" role="alert">
        {ns.error}
      </p>
    );
  if (!ns.data) return <LoadingPlaceholder label="Reading pods…" inset />;
  return <PodTable pods={ns.data.pods} onOpen={onOpen} />;
}

function ConfigTab({
  base,
  cluster,
  namespace,
  namespaces,
  me,
  generation,
}: {
  base: string;
  cluster: string;
  namespace: string;
  namespaces: string[];
  me: Me | undefined;
  generation: number;
}) {
  return (
    <>
      <ConfigSection
        cluster={cluster}
        namespace={namespace}
        namespaces={namespaces}
        me={me}
        secret={false}
        generation={generation}
      />
      <ConfigSection
        cluster={cluster}
        namespace={namespace}
        namespaces={namespaces}
        me={me}
        secret
        generation={generation}
      />
    </>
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
