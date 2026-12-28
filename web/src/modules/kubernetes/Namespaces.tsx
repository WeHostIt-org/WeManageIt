// Namespaces: create and delete them, their quotas and container
// defaults, who may use them, and how much the quotas promise against
// what the nodes offer.
import { useEffect, useState, type FormEvent } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  bytes,
} from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import { Loading, useKube } from "./Dashboard";
import {
  can,
  roleWords,
  type ClusterRole,
  type ClusterSettings,
  type Me,
} from "./Access";
import { HelpTip } from "../../components/HelpTip";

type Quota = {
  cpu: string;
  memory: string;
  limitsCpu: string;
  limitsMemory: string;
  storage: string;
  pods: number;
  services: number;
  claims: number;
};
type Defaults = {
  requestCpu: string;
  requestMemory: string;
  limitCpu: string;
  limitMemory: string;
  maxCpu: string;
  maxMemory: string;
};
type NamespaceRow = {
  name: string;
  phase: string;
  labels: Record<string, string>;
  created: string;
  system: boolean;
  quota: Quota | null;
  defaults: Defaults | null;
  quotas: {
    name: string;
    hard: Record<string, string>;
    used: Record<string, string>;
  }[];
  access: { entry: string; name: string; role: ClusterRole; group: boolean }[];
  verbs: string[];
};
type Capacity = {
  cpu: number;
  memory: number;
  quotaCpu: number;
  quotaMemory: number;
  unbounded: number;
  limit: number;
};
type NamespaceList = {
  namespaces: NamespaceRow[];
  capacity: Capacity | null;
  readAt: string;
};

const emptyQuota: Quota = {
  cpu: "",
  memory: "",
  limitsCpu: "",
  limitsMemory: "",
  storage: "",
  pods: 0,
  services: 0,
  claims: 0,
};
const emptyDefaults: Defaults = {
  requestCpu: "",
  requestMemory: "",
  limitCpu: "",
  limitMemory: "",
  maxCpu: "",
  maxMemory: "",
};

export type Principal = { value: string; label: string };

// usePrincipals lists people and groups for access pickers.
export function usePrincipals() {
  const [list, setList] = useState<{
    groups: Principal[];
    people: Principal[];
  }>({ groups: [], people: [] });
  useEffect(() => {
    Promise.all([
      api<{ id: string; name: string }[]>("/iam/groups").catch(() => []),
      api<{ id: string; username: string }[]>("/users").catch(() => []),
    ]).then(([g, p]) =>
      setList({
        groups: g.map((x) => ({ value: "group:" + x.id, label: x.name })),
        people: p.map((x) => ({ value: "user:" + x.id, label: x.username })),
      }),
    );
  }, []);
  return list;
}

const percent = (part: number, whole: number) =>
  whole > 0 ? `${Math.round((part / whole) * 100)}%` : "Unknown";

function quotaLine(n: NamespaceRow) {
  const q = n.quotas.find((x) => x.name === "wemanageit-quota") ?? n.quotas[0];
  if (!q) return null;
  const parts: string[] = [];
  const show = (key: string, label: string) => {
    if (!q.hard[key]) return;
    parts.push(
      `${label} ${q.used[key] ? q.used[key] + " of " : ""}${q.hard[key]}`,
    );
  };
  show("requests.cpu", "CPU");
  show("cpu", "CPU");
  show("requests.memory", "memory");
  show("memory", "memory");
  show("pods", "pods");
  show("requests.storage", "storage");
  return parts.join(" · ");
}

