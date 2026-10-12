import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  bytes,
} from "../../components/workspace";

type Server = {
  id: string;
  name: string;
  url: string;
  tokenId: string;
  fingerprint: string;
  version: number;
  discoveredAt: string | null;
  error: string;
  datastores: number;
};
type Group = {
  type: string;
  id: string;
  owner?: string;
  count: number;
  lastBackup?: string;
  verified: number;
  failed: number;
  unverified: number;
  protected: number;
  size: number;
};
type Inventory = {
  version: string;
  datastores: {
    name: string;
    comment?: string;
    maintenance?: string;
    total: number;
    used: number;
    available: number;
    pendingBytes: number;
    removedBytes: number;
    namespaces: { name: string; groups: Group[] }[];
  }[];
  jobs: {
    kind: string;
    id: string;
    store: string;
    schedule?: string;
    remote?: string;
    lastState?: string;
    lastRun?: string;
    nextRun?: string;
  }[];
  missing: string[];
  discoveredAt: string;
};

// BackupServers connects Proxmox Backup Servers read-only. PBS's own
// verification, retention and garbage collection stay authoritative; this
// page shows their state beside WeManageIt's restic repositories.
export default function BackupServers() {
  const [servers, setServers] = useState<Server[] | null>(null),
    [selected, setSelected] = useState(""),
    [inventory, setInventory] = useState<Inventory | null>(null),
    [editing, setEditing] = useState<Server | null | undefined>(undefined),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      const list = await api<Server[]>("/pbs");
      setServers(list);
      setSelected((s) =>
        list.some((x) => x.id === s) ? s : (list[0]?.id ?? ""),
      );
      setError("");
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
    api<Inventory>(`/pbs/${selected}/inventory`)
      .then(setInventory)
      .catch(() => {});
  }, [selected]);
  async function discover() {
    setBusy(true);
    try {
      setInventory(await api<Inventory>(`/pbs/${selected}/discover`, "POST"));
      setError("");
      void load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const current = servers?.find((s) => s.id === selected);
  const groups =
    inventory?.datastores.flatMap((d) =>
      d.namespaces.flatMap((n) => n.groups),
    ) ?? [];
  const failed = groups.reduce((n, g) => n + g.failed, 0),
    unverified = groups.reduce((n, g) => n + g.unverified, 0),
    snapshots = groups.reduce((n, g) => n + g.count, 0),
    pending =
      inventory?.datastores.reduce((n, d) => n + d.pendingBytes, 0) ?? 0;
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[
          { label: "Backup & recovery" },
          { label: "Proxmox Backup Server" },
        ]}
        title={current?.name ?? "Proxmox Backup Server"}
        kind="Read-only"
        meta={
          current ? (
            <>
              {current.url}
              {current.discoveredAt ? (
                <>
                  {" · "}
                  <Ago at={current.discoveredAt} prefix="read " />
                </>
              ) : (
                " · not read yet"
              )}
            </>
          ) : (
            "Datastores, verification and jobs of your PBS servers, read with an audit token"
          )
        }
        actions={
          <>
            {servers && servers.length > 1 && (
              <select
                aria-label="Backup server"
                value={selected}
                onChange={(e) => setSelected(e.target.value)}
              >
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            )}
            {current && (
              <>
                <button type="button" onClick={() => setEditing(current)}>
                  Edit
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void discover()}
                >
                  <RefreshCw size={17} aria-hidden="true" />
                  {busy ? "Reading…" : "Read now"}
                </button>
              </>
            )}
            <button
              type="button"
              className="primary"
              onClick={() => setEditing(null)}
            >
              <Plus size={17} aria-hidden="true" />
              Add server
            </button>
          </>
        }
      />
      <ErrorBox error={error || current?.error || ""} />
      {servers && servers.length === 0 && (
        <Empty title="No backup servers yet">
          Add a Proxmox Backup Server with an API token that has the Audit role.
          WeManageIt only reads it: datastores, verification, protection and the
          verify, prune and sync jobs PBS runs.
        </Empty>
      )}
      {inventory && (
        <>
          <MetricStrip
            label="Backup server summary"
            items={[
              { label: "Version", value: inventory.version },
              {
                label: "Snapshots",
                value: String(snapshots),
                detail: `${groups.length} backup groups`,
              },
              {
                label: "Verification",
                value: failed
                  ? `${failed} failed`
                  : unverified
                    ? `${unverified} unverified`
                    : "All verified",
                detail: "PBS's own verify jobs",
              },
              {
                label: "Reclaimable",
                value: bytes(pending),
                detail: "Pending until garbage collection runs",
              },
            ]}
          />
          {inventory.missing.length > 0 && (
            <p className="notice" role="note">
              The token may not read {inventory.missing.join(", ")}. What it can
              read is shown; nothing here means those parts are empty.
            </p>
          )}
          <Panel title="Datastores" flush>
            <div className="table-scroll" tabIndex={0} aria-label="Datastores">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Datastore</th>
                    <th scope="col">Used</th>
                    <th scope="col">Available</th>
                    <th scope="col">Garbage collection</th>
                    <th scope="col">Groups</th>
                  </tr>
                </thead>
                <tbody>
                  {inventory.datastores.map((d) => (
                    <tr key={d.name}>
                      <th scope="row">
                        {d.name}
                        {(d.comment || d.maintenance) && (
                          <small className="row-detail">
                            {[
                              d.comment,
                              d.maintenance && `maintenance: ${d.maintenance}`,
                            ]
                              .filter(Boolean)
                              .join(" · ")}
                          </small>
                        )}
                      </th>
                      <td>
                        {d.total
                          ? `${bytes(d.used)} of ${bytes(d.total)} (${Math.round((d.used / d.total) * 100)}%)`
                          : "Unknown"}
                      </td>
                      <td>{d.total ? bytes(d.available) : "Unknown"}</td>
                      <td>
                        {d.pendingBytes
                          ? `${bytes(d.pendingBytes)} pending`
                          : "Nothing pending"}
                        {d.removedBytes > 0 && (
                          <small className="row-detail">
                            {bytes(d.removedBytes)} removed last run
                          </small>
                        )}
                      </td>
                      <td>
                        {d.namespaces.reduce((n, s) => n + s.groups.length, 0)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
          <Panel
            title="Backup groups"
            flush
            meta="Verification and protection, per group"
          >
            <div
              className="table-scroll"
              tabIndex={0}
              aria-label="Backup groups"
            >
              <table>
                <thead>
                  <tr>
                    <th scope="col">Group</th>
                    <th scope="col">Snapshots</th>
                    <th scope="col">Last backup</th>
                    <th scope="col">Verification</th>
                    <th scope="col">Protected</th>
                  </tr>
                </thead>
                <tbody>
                  {inventory.datastores.flatMap((d) =>
                    d.namespaces.flatMap((n) =>
                      n.groups.map((g) => (
                        <tr key={d.name + n.name + g.type + g.id}>
                          <th scope="row">
                            {g.type}/{g.id}
                            <small className="row-detail">
                              {d.name}
                              {n.name && ` · namespace ${n.name}`}
                              {g.owner && ` · ${g.owner}`}
                            </small>
                          </th>
                          <td>
                            {g.count}
                            <small className="row-detail">
                              {bytes(g.size)}
                            </small>
                          </td>
                          <td>
                            {g.lastBackup ? <Ago at={g.lastBackup} /> : "—"}
                          </td>
                          <td>
                            {g.failed ? (
                              <Status tone="bad">{g.failed} failed</Status>
                            ) : g.unverified ? (
                              <Status tone="warn">
                                {g.unverified} not verified
                              </Status>
                            ) : (
                              <Status tone="good">All verified</Status>
                            )}
                          </td>
                          <td>{g.protected || "—"}</td>
                        </tr>
                      )),
                    ),
                  )}
                </tbody>
              </table>
            </div>
          </Panel>
          <Panel title="PBS jobs" flush>
            {inventory.jobs.length === 0 ? (
              <p className="panel-note">
                No verify, prune or sync jobs, or the token may not read them.
              </p>
            ) : (
              <div className="table-scroll" tabIndex={0} aria-label="PBS jobs">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Job</th>
                      <th scope="col">Datastore</th>
                      <th scope="col">Schedule</th>
                      <th scope="col">Last run</th>
                      <th scope="col">Next run</th>
                    </tr>
                  </thead>
                  <tbody>
                    {inventory.jobs.map((j) => (
                      <tr key={j.kind + j.id}>
                        <th scope="row">
                          {j.id}
                          <small className="row-detail">
                            {j.kind}
                            {j.remote && ` from ${j.remote}`}
                          </small>
                        </th>
                        <td>{j.store}</td>
                        <td className="mono-cell">{j.schedule || "Manual"}</td>
                        <td>
                          {j.lastRun ? (
                            <>
                              <Status
                                tone={j.lastState === "OK" ? "good" : "bad"}
                              >
                                {j.lastState || "Unknown"}
                              </Status>
                              <small className="row-detail">
                                <Ago at={j.lastRun} />
                              </small>
                            </>
                          ) : (
                            "Never"
                          )}
                        </td>
                        <td>
                          {j.nextRun
                            ? new Date(j.nextRun).toLocaleString()
                            : "—"}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
        </>
      )}
      {current && !inventory && servers && (
        <p className="panel-note">
          Not read yet. Choose Read now to read its datastores and jobs.
        </p>
      )}
      {editing !== undefined && (
        <ServerForm
          server={editing}
          onClose={() => setEditing(undefined)}
          onSaved={(id) => {
            setEditing(undefined);
            setSelected(id);
            void load();
          }}
        />
      )}
    </div>
  );
}

function ServerForm({
  server,
  onClose,
  onSaved,
}: {
  server: Server | null;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [name, setName] = useState(server?.name ?? ""),
    [url, setUrl] = useState(server?.url ?? ""),
    [tokenId, setTokenId] = useState(server?.tokenId ?? ""),
    [secret, setSecret] = useState(""),
    [fingerprint, setFingerprint] = useState(server?.fingerprint ?? ""),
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
        version: server?.version ?? 0,
      };
      const r = server
        ? await api<{ id: string }>(`/pbs/${server.id}`, "PUT", body)
        : await api<{ id: string }>("/pbs", "POST", body);
      onSaved(r.id);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={server ? "Edit " + server.name : "Add a Proxmox Backup Server"}
      onClose={onClose}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={name}
            maxLength={80}
            required
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Address" hint="Such as https://pbs.example.org:8007">
          <input
            value={url}
            required
            onChange={(e) => setUrl(e.target.value)}
          />
        </Field>
        <Field
          label="API token ID"
          hint="user@realm!name. Give the token the Audit role; WeManageIt only reads."
        >
          <input
            value={tokenId}
            required
            onChange={(e) => setTokenId(e.target.value)}
          />
        </Field>
        <Field
          label="Token secret"
          hint={
            server
              ? "Leave empty to keep the saved secret. It is never shown again."
              : "Never shown again."
          }
        >
          <input
            type="password"
            autoComplete="off"
            value={secret}
            required={!server}
            onChange={(e) => setSecret(e.target.value)}
          />
        </Field>
        <Field
          label="Certificate fingerprint"
          hint="SHA-256, for a self-signed certificate. PBS shows it on its dashboard."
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
          <button className="primary" disabled={busy}>
            Save server
          </button>
        </div>
      </form>
    </Modal>
  );
}
