// Managed clusters and their lifecycle: connecting EKS, AKS and GKE with
// the provider's credentials, the platform and upgrades of a cluster, node
// operations, and Talos clusters from Sidero Omni.
import { useState, type FormEvent, type ReactNode } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  Status,
  type Tone,
} from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import { useKube } from "./Dashboard";

export type CloudAuth = Record<string, string> & {
  provider: "eks" | "aks" | "gke";
};

const providerFields: Record<
  CloudAuth["provider"],
  {
    key: string;
    label: string;
    hint?: string;
    secret?: boolean;
    area?: boolean;
  }[]
> = {
  eks: [
    { key: "cluster", label: "Cluster name" },
    { key: "region", label: "Region", hint: "Such as eu-west-1." },
    {
      key: "accessKeyId",
      label: "Access key ID",
      hint: "An IAM user or role key that may describe the cluster and is mapped to a Kubernetes group with an EKS access entry.",
    },
    { key: "secretAccessKey", label: "Secret access key", secret: true },
  ],
  aks: [
    { key: "cluster", label: "Cluster name" },
    { key: "subscriptionId", label: "Subscription ID" },
    { key: "resourceGroup", label: "Resource group" },
    { key: "tenantId", label: "Tenant ID" },
    {
      key: "clientId",
      label: "Client ID",
      hint: "A service principal with the Azure Kubernetes Service Cluster User role and a Kubernetes role (Entra ID integration).",
    },
    { key: "clientSecret", label: "Client secret", secret: true },
  ],
  gke: [
    { key: "cluster", label: "Cluster name" },
    { key: "project", label: "Project ID" },
    { key: "location", label: "Region or zone", hint: "Such as europe-west1." },
    {
      key: "serviceAccountJson",
      label: "Service account key",
      hint: "The JSON key of a service account with the Kubernetes Engine Developer role, or more.",
      area: true,
    },
  ],
};

export const providerNames = {
  eks: "Amazon EKS",
  aks: "Azure AKS",
  gke: "Google GKE",
};

// CloudFields are the provider and credential fields of the connection
// form.
export function CloudFields({
  auth,
  onChange,
}: {
  auth: CloudAuth;
  onChange: (a: CloudAuth) => void;
}) {
  return (
    <>
      <Field label="Provider">
        <select
          value={auth.provider}
          onChange={(e) =>
            onChange({ provider: e.target.value as CloudAuth["provider"] })
          }
        >
          {(["eks", "aks", "gke"] as const).map((p) => (
            <option key={p} value={p}>
              {providerNames[p]}
            </option>
          ))}
        </select>
      </Field>
      {providerFields[auth.provider].map((f) => (
        <Field key={f.key} label={f.label} hint={f.hint}>
          {f.area ? (
            <textarea
              rows={5}
              spellCheck={false}
              value={auth[f.key] ?? ""}
              onChange={(e) => onChange({ ...auth, [f.key]: e.target.value })}
              required
            />
          ) : (
            <input
              type={f.secret ? "password" : "text"}
              autoComplete="off"
              spellCheck={false}
              value={auth[f.key] ?? ""}
              onChange={(e) => onChange({ ...auth, [f.key]: e.target.value })}
              required
            />
          )}
        </Field>
      ))}
      <p className="muted">
        WeManageIt reads the cluster&apos;s address from{" "}
        {providerNames[auth.provider]}, stores the credentials encrypted and
        signs in with short-lived tokens.
      </p>
    </>
  );
}

type NodePool = {
  name: string;
  version: string;
  status: string;
  nodes: number;
  min: number;
  max: number;
  machine?: string;
  autoscaling: boolean;
};
type Lifecycle = {
  platform: string;
  os: string;
  kubelet: string;
  provider: string;
  managed: boolean;
  cluster?: string;
  location?: string;
  status?: string;
  version?: string;
  upgrades: string[];
  nodePools: NodePool[];
  problem?: string;
};

const statusTone = (s: string): Tone =>
  /^(active|running|succeeded)$/i.test(s)
    ? "good"
    : /fail|error|degraded|stopped/i.test(s)
      ? "bad"
      : s
        ? "warn"
        : "unknown";