export function NamespacesTab({
  cluster,
  me,
  settings,
  generation,
  onOpen,
  onChanged,
}: {
  cluster: string;
  me: Me | undefined;
  settings: ClusterSettings | undefined;
  generation: number;
  onOpen: (namespace: string) => void;
  onChanged: () => void;
}) {
  const base = `/environments/${cluster}/kubernetes`;
  const list = useKube<NamespaceList>(`${base}/namespaces`, [generation]);
  const [creating, setCreating] = useState(false),
    [limits, setLimits] = useState<NamespaceRow | null>(null),
    [access, setAccess] = useState<NamespaceRow | null>(null),
    [removing, setRemoving] = useState<NamespaceRow | null>(null),
    [notice, setNotice] = useState("");
  const admin = can(me, "manage");
  const done = (problem?: string) => {
    setNotice(problem ?? "");
    setCreating(false);
    setLimits(null);
    setAccess(null);
    setRemoving(null);
    void list.reload();
    onChanged();
  };
  const cap = list.data?.capacity;
  return (
    <>
      {cap && (
        <CapacityPanel
          base={base}
          capacity={cap}
          settings={settings}
          admin={admin}
          onSaved={done}
        />
      )}
      {settings?.defaultNamespaceAdminOnly && (
        <p className="notice" role="note">
          The default namespace is kept to cluster administrators.
        </p>
      )}
      {notice && (
        <p className="inline-error" role="alert">
          {notice}
        </p>
      )}
      <Panel
        title="Namespaces"
        flush
        meta={
          list.data ? (
            <>
              {list.data.namespaces.length} ·{" "}
              <Ago at={list.data.readAt} prefix="read " />
            </>
          ) : undefined
        }
        action={
          admin && (
            <button
              type="button"
              className="primary"
              onClick={() => setCreating(true)}
            >
              <Plus size={17} aria-hidden="true" />
              Create Namespace
            </button>
          )
        }
      >
        <Loading error={list.error} ready={!!list.data} what="namespaces">
          <div className="table-scroll" tabIndex={0} aria-label="Namespaces">
            <table>
              <thead>
                <tr>
                  <th scope="col">Namespace</th>
                  <th scope="col">Quota</th>
                  <th scope="col">Container Defaults</th>
                  <th scope="col">Who May Use It</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.data?.namespaces.map((n) => (
                  <tr key={n.name}>
                    <th scope="row">
                      <button
                        type="button"
                        className="row-link"
                        onClick={() => onOpen(n.name)}
                      >
                        {n.name}
                      </button>
                      <small className="row-detail">
                        {n.system ? "System · " : ""}
                        {n.phase === "Terminating" ? (
                          <Status tone="warn">Deleting</Status>
                        ) : (
                          <>
                            created <Ago at={n.created} />
                          </>
                        )}
                      </small>
                      {Object.keys(n.labels).filter(
                        (k) => !k.startsWith("kubernetes.io/"),
                      ).length > 0 && (
                        <small className="row-detail mono-cell">
                          {Object.entries(n.labels)
                            .filter(([k]) => !k.startsWith("kubernetes.io/"))
                            .map(([k, v]) => `${k}=${v}`)
                            .join(", ")}
                        </small>
                      )}
                    </th>
                    <td>
                      {quotaLine(n) ?? <Status tone="neutral">No quota</Status>}
                    </td>
                    <td>
                      {n.defaults ? (
                        [
                          n.defaults.requestCpu &&
                            `request ${n.defaults.requestCpu} CPU`,
                          n.defaults.requestMemory &&
                            `${n.defaults.requestMemory}`,
                          n.defaults.limitCpu &&
                            `limit ${n.defaults.limitCpu} CPU`,
                          n.defaults.limitMemory && `${n.defaults.limitMemory}`,
                        ]
                          .filter(Boolean)
                          .join(" · ") || "Set"
                      ) : (
                        <Status tone="neutral">None</Status>
                      )}
                    </td>
                    <td>
                      {n.access.length
                        ? n.access
                            .map(
                              (a) => `${a.name} (${roleWords[a.role].label})`,
                            )
                            .join(", ")
                        : "Cluster-wide roles only"}
                    </td>
                    <td>
                      <RowMenu
                        label={n.name}
                        actions={[
                          {
                            label: "Open Workloads",
                            onSelect: () => onOpen(n.name),
                          },
                          ...(admin
                            ? [
                                {
                                  label: "Quota and defaults",
                                  onSelect: () => setLimits(n),
                                },
                                {
                                  label: "Who may use it",
                                  onSelect: () => setAccess(n),
                                },
                                {
                                  label: "Delete Namespace",
                                  danger: true,
                                  disabled: n.system,
                                  reason: n.system
                                    ? "System namespaces cannot be deleted here."
                                    : undefined,
                                  onSelect: () => setRemoving(n),
                                },
                              ]
                            : []),
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Loading>
      </Panel>
      {creating && (
        <CreateNamespace
          base={base}
          onClose={() => setCreating(false)}
          onDone={done}
        />
      )}
      {limits && (
        <LimitsDialog
          base={base}
          namespace={limits}
          onClose={() => setLimits(null)}
          onDone={done}
        />
      )}
      {access && (
        <AccessDialog
          base={base}
          namespace={access}
          onClose={() => setAccess(null)}
          onDone={done}
        />
      )}
      {removing && (
        <DeleteNamespace
          base={base}
          namespace={removing}
          onClose={() => setRemoving(null)}
          onDone={done}
        />
      )}
    </>
  );
}

function CapacityPanel({
  base,
  capacity,
  settings,
  admin,
  onSaved,
}: {
  base: string;
  capacity: Capacity;
  settings: ClusterSettings | undefined;
  admin: boolean;
  onSaved: (problem?: string) => void;
}) {
  const [limit, setLimit] = useState(
      capacity.limit ? String(Math.round(capacity.limit * 100)) : "",
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const over = (part: number, whole: number) =>
    capacity.limit > 0 && part > whole * capacity.limit;
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!settings) return;
    setBusy(true);
    try {
      const r = await api<{ problem?: string }>(`${base}/settings`, "PUT", {
        ...settings,
        overcommitLimit: limit ? Number(limit) / 100 : 0,
      });
      setError("");
      onSaved(r.problem);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title="Capacity and Quotas">
      <MetricStrip
        label="Quota capacity"
        items={[
          {
            label: "CPU Promised",
            value: `${capacity.quotaCpu} of ${Math.round(capacity.cpu * 100) / 100}`,
            detail: (
              <Status
                tone={
                  over(capacity.quotaCpu, capacity.cpu)
                    ? "bad"
                    : capacity.quotaCpu > capacity.cpu
                      ? "warn"
                      : "good"
                }
              >
                {percent(capacity.quotaCpu, capacity.cpu)} of allocatable
              </Status>
            ),
          },
          {
            label: "Memory Promised",
            value: `${bytes(capacity.quotaMemory)} of ${bytes(capacity.memory)}`,
            detail: (
              <Status
                tone={
                  over(capacity.quotaMemory, capacity.memory)
                    ? "bad"
                    : capacity.quotaMemory > capacity.memory
                      ? "warn"
                      : "good"
                }
              >
                {percent(capacity.quotaMemory, capacity.memory)} of allocatable
              </Status>
            ),
          },
          {
            label: "Without a Quota",
            value: String(capacity.unbounded),
            detail:
              capacity.unbounded > 0
                ? "Namespaces that may use any amount"
                : "Every namespace is bounded",
          },
          {
            label: "Overcommit Limit",
            value: capacity.limit
              ? `${Math.round(capacity.limit * 100)}%`
              : "None",
            detail: capacity.limit
              ? "Quotas past it are refused"
              : "Quotas may promise any amount",
          },
        ]}
      />
      {admin && settings && (
        <form className="kube-inline-form" onSubmit={save}>
          <Field
            label="Overcommit limit (%)"
            keepHint
            hint="What all quotas may promise, as a share of node capacity. 100 means no overcommit; empty means no limit."
          >
            <input
              type="number"
              min={10}
              max={1000}
              step={5}
              value={limit}
              onChange={(e) => setLimit(e.target.value)}
            />
          </Field>
          <button type="submit" disabled={busy}>
            Save Limit
          </button>
          <ErrorBox error={error} />
        </form>
      )}
    </Panel>
  );
}

function QuotaFields({
  quota,
  defaults,
  onQuota,
  onDefaults,
}: {
  quota: Quota;
  defaults: Defaults;
  onQuota: (q: Quota) => void;
  onDefaults: (d: Defaults) => void;
}) {
  const text = (
    key: keyof Quota,
    label: string,
    placeholder: string,
    hint?: string,
  ) => (
    <Field helpDoc="kubernetes" label={label} hint={hint}>
      <input
        value={String(quota[key] || "")}
        placeholder={placeholder}
        onChange={(e) =>
          onQuota({
            ...quota,
            [key]:
              typeof quota[key] === "number"
                ? Number(e.target.value) || 0
                : e.target.value.trim(),
          })
        }
      />
    </Field>
  );
  const def = (key: keyof Defaults, label: string, placeholder: string) => (
    <Field label={label}>
      <input
        value={defaults[key]}
        placeholder={placeholder}
        onChange={(e) =>
          onDefaults({ ...defaults, [key]: e.target.value.trim() })
        }
      />
    </Field>
  );
  return (
    <>
      <fieldset className="kube-fieldset">
        <legend>Quota</legend>
        <p className="muted">
          <HelpTip as="span" doc="kubernetes">
            The most the namespace may use in total.{" "}
          </HelpTip>
          Empty is unlimited.
        </p>
        <div className="form-grid">
          {text("cpu", "CPU requested", "4", "Cores, or millicores like 500m")}
          {text("memory", "Memory requested", "8Gi")}
          {text("limitsCpu", "CPU limits", "8")}
          {text("limitsMemory", "Memory limits", "16Gi")}
          {text("storage", "Storage claimed", "100Gi")}
          {text("pods", "Pods", "50")}
          {text("services", "Services", "20")}
          {text("claims", "Volume claims", "10")}
        </div>
      </fieldset>
      <fieldset className="kube-fieldset">
        <legend>Container defaults</legend>
        <HelpTip doc="kubernetes" className="muted">
          What a container gets when its manifest names no requests or limits,
          and the most one container may ask for.
        </HelpTip>
        <div className="form-grid">
          {def("requestCpu", "Default CPU request", "100m")}
          {def("requestMemory", "Default memory request", "128Mi")}
          {def("limitCpu", "Default CPU limit", "500m")}
          {def("limitMemory", "Default memory limit", "512Mi")}
          {def("maxCpu", "Largest CPU per container", "2")}
          {def("maxMemory", "Largest memory per container", "4Gi")}
        </div>
      </fieldset>
    </>
  );
}

type AccessRow = { principal: string; role: ClusterRole };

function AccessRows({
  rows,
  onChange,
}: {
  rows: AccessRow[];
  onChange: (rows: AccessRow[]) => void;
}) {
  const { groups, people } = usePrincipals();
  return (
    <fieldset className="kube-fieldset">
      <legend>Who may use it</legend>
      <HelpTip doc="kubernetes" className="muted">
        People and groups with a role in this namespace only. Cluster
        administrators and cluster-wide roles reach it anyway.
      </HelpTip>
      {rows.map((r, i) => (
        <div className="kube-access-row" key={i}>
          <select
            aria-label="Person or group"
            required
            value={r.principal}
            onChange={(e) =>
              onChange(
                rows.map((x, j) =>
                  j === i ? { ...x, principal: e.target.value } : x,
                ),
              )
            }
          >
            <option value="">Choose…</option>
            <optgroup label="Groups">
              {groups.map((g) => (
                <option key={g.value} value={g.value}>
                  {g.label}
                </option>
              ))}
            </optgroup>
            <optgroup label="People">
              {people.map((p) => (
                <option key={p.value} value={p.value}>
                  {p.label}
                </option>
              ))}
            </optgroup>
          </select>
          <select
            aria-label="Role"
            value={r.role}
            onChange={(e) =>
              onChange(
                rows.map((x, j) =>
                  j === i ? { ...x, role: e.target.value as ClusterRole } : x,
                ),
              )
            }
          >
            {(["helpdesk", "operator", "user"] as ClusterRole[]).map((role) => (
              <option key={role} value={role}>
                {roleWords[role].label}
              </option>
            ))}
          </select>
          <button
            type="button"
            className="icon-button"
            aria-label="Remove this person or group"
            onClick={() => onChange(rows.filter((_, j) => j !== i))}
          >
            <Trash2 size={16} aria-hidden="true" />
          </button>
        </div>
      ))}
      <button
        type="button"
        onClick={() => onChange([...rows, { principal: "", role: "user" }])}
      >
        <Plus size={17} aria-hidden="true" />
        Add Person or Group
      </button>
    </fieldset>
  );
}

function CreateNamespace({
  base,
  onClose,
  onDone,
}: {
  base: string;
  onClose: () => void;
  onDone: (problem?: string) => void;
}) {
  const [name, setName] = useState(""),
    [labels, setLabels] = useState(""),
    [quota, setQuota] = useState(emptyQuota),
    [defaults, setDefaults] = useState(emptyDefaults),
    [rows, setRows] = useState<AccessRow[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const parsed: Record<string, string> = {};
    for (const line of labels
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean)) {
      const [k, ...v] = line.split("=");
      parsed[k.trim()] = v.join("=").trim();
    }
    setBusy(true);
    try {
      const r = await api<{ problem?: string }>(`${base}/namespaces`, "POST", {
        name,
        labels: parsed,
        quota,
        defaults,
        access: rows,
      });
      onDone(r.problem);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Namespace" onClose={onClose} wide>
      <form onSubmit={submit}>
        <Field
          helpDoc="kubernetes"
          label="Name"
          hint="Lower-case letters, digits and dashes, up to 63 characters."
        >
          <input
            required
            pattern="[a-z0-9]([-a-z0-9]*[a-z0-9])?"
            maxLength={63}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Labels" hint="One key=value per line. Optional.">
          <textarea
            rows={2}
            value={labels}
            onChange={(e) => setLabels(e.target.value)}
          />
        </Field>
        <QuotaFields
          quota={quota}
          defaults={defaults}
          onQuota={setQuota}
          onDefaults={setDefaults}
        />
        <AccessRows rows={rows} onChange={setRows} />
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create Namespace
          </button>
        </div>
      </form>
    </Modal>
  );
}

function LimitsDialog({
  base,
  namespace,
  onClose,
  onDone,
}: {
  base: string;
  namespace: NamespaceRow;
  onClose: () => void;
  onDone: () => void;
}) {
  const [quota, setQuota] = useState(namespace.quota ?? emptyQuota),
    [defaults, setDefaults] = useState(namespace.defaults ?? emptyDefaults),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const others = namespace.quotas.filter((q) => q.name !== "wemanageit-quota");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`${base}/namespaces/${namespace.name}/limits`, "PUT", {
        quota,
        defaults,
      });
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={`Quota and Defaults · ${namespace.name}`}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit}>
        {others.length > 0 && (
          <p className="notice" role="note">
            Also limited by {others.map((q) => q.name).join(", ")}, set outside
            WeManageIt. The strictest quota wins.
          </p>
        )}
        <QuotaFields
          quota={quota}
          defaults={defaults}
          onQuota={setQuota}
          onDefaults={setDefaults}
        />
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}

function AccessDialog({
  base,
  namespace,
  onClose,
  onDone,
}: {
  base: string;
  namespace: NamespaceRow;
  onClose: () => void;
  onDone: (problem?: string) => void;
}) {
  const [rows, setRows] = useState<AccessRow[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  // Entries are shown by name; their principals come from the access list.
  useEffect(() => {
    api<{ entries: { id: string; principal: string; role: ClusterRole }[] }>(
      `${base}/access`,
    )
      .then((v) =>
        setRows(
          namespace.access
            .map((a) => v.entries.find((e) => e.id === a.entry))
            .filter(
              (e): e is NonNullable<typeof e> => !!e && e.role !== "admin",
            )
            .map((e) => ({ principal: e.principal, role: e.role })),
        ),
      )
      .catch((e) => setError(message(e)));
  }, [namespace.name]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const r = await api<{ problem?: string }>(
        `${base}/namespaces/${namespace.name}/access`,
        "PUT",
        { access: rows },
      );
      onDone(r.problem);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Who May Use ${namespace.name}`} onClose={onClose}>
      <form onSubmit={submit}>
        <AccessRows rows={rows} onChange={setRows} />
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Access
          </button>
        </div>
      </form>
    </Modal>
  );
}

function DeleteNamespace({
  base,
  namespace,
  onClose,
  onDone,
}: {
  base: string;
  namespace: NamespaceRow;
  onClose: () => void;
  onDone: (problem?: string) => void;
}) {
  const [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const r = await api<{ problem?: string }>(
        `${base}/namespaces/${namespace.name}?confirm=${encodeURIComponent(typed)}`,
        "DELETE",
      );
      onDone(r.problem);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Delete Namespace ${namespace.name}`} onClose={onClose}>
      <form onSubmit={submit}>
        <p>
          Kubernetes deletes everything in <strong>{namespace.name}</strong>:
          its workloads, pods, Services, ConfigMaps, Secrets and volume claims.
          Volumes whose reclaim policy is Delete lose their data. This cannot be
          undone. People with access only to this namespace lose it.
        </p>
        <Field label={`Type ${namespace.name} to confirm`}>
          <input
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            autoComplete="off"
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="danger"
            disabled={busy || typed !== namespace.name}
          >
            Delete Namespace
          </button>
        </div>
      </form>
    </Modal>
  );
}
