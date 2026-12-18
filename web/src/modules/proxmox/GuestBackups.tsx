import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, TableWrap } from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Guest = {
  vmid: number;
  name: string;
  type: string;
  node: string;
  template: boolean;
};
type Storage = { name: string; node: string; content: string; shared: boolean };
type Archive = {
  volid: string;
  storage: string;
  node: string;
  vmid: number;
  size: number;
  createdAt: string;
  notes: string;
  protected: boolean;
  verification: string;
  verifiedAt: string | null;
  verifiedBy: string;
};
type Record = {
  id: string;
  kind: string;
  vmid: number;
  volid: string;
  targetVmid: number;
  status: string;
  consistency: string;
  jobId: string;
  requestedBy: string;
  createdAt: string;
};

const gib = (n: number) => (n / 1024 ** 3).toFixed(1) + " GiB";

// GuestBackups backs guests up with Proxmox's vzdump, lists the
// cluster's backups, verifies them by restoring to a temporary guest, and
// restores them as new guests or over stopped ones.
export function GuestBackups({
  cluster,
  guests,
  storage,
}: {
  cluster: string;
  guests: Guest[];
  storage: Storage[];
}) {
  const backupStorage = storage.filter((s) =>
    s.content.split(",").includes("backup"),
  );
  const diskStorage = storage.filter((s) =>
    s.content.split(",").some((c) => c === "images" || c === "rootdir"),
  );
  const candidates = guests.filter((g) => !g.template);
  const [archives, setArchives] = useState<Archive[]>([]),
    [records, setRecords] = useState<Record[]>([]),
    [form, setForm] = useState({ vmid: 0, storage: "", mode: "snapshot" }),
    [target, setTarget] = useState(""),
    [overwrite, setOverwrite] = useState(false),
    [job, setJob] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      const res = await api<{
        archives: Archive[];
        records: Record[];
        errors: string[];
      }>(`/proxmox/${cluster}/backups`);
      setArchives(res.archives);
      setRecords(res.records);
      setError(res.errors.join("; "));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [cluster]);
  async function queue(path: string, body: unknown) {
    setBusy(true);
    try {
      const j = await api<Job>(
        `/proxmox/${cluster}/backups${path}`,
        "POST",
        body,
      );
      if (j.id) setJob(j.id);
      else void load();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const vmid = form.vmid || candidates[0]?.vmid || 0;
  const into = target || diskStorage[0]?.name || "";
  return (
    <section aria-label="Guest backups">
      <h3>Backups</h3>
      <HelpTip doc="proxmox" className="muted">
        Backups use Proxmox's vzdump. Snapshot mode keeps the guest running;
        stop mode shuts it down for a fully consistent copy.
      </HelpTip>
      <ErrorBox error={error} />
      <div className="form-grid">
        <Field label="Guest to back up">
          <select
            value={vmid}
            onChange={(e) => setForm({ ...form, vmid: Number(e.target.value) })}
          >
            {candidates.map((g) => (
              <option key={g.vmid} value={g.vmid}>
                {g.vmid} {g.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Backup storage">
          <select
            value={form.storage || backupStorage[0]?.name || ""}
            onChange={(e) => setForm({ ...form, storage: e.target.value })}
          >
            {[...new Set(backupStorage.map((s) => s.name))].map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Mode">
          <select
            value={form.mode}
            onChange={(e) => setForm({ ...form, mode: e.target.value })}
          >
            <option value="snapshot">Snapshot (keeps running)</option>
            <option value="suspend">Suspend (brief pause)</option>
            <option value="stop">Stop (fully consistent)</option>
          </select>
        </Field>
      </div>
      <button
        disabled={busy || !vmid || backupStorage.length === 0}
        onClick={() =>
          void queue("", {
            vmid,
            storage: form.storage || backupStorage[0]?.name,
            mode: form.mode,
          })
        }
      >
        Back Up Now
      </button>
      <div className="form-grid">
        <Field
          label="Restore and verify on storage"
          hint="Where restored and temporary guests' disks go."
        >
          <select value={into} onChange={(e) => setTarget(e.target.value)}>
            {[...new Set(diskStorage.map((s) => s.name))].map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          checked={overwrite}
          onChange={(e) => setOverwrite(e.target.checked)}
        />
        Restore over the original guest (it must be stopped) instead of as a new
        guest
      </label>
      {archives.length > 0 && (
        <TableWrap>
          <table aria-label="Proxmox backups">
            <thead>
              <tr>
                <th>BACKUP</th>
                <th>SIZE</th>
                <th>VERIFIED</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {archives.map((a) => (
                <tr key={a.volid}>
                  <td>
                    <strong>{a.vmid}</strong> {formatDateTime(a.createdAt)}
                    <small className="mono">{a.volid}</small>
                    {a.notes && <small>{a.notes}</small>}
                  </td>
                  <td>{gib(a.size)}</td>
                  <td>
                    {a.verifiedAt ? (
                      <Badge tone="good">
                        restored {formatDate(a.verifiedAt)}
                      </Badge>
                    ) : a.verification ? (
                      <Badge tone={a.verification === "ok" ? "good" : "bad"}>
                        {a.verification}
                      </Badge>
                    ) : (
                      <Badge tone="warn">not verified</Badge>
                    )}
                  </td>
                  <td>
                    <button
                      className="text-button"
                      disabled={busy || !into}
                      onClick={() =>
                        void queue("/verify", {
                          volid: a.volid,
                          node: a.node,
                          storage: into,
                        })
                      }
                    >
                      Verify
                    </button>
                    <button
                      className="text-button"
                      disabled={busy || !into}
                      onClick={() =>
                        void queue("/restore", {
                          volid: a.volid,
                          node: a.node,
                          storage: into,
                          overwrite,
                        })
                      }
                    >
                      Restore
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {records.length > 0 && (
        <ul className="update-events" aria-label="Backup activity">
          {records.map((r) => (
            <li key={r.id}>
              <Badge
                tone={
                  r.status === "succeeded"
                    ? "good"
                    : r.status === "failed"
                      ? "bad"
                      : "warn"
                }
              >
                {r.kind} {r.status}
              </Badge>
              <span>
                {r.vmid}
                {r.targetVmid ? ` → ${r.targetVmid}` : ""}
                {r.consistency && ` · ${r.consistency}`} · {r.requestedBy}
              </span>
              <time>{formatDateTime(r.createdAt)}</time>
              {r.jobId && (
                <button onClick={() => setJob(r.jobId)}>Execution</button>
              )}
            </li>
          ))}
        </ul>
      )}
      <Protection cluster={cluster} />
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
    </section>
  );
}

type Protected = {
  vmid: number;
  server: string;
  store: string;
  ns: string;
  group: string;
  snapshots: number;
  last: string | null;
};

type ProtectionLink = { server: string; covers: string };

// Protection lists the backup groups the cluster's linked Proxmox Backup
// Servers hold for its guests, as their last health poll read them.
function Protection({ cluster }: { cluster: string }) {
  const [groups, setGroups] = useState<Protected[] | null>(null),
    [problems, setProblems] = useState<string[]>([]),
    [links, setLinks] = useState<ProtectionLink[]>([]);
  useEffect(() => {
    api<{
      groups: Protected[];
      problems: string[];
      links?: ProtectionLink[] | null;
    }>(`/proxmox/${cluster}/pbs-protection`)
      .then((r) => {
        setGroups(r.groups);
        setProblems(r.problems);
        setLinks(r.links ?? []);
      })
      .catch(() => setGroups(null));
  }, [cluster]);
  if (!groups) return null;
  return (
    <>
      <h3>Proxmox Backup Server</h3>
      <ErrorBox error={problems.join("; ")} />
      {links.length > 0 && (
        <p className="help-text">
          Read from {links.map((l) => `${l.server} (${l.covers})`).join(", ")},
          every five minutes.
        </p>
      )}
      {groups.length === 0 ? (
        <p className="help-text">
          No backup server linked to this cluster holds its guests. Link one in
          its settings on Backup &amp; Recovery, Proxmox Backup Server.
        </p>
      ) : (
        <TableWrap>
          <table aria-label="Guests protected by Proxmox Backup Server">
            <thead>
              <tr>
                <th>Guest</th>
                <th>Backup Server</th>
                <th>Datastore</th>
                <th>Snapshots</th>
                <th>Latest</th>
              </tr>
            </thead>
            <tbody>
              {groups.map((g) => (
                <tr key={g.server + g.store + g.ns + g.group}>
                  <td>{g.vmid}</td>
                  <td>{g.server}</td>
                  <td>
                    {g.store}
                    {g.ns ? ` / ${g.ns}` : ""}
                  </td>
                  <td>{g.snapshots}</td>
                  <td>{g.last ? formatDateTime(g.last) : "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </>
  );
}
