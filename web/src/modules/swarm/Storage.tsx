import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status, bytes, type Tone } from "../../components/workspace";
import { Confirm, type Access } from "./Services";
import { pairs } from "./types";
import { HelpTip } from "../../components/HelpTip";

type SwarmNetwork = {
  id: string;
  name: string;
  driver: string;
  attachable: boolean;
  internal: boolean;
  encrypted: boolean;
  ingress: boolean;
  subnets: { subnet: string; gateway?: string }[];
  labels: Record<string, string>;
  stack?: string;
  services: string[];
};

export function NetworksTab({
  swarm,
  access,
}: {
  swarm: string;
  access: Access;
}) {
  const [list, setList] = useState<SwarmNetwork[] | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [creating, setCreating] = useState(false),
    [removing, setRemoving] = useState<SwarmNetwork | null>(null);
  const base = `/swarms/${swarm}/networks`;
  async function load() {
    try {
      setList(await api<SwarmNetwork[]>(base));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [base]);
  return (
    <>
      <div className="swarm-toolbar">
        <span className="spacer" />
        <button type="button" onClick={() => void load()}>
          <RefreshCw size={17} aria-hidden="true" />
          Refresh
        </button>
        {access.admin && (
          <button
            type="button"
            className="primary"
            onClick={() => setCreating(true)}
          >
            <Plus size={17} aria-hidden="true" />
            Create Overlay Network
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <Panel
        title="Overlay Networks"
        flush
        meta={
          <HelpTip as="span" doc="swarm">
            Span every node; services reach each other by name
          </HelpTip>
        }
      >
        {!list && !error && (
          <LoadingPlaceholder label="Reading networks…" inset />
        )}
        {list && (
          <div className="table-scroll" tabIndex={0} aria-label="Networks">
            <table>
              <thead>
                <tr>
                  <th scope="col">Network</th>
                  <th scope="col">Services</th>
                  <th scope="col">Subnets</th>
                  <th scope="col">Settings</th>
                  {access.admin && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {list.map((n) => (
                  <tr key={n.id}>
                    <th scope="row">
                      {n.name}
                      <small className="row-detail">
                        {[
                          n.ingress ? "Routing mesh" : n.driver,
                          n.stack && `stack ${n.stack}`,
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </small>
                    </th>
                    <td>
                      {n.services.length ? (
                        n.services.join(", ")
                      ) : (
                        <Status tone="neutral">Unused</Status>
                      )}
                    </td>
                    <td className="mono-cell">
                      {n.subnets
                        .map(
                          (s) =>
                            s.subnet + (s.gateway ? ` via ${s.gateway}` : ""),
                        )
                        .join(", ") || "Assigned by Docker"}
                    </td>
                    <td>
                      {[
                        n.attachable && "Attachable",
                        n.internal && "Internal",
                        n.encrypted && "Encrypted",
                      ]
                        .filter(Boolean)
                        .join(" · ") || "—"}
                    </td>
                    {access.admin && (
                      <td>
                        {!n.ingress && (
                          <button
                            type="button"
                            className="text-button"
                            disabled={n.services.length > 0}
                            title={
                              n.services.length
                                ? "Detach its services first"
                                : undefined
                            }
                            onClick={() => setRemoving(n)}
                            aria-label={`Remove ${n.name}`}
                          >
                            Remove
                          </button>
                        )}
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {creating && (
        <CreateNetwork
          base={base}
          onClose={() => setCreating(false)}
          onDone={(name, warning) => {
            setCreating(false);
            setNotice(
              `Created ${name}.${warning ? " Docker warned: " + warning : ""}`,
            );
            void load();
          }}
        />
      )}
      {removing && (
        <Confirm
          title={`Remove ${removing.name}`}
          text="Removes the network from every node. No service uses it."
          action="Remove network"
          danger
          run={() =>
            api(`${base}/${encodeURIComponent(removing.name)}`, "DELETE")
          }
          onClose={() => setRemoving(null)}
          onDone={() => {
            setRemoving(null);
            void load();
          }}
        />
      )}
    </>
  );
}

function CreateNetwork({
  base,
  onClose,
  onDone,
}: {
  base: string;
  onClose: () => void;
  onDone: (name: string, warning: string) => void;
}) {
  const [form, setForm] = useState({
      name: "",
      attachable: true,
      internal: false,
      encrypted: false,
      subnet: "",
      gateway: "",
    }),
    [labels, setLabels] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const out = await api<{ warning: string }>(base, "POST", {
        name: form.name,
        attachable: form.attachable,
        internal: form.internal,
        encrypted: form.encrypted,
        subnets: form.subnet
          ? [{ subnet: form.subnet, gateway: form.gateway }]
          : [],
        labels: pairs("labels", labels),
      });
      onDone(form.name, out.warning);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Overlay Network" onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              required
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Subnet" hint="Optional CIDR, such as 10.20.0.0/24.">
            <input
              value={form.subnet}
              onChange={(e) => set({ subnet: e.target.value })}
            />
          </Field>
          <Field label="Gateway" hint="Inside the subnet.">
            <input
              value={form.gateway}
              disabled={!form.subnet}
              onChange={(e) => set({ gateway: e.target.value })}
            />
          </Field>
        </div>
        <fieldset className="swarm-choice">
          <legend>Settings</legend>
          {(
            [
              [
                "attachable",
                "Attachable",
                "Standalone containers can join, not only services.",
              ],
              [
                "internal",
                "Internal",
                "No traffic to or from outside the network.",
              ],
              [
                "encrypted",
                "Encrypted",
                "Encrypts traffic between nodes with IPsec, at some cost in speed.",
              ],
            ] as const
          ).map(([key, label, help]) => (
            <label className="check" key={key}>
              <input
                type="checkbox"
                checked={form[key]}
                onChange={(e) => set({ [key]: e.target.checked })}
              />
              <span>
                <strong>{label}</strong>
                <small className="row-detail">{help}</small>
              </span>
            </label>
          ))}
        </fieldset>
        <Field label="Labels" hint="key=value, one per line.">
          <textarea
            className="mono"
            rows={3}
            value={labels}
            onChange={(e) => setLabels(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create Network
          </button>
        </div>
      </form>
    </Modal>
  );
}

type ClusterVolume = {
  name: string;
  id: string;
  driver: string;
  group?: string;
  scope: string;
  sharing: string;
  availability: "active" | "pause" | "drain";
  requiredBytes?: number;
  limitBytes?: number;
  capacityBytes?: number;
  published: { node: string; state: string }[];
  labels: Record<string, string>;
  services: string[];
};

type Volumes = {
  cluster: ClusterVolume[];
  local: { name: string; services: string[] }[];
  supported: boolean;
};

const availabilityTone: Record<ClusterVolume["availability"], Tone> = {
  active: "good",
  pause: "warn",
  drain: "neutral",
};

const sharingWord: Record<string, string> = {
  none: "one task",
  readonly: "read-only by many",
  onewriter: "one writer, many readers",
  all: "read-write by many",
};

export function VolumesTab({
  swarm,
  access,
}: {
  swarm: string;
  access: Access;
}) {
  const [data, setData] = useState<Volumes | null>(null),
    [error, setError] = useState(""),
    [creating, setCreating] = useState(false),
    [removing, setRemoving] = useState<ClusterVolume | null>(null);
  const base = `/swarms/${swarm}/volumes`;
  async function load() {
    try {
      setData(await api<Volumes>(base));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [base]);
  async function availability(v: ClusterVolume, next: string) {
    try {
      await api(`${base}/${encodeURIComponent(v.name)}`, "PUT", {
        availability: next,
      });
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <div className="swarm-toolbar">
        <span className="spacer" />
        <button type="button" onClick={() => void load()}>
          <RefreshCw size={17} aria-hidden="true" />
          Refresh
        </button>
        {access.admin && data?.supported && (
          <button
            type="button"
            className="primary"
            onClick={() => setCreating(true)}
          >
            <Plus size={17} aria-hidden="true" />
            Create Cluster Volume
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {data && !data.supported && (
        <p className="notice" role="status">
          Cluster volumes need Docker 23 or later on the manager. Local volumes
          services mount are still listed.
        </p>
      )}
      <Panel
        title="Cluster Volumes"
        flush
        meta={
          <HelpTip as="span" doc="swarm">
            CSI volumes the Swarm schedules with their tasks
          </HelpTip>
        }
      >
        {!data && !error && (
          <LoadingPlaceholder label="Reading volumes…" inset />
        )}
        {data?.cluster.length === 0 && (
          <p className="panel-note">
            No cluster volumes. They need a CSI plugin on the nodes.
          </p>
        )}
        {data && data.cluster.length > 0 && (
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Cluster volumes"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Volume</th>
                  <th scope="col">Availability</th>
                  <th scope="col">Access</th>
                  <th scope="col">Size</th>
                  <th scope="col">Published on</th>
                  <th scope="col">Used by</th>
                  {access.admin && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {data.cluster.map((v) => (
                  <tr key={v.name}>
                    <th scope="row">
                      {v.name}
                      <small className="row-detail">
                        {[v.driver, v.group && `group ${v.group}`]
                          .filter(Boolean)
                          .join(" · ")}
                      </small>
                    </th>
                    <td>
                      <Status tone={availabilityTone[v.availability]}>
                        {v.availability === "active"
                          ? "Active"
                          : v.availability === "pause"
                            ? "Paused"
                            : "Drained"}
                      </Status>
                    </td>
                    <td>
                      {v.scope === "multi" ? "Many nodes" : "One node"}
                      <small className="row-detail">
                        {sharingWord[v.sharing] ?? v.sharing}
                      </small>
                    </td>
                    <td>
                      {v.capacityBytes
                        ? bytes(v.capacityBytes)
                        : v.requiredBytes || v.limitBytes
                          ? `${v.requiredBytes ? bytes(v.requiredBytes) : "0"}–${v.limitBytes ? bytes(v.limitBytes) : "∞"}`
                          : "Unknown"}
                    </td>
                    <td>
                      {v.published
                        .map((p) => `${p.node} (${p.state})`)
                        .join(", ") || "Not published"}
                    </td>
                    <td>{v.services.join(", ") || "—"}</td>
                    {access.admin && (
                      <td>
                        <div className="swarm-row-actions">
                          <select
                            aria-label={`Availability of ${v.name}`}
                            value={v.availability}
                            onChange={(e) =>
                              void availability(v, e.target.value)
                            }
                          >
                            <option value="active">Active</option>
                            <option value="pause">Pause</option>
                            <option value="drain">Drain</option>
                          </select>
                          <button
                            type="button"
                            onClick={() => setRemoving(v)}
                            aria-label={`Remove ${v.name}`}
                          >
                            Remove
                          </button>
                        </div>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel
        title="Local Volumes in Services"
        flush
        meta={
          <HelpTip as="span" doc="swarm">
            Each node running a task has its own copy
          </HelpTip>
        }
      >
        {data && data.local.length === 0 && (
          <p className="panel-note">No service mounts a local named volume.</p>
        )}
        {data && data.local.length > 0 && (
          <div className="table-scroll" tabIndex={0} aria-label="Local volumes">
            <table>
              <thead>
                <tr>
                  <th scope="col">Volume</th>
                  <th scope="col">Mounted by</th>
                </tr>
              </thead>
              <tbody>
                {data.local.map((v) => (
                  <tr key={v.name}>
                    <th scope="row">{v.name}</th>
                    <td>{v.services.join(", ")}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {creating && (
        <CreateVolume
          base={base}
          onClose={() => setCreating(false)}
          onDone={() => {
            setCreating(false);
            void load();
          }}
        />
      )}
      {removing && (
        <Confirm
          title={`Remove ${removing.name}`}
          text={
            removing.availability === "drain"
              ? "Removes the cluster volume and, depending on its CSI plugin, its data. This cannot be undone."
              : "This volume is not drained, so tasks may still use it. Removing it by force can lose data. This cannot be undone."
          }
          action={
            removing.availability === "drain"
              ? "Remove volume"
              : "Remove by force"
          }
          danger
          run={() =>
            api(
              `${base}/${encodeURIComponent(removing.name)}${removing.availability === "drain" ? "" : "?force=1"}`,
              "DELETE",
            )
          }
          onClose={() => setRemoving(null)}
          onDone={() => {
            setRemoving(null);
            void load();
          }}
        />
      )}
    </>
  );
}

function CreateVolume({
  base,
  onClose,
  onDone,
}: {
  base: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({
      name: "",
      driver: "",
      group: "",
      scope: "single",
      sharing: "none",
      required: 0,
      limit: 0,
    }),
    [options, setOptions] = useState(""),
    [labels, setLabels] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });
  const GiB = 2 ** 30;
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(base, "POST", {
        name: form.name,
        driver: form.driver,
        group: form.group,
        scope: form.scope,
        sharing: form.sharing,
        requiredBytes: Math.round(form.required * GiB),
        limitBytes: Math.round(form.limit * GiB),
        options: pairs("driver options", options),
        labels: pairs("labels", labels),
      });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Cluster Volume" onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              required
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="swarm"
            label="CSI plugin"
            hint="The plugin installed on the nodes, such as democratic-csi:latest."
          >
            <input
              required
              value={form.driver}
              onChange={(e) => set({ driver: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="swarm"
            label="Group"
            hint="Optional. Services can ask for any volume of a group."
          >
            <input
              value={form.group}
              onChange={(e) => set({ group: e.target.value })}
            />
          </Field>
          <Field label="Used on">
            <select
              value={form.scope}
              onChange={(e) => set({ scope: e.target.value })}
            >
              <option value="single">One node at a time</option>
              <option value="multi">Many nodes</option>
            </select>
          </Field>
          <Field label="Shared by">
            <select
              value={form.sharing}
              onChange={(e) => set({ sharing: e.target.value })}
            >
              <option value="none">One task</option>
              <option value="readonly">Many tasks, read-only</option>
              <option value="onewriter">One writer, many readers</option>
              <option value="all">Many tasks, read-write</option>
            </select>
          </Field>
          <Field label="Size at least" hint="GiB. 0 leaves it to the plugin.">
            <input
              type="number"
              min={0}
              step={0.5}
              value={form.required}
              onChange={(e) => set({ required: Number(e.target.value) })}
            />
          </Field>
          <Field label="Size at most" hint="GiB. 0 is no limit.">
            <input
              type="number"
              min={0}
              step={0.5}
              value={form.limit}
              onChange={(e) => set({ limit: Number(e.target.value) })}
            />
          </Field>
        </div>
        <div className="form-grid">
          <Field label="Driver options" hint="key=value, one per line.">
            <textarea
              className="mono"
              rows={3}
              value={options}
              onChange={(e) => setOptions(e.target.value)}
            />
          </Field>
          <Field label="Labels" hint="key=value, one per line.">
            <textarea
              className="mono"
              rows={3}
              value={labels}
              onChange={(e) => setLabels(e.target.value)}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create Volume
          </button>
        </div>
      </form>
    </Modal>
  );
}
