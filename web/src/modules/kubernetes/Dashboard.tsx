import { LoadingPlaceholder } from "../../components/Skeleton";
// Cluster-wide Kubernetes overviews: workloads with their rollout health,
// Services, Ingresses, ConfigMaps, Secrets and volumes. Every list reads
// all namespaces the person may see, or the one chosen above the tabs.
import { useEffect, useState, type ReactNode } from "react";
import { api, message } from "../../lib/api";
import { Ago, Panel, Status, type Tone } from "../../components/workspace";
import RowMenu, { type RowAction } from "../../components/RowMenu";

export type WorkloadState = "healthy" | "progressing" | "failing" | "idle";
export type KubeWorkloadRow = {
  kind: string;
  name: string;
  namespace: string;
  desired: number;
  ready: number;
  updated: number;
  available: number;
  revision?: string;
  images: string[];
  manager?: string;
  created: string;
  problems: string[];
  state: WorkloadState;
  app?: string;
  schedule?: string;
  suspended?: boolean;
  active?: number;
  succeeded?: number;
  failed?: number;
  lastRun?: string;
  lastSuccess?: string;
};
export type WorkloadList = {
  workloads: KubeWorkloadRow[];
  health: Record<WorkloadState, number>;
  apps: {
    name: string;
    namespace: string;
    workloads: string[];
    state: WorkloadState;
  }[];
  missing: string[];
  readAt: string;
};
export type ServiceRow = {
  name: string;
  namespace: string;
  type: string;
  ports: string[];
  selector: Record<string, string>;
  clusterIP?: string;
  external: string[];
  endpoints: number | null;
  manager?: string;
};
export type IngressRow = {
  name: string;
  namespace: string;
  class?: string;
  hosts: string[];
  paths: { host: string; path: string; service: string; port: string }[];
  tls: string[];
  addresses: string[];
  manager?: string;
};
export type ConfigRow = {
  name: string;
  namespace: string;
  type?: string;
  keys: string[];
  size: number;
  immutable: boolean;
  manager?: string;
  created: string;
};
export type Storage = {
  claims: {
    name: string;
    namespace: string;
    phase: string;
    capacity?: string;
    requested?: string;
    storageClass?: string;
    accessModes: string[];
    volume?: string;
    usedBy: string[];
  }[];
  volumes: {
    name: string;
    capacity?: string;
    phase: string;
    claim?: string;
    storageClass?: string;
    reclaimPolicy?: string;
    accessModes: string[];
  }[];
  volumesHidden: boolean;
  readAt: string;
};

export const stateTone: Record<WorkloadState, Tone> = {
  healthy: "good",
  progressing: "warn",
  failing: "bad",
  idle: "neutral",
};

// workloadStatus words a workload's state for its kind.
export function workloadStatus(w: KubeWorkloadRow): string {
  if (w.kind === "CronJob")
    return w.suspended
      ? "Suspended"
      : w.problems.length
        ? "Last run failed"
        : w.active
          ? `Running · ${w.active} active`
          : "Scheduled";
  if (w.kind === "Job")
    return w.state === "failing"
      ? `Failed · ${w.failed} attempt${w.failed === 1 ? "" : "s"}`
      : w.active
        ? `Running · ${w.succeeded ?? 0}/${w.desired}`
        : `Complete · ${w.succeeded ?? 0}/${w.desired}`;
  if (w.state === "failing") return "Rollout failing";
  if (w.state === "idle") return "Scaled to zero";
  if (w.updated < w.desired)
    return `Rolling out · ${w.updated}/${w.desired} updated`;
  return `${w.ready}/${w.desired} ready`;
}

// useKube reads one cluster list and reloads when its inputs change.
export function useKube<T>(path: string | null, deps: unknown[] = []) {
  const [data, setData] = useState<T | null>(null),
    [error, setError] = useState(""),
    [at, setAt] = useState<number>();
  const load = () => {
    if (!path) return Promise.resolve();
    return api<T>(path)
      .then((d) => {
        setData(d);
        setError("");
        setAt(Date.now());
      })
      .catch((e) => setError(message(e)));
  };
  useEffect(() => {
    setData(null);
    setError("");
    void load();
  }, [path, ...deps]);
  return { data, error, at, reload: load };
}

export const withNamespace = (path: string, namespace: string) =>
  namespace ? `${path}?namespace=${encodeURIComponent(namespace)}` : path;

// Loading is the read state of one list: an error, a wait, or the panel.
export function Loading({
  error,
  ready,
  what,
  children,
}: {
  error: string;
  ready: boolean;
  what: string;
  children: ReactNode;
}) {
  if (error)
    return (
      <p className="inline-error" role="alert">
        {error}
      </p>
    );
  if (!ready) return <LoadingPlaceholder label={`Reading ${what}…`} inset />;
  return <>{children}</>;
}

function Where({ namespace, all }: { namespace: string; all: boolean }) {
  return all ? <small className="row-detail">{namespace}</small> : null;
}

