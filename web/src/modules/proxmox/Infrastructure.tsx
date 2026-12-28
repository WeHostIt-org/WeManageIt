import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { formatTime } from "../../lib/datetime";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import { JobDialog, type Job } from "../jobs/Executions";
import {
  bytes,
  defaultAllows,
  percent,
  ruleSummary,
  scopeConfirm,
  scopeLabel,
  storageTone,
  type ContentItem,
  type FirewallLevel,
  type FirewallRule,
  type Inventory,
  type NATStatus,
  type NodeNetwork,
  type NodeStorage,
  type SDN,
  type StorageDefinition,
} from "./model";
import "./proxmox.css";

// TypedConfirm asks to type a name before a destructive change.
export function TypedConfirm({
  title,
  name,
  children,
  action,
  onConfirm,
  onClose,
}: {
  title: string;
  name: string;
  children: React.ReactNode;
  action: string;
  onConfirm: (typed: string) => Promise<void>;
  onClose: () => void;
}) {
  const [typed, setTyped] = useState(""),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await onConfirm(typed.trim());
      onClose();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <form onSubmit={submit}>
        {children}
        <Field label={`Type ${name} to Confirm`}>
          <input
            value={typed}
            autoComplete="off"
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="danger"
            type="submit"
            disabled={typed.trim() !== name}
          >
            {action}
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function NodePicker({
  nodes,
  node,
  onChange,
}: {
  nodes: string[];
  node: string;
  onChange: (n: string) => void;
}) {
  return (
    <Field label="Node">
      <select value={node} onChange={(e) => onChange(e.target.value)}>
        {nodes.map((n) => (
          <option key={n}>{n}</option>
        ))}
      </select>
    </Field>
  );
}

const storageTypes: Record<string, string> = {
  dir: "Directory",
  nfs: "NFS",
  cifs: "CIFS",
  lvmthin: "LVM-Thin",
  zfspool: "ZFS",
  pbs: "Proxmox Backup Server",
};

const contentLabels: Record<string, string> = {
  iso: "ISO Image",
  vztmpl: "Container Template",
  backup: "Backup",
  snippets: "Snippet",
  import: "Import",
};

// StoragePanel lists each node's storage with free space and content,
// downloads and uploads files, and manages storage definitions.
export function StoragePanel({
  cluster,
  inventory,
}: {
  cluster: string;
  inventory: Inventory;
}) {
  const nodes = inventory.nodes.map((n) => n.name);
  const [node, setNode] = useState(nodes[0] ?? ""),
    [items, setItems] = useState<NodeStorage[] | null>(null),
    [open, setOpen] = useState(""),
    [content, setContent] = useState<ContentItem[] | null>(null),
    [defs, setDefs] = useState<StorageDefinition[] | null>(null),
    [removing, setRemoving] = useState<ContentItem | null>(null),
    [removingDef, setRemovingDef] = useState(""),
    [download, setDownload] = useState(false),
    [adding, setAdding] = useState(false),
    [job, setJob] = useState(""),
    [error, setError] = useState("");
  const picker = useRef<HTMLInputElement>(null);
  const base = `/proxmox/${cluster}`;
  async function load() {
    try {
      setItems(await api<NodeStorage[]>(`${base}/nodes/${node}/storage`));
      setDefs(await api<StorageDefinition[]>(`${base}/storage-definitions`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function loadContent(storage: string) {
    setOpen(storage);
    setContent(null);
    try {
      setContent(
        await api<ContentItem[]>(
          `${base}/nodes/${node}/storage/${storage}/content`,
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setOpen("");
    if (node) void load();
  }, [node, cluster]);
  async function upload(file: File) {
    const kind = file.name.endsWith(".iso")
      ? "iso"
      : file.name.match(/\.tar\.(gz|xz|zst)$/)
        ? "vztmpl"
        : "import";
    try {
      await api(
        `${base}/nodes/${node}/storage/${open}/upload?content=${kind}&filename=${encodeURIComponent(file.name)}`,
        "POST",
        file,
      );
      await loadContent(open);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <Panel
        title="Storage"
        flush
        meta="Free space and content on each node"
        action={
          <button type="button" onClick={() => void load()}>
            Refresh
          </button>
        }
      >
        <div className="px-filters">
          <NodePicker nodes={nodes} node={node} onChange={setNode} />
        </div>
        <ErrorBox error={error} />
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Node storage">
            <thead>
              <tr>
                <th>Storage</th>
                <th>Free</th>
                <th>Content</th>
              </tr>
            </thead>
            <tbody>
              {items?.map((s) => (
                <tr key={s.storage}>
                  <td>
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => void loadContent(s.storage)}
                    >
                      <strong>{s.storage}</strong>
                    </button>
                    <small>
                      {storageTypes[s.type] ?? s.type}
                      {s.shared ? " · shared" : ""}
                      {!s.active ? " · inactive" : ""}
                    </small>
                  </td>
                  <td>
                    <Status tone={storageTone(s.used, s.total)}>
                      {bytes(s.avail)} free of {bytes(s.total)} (
                      {percent(s.used, s.total)} used)
                    </Status>
                  </td>
                  <td>{s.content.join(", ")}</td>
                </tr>
              ))}
              {items?.length === 0 && (
                <tr>
                  <td colSpan={3} className="muted">
                    No storage on {node}.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      {open && (
        <Panel
          title={`Content of ${open}`}
          flush
          meta={`On ${node}`}
          action={
            <div className="form-actions">
              <button type="button" onClick={() => setDownload(true)}>
                Download From URL
              </button>
              <button type="button" onClick={() => picker.current?.click()}>
                Upload
              </button>
              <input
                ref={picker}
                type="file"
                className="sr-only"
                tabIndex={-1}
                aria-label="File to upload"
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) void upload(f);
                  e.target.value = "";
                }}
              />
            </div>
          }
        >
          <div className="table-scroll" tabIndex={0}>
            <table aria-label={`Content of ${open}`}>
              <thead>
                <tr>
                  <th>File</th>
                  <th>Kind</th>
                  <th>Size</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {content?.map((c) => (
                  <tr key={c.volid}>
                    <td>
                      <strong className="px-wrap">
                        {c.volid.split(":")[1]}
                      </strong>
                      {c.notes && <small>{c.notes}</small>}
                    </td>
                    <td>
                      {contentLabels[c.content] ?? c.content}
                      {c.protected && <Badge tone="neutral">Protected</Badge>}
                    </td>
                    <td>{bytes(c.size)}</td>
                    <td className="row-actions">
                      <RowMenu
                        label={`Actions for ${c.volid}`}
                        actions={[
                          {
                            label: "Delete",
                            danger: true,
                            disabled: !c.removable || !!c.protected,
                            reason: c.protected
                              ? "Protected in Proxmox"
                              : "Removed with its guest",
                            onSelect: () => setRemoving(c),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                ))}
                {content?.length === 0 && (
                  <tr>
                    <td colSpan={4} className="muted">
                      Nothing here.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      <Panel
        title="Storage Definitions"
        flush
        meta="Storage the cluster knows"
        action={
          <button type="button" onClick={() => setAdding(true)}>
            Add Storage
          </button>
        }
      >
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Storage definitions">
            <thead>
              <tr>
                <th>Storage</th>
                <th>Where</th>
                <th>Nodes</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {defs?.map((d) => (
                <tr key={d.storage}>
                  <td>
                    <strong>{d.storage}</strong>
                    <small>
                      {storageTypes[d.type] ?? d.type} · {d.content.join(", ")}
                    </small>
                  </td>
                  <td className="px-wrap">
                    {d.path ||
                      [d.server, d.export || d.share || d.datastore]
                        .filter(Boolean)
                        .join(":") ||
                      "Local"}
                  </td>
                  <td>{d.nodes.length ? d.nodes.join(", ") : "All"}</td>
                  <td className="row-actions">
                    <RowMenu
                      label={`Actions for ${d.storage}`}
                      actions={[
                        {
                          label: "Remove",
                          danger: true,
                          disabled: d.guests.length > 0,
                          reason: `Holds disks of guests ${d.guests.join(", ")}`,
                          onSelect: () => setRemovingDef(d.storage),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      {removing && (
        <TypedConfirm
          title="Delete File"
          name={removing.volid.split("/").pop()!.split(":").pop()!}
          action="Delete File"
          onClose={() => setRemoving(null)}
          onConfirm={async (typed) => {
            await api(
              `${base}/nodes/${node}/storage/${open}/content`,
              "DELETE",
              { volid: removing.volid, confirm: typed },
            );
            await loadContent(open);
          }}
        >
          <p>
            {removing.volid} is removed from {open}. This cannot be undone.
          </p>
        </TypedConfirm>
      )}
      {removingDef && (
        <TypedConfirm
          title="Remove Storage"
          name={removingDef}
          action="Remove Storage"
          onClose={() => setRemovingDef("")}
          onConfirm={async (typed) => {
            await api(`${base}/storage-definitions/${removingDef}`, "DELETE", {
              confirm: typed,
            });
            await load();
          }}
        >
          <p>
            The cluster forgets {removingDef}. The data on it is left as it is.
          </p>
        </TypedConfirm>
      )}
      {download && (
        <DownloadDialog
          path={`${base}/nodes/${node}/storage/${open}/download`}
          onClose={() => setDownload(false)}
          onJob={(id) => {
            setDownload(false);
            setJob(id);
          }}
        />
      )}
      {adding && (
        <StorageDialog
          path={`${base}/storage-definitions`}
          nodes={nodes}
          onClose={() => setAdding(false)}
          onDone={() => {
            setAdding(false);
            void load();
          }}
        />
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            if (open) void loadContent(open);
          }}
        />
      )}
    </>
  );
}

function DownloadDialog({
  path,
  onClose,
  onJob,
}: {
  path: string;
  onClose: () => void;
  onJob: (id: string) => void;
}) {
  const [form, setForm] = useState({
      url: "",
      content: "iso",
      filename: "",
      checksum: "",
      checksumAlgorithm: "sha256",
    }),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const j = await api<Job>(path, "POST", form);
      onJob(j.id);
    } catch (err) {
      setError(message(err));
    }
  }
  const set = (p: Partial<typeof form>) => setForm({ ...form, ...p });
  return (
    <Modal title="Download From URL" onClose={onClose}>
      <form onSubmit={submit} className="px-form">
        <Field label="Address">
          <input
            value={form.url}
            placeholder="https://example.com/debian.iso"
            onChange={(e) => set({ url: e.target.value })}
          />
        </Field>
        <Field label="Kind">
          <select
            value={form.content}
            onChange={(e) => set({ content: e.target.value })}
          >
            <option value="iso">ISO Image</option>
            <option value="vztmpl">Container Template</option>
            <option value="import">Import</option>
          </select>
        </Field>
        <Field label="File Name">
          <input
            value={form.filename}
            placeholder="From the address"
            onChange={(e) => set({ filename: e.target.value })}
          />
        </Field>
        <Field label="Checksum Algorithm">
          <select
            value={form.checksumAlgorithm}
            onChange={(e) => set({ checksumAlgorithm: e.target.value })}
          >
            <option value="sha256">SHA-256</option>
            <option value="sha512">SHA-512</option>
          </select>
        </Field>
        <Field label="Checksum">
          <input
            value={form.checksum}
            autoComplete="off"
            onChange={(e) => set({ checksum: e.target.value })}
          />
        </Field>
        <p>
          Proxmox fetches the file and checks it against the checksum its
          publisher lists.
        </p>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit">Download</button>
        </div>
      </form>
    </Modal>
  );
}

function StorageDialog({
  path,
  nodes,
  onClose,
  onDone,
}: {
  path: string;
  nodes: string[];
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState<Record<string, string>>({
      storage: "",
      type: "nfs",
      content: "backup",
    }),
    [only, setOnly] = useState<string[]>([]),
    [error, setError] = useState("");
  const set = (k: string, v: string) => setForm({ ...form, [k]: v });
  const fields: Record<string, [string, string][]> = {
    dir: [["path", "Path"]],
    nfs: [
      ["server", "Server"],
      ["export", "Export"],
    ],
    cifs: [
      ["server", "Server"],
      ["share", "Share"],
      ["domain", "Domain"],
      ["username", "User Name"],
      ["password", "Password"],
    ],
    lvmthin: [
      ["vgname", "Volume Group"],
      ["thinpool", "Thin Pool"],
    ],
    zfspool: [["pool", "Pool"]],
    pbs: [
      ["server", "Server"],
      ["datastore", "Datastore"],
      ["namespace", "Namespace"],
      ["username", "User or Token"],
      ["password", "Password or Secret"],
      ["fingerprint", "Fingerprint"],
    ],
  };
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(path, "POST", {
        ...form,
        content: form.content
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
        nodes: only,
      });
      onDone();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Add Storage" onClose={onClose} wide>
      <form onSubmit={submit} className="px-form">
        <Field label="Name">
          <input
            value={form.storage}
            onChange={(e) => set("storage", e.target.value)}
          />
        </Field>
        <Field label="Type">
          <select
            value={form.type}
            onChange={(e) => set("type", e.target.value)}
          >
            {Object.entries(storageTypes).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </Field>
        {fields[form.type].map(([k, label]) => (
          <Field key={k} label={label}>
            <input
              type={k === "password" ? "password" : "text"}
              autoComplete="off"
              value={form[k] ?? ""}
              onChange={(e) => set(k, e.target.value)}
            />
          </Field>
        ))}
        <Field label="Content (comma-separated)">
          <input
            value={form.content}
            onChange={(e) => set("content", e.target.value)}
          />
        </Field>
        <fieldset className="px-checks">
          <legend>Nodes (none means all)</legend>
          {nodes.map((n) => (
            <label key={n} className="check">
              <input
                type="checkbox"
                checked={only.includes(n)}
                onChange={(e) =>
                  setOnly(
                    e.target.checked
                      ? [...only, n]
                      : only.filter((x) => x !== n),
                  )
                }
              />
              {n}
            </label>
          ))}
        </fieldset>
        <p>A password goes to Proxmox and is not kept in WeManageIt.</p>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit">Add Storage</button>
        </div>
      </form>
    </Modal>
  );
}

// NetworkPanel shows a node's interfaces with the management path, stages
// changes, applies or reverts them, and manages SDN and outbound NAT.
export function NetworkPanel({
  cluster,
  clusterName,
  nodes,
}: {
  cluster: string;
  clusterName: string;
  nodes: string[];
}) {
  const [node, setNode] = useState(nodes[0] ?? ""),
    [net, setNet] = useState<NodeNetwork | null>(null),
    [nat, setNat] = useState<NATStatus | null>(null),
    [sdn, setSdn] = useState<SDN | null>(null),
    [editing, setEditing] = useState<"new" | string | null>(null),
    [removing, setRemoving] = useState(""),
    [applying, setApplying] = useState(false),
    [simple, setSimple] = useState(false),
    [applySdn, setApplySdn] = useState(false),
    [error, setError] = useState("");
  const base = `/proxmox/${cluster}`;
  async function load() {
    try {
      setNet(await api<NodeNetwork>(`${base}/nodes/${node}/network`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
    api<NATStatus>(`${base}/nodes/${node}/nat`)
      .then(setNat)
      .catch(() => setNat(null));
    api<SDN>(`${base}/sdn`)
      .then(setSdn)
      .catch(() => setSdn(null));
  }
  useEffect(() => {
    if (node) void load();
  }, [node, cluster]);
  const risky =
    net?.managementUnknown ||
    net?.interfaces.some((i) => i.pending && i.management);
  async function revert() {
    try {
      await api(`${base}/nodes/${node}/network/revert`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <Panel
        title="Node Network"
        flush
        meta={
          net?.managementIp
            ? `Management address ${net.managementIp}`
            : undefined
        }
        action={
          <div className="form-actions">
            <button type="button" onClick={() => setEditing("new")}>
              Add Interface
            </button>
            {net?.pending && (
              <>
                <button type="button" onClick={() => void revert()}>
                  Revert
                </button>
                <button
                  type="button"
                  className="primary"
                  onClick={() => setApplying(true)}
                >
                  Apply Changes
                </button>
              </>
            )}
          </div>
        }
      >
        <div className="px-filters">
          <NodePicker nodes={nodes} node={node} onChange={setNode} />
        </div>
        <ErrorBox error={error} />
        {net?.managementUnknown && (
          <p className="px-note">
            WeManageIt could not tell which interface carries the management
            path, so every change asks for the node&apos;s name.
          </p>
        )}
        {net?.pending && (
          <p className="px-note">
            Changes wait in Proxmox until they are applied.
            {risky &&
              " A pending change touches the management path and could cut the node off."}
          </p>
        )}
        {net?.pending && net.changes && (
          <details className="px-diff">
            <summary>Pending Changes</summary>
            <pre>{net.changes}</pre>
          </details>
        )}
        <div className="table-scroll" tabIndex={0}>
          <table aria-label={`Network of ${node}`}>
            <thead>
              <tr>
                <th>Interface</th>
                <th>Address</th>
                <th>Ports</th>
                <th>State</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {net?.interfaces.map((i) => (
                <tr key={i.iface}>
                  <td>
                    <strong>{i.iface}</strong>
                    <small>
                      {i.type}
                      {i.vlanId ? ` · VLAN ${i.vlanId}` : ""}
                      {i.bondMode ? ` · ${i.bondMode}` : ""}
                      {i.vlanAware ? " · VLAN aware" : ""}
                      {i.mtu ? ` · MTU ${i.mtu}` : ""}
                      {i.comments ? ` · ${i.comments}` : ""}
                    </small>
                  </td>
                  <td>{i.cidr || i.method || "None"}</td>
                  <td>{i.ports.join(", ") || i.vlanDevice || "None"}</td>
                  <td>
                    {i.management && <Badge tone="warn">Management</Badge>}{" "}
                    {i.pending ? (
                      <>
                        <Badge tone="neutral">Pending</Badge>
                        <small>{i.pending}</small>
                      </>
                    ) : (
                      <Status tone={i.active ? "good" : "neutral"}>
                        {i.active ? "active" : "inactive"}
                      </Status>
                    )}
                  </td>
                  <td className="row-actions">
                    {["bridge", "bond", "vlan", "OVSBridge"].includes(
                      i.type,
                    ) && (
                      <RowMenu
                        label={`Actions for ${i.iface}`}
                        actions={[
                          {
                            label: "Edit",
                            onSelect: () => setEditing(i.iface),
                          },
                          {
                            label: "Remove",
                            danger: true,
                            disabled: i.management,
                            reason: "Carries the management path",
                            onSelect: () => setRemoving(i.iface),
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
      </Panel>
      <Panel title="Outbound NAT" meta={`On ${node}, read through its agent`}>
        {!nat ? (
          <p className="muted">Not read.</p>
        ) : nat.unavailable ? (
          <p>{nat.unavailable}</p>
        ) : (
          <p>
            <Status tone={nat.forwarding ? "good" : "warn"}>
              {nat.forwarding ? "Forwarding on" : "Forwarding off"}
            </Status>{" "}
            <Status tone={nat.masquerade ? "good" : "warn"}>
              {nat.masquerade
                ? `Masquerade (${nat.source})`
                : "No masquerade rule"}
            </Status>
          </p>
        )}
      </Panel>
      <Panel
        title="SDN"
        flush
        meta={sdn?.pending ? "Changes wait to be applied" : undefined}
        action={
          <div className="form-actions">
            <button type="button" onClick={() => setSimple(true)}>
              Internal Network
            </button>
            {sdn?.pending && (
              <button
                type="button"
                className="primary"
                onClick={() => setApplySdn(true)}
              >
                Apply SDN
              </button>
            )}
          </div>
        }
      >
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="SDN">
            <thead>
              <tr>
                <th>VNet</th>
                <th>Zone</th>
                <th>Subnets</th>
              </tr>
            </thead>
            <tbody>
              {sdn?.vnets.map((v) => (
                <tr key={String(v.vnet)}>
                  <td>
                    <strong>{String(v.vnet)}</strong>
                  </td>
                  <td>{String(v.zone ?? "")}</td>
                  <td>
                    {sdn.subnets
                      .filter((s) => s.vnet === v.vnet)
                      .map(
                        (s) =>
                          `${String(s.cidr ?? s.subnet ?? "")}${s.snat ? " (SNAT)" : ""}`,
                      )
                      .join(", ") || "None"}
                  </td>
                </tr>
              ))}
              {sdn?.vnets.length === 0 && (
                <tr>
                  <td colSpan={3} className="muted">
                    No VNets.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      {editing && net && (
        <InterfaceDialog
          path={`${base}/nodes/${node}/network`}
          node={node}
          current={net.interfaces.find((i) => i.iface === editing)}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {removing && (
        <TypedConfirm
          title="Remove Interface"
          name={removing}
          action="Remove Interface"
          onClose={() => setRemoving("")}
          onConfirm={async (typed) => {
            await api(`${base}/nodes/${node}/network/${removing}`, "DELETE", {
              confirm: typed,
            });
            await load();
          }}
        >
          <p>The removal waits in Proxmox until the changes are applied.</p>
        </TypedConfirm>
      )}
      {applying && (
        <TypedConfirm
          title="Apply Network Changes"
          name={node}
          action="Apply Changes"
          onClose={() => setApplying(false)}
          onConfirm={async (typed) => {
            await api(`${base}/nodes/${node}/network/apply`, "POST", {
              confirm: typed,
              riskConfirm: risky ? typed : "",
            });
            await load();
          }}
        >
          <p>
            {node} brings its pending network changes up.
            {risky &&
              " A change touches the management path: if it is wrong, WeManageIt and you can lose the node until someone fixes it at its console."}
          </p>
        </TypedConfirm>
      )}
      {applySdn && (
        <TypedConfirm
          title="Apply SDN"
          name={clusterName}
          action="Apply SDN"
          onClose={() => setApplySdn(false)}
          onConfirm={async (typed) => {
            await api(`${base}/sdn/apply`, "POST", { confirm: typed });
            await load();
          }}
        >
          <p>Every node brings the pending SDN configuration up.</p>
        </TypedConfirm>
      )}
      {simple && (
        <SimpleDialog
          path={`${base}/sdn/simple`}
          onClose={() => setSimple(false)}
          onDone={() => {
            setSimple(false);
            void load();
          }}
        />
      )}
    </>
  );
}

function InterfaceDialog({
  path,
  node,
  current,
  onClose,
  onDone,
}: {
  path: string;
  node: string;
  current?: NodeNetwork["interfaces"][number];
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({
      iface: current?.iface ?? "",
      type: current?.type ?? "bridge",
      cidr: current?.cidr ?? "",
      gateway: current?.gateway ?? "",
      ports: current?.ports.join(" ") ?? "",
      bondMode: current?.bondMode ?? "active-backup",
      vlanId: current?.vlanId ?? 0,
      vlanDevice: current?.vlanDevice ?? "",
      vlanAware: current?.vlanAware ?? false,
      mtu: current?.mtu ? String(current.mtu) : "",
      comments: current?.comments ?? "",
    }),
    [risk, setRisk] = useState(""),
    [error, setError] = useState("");
  const set = (p: Partial<typeof form>) => setForm({ ...form, ...p });
  async function submit(e: FormEvent) {
    e.preventDefault();
    const body = {
      ...form,
      ports: form.ports.split(/\s+/).filter(Boolean),
      vlanId: Number(form.vlanId) || 0,
      // An empty MTU keeps what the interface has; VLAN awareness is a
      // bridge's setting only.
      mtu: Number(form.mtu) || 0,
      vlanAware: form.type === "bridge" ? form.vlanAware : undefined,
      riskConfirm: risk.trim(),
    };
    try {
      await api(
        current ? `${path}/${current.iface}` : path,
        current ? "PUT" : "POST",
        body,
      );
      onDone();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={current ? `Edit ${current.iface}` : "Add Interface"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit} className="px-form">
        {!current && (
          <>
            <Field label="Name">
              <input
                value={form.iface}
                placeholder="vmbr1"
                onChange={(e) => set({ iface: e.target.value })}
              />
            </Field>
            <Field label="Type">
              <select
                value={form.type}
                onChange={(e) => set({ type: e.target.value })}
              >
                <option value="bridge">Bridge</option>
                <option value="bond">Bond</option>
                <option value="vlan">VLAN</option>
              </select>
            </Field>
          </>
        )}
        <Field label="Address (CIDR)">
          <input
            value={form.cidr}
            placeholder="10.0.0.2/24"
            onChange={(e) => set({ cidr: e.target.value })}
          />
        </Field>
        <Field label="Gateway">
          <input
            value={form.gateway}
            onChange={(e) => set({ gateway: e.target.value })}
          />
        </Field>
        {form.type !== "vlan" && (
          <Field label={form.type === "bond" ? "Members" : "Ports"}>
            <input
              value={form.ports}
              placeholder="eno1 eno2"
              onChange={(e) => set({ ports: e.target.value })}
            />
          </Field>
        )}
        {form.type === "bond" && (
          <Field label="Bond Mode">
            <select
              value={form.bondMode}
              onChange={(e) => set({ bondMode: e.target.value })}
            >
              {[
                "active-backup",
                "802.3ad",
                "balance-rr",
                "balance-xor",
                "broadcast",
                "balance-tlb",
                "balance-alb",
              ].map((m) => (
                <option key={m}>{m}</option>
              ))}
            </select>
          </Field>
        )}
        {form.type === "vlan" && (
          <>
            <Field label="VLAN ID">
              <input
                type="number"
                value={form.vlanId || ""}
                onChange={(e) => set({ vlanId: Number(e.target.value) })}
              />
            </Field>
            <Field label="On Interface">
              <input
                value={form.vlanDevice}
                onChange={(e) => set({ vlanDevice: e.target.value })}
              />
            </Field>
          </>
        )}
        <Field
          label="MTU"
          hint="1280 to 65520; empty keeps the current value, Proxmox's default is 1500."
        >
          <input
            type="number"
            min={1280}
            max={65520}
            value={form.mtu}
            placeholder="1500"
            onChange={(e) => set({ mtu: e.target.value })}
          />
        </Field>
        {form.type === "bridge" && (
          <label className="check">
            <input
              type="checkbox"
              checked={form.vlanAware}
              onChange={(e) => set({ vlanAware: e.target.checked })}
            />
            VLAN Aware
          </label>
        )}
        <Field label="Comment">
          <input
            value={form.comments}
            onChange={(e) => set({ comments: e.target.value })}
          />
        </Field>
        {current?.management && (
          <Field
            label={`This carries the management path. Type ${node} to change it`}
          >
            <input
              value={risk}
              autoComplete="off"
              onChange={(e) => setRisk(e.target.value)}
            />
          </Field>
        )}
        <p>
          The change waits in Proxmox until applied. Settings this form does not
          show are kept.
        </p>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit">Stage Change</button>
        </div>
      </form>
    </Modal>
  );
}

function SimpleDialog({
  path,
  onClose,
  onDone,
}: {
  path: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({
      zone: "internal",
      vnet: "vnint",
      cidr: "10.0.0.0/24",
      gateway: "10.0.0.1",
      dhcpStart: "10.0.0.100",
      dhcpEnd: "10.0.0.200",
      snat: true,
    }),
    [error, setError] = useState("");
  const set = (p: Partial<typeof form>) => setForm({ ...form, ...p });
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(path, "POST", form);
      onDone();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Internal Network" onClose={onClose} wide>
      <form onSubmit={submit} className="px-form">
        <p>
          A Simple zone with one VNet and a subnet with DHCP. With SNAT, guests
          on it reach out through the node without being reachable from outside.
        </p>
        <Field label="Zone">
          <input
            value={form.zone}
            onChange={(e) => set({ zone: e.target.value })}
          />
        </Field>
        <Field label="VNet">
          <input
            value={form.vnet}
            onChange={(e) => set({ vnet: e.target.value })}
          />
        </Field>
        <Field label="Subnet">
          <input
            value={form.cidr}
            onChange={(e) => set({ cidr: e.target.value })}
          />
        </Field>
        <Field label="Gateway">
          <input
            value={form.gateway}
            onChange={(e) => set({ gateway: e.target.value })}
          />
        </Field>
        <Field label="DHCP From">
          <input
            value={form.dhcpStart}
            onChange={(e) => set({ dhcpStart: e.target.value })}
          />
        </Field>
        <Field label="DHCP To">
          <input
            value={form.dhcpEnd}
            onChange={(e) => set({ dhcpEnd: e.target.value })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.snat}
            onChange={(e) => set({ snat: e.target.checked })}
          />
          Outbound Access (SNAT)
        </label>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit">Create</button>
        </div>
      </form>
    </Modal>
  );
}

type Allow = { name: string; proto: string; port: number; source: string };

// FirewallPanel manages the Proxmox VE firewall at the datacenter, node
// and Guest levels, with the lockout guard and the agent's rollback.
export function FirewallPanel({
  cluster,
  clusterName,
  inventory,
}: {
  cluster: string;
  clusterName: string;
  inventory: Inventory;
}) {
  const [scope, setScope] = useState("datacenter"),
    [level, setLevel] = useState<FirewallLevel | null>(null),
    [groups, setGroups] = useState<string[]>([]),
    [enabling, setEnabling] = useState<boolean | null>(null),
    [addingRule, setAddingRule] = useState(false),
    [editing, setEditing] = useState<FirewallRule | null>(null),
    [deleting, setDeleting] = useState<number | null>(null),
    [setChange, setSetChange] = useState<SetChange | null>(null),
    [job, setJob] = useState(""),
    [error, setError] = useState("");
  const base = `/proxmox/${cluster}/firewall`;
  async function load() {
    try {
      const l = await api<FirewallLevel>(
        `${base}?scope=${encodeURIComponent(scope)}`,
      );
      setLevel(l);
      if (scope === "datacenter") setGroups(l.groups);
      setError("");
    } catch (e) {
      setLevel(null);
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [scope, cluster]);
  async function change(body: Record<string, unknown>) {
    const j = await api<Job>(`${base}/change`, "POST", {
      scope,
      digest: level?.digest,
      ...body,
    });
    setJob(j.id);
  }
  const on = level?.options.enable === "1";
  const guarded = !scope.startsWith("guest:");
  return (
    <>
      <Panel
        title="Firewall"
        flush
        meta={scopeLabel(scope)}
        action={
          <button type="button" onClick={() => void load()}>
            Refresh
          </button>
        }
      >
        <div className="px-filters">
          <Field label="Level">
            <select value={scope} onChange={(e) => setScope(e.target.value)}>
              <option value="datacenter">Datacenter</option>
              {inventory.nodes.map((n) => (
                <option key={n.name} value={`node:${n.name}`}>
                  Node {n.name}
                </option>
              ))}
              {inventory.guests
                .filter((g) => !g.template)
                .map((g) => (
                  <option key={g.vmid} value={`guest:${g.vmid}`}>
                    Guest {g.vmid} {g.name}
                  </option>
                ))}
              {groups.map((g) => (
                <option key={g} value={`group:${g}`}>
                  Security Group {g}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <ErrorBox error={error} />
        {level && (
          <>
            {guarded && level.guard !== "agent" && (
              <p className="px-note">
                Changes here need a node Server&apos;s agent for the automatic
                rollback. Set one under Provisioning, Settings.
              </p>
            )}
            {level.pending && (
              <p className="px-note">
                A change waits for confirmation; the agent restores the previous
                files at {formatTime(level.pending.until)} unless WeManageIt
                confirms.
              </p>
            )}
            {!scope.startsWith("group:") && (
              <div className="px-filters">
                <Status tone={on ? "good" : "warn"}>
                  {on ? "Firewall on" : "Firewall off"}
                </Status>
                <span>
                  In: {level.options.policy_in || "default"} · Out:{" "}
                  {level.options.policy_out || "default"} · Log:{" "}
                  {level.options.log_level_in || "off"}
                </span>
                <button
                  type="button"
                  className={on ? "danger" : "primary"}
                  onClick={() => setEnabling(!on)}
                >
                  {on ? "Turn Off" : "Turn On"}
                </button>
              </div>
            )}
            <div className="table-scroll" tabIndex={0}>
              <table aria-label={`Rules of ${scopeLabel(scope)}`}>
                <thead>
                  <tr>
                    <th>#</th>
                    <th>Rule</th>
                    <th>State</th>
                    <th aria-label="Actions" />
                  </tr>
                </thead>
                <tbody>
                  {level.rules.map((r) => (
                    <tr key={r.pos}>
                      <td>{r.pos}</td>
                      <td>
                        <strong className="px-wrap">{ruleSummary(r)}</strong>
                        {r.comment && <small>{r.comment}</small>}
                      </td>
                      <td>
                        <Status tone={r.enable ? "good" : "neutral"}>
                          {r.enable ? "on" : "off"}
                        </Status>
                      </td>
                      <td className="row-actions">
                        <RowMenu
                          label={`Actions for rule ${r.pos}`}
                          actions={[
                            { label: "Edit", onSelect: () => setEditing(r) },
                            {
                              label: "Delete",
                              danger: true,
                              onSelect: () => setDeleting(r.pos),
                            },
                          ]}
                        />
                      </td>
                    </tr>
                  ))}
                  {level.rules.length === 0 && (
                    <tr>
                      <td colSpan={4} className="muted">
                        No rules.
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
            <div className="form-actions px-filters">
              <button type="button" onClick={() => setAddingRule(true)}>
                Add Rule
              </button>
            </div>
          </>
        )}
      </Panel>
      {level && scope === "datacenter" && (
        <GroupsPanel
          groups={level.groups}
          onOpen={setScope}
          onChange={setSetChange}
        />
      )}
      {level && scope.startsWith("group:") && level.rules.length === 0 && (
        <div className="form-actions px-filters">
          <button
            type="button"
            className="danger"
            onClick={() =>
              setSetChange({ op: "delete-group", name: scope.slice(6) })
            }
          >
            Delete Security Group
          </button>
        </div>
      )}
      {level && (scope === "datacenter" || scope.startsWith("guest:")) && (
        <SetsPanel
          scope={scope}
          ipsets={level.ipsets}
          aliases={level.aliases}
          onChange={setSetChange}
        />
      )}
      {setChange && (
        <SetChangeDialog
          change={setChange}
          scope={scope}
          confirm={scopeConfirm(scope, clusterName)}
          onClose={() => setSetChange(null)}
          onSubmit={async (body) => {
            const { op, name } = setChange;
            if (op === "add-group") {
              // A new group is named against the datacenter it joins.
              const j = await api<Job>(`${base}/change`, "POST", {
                scope: `group:${name || body.name}`,
                digest: level?.digest,
                op,
                comment: body.comment,
              });
              setJob(j.id);
            } else if (op === "delete-group") {
              await change({ op, confirm: body.confirm });
            } else {
              await change({ op, name: name || body.name, ...body });
            }
            setSetChange(null);
            if (op === "delete-group") setScope("datacenter");
          }}
        />
      )}
      {enabling !== null && level && (
        <EnableDialog
          turnOn={enabling}
          scope={scope}
          confirm={scopeConfirm(scope, clusterName)}
          onClose={() => setEnabling(null)}
          onSubmit={async (body) => {
            await change(body);
            setEnabling(null);
          }}
        />
      )}
      {addingRule && (
        <RuleDialog
          scope={scope}
          groups={groups}
          confirm={scopeConfirm(scope, clusterName)}
          onClose={() => setAddingRule(false)}
          onSubmit={async (rule, typed) => {
            await change({ op: "add-rule", rule, confirm: typed || undefined });
            setAddingRule(false);
          }}
        />
      )}
      {editing && (
        <RuleDialog
          scope={scope}
          groups={groups}
          initial={editing}
          confirm={scopeConfirm(scope, clusterName)}
          onClose={() => setEditing(null)}
          onSubmit={async (rule, typed) => {
            await change({
              op: "update-rule",
              pos: editing.pos,
              rule,
              confirm: typed,
            });
            setEditing(null);
          }}
        />
      )}
      {deleting !== null && (
        <TypedConfirm
          title="Delete Rule"
          name={scopeConfirm(scope, clusterName)}
          action="Delete Rule"
          onClose={() => setDeleting(null)}
          onConfirm={(typed) =>
            change({ op: "delete-rule", pos: deleting, confirm: typed })
          }
        >
          <p>
            Rule {deleting} is removed from {scopeLabel(scope)}.
            {guarded &&
              " The node's agent restores the firewall if WeManageIt loses the cluster afterwards."}
          </p>
        </TypedConfirm>
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
    </>
  );
}

function EnableDialog({
  turnOn,
  scope,
  confirm,
  onClose,
  onSubmit,
}: {
  turnOn: boolean;
  scope: string;
  confirm: string;
  onClose: () => void;
  onSubmit: (body: Record<string, unknown>) => Promise<void>;
}) {
  const guardable = scope === "datacenter" || scope.startsWith("node:");
  const [allows, setAllows] = useState<Allow[]>(defaultAllows),
    [extra, setExtra] = useState({ name: "", proto: "tcp", port: "" }),
    [addMissing, setAddMissing] = useState(true),
    [windowSeconds, setWindow] = useState(120),
    [typed, setTyped] = useState(""),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await onSubmit({
        op: "options",
        options: { enable: turnOn ? "1" : "0" },
        required: turnOn && guardable ? allows : undefined,
        addMissing,
        windowSeconds,
        confirm: typed.trim(),
      });
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={turnOn ? "Turn the Firewall On" : "Turn the Firewall Off"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit}>
        {turnOn && guardable && (
          <>
            <p>
              These allow rules must exist before the firewall goes on, so you
              keep your way in.
            </p>
            <ul className="px-list">
              {allows.map((a, i) => (
                <li key={i}>
                  {a.name}: {a.proto} {a.port}
                  {a.source ? ` from ${a.source}` : ""}{" "}
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => setAllows(allows.filter((_, j) => j !== i))}
                  >
                    Remove
                  </button>
                </li>
              ))}
            </ul>
            <div className="px-form">
              <Field label="Name">
                <input
                  value={extra.name}
                  placeholder="Mesh VPN"
                  onChange={(e) => setExtra({ ...extra, name: e.target.value })}
                />
              </Field>
              <Field label="Protocol">
                <select
                  value={extra.proto}
                  onChange={(e) =>
                    setExtra({ ...extra, proto: e.target.value })
                  }
                >
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                </select>
              </Field>
              <Field label="Port">
                <input
                  type="number"
                  value={extra.port}
                  onChange={(e) => setExtra({ ...extra, port: e.target.value })}
                />
              </Field>
              <div className="form-actions">
                <button
                  type="button"
                  disabled={!Number(extra.port)}
                  onClick={() => {
                    setAllows([
                      ...allows,
                      {
                        name: extra.name || "Allow",
                        proto: extra.proto,
                        port: Number(extra.port),
                        source: "",
                      },
                    ]);
                    setExtra({ name: "", proto: "tcp", port: "" });
                  }}
                >
                  Add Allow Rule
                </button>
              </div>
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={addMissing}
                onChange={(e) => setAddMissing(e.target.checked)}
              />
              Add Missing Rules with the Change
            </label>
          </>
        )}
        {!scope.startsWith("guest:") && (
          <Field label="Seconds to Wait for Confirmation">
            <input
              type="number"
              min={30}
              max={600}
              value={windowSeconds}
              onChange={(e) => setWindow(Number(e.target.value))}
            />
          </Field>
        )}
        {!scope.startsWith("guest:") && (
          <p>
            The node&apos;s agent saves the firewall files first and puts them
            back unless WeManageIt still reaches the cluster afterwards.
          </p>
        )}
        <Field label={`Type ${confirm} to Confirm`}>
          <input
            value={typed}
            autoComplete="off"
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className={turnOn ? "primary" : "danger"}
            disabled={typed.trim() !== confirm}
          >
            {turnOn ? "Turn On" : "Turn Off"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// RuleDialog adds a rule, or edits one when initial is given: an edit
// writes every field, so a field left empty is removed from the rule.
function RuleDialog({
  scope,
  groups,
  initial,
  confirm,
  onClose,
  onSubmit,
}: {
  scope: string;
  groups: string[];
  initial?: FirewallRule;
  confirm: string;
  onClose: () => void;
  onSubmit: (rule: Record<string, unknown>, typed: string) => Promise<void>;
}) {
  const [rule, setRule] = useState({
      type: initial?.type ?? "in",
      action: initial?.action ?? "ACCEPT",
      macro: initial?.macro ?? "",
      proto: initial ? (initial.proto ?? "") : "tcp",
      dport: initial?.dport ?? "",
      sport: initial?.sport ?? "",
      iface: initial?.iface ?? "",
      source: initial?.source ?? "",
      dest: initial?.dest ?? "",
      comment: initial?.comment ?? "",
      log: initial?.log ?? "",
      enable: initial?.enable ?? true,
    }),
    [typed, setTyped] = useState(""),
    [error, setError] = useState("");
  const set = (p: Partial<typeof rule>) => setRule({ ...rule, ...p });
  // An inbound DROP or REJECT can cut access, so it needs the level typed;
  // so does every edit, which can turn an allow into a block.
  const blocking =
    !!initial ||
    (rule.type === "in" &&
      (rule.action === "DROP" || rule.action === "REJECT"));
  const verb = initial ? "Save Rule" : "Add Rule";
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await onSubmit(rule, blocking ? typed.trim() : "");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={initial ? `Edit Rule ${initial.pos}` : "Add Rule"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit} className="px-form">
        <Field label="Direction">
          <select
            value={rule.type}
            onChange={(e) =>
              set({
                type: e.target.value,
                action:
                  e.target.value === "group" ? (groups[0] ?? "") : "ACCEPT",
              })
            }
          >
            <option value="in">In</option>
            <option value="out">Out</option>
            {!scope.startsWith("guest:") && (
              <option value="forward">Forward</option>
            )}
            {groups.length > 0 && !scope.startsWith("group:") && (
              <option value="group">Security Group</option>
            )}
          </select>
        </Field>
        <Field label={rule.type === "group" ? "Group" : "Action"}>
          <select
            value={rule.action}
            onChange={(e) => set({ action: e.target.value })}
          >
            {(rule.type === "group"
              ? groups
              : ["ACCEPT", "DROP", "REJECT"]
            ).map((a) => (
              <option key={a}>{a}</option>
            ))}
          </select>
        </Field>
        {rule.type !== "group" && (
          <>
            <Field label="Macro">
              <input
                value={rule.macro}
                placeholder="SSH"
                onChange={(e) => set({ macro: e.target.value })}
              />
            </Field>
            <Field label="Protocol">
              <input
                value={rule.proto}
                onChange={(e) => set({ proto: e.target.value })}
              />
            </Field>
            <Field label="Destination Ports">
              <input
                value={rule.dport}
                placeholder="22,8006 or 8000:8100"
                onChange={(e) => set({ dport: e.target.value })}
              />
            </Field>
            <Field label="Source Ports">
              <input
                value={rule.sport}
                onChange={(e) => set({ sport: e.target.value })}
              />
            </Field>
            <Field label="Interface">
              <input
                value={rule.iface}
                placeholder="net0"
                onChange={(e) => set({ iface: e.target.value })}
              />
            </Field>
            <Field label="Source">
              <input
                value={rule.source}
                placeholder="10.0.0.0/24 or +ipset"
                onChange={(e) => set({ source: e.target.value })}
              />
            </Field>
            <Field label="Destination">
              <input
                value={rule.dest}
                onChange={(e) => set({ dest: e.target.value })}
              />
            </Field>
            <Field label="Log">
              <select
                value={rule.log}
                onChange={(e) => set({ log: e.target.value })}
              >
                <option value="">Default</option>
                <option value="nolog">No Logging</option>
                <option value="info">Info</option>
                <option value="warning">Warning</option>
              </select>
            </Field>
          </>
        )}
        <Field label="Comment">
          <input
            value={rule.comment}
            onChange={(e) => set({ comment: e.target.value })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={rule.enable}
            onChange={(e) => set({ enable: e.target.checked })}
          />
          Enabled
        </label>
        {blocking && (
          <>
            <p>
              {initial
                ? "A changed rule can cut off SSH, the web interface or a Guest that runs Core or a proxy. It is checked against the allow rules first and needs a recent sign-in."
                : `An inbound ${rule.action} rule can cut off SSH, the web interface or a Guest that runs Core or a proxy. It is checked against the allow rules first and needs a recent sign-in.`}
            </p>
            <Field label={`Type ${confirm} to Confirm`}>
              <input value={typed} onChange={(e) => setTyped(e.target.value)} />
            </Field>
          </>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" disabled={blocking && typed.trim() !== confirm}>
            {verb}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// SetChange is a change to a security group, an IP set or an alias. name
// is set when it acts on one that exists.
type SetChange = {
  op:
    | "add-group"
    | "delete-group"
    | "add-ipset"
    | "delete-ipset"
    | "add-ipset-entry"
    | "delete-ipset-entry"
    | "add-alias"
    | "update-alias"
    | "delete-alias";
  name?: string;
  value?: string;
  comment?: string;
};

// GroupsPanel lists the datacenter's security groups: each opens as a
// level of its own, where its rules are kept.
function GroupsPanel({
  groups,
  onOpen,
  onChange,
}: {
  groups: string[];
  onOpen: (scope: string) => void;
  onChange: (c: SetChange) => void;
}) {
  return (
    <Panel
      title="Security Groups"
      meta={`${groups.length}`}
      flush
      action={
        <button type="button" onClick={() => onChange({ op: "add-group" })}>
          Add Security Group
        </button>
      }
    >
      <div className="table-scroll" tabIndex={0}>
        <table aria-label="Security groups">
          <thead>
            <tr>
              <th>Name</th>
              <th aria-label="Actions" />
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => (
              <tr key={g}>
                <td>
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => onOpen(`group:${g}`)}
                  >
                    {g}
                  </button>
                </td>
                <td className="row-actions">
                  <RowMenu
                    label={`Actions for security group ${g}`}
                    actions={[
                      {
                        label: "Open Rules",
                        onSelect: () => onOpen(`group:${g}`),
                      },
                    ]}
                  />
                </td>
              </tr>
            ))}
            {groups.length === 0 && (
              <tr>
                <td colSpan={2} className="muted">
                  No security groups. A group keeps rules several nodes or
                  guests use with one Security Group rule.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </Panel>
  );
}

// SetsPanel lists the IP sets and aliases of the datacenter or a guest.
function SetsPanel({
  scope,
  ipsets,
  aliases,
  onChange,
}: {
  scope: string;
  ipsets: FirewallLevel["ipsets"];
  aliases: FirewallLevel["aliases"];
  onChange: (c: SetChange) => void;
}) {
  return (
    <>
      <Panel
        title="IP Sets"
        meta={scopeLabel(scope)}
        flush
        action={
          <button type="button" onClick={() => onChange({ op: "add-ipset" })}>
            Add IP Set
          </button>
        }
      >
        <div className="table-scroll" tabIndex={0}>
          <table aria-label={`IP sets of ${scopeLabel(scope)}`}>
            <thead>
              <tr>
                <th>Name</th>
                <th>Entries</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {ipsets.map((s) => (
                <tr key={s.name}>
                  <td>
                    <strong>+{s.name}</strong>
                    {s.comment && <small>{s.comment}</small>}
                  </td>
                  <td className="px-wrap">
                    {s.entries.length === 0 && (
                      <span className="muted">Empty</span>
                    )}
                    {s.entries.map((e) => (
                      <Badge key={e}>{e}</Badge>
                    ))}
                  </td>
                  <td className="row-actions">
                    <RowMenu
                      label={`Actions for IP set ${s.name}`}
                      actions={[
                        {
                          label: "Add Entry",
                          onSelect: () =>
                            onChange({ op: "add-ipset-entry", name: s.name }),
                        },
                        ...s.entries.map((e) => ({
                          label: `Remove ${e}`,
                          danger: true,
                          onSelect: () =>
                            onChange({
                              op: "delete-ipset-entry" as const,
                              name: s.name,
                              value: e,
                            }),
                        })),
                        {
                          label: "Delete",
                          danger: true,
                          onSelect: () =>
                            onChange({ op: "delete-ipset", name: s.name }),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
              {ipsets.length === 0 && (
                <tr>
                  <td colSpan={3} className="muted">
                    No IP sets. A rule names one as +name in its source or
                    destination.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      <Panel
        title="Aliases"
        meta={scopeLabel(scope)}
        flush
        action={
          <button type="button" onClick={() => onChange({ op: "add-alias" })}>
            Add Alias
          </button>
        }
      >
        <div className="table-scroll" tabIndex={0}>
          <table aria-label={`Aliases of ${scopeLabel(scope)}`}>
            <thead>
              <tr>
                <th>Name</th>
                <th>Address</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {aliases.map((a) => (
                <tr key={a.name}>
                  <td>
                    <strong>{a.name}</strong>
                    {a.comment && <small>{a.comment}</small>}
                  </td>
                  <td>{a.cidr}</td>
                  <td className="row-actions">
                    <RowMenu
                      label={`Actions for alias ${a.name}`}
                      actions={[
                        {
                          label: "Change Address",
                          onSelect: () =>
                            onChange({
                              op: "update-alias",
                              name: a.name,
                              value: a.cidr,
                              comment: a.comment,
                            }),
                        },
                        {
                          label: "Delete",
                          danger: true,
                          onSelect: () =>
                            onChange({ op: "delete-alias", name: a.name }),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
              {aliases.length === 0 && (
                <tr>
                  <td colSpan={3} className="muted">
                    No aliases. An alias names an address for rules to use.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
    </>
  );
}

const setTitles: Record<SetChange["op"], string> = {
  "add-group": "Add Security Group",
  "delete-group": "Delete Security Group",
  "add-ipset": "Add IP Set",
  "delete-ipset": "Delete IP Set",
  "add-ipset-entry": "Add Entry",
  "delete-ipset-entry": "Remove Entry",
  "add-alias": "Add Alias",
  "update-alias": "Change Alias",
  "delete-alias": "Delete Alias",
};

// SetChangeDialog asks for what a group, IP set or alias change needs; a
// removal needs the level typed, as Core does.
function SetChangeDialog({
  change,
  scope,
  confirm,
  onClose,
  onSubmit,
}: {
  change: SetChange;
  scope: string;
  confirm: string;
  onClose: () => void;
  onSubmit: (body: Record<string, string>) => Promise<void>;
}) {
  const removing = change.op.startsWith("delete-");
  // Rules follow a changed alias at once, so it is confirmed as a removal.
  const typing = removing || change.op === "update-alias";
  const named = !!change.name;
  const editingAlias = change.op === "update-alias";
  const needsValue =
    change.op === "add-ipset-entry" ||
    change.op === "add-alias" ||
    editingAlias;
  const [name, setName] = useState(""),
    [value, setValue] = useState(change.value ?? ""),
    [comment, setComment] = useState(change.comment ?? ""),
    [typed, setTyped] = useState(""),
    [error, setError] = useState("");
  const title = setTitles[change.op];
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const body: Record<string, string> = {};
      if (!named) body.name = name.trim();
      if (needsValue || change.op === "delete-ipset-entry")
        body.value = value.trim();
      if (comment.trim()) body.comment = comment.trim();
      if (typing) body.confirm = typed.trim();
      await onSubmit(body);
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <form onSubmit={submit} className="px-form">
        {named ? (
          <p>
            {change.op === "delete-group"
              ? `Security group ${change.name} has no rules left and is removed from the datacenter.`
              : change.op === "delete-ipset-entry"
                ? `${change.value} is removed from IP set +${change.name} of ${scopeLabel(scope)}.`
                : change.op === "delete-ipset"
                  ? `IP set +${change.name} is removed from ${scopeLabel(scope)}. Proxmox refuses while a rule still uses it, or while it has entries.`
                  : change.op === "delete-alias"
                    ? `Alias ${change.name} is removed from ${scopeLabel(scope)}. Proxmox refuses while a rule still uses it.`
                    : change.op === "add-ipset-entry"
                      ? `A new entry for IP set +${change.name} of ${scopeLabel(scope)}.`
                      : `Alias ${change.name} of ${scopeLabel(scope)} gets a new address.`}
          </p>
        ) : (
          <Field label="Name">
            <input
              value={name}
              required
              autoComplete="off"
              placeholder={change.op === "add-group" ? "web" : "admins"}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
        )}
        {needsValue && (
          <Field
            label={
              change.op === "add-ipset-entry" ? "Address or Network" : "Address"
            }
            hint={
              change.op === "add-ipset-entry"
                ? "Start with ! to exclude it from the set."
                : undefined
            }
          >
            <input
              value={value}
              required
              autoComplete="off"
              placeholder="10.0.0.0/24"
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
        )}
        {!removing && (
          <Field label="Comment">
            <input
              value={comment}
              onChange={(e) => setComment(e.target.value)}
            />
          </Field>
        )}
        {typing && (
          <Field label={`Type ${confirm} to Confirm`}>
            <input
              value={typed}
              autoComplete="off"
              onChange={(e) => setTyped(e.target.value)}
            />
          </Field>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className={removing ? "danger" : "primary"}
            disabled={typing && typed.trim() !== confirm}
          >
            {editingAlias ? "Save Alias" : title}
          </button>
        </div>
      </form>
    </Modal>
  );
}
