import { useEffect, useState, type FormEvent } from "react";
import {
  Download,
  FileText,
  Folder,
  FolderOpen,
  RotateCcw,
  Trash2,
} from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { Badge, Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { size } from "./format";
import { JobDialog } from "../jobs/Executions";
import Variables, { envOf, type Row } from "./Variables";
import { RestoreDialog, agentServers } from "./Repositories";

export type Snapshot = {
  id: string;
  snapshot: string;
  repositoryId: string;
  repositoryName: string;
  repositoryUrl: string;
  time: string;
  host: string;
  paths: string[];
  tags: string[];
  bytes: number;
  files: number;
  added: number;
  policyId: string;
  policyName: string;
  source: string;
  volume: string;
  runId: string;
  jobId: string;
  provenance: string;
  recordedBy: string;
  recordedAt: string;
};
type Detached = { key: string; name: string; url: string; snapshots: number };
type Page = {
  items: Snapshot[];
  nextCursor: string;
  hosts: string[];
  detached: Detached[];
};
type Named = { id: string; name: string };

// day turns a date input's value into the start of that day, local time.
const day = (d: string) => (d ? new Date(d + "T00:00:00").toISOString() : "");

// Snapshots lists the snapshot catalog of every repository, newest first.
export default function Snapshots({
  environments,
  policy = "",
}: {
  environments: Environment[];
  // policy filters the list to start with.
  policy?: string;
}) {
  const servers = agentServers(environments);
  const [policies, setPolicies] = useState<Named[]>([]),
    [repositories, setRepositories] = useState<Named[]>([]),
    [filter, setFilter] = useState({
      policy,
      repository: "",
      host: "",
      provenance: "",
      from: "",
      to: "",
    }),
    [page, setPage] = useState<Page | null>(null),
    [job, setJob] = useState(""),
    [removing, setRemoving] = useState<Snapshot | null>(null),
    [restoring, setRestoring] = useState<{
      snapshot: Snapshot;
      path?: string;
    } | null>(null),
    [browsing, setBrowsing] = useState<Snapshot | null>(null),
    [readding, setReadding] = useState<Detached | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    void Promise.all([
      api<Named[]>("/backup-policies"),
      api<Named[]>("/backup-repositories"),
    ])
      .then(([p, r]) => {
        setPolicies(p);
        setRepositories(r);
      })
      .catch((e) => setError(message(e)));
  }, []);
  function query(cursor: string) {
    const q = new URLSearchParams();
    for (const [k, v] of Object.entries(filter)) {
      if (!v) continue;
      if (k === "from") q.set(k, day(v));
      else if (k === "to") {
        // Through the end of the chosen day.
        const next = new Date(v + "T00:00:00");
        next.setDate(next.getDate() + 1);
        q.set(k, next.toISOString());
      } else q.set(k, v);
    }
    if (cursor) q.set("cursor", cursor);
    return "/backup-snapshots?" + q.toString();
  }
  async function load(cursor = "") {
    try {
      const next = await api<Page>(query(cursor));
      setPage((prev) =>
        cursor && prev
          ? { ...next, items: [...prev.items, ...next.items] }
          : next,
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [filter]);
  const set = (k: keyof typeof filter) => (v: string) =>
    setFilter({ ...filter, [k]: v });
  return (
    <>
      <div className="toolbar">
        <span className="muted">
          Every snapshot WeManageIt knows of, in every repository: made by
          policies, or found in a repository and imported.
        </span>
      </div>
      <div className="form-grid" aria-label="Filter snapshots" role="search">
        <Field label="Policy">
          <select
            value={filter.policy}
            onChange={(e) => set("policy")(e.target.value)}
          >
            <option value="">Any</option>
            {policies.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Repository">
          <select
            value={filter.repository}
            onChange={(e) => set("repository")(e.target.value)}
          >
            <option value="">Any</option>
            {repositories.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Host">
          <select
            value={filter.host}
            onChange={(e) => set("host")(e.target.value)}
          >
            <option value="">Any</option>
            {page?.hosts.map((h) => (
              <option key={h} value={h}>
                {h}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Origin">
          <select
            value={filter.provenance}
            onChange={(e) => set("provenance")(e.target.value)}
          >
            <option value="">Any</option>
            <option value="backup">Made by a policy</option>
            <option value="imported">Imported</option>
          </select>
        </Field>
        <Field label="From">
          <input
            type="date"
            value={filter.from}
            onChange={(e) => set("from")(e.target.value)}
          />
        </Field>
        <Field label="Through">
          <input
            type="date"
            value={filter.to}
            onChange={(e) => set("to")(e.target.value)}
          />
        </Field>
      </div>
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {page?.detached.map((d) => (
        <div className="notice" key={d.key} role="note">
          <strong>{d.name}</strong> (<span className="mono">{d.url}</span>) was
          removed from WeManageIt. Its {d.snapshots} snapshots are kept here,
          and are still in the repository. To restore from them, add it again at
          the same location with its password and credentials.{" "}
          <button onClick={() => setReadding(d)}>Add {d.name} again</button>
        </div>
      ))}
      {page?.items.length === 0 && (
        <Empty title="No snapshots">
          Snapshots appear here after backups, and when a repository's catalog
          is synchronized or imported.
        </Empty>
      )}
      {page && page.items.length > 0 && (
        <div className="table-wrap">
          <table aria-label="Repository snapshots">
            <thead>
              <tr>
                <th>TIME</th>
                <th>SNAPSHOT</th>
                <th>REPOSITORY</th>
                <th>POLICY</th>
                <th>HOST</th>
                <th>PATHS</th>
                <th>SIZE</th>
                <th>ORIGIN</th>
                <th>ACTIONS</th>
              </tr>
            </thead>
            <tbody>
              {page.items.map((s) => (
                <tr key={s.id}>
                  <td>{new Date(s.time).toLocaleString()}</td>
                  <td>
                    <span className="mono" title={s.snapshot}>
                      {s.snapshot.slice(0, 8)}
                    </span>
                    {s.tags.length > 0 && (
                      <small className="mono">{s.tags.join(", ")}</small>
                    )}
                  </td>
                  <td>{s.repositoryName}</td>
                  <td>
                    {s.policyName || <span className="muted">—</span>}
                    {s.source && (
                      <small>
                        {s.source}
                        {s.volume && " · volume " + s.volume}
                      </small>
                    )}
                  </td>
                  <td>{s.host}</td>
                  <td>
                    <span className="mono">{s.paths[0]}</span>
                    {s.paths.length > 1 && (
                      <small>and {s.paths.length - 1} more</small>
                    )}
                  </td>
                  <td>
                    {s.bytes ? size(s.bytes) : "—"}
                    {s.files > 0 && (
                      <small>
                        {s.files.toLocaleString()} files
                        {s.added > 0 && ", " + size(s.added) + " added"}
                      </small>
                    )}
                  </td>
                  <td>
                    {s.provenance === "backup" ? (
                      s.jobId ? (
                        <button
                          className="text-button"
                          onClick={() => setJob(s.jobId)}
                        >
                          <Badge tone="good">Backup run</Badge>
                        </button>
                      ) : (
                        <Badge tone="good">Backup run</Badge>
                      )
                    ) : (
                      <>
                        <Badge tone="neutral">Imported</Badge>
                        <small>
                          by {s.recordedBy || "WeManageIt"}{" "}
                          {new Date(s.recordedAt).toLocaleDateString()}
                        </small>
                      </>
                    )}
                  </td>
                  <td>
                    <button
                      className="icon-button"
                      aria-label={"Restore " + s.snapshot.slice(0, 8)}
                      title={
                        s.repositoryId
                          ? "Restore this snapshot"
                          : "Add " + s.repositoryName + " again to restore"
                      }
                      disabled={!s.repositoryId || servers.length === 0}
                      onClick={() => setRestoring({ snapshot: s })}
                    >
                      <RotateCcw size={16} />
                    </button>
                    <button
                      className="icon-button"
                      aria-label={"Browse " + s.snapshot.slice(0, 8)}
                      title={
                        s.repositoryId
                          ? "Browse this snapshot's files"
                          : "Add " + s.repositoryName + " again to browse"
                      }
                      disabled={!s.repositoryId || servers.length === 0}
                      onClick={() => setBrowsing(s)}
                    >
                      <FolderOpen size={16} />
                    </button>
                    <button
                      className="icon-button"
                      aria-label={"Remove record of " + s.snapshot.slice(0, 8)}
                      title="Remove this record from the catalog"
                      onClick={() => setRemoving(s)}
                    >
                      <Trash2 size={16} />
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {page?.nextCursor && (
        <button onClick={() => void load(page.nextCursor)}>Load more</button>
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      {restoring && (
        <RestoreDialog
          repository={{
            id: restoring.snapshot.repositoryId,
            name: restoring.snapshot.repositoryName,
          }}
          servers={servers}
          snapshot={restoring.snapshot.snapshot.slice(0, 8)}
          host={restoring.snapshot.host}
          paths={restoring.snapshot.paths}
          path={restoring.path}
          onClose={() => setRestoring(null)}
          onQueued={(id) => {
            setRestoring(null);
            setJob(id);
          }}
        />
      )}
      {browsing && (
        <BrowseDialog
          snapshot={browsing}
          servers={servers}
          onClose={() => setBrowsing(null)}
          onRestore={(path) => {
            setRestoring({ snapshot: browsing, path });
            setBrowsing(null);
          }}
        />
      )}
      {readding && (
        <AddAgain
          detached={readding}
          onClose={() => setReadding(null)}
          onAdded={(n) => {
            setReadding(null);
            setNotice(
              readding.name +
                " is back: " +
                n +
                " snapshots are attached to it again.",
            );
            void load();
          }}
        />
      )}
      {removing && (
        <RemoveRecord
          snapshot={removing}
          onClose={() => setRemoving(null)}
          onRemoved={() => {
            setRemoving(null);
            void load();
          }}
        />
      )}
    </>
  );
}

// RemoveRecord removes a snapshot's record from the catalog once its short
// ID is typed. The snapshot itself stays in the repository.
function RemoveRecord({
  snapshot,
  onClose,
  onRemoved,
}: {
  snapshot: Snapshot;
  onClose: () => void;
  onRemoved: () => void;
}) {
  const short = snapshot.snapshot.slice(0, 8);
  const [confirm, setConfirm] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function remove(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/backup-snapshots/" + snapshot.id, "DELETE", { confirm });
      onRemoved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Remove the record of " + short} onClose={onClose}>
      <form onSubmit={remove}>
        <ErrorBox error={error} />
        <p>
          This removes snapshot <span className="mono">{short}</span> from
          WeManageIt's catalog only.{" "}
          <strong>
            The snapshot and its data stay in
            {" " + snapshot.repositoryName}
          </strong>
          , and can still be restored with restic. If it is still there, the
          next synchronization of the catalog records it again.
        </p>
        <p className="muted">
          To delete snapshots from the repository, use the policy's retention,
          which forgets and prunes them. Removing records suits snapshots that
          are already gone, such as those of a lost repository.
        </p>
        <Field label={"Type " + short + " to confirm"}>
          <input
            className="mono"
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
            autoComplete="off"
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="danger"
            type="submit"
            disabled={busy || confirm !== short}
          >
            <Trash2 size={16} />
            Remove record
          </button>
        </div>
      </form>
    </Modal>
  );
}

// AddAgain adds a deleted repository again at its location, asking for its
// password and credentials; its kept snapshots reattach to it.
function AddAgain({
  detached,
  onClose,
  onAdded,
}: {
  detached: Detached;
  onClose: () => void;
  onAdded: (reattached: number) => void;
}) {
  const [name, setName] = useState(detached.name),
    [url, setUrl] = useState(detached.url),
    [password, setPassword] = useState(""),
    [rows, setRows] = useState<Row[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const res = await api<{ reattached: number }>(
        "/backup-repositories",
        "POST",
        { name, kind: "restic", url, password, env: envOf(rows) },
      );
      onAdded(res.reattached);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Add " + detached.name + " again"} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <p className="muted">
          The repository's password and backend credentials were deleted with
          its record. Enter them again; the {detached.snapshots} kept snapshots
          attach to it when the location matches. A repository of another kind
          (S3, SFTP, rclone) can also be added under Repositories, with the same
          location.
        </p>
        <Field label="Name">
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Location" hint="As restic names it.">
          <input
            className="mono"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
          />
        </Field>
        <Field label="Repository password">
          <input
            type="password"
            autoComplete="new-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            required
          />
        </Field>
        <Variables
          label="Backend credentials"
          hint="Such as AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, or RESTIC_REST_USERNAME and RESTIC_REST_PASSWORD."
          rows={rows}
          onChange={setRows}
        />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            Add again
          </button>
        </div>
      </form>
    </Modal>
  );
}

type Listing = {
  id: string;
  path: string;
  server: string;
  environmentId: string;
  origin: boolean;
  host: string;
  truncated: boolean;
  entries: {
    name: string;
    type: string;
    path: string;
    size: number;
    mode: string;
    modTime: string;
    uid: number;
    gid: number;
    user?: string;
    group?: string;
    link?: string;
  }[];
};

// BrowseDialog lists a snapshot's directories through an online agent:
// the server that made it, or another one that can reach the repository.
function BrowseDialog({
  snapshot,
  servers,
  onClose,
  onRestore,
}: {
  snapshot: Snapshot;
  servers: Environment[];
  onClose: () => void;
  onRestore: (path: string) => void;
}) {
  const [dir, setDir] = useState("/"),
    [server, setServer] = useState(""),
    [listing, setListing] = useState<Listing | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    setBusy(true);
    const q = new URLSearchParams({ path: dir });
    if (server) q.set("environmentId", server);
    void api<Listing>(`/backup-snapshots/${snapshot.id}/browse?${q}`)
      .then((l) => {
        setListing(l);
        setError("");
      })
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  }, [dir, server, snapshot.id]);
  const parts = dir.split("/").filter(Boolean);
  // download asks for a single-use ticket, then follows it: Core streams
  // the file, or the directory as ZIP, from the snapshot.
  async function download(path: string, archive: boolean) {
    try {
      const t = await api<{ url: string; filename: string }>(
        `/backup-snapshots/${snapshot.id}/download`,
        "POST",
        { path, archive, environmentId: server },
      );
      const a = document.createElement("a");
      a.href = t.url;
      a.download = t.filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal
      title={"Browse " + snapshot.snapshot.slice(0, 8)}
      onClose={onClose}
      wide
    >
      <div className="inline-form">
        <Field label="Read through">
          <select value={server} onChange={(e) => setServer(e.target.value)}>
            <option value="">Automatic</option>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
      </div>
      {listing && (
        <p className="muted" role="note">
          {listing.origin
            ? `Read through ${listing.server}, which made this snapshot.`
            : `${snapshot.host} made this snapshot; read through ${listing.server} instead.`}
        </p>
      )}
      <nav className="breadcrumbs" aria-label="Snapshot path">
        <button className="text-button" onClick={() => setDir("/")}>
          /
        </button>
        {parts.map((p, i) => (
          <span key={i}>
            {i > 0 && " / "}
            <button
              className="text-button"
              onClick={() => setDir("/" + parts.slice(0, i + 1).join("/"))}
            >
              {p}
            </button>
          </span>
        ))}
        {dir !== "/" && (
          <span className="button-row">
            <button onClick={() => void download(dir, true)}>
              <Download size={16} />
              Download as ZIP
            </button>
            <button onClick={() => onRestore(dir)}>
              <RotateCcw size={16} />
              Restore this directory
            </button>
          </span>
        )}
      </nav>
      <ErrorBox error={error} />
      {busy && <p className="muted">Reading the snapshot…</p>}
      {listing && !busy && (
        <div className="table-wrap">
          <table aria-label="Snapshot contents">
            <thead>
              <tr>
                <th>NAME</th>
                <th>SIZE</th>
                <th>MODIFIED</th>
                <th>MODE</th>
                <th>OWNER</th>
                <th>ACTIONS</th>
              </tr>
            </thead>
            <tbody>
              {listing.entries.length === 0 && (
                <tr>
                  <td colSpan={6} className="muted">
                    Empty directory
                  </td>
                </tr>
              )}
              {listing.entries.map((e) => (
                <tr key={e.path}>
                  <td>
                    {e.type === "dir" ? (
                      <button
                        className="text-button"
                        onClick={() => setDir(e.path)}
                      >
                        <Folder size={15} /> {e.name}
                      </button>
                    ) : (
                      <span>
                        <FileText size={15} /> {e.name}
                        {e.link && <small className="mono">→ {e.link}</small>}
                      </span>
                    )}
                  </td>
                  <td>{e.type === "file" ? size(e.size) : "—"}</td>
                  <td>{e.modTime && new Date(e.modTime).toLocaleString()}</td>
                  <td className="mono">{e.mode}</td>
                  <td>
                    {e.user || e.uid}:{e.group || e.gid}
                  </td>
                  <td>
                    {(e.type === "file" || e.type === "dir") && (
                      <button
                        className="icon-button"
                        aria-label={
                          e.type === "dir"
                            ? "Download " + e.name + " as ZIP"
                            : "Download " + e.name
                        }
                        onClick={() => void download(e.path, e.type === "dir")}
                      >
                        <Download size={16} />
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {listing.truncated && (
            <p className="muted">
              Showing the first {listing.entries.length} entries.
            </p>
          )}
        </div>
      )}
    </Modal>
  );
}
