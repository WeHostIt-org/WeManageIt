import { useEffect, useState, type FormEvent } from "react";
import { Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { GuestUpdates } from "./GuestUpdates";
import { GuestBackups } from "./GuestBackups";

type Integration = {
  id: string;
  name: string;
  url: string;
  tokenId: string;
  fingerprint: string;
  version: number;
  discoveredAt: string | null;
  error: string;
  nodes: number;
  guests: number;
};
type Volume = { key: string; storage: string; volume: string; size: string };
type Inventory = {
  discoveredAt: string;
  nodes: {
    name: string;
    status: string;
    cpu: number;
    maxCpu: number;
    mem: number;
    maxMem: number;
    uptime: number;
  }[];
  guests: {
    vmid: number;
    name: string;
    type: string;
    node: string;
    status: string;
    template: boolean;
    cpu: number;
    maxCpu: number;
    mem: number;
    maxMem: number;
    disk: number;
    maxDisk: number;
    uptime: number;
    tags: string[];
    volumes: Volume[];
    configOk: boolean;
  }[];
  storage: {
    name: string;
    node: string;
    type: string;
    content: string;
    status: string;
    shared: boolean;
    used: number;
    total: number;
    guests: number[];
  }[];
};

const gib = (n: number) =>
  (n / 1024 ** 3).toFixed(n < 10 * 1024 ** 3 ? 1 : 0) + " GiB";
const percent = (part: number, whole: number) =>
  whole ? Math.round((part / whole) * 100) + "%" : "—";

// Proxmox discovers Proxmox VE clusters' nodes, virtual machines, LXC
// containers and storage through read-only API tokens.
export default function Proxmox() {
  const [items, setItems] = useState<Integration[] | null>(null),
    [selected, setSelected] = useState(""),
    [inventory, setInventory] = useState<Inventory | null>(null),
    [editing, setEditing] = useState<Integration | null | undefined>(undefined),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      const list = await api<Integration[]>("/proxmox");
      setItems(list);
      if (!selected && list[0]) setSelected(list[0].id);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  useEffect(() => {
    setInventory(null);
    if (!selected) return;
    void api<Inventory>(`/proxmox/${selected}/inventory`)
      .then(setInventory)
      .catch(() => {});
  }, [selected]);
  async function discover() {
    setBusy(true);
    try {
      setInventory(
        await api<Inventory>(`/proxmox/${selected}/discover`, "POST"),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      void load();
    }
  }
  const current = items?.find((i) => i.id === selected);
  return (
    <>
      <SectionTitle
        eyebrow="VIRTUALIZATION"
        title="Proxmox"
        description="Proxmox VE clusters' nodes, virtual machines, LXC containers and storage, read with a scoped API token."
      />
      <div className="toolbar">
        {items && items.length > 0 && (
          <select
            aria-label="Cluster"
            value={selected}
            onChange={(e) => setSelected(e.target.value)}
          >
            {items.map((i) => (
              <option key={i.id} value={i.id}>
                {i.name}
              </option>
            ))}
          </select>
        )}
        {current && (
          <>
            <button disabled={busy} onClick={() => void discover()}>
              <RefreshCw size={16} />
              {busy ? "Discovering…" : "Discover"}
            </button>
            <button
              className="icon-button"
              aria-label={"Edit " + current.name}
              onClick={() => setEditing(current)}
            >
              <Pencil size={16} />
            </button>
            <button
              className="icon-button"
              aria-label={"Delete " + current.name}
              onClick={async () => {
                if (!confirm("Remove " + current.name + " from WeManageIt?"))
                  return;
                await api(`/proxmox/${current.id}`, "DELETE");
                setSelected("");
                void load();
              }}
            >
              <Trash2 size={16} />
            </button>
          </>
        )}
        <button className="primary" onClick={() => setEditing(null)}>
          <Plus size={17} />
          Add Cluster
        </button>
      </div>
      <ErrorBox error={error} />
      {items?.length === 0 && (
        <Empty title="No Proxmox Clusters Yet">
          Add a cluster with an API token that has the PVEAuditor role: it
          reads, and cannot change, anything.
        </Empty>
      )}
      {current?.error && (
        <p className="notice" role="note">
          The last discovery failed: {current.error}
        </p>
      )}
      {current && !inventory && (
        <p className="muted">
          Not discovered yet. Discover reads the cluster now.
        </p>
      )}
      {inventory && (
        <>
          <p className="muted">
            Discovered {new Date(inventory.discoveredAt).toLocaleString()}.
          </p>
          <section aria-label="Nodes">
            <h3>Nodes</h3>
            <div className="table-wrap">
              <table aria-label="Proxmox nodes">
                <thead>
                  <tr>
                    <th>NODE</th>
                    <th>STATUS</th>
                    <th>CPU</th>
                    <th>MEMORY</th>
                  </tr>
                </thead>
                <tbody>
                  {inventory.nodes.map((n) => (
                    <tr key={n.name}>
                      <td>{n.name}</td>
                      <td>
                        <Badge tone={n.status === "online" ? "good" : "bad"}>
                          {n.status}
                        </Badge>
                      </td>
                      <td>
                        {Math.round(n.cpu * 100)}% of {n.maxCpu}
                      </td>
                      <td>
                        {gib(n.mem)} of {gib(n.maxMem)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
          <section aria-label="Guests">
            <h3>Virtual Machines and Containers</h3>
            <div className="table-wrap">
              <table aria-label="Proxmox guests">
                <thead>
                  <tr>
                    <th>GUEST</th>
                    <th>STATUS</th>
                    <th>USE</th>
                    <th>STORAGE</th>
                  </tr>
                </thead>
                <tbody>
                  {inventory.guests.map((g) => (
                    <tr key={g.vmid}>
                      <td>
                        <strong>
                          {g.vmid} {g.name}
                        </strong>
                        <small>
                          {g.type === "qemu"
                            ? "Virtual machine"
                            : "LXC container"}{" "}
                          on {g.node}
                          {g.tags.length > 0 && " · " + g.tags.join(", ")}
                        </small>
                      </td>
                      <td>
                        <Badge
                          tone={
                            g.template
                              ? "neutral"
                              : g.status === "running"
                                ? "good"
                                : "warn"
                          }
                        >
                          {g.template ? "template" : g.status}
                        </Badge>
                      </td>
                      <td>
                        {g.status === "running"
                          ? `${Math.round(g.cpu * 100)}% of ${g.maxCpu} CPUs · ${gib(g.mem)} of ${gib(g.maxMem)}`
                          : `${g.maxCpu} CPUs · ${gib(g.maxMem)}`}
                      </td>
                      <td>
                        {g.volumes.map((v) => (
                          <small key={v.key} className="mono">
                            {v.key}: {v.storage}
                            {v.size && " · " + v.size}
                          </small>
                        ))}
                        {!g.configOk && (
                          <small className="muted">
                            Not readable with this token
                          </small>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
          <GuestUpdates cluster={selected} guests={inventory.guests} />
          <GuestBackups
            cluster={selected}
            guests={inventory.guests}
            storage={inventory.storage}
          />
          <section aria-label="Storage">
            <h3>Storage</h3>
            <div className="table-wrap">
              <table aria-label="Proxmox storage">
                <thead>
                  <tr>
                    <th>STORAGE</th>
                    <th>USED</th>
                    <th>GUESTS</th>
                  </tr>
                </thead>
                <tbody>
                  {inventory.storage.map((s) => (
                    <tr key={s.node + "/" + s.name}>
                      <td>
                        <strong>{s.name}</strong>
                        <small>
                          {s.type} on{" "}
                          {s.shared ? "every node (shared)" : s.node} ·{" "}
                          {s.content}
                        </small>
                      </td>
                      <td>
                        {gib(s.used)} of {gib(s.total)} (
                        {percent(s.used, s.total)})
                      </td>
                      <td>{s.guests.length ? s.guests.join(", ") : "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
        </>
      )}
      {editing !== undefined && (
        <Editor
          integration={editing}
          onClose={() => setEditing(undefined)}
          onSaved={(id) => {
            setEditing(undefined);
            setSelected(id);
            void load();
          }}
        />
      )}
    </>
  );
}

function Editor({
  integration,
  onClose,
  onSaved,
}: {
  integration: Integration | null;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [name, setName] = useState(integration?.name ?? ""),
    [url, setUrl] = useState(integration?.url ?? ""),
    [tokenId, setTokenId] = useState(integration?.tokenId ?? ""),
    [secret, setSecret] = useState(""),
    [fingerprint, setFingerprint] = useState(integration?.fingerprint ?? ""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = {
        name,
        url,
        tokenId,
        tokenSecret: secret,
        fingerprint,
        version: integration?.version ?? 0,
      };
      const res = integration
        ? await api<{ id: string }>(`/proxmox/${integration.id}`, "PUT", body)
        : await api<{ id: string }>("/proxmox", "POST", body);
      onSaved(res.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={integration ? "Edit " + integration.name : "Add a Proxmox Cluster"}
      onClose={onClose}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <p className="muted">
          Create an API token for a user with the PVEAuditor role on /, with
          privilege separation off or the same role on the token. It can read
          the cluster's inventory and change nothing.
        </p>
        <Field label="Name">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field label="Address" hint="Such as https://pve.example.org:8006.">
          <input
            className="mono"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            required
          />
        </Field>
        <Field
          label="Token ID"
          hint="user@realm!name, such as wemanageit@pve!discovery."
        >
          <input
            className="mono"
            value={tokenId}
            onChange={(e) => setTokenId(e.target.value)}
            required
          />
        </Field>
        <Field label="Token secret">
          <input
            type="password"
            autoComplete="new-password"
            value={secret}
            placeholder={integration ? "Saved · leave empty to keep" : ""}
            onChange={(e) => setSecret(e.target.value)}
            required={!integration}
          />
        </Field>
        <Field
          label="Certificate fingerprint"
          hint="SHA-256, for a self-signed cluster certificate (Datacenter → nodes → Certificates). Empty: trust public certificates."
        >
          <input
            className="mono"
            value={fingerprint}
            onChange={(e) => setFingerprint(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}