const Dash = () => <span aria-label="None">—</span>;

export function WorkloadTable({
  rows,
  all,
  onOpen,
  actions,
}: {
  rows: KubeWorkloadRow[];
  all: boolean;
  onOpen: (w: KubeWorkloadRow) => void;
  actions?: (w: KubeWorkloadRow) => RowAction[];
}) {
  return (
    <div className="table-scroll" tabIndex={0} aria-label="Workloads">
      <table>
        <thead>
          <tr>
            <th scope="col">Workload</th>
            <th scope="col">State</th>
            <th scope="col">Images</th>
            <th scope="col">Application</th>
            <th scope="col">Managed By</th>
            {actions && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {rows.map((w) => (
            <tr key={w.namespace + w.kind + w.name}>
              <th scope="row">
                <button
                  type="button"
                  className="row-link"
                  onClick={() => onOpen(w)}
                >
                  {w.name}
                </button>
                <small className="row-detail">
                  {w.kind}
                  {all && ` · ${w.namespace}`}
                  {w.schedule && ` · ${w.schedule}`}
                </small>
              </th>
              <td>
                <Status tone={stateTone[w.state]}>{workloadStatus(w)}</Status>
                {w.problems[0] && (
                  <small className="row-detail">{w.problems[0]}</small>
                )}
              </td>
              <td className="mono-cell">{w.images.join(", ")}</td>
              <td>{w.app || <Dash />}</td>
              <td>{w.manager || "Applied directly"}</td>
              {actions && (
                <td>
                  <RowMenu label={w.name} actions={actions(w)} />
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function ServiceTable({
  rows,
  all,
  actions,
}: {
  rows: ServiceRow[];
  all: boolean;
  actions?: (s: ServiceRow) => RowAction[];
}) {
  return (
    <div className="table-scroll" tabIndex={0} aria-label="Services">
      <table>
        <thead>
          <tr>
            <th scope="col">Service</th>
            <th scope="col">Type</th>
            <th scope="col">Ports</th>
            <th scope="col">Endpoints</th>
            <th scope="col">Reachable At</th>
            {actions && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {rows.map((s) => (
            <tr key={s.namespace + s.name}>
              <th scope="row">
                {s.name}
                <Where namespace={s.namespace} all={all} />
              </th>
              <td>{s.type}</td>
              <td className="mono-cell">{s.ports.join(", ") || <Dash />}</td>
              <td>
                {s.endpoints === null ? (
                  <Status tone="unknown">Unknown</Status>
                ) : s.type === "ExternalName" ? (
                  <Status tone="neutral">External name</Status>
                ) : s.endpoints === 0 ? (
                  <Status
                    tone={Object.keys(s.selector).length ? "warn" : "neutral"}
                  >
                    {Object.keys(s.selector).length
                      ? "No ready endpoints"
                      : "No selector"}
                  </Status>
                ) : (
                  <Status tone="good">{s.endpoints} ready</Status>
                )}
              </td>
              <td className="mono-cell">
                {[s.clusterIP, ...s.external].filter(Boolean).join(", ") || (
                  <Dash />
                )}
              </td>
              {actions && (
                <td>
                  <RowMenu label={s.name} actions={actions(s)} />
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function IngressTable({
  rows,
  all,
  actions,
}: {
  rows: IngressRow[];
  all: boolean;
  actions?: (i: IngressRow) => RowAction[];
}) {
  return (
    <div className="table-scroll" tabIndex={0} aria-label="Ingresses">
      <table>
        <thead>
          <tr>
            <th scope="col">Ingress</th>
            <th scope="col">Class</th>
            <th scope="col">Routes</th>
            <th scope="col">TLS</th>
            <th scope="col">Address</th>
            {actions && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {rows.map((i) => (
            <tr key={i.namespace + i.name}>
              <th scope="row">
                {i.name}
                <Where namespace={i.namespace} all={all} />
              </th>
              <td>{i.class || "Cluster default"}</td>
              <td className="mono-cell">
                {i.paths.length ? (
                  <ul className="plain-list">
                    {i.paths.map((p, n) => (
                      <li key={n}>
                        {(p.host || "*") + p.path} → {p.service}:{p.port}
                      </li>
                    ))}
                  </ul>
                ) : (
                  <Dash />
                )}
              </td>
              <td>
                {i.tls.length ? (
                  <Status tone="good">{i.tls.join(", ")}</Status>
                ) : (
                  <Status tone="neutral">None</Status>
                )}
              </td>
              <td className="mono-cell">
                {i.addresses.join(", ") || (
                  <Status tone="warn">Not assigned</Status>
                )}
              </td>
              {actions && (
                <td>
                  <RowMenu label={i.name} actions={actions(i)} />
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const size = (n: number) =>
  n < 1024
    ? `${n} B`
    : n < 1 << 20
      ? `${(n / 1024).toFixed(1)} KiB`
      : `${(n / (1 << 20)).toFixed(1)} MiB`;

export function ConfigTable({
  rows,
  all,
  secret,
  actions,
  onOpen,
}: {
  rows: ConfigRow[];
  all: boolean;
  secret: boolean;
  actions?: (c: ConfigRow) => RowAction[];
  onOpen?: (c: ConfigRow) => void;
}) {
  const label = secret ? "Secrets" : "ConfigMaps";
  return (
    <div className="table-scroll" tabIndex={0} aria-label={label}>
      <table>
        <thead>
          <tr>
            <th scope="col">{secret ? "Secret" : "ConfigMap"}</th>
            {secret && <th scope="col">Type</th>}
            <th scope="col">Keys</th>
            <th scope="col">Size</th>
            <th scope="col">Managed By</th>
            {actions && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {rows.map((c) => (
            <tr key={c.namespace + c.name}>
              <th scope="row">
                {onOpen ? (
                  <button
                    type="button"
                    className="row-link"
                    onClick={() => onOpen(c)}
                  >
                    {c.name}
                  </button>
                ) : (
                  c.name
                )}
                <small className="row-detail">
                  {all ? c.namespace : ""}
                  {all && c.immutable ? " · " : ""}
                  {c.immutable ? "Immutable" : ""}
                </small>
              </th>
              {secret && <td className="mono-cell">{c.type}</td>}
              <td className="mono-cell">
                {c.keys.length ? c.keys.join(", ") : <Dash />}
              </td>
              <td>{size(c.size)}</td>
              <td>{c.manager || "Applied directly"}</td>
              {actions && (
                <td>
                  <RowMenu label={c.name} actions={actions(c)} />
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function ClaimTable({
  rows,
  all,
  actions,
}: {
  rows: Storage["claims"];
  all: boolean;
  actions?: (c: Storage["claims"][number]) => RowAction[];
}) {
  return (
    <div className="table-scroll" tabIndex={0} aria-label="Volume claims">
      <table>
        <thead>
          <tr>
            <th scope="col">Claim</th>
            <th scope="col">Status</th>
            <th scope="col">Size</th>
            <th scope="col">Class and Access</th>
            <th scope="col">Mounted By</th>
            {actions && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {rows.map((c) => (
            <tr key={c.namespace + c.name}>
              <th scope="row">
                {c.name}
                <Where namespace={c.namespace} all={all} />
              </th>
              <td>
                <Status
                  tone={
                    c.phase === "Bound"
                      ? "good"
                      : c.phase === "Lost"
                        ? "bad"
                        : "warn"
                  }
                >
                  {c.phase || "Unknown"}
                </Status>
              </td>
              <td>
                {c.capacity || c.requested || "Unknown"}
                {c.capacity && c.requested && c.capacity !== c.requested && (
                  <small className="row-detail">{c.requested} requested</small>
                )}
              </td>
              <td>
                {c.storageClass || "Default class"}
                <small className="row-detail">{c.accessModes.join(", ")}</small>
              </td>
              <td className="mono-cell">
                {c.usedBy.length ? c.usedBy.join(", ") : "Not mounted"}
              </td>
              {actions && (
                <td>
                  <RowMenu label={c.name} actions={actions(c)} />
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function VolumeTable({ rows }: { rows: Storage["volumes"] }) {
  return (
    <div className="table-scroll" tabIndex={0} aria-label="Persistent volumes">
      <table>
        <thead>
          <tr>
            <th scope="col">Volume</th>
            <th scope="col">Status</th>
            <th scope="col">Capacity</th>
            <th scope="col">Bound To</th>
            <th scope="col">Reclaim</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((v) => (
            <tr key={v.name}>
              <th scope="row">
                {v.name}
                <small className="row-detail">
                  {[v.storageClass, v.accessModes.join(", ")]
                    .filter(Boolean)
                    .join(" · ")}
                </small>
              </th>
              <td>
                <Status
                  tone={
                    v.phase === "Bound"
                      ? "good"
                      : v.phase === "Available"
                        ? "neutral"
                        : v.phase === "Failed"
                          ? "bad"
                          : "warn"
                  }
                >
                  {v.phase || "Unknown"}
                </Status>
              </td>
              <td>{v.capacity || "Unknown"}</td>
              <td className="mono-cell">{v.claim || "Unclaimed"}</td>
              <td>{v.reclaimPolicy || <Dash />}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Section is a flush panel around one dashboard list.
export function Section({
  title,
  count,
  at,
  action,
  empty,
  children,
}: {
  title: string;
  count: number | null;
  at?: number;
  action?: ReactNode;
  empty: string;
  children: ReactNode;
}) {
  return (
    <Panel
      title={title}
      flush
      action={action}
      meta={
        count === null ? undefined : (
          <>
            {count} {count === 1 ? "item" : "items"}
            {at && (
              <>
                {" · "}
                <Ago at={at} prefix="read " />
              </>
            )}
          </>
        )
      }
    >
      {count === 0 ? <p className="panel-note">{empty}</p> : children}
    </Panel>
  );
}