// LifecyclePanel shows a cluster's platform and, for managed clusters,
// versions, node pools and upgrades.
export function LifecyclePanel({
  cluster,
  admin,
}: {
  cluster: string;
  admin: boolean;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const view = useKube<Lifecycle>(`${base}/lifecycle`);
  const [upgrading, setUpgrading] = useState<{ pool: string } | null>(null),
    [notice, setNotice] = useState("");
  const l = view.data;
  return (
    <Panel
      title="Platform"
      meta={
        l?.managed && l.provider
          ? `${providerNames[l.provider as CloudAuth["provider"]]} · ${l.location ?? ""}`
          : "Detected from the nodes"
      }
      action={
        admin &&
        l?.managed &&
        l.upgrades.length > 0 && (
          <button onClick={() => setUpgrading({ pool: "" })}>
            Upgrade to {l.upgrades[l.upgrades.length - 1]}
          </button>
        )
      }
    >
      <ErrorBox error={view.error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {l && (
        <>
          <Facts
            items={[
              ["Platform", l.platform],
              ["Nodes run", [l.os, l.kubelet].filter(Boolean).join(" · ")],
              ...(l.managed
                ? ([
                    [
                      "At the provider",
                      <Status key="s" tone={statusTone(l.status ?? "")}>
                        {l.status || "Unknown"}
                      </Status>,
                    ],
                    ["Control plane", l.version],
                    [
                      "Upgrades offered",
                      l.upgrades.length ? l.upgrades.join(", ") : "None",
                    ],
                  ] as [string, ReactNode][])
                : ([
                    [
                      "Lifecycle",
                      l.provider
                        ? `Connect it with ${providerNames[l.provider as CloudAuth["provider"]]} credentials to see node pools and upgrade it`
                        : "Managed outside WeManageIt",
                    ],
                  ] as [string, ReactNode][])),
            ]}
          />
          {l.problem && (
            <p className="inline-error" role="alert">
              {l.problem}
            </p>
          )}
          {l.nodePools.length > 0 && (
            <div className="table-scroll" tabIndex={0} aria-label="Node pools">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Node pool</th>
                    <th scope="col">State</th>
                    <th scope="col">Version</th>
                    <th scope="col">Nodes</th>
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {l.nodePools.map((p) => (
                    <tr key={p.name}>
                      <th scope="row">
                        {p.name}
                        {p.machine && (
                          <small className="row-detail">{p.machine}</small>
                        )}
                      </th>
                      <td>
                        <Status tone={statusTone(p.status)}>
                          {p.status || "Unknown"}
                        </Status>
                      </td>
                      <td className="mono-cell">{p.version}</td>
                      <td>
                        {p.nodes}
                        {p.autoscaling && (
                          <small className="row-detail">
                            {`autoscaling ${p.min}–${p.max}`}
                          </small>
                        )}
                      </td>
                      <td>
                        {admin && (
                          <RowMenu
                            label={`${p.name} actions`}
                            actions={[
                              {
                                label: "Upgrade",
                                onSelect: () => setUpgrading({ pool: p.name }),
                              },
                            ]}
                          />
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
      {upgrading && l && (
        <UpgradeDialog
          base={base}
          pool={upgrading.pool}
          versions={
            upgrading.pool
              ? [l.version ?? "", ...l.upgrades].filter(Boolean)
              : l.upgrades
          }
          onClose={() => setUpgrading(null)}
          onStarted={(s) => {
            setUpgrading(null);
            setNotice(s);
            void view.reload();
          }}
        />
      )}
    </Panel>
  );
}

function UpgradeDialog({
  base,
  pool,
  versions,
  onClose,
  onStarted,
}: {
  base: string;
  pool: string;
  versions: string[];
  onClose: () => void;
  onStarted: (status: string) => void;
}) {
  const [version, setVersion] = useState(versions[versions.length - 1] ?? ""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const r = await api<{ status: string }>(
        `${base}/lifecycle/upgrade`,
        "POST",
        { version, nodePool: pool },
      );
      onStarted(r.status);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={pool ? `Upgrade node pool ${pool}` : "Upgrade the control plane"}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <Field
          label="Version"
          hint={
            pool
              ? "Node pools can run up to the control plane's version. Nodes are replaced one by one."
              : "Upgrades go one minor version at a time. Upgrade node pools afterwards."
          }
        >
          <select value={version} onChange={(e) => setVersion(e.target.value)}>
            {versions.map((v) => (
              <option key={v}>{v}</option>
            ))}
          </select>
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !version}>
            Start upgrade
          </button>
        </div>
      </form>
    </Modal>
  );
}

type DrainResult = {
  evicted: string[];
  blocked: { pod: string; reason: string }[];
  skipped: { pod: string; reason: string }[];
};

// NodeMenu cordons, uncordons and drains a node.
export function NodeMenu({
  cluster,
  node,
  unschedulable,
  onDone,
}: {
  cluster: string;
  node: string;
  unschedulable: boolean;
  onDone: () => void;
}) {
  const [confirm, setConfirm] = useState(false),
    [result, setResult] = useState<DrainResult | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const run = async (action: "cordon" | "uncordon" | "drain") => {
    setBusy(true);
    try {
      const r = await api<DrainResult>(
        `/environments/${cluster}/kubernetes/nodes/${node}/${action}`,
        "POST",
      );
      setError("");
      if (action === "drain") setResult(r);
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
      setConfirm(false);
    }
  };
  return (
    <>
      <RowMenu
        label={`${node} actions`}
        actions={[
          unschedulable
            ? { label: "Uncordon", onSelect: () => void run("uncordon") }
            : { label: "Cordon", onSelect: () => void run("cordon") },
          { label: "Drain", onSelect: () => setConfirm(true) },
        ]}
      />
      {error && !confirm && !result && (
        <small className="row-detail inline-error">{error}</small>
      )}
      {confirm && (
        <Modal title={`Drain ${node}`} onClose={() => setConfirm(false)}>
          <p>
            New pods stop being scheduled on {node}, and its pods are evicted so
            they start elsewhere. PodDisruptionBudgets are respected; DaemonSet
            and static pods stay. Uncordon it when maintenance is done.
          </p>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button onClick={() => setConfirm(false)}>Cancel</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() => void run("drain")}
            >
              Drain node
            </button>
          </div>
        </Modal>
      )}
      {result && (
        <Modal title={`${node} drained`} onClose={() => setResult(null)}>
          <Facts
            items={[
              ["Evicted", String(result.evicted.length)],
              ["Blocked", String(result.blocked.length)],
              ["Stayed", String(result.skipped.length)],
            ]}
          />
          {result.blocked.length > 0 && (
            <ul className="kube-drain">
              {result.blocked.map((b) => (
                <li key={b.pod}>
                  <Status tone="warn">{b.pod}</Status> {b.reason}
                </li>
              ))}
            </ul>
          )}
          <div className="form-actions">
            <button onClick={() => setResult(null)}>Close</button>
          </div>
        </Modal>
      )}
    </>
  );
}

type OmniView = {
  connected: boolean;
  endpoint: string;
  updatedAt?: string;
  machineClasses: string[];
  clusters: {
    id: string;
    name: string;
    state: "provisioning" | "ready" | "error";
    message: string;
    environmentId: string | null;
    createdAt: string;
    checkedAt: string | null;
  }[];
  problem?: string;
};

// OmniPanel connects Sidero Omni and provisions Talos clusters with it.
export function OmniPanel({ onChanged }: { onChanged: () => void }) {
  const [generation, setGeneration] = useState(0);
  const view = useKube<OmniView>("/kubernetes/omni", [generation]);
  const [dialog, setDialog] = useState<"connect" | "create" | null>(null),
    [removing, setRemoving] = useState<OmniView["clusters"][number] | null>(
      null,
    ),
    [error, setError] = useState("");
  const o = view.data;
  const refresh = () => {
    setGeneration((g) => g + 1);
    onChanged();
  };
  const act = (path: string, method: string) =>
    api(path, method)
      .then(() => {
        setError("");
        refresh();
      })
      .catch((e) => setError(message(e)));
  return (
    <Panel
      title="Talos clusters from Sidero Omni"
      meta={o?.connected ? o.endpoint : "Not connected"}
      action={
        o && (
          <>
            <button onClick={() => setDialog("connect")}>
              {o.connected ? "Change connection" : "Connect Omni"}
            </button>
            {o.connected && (
              <button onClick={() => setDialog("create")}>
                <Plus size={16} />
                New cluster
              </button>
            )}
          </>
        )
      }
      flush
    >
      {(view.error || error || o?.problem) && (
        <p className="inline-error" role="alert">
          {view.error || error || o?.problem}
        </p>
      )}
      {o && o.clusters.length === 0 && (
        <p className="panel-note">
          {o.connected
            ? "No clusters yet. New clusters are built from Omni machine classes and connected here once Omni reports them ready."
            : "Connect Omni with a service account key to provision Talos Linux clusters on its machines."}
        </p>
      )}
      {o && o.clusters.length > 0 && (
        <div className="table-scroll" tabIndex={0} aria-label="Talos clusters">
          <table>
            <thead>
              <tr>
                <th scope="col">Cluster</th>
                <th scope="col">State</th>
                <th scope="col">Created</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {o.clusters.map((c) => (
                <tr key={c.id}>
                  <th scope="row">{c.name}</th>
                  <td>
                    <Status
                      tone={
                        c.state === "ready"
                          ? "good"
                          : c.state === "error"
                            ? "bad"
                            : "warn"
                      }
                    >
                      {c.state === "ready"
                        ? "Connected"
                        : c.state === "error"
                          ? "Not connected"
                          : "Provisioning"}
                    </Status>
                    {c.message && (
                      <small className="row-detail">{c.message}</small>
                    )}
                  </td>
                  <td>
                    <Ago at={c.createdAt} />
                  </td>
                  <td>
                    <RowMenu
                      label={`${c.name} actions`}
                      actions={[
                        {
                          label: "Check now",
                          disabled: c.state !== "provisioning",
                          reason: "Only clusters being provisioned are checked",
                          onSelect: () =>
                            void act(
                              `/kubernetes/omni/clusters/${c.id}/check`,
                              "POST",
                            ),
                        },
                        {
                          label: "Delete cluster",
                          danger: true,
                          onSelect: () => setRemoving(c),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {dialog === "connect" && (
        <OmniConnect
          endpoint={o?.endpoint ?? ""}
          connected={!!o?.connected}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null);
            refresh();
          }}
        />
      )}
      {dialog === "create" && o && (
        <OmniCreate
          classes={o.machineClasses}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null);
            refresh();
          }}
        />
      )}
      {removing && (
        <Modal
          title={`Delete ${removing.name}`}
          onClose={() => setRemoving(null)}
        >
          <p>
            Omni tears the cluster down and frees its machines; everything
            running on it is lost. Its environment is removed from WeManageIt.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() => {
                const id = removing.id;
                setRemoving(null);
                void act(`/kubernetes/omni/clusters/${id}`, "DELETE");
              }}
            >
              Delete cluster
            </button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

function OmniConnect({
  endpoint,
  connected,
  onClose,
  onDone,
}: {
  endpoint: string;
  connected: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({ endpoint, key: "" }),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/kubernetes/omni", "PUT", form);
      onDone();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title="Connect Sidero Omni" onClose={onClose}>
      <form onSubmit={submit}>
        <Field
          label="Omni address"
          hint="Such as https://acme.omni.siderolabs.io."
        >
          <input
            type="url"
            required
            value={form.endpoint}
            onChange={(e) => setForm({ ...form, endpoint: e.target.value })}
          />
        </Field>
        <Field
          label="Service account key"
          hint="omnictl serviceaccount create wemanageit --role Operator prints it. Stored encrypted."
        >
          <input
            type="password"
            autoComplete="off"
            required
            value={form.key}
            onChange={(e) => setForm({ ...form, key: e.target.value })}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          {connected && (
            <button
              type="button"
              className="danger"
              onClick={() =>
                void api("/kubernetes/omni", "DELETE")
                  .then(onDone)
                  .catch((err) => setError(message(err)))
              }
            >
              Disconnect
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Connect
          </button>
        </div>
      </form>
    </Modal>
  );
}

function OmniCreate({
  classes,
  onClose,
  onDone,
}: {
  classes: string[];
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({
      name: "",
      kubernetesVersion: "",
      talosVersion: "",
      controlPlanes: 3,
      controlPlaneClass: classes[0] ?? "",
      workers: 2,
      workerClass: classes[1] ?? classes[0] ?? "",
    }),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/kubernetes/omni/clusters", "POST", form);
      onDone();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const classSelect = (key: "controlPlaneClass" | "workerClass") => (
    <select
      value={form[key]}
      onChange={(e) => setForm({ ...form, [key]: e.target.value })}
    >
      {classes.map((c) => (
        <option key={c}>{c}</option>
      ))}
    </select>
  );
  return (
    <Modal title="New Talos cluster" onClose={onClose}>
      <form onSubmit={submit}>
        <Field label="Name" hint="Lowercase letters, digits and dashes.">
          <input
            required
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <div className="form-grid">
          <Field label="Kubernetes version" hint="Such as 1.33.2.">
            <input
              required
              value={form.kubernetesVersion}
              onChange={(e) =>
                setForm({ ...form, kubernetesVersion: e.target.value })
              }
            />
          </Field>
          <Field label="Talos version" hint="Such as 1.10.5.">
            <input
              required
              value={form.talosVersion}
              onChange={(e) =>
                setForm({ ...form, talosVersion: e.target.value })
              }
            />
          </Field>
          <Field label="Control plane machines">
            <select
              value={form.controlPlanes}
              onChange={(e) =>
                setForm({ ...form, controlPlanes: Number(e.target.value) })
              }
            >
              {[1, 3, 5].map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Control plane class">
            {classSelect("controlPlaneClass")}
          </Field>
          <Field label="Workers">
            <input
              type="number"
              min={0}
              max={200}
              value={form.workers}
              onChange={(e) =>
                setForm({ ...form, workers: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Worker class">{classSelect("workerClass")}</Field>
        </div>
        <p className="muted">
          Omni allocates machines from the classes and installs Talos. When the
          cluster is ready, WeManageIt connects it as a Kubernetes environment.
        </p>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || classes.length === 0}>
            Create cluster
          </button>
        </div>
      </form>
    </Modal>
  );
}
